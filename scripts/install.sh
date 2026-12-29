#!/usr/bin/env bash
# LibreCP installer for Debian 12/13 and Ubuntu 22.04/24.04/26.04.
#
# Usage:
#   sudo bash scripts/install.sh
#   sudo LIBRECP_DOMAIN=panel.example.com LIBRECP_ACME_EMAIL=you@example.com bash scripts/install.sh
#
# Environment options:
#   LIBRECP_DOMAIN             Optional FQDN for the panel. When set, Caddy terminates HTTPS
#                              and reverse-proxies to 127.0.0.1:8080.
#   LIBRECP_ACME_EMAIL         Optional Let's Encrypt account email for that site.
#   LIBRECP_VERSION            Release to download (default: latest; or a tag such as 0.45.0).
#   LIBRECP_BIN                Install this local binary instead of downloading a release.
#   LIBRECP_SKIP_DOCKER=1      Do not apt-install Docker / Compose.
#   LIBRECP_SKIP_PHP=1         Do not apt-install PHP-FPM and common extensions.
#   LIBRECP_SKIP_CADDY=1       Do not apt-install Caddy.
#   LIBRECP_SKIP_DNS=1         Do not apt-install BIND.
#   LIBRECP_SKIP_DATABASES=1   Do not apt-install MariaDB / PostgreSQL.
#   LIBRECP_SKIP_PACKAGES=1    Skip all optional feature package installation.

set -Eeuo pipefail

REPO="shafiqnoorzai/librecp"
DOMAIN="${LIBRECP_DOMAIN:-}"
ACME_EMAIL="${LIBRECP_ACME_EMAIL:-}"
ENV_FILE="/etc/librecp/librecp.env"
UNIT_FILE="/etc/systemd/system/librecp.service"
CADDYFILE="/etc/caddy/Caddyfile"
CADDY_SITES="/etc/caddy/librecp"
BIND_CONF_LOCAL="/etc/bind/named.conf.local"
BIND_INCLUDE_LINE='include "/etc/bind/librecp/zones.conf";'
BIND_CONF_DIR="/etc/bind/librecp"
BIND_ZONES_DIR="/var/lib/bind/librecp"

log()  { printf '\033[1;36m==>\033[0m %s\n' "$*"; }
ok()   { printf '\033[1;32m  ok\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m  warn\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31m  error\033[0m %s\n' "$*" >&2; exit 1; }
trap 'die "installer stopped unexpectedly at line ${LINENO}"' ERR

usage() {
  cat <<'EOF'
LibreCP installer for Debian 12/13 and Ubuntu 22.04/24.04/26.04.

Usage:
  sudo bash scripts/install.sh
  sudo LIBRECP_DOMAIN=panel.example.com LIBRECP_ACME_EMAIL=you@example.com bash scripts/install.sh

Environment options:
  LIBRECP_DOMAIN             Optional FQDN for the panel. When set, Caddy terminates HTTPS
                             and reverse-proxies to 127.0.0.1:8080.
  LIBRECP_ACME_EMAIL         Optional Let's Encrypt account email for that site.
  LIBRECP_VERSION            Release to download (default: latest; or a tag such as 0.45.0).
  LIBRECP_BIN                Install this local binary instead of downloading a release.
  LIBRECP_SKIP_DOCKER=1      Do not apt-install Docker / Compose.
  LIBRECP_SKIP_PHP=1         Do not apt-install PHP-FPM and common extensions.
  LIBRECP_SKIP_CADDY=1       Do not apt-install Caddy.
  LIBRECP_SKIP_DNS=1         Do not apt-install BIND.
  LIBRECP_SKIP_DATABASES=1   Do not apt-install MariaDB / PostgreSQL.
  LIBRECP_SKIP_PACKAGES=1    Skip all optional feature package installation.

Runtime configuration for the panel is written to /etc/librecp/librecp.env.
EOF
}

if [ "${1:-}" = "--help" ] || [ "${1:-}" = "-h" ]; then
  usage
  exit 0
fi

