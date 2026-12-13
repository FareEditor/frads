package config

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func genTestPubKey(t *testing.T, comment string) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("ssh public key: %v", err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub))) + " " + comment
}

func TestSaveLoadAndResolveKeys(t *testing.T) {
	dir := t.TempDir()
	key1 := genTestPubKey(t, "inline@test")
	key2 := genTestPubKey(t, "file@test")

	keyFile := filepath.Join(dir, "id_ed25519.pub")
	if err := os.WriteFile(keyFile, []byte(key2+"\n"+key1+"\n"), 0o600); err != nil {
		t.Fatalf("write key file: %v", err)
	}

	cfg := DefaultConfig()
	cfg.Panel.URL = "https://panel.example.com/"
	cfg.Panel.APIToken = "tok_123"
	cfg.Panel.PublicIP = "79.120.11.22"
	cfg.Node.SSHKeys = []string{key1, keyFile}
	cfg.Node.ExtraPackages = []string{"htop", "tmux", "htop"}

	cfgPath := filepath.Join(dir, "frads.yml")
	if err := Save(cfgPath, &cfg); err != nil {
		t.Fatalf("save: %v", err)
	}

	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.Panel.URL != "https://panel.example.com" {
		t.Fatalf("expected trimmed panel url, got %q", loaded.Panel.URL)
	}
	if err := loaded.ValidatePanel(); err != nil {
		t.Fatalf("validate panel: %v", err)
	}

	ip, err := loaded.ResolvePanelPublicIP()
	if err != nil || ip != "79.120.11.22" {
		t.Fatalf("resolve panel ip: got %q, %v", ip, err)
	}

	keys, err := loaded.ResolveSSHKeys()
	if err != nil {
		t.Fatalf("resolve ssh keys: %v", err)
	}
	if len(keys) != 2 {
		t.Fatalf("expected 2 deduplicated keys, got %d", len(keys))
	}

	pkgs, err := loaded.ValidExtraPackages()
	if err != nil || len(pkgs) != 2 {
		t.Fatalf("valid extra packages: got %v, %v", pkgs, err)
	}
}

func TestInvalidExtraPackageRejected(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Node.ExtraPackages = []string{"htop; rm -rf /"}
	if _, err := cfg.ValidExtraPackages(); err == nil {
		t.Fatal("expected error for shell injection in package name")
	}
}

func TestValidatePorts(t *testing.T) {
	parsed := ParsePortList("25/tcp, 9600/UDP 8081, 25/tcp, 8000:8010/tcp")
	valid, err := ValidatePorts(parsed)
	if err != nil {
		t.Fatalf("expected valid ports, got %v", err)
	}
	if len(valid) != 4 {
		t.Fatalf("expected 4 unique ports, got %v", valid)
	}

	for _, bad := range []string{"0/tcp", "99999/tcp", "25/icmp", "80; rm -rf /", "8000:8010", "9000:8000/tcp"} {
		if _, err := ValidatePorts([]string{bad}); err == nil {
			t.Fatalf("expected error for invalid port spec %q", bad)
		}
	}
}
