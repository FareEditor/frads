package deploy

import "fmt"

const sshdHardeningConfig = `PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin prohibit-password
X11Forwarding no
MaxAuthTries 3
LoginGraceTime 20
`

func fail2banJailLocal(panelIP string) string {
	return fmt.Sprintf(`[DEFAULT]
backend = systemd
bantime = 1h
findtime = 10m
maxretry = 4
ignoreip = 127.0.0.1/8 ::1 %s

[sshd]
enabled = true
`, panelIP)
}

const asciiSiteIndexHTML = `<!DOCTYPE html>
<html lang="en">
<head>
	<meta charset="utf-8">
	<meta name="viewport" content="width=device-width, initial-scale=1.0">
	<title>Slime Dish</title>
	<style>
		html, body {
			margin: 0;
			padding: 0;
			width: 100%;
			height: 100%;
			overflow: hidden;
			background: #000000;
			color: #ffffff;
			line-height: 1.2;
			font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace;
		}
		canvas {
			display: block;
			width: 100vw;
			height: 100vh;
			background: #000000;
		}
	</style>
	<script type="importmap">
		{
			"imports": {
				"@ertdfgcvb/play"            : "./src/run.js",
				"@ertdfgcvb/play/renderers/" : "./src/renderers/",
				"@ertdfgcvb/play/"           : "./src/modules/"
			}
		}
	</script>
</head>
<body>
	<canvas id="stage" aria-hidden="true"></canvas>
	<script type="module">
		import { run } from '@ertdfgcvb/play'

		const raw = decodeURIComponent(location.search.slice(1)).replace(/[^a-zA-Z0-9_/-]/g, '')
		const name = raw || 'contributed/slime_dish'
		const canvas = document.getElementById('stage')

		await run('./src/programs/' + name + '.js', {
			element         : canvas,
			renderer        : 'canvas',
			backgroundColor : '#000000',
		})
	</script>
</body>
</html>
`

func asciiSiteNginxConf(domain string) string {
	return fmt.Sprintf(`server {
    listen 127.0.0.1:8443 ssl;
    listen [::1]:8443 ssl;
    http2 on;

    server_name %s localhost _;

    ssl_certificate     /etc/nginx/certs/cert.pem;
    ssl_certificate_key /etc/nginx/certs/key.pem;
    ssl_protocols       TLSv1.2 TLSv1.3;

    root /usr/share/nginx/html;
    index index.html;

    location / {
        try_files $uri $uri/ /index.html;
    }
}
`, domain)
}

const asciiSiteCompose = `services:
  ascii-site:
    image: nginx:alpine
    container_name: ascii-site
    restart: unless-stopped
    network_mode: host
    volumes:
      - ../play.core:/usr/share/nginx/html:ro
      - ./nginx.conf:/etc/nginx/conf.d/default.conf:ro
      - ./certs:/etc/nginx/certs:ro
`

func certbotDeployHook(domain string) string {
	return fmt.Sprintf(`#!/bin/sh
set -e

LINEAGE="/etc/letsencrypt/live/%s"
DEST="/opt/remnanode/certs/xray-ssl"

# Only act when this particular certificate was renewed.
[ "$RENEWED_LINEAGE" = "$LINEAGE" ] || exit 0

install -m 644 -T "$LINEAGE/fullchain.pem" "$DEST/fullchain.pem"
install -m 600 -T "$LINEAGE/privkey.pem" "$DEST/privkey.key"
install -m 600 -T "$LINEAGE/privkey.pem" "$DEST/privkey.pem"

# Xray loads certificates on startup.
docker restart remnanode >/dev/null 2>&1 || true

# ascii-site (camouflage target on 127.0.0.1:8443)
SITE="/opt/remnanode/ascii-site/certs"
install -m 644 -T "$LINEAGE/fullchain.pem" "$SITE/cert.pem"
install -m 600 -T "$LINEAGE/privkey.pem" "$SITE/key.pem"
docker exec ascii-site nginx -s reload >/dev/null 2>&1 || true
`, domain)
}

func remnanodeCompose(nodePort int, secretKey string) string {
	return fmt.Sprintf(`services:
  remnanode:
    container_name: remnanode
    hostname: remnanode
    image: remnawave/node:latest
    network_mode: host
    restart: always
    cap_add:
      - NET_ADMIN
    ulimits:
      nofile:
        soft: 1048576
        hard: 1048576
    environment:
      - NODE_PORT=%d
      - SECRET_KEY="%s"
    volumes:
      - ./certs/xray-ssl:/var/lib/remnawave/configs/xray/ssl:ro
`, nodePort, secretKey)
}