[ "$(id -u)" -eq 0 ] || die "run the installer as root (sudo bash $0)"
[ -r /etc/os-release ] || die "cannot read /etc/os-release"
# shellcheck disable=SC1091
. /etc/os-release
# Note: /etc/os-release defines VERSION, VERSION_ID, etc. Keep the requested
# LibreCP release in its own variable so os-release cannot overwrite it.
# Default to GitHub's "latest release" download URL so the installer does not
# need a code change for every release.
REQUESTED_VERSION="${LIBRECP_VERSION:-latest}"
if [ "$REQUESTED_VERSION" = "latest" ]; then
  RELEASE_LABEL="latest"
  RELEASE_TEXT="latest release"
else
  [[ "$REQUESTED_VERSION" =~ ^[A-Za-z0-9._-]+$ ]] || die "LIBRECP_VERSION must be 'latest' or a version like 0.45.0 (got: ${REQUESTED_VERSION})"
  RELEASE_LABEL="v${REQUESTED_VERSION}"
  RELEASE_TEXT="release ${RELEASE_LABEL}"
fi
case "${ID:-}" in
  debian|ubuntu) ;;
  *) die "LibreCP targets Debian and Ubuntu; detected ${PRETTY_NAME:-unknown OS}" ;;
esac
[ -d /run/systemd/system ] || die "systemd is required (LibreCP runs as the librecp.service unit)"

case "$(uname -m)" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) die "unsupported architecture $(uname -m); releases exist for amd64 and arm64" ;;
esac

log "Installing LibreCP (${RELEASE_TEXT}) on ${PRETTY_NAME} (${ARCH})"

# ---------------------------------------------------------------------------
# 1. Base tools
# ---------------------------------------------------------------------------
log "Installing base utilities"
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq ca-certificates curl openssl tar gzip gnupg iproute2 >/dev/null

