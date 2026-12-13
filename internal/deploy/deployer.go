package deploy

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/chiezkeik/frads/internal/config"
	"github.com/chiezkeik/frads/internal/remnawave"
	"github.com/chiezkeik/frads/internal/sshx"
)

// StepState describes the execution state of a deployment step.
type StepState int

const (
	StepPending StepState = iota
	StepRunning
	StepDone
	StepSkipped
	StepFailed
)

// StepNames defines the ordered deployment pipeline shown in the TUI.
var StepNames = []string{
	"Pre-flight checks (Panel API, Panel IP & DNS)",
	"SSH connect & install authorized_keys",
	"Verify key auth & harden sshd",
	"Install apt packages & Docker",
	"Configure UFW, Fail2ban & rkn-guard",
	"Issue SSL cert & deploy ascii-site",
	"Configure Remnawave Reality profile, Node & Host",
	"Deploy remnanode & verify online",
}

// Event is emitted to the TUI as deployment progresses.
type Event struct {
	StepIndex int
	State     StepState
	LogLine   string
	HasStep   bool
}

// Params holds user-supplied values from the TUI form.
type Params struct {
	IP                  string
	Domain              string
	Password            string
	NodeName            string
	HostRemark          string
	CountryCode         string
	NodePort            int
	RealityPath         string
	ProfileName         string
	InboundTag          string
	KeepPorts           []string
	EnableUFW           bool
	PreserveOpenPorts   bool
	DisablePasswordAuth bool
	InstallRKNGuard     bool
	EnableFail2Ban      bool
	SkipDNSCheck        bool
}

// Result summarizes what was created/configured on the panel and VPS.
type Result struct {
	NodeUUID      string
	NodeName      string
	ProfileUUID   string
	ProfileName   string
	InboundTag    string
	HostUUID      string
	PanelPublicIP string
	ShortID       string
	PublicKey     string
	NodeConnected bool
	FallbackOK    bool
}