func rknGuardInstallScript(panelIP string) string {
	return fmt.Sprintf(`set -euo pipefail

BIN=/usr/local/bin/rkn-guard
REPO="Flecksis/rkn-guard"
BASE="https://github.com/${REPO}/releases/latest/download"
SOURCES_FILE="/var/lib/rkn-guard/sources.json"

case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  armv7l|armv6l) arch=arm ;;
  i386|i686) arch=386 ;;
  *) echo "Unsupported arch: $(uname -m)" >&2; exit 1 ;;
esac

if [ ! -x "$BIN" ]; then
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  asset="rkn-guard-linux-${arch}"
  echo "Downloading ${asset} from ${REPO}..."
  curl -fsSL --retry 2 --connect-timeout 15 -o "$tmp/checksums.txt" "${BASE}/checksums.txt"
  curl -fsSL --retry 2 --connect-timeout 15 -o "$tmp/${asset}" "${BASE}/${asset}"
  expected=$(awk -v f="$asset" '$2 == f || $2 == "*" f { print $1; exit }' "$tmp/checksums.txt")
  [ -n "$expected" ] || { echo "Asset ${asset} not found in checksums.txt" >&2; exit 1; }
  actual=$(sha256sum "$tmp/${asset}" | awk '{ print $1 }')
  [ "$actual" = "$expected" ] || { echo "SHA256 mismatch for ${asset}" >&2; exit 1; }
  install -m 755 "$tmp/${asset}" "$BIN"
  "$BIN" --version || true
fi

# Install manager script + rkn shortcut so interactive menu & updates work cleanly.
if [ ! -x /opt/rkn-guard-manager.sh ]; then
  curl -fsSL --retry 2 --connect-timeout 15 -o /opt/rkn-guard-manager.sh "https://raw.githubusercontent.com/${REPO}/master/install.sh" && chmod 755 /opt/rkn-guard-manager.sh || true
  ln -sf /opt/rkn-guard-manager.sh /usr/local/bin/rkn || true
fi

mkdir -p /var/lib/rkn-guard

if "$BIN" firewall-select auto >/dev/null 2>&1; then
  FW_MODE=$("$BIN" firewall-select auto)
  echo "rkn-guard firewall mode: ${FW_MODE}"
  "$BIN" full \
    -u https://raw.githubusercontent.com/shadow-netlab/traffic-guard-lists/refs/heads/main/public/government_networks.list \
    -u https://raw.githubusercontent.com/shadow-netlab/traffic-guard-lists/refs/heads/main/public/antiscanner.list \
    -u https://raw.githubusercontent.com/shadow-netlab/traffic-guard-lists/refs/heads/main/public/skipa.list \
    -u https://raw.githubusercontent.com/C24Be/AS_Network_List/main/blacklists/blacklist.txt \
    -u https://raw.githubusercontent.com/tread-lightly/CyberOK_Skipa_ips/main/lists/skipa_cidr.txt \
    --enable-logging --firewall "$FW_MODE" --managed-lists --sources-file "$SOURCES_FILE"

  echo "Adding panel IP %s to rkn-guard exceptions..."
  if ! "$BIN" exceptions list 2>/dev/null | grep -qF "%s"; then
    "$BIN" exceptions add "%s"
  fi
  "$BIN" firewall-status || true

  # Daily automatic blocklist update timer
  cat <<'UNIT' > /etc/systemd/system/rkn-guard-update.service
[Unit]
Description=rkn-guard subnet list update
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
ExecStart=/usr/local/bin/rkn-guard update -u https://raw.githubusercontent.com/shadow-netlab/traffic-guard-lists/refs/heads/main/public/government_networks.list -u https://raw.githubusercontent.com/shadow-netlab/traffic-guard-lists/refs/heads/main/public/antiscanner.list -u https://raw.githubusercontent.com/shadow-netlab/traffic-guard-lists/refs/heads/main/public/skipa.list -u https://raw.githubusercontent.com/C24Be/AS_Network_List/main/blacklists/blacklist.txt -u https://raw.githubusercontent.com/tread-lightly/CyberOK_Skipa_ips/main/lists/skipa_cidr.txt --managed-lists --sources-file /var/lib/rkn-guard/sources.json
SuccessExitStatus=2
UNIT
  cat <<'UNIT' > /etc/systemd/system/rkn-guard-update.timer
[Unit]
Description=Daily rkn-guard subnet list update

[Timer]
OnCalendar=*-*-* 06:00:00
RandomizedDelaySec=10m
Persistent=true

[Install]
WantedBy=timers.target
UNIT
  systemctl daemon-reload
  systemctl enable --now rkn-guard-update.timer
else
  # Fallback for legacy rkn-guard CLI binaries already installed on the host.
  "$BIN" install
  python3 -c '
p = "/etc/ufw/before.rules"
s = open(p).read()
rule = "-A SCANNERS-BLOCK -s %s/32 -j RETURN\n"
anchor = "-A SCANNERS-BLOCK -m conntrack --ctstate ESTABLISHED,RELATED -j RETURN\n"
assert anchor in s, "SCANNERS-BLOCK anchor not found in /etc/ufw/before.rules"
if rule not in s:
    s = s.replace(anchor, anchor + rule, 1)
    open(p, "w").write(s)
'
  ufw reload
  "$BIN" status || true
fi
`, panelIP, panelIP, panelIP, panelIP)
}
