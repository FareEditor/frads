package sshx

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Client wraps an active golang.org/x/crypto/ssh connection.
type Client struct {
	conn *ssh.Client
}

// Dial connects to addr (host:port) trying local SSH keys/agent first and falling back to password if provided.
func Dial(ctx context.Context, addr, user, password string) (*Client, error) {
	var methods []ssh.AuthMethod
	if keyAuth := localKeyAuthMethods(); len(keyAuth) > 0 {
		methods = append(methods, keyAuth...)
	}
	if password != "" {
		methods = append(methods,
			ssh.Password(password),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = password
				}
				return answers, nil
			}),
		)
	}
	if len(methods) == 0 {
		return nil, fmt.Errorf("no SSH keys found locally and no password provided")
	}
	return dialWithMethods(ctx, addr, user, methods)
}

// DialKeyOnly connects strictly using SSH keys (agent + local private keys) with NO password auth.
// Used to verify key login works before disabling password authentication on the VPS.
func DialKeyOnly(ctx context.Context, addr, user string) (*Client, error) {
	methods := localKeyAuthMethods()
	if len(methods) == 0 {
		return nil, fmt.Errorf("no local SSH private keys or ssh-agent available to verify key-only login")
	}
	return dialWithMethods(ctx, addr, user, methods)
}

func dialWithMethods(ctx context.Context, addr, user string, methods []ssh.AuthMethod) (*Client, error) {
	cfg := &ssh.ClientConfig{
		User:            user,
		Auth:            methods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // fresh VPSes have unknown/reinstalled host keys
		Timeout:         15 * time.Second,
	}

	dialer := &net.Dialer{Timeout: 15 * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("tcp dial %s: %w", addr, err)
	}

	type handshakeRes struct {
		c   *ssh.Client
		err error
	}
	ch := make(chan handshakeRes, 1)
	go func() {
		cc, chans, reqs, err := ssh.NewClientConn(rawConn, addr, cfg)
		if err != nil {
			_ = rawConn.Close()
			ch <- handshakeRes{err: err}
			return
		}
		ch <- handshakeRes{c: ssh.NewClient(cc, chans, reqs)}
	}()

	select {
	case <-ctx.Done():
		_ = rawConn.Close()
		return nil, ctx.Err()
	case res := <-ch:
		if res.err != nil {
			return nil, fmt.Errorf("ssh handshake %s: %w", addr, res.err)
		}
		return &Client{conn: res.c}, nil
	}
}

// Close closes the underlying SSH connection.
func (c *Client) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

// Run executes cmd and returns combined stdout+stderr output.
func (c *Client) Run(ctx context.Context, cmd string) (string, error) {
	var buf bytes.Buffer
	err := c.RunStream(ctx, cmd, func(line string) {
		buf.WriteString(line)
		buf.WriteByte('\n')
	})
	return strings.TrimSpace(buf.String()), err
}

// RunStream executes cmd on the remote host and invokes onLine for every line of stdout/stderr.
func (c *Client) RunStream(ctx context.Context, cmd string, onLine func(string)) error {
	sess, err := c.conn.NewSession()
	if err != nil {
		return fmt.Errorf("new ssh session: %w", err)
	}
	defer sess.Close()

	stdout, err := sess.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		return err
	}

	if err := sess.Start(cmd); err != nil {
		return fmt.Errorf("start remote command: %w", err)
	}

	var mu sync.Mutex
	emit := func(line string) {
		if onLine == nil {
			return
		}
		mu.Lock()
		onLine(line)
		mu.Unlock()
	}

	var wg sync.WaitGroup
	scanPipe := func(r io.Reader) {
		defer wg.Done()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			if clean := sanitizeLine(sc.Text()); clean != "" {
				emit(clean)
			}
		}
	}
	wg.Add(2)
	go scanPipe(stdout)
	go scanPipe(stderr)

	done := make(chan error, 1)
	go func() {
		wg.Wait()
		done <- sess.Wait()
	}()

	select {
	case <-ctx.Done():
		_ = sess.Signal(ssh.SIGKILL)
		_ = sess.Close()
		return ctx.Err()
	case err := <-done:
		return err
	}
}

// WriteFile writes content to remotePath with the specified permissions via stdin (no shell quoting hazards).
func (c *Client) WriteFile(ctx context.Context, remotePath string, content []byte, mode os.FileMode) error {
	sess, err := c.conn.NewSession()
	if err != nil {
		return fmt.Errorf("new ssh session: %w", err)
	}
	defer sess.Close()

	sess.Stdin = bytes.NewReader(content)
	var stderr bytes.Buffer
	sess.Stderr = &stderr

	dir := filepath.Dir(remotePath)
	cmd := fmt.Sprintf(
		"mkdir -p %s && cat > %s && chmod %04o %s",
		shellQuote(dir),
		shellQuote(remotePath),
		mode.Perm(),
		shellQuote(remotePath),
	)

	done := make(chan error, 1)
	go func() {
		done <- sess.Run(cmd)
	}()

	select {
	case <-ctx.Done():
		_ = sess.Close()
		return ctx.Err()
	case err := <-done:
		if err != nil {
			return fmt.Errorf("write remote file %s: %w (%s)", remotePath, err, strings.TrimSpace(stderr.String()))
		}
		return nil
	}
}

var ansiEscapeRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

// sanitizeLine removes ANSI escape codes, resolves carriage-return overwrites
// (such as dpkg "(Reading database ...)" progress updates), and strips stray control bytes
// so remote output can never corrupt the TUI viewport border.
func sanitizeLine(raw string) string {
	s := ansiEscapeRe.ReplaceAllString(raw, "")
	if strings.ContainsRune(s, '\r') {
		parts := strings.Split(s, "\r")
		best := ""
		for _, p := range parts {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				best = p
			}
		}
		s = best
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\t':
			b.WriteString("  ")
		case r < 0x20 || r == 0x7f:
			continue
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func localKeyAuthMethods() []ssh.AuthMethod {
	var methods []ssh.AuthMethod

	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		if conn, err := net.DialTimeout("unix", sock, 2*time.Second); err == nil {
			ag := agent.NewClient(conn)
			if signers, err := ag.Signers(); err == nil && len(signers) > 0 {
				methods = append(methods, ssh.PublicKeys(signers...))
			} else {
				_ = conn.Close()
			}
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return methods
	}
	candidates := []string{"id_ed25519", "id_ecdsa", "id_rsa"}
	var signers []ssh.Signer
	for _, name := range candidates {
		raw, err := os.ReadFile(filepath.Join(home, ".ssh", name))
		if err != nil {
			continue
		}
		signer, err := ssh.ParsePrivateKey(raw)
		if err != nil {
			continue
		}
		signers = append(signers, signer)
	}
	if len(signers) > 0 {
		methods = append(methods, ssh.PublicKeys(signers...))
	}
	return methods
}