var (
	domainRe      = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?)+$`)
	profileCharRe = regexp.MustCompile(`[^A-Za-z0-9_\s-]+`)
	tagCharRe     = regexp.MustCompile(`[^A-Za-z0-9_]+`)
)

// Normalize fills in derived defaults from IP/Domain/Config.
func (p *Params) Normalize(cfg *config.Config) {
	p.IP = strings.TrimSpace(p.IP)
	p.Domain = strings.ToLower(strings.TrimSpace(p.Domain))
	p.NodeName = strings.TrimSpace(p.NodeName)
	p.HostRemark = strings.TrimSpace(p.HostRemark)
	p.CountryCode = strings.ToUpper(strings.TrimSpace(p.CountryCode))
	p.RealityPath = strings.TrimSpace(p.RealityPath)

	if p.NodePort <= 0 {
		p.NodePort = cfg.Node.Defaults.NodePort
	}
	if p.RealityPath == "" {
		p.RealityPath = cfg.Node.Defaults.RealityPath
	}
	if !strings.HasPrefix(p.RealityPath, "/") {
		p.RealityPath = "/" + p.RealityPath
	}
	if p.CountryCode == "" {
		p.CountryCode = "XX"
	}
	if p.NodeName == "" {
		label := strings.Split(p.Domain, ".")[0]
		if len(label) < 3 {
			label = "node-" + label
		}
		p.NodeName = label
	}
	if p.HostRemark == "" {
		p.HostRemark = p.NodeName
	}
	if p.ProfileName == "" {
		clean := strings.TrimSpace(profileCharRe.ReplaceAllString(p.NodeName, "-"))
		if len(clean) < 2 {
			clean = "FRADS-Node"
		}
		if len(clean) > 30 {
			clean = clean[:30]
		}
		p.ProfileName = clean
	}
	if p.InboundTag == "" {
		suffix := strings.ToUpper(tagCharRe.ReplaceAllString(p.NodeName, "_"))
		suffix = strings.Trim(suffix, "_")
		if suffix == "" {
			suffix = p.CountryCode
		}
		p.InboundTag = "VLESS_XHTTP_REALITY_" + suffix
	}
}

// Validate checks user input before starting deployment.
func (p *Params) Validate() error {
	ip := net.ParseIP(p.IP)
	if ip == nil || ip.To4() == nil {
		return fmt.Errorf("invalid IPv4 address: %q", p.IP)
	}
	if !domainRe.MatchString(p.Domain) {
		return fmt.Errorf("invalid domain name: %q", p.Domain)
	}
	if p.NodePort < 1024 || p.NodePort > 65535 {
		return fmt.Errorf("node port must be between 1024 and 65535 (got %d)", p.NodePort)
	}
	if len(p.NodeName) < 3 || len(p.NodeName) > 30 {
		return fmt.Errorf("node name must be 3..30 characters (got %q)", p.NodeName)
	}
	if len(p.CountryCode) != 2 {
		return fmt.Errorf("country code must be 2 letters (e.g. DE, SE, US), got %q", p.CountryCode)
	}
	if _, err := config.ValidatePorts(p.KeepPorts); err != nil {
		return err
	}
	return nil
}

// Run executes the entire deployment pipeline and streams progress events to emit.
func Run(ctx context.Context, cfg *config.Config, params Params, emit func(Event)) (*Result, error) {
	params.Normalize(cfg)
	if err := params.Validate(); err != nil {
		return nil, err
	}

	logLine := func(line string) {
		emit(Event{LogLine: line})
	}
	logf := func(format string, args ...any) {
		emit(Event{LogLine: fmt.Sprintf(format, args...)})
	}
	setStep := func(idx int, st StepState) {
		emit(Event{StepIndex: idx, State: st, HasStep: true})
	}

	res := &Result{
		NodeName:    params.NodeName,
		ProfileName: params.ProfileName,
		InboundTag:  params.InboundTag,
	}

	// =========================================================================
	// Step 0: Pre-flight checks
	// =========================================================================
	setStep(0, StepRunning)
	if err := cfg.ValidatePanel(); err != nil {
		setStep(0, StepFailed)
		return nil, err
	}
	sshKeys, err := cfg.ResolveSSHKeys()
	if err != nil {
		setStep(0, StepFailed)
		return nil, err
	}
	if params.DisablePasswordAuth && len(sshKeys) == 0 {
		setStep(0, StepFailed)
		return nil, fmt.Errorf("refusing to disable password auth: node.ssh_keys is empty in frads.yml")
	}
	extraPkgs, err := cfg.ValidExtraPackages()
	if err != nil {
		setStep(0, StepFailed)
		return nil, err
	}
	panelIP, err := cfg.ResolvePanelPublicIP()
	if err != nil {
		setStep(0, StepFailed)
		return nil, err
	}
	res.PanelPublicIP = panelIP
	logf("Panel public IP (whitelist): %s", panelIP)

	rw := remnawave.NewClient(cfg.Panel.URL, cfg.Panel.APIToken)
	existingNodes, err := rw.ListNodes(ctx)
	if err != nil {
		setStep(0, StepFailed)
		return nil, fmt.Errorf("panel API check failed: %w", err)
	}
	logf("Panel API OK (%d existing nodes)", len(existingNodes))

	if !params.SkipDNSCheck {
		addrs, err := net.DefaultResolver.LookupIP(ctx, "ip4", params.Domain)
		if err != nil {
			setStep(0, StepFailed)
			return nil, fmt.Errorf("DNS lookup failed for %s: %w (add an A record -> %s first)", params.Domain, err, params.IP)
		}
		matched := false
		var found []string
		for _, a := range addrs {
			found = append(found, a.String())
			if a.String() == params.IP {
				matched = true
			}
		}
		if !matched {
			setStep(0, StepFailed)
			return nil, fmt.Errorf("DNS mismatch: %s resolves to %v, expected %s", params.Domain, found, params.IP)
		}
		logf("DNS OK: %s -> %s", params.Domain, params.IP)
	} else {
		logf("DNS check skipped by user")
	}
	setStep(0, StepDone)

	// =========================================================================
	// Step 1: SSH connect & install authorized_keys
	// =========================================================================
	setStep(1, StepRunning)
	sshAddr := fmt.Sprintf("%s:%d", params.IP, cfg.Node.Defaults.SSHPort)
	logf("Connecting to %s@%s ...", cfg.Node.Defaults.SSHUser, sshAddr)
	sshClient, err := sshx.Dial(ctx, sshAddr, cfg.Node.Defaults.SSHUser, params.Password)
	if err != nil {
		setStep(1, StepFailed)
		return nil, fmt.Errorf("SSH connect failed: %w", err)
	}
	defer sshClient.Close()

	osInfo, err := sshClient.Run(ctx, `grep -E '^(ID|PRETTY_NAME)=' /etc/os-release | tr '\n' ' '`)
	if err != nil {
		setStep(1, StepFailed)
		return nil, fmt.Errorf("read /etc/os-release: %w", err)
	}
	logf("Connected: %s", osInfo)
	if !strings.Contains(strings.ToLower(osInfo), "debian") && !strings.Contains(strings.ToLower(osInfo), "ubuntu") {
		logf("WARNING: OS does not look like Debian/Ubuntu (%s); continuing with apt...", osInfo)
	}

	if len(sshKeys) > 0 {
		// Read existing authorized_keys, merge without duplicates, write back atomically.
		existing, _ := sshClient.Run(ctx, `cat ~/.ssh/authorized_keys 2>/dev/null || true`)
		merged := mergeAuthorizedKeys(existing, sshKeys)
		if err := sshClient.RunStream(ctx, `mkdir -p ~/.ssh && chmod 700 ~/.ssh`, logLine); err != nil {
			setStep(1, StepFailed)
			return nil, err
		}
		if err := sshClient.WriteFile(ctx, "/root/.ssh/authorized_keys", []byte(merged), 0o600); err != nil {
			setStep(1, StepFailed)
			return nil, err
		}
		logf("Installed %d SSH public key(s) into /root/.ssh/authorized_keys", len(sshKeys))
	}
	setStep(1, StepDone)

	// =========================================================================
	// Step 2: Verify key-only auth & harden sshd
	// =========================================================================
	if params.DisablePasswordAuth {
		setStep(2, StepRunning)
		logf("Verifying key-only SSH login before disabling passwords...")
		verifyConn, err := sshx.DialKeyOnly(ctx, sshAddr, cfg.Node.Defaults.SSHUser)
		if err != nil {
			setStep(2, StepFailed)
			return nil, fmt.Errorf("ABORTED sshd hardening to prevent lockout — key-only SSH login failed: %w", err)
		}
		_, pingErr := verifyConn.Run(ctx, "echo KEY_AUTH_OK")
		_ = verifyConn.Close()
		if pingErr != nil {
			setStep(2, StepFailed)
			return nil, fmt.Errorf("key-only verification command failed: %w", pingErr)
		}
		logf("Key-only SSH login verified! Applying /etc/ssh/sshd_config.d/00-hardening.conf ...")
		if err := sshClient.WriteFile(ctx, "/etc/ssh/sshd_config.d/00-hardening.conf", []byte(sshdHardeningConfig), 0o644); err != nil {
			setStep(2, StepFailed)
			return nil, err
		}
		if err := sshClient.RunStream(ctx, `sshd -t && (systemctl reload ssh || systemctl reload sshd)`, logLine); err != nil {
			setStep(2, StepFailed)
			return nil, fmt.Errorf("reload sshd failed: %w", err)
		}
		logf("SSH password authentication disabled")
		setStep(2, StepDone)
	} else {
		setStep(2, StepSkipped)
		logf("SSH hardening skipped (disable_password_auth = false)")
	}

	// =========================================================================
	// Step 3: Install apt packages & Docker
	// =========================================================================
	setStep(3, StepRunning)
	basePkgs := []string{
		"ca-certificates", "curl", "gnupg", "git",
		"fail2ban", "certbot", "ipset", "rsyslog", "unattended-upgrades", "jq",
	}
	if params.EnableUFW {
		basePkgs = append(basePkgs, "ufw")
	}
	allPkgs := append(basePkgs, extraPkgs...)
	logf("Installing apt packages: %s", strings.Join(allPkgs, " "))
	aptCmd := fmt.Sprintf(
		"export DEBIAN_FRONTEND=noninteractive TERM=dumb && apt-get update -qq && apt-get install -y -qq -o Dpkg::Use-Pty=0 %s",
		strings.Join(allPkgs, " "),
	)
	if err := sshClient.RunStream(ctx, aptCmd, logLine); err != nil {
		setStep(3, StepFailed)
		return nil, fmt.Errorf("apt-get install failed: %w", err)
	}

	dockerCmd := `if ! command -v docker >/dev/null 2>&1; then curl -fsSL https://get.docker.com | sh; fi && systemctl enable --now docker rsyslog`
	if err := sshClient.RunStream(ctx, dockerCmd, logLine); err != nil {
		setStep(3, StepFailed)
		return nil, fmt.Errorf("docker install failed: %w", err)
	}
	setStep(3, StepDone)

	// =========================================================================
	// Step 4: Configure UFW, Fail2ban & rkn-guard
	// =========================================================================
	setStep(4, StepRunning)
	if params.EnableFail2Ban {
		if err := sshClient.WriteFile(ctx, "/etc/fail2ban/jail.local", []byte(fail2banJailLocal(panelIP)), 0o644); err != nil {
			setStep(4, StepFailed)
			return nil, err
		}
		if err := sshClient.RunStream(ctx, `systemctl enable --now fail2ban && systemctl restart fail2ban`, logLine); err != nil {
			setStep(4, StepFailed)
			return nil, fmt.Errorf("fail2ban setup failed: %w", err)
		}
		logf("Fail2ban active (ignoreip includes %s)", panelIP)
	}

	if params.EnableUFW {
		keepList := params.KeepPorts
		if keepList == nil {
			keepList = cfg.Node.KeepPorts
		}
		validKeep, err := config.ValidatePorts(keepList)
		if err != nil {
			setStep(4, StepFailed)
			return nil, err
		}

		if params.PreserveOpenPorts {
			logf("Scanning existing public listening ports to preserve in UFW...")
			detectCmd := fmt.Sprintf(`python3 - <<'PY'
import re, subprocess
out = subprocess.check_output(["ss", "-H", "-tulpn"], text=True, stderr=subprocess.DEVNULL)
ignore_ports = {22, 443, 53, 68, 546, 5355, %d, %d}
found = {}
for line in out.splitlines():
    parts = line.split()
    if len(parts) < 5:
        continue
    proto, local = parts[0], parts[4]
    if proto not in ("tcp", "udp"):
        continue
    if local.startswith("127.") or local.startswith("[::1]") or local.startswith("::1:") or "%%" in local:
        continue
    m = re.search(r":(\d+)$", local)
    if not m:
        continue
    port = int(m.group(1))
    if port in ignore_ports:
        continue
    if "rw-node" in line or "rw-core" in line:
        continue
    spec = f"{port}/{proto}"
    proc = parts[-1] if "users:" in parts[-1] else ""
    found.setdefault(spec, proc)
for spec in sorted(found):
    print(spec)
PY`, cfg.Node.Defaults.SSHPort, params.NodePort)
			detectedOut, derr := sshClient.Run(ctx, detectCmd)
			if derr != nil {
				logf("Warning: could not auto-detect open ports: %v", derr)
			} else if detectedOut != "" {
				detected := config.ParsePortList(strings.ReplaceAll(detectedOut, "\n", " "))
				logf("Auto-preserving existing open port(s): %s", strings.Join(detected, ", "))
				validKeep, _ = config.ValidatePorts(append(validKeep, detected...))
			} else {
				logf("No additional public listening ports detected")
			}
		}

		var ufwLines []string
		ufwLines = append(ufwLines,
			"set -e",
			"ufw default deny incoming",
			"ufw default allow outgoing",
			fmt.Sprintf("ufw allow %d/tcp", cfg.Node.Defaults.SSHPort),
			"ufw allow 443/tcp",
			fmt.Sprintf("ufw allow from %s to any port %d proto tcp", panelIP, params.NodePort),
		)
		for _, portSpec := range validKeep {
			ufwLines = append(ufwLines, fmt.Sprintf("ufw allow %s", portSpec))
		}
		ufwLines = append(ufwLines, "ufw --force enable")
		if err := sshClient.RunStream(ctx, strings.Join(ufwLines, "\n"), logLine); err != nil {
			setStep(4, StepFailed)
			return nil, fmt.Errorf("UFW configuration failed: %w", err)
		}
		if len(validKeep) > 0 {
			logf("UFW active: %d/tcp, 443/tcp, %d/tcp (%s), keep_ports=%v", cfg.Node.Defaults.SSHPort, params.NodePort, panelIP, validKeep)
		} else {
			logf("UFW active: %d/tcp, 443/tcp, %d/tcp strictly from %s", cfg.Node.Defaults.SSHPort, params.NodePort, panelIP)
		}
	} else {
		logf("UFW firewall skipped (enable_ufw = false)")
	}

	if params.InstallRKNGuard {
		logf("Installing rkn-guard antiscanner (Flecksis/rkn-guard) and whitelisting %s...", panelIP)
		if err := sshClient.RunStream(ctx, "bash -s <<'FRADS_RKN_EOF'\n"+rknGuardInstallScript(panelIP)+"\nFRADS_RKN_EOF", logLine); err != nil {
			setStep(4, StepFailed)
			return nil, fmt.Errorf("rkn-guard setup failed: %w", err)
		}
	}
	setStep(4, StepDone)

	// =========================================================================
	// Step 5: Issue SSL cert & deploy ascii-site
	// =========================================================================
	setStep(5, StepRunning)
	certCmd := fmt.Sprintf(`set -e
if [ ! -f "/etc/letsencrypt/live/%s/fullchain.pem" ]; then
  UFW_ACTIVE=0
  if command -v ufw >/dev/null 2>&1 && ufw status | grep -q "Status: active"; then
    UFW_ACTIVE=1
    ufw allow 80/tcp
    trap 'ufw delete allow 80/tcp >/dev/null 2>&1 || true' EXIT
  fi
  certbot certonly --standalone --non-interactive --agree-tos --register-unsafely-without-email \
    --key-type ecdsa -d %s \
    --pre-hook 'command -v ufw >/dev/null 2>&1 && ufw status | grep -q "Status: active" && ufw allow 80/tcp >/dev/null 2>&1 || true' \
    --post-hook 'command -v ufw >/dev/null 2>&1 && ufw status | grep -q "Status: active" && ufw delete allow 80/tcp >/dev/null 2>&1 || true'
  if [ "$UFW_ACTIVE" = "1" ]; then
    ufw delete allow 80/tcp >/dev/null 2>&1 || true
  fi
else
  echo "Certificate for %s already present, reusing"
fi`, params.Domain, params.Domain, params.Domain)
	if err := sshClient.RunStream(ctx, certCmd, logLine); err != nil {
		setStep(5, StepFailed)
		return nil, fmt.Errorf("certbot failed: %w", err)
	}

	sitePrepCmd := `set -e
mkdir -p /opt/remnanode/certs/xray-ssl /opt/remnanode/ascii-site/certs /etc/letsencrypt/renewal-hooks/deploy
if [ ! -d /opt/remnanode/play.core/.git ]; then
  git clone --depth 1 https://github.com/ertdfgcvb/play.core.git /opt/remnanode/play.core
fi`
	if err := sshClient.RunStream(ctx, sitePrepCmd, logLine); err != nil {
		setStep(5, StepFailed)
		return nil, fmt.Errorf("clone play.core failed: %w", err)
	}

	if err := sshClient.WriteFile(ctx, "/opt/remnanode/play.core/index.html", []byte(asciiSiteIndexHTML), 0o644); err != nil {
		setStep(5, StepFailed)
		return nil, err
	}
	if err := sshClient.WriteFile(ctx, "/opt/remnanode/ascii-site/nginx.conf", []byte(asciiSiteNginxConf(params.Domain)), 0o644); err != nil {
		setStep(5, StepFailed)
		return nil, err
	}
	if err := sshClient.WriteFile(ctx, "/opt/remnanode/ascii-site/docker-compose.yml", []byte(asciiSiteCompose), 0o644); err != nil {
		setStep(5, StepFailed)
		return nil, err
	}
	if err := sshClient.WriteFile(ctx, "/etc/letsencrypt/renewal-hooks/deploy/remnanode.sh", []byte(certbotDeployHook(params.Domain)), 0o755); err != nil {
		setStep(5, StepFailed)
		return nil, err
	}

	startSiteCmd := fmt.Sprintf(`set -e
LINEAGE="/etc/letsencrypt/live/%s"
install -m 644 -T "$LINEAGE/fullchain.pem" /opt/remnanode/certs/xray-ssl/fullchain.pem
install -m 600 -T "$LINEAGE/privkey.pem" /opt/remnanode/certs/xray-ssl/privkey.key
install -m 600 -T "$LINEAGE/privkey.pem" /opt/remnanode/certs/xray-ssl/privkey.pem
install -m 644 -T "$LINEAGE/fullchain.pem" /opt/remnanode/ascii-site/certs/cert.pem
install -m 600 -T "$LINEAGE/privkey.pem" /opt/remnanode/ascii-site/certs/key.pem
cd /opt/remnanode/ascii-site && docker compose up -d
sleep 2
curl -fsSI --resolve %s:8443:127.0.0.1 https://%s:8443/ | head -n 3`, params.Domain, params.Domain, params.Domain)
	if err := sshClient.RunStream(ctx, startSiteCmd, logLine); err != nil {
		setStep(5, StepFailed)
		return nil, fmt.Errorf("ascii-site startup/check failed: %w", err)
	}
	setStep(5, StepDone)

	// =========================================================================
	// Step 6: Configure Remnawave Reality profile, Node & Host
	// =========================================================================
	setStep(6, StepRunning)
	profiles, err := rw.ListConfigProfiles(ctx)
	if err != nil {
		setStep(6, StepFailed)
		return nil, fmt.Errorf("list config profiles: %w", err)
	}

	var profile *remnawave.ConfigProfile
	for i := range profiles {
		if profiles[i].Name == params.ProfileName {
			profile = &profiles[i]
			logf("Reusing existing config profile %q (%s)", profile.Name, profile.UUID)
			break
		}
	}
	if profile == nil {
		kp, err := rw.GenerateX25519(ctx)
		if err != nil {
			setStep(6, StepFailed)
			return nil, fmt.Errorf("generate X25519 keypair: %w", err)
		}
		shortID, err := remnawave.GenerateShortID()
		if err != nil {
			setStep(6, StepFailed)
			return nil, err
		}
		res.PublicKey = kp.PublicKey
		res.ShortID = shortID
		profileCfg := remnawave.BuildRealityProfileConfig(params.InboundTag, params.Domain, params.RealityPath, kp.PrivateKey, shortID)
		profile, err = rw.CreateConfigProfile(ctx, params.ProfileName, profileCfg)
		if err != nil {
			setStep(6, StepFailed)
			return nil, fmt.Errorf("create config profile: %w", err)
		}
		logf("Created Reality profile %q (%s), shortId=%s", profile.Name, profile.UUID, shortID)
	}
	if len(profile.Inbounds) == 0 {
		setStep(6, StepFailed)
		return nil, fmt.Errorf("config profile %q has no inbounds", profile.Name)
	}
	inboundUUID := profile.Inbounds[0].UUID
	res.ProfileUUID = profile.UUID
	res.InboundTag = profile.Inbounds[0].Tag

	if err := rw.AddInboundToSquad(ctx, cfg.Node.Defaults.InternalSquad, inboundUUID); err != nil {
		setStep(6, StepFailed)
		return nil, fmt.Errorf("attach inbound to squad %q: %w", cfg.Node.Defaults.InternalSquad, err)
	}
	logf("Attached inbound %s to squad %q", res.InboundTag, cfg.Node.Defaults.InternalSquad)

	var node *remnawave.Node
	for i := range existingNodes {
		if existingNodes[i].Address == params.IP || existingNodes[i].Name == params.NodeName {
			node = &existingNodes[i]
			logf("Reusing existing node %q (%s, port %d)", node.Name, node.UUID, node.Port)
			if node.Port > 0 && node.Port != params.NodePort {
				logf("Adjusting node port to match existing panel node: %d", node.Port)
				params.NodePort = node.Port
				if params.EnableUFW {
					_ = sshClient.RunStream(ctx, fmt.Sprintf("ufw allow from %s to any port %d proto tcp", panelIP, params.NodePort), logLine)
				}
			}
			break
		}
	}
	if node == nil {
		node, err = rw.CreateNode(ctx, remnawave.CreateNodeReq{
			Name:        params.NodeName,
			Address:     params.IP,
			Port:        params.NodePort,
			CountryCode: params.CountryCode,
			ConfigProfile: remnawave.NodeConfigProfileRef{
				ActiveConfigProfileUUID: profile.UUID,
				ActiveInbounds:          []string{inboundUUID},
			},
		})
		if err != nil {
			setStep(6, StepFailed)
			return nil, fmt.Errorf("create node in Remnawave: %w", err)
		}
		logf("Created node %q (%s) -> %s:%d", node.Name, node.UUID, node.Address, node.Port)
	}
	res.NodeUUID = node.UUID

	existingHosts, err := rw.ListHosts(ctx)
	if err != nil {
		setStep(6, StepFailed)
		return nil, fmt.Errorf("list hosts: %w", err)
	}
	var host *remnawave.Host
	for i := range existingHosts {
		if existingHosts[i].Address == params.IP && !existingHosts[i].IsDisabled {
			host = &existingHosts[i]
			logf("Reusing existing host %q (%s)", host.Remark, host.UUID)
			break
		}
	}
	if host == nil {
		host, err = rw.CreateHost(ctx, remnawave.CreateHostReq{
			Inbound: remnawave.HostInboundRef{
				ConfigProfileUUID:        profile.UUID,
				ConfigProfileInboundUUID: inboundUUID,
			},
			Remark:        params.HostRemark,
			Address:       params.IP,
			Port:          443,
			Fingerprint:   cfg.Node.Defaults.Fingerprint,
			SecurityLayer: "DEFAULT",
		})
		if err != nil {
			setStep(6, StepFailed)
			return nil, fmt.Errorf("create host in Remnawave: %w", err)
		}
		logf("Created host %q (%s)", host.Remark, host.UUID)
	}
	res.HostUUID = host.UUID

	secretKey, err := rw.GetKeygen(ctx)
	if err != nil {
		setStep(6, StepFailed)
		return nil, fmt.Errorf("fetch node SECRET_KEY: %w", err)
	}
	logf("Obtained fresh mTLS SECRET_KEY (%d chars)", len(secretKey))
	setStep(6, StepDone)

	// =========================================================================
	// Step 7: Deploy remnanode & verify online
	// =========================================================================
	setStep(7, StepRunning)
	compose := remnanodeCompose(params.NodePort, secretKey)
	if err := sshClient.WriteFile(ctx, "/opt/remnanode/docker-compose.yml", []byte(compose), 0o600); err != nil {
		setStep(7, StepFailed)
		return nil, err
	}
	if err := sshClient.RunStream(ctx, `cd /opt/remnanode && docker compose up -d`, logLine); err != nil {
		setStep(7, StepFailed)
		return nil, fmt.Errorf("start remnanode failed: %w", err)
	}

	logf("Waiting for panel to connect to %s:%d ...", params.IP, params.NodePort)
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			setStep(7, StepFailed)
			return res, ctx.Err()
		case <-time.After(3 * time.Second):
		}
		n, err := rw.GetNode(ctx, node.UUID)
		if err == nil && n.IsConnected {
			res.NodeConnected = true
			logf("Panel reports node %q is CONNECTED!", n.Name)
			break
		}
		if err == nil && n.LastStatusMessage != "" {
			logf("Still waiting... panel status: %s", n.LastStatusMessage)
		}
	}

	// External HTTPS check against port 443 -> Reality fallback -> ascii-site.
	httpClient := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{ServerName: params.Domain},
		},
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodHead, "https://"+params.Domain+"/", nil)
	if resp, err := httpClient.Do(req); err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			res.FallbackOK = true
			logf("External Reality fallback OK: https://%s/ -> HTTP %d", params.Domain, resp.StatusCode)
		} else {
			logf("External fallback returned HTTP %d", resp.StatusCode)
		}
	} else {
		logf("External fallback probe note: %v", err)
	}

	if !res.NodeConnected {
		setStep(7, StepFailed)
		return res, fmt.Errorf("remnanode started, but panel did not mark node connected within 45s")
	}
	setStep(7, StepDone)
	return res, nil
}

func mergeAuthorizedKeys(existing string, add []string) string {
	seen := make(map[string]struct{})
	var lines []string
	push := func(line string) {
		line = strings.TrimSpace(line)
		if line == "" {
			return
		}
		if _, ok := seen[line]; ok {
			return
		}
		seen[line] = struct{}{}
		lines = append(lines, line)
	}
	for _, l := range strings.Split(existing, "\n") {
		push(l)
	}
	for _, l := range add {
		push(l)
	}
	return strings.Join(lines, "\n") + "\n"
}
