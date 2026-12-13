# FRADS — Fuck RKN Auto Deploying Script

Single-binary Go TUI (**Bubble Tea v2**) for deploying hardened **Remnawave v3** Reality nodes on Debian/Ubuntu servers.

## What It Does

1. **Pre-flight checks**: verifies Remnawave API reachability, resolves the panel's egress IP, and verifies that the node's domain resolves to the target VPS IP before touching Let's Encrypt.
2. **Safe SSH hardening**: installs all keys from `node.ssh_keys`, opens a fresh **key-only** SSH connection to prove key auth works, and only then disables password login (`/etc/ssh/sshd_config.d/00-hardening.conf`).
3. **System & Docker**: installs core packages + `node.extra_packages` via `apt`, plus Docker.
4. **Firewall & Anti-scanner**: configures UFW (`22`, `443`, and `<node_port>` strictly from the panel IP), `fail2ban` (`ignoreip` includes panel IP), and `rkn-guard` with a `SCANNERS-BLOCK` `RETURN` whitelist rule for the panel IP.
5. **TLS & Camouflage**: issues an ECDSA Let's Encrypt certificate via `certbot --standalone` (opening port 80 temporarily via pre/post hooks), deploys `play.core` + `ascii-site` (`nginx:alpine`, HTTP/2 on `127.0.0.1:8443`), and installs the Certbot deploy hook.
6. **Remnawave Reality provisioning**: generates an X25519 keypair + `shortId`, creates a `VLESS + XHTTP + Reality` config profile, attaches its inbound to `Default-Squad`, creates the Node & Host, and fetches a fresh mTLS `SECRET_KEY`.
7. **Node deploy & verify**: starts `remnawave/node:latest`, waits for the panel to report `isConnected = true`, and checks external HTTPS fallback on port `443`.

## Configuration (`$HOME/.config/frads.yml`)

```yaml
panel:
  url: https://prx.mistoneeer.art
  api_token: "<remnawave-api-token>"
  public_ip: 79.120.11.22 # optional; auto-resolved from panel.url if omitted

node:
  ssh_keys:
    - ~/.ssh/id_ed25519.pub
  extra_packages:
    - htop
    - tmux
  defaults:
    ssh_user: root
    ssh_port: 22
    node_port: 6767
    reality_path: /api/v2/feed
    fingerprint: firefox
    camouflage: ascii-site
    internal_squad: Default-Squad
    install_rkn_guard: true
    enable_fail2ban: true
    disable_password_auth: true
  extra: {}
```

## Build & Run

```bash
go build -o frads ./cmd/frads
./frads
```

Flags:
- `--config <path>` — override config path (default `~/.config/frads.yml`)
- `--init-config` — generate a starter `frads.yml`
- `--check` — validate config, SSH keys, and Remnawave API connection
- `--version` — print version