# ---------------------------------------------------------------------------
# 2. Optional feature packages (Docker, Caddy, BIND, MariaDB, PostgreSQL)
# ---------------------------------------------------------------------------
if [ "${LIBRECP_SKIP_PACKAGES:-0}" != "1" ]; then
  if [ "${LIBRECP_SKIP_DOCKER:-0}" != "1" ]; then
    log "Docker Engine and Compose"
    # Debian 13 splits the CLI into docker-cli; docker.io only Recommends it, so
    # install it explicitly. Ubuntu's docker.io already contains the CLI.
    DOCKER_PKGS="docker.io"
    if [ "${ID:-}" = "debian" ]; then DOCKER_PKGS="docker.io docker-cli"; fi
    if ! command -v docker >/dev/null 2>&1; then
      if apt-get install -y -qq $DOCKER_PKGS >/dev/null; then
        ok "installed ${DOCKER_PKGS}"
      else
        warn "could not install ${DOCKER_PKGS} from apt"
      fi
    else
      ok "Docker CLI already installed"
    fi
    # Covers an earlier run that installed docker.io before the CLI was available.
    if ! command -v docker >/dev/null 2>&1 && [ "${ID:-}" = "debian" ]; then
      if apt-get install -y -qq docker-cli >/dev/null; then ok "installed docker-cli"; fi
    fi
    if command -v docker >/dev/null 2>&1; then
      if docker compose version >/dev/null 2>&1; then
        ok "Docker Compose plugin already installed"
      else
        case "${ID:-}" in
          debian) COMPOSE_PKGS="docker-compose docker-compose-v2" ;;
          *) COMPOSE_PKGS="docker-compose-v2 docker-compose" ;;
        esac
        COMPOSE_INSTALLED=0
        for pkg in $COMPOSE_PKGS; do
          if apt-get install -y -qq "$pkg" >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
            ok "installed the Docker Compose plugin (${pkg})"
            COMPOSE_INSTALLED=1
            break
          fi
        done
        if [ "$COMPOSE_INSTALLED" != "1" ]; then
          warn "Docker Compose plugin is missing; on Debian install docker-compose, on Ubuntu install docker-compose-v2, then re-run"
        fi
      fi
    else
      warn "Docker CLI is still not on PATH. On Debian 13: apt-get install docker.io docker-cli; on Ubuntu: apt-get install docker.io"
    fi
  fi

  if [ "${LIBRECP_SKIP_PHP:-0}" != "1" ]; then
    log "PHP-FPM and common extensions"
    if ! command -v php >/dev/null 2>&1; then
      if apt-get install -y -qq php-fpm php-cli php-mysql php-curl php-mbstring php-xml php-zip php-gd php-intl php-bcmath php-sqlite3 >/dev/null; then
        ok "installed PHP-FPM and common extensions"
      else
        warn "could not install PHP-FPM packages from apt"
      fi
    else
      ok "PHP already installed"
    fi
    FPM_UNITS=$(systemctl list-unit-files 'php*-fpm.service' --no-legend 2>/dev/null | awk '{print $1}' || true)
    if [ -z "$FPM_UNITS" ]; then
      warn "no php*-fpm.service unit found; PHP sites will not work until php-fpm is installed"
    else
      for unit in $FPM_UNITS; do
        if systemctl enable --now "$unit" >/dev/null 2>&1 || systemctl start "$unit" >/dev/null 2>&1; then
          ok "PHP-FPM active (${unit})"
        else
          warn "could not start ${unit}"
        fi
      done
    fi
  fi

  if [ "${LIBRECP_SKIP_CADDY:-0}" != "1" ]; then
    log "Caddy web server"
    if ! command -v caddy >/dev/null 2>&1; then
      if apt-get install -y -qq caddy >/dev/null; then ok "installed caddy"; else warn "could not install caddy from apt; install it from caddyserver.com and re-run"; fi
    else
      ok "Caddy already installed"
    fi
  fi

  if [ "${LIBRECP_SKIP_DNS:-0}" != "1" ]; then
    log "BIND 9 DNS server"
    if ! command -v named-checkzone >/dev/null 2>&1; then
      if apt-get install -y -qq bind9 bind9-utils bind9-dnsutils >/dev/null; then ok "installed BIND 9"; else warn "could not install bind9 from apt"; fi
    else
      ok "BIND tools already installed"
    fi
  fi

  if [ "${LIBRECP_SKIP_DATABASES:-0}" != "1" ]; then
    log "MariaDB and PostgreSQL"
    if ! command -v mariadb >/dev/null 2>&1 && ! command -v mysql >/dev/null 2>&1; then
      if apt-get install -y -qq mariadb-server mariadb-client >/dev/null; then ok "installed MariaDB"; else warn "could not install mariadb-server"; fi
    else
      ok "MariaDB / MySQL client already installed"
    fi
    if ! command -v psql >/dev/null 2>&1; then
      if apt-get install -y -qq postgresql postgresql-client >/dev/null; then ok "installed PostgreSQL"; else warn "could not install postgresql"; fi
    else
      ok "PostgreSQL client already installed"
    fi
  fi
fi

if command -v systemctl >/dev/null 2>&1; then
  for svc in docker mariadb postgresql named caddy; do
    if systemctl list-unit-files "${svc}.service" >/dev/null 2>&1; then
      systemctl enable --now "${svc}.service" >/dev/null 2>&1 || systemctl enable --now "${svc}" >/dev/null 2>&1 || warn "could not start ${svc}.service; start it manually"
    fi
  done
fi

# ---------------------------------------------------------------------------
# 3. Install the binary
# ---------------------------------------------------------------------------
log "Installing the LibreCP binary"
TMPDIR_DL="$(mktemp -d)"
cleanup() { rm -rf "$TMPDIR_DL"; }
trap cleanup EXIT
BIN_SRC=""
if [ -n "${LIBRECP_BIN:-}" ] && [ -x "${LIBRECP_BIN}" ]; then
  BIN_SRC="${LIBRECP_BIN}"
  ok "using local binary ${BIN_SRC}"
elif [ -x "$(dirname "$0")/../bin/librecp" ]; then
  BIN_SRC="$(cd "$(dirname "$0")/.." && pwd)/bin/librecp"
  ok "using checkout binary ${BIN_SRC}"
