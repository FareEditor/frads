package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
	"gopkg.in/yaml.v3"
)

// Config represents $HOME/.config/frads.yml.
type Config struct {
	Panel PanelConfig `yaml:"panel"`
	Node  NodeConfig  `yaml:"node"`
}

// PanelConfig holds connection and auth data for the Remnawave panel.
type PanelConfig struct {
	URL           string `yaml:"url"`
	APIToken      string `yaml:"api_token"`
	PublicIP      string `yaml:"public_ip,omitempty"`
	AdminUser     string `yaml:"admin_user,omitempty"`
	AdminPassword string `yaml:"admin_password,omitempty"`
}

// NodeConfig holds reusable node provisioning settings that can be extended over time.
type NodeConfig struct {
	SSHKeys       []string       `yaml:"ssh_keys"`
	ExtraPackages []string       `yaml:"extra_packages"`
	KeepPorts     []string       `yaml:"keep_ports,omitempty"`
	Defaults      NodeDefaults   `yaml:"defaults"`
	Extra         map[string]any `yaml:"extra,omitempty"`
}

// NodeDefaults holds default values for new nodes and Reality profiles.
type NodeDefaults struct {
	SSHUser             string `yaml:"ssh_user"`
	SSHPort             int    `yaml:"ssh_port"`
	NodePort            int    `yaml:"node_port"`
	RealityPath         string `yaml:"reality_path"`
	Fingerprint         string `yaml:"fingerprint"`
	Camouflage          string `yaml:"camouflage"`
	InternalSquad       string `yaml:"internal_squad"`
	EnableUFW           bool   `yaml:"enable_ufw"`
	PreserveOpenPorts   bool   `yaml:"preserve_open_ports"`
	InstallRKNGuard     bool   `yaml:"install_rkn_guard"`
	EnableFail2Ban      bool   `yaml:"enable_fail2ban"`
	DisablePasswordAuth bool   `yaml:"disable_password_auth"`
}

// DefaultPath returns $HOME/.config/frads.yml.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "frads.yml"), nil
}

// DefaultConfig returns a starter configuration with sensible defaults.
func DefaultConfig() Config {
	return Config{
		Panel: PanelConfig{
			URL: "https://panel.example.com",
		},
		Node: NodeConfig{
			SSHKeys:       []string{"~/.ssh/id_ed25519.pub"},
			ExtraPackages: []string{"htop", "tmux"},
			KeepPorts:     []string{},
			Defaults: NodeDefaults{
				SSHUser:             "root",
				SSHPort:             22,
				NodePort:            6767,
				RealityPath:         "/api/v2/feed",
				Fingerprint:         "firefox",
				Camouflage:          "ascii-site",
				InternalSquad:       "Default-Squad",
				EnableUFW:           true,
				PreserveOpenPorts:   true,
				InstallRKNGuard:     true,
				EnableFail2Ban:      true,
				DisablePasswordAuth: true,
			},
		},
	}
}

// Load reads and normalizes the YAML configuration file at path.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	cfg := DefaultConfig()
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg.normalize()
	return &cfg, nil
}

// Save writes cfg to path with 0600 permissions, creating parent directories if needed.
func Save(path string, cfg *Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	out, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	header := "# FRADS (Fuck RKN Auto Deploying Script) configuration\n" +
		"# Keep permissions at 0600 — this file stores your Remnawave API token.\n\n"
	if err := os.WriteFile(path, append([]byte(header), out...), 0o600); err != nil {
		return fmt.Errorf("write config %s: %w", path, err)
	}
	return nil
}

func (c *Config) normalize() {
	c.Panel.URL = strings.TrimRight(strings.TrimSpace(c.Panel.URL), "/")
	c.Panel.APIToken = strings.TrimSpace(c.Panel.APIToken)
	c.Panel.PublicIP = strings.TrimSpace(c.Panel.PublicIP)
	if c.Node.Defaults.SSHUser == "" {
		c.Node.Defaults.SSHUser = "root"
	}
	if c.Node.Defaults.SSHPort <= 0 {
		c.Node.Defaults.SSHPort = 22
	}
	if c.Node.Defaults.NodePort <= 0 {
		c.Node.Defaults.NodePort = 6767
	}
	if c.Node.Defaults.RealityPath == "" {
		c.Node.Defaults.RealityPath = "/api/v2/feed"
	}
	if c.Node.Defaults.Fingerprint == "" {
		c.Node.Defaults.Fingerprint = "firefox"
	}
	if c.Node.Defaults.Camouflage == "" {
		c.Node.Defaults.Camouflage = "ascii-site"
	}
	if c.Node.Defaults.InternalSquad == "" {
		c.Node.Defaults.InternalSquad = "Default-Squad"
	}
}

// ValidatePanel checks that panel URL and API token are configured.
func (c *Config) ValidatePanel() error {
	if c.Panel.URL == "" {
		return errors.New("panel.url is empty in frads.yml")
	}
	u, err := url.Parse(c.Panel.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("panel.url %q must be a valid http(s) URL", c.Panel.URL)
	}
	if c.Panel.APIToken == "" {
		return errors.New("panel.api_token is empty in frads.yml (create an API token in Remnawave Settings)")
	}
	return nil
}