else
  ASSET="librecp-linux-${ARCH}.tar.gz"
  if [ "$RELEASE_LABEL" = "latest" ]; then
    URL="https://github.com/${REPO}/releases/latest/download"
    log "Downloading ${ASSET} from the latest GitHub release"
  else
    URL="https://github.com/${REPO}/releases/download/${RELEASE_LABEL}"
    log "Downloading ${ASSET} from GitHub release ${RELEASE_LABEL}"
  fi
  curl -fsSL "${URL}/${ASSET}" -o "${TMPDIR_DL}/${ASSET}" || die "download failed: ${URL}/${ASSET}. Set LIBRECP_BIN or build with 'make release'."
  if curl -fsSL "${URL}/checksums.txt" -o "${TMPDIR_DL}/checksums.txt"; then
    ( cd "$TMPDIR_DL" && grep "  ${ASSET}\$" checksums.txt | sha256sum -c - >/dev/null ) || die "checksum verification failed for ${ASSET}"
    ok "checksum verified"
  else
    warn "checksums.txt not found in the release; skipping checksum verification"
  fi
  tar -xzf "${TMPDIR_DL}/${ASSET}" -C "${TMPDIR_DL}"
  BIN_SRC="${TMPDIR_DL}/librecp"
  [ -x "$BIN_SRC" ] || die "downloaded archive did not contain a librecp binary"
fi
install -m 0755 "$BIN_SRC" /usr/local/bin/librecp
ok "binary installed at /usr/local/bin/librecp ($(/usr/local/bin/librecp version))"

# ---------------------------------------------------------------------------
# 4. Directories, environment file, systemd unit
# ---------------------------------------------------------------------------
log "Creating service directories and configuration"
mkdir -p /etc/librecp /var/lib/librecp /var/www/librecp "$CADDY_SITES" "$BIND_CONF_DIR" "$BIND_ZONES_DIR"
chmod 0700 /var/lib/librecp /etc/librecp

if [ ! -f "$ENV_FILE" ]; then
  PANEL_ADDR=":8080"
  if [ -n "$DOMAIN" ]; then PANEL_ADDR="127.0.0.1:8080"; fi
  cat >"$ENV_FILE" <<EOF
# LibreCP runtime configuration. Restart the service after editing:
#   systemctl restart librecp
LIBRECP_ADDR=${PANEL_ADDR}
LIBRECP_DATA_DIR=/var/lib/librecp
LIBRECP_WEB_ROOT=/var/www/librecp
LIBRECP_CADDYFILE=/etc/caddy/Caddyfile
LIBRECP_CADDY_SITES_DIR=/etc/caddy/librecp
LIBRECP_DNS_ZONES_DIR=/var/lib/bind/librecp
LIBRECP_DNS_CONF_DIR=/etc/bind/librecp
LIBRECP_DOCKER_BIN=docker
LIBRECP_MAIL_CONTAINER=librecp-mail
EOF
  chmod 0640 "$ENV_FILE"
  ok "wrote ${ENV_FILE}"
else
  ok "kept existing ${ENV_FILE}"
fi

cat >"$UNIT_FILE" <<'EOF'
[Unit]
Description=LibreCP server control panel
Documentation=https://github.com/shafiqnoorzai/librecp
After=network-online.target docker.service caddy.service mariadb.service postgresql.service named.service
Wants=network-online.target

[Service]
Type=simple
User=root
WorkingDirectory=/var/lib/librecp
EnvironmentFile=-/etc/librecp/librecp.env
ExecStart=/usr/local/bin/librecp serve
Restart=always
RestartSec=3
TimeoutStopSec=20
KillSignal=SIGTERM
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
EOF
chmod 0644 "$UNIT_FILE"
systemctl daemon-reload
ok "installed ${UNIT_FILE}"

# ---------------------------------------------------------------------------
# 5. Caddy integration: import our snippet directory from the main Caddyfile
# ---------------------------------------------------------------------------
if command -v caddy >/dev/null 2>&1; then
  log "Wiring LibreCP site snippets into Caddy"
  CADDY_BACKUP=""
  CADDY_CREATED=0
  if [ -f "$CADDYFILE" ]; then
    CADDY_BACKUP="${CADDYFILE}.librecp.bak"
    [ -f "$CADDY_BACKUP" ] || cp -a "$CADDYFILE" "$CADDY_BACKUP"
  else
    CADDY_CREATED=1
    printf '# Caddyfile\n' >"$CADDYFILE"
  fi
  if ! grep -qF "import ${CADDY_SITES}/*.caddy" "$CADDYFILE"; then
    printf '\n# LibreCP managed websites (written by the panel)\nimport %s/*.caddy\n' "$CADDY_SITES" >>"$CADDYFILE"
  fi
  if caddy validate --config "$CADDYFILE" --adapter caddyfile >/dev/null 2>&1; then
    ok "Caddyfile is valid and imports ${CADDY_SITES}/*.caddy"
  else
    warn "Caddy rejected the updated Caddyfile; restoring the previous version"
    if [ -n "$CADDY_BACKUP" ] && [ -f "$CADDY_BACKUP" ]; then cp -a "$CADDY_BACKUP" "$CADDYFILE"; elif [ "$CADDY_CREATED" = "1" ]; then rm -f "$CADDYFILE"; fi
  fi
  systemctl is-active --quiet caddy 2>/dev/null && (systemctl reload caddy >/dev/null 2>&1 || warn "could not reload caddy")
else
  warn "Caddy is not installed; website management will report a missing web server until it is installed"
fi

# ---------------------------------------------------------------------------
# 6. BIND integration: include our single generated zones.conf
# ---------------------------------------------------------------------------
if command -v named-checkconf >/dev/null 2>&1; then
  log "Wiring the LibreCP zone include into BIND"
  [ -f "${BIND_CONF_DIR}/zones.conf" ] || printf '// Managed by LibreCP. Zones appear here after you apply DNS in the panel.\n' >"${BIND_CONF_DIR}/zones.conf"
  BIND_BACKUP="${BIND_CONF_LOCAL}.librecp.bak"
  BIND_CREATED=0
  if [ -f "$BIND_CONF_LOCAL" ]; then
    [ -f "$BIND_BACKUP" ] || cp -a "$BIND_CONF_LOCAL" "$BIND_BACKUP"
  else
    BIND_CREATED=1
    mkdir -p "$(dirname "$BIND_CONF_LOCAL")"
    printf '// Local BIND configuration\n' >"$BIND_CONF_LOCAL"
  fi
  if ! grep -qF "$BIND_INCLUDE_LINE" "$BIND_CONF_LOCAL"; then
    printf '\n// LibreCP DNS zones\n%s\n' "$BIND_INCLUDE_LINE" >>"$BIND_CONF_LOCAL"
  fi
  if named-checkconf >/dev/null 2>&1; then
    ok "BIND configuration is valid and includes ${BIND_CONF_DIR}/zones.conf"
  else
    warn "named-checkconf rejected the updated configuration; restoring the previous named.conf.local"
    if [ -f "$BIND_BACKUP" ]; then cp -a "$BIND_BACKUP" "$BIND_CONF_LOCAL"; elif [ "$BIND_CREATED" = "1" ]; then rm -f "$BIND_CONF_LOCAL"; fi
  fi
  chmod 0755 "$BIND_CONF_DIR" "$BIND_ZONES_DIR"
  if systemctl is-active --quiet named 2>/dev/null || systemctl is-active --quiet bind9 2>/dev/null; then
    systemctl reload named >/dev/null 2>&1 || systemctl reload bind9 >/dev/null 2>&1 || warn "could not reload BIND; restart named manually"
  fi
else
  warn "BIND is not installed; DNS records can still be edited and exported as zone files"
fi

# ---------------------------------------------------------------------------
# 7. Start LibreCP
# ---------------------------------------------------------------------------
log "Starting librecp.service"
systemctl enable librecp >/dev/null 2>&1 || true
if ! systemctl restart librecp; then
  die "librecp.service failed to start. Inspect logs with: journalctl -u librecp -n 80 --no-pager"
fi