// ResolvePanelPublicIP returns panel.public_ip if explicitly set, otherwise resolves the IPv4 of panel.url.
func (c *Config) ResolvePanelPublicIP() (string, error) {
	if c.Panel.PublicIP != "" {
		ip := net.ParseIP(c.Panel.PublicIP)
		if ip == nil || ip.To4() == nil {
			return "", fmt.Errorf("panel.public_ip %q is not a valid IPv4 address", c.Panel.PublicIP)
		}
		return ip.To4().String(), nil
	}
	u, err := url.Parse(c.Panel.URL)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("cannot parse host from panel.url %q", c.Panel.URL)
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil && ip.To4() != nil {
		return ip.To4().String(), nil
	}
	addrs, err := net.LookupIP(host)
	if err != nil {
		return "", fmt.Errorf("lookup IPv4 for panel host %q: %w", host, err)
	}
	for _, a := range addrs {
		if v4 := a.To4(); v4 != nil {
			return v4.String(), nil
		}
	}
	return "", fmt.Errorf("no IPv4 A record found for panel host %q; set panel.public_ip in frads.yml", host)
}

// ResolveSSHKeys loads inline public keys and .pub file paths, validates each key, and deduplicates them.
func (c *Config) ResolveSSHKeys() ([]string, error) {
	seen := make(map[string]struct{})
	var result []string

	for _, entry := range c.Node.SSHKeys {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		var lines []string
		if looksLikeSSHPublicKey(entry) {
			lines = []string{entry}
		} else {
			expanded, err := expandHome(entry)
			if err != nil {
				return nil, fmt.Errorf("expand key path %q: %w", entry, err)
			}
			data, err := os.ReadFile(expanded)
			if err != nil {
				return nil, fmt.Errorf("read ssh public key %q: %w", expanded, err)
			}
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if line != "" && !strings.HasPrefix(line, "#") {
					lines = append(lines, line)
				}
			}
		}

		for _, line := range lines {
			pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
			if err != nil {
				return nil, fmt.Errorf("invalid ssh public key %q: %w", entry, err)
			}
			fp := ssh.FingerprintSHA256(pub)
			if _, ok := seen[fp]; ok {
				continue
			}
			seen[fp] = struct{}{}
			result = append(result, line)
		}
	}
	return result, nil
}

// ValidExtraPackages validates apt package names so nothing unsafe gets passed to apt-get.
func (c *Config) ValidExtraPackages() ([]string, error) {
	var out []string
	seen := make(map[string]struct{})
	for _, raw := range c.Node.ExtraPackages {
		pkg := strings.TrimSpace(raw)
		if pkg == "" {
			continue
		}
		for _, ch := range pkg {
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '+' || ch == '-' || ch == '.') {
				return nil, fmt.Errorf("invalid apt package name %q in node.extra_packages", pkg)
			}
		}
		if _, ok := seen[pkg]; ok {
			continue
		}
		seen[pkg] = struct{}{}
		out = append(out, pkg)
	}
	return out, nil
}

var ufwPortRe = regexp.MustCompile(`^(\d{1,5})(?::(\d{1,5}))?(?:/(tcp|udp))?$`)

// ParsePortList splits a comma- or whitespace-separated list of UFW port specs.
func ParsePortList(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == ';'
	})
	var out []string
	for _, f := range fields {
		f = strings.ToLower(strings.TrimSpace(f))
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

// ValidatePorts validates and deduplicates UFW port rules (e.g. "25/tcp", "9600/udp", "8081", "8000:8010/tcp").
func ValidatePorts(ports []string) ([]string, error) {
	seen := make(map[string]struct{})
	var out []string
	for _, raw := range ports {
		spec := strings.ToLower(strings.TrimSpace(raw))
		if spec == "" {
			continue
		}
		m := ufwPortRe.FindStringSubmatch(spec)
		if m == nil {
			return nil, fmt.Errorf("invalid UFW port rule %q (expected e.g. 25/tcp, 9600/udp, 8081, or 8000:8010/tcp)", raw)
		}
		p1, err := strconv.Atoi(m[1])
		if err != nil || p1 < 1 || p1 > 65535 {
			return nil, fmt.Errorf("port out of range (1..65535) in %q", raw)
		}
		if m[2] != "" {
			p2, err := strconv.Atoi(m[2])
			if err != nil || p2 < p1 || p2 > 65535 {
				return nil, fmt.Errorf("invalid port range in %q", raw)
			}
			if m[3] == "" {
				return nil, fmt.Errorf("port range %q requires /tcp or /udp suffix for UFW", raw)
			}
		}
		if _, ok := seen[spec]; ok {
			continue
		}
		seen[spec] = struct{}{}
		out = append(out, spec)
	}
	return out, nil
}

func looksLikeSSHPublicKey(s string) bool {
	prefixes := []string{"ssh-ed25519 ", "ssh-rsa ", "ecdsa-sha2-", "sk-ssh-ed25519@", "sk-ecdsa-sha2-"}
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func expandHome(path string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if path == "~" {
			return home, nil
		}
		return filepath.Join(home, path[2:]), nil
	}
	return path, nil
}