# Resolve the listen address/port from the environment file for health checks and proxy setup.
ADDR_LINE="$(grep -E '^LIBRECP_ADDR=' "$ENV_FILE" | tail -n 1 | cut -d= -f2- || true)"
ADDR_LINE="${ADDR_LINE:-:8080}"
PORT="${ADDR_LINE##*:}"
case "$PORT" in ''|*[!0-9]*) PORT=8080 ;; esac
if [[ "$ADDR_LINE" == :* ]]; then
  PROXY_TARGET="127.0.0.1:${PORT}"
elif [[ "$ADDR_LINE" == 0.0.0.0:* ]]; then
  PROXY_TARGET="127.0.0.1:${ADDR_LINE##*:}"
else
  PROXY_TARGET="$ADDR_LINE"
fi

HEALTHY=0
for _ in $(seq 1 30); do
  if curl -fsS "http://127.0.0.1:${PORT}/api/health" >/dev/null 2>&1; then HEALTHY=1; break; fi
  sleep 1
done
if [ "$HEALTHY" = "1" ]; then
  ok "LibreCP is healthy on 127.0.0.1:${PORT}"
else
  warn "LibreCP did not answer its health check yet. Inspect logs with: journalctl -u librecp -n 80 --no-pager"
fi

# ---------------------------------------------------------------------------
# 8. Optional: HTTPS reverse proxy for the panel itself
# ---------------------------------------------------------------------------
ACCESS_URL="http://$(hostname -I 2>/dev/null | awk '{print $1}'):${PORT}"
if [ -n "$DOMAIN" ]; then
  DOMAIN="${DOMAIN#http://}"; DOMAIN="${DOMAIN#https://}"; DOMAIN="${DOMAIN%%/*}"
  if command -v caddy >/dev/null 2>&1; then
    log "Configuring Caddy HTTPS reverse proxy for ${DOMAIN}"
    PANEL_SNIPPET="${CADDY_SITES}/panel.caddy"
    {
      printf '# LibreCP panel reverse proxy (not managed by the panel itself)\n%s {\n' "$DOMAIN"
      if [ -n "$ACME_EMAIL" ]; then printf '\ttls %s\n' "$ACME_EMAIL"; fi
      printf '\treverse_proxy %s\n}\n' "$PROXY_TARGET"
    } >"$PANEL_SNIPPET"
    if caddy validate --config "$CADDYFILE" --adapter caddyfile >/dev/null 2>&1; then
      systemctl reload caddy >/dev/null 2>&1 || systemctl restart caddy >/dev/null 2>&1 || warn "could not reload caddy"
      ok "panel will be served at https://${DOMAIN} once DNS points here and ports 80/443 are open"
      ACCESS_URL="https://${DOMAIN}"
    else
      warn "Caddy rejected the panel snippet; removing ${PANEL_SNIPPET}"
      rm -f "$PANEL_SNIPPET"
    fi
  else
    warn "LIBRECP_DOMAIN was set but Caddy is not installed; configure your own reverse proxy to ${PROXY_TARGET}"
  fi
fi

# ---------------------------------------------------------------------------
# 9. Summary
# ---------------------------------------------------------------------------
INSTALLED_VERSION="$(/usr/local/bin/librecp version 2>/dev/null || echo 'LibreCP')"
cat <<EOF

${INSTALLED_VERSION} is installed.

  Panel URL    ${ACCESS_URL}
  First visit  open the URL in a browser and create the administrator account (setup happens once)
  Service      systemctl status librecp    |    journalctl -u librecp -f
  Config       ${ENV_FILE}
  Data         /var/lib/librecp
  Websites     /var/www/librecp
  Diagnostics  librecp doctor

Recommended next steps:
  * Point a domain at this server and re-run with LIBRECP_DOMAIN=panel.example.com for automatic HTTPS,
    or keep the port open only to trusted IPs.
  * Open firewall ports 80 and 443 for websites. Open 8080 only if you are not using a domain.
  * For email, also allow 25/tcp, 143/tcp, 465/tcp, 587/tcp and 993/tcp and set a PTR record.
  * Mail data and backups live under /var/lib/librecp. Back both up off the server.
EOF
