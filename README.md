# LibreCP

**A modern server control panel for Debian and Ubuntu.** App store, websites, file manager, Docker, email, DNS, domains, databases and backups in one focused, single-binary panel.

[![CI](https://github.com/shafiqnoorzai/librecp/actions/workflows/ci.yml/badge.svg)](https://github.com/shafiqnoorzai/librecp/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/shafiqnoorzai/librecp)](https://github.com/shafiqnoorzai/librecp/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-16837a.svg)](LICENSE)
[![Go 1.24+](https://img.shields.io/badge/Go-1.24%2B-0b1e2b.svg)](go.mod)

![LibreCP dashboard](docs/screenshots/dashboard.png)

LibreCP is for people who run a VPS and want a clean control panel without giving up the real Linux tools underneath. It writes and validates Caddy site configs, BIND zones, Docker Compose stacks, database objects and Docker Mailserver accounts, manages website files, and shows every change in an audit log.

- **Single 11 MB binary** with the full frontend, fonts and SQLite embedded. No Node.js, no external CDN, no separate database server.
- **Real integrations, not mock-ups:** Caddy, BIND 9, Docker + Compose, MariaDB/MySQL, PostgreSQL and Docker Mailserver.
- **Safe by construction:** commands run without a shell, generated configs are validated before reload and rolled back on failure, and destructive actions ask for typed confirmation.
- **App store with one-click installers:** WordPress, phpBB, Flarum, **Simple Machines Forum**, **Roundcube webmail**, **Adminer**, Uptime Kuma, Vaultwarden, Gitea and n8n. LibreCP downloads official archives or deploys managed Compose stacks, creates databases, publishes HTTPS sites and shows admin credentials once.
- **Built-in panel updates:** the dashboard checks GitHub for a newer LibreCP release, shows an Update button, verifies the official checksum, replaces the binary atomically and restarts the panel automatically.
- **Two-factor authentication:** set up TOTP in Settings (Google Authenticator, Bitwarden, 1Password, Aegis, …) with 8 one-time recovery codes; sign-in then requires the password plus a 6-digit code or recovery code.
- **Alerts & notifications:** email (SMTP) and Telegram alerts for service down/recovery, disk or memory above 85% (configurable), backup failures and new admin logins, with test buttons and a delivery log under System → Notifications.
- **File manager included:** browse website roots, upload with drag-and-drop, edit text files, rename, download and delete — confined to managed web roots and protected against path traversal and symlink escapes.
- **Light and dark themes**, responsive down to mobile, keyboard-friendly dialogs.

## A look inside

| Overview | App store |
| --- | --- |
| ![Dashboard](docs/screenshots/dashboard.png) | ![App store](docs/screenshots/apps.png) |
| **File manager** | **Docker** |
| ![File manager](docs/screenshots/files.png) | ![Docker](docs/screenshots/docker.png) |
| **Databases** | **Email** |
| ![Databases](docs/screenshots/databases.png) | ![Email](docs/screenshots/email.png) |
| **Websites** | **DNS** |
| ![Websites](docs/screenshots/websites.png) | ![DNS](docs/screenshots/dns.png) |
| **Domains** | **Backups** |
| ![Domains](docs/screenshots/domains.png) | ![Backups](docs/screenshots/backups.png) |

More screenshots: [server](docs/screenshots/server.png), [SQL console](docs/screenshots/sql-console.png), [dark dashboard](docs/screenshots/dashboard-dark.png), [mobile](docs/screenshots/mobile.png), [login](docs/screenshots/login.png).

> UI screenshots use demo data in dry-run mode; the container list on the Docker page comes from a real Docker host.

## Features

### Websites
- Static sites, PHP apps (PHP-FPM 8.x socket) and reverse proxies, with domain aliases.
- **PHP-FPM ready:** the installer installs `php-fpm`, `php-cli` and common extensions (MySQL, curl, mbstring, XML, zip, GD, intl, bcmath, SQLite) and starts the distro's FPM pool. The website dialog reads the live FPM sockets and only offers versions that are actually running; saving a PHP site without its socket returns a clear install hint instead of a 502.
- Automatic HTTPS via Caddy (Let's Encrypt), internal self-signed TLS, custom certificate files, or HTTP only.
- `caddy validate` before every reload; a bad config is rolled back so other sites stay online during validation, and reload failures restore the previous snippets.
- Starter page created for new static/PHP roots; view the generated Caddy block from the UI; enable/disable sites with one click.
- "Apply all configs" re-syncs Caddy from panel state at any time.

### File manager
- A **Files** page under Hosting lists every location you can manage: the base website root (`LIBRECP_WEB_ROOT`) and each static/PHP site's document root. Proxy sites are excluded.
- Browse folders with breadcrumbs, filter the current folder, toggle hidden dotfiles, and sort-by-name listing (folders, symlinks, files).
- **Upload** multiple files with the Upload button or by dragging and dropping onto the panel (64 MB per request). Existing filenames trigger an overwrite confirmation before anything is written.
- **Edit text files** in the browser: HTML, CSS, JS/TS, JSON, PHP, Python, Go, Markdown, YAML, `.htaccess`, `.env` and similar files up to 1 MB load in an editor with line/byte count, Tab indentation and Ctrl/Cmd+S saves (up to 2 MB). Binary or larger files are shown as non-editable and can be downloaded.
- Create files and folders, rename items inside their folder, download files, delete files, and delete folders recursively with typed confirmation.
- New and edited files keep their permissions and owner; new files inherit their parent folder's owner so PHP-FPM/Caddy can keep working normally. Writes are atomic (temp file + rename).
- Access is confined to the listed roots. Absolute paths, `..`, backslashes, NUL/control characters and symlinks in any parent component are rejected; deleting a symlink only removes the link, never its target.
- **Files** buttons in the Websites table jump straight to that site's document root. Every write, upload, rename, mkdir and delete is recorded in the activity log.
- **Online uploader (0.5.0):** an Uploads dock shows per-file progress, percentage, transferred/total size and speed for queued and active transfers (two concurrent uploads). Finished/failed items can be dismissed, cleared, retried or cancelled, and the dock can be minimised.
- **Large resumable uploads:** files larger than 8 MB automatically use 4 MB chunked uploads (`/api/files/upload/init` → `/chunk` → `/complete`) up to 2 GB, with offset validation, automatic resume from the last received byte on retry, overwrite confirmation and server-side session cleanup on cancel (24 h expiry).
- **Folder uploads and clipboard paste:** pick a folder with the folder picker or drag-and-drop folders to preserve their directory structure (folders are created safely via `mkdirs`); paste images or files from the clipboard with Ctrl/Cmd+V into the current folder.
- **Upload from URL:** download an external file directly into the current folder (256 MB limit) with optional filename override. Only `http://`/`https://` without embedded credentials are allowed; DNS results that resolve to loopback, private, link-local, CGNAT, multicast or reserved IPs are refused at dial time, redirects are capped at 5, and the same overwrite flow applies.
- **Extract archives online:** `.zip`, `.tar.gz` and `.tgz` files get an Extract action that unpacks them into a new folder named after the archive (safe extraction in a temp dir, atomic rename, conflict if the folder exists, no leftover partial files on failure).

### App store
- A curated catalog with one-click installs for **WordPress**, **phpBB**, **Flarum**, **Simple Machines Forum**, **Roundcube**, **Adminer**, **Uptime Kuma**, **Vaultwarden**, **Gitea** and **n8n**.
- **PHP apps** (WordPress, phpBB, Flarum, Simple Machines Forum): LibreCP downloads the official archive, verifies and safely extracts it, creates a dedicated MariaDB database and user with generated credentials, writes the app config and runs the app's own installer as `www-data` to create the tables and admin account. No manual browser setup step.
- **Docker apps** (Roundcube, Uptime Kuma, Vaultwarden, Gitea, n8n): deploy as managed LibreCP Compose stacks with persistent volumes, bound to a free loopback port and published at `https://<domain>` through Caddy. Secrets such as Vaultwarden's admin token live in the stack's `0600` `.env`, never in the compose file. Roundcube runs the latest 1.7 security release with persistent SQLite and config volumes; its IMAP (`ssl://mail.<domain>:993`) and SMTP (`tls://mail.<domain>:587`) settings are derived from the install domain (e.g. `webmail.forum.af` → `mail.forum.af`).
- The install dialog checks live PHP-FPM sockets, only offers compatible versions (Flarum requires PHP 8.3+), accepts an optional admin password (blank generates a strong 20-character one) and validates domains/usernames/emails before doing any work.
- After installation, a one-time credentials dialog shows the admin URL, username, generated password and database details with copy buttons; passwords are never written to the panel database. The installed-apps table links straight to the app admin, its files (PHP) or the Docker page (Compose).
- Archive handling rejects path traversal, symlinks/hard links, special files and oversized archives; failed installs roll back the domain, site, database and files they created. Every install is recorded in the activity log.

### Docker & Compose
- Containers with live CPU/memory usage, state, ports and Compose project labels.
- Run containers from any image with ports, env vars, volumes, restart policy, hostname, network and command arguments.
- Start, stop, restart, pause/unpause, inspect, view logs and remove (with force option when running).
- Inspect drawer shows ports, networks, mounts, command and environment variables — secret-like keys are masked until revealed.
- Manage images (pull/remove), volumes (create/remove) and networks (create/remove).
- Compose stacks: write or edit YAML in the browser, validate with `docker compose config`, deploy as a managed project under `librecp-<name>`, restart, stop or remove. External host stacks are listed read-only.

### Databases
- **MariaDB / MySQL** and **PostgreSQL** side by side with availability, version, databases, sizes and users.
- Create a database with a dedicated user, generated 24-character password and optional remote access for MySQL.
- Reset user passwords, drop users, drop databases.
- SQL console per database (1,000-row cap, 20 s timeout) with tabular results and clear error output.
- One-click database dump to local backups; connection credentials are shown once and never stored.

### Email
- Deploys a managed **Docker Mailserver** stack (Postfix + Dovecot + Rspamd) with persistent volumes, quotas, spoof protection and manual TLS.
- Generates a self-signed certificate for the mail hostname, or uses Let's Encrypt files if already present at `/etc/letsencrypt/live/<hostname>/`.
- Manage mail domains, mailboxes (password + quota) and aliases/forwarders through the official `setup` CLI; changes roll back cleanly if DMS rejects them.
- Generate/rotate Rspamd DKIM keys and read the ready-to-publish TXT value.
- Per-domain DNS checklist for MX, SPF, DMARC, DKIM and the mail host A record, with copy buttons and **Add missing records to zone** (adds them to the local DNS zone and applies BIND).
- Connection cheat sheet for IMAP (993), SMTP submission (465/587) and inbound MX (25).

### Domains & DNS
- Track domain registrar, renewal date, nameservers and notes, with expiry warnings.
- DNS records: `A`, `AAAA`, `CNAME`, `MX`, `TXT`, `NS`, `SRV`, `CAA` with validation, deduplication and TTL/priority controls.
- BIND zone rendering: SOA, automatic serials, apex NS defaults or explicit NS records, 255-byte TXT splitting, fully-qualified targets.
- `named-checkzone` validation, single aggregate `zones.conf` include, `named-checkconf` + reload with full rollback.
- One-click zone file export for external DNS providers, plus a live DNS lookup tool (A/AAAA/CNAME/MX/TXT/NS/SRV/CAA).

### Backups
- **Panel state:** consistent SQLite snapshot (`VACUUM INTO`) packed as `.tar.gz`.
- **Website files:** `.tar.gz` of a static/PHP document root.
- **Database dumps:** `.sql` from MariaDB/MySQL or PostgreSQL.
- Download or delete from the browser; backups live in `<data>/backups` with mode `0600`.
- **Automatic backups:** schedule a daily or weekly run at a server-local time, pick any combination of panel state, website files and database dumps, and keep automatic backups for 1–365 days (retention prunes only `Auto` backups; manual backups are kept). A background scheduler checks every 30 seconds, catches up missed slots after downtime, avoids overlapping runs and shows next/last-run status on the Backups page. **Run now** executes the saved backup set immediately.
- Scheduled backups are labelled `Auto` in the list and audited as `backup.schedule`; backups remain local, so download anything critical off the server.

- **Mobile-friendly sidebar and quick links:** the sidebar now starts with a 2-column Quick links grid (Websites, App store, Files, Databases, Email, Docker, Backups, Server) and has a close button, scrim, Escape-to-close, scroll lock, safe-area padding and auto-close after navigation on phones. The topbar toggle opens/closes the mobile drawer and collapses/expands the sidebar on desktop with the choice saved locally.

### Control panel updates
- The dashboard has a **LibreCP updates** panel that checks the latest GitHub release and shows either "vX is up to date" or an **Update to vY** button, plus a link to the release notes.
- Clicking update asks for confirmation, downloads the release archive for this CPU architecture (`librecp-linux-amd64.tar.gz` or `arm64`), downloads `checksums.txt` and verifies the SHA-256 checksum before doing anything else.
- The release archive is safely extracted, the new binary is checked to be a Linux ELF executable, and it is written to a temp file beside the current binary, fsynced and atomically renamed over it (mode 0755).
- The panel then re-execs itself with the new binary in the same process (no SSH, no manual systemctl). Sessions and SQLite data survive; the dashboard polls `/api/health` until the new version answers and reloads.
- Update checks are cached for 10 minutes; the "Check for updates" button forces a fresh check. Self-update is disabled in dry-run mode and when the binary directory is not writable. Every attempt is recorded in Activity as `update.apply`.

### Server, security & auditing
- Live CPU, memory and disk gauges plus 30-minute CPU/memory history sampled every 5 seconds.
- Systemd service control for Docker, Caddy, BIND, MariaDB, PostgreSQL, Fail2ban and OpenSSH (start/stop/restart, with confirmations; the panel cannot stop its own unit).
- Read-only security posture: UFW, Fail2ban, SSH root login and password authentication.
- Integration status for Caddy, Docker, BIND, database clients and the mail container.
- Audit log of sign-ins and changes with search, IP, status and timestamps.
- First-run admin setup, bcrypt hashes, HTTP-only sessions, CSRF protection, login rate limiting, CSP and security headers, profile/password management and light/dark themes.

### Operations (0.47.0)
- **Monitors:** HTTP and TCP uptime checks every 30–3600 seconds with live state, latency, 90-day daily uptime bars, raw check history (7 days), two-failure alert threshold through Notifications (`monitor.down` / recovery), pause via enabled toggle, check-now, and workflow triggers `monitor_down` / `monitor_up`.
- **Incidents:** post degraded/partial/major incidents with an investigating → identified → monitoring → resolved timeline and updates; they show on status pages while open and for 14 days after resolving.
- **Status pages:** public (or signed-in only) pages at `/status/<slug>` with 90-day uptime bars, overall state, open incidents, notice banner, per-item names and "always on" / "only when problems" modes; JSON at `/status/<slug>.json` and a badge at `/status/<slug>/badge.svg`.
- **Log archive:** journal and Docker logs collected every 30 seconds into SQLite (30-day retention), searchable by text, level (info/warn/error auto-detected), source and time range; secrets/tokens/passwords are redacted before storing; optional IP masking (partial or hashed); delete matching lines; collect-now and enable/disable settings.
- **OS updates:** `apt` check (daily and on demand) listing upgradable packages with installed/candidate versions and security flag; install selected, all, or security-only with confirmation and background execution + history; per-package hold/let-go via `apt-mark`; **protected services** block one-click installs that may restart them (override with force).
- **Workflows:** triggered automations with `manual`, `schedule` (hourly/daily/weekly UTC), `webhook` (`POST /api/workflow-hooks/<token>` with JSON fields as placeholders), `monitor_down`, `monitor_up`, `site_down`, `site_up` and `backup_failed` triggers. Steps: `http_request`, `send_alert`, `service_action` (start/stop/restart systemd units or Docker containers), `run_backup`, `wait`, and `if` branches with `{{placeholders}}`. Every run is recorded with a step-by-step log; failed runs notify.
- **Backup retention & destinations:** keep-the-newest-N per backup kind (0 = unlimited), applied after each run and immediately when changed; destinations view (this server + configured off-site WebDAV/S3).
- New API token scope `ops` covering monitors, incidents, status pages, log archive, OS updates and workflows.

## Install on Debian or Ubuntu

**Supported:** Debian 12 (bookworm), Debian 13 (trixie), Ubuntu 22.04 LTS, 24.04 LTS and 26.04 LTS on `amd64` or `arm64`.

```bash
curl -fsSL https://raw.githubusercontent.com/shafiqnoorzai/librecp/main/scripts/install.sh -o librecp-install.sh
sudo LIBRECP_DOMAIN=panel.example.com LIBRECP_ACME_EMAIL=you@example.com bash librecp-install.sh
```

Omit `LIBRECP_DOMAIN` to serve the panel on `http://<server-ip>:8080` (useful before DNS is pointed). With a domain, the installer writes `/etc/caddy/librecp/panel.caddy`, gets a certificate automatically and binds the panel to loopback. The panel's own snippet is named `panel.caddy`; LibreCP only rewrites `site-*.caddy` files.

The installer is idempotent and:

1. Installs base utilities (`curl`, `openssl`, `tar`, `gzip`, `gnupg`, `iproute2`).
2. Installs feature packages on a fresh server — Docker Engine + Compose, PHP-FPM with common extensions, Caddy, BIND 9, MariaDB, PostgreSQL — unless skipped (see flags below).
3. Downloads the release binary for your architecture (or uses `LIBRECP_BIN=/path/to/librecp`), verifies `checksums.txt`, and installs `/usr/local/bin/librecp`.
4. Creates `/var/lib/librecp`, `/var/www/librecp`, `/etc/librecp/librecp.env` and `librecp.service`.
5. Adds `import /etc/caddy/librecp/*.caddy` to `/etc/caddy/Caddyfile` and `include "/etc/bind/librecp/zones.conf";` to `/etc/bind/named.conf.local`, validating each and restoring a backup on failure.
6. Starts `librecp.service`, waits for `GET /api/health`, and prints the panel URL.

Then open the panel URL and create the administrator account. Setup only works once, and there are no default credentials.

| Installer variable | Effect |
| --- | --- |
| `LIBRECP_DOMAIN` | Panel FQDN for Caddy HTTPS reverse proxy |
| `LIBRECP_ACME_EMAIL` | ACME account email for that site |
| `LIBRECP_VERSION` | `latest` | Release tag or version to download (for example `0.45.0`); `latest` follows GitHub's newest release |
| `LIBRECP_BIN` | Install this local binary instead of downloading |
| `LIBRECP_SKIP_DOCKER=1` | Skip Docker / Compose packages |
| `LIBRECP_SKIP_PHP=1` | Skip PHP-FPM and common PHP extensions |
| `LIBRECP_SKIP_CADDY=1` | Skip Caddy |
| `LIBRECP_SKIP_DNS=1` | Skip BIND 9 |
| `LIBRECP_SKIP_DATABASES=1` | Skip MariaDB and PostgreSQL |
| `LIBRECP_SKIP_PACKAGES=1` | Skip all optional package installation |

Check the host after installation:

```bash
librecp doctor
systemctl status librecp
journalctl -u librecp -f
```

> **Upgrading from a checkout:** `make release` creates the same `librecp-linux-amd64.tar.gz` / `arm64` archives and `checksums.txt`.

### Manual installation

<details>
<summary>Install without the script</summary>

```bash
# 1. Build (or download a release binary)
make build                 # -> bin/librecp

# 2. Binary + directories
sudo install -m 0755 bin/librecp /usr/local/bin/librecp
sudo mkdir -p /etc/librecp /var/lib/librecp /var/www/librecp /etc/caddy/librecp /etc/bind/librecp /var/lib/bind/librecp
sudo chmod 700 /etc/librecp /var/lib/librecp

# 3. Configuration (see packaging/librecp.env.example for every option)
sudo cp packaging/librecp.env.example /etc/librecp/librecp.env

# 4. systemd
sudo cp packaging/librecp.service /etc/systemd/system/librecp.service
sudo systemctl daemon-reload && sudo systemctl enable --now librecp

# 5. Caddy include (Caddyfile must exist and be valid before adding this line)
echo 'import /etc/caddy/librecp/*.caddy' | sudo tee -a /etc/caddy/Caddyfile
sudo caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile && sudo systemctl reload caddy

# 6. BIND include (only if you want the panel to publish zones)
printf '// Managed by LibreCP\n' | sudo tee /etc/bind/librecp/zones.conf
echo 'include "/etc/bind/librecp/zones.conf";' | sudo tee -a /etc/bind/named.conf.local
sudo named-checkconf && sudo systemctl reload named
```

The panel runs as root by design: Docker, systemd, Caddy/BIND reloads and local database socket/peer authentication need it. See [SECURITY.md](SECURITY.md).
</details>

## How the integrations work

| Area | Tool used | What LibreCP manages |
| --- | --- | --- |
| Websites | **Caddy** | `site-<id>.caddy` snippets in `/etc/caddy/librecp`, validation via `caddy validate`, reload via `systemctl reload caddy`; rollback restores previous snippets; document roots are managed through the Files page |
| App store | **Official archives + PHP CLI**, **Docker Compose** | PHP apps download official packages, create databases via `mysql`, run the app installers as `www-data` and sync Caddy; Compose apps deploy managed stacks under `/var/lib/librecp/stacks/<slug>/` with loopback ports and Caddy HTTPS proxy sites |
| File manager | **Go `os` stdlib** | Confined to `LIBRECP_WEB_ROOT` and static/PHP site roots; symlink and traversal safe, atomic writes, owner/mode preservation, 64 MB multipart uploads, 2 GB chunked/resumable uploads, 256 MB SSRF-protected URL downloads, folder uploads, clipboard paste, archive extraction, 1 MB text edits |
| DNS | **BIND 9** | `db.<domain>` files in `/var/lib/bind/librecp`, aggregate `/etc/bind/librecp/zones.conf`, checks with `named-checkzone` and `named-checkconf`, reloads `named`; rollback restores files |
| Docker | **Docker CLI + Compose v2** | Containers, images, volumes, networks; managed stacks in `/var/lib/librecp/stacks/<name>/docker-compose.yml` as project `librecp-<name>` |
| Databases | **MariaDB/MySQL**, **PostgreSQL** | `mysql`/`mariadb` client (root socket) and `runuser -u postgres -- psql`; dumps via `mysqldump`/`mariadb-dump` and `pg_dump` |
| Email | **Docker Mailserver** | Stack in `/var/lib/librecp/mail/`, container `librecp-mail`, accounts via `docker exec … setup`, Rspamd DKIM via `setup config dkim` |
| Server & audit | **systemd**, `/proc`, **ufw/fail2ban checks** | Metrics collector, service actions, security posture, SQLite audit log |

### Wiring Caddy

The main Caddyfile must import the LibreCP sites directory:

```caddyfile
import /etc/caddy/librecp/*.caddy
```

LibreCP refuses to write site snippets in live mode if the import is missing. When all sites are disabled, the generated dry-run Caddyfile simply drops the import.

### Wiring BIND

`named.conf.local` includes one generated file:

```bind
include "/etc/bind/librecp/zones.conf";
```

LibreCP rewrites `zones.conf` with every zone declaration on each apply. No globbing is required from BIND. The zone files use `ns1.<domain>` and `ns2.<domain>` as nameservers unless you add explicit `NS` records on `@`. Delegating your domain to this server (or an external DNS provider) remains a manual step at your registrar; use **Export zone** to move records elsewhere.

### Email requirements

- A hostname such as `mail.example.com` with an A record pointing to the VPS; set a matching PTR record at your VPS provider.
- Free ports **25, 143, 465, 587, 993** (many providers block outbound 25 by default).
- Publish the MX, SPF, DMARC, DKIM and mail host A records — the Email page prepares all of them.
- **TLS:** LibreCP generates a self-signed certificate by default so SMTP/IMAP are encrypted immediately. For a trusted certificate, put Let's Encrypt `fullchain.pem` and `privkey.pem` in `/etc/letsencrypt/live/<mail-hostname>/` before the first deploy, or replace the files in `<data>/mail/certs/` and restart the mail container.
- **ClamAV is disabled** in the generated env file to keep memory use modest; enable it in `<data>/mail/mailserver.env` if you want antivirus scanning.
- Webmail is not bundled. Deploy Roundcube or SnappyMail as a Compose stack from the Docker page, or connect any IMAP/SMTP client.

## Configuration

All settings are environment variables read by `librecp serve`. The installer writes them to `/etc/librecp/librecp.env`.

| Variable | Default | Purpose |
| --- | --- | --- |
| `LIBRECP_ADDR` | `:8080` (`127.0.0.1:8080` with a panel domain) | HTTP listen address |
| `LIBRECP_DATA_DIR` | `/var/lib/librecp` | SQLite DB, backups, Compose stacks, mail data, generated dry-run configs |
| `LIBRECP_WEB_ROOT` | `/var/www/librecp` | Default/parent directory for static and PHP site roots |
| `LIBRECP_CADDYFILE` | `/etc/caddy/Caddyfile` | Main Caddyfile validated before reload |
| `LIBRECP_CADDY_SITES_DIR` | `/etc/caddy/librecp` | Directory for `site-*.caddy` snippets |
| `LIBRECP_CADDY_BIN` | `caddy` | Caddy binary |
| `LIBRECP_CADDY_DATA_DIR` | `/var/lib/caddy/.local/share/caddy` | Caddy certificate storage scanned by the Certificates page (dry-run: `<data>/generated/caddy/data`) |
| `LIBRECP_LETSENCRYPT_DIR` | `/etc/letsencrypt` | Certbot live/renewal directory for the Certificates page (dry-run: `<data>/generated/letsencrypt`) |
| `LIBRECP_CERTBOT_BIN` | `certbot` | Certbot binary used for certificate renewal |
| `LIBRECP_DNS_ZONES_DIR` | `/var/lib/bind/librecp` | Rendered zone files (`db.<domain>`) |
| `LIBRECP_DNS_CONF_DIR` | `/etc/bind/librecp` | Aggregate `zones.conf` include file |
| `LIBRECP_NAMED_CHECKZONE` | `named-checkzone` | Zone syntax checker |
| `LIBRECP_NAMED_CHECKCONF` | `named-checkconf` | BIND configuration checker |
| `LIBRECP_DOCKER_BIN` | `docker` | Docker CLI |
| `LIBRECP_MAIL_CONTAINER` | `librecp-mail` | Name of the managed Docker Mailserver container |
| `LIBRECP_PHP_SOCKET_DIR` | `/run/php` | Directory scanned for running `php<version>-fpm.sock` pools |
| `LIBRECP_UPDATE_API_URL` | GitHub latest release API for `shafiqnoorzai/librecp` | Release metadata endpoint used by the dashboard update checker (overridable for mirrors/tests) |
| `LIBRECP_MYSQL_USER` / `LIBRECP_MYSQL_PASSWORD` / `LIBRECP_MYSQL_HOST` | `root` / empty / empty (socket) | MariaDB/MySQL admin credentials (optional overrides) |
| `LIBRECP_PSQL_OS_USER` | `postgres` | OS account used via `runuser` for `psql`/`pg_dump`; set `none` to call clients directly |
| `LIBRECP_PG_PASSWORD` | empty | Optional `PGPASSWORD` when not using `runuser` |
| `LIBRECP_SECURE_COOKIES` | `0` | Force the `Secure` cookie flag (HTTPS is auto-detected from `X-Forwarded-Proto`) |
| `LIBRECP_ALLOW_EXTERNAL_ROOTS` | `0` | Allow website document roots outside `LIBRECP_WEB_ROOT` |
| `LIBRECP_DRY_RUN` | `0` | Generate configs under `<data>/generated`, skip Caddy/BIND reloads and Compose starts |

### Dry-run mode

`LIBRECP_DRY_RUN=1` is intended for development, demos and CI: Caddy snippets and BIND zones are written under `<data>/generated`, downloads and backups work, and no service is reloaded. Direct Docker container/image/volume actions still talk to the real Docker daemon. Never use dry-run as a security boundary.

## CLI

```text
librecp serve      Start the panel (default)
librecp doctor     Check OS, tools, root privileges and Docker reachability
librecp version    Print the version
librecp help       Show help
```

## API overview

All `/api/*` endpoints except auth bootstrap require a session cookie; state-changing requests also require `X-CSRF-Token`. Errors are `{"error":"…"}`.

| Group | Endpoints |
| --- | --- |
| Auth | `GET /api/auth/status`, `POST /api/auth/setup`, `POST /api/auth/login`, `POST /api/auth/logout`, `GET /api/auth/me`, `POST /api/auth/password`, `PUT /api/auth/profile` |
| System | `GET /api/health`, `GET /api/dashboard`, `GET /api/server`, `POST /api/server/services/{name}/{action}`, `GET /api/settings`, `GET /api/activity` |
| Websites | `GET|POST /api/sites`, `PUT|DELETE /api/sites/{id}`, `GET /api/sites/{id}/config`, `POST /api/sites/apply`, `GET /api/php`, `GET|PUT /api/sites/{id}/git`, `POST /api/sites/{id}/git/deploy`, `GET /api/sites/{id}/git/releases`, `POST /api/sites/{id}/git/rollback` |
| Certificates | `GET /api/certificates`, `POST /api/certificates/renew`, `POST /api/certificates/cleanup` |
| Files | `GET /api/files/roots`, `GET /api/files`, `GET /api/files/read`, `GET /api/files/download`, `PUT /api/files/write`, `POST /api/files/mkdir`, `POST /api/files/rename`, `POST /api/files/upload`, `POST /api/files/upload/init`, `PUT /api/files/upload/chunk`, `POST /api/files/upload/complete`, `DELETE /api/files/upload`, `POST /api/files/upload-url`, `POST /api/files/extract`, `DELETE /api/files` |
| App store | `GET /api/apps`, `POST /api/apps/install` |
| Panel updates | `GET /api/update/check`, `POST /api/update/apply` |
| Domains & DNS | `GET|POST /api/domains`, `PUT|DELETE /api/domains/{id}`, `GET /api/dns`, `POST /api/dns/{domain}/records`, `PUT|DELETE /api/dns/records/{id}`, `POST /api/dns/apply`, `GET /api/dns/{domain}/export`, `GET /api/dns/lookup` |
| Docker | `GET /api/docker`, `POST /api/docker/containers`, `GET|DELETE /api/docker/containers/{ref}`, `GET …/logs`, `POST …/action`, `POST /api/docker/images/pull`, `DELETE /api/docker/images/{ref}`, `POST|DELETE /api/docker/volumes…`, `POST|DELETE /api/docker/networks…`, `GET|POST|DELETE /api/docker/compose…` |
| Databases | `GET|POST /api/databases`, `DELETE /api/databases/{engine}/{name}`, `POST /api/databases/{engine}/{name}/backup`, `POST …/users/{user}/password`, `DELETE …/users/{user}`, `POST /api/databases/query` |
| Email | `GET /api/email`, `POST /api/email/deploy`, `POST|DELETE /api/email/domains…`, `POST …/dkim`, `POST …/dns`, `POST /api/email/mailboxes`, `DELETE …/mailboxes/{id}`, `POST …/mailboxes/{id}/password`, `POST|DELETE /api/email/aliases…` |
| Backups | `GET|POST /api/backups`, `GET /api/backups/{id}/download`, `DELETE /api/backups/{id}`, `GET|PUT /api/backups/schedule`, `POST /api/backups/schedule/run` |

## Development

```bash
git clone https://github.com/shafiqnoorzai/librecp.git
cd librecp
go test ./...
make check      # gofmt + go vet + go test
make build      # bin/librecp
make run        # dry-run on http://127.0.0.1:18080, data under /tmp/librecp-dev
```

- **Backend:** Go 1.24+, `modernc.org/sqlite` (pure Go), `golang.org/x/crypto/bcrypt`. No CGO needed for release builds.
- **Frontend:** vanilla ES modules and CSS in `web/static`, embedded with `go:embed`. Edit files, rebuild, reload. No npm or bundler. Fonts are self-hosted WOFF2 (Bricolage Grotesque, DM Sans, IBM Plex Mono).
- **Tests:** unit and integration tests across `integrations`, `panel`, `store` and `system`, including an `httptest` end-to-end flow, app-store catalog/PHP detection/Compose deploy tests, archive-extraction safety tests, file-manager confinement/upload/editor tests, and fake-runner tests for config rollback, Docker argv, SQL quoting and Mailserver commands.
- During development the full UI was driven in headless Chromium (Puppeteer) across all pages, modals, CRUD flows, app-store install flows, file-manager uploads/edits/conflicts/deletes, SQL console, email DNS/DKIM flows, backups, dark theme and a 390×844 mobile viewport. Local shims were used for Docker Mailserver and database clients; host Docker was exercised read-only.

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for request flow, schema and sync algorithms, and [docs/FEATURES.md](docs/FEATURES.md) for the research-backed feature matrix.

## Limitations & roadmap

LibreCP 0.45.0 is a complete single-admin panel, not a hosting billing platform. Known gaps:

- No 2FA, API tokens, multi-user roles/resellers, web terminal, cron editor or firewall/fail2ban rule editor.
- The file manager is intentionally limited to `LIBRECP_WEB_ROOT` and static/PHP site roots; it does not browse the whole server filesystem, and there is no archive/zip extraction or folder download yet.
- DNS publishing targets the local BIND server; Cloudflare/Route 53 integrations are not built in (export and copy-ready records are).
- Backups are local with manual restore; scheduling and S3/SFTP targets are future work.
- Mail data/account state lives in Docker Mailserver; changes made outside LibreCP are not imported back.
- Restoring a panel snapshot or website archive is documented/manual.
- The app store ships ten curated apps; every installer creates a fresh database and document root (in-place migration of existing apps is not supported). Roundcube logs in with your existing mailbox credentials; the other Docker apps (Uptime Kuma, Vaultwarden, Gitea, n8n) may ask you to create their first admin account in the browser on first visit.

Planned next steps: two-factor authentication, scheduled **off-server** backup uploads (local scheduling and retention are in 0.6.0), Cloudflare DNS, firewall/fail2ban rule management, more app-catalog entries, and a restore workflow.

## Research & prior art

The feature set was cross-checked against [CloudPanel](https://www.cloudpanel.io/features/), [HestiaCP](https://hestiacp.com/features.html), [Virtualmin](https://www.virtualmin.com/features/), [1Panel](https://1panel.pro/), [Coolify](https://github.com/coollabsio/coolify) and the [Docker Mailserver documentation](https://docker-mailserver.github.io/docker-mailserver/latest/). Details and the resulting matrix are in [docs/FEATURES.md](docs/FEATURES.md).

## Project status

LibreCP 0.45.0 was built and verified on Debian 13:

- `go test ./...` passes across `integrations`, `panel`, `store` and `system`; `go vet` and `gofmt` are clean.
- The embedded UI was driven in headless Chromium across every page and flow with zero console or network errors, including file-manager create/edit/upload/conflict/rename/delete flows, light/dark themes and a 390×844 mobile viewport.
- Caddy config validation ran against a real Caddy binary. BIND reloads, live database servers and the Docker Mailserver `setup` CLI were exercised with fake runners/shims so the build machine's host services were not modified; Docker container listing, stats, inspect and logs ran against the real Docker daemon.
- `scripts/install.sh` passed `bash -n` and its download/checksum URLs match the published release assets; it has not been executed end-to-end on a clean VPS from this environment. Run it on a fresh Debian/Ubuntu VPS (or a snapshot) first and report anything it misses.

## Changelog

### 0.47.0

- **Operations pack** (from the ServerOS feature review, single-server edition):
  - **Monitors** — HTTP/TCP checks, uptime rollups, alerts, incidents (`/api/monitors`, `/api/incidents`).
  - **Status pages** — public `/status/<slug>` HTML, `.json` and `badge.svg`, with incidents and 90-day bars.
  - **Log archive** — journal + Docker collector with level detection, secret redaction, IP masking and searchable 30-day storage (`/api/log-archive`).
  - **OS updates** — apt package checks, install runs with confirmation, holds and protected services (`/api/os-updates`).
  - **Workflows** — triggers (manual, schedule, webhook, monitor/site/backup events), steps (HTTP, alert, service action, backup, wait, if), runs with logs (`/api/workflows`).
  - **Backup retention** — keep-last-N per kind and a destinations view (`/api/backups/retention`, `/api/backups/destinations`).
  - New `ops` API token scope, dashboard counts, and the `Libre<span>CP</span>` brand fix in the auth/sidebar markup.
- Background loops added in `main.go`: monitor checks (10 s), log collector (30 s), OS update check (startup + 6 h), workflow scheduler (30 s).

### 0.46.1

- Fix the cloud-init installer URL: it pointed at a non-existent `latest` ref on GitHub (`raw.githubusercontent.com/.../librecp/latest/scripts/install.sh` → 404). It now uses `main`, matching the README install command.

### 0.46.0

- **Renamed VPSDeck → LibreCP.** The project is now LibreCP everywhere: the binary (`librecp`), Go module (`github.com/shafiqnoorzai/librecp`), environment variables (`LIBRECP_*`), install paths (`/var/lib/librecp`, `/etc/librecp`, `/var/www/librecp`), systemd unit (`librecp.service`), Caddy/BIND include directories, session cookie (`librecp_session`), mail container (`librecp-mail`), install script and documentation. Deployments installed under the old `vpsdeck` names need to be reinstalled or migrated before upgrading.

### 0.45.0

- **Cloud create improvements — inline SSH key upload:** the Create server modal on the Cloud providers page now has an **Add key** button next to the SSH key select. Enter a key name and paste a public key (validated like the SSH key manager); LibreCP uploads it to the provider account (`POST /api/cloud-providers/{provider}/ssh-keys` → Hetzner `/ssh_keys`, DigitalOcean `/account/keys`, Vultr `/ssh-keys`, Linode `/profile/sshkeys`), adds it to the dropdown and selects it — no more jumping to the provider console first. Audited as `cloud.ssh_key`.
- **Cloud-init LibreCP bootstrap:** a new **Install LibreCP automatically (cloud-init)** checkbox on the create form (with an optional panel domain passed as `LIBRECP_DOMAIN`) sends a `#cloud-config` that runs the official installer on first boot — `user_data` for Hetzner/DigitalOcean/Vultr (base64 for Vultr) and Linode's `metadata.user_data`. The create response and audit note the bootstrap.
- Tests: `TestCloudAddSSHKeyAndBootstrapUserData` covers key upload and the user-data payload for all four providers; the Chromium flow drove the modal against a mock Hetzner API.

### 0.44.0

- **Mailbox quota editing:** each mailbox row in the Email page gains a quota button → modal showing the current quota and a new quota in MB (0 = unlimited). `PUT /api/email/mailboxes/{id}/quota` runs `setup quota set <email> <n>M` (or `setup quota del`) in the Docker Mailserver container, stores the new quota and audits `email.mailbox.quota`.
- **Mail queue panel + flush:** the Email page shows a **Mail queue** panel (Postfix `postqueue -p` count, returned as `queue` from `GET /api/email`) with a **Flush queue** button (`POST /api/email/queue/flush` → `postqueue -f`, audited `email.queue`).
- **Automatic mail DNS publishing to Cloudflare:** adding a mail domain and generating (or rotating) a DKIM key now best-effort publish the missing MX/SPF/DMARC/DKIM records into the matching Cloudflare zone (audited `email.dns_auto`) — no manual copying when the domain is on Cloudflare. Catch-all addresses already work through a `@domain` alias on the Aliases tab.
- Tests: `TestMailboxQuotaAndQueueFlush`, `TestMailDNSAutoPublishOnDomainAndDKIM`; the Chromium flow covers the quota modal and queue flush.

### 0.43.0

- **SSH key manager (Security → SSH keys):** lists the keys in root's `authorized_keys` (type, comment, SHA256 fingerprint), lets you add a public key — validated for key type, base64 and key-data match, duplicates rejected, appended with `0600` permissions (`~/.ssh` `0700`) — and remove one with a confirmation. `GET/POST/DELETE /api/security/ssh-keys`, audited as `security.ssh_key`. Path defaults to `/root/.ssh/authorized_keys` (`LIBRECP_AUTHORIZED_KEYS`; dry-run uses `<data>/generated/ssh/authorized_keys`).
- **Require two-factor authentication for administrators:** new Settings → Two-factor authentication checkbox (admins only). When enabled, an administrator without 2FA is paused at sign-in and walks through a forced 2FA enrollment (QR code, secret, code confirmation, recovery codes) before a session is created (`two_factor_setup_required` → `POST /api/auth/2fa/setup-challenge` → `POST /api/auth/2fa/enable-challenge`). Turning the policy on requires your own 2FA to be enabled first; toggle via `PUT /api/auth/2fa/require`, audited as `auth.2fa_policy`.
- Tests: `TestParseSSHPublicKey`, `TestAuthorizedKeysAddListRemove`, `TestSSHKeysAPI`, `TestRequireTwoFactorForAdmins`; the Chromium flow covers the SSH keys panel and the forced-enrollment sign-in.

### 0.42.0

- **Fix: Roundcube webmail login failed.** The Roundcube container could not reach the mail server: every app-store stack gets its own Docker bridge network and Docker isolates bridge networks, so connections to `mail.<domain>:993/587` timed out (“IMAP Error: Login failed … Connection timed out”). The Roundcube compose stack now joins the mail stack's `librecp-mail_default` network, and the mail container advertises its hostname (`mail.<domain>`) as a network alias on that network. Installing Roundcube now checks the mail network exists and points you to deploy the mail server first if it does not.
- Live server: the Roundcube and mail compose files were updated and both stacks recreated; a real Roundcube login (IMAP AUTHENTICATE PLAIN → mailbox redirect) was verified.

### 0.41.0

- **About page:** new System → **About** page (also reachable from the Ctrl+K command palette) showing LibreCP's version and license, and the GitHub repository address — **https://github.com/shafiqnoorzai/librecp** — with links to the repository, releases, issues and README. Frontend only.

### 0.40.0

- **Website HTTP health checks:** LibreCP probes every active website with an HTTP GET — every 60 s from the background monitor, or immediately with the new **Check health** button (`POST /api/sites/health/check`). 2xx/3xx = Up (TLS verification is skipped so Caddy internal/self-signed certificates still count), any other status or a connection error = Down. Results (URL, status, latency, error, consecutive failures, last OK) are stored in the new `site_health` table and returned as `health` from `GET /api/sites`; the Websites table shows a new **Health** column with an “Up · N ms” or “Down” badge.
- **Website-down alerts:** with notifications enabled and **Website down (HTTP health checks)** turned on, two consecutive failures send a “Website down” alert (30-minute cooldown while it stays down); recovery sends “Website recovered”.
- **Certificate-expiry alerts:** the alert monitor now scans the certificate data (Caddy, Certbot, custom) and alerts for certificates expiring within a configurable window (**Certificate expiry**, default 14 days, 1–90), re-alerting at most daily, and sends a “Certificate alert cleared” message when the certificate is renewed or removed.
- New notification settings: `event_cert_expiring`, `event_site_down`, `cert_expiry_days`. `StartSiteHealthMonitor` runs beside the backup scheduler and alert monitor. Tests: `TestSiteHealthChecksAndAlerts`, `TestCertificateExpiryAlerts`; the Chromium flow covers the Health column, Check health button and the new notification fields.

### 0.39.0

- **Per-website edge controls (redirects, security headers, caching):** each website row in Websites gains an **Edge settings** button (shield icon) that opens a modal with:
  - **Redirects:** up to 20 path rules — `/old` (exact) or `/old/*` (prefix) → `/new` or a full URL, status 301/302/307/308 — rendered as Caddy `path` matchers + `redir`.
  - **Security headers:** an HSTS toggle (+ `includeSubDomains`) sending `Strict-Transport-Security: max-age=31536000` (refused while the site's TLS mode is Off) and up to 20 custom response headers (for example `X-Robots-Tag: noindex`, `Permissions-Policy: camera=()`), rendered into the site's `header` block.
  - **Static asset caching:** optional `Cache-Control: public, max-age=…` (1 hour to 1 year) applied to CSS, JS, images, fonts, media and PDF via a Caddy path matcher.
- `GET/PUT /api/sites/{id}/edge` validate and store the settings on the site (new `sites` columns `hsts`, `hsts_subdomains`, `redirects`, `custom_headers`, `static_cache_ttl`; additive migration) and re-render/reload Caddy with the usual rollback when validation fails; audited as `site.edge`. Regular website updates keep edge settings. Tests: `TestSiteEdgeSettingsAPI`; the Chromium flow drove the modal (HSTS, redirect, header, cache, persistence, validation error) with a real `caddy validate`.

### 0.38.0

- **Global search / command palette (Ctrl+K or ⌘K):** opens from anywhere (or via the new **Search** button in the top bar) and searches pages, websites, databases and containers in one box. Pages come from the nav config; websites, databases and containers are loaded from `/api/sites`, `/api/databases` and `/api/docker` (20 s cache). Type to filter by any words (matching is case-insensitive and token-based), move with ↑/↓, open with Enter or click, close with Esc — focus returns to where it was.
- Jumping deep-links into the right screen: a page opens normally; a website opens the Websites page filtered to that domain (`#/websites?q=…`); a database opens the Databases page on the right engine tab with the row highlighted (`#/databases?engine=…&db=…`); a container opens the Docker page with that container's inspect drawer (`#/docker?inspect=…`).
- Frontend only — no API changes. Covered by the Chromium flow (open via Ctrl+K and the top bar, keyboard navigation, website/database/container/page jumps, Esc).

### 0.37.0

- **“Fix with sync” in the Cloudflare website check:** the site-check modal now has a **Fix with sync** button (shown while there are missing/wrong/error sites). After a confirmation it runs the Cloudflare DNS sync directly (`POST /api/cloudflare/sync-sites` with `{confirm:true}`), reports the created/updated/deleted counts in a toast, then re-runs the check and repaints the modal in place — so fixed sites turn OK and the button hides when nothing is left to fix. The zone records shown on the page behind the modal are refreshed as well. This replaces the previous “Sync existing sites…” shortcut in the modal.

### 0.36.0

- **Cloudflare website DNS check:** the Cloudflare page has a new **Check websites** button that compares every website's expected records (A and AAAA → this server's public IPs, `www` CNAME → the website domain, proxied per the DNS automation setting) with what is actually in the matching Cloudflare zone (`GET /api/cloudflare/site-check`, read-only). Each site gets a status — OK, Missing, Wrong, No Cloudflare zone or Error — and each record shows OK / Missing / Wrong with the found and expected values, including proxy-state mismatches. The modal shows site and record summaries, an “Only show problems” filter, and a **Sync existing sites…** shortcut when problems are found. Tests: `TestCloudflareSiteCheck`; the Chromium flow covers the modal, filter and per-record details.

### 0.35.0

- **Mail DNS for Cloudflare-hosted mail domains:** when a mail domain is not in LibreCP's local BIND DNS, the Email page now looks it up in the connected Cloudflare zones and reads the existing records from there (previously it showed “External DNS” with copy-only values). MX, SPF, DMARC and DKIM show **In zone** / **Missing** from the Cloudflare zone, and the new **Add missing records to Cloudflare** action (`POST /api/email/domains/{domain}/dns` falls back to Cloudflare when the domain is not a local BIND zone) creates the missing MX (priority 10), SPF, DMARC and DKIM records through the Cloudflare API — existing records are never modified or deleted. `GET /api/email` domain views now include `dns_provider` (`bind`, `cloudflare`, `external`).
- **Website DNS check mail host fix:** the MX check for a mail domain now expects the configured mail hostname (for example `mail.forum.af`) instead of `mail.<site>`, so mail domains hosted on a shared mail hostname are checked correctly.
- Cloudflare records now carry MX `priority` on create and update. Tests: `TestMailDNSCloudflarePublish`, `TestCFDNSRecordsAsStore`; Email page wording updated for the Cloudflare provider. Version 0.35.0.

### 0.34.0

- **Certificates page — hide unused filter:** new toolbar checkbox **Hide unused (not matched to any website)** filters the table to website-matched certificates and shows “Showing X of Y · N unused”. Certificate entries now carry `unused`, `in_caddy_config` and `removable` flags (from `GET /api/certificates`, whose summary adds `unused` and `removable` counts); unmatched rows show an **Unused** badge, plus **Caddy config** when the domain is still referenced by a hand-managed Caddy file (panel proxy, mail hostnames, …).
- **Unused certificate cleanup:** new **Clean up unused (N)** button (confirmation dialog lists the affected certificates) calls `POST /api/certificates/cleanup` with `{confirm:true}`. It removes only Caddy-managed certificates that match no website and whose domains do not appear in the main Caddyfile or any file in the Caddy sites directory — Certbot certificates, custom certificates and certificates referenced by Caddy config are never touched. Caddy re-requests a certificate if such a domain is configured again later. Cleanup is audited as `certificates.cleanup`; tests: `TestCertificatesUnusedAndCleanup`; the Chromium flow covers the filter, toolbar counts, confirmation dialog and post-cleanup table.

### 0.33.0

- **Git deployment releases & rollback:** every deploy now snapshots the website's document root into a new `git_releases` table (archives under `<data>/git-releases/<site>/`, newest 10 kept per site). Before a redeploy the current files are saved as a *Before deploy* release and after a successful deploy the new state is saved as a *Deploy* release. The Git deployment modal lists releases (#, commit, kind, saved time, size) with a **Roll back** button.
- `GET /api/sites/{id}/git/releases` lists a site's releases; `POST /api/sites/{id}/git/rollback` with `{release_id, confirm:true}` first snapshots the current files as a *Before rollback* safety release, then atomically swaps the chosen release into the document root (same safe extract + ownership-preserving swap as site backup restore) and updates the deploy record. Audited as `site.git_rollback`. Tests: `TestGitReleasesAndRollback`, `TestGitReleasePrune`.
- **Certificates page (Hosting → Certificates):** lists TLS certificates found on the server — Caddy-managed certificates from Caddy's storage, Certbot certificates from `/etc/letsencrypt/live`, and custom certificate files configured on websites — with domains, issuer, expiry date and days left, status (Valid / Expiring soon / Expired), matched website and source. Summary counts highlight expiring (≤30 days) and expired certificates. `GET /api/certificates`.
- **Certificate renewal:** `POST /api/certificates/renew` with `{source:"caddy"|"certbot", name, confirm:true}` or `{all:true, confirm:true}`. Caddy certificates are renewed by moving the stored certificate files aside (backed up under `<data>/cert-backups`), reloading Caddy and waiting for a certificate with a new serial number; the original files are restored if Caddy does not deliver in time. Certbot certificates run `certbot renew --force-renewal --cert-name <name>` (renew-all runs one `certbot renew --force-renewal`). Renewals are audited as `certificates.renew`. Tests: `TestCertificatesListing`, `TestRenewCaddyCertificate`, `TestRenewCaddyCertificateRestoresOnTimeout`, `TestRenewCertbotCertificate`, `TestRenewAllCertificates`; the Chromium flow covers the page, renew confirm dialog and the Git rollback modal.
- New env vars `LIBRECP_CADDY_DATA_DIR`, `LIBRECP_LETSENCRYPT_DIR` and `LIBRECP_CERTBOT_BIN`; `/api/certificates` is included in the `sites` API-token scope. Version 0.33.0.

### 0.32.0

- **Cloudflare DNS ownership safety:** new `cloudflare_dns_records.created_by_librecp` flag. Records LibreCP creates get `created_by_librecp=1`; pre-existing Cloudflare A/AAAA/www records that are updated in place are never marked owned (and legacy links default to unowned). Only owned records are ever deleted on domain change, site delete or sync cleanup — unmanaged pre-existing records are kept and left untouched.
- **Confirmation diff before applying DNS sync:** `POST /api/cloudflare/sync-sites` now takes `{preview:true}` or `{confirm:true}`. Preview computes planned creates/updates/deletes (plus `kept_unmanaged` count) without touching Cloudflare and returns the diff; empty body returns 400. The Cloudflare page’s Sync button now opens a diff modal (Create/Update/Delete badges, record type/name, old → new content and proxy changes) with **Apply N changes** / **Cancel**; applying re-plans and executes only the shown operation types. Second preview after sync reports zero changes.
- Preview shows proxy changes and updates pre-existing records in place (same record ID) without taking ownership. Tests cover preview non-mutation, confirm required, update/create/delete counts, unowned manual record preserved on site deletion, in-place update without duplicate and re-sync no-op. Version 0.32.0.

### 0.31.0

- **Panel restart & server reboot controls (Server page, admin-only):**
  - **Restart panel** (`POST /api/server/restart-panel` with `{confirm:true}`): re-executes the LibreCP process in place after a short delay; websites, databases, mail and containers are untouched. UI shows “waiting for the panel to come back” and reloads automatically.
  - **Reboot server** (`POST /api/server/reboot` with `{confirm:"REBOOT"}`): schedules `systemctl reboot` 1.5 s after responding so logs/audit flush; UI requires typing `REBOOT` in a danger confirmation dialog.
  - Both require an Administrator account, audit as `server.restart_panel` / `server.reboot`, and report `{ok, restarting, dry_run}`. In dry-run mode no action is executed and the response says simulated.
- Tests cover confirmation validation, dry-run responses, operator 403 refusal and audit entries. Version 0.31.0.

### 0.30.0

- **Sync existing sites on the Cloudflare page:** new **Sync existing sites** button calls `POST /api/cloudflare/sync-sites`. It walks every existing website, creates/updates missing A, AAAA and www CNAME records in the matching Cloudflare zone, cleans up stale managed records, and ignores sites whose domain is not in a zone visible to the token.
- Explicit sync runs even when automatic DNS is toggled off; proxy setting still follows `auto_dns_proxied`. Returns checked/synced site counts, record count, failures and per-site errors; audited as `cloudflare.dns_sync`.
- Tests cover disconnected state, sync with auto-DNS disabled, in-place re-sync without duplicates, non-matching zone skipped and audit. Version 0.30.0.

### 0.29.0

- **Automatic Cloudflare DNS for websites:** when a website is created (and when its domain/settings are updated), LibreCP finds the matching Cloudflare zone and creates or updates an **A** record (first public IPv4), **AAAA** record (first public IPv6 if present) and **www CNAME → domain**. Existing matching records are updated in place instead of duplicated; previously managed records are removed when the domain changes.
- **Cleanup on delete:** deleting a website deletes the Cloudflare records tracked for it and removes the local links. All managed records are stored in the new `cloudflare_dns_records` table (site, zone, record ID, name, type).
- **Controls:** Cloudflare page Connection panel gains “Automatically create/update A, AAAA and www CNAME records…” and “Proxy automatically created records” checkboxes (default enabled, DNS-only); saved via `PUT /api/cloudflare` with `auto_dns` / `auto_dns_proxied`. Automation applies only when Cloudflare is connected and the domain belongs to a visible zone. Actions are audited as `cloudflare.dns_auto`.
- Live public IPs come from the same detection as DNS checks (override with `LIBRECP_PUBLIC_IPS`). Tests cover create, in-place update, domain-change cleanup, delete cleanup, disabled automation and proxied mode. Version 0.29.0.

### 0.28.0

- **Webhook notification channels:** Notifications now supports **Slack incoming webhooks**, **Discord webhooks** and a **generic JSON webhook**, alongside Email and Telegram. Webhook URLs (and the generic signing secret) are stored in the encrypted notifications JSON, never returned by the API (set flags are exposed), and blank fields keep saved values.
- Generic JSON webhook payload: `{source:"librecp", event, subject, message, host, timestamp}` with `X-LibreCP-Event`; when a signing secret is set, `X-LibreCP-Signature: sha256=<HMAC-SHA256(raw body)>` is included. Slack posts `{text}`, Discord posts `{content, allowed_mentions:{parse:[]}}` with 1900-char truncation.
- **Panel events:** new `EventPanelEvents` option (Notifications → Events & thresholds → “Panel events”) sends audited mutations (sites, apps, backups, cron, security, tokens, sessions, cloud, etc.) through enabled channels; login/logout, notification config/test actions are excluded. Delivery log records `slack`, `discord` and `webhook` channels; per-channel Send test buttons added.
- APIs unchanged (`GET|PUT /api/notifications`, `POST /api/notifications/test` accepts `slack|discord|webhook`). Unit tests for senders + HMAC + panel event dispatch; version 0.28.0.

### 0.27.0

- **Scoped API tokens:** new token permissions — **Read-only** (`read`: safe GET/HEAD on everything permitted by the owner’s role), **Sites** (`sites`: `/api/sites*`, `/api/files*`, `/api/domains*`, `/api/dns*`, `/api/cron*`, `/api/apps*`), **Backups** (`backups`: `/api/backups*` including off-site upload/download/restore) and **Cloud** (`cloud`: `/api/cloud-providers*`, `/api/cloudflare*`, `/api/remote-servers*`). Token effective permission = intersection of owner role and token scopes; `/api/auth/me` always readable. `/api/tokens` requires at least one valid scope; list responses include scopes. Existing tokens are migrated with all four scopes.
- **Active sessions list + revoke:** Settings gains an Active sessions panel showing device/user agent, IP, sign-in time and expiry, with a “This device” badge for the current session. Admins see all users’ sessions; others see their own. Revoke any individual session immediately (16-char session ID prefix, no token hashes exposed) and **Sign out other sessions**. APIs: `GET /api/sessions`, `DELETE /api/sessions/{id}`, `POST /api/sessions/revoke-others`; audited as `session.revoke` / `session.revoke_others`. Viewer accounts can manage/revoke their own sessions.
- New `api_tokens.scopes` column; tests for scope enforcement, role+scope intersection, token list redaction, session listing/revocation/self-service/audit. Version 0.27.0.

### 0.26.0

- **Secrets encrypted at rest:** LibreCP encrypts sensitive settings and remote-server tokens with AES-256-GCM before writing SQLite (`enc:v1:` values). Covers cloud provider tokens, Cloudflare token, off-site WebDAV/S3 passwords/keys/passphrase, notification JSON (SMTP password / Telegram token), remote server tokens and any setting whose key contains password/passphrase/secret/token. Existing plaintext rows are migrated automatically on startup.
- **Key management:** master key is `LIBRECP_SECRET_KEY` (32-byte base64/hex, or a passphrase hashed with SHA-256) or an auto-generated 32-byte `<dataDir>/secret.key` with mode `0600`. Keep a backup of the key; secrets cannot be decrypted without it.
- **Off-site backup browser and restore:** Backups → Off-site → **Browse off-site** lists remote backups (WebDAV PROPFIND / S3 ListObjectsV2), lets you download and decrypt any file, or restore directly. Restore downloads, decrypts `.enc` files with the saved passphrase, parses our backup filename (`panel-*`, `site-<domain>-*`, `db-<engine>-<db>-*`), creates a safety backup first, and restores sites/databases/panel snapshots. Download/restore actions are audited (`backup.offsite_download`, `backup.offsite_restore`).
- **Panel snapshot restore:** Backups → Restore now works for panel snapshots. LibreCP extracts and validates `librecp.db` (SQLite integrity check, required tables, at least one user), creates an automatic safety panel snapshot, stages `restore-pending.db` in the data directory, then re-execs itself; on startup the staged DB is swapped in (previous DB kept as `librecp.db.pre-restore`). New APIs: `GET /api/backups/offsite/files`, `GET /api/backups/offsite/download?key=…`, `POST /api/backups/offsite/restore`.
- New tests for secret encryption/migration, staged panel restore across reopen, and WebDAV off-site list/download/decrypt/site-restore/panel-restore. Version 0.26.0.

### 0.25.0

- **Create cloud servers** from Infrastructure → Cloud providers: per provider, **Create server** loads live dropdowns from the provider API — region/location, size/plan (with monthly price when available), OS image and SSH key. Requires a name, region, size, OS image and SSH key; SSH keys must exist in the provider account.
- Provider create requests: Hetzner `POST /servers` (server_type/image/location/ssh_keys), DigitalOcean `POST /servers` (region/size/image/ssh_keys), Vultr `POST /instances` (region/plan/os_id/sshkey_id), Linode `POST /linode/instances` (region/type/image/authorized_keys from the selected profile key + generated root password).
- **Delete cloud servers** with typed-name confirmation (`DELETE` per provider); irreversible warning. New APIs: `GET /api/cloud-providers/{provider}/options`, `POST /api/cloud-providers/{provider}/servers`, `DELETE /api/cloud-providers/{provider}/servers/{id}`; audited as `cloud.server_create` / `cloud.server_delete`.
- Tests cover options parsing, create payloads, delete paths and the panel API for all four providers. Version 0.25.0.

### 0.24.0

- **Cloud providers page** (Infrastructure → Cloud providers): connect API tokens for **Hetzner Cloud**, **DigitalOcean**, **Vultr** and **Linode (Akamai)**. Tokens are verified against the provider API before saving, stored server-side, and never returned.
- Lists each provider's servers with status, region/plan, public IPv4/IPv6 and private IP, plus **Start**, **Stop** and **Reboot** actions mapped to each provider's API (Hetzner poweron/poweroff/reboot, DigitalOcean power_on/power_off/reboot, Vultr start/halt/reboot, Linode boot/shutdown/reboot). Stop/reboot use confirmation dialogs; actions and token changes are audited (`cloud.connect`, `cloud.disconnect`, `cloud.server_action`).
- APIs: `GET /api/cloud-providers`, `PUT /api/cloud-providers/{provider}` (`token` or `clear_token`), `POST /api/cloud-providers/{provider}/servers/{id}/action`. Includes the 0.23.1 DNS-check private-IP filter fix. Version 0.24.0.

### 0.23.1

- DNS check server-IP detection now ignores private addresses (Docker bridge networks such as 172.17.0.1 no longer appear as this server's public IPs). Version 0.23.1.

### 0.23.0

- **Per-website DNS check:** Websites table gains a DNS check button opening a modal that compares live public DNS with this server: **A** (must point to this server's IPv4), **AAAA** (optional, matched to server IPv6), **CNAME / www** (must resolve to this server or CNAME to the domain), **MX** (required if the domain is hosted for email here, otherwise optional warning) and **SPF TXT**. Shows OK / Warning / Missing / Wrong badges, expected vs found values, hints and pass/warn/fail counts. Cloudflare-proxied A records show a hint.
- Backend `GET /api/sites/{id}/dns-check` detects global server IPs (override with `LIBRECP_PUBLIC_IPS`) and checks mail-domain membership to decide whether MX/SPF are required. Tests cover A/AAAA/www/MX/SPF evaluation. Version 0.23.0.

### 0.22.1

- **Edit existing Cloudflare DNS records:** the Cloudflare records table now has an Edit action opening a modal for type (A/AAAA/CNAME/TXT/MX), name, content, TTL (Auto/2m/5m/10m/1h/1d) and proxy flag; saves via `PATCH /api/cloudflare/zones/{zone}/records/{record}` (proxied forced off for TXT/MX), audited as `cloudflare.dns_update`.
- Version 0.22.1.

### 0.22.0

- **Cloudflare DNS/TLS:** new Cloudflare page with API-token connection (Zone:Read, DNS:Edit, Zone Settings:Edit), zone picker, DNS record list/create/delete (A, AAAA, CNAME, TXT, MX; proxy toggle), and zone TLS settings (SSL mode off/flexible/full/strict + Always Use HTTPS). APIs under `/api/cloudflare`, token stored server-side and never returned.
- **Git deployment:** per-website Git deploy modal on the Websites page (static/PHP sites): repository URL + branch config, first deploy clones into an empty document root, later deploys fetch + reset to the branch; ownership is restored to the site root owner; last commit/status/time stored; audited as `site.git_config` / `site.git_deploy`. Uses non-interactive git; install `git` on the server.
- **Mail deliverability:** new Deliverability page checking SPF, DKIM (site's DKIM selector TXT), DMARC policy, MX, mail-host A/AAAA and PTR for every mail domain, plus Postfix queue status from the mail container (`postqueue -p`).
- **Remote servers / automation API:** new Servers page listing the local server and remote LibreCP instances. Add remote servers with URL + optional Bearer API token; health checks fetch `/api/health`, token checks also read `/api/dashboard` metrics (CPU, memory, swap, disk, load, uptime, version); check one or all, edit/remove. Tokens are never returned; APIs under `/api/remote-servers`.
- New tables `git_deploys` and `remote_servers`; integration/API tests and fixture checks for Cloudflare, Git deploy, remote server status and deliverability helpers. Version 0.22.0.

### 0.21.0

- New **Cron** page (System → Cron): manage root cron jobs in a managed `/etc/cron.d/librecp-managed` file (override path with `LIBRECP_CRON_FILE`). Create/edit/delete jobs, enable/disable with one click, schedule presets, validated 5-field cron expressions with field bounds, single-line command validation; atomic file writes; audited as `cron.create/update/delete`.
- **Per-site PHP settings:** PHP website rows gain a PHP settings button (`.user.ini`). Configure `memory_limit`, `upload_max_filesize`, `post_max_size`, `max_execution_time` and `display_errors`; values are validated and merged into a managed block in `<document root>/.user.ini`, preserving existing lines and ownership/mode. PHP-FPM applies `.user.ini` changes within ~5 minutes. APIs: `GET|PUT /api/sites/{id}/php-settings`, audited as `site.php_settings`.
- New tables `cron_jobs` and `site_php_settings`; tests for cron CRUD/file rendering/validation and PHP settings merge/validation; API endpoints `GET|POST /api/cron`, `PUT|DELETE /api/cron/{id}`. Version 0.21.0.

### 0.20.0

- **Users & roles:** new Users page (admin-only) to create accounts with **Administrator**, **Operator** or **Viewer** roles, change roles and delete users. Server-side enforcement: viewers are read-only (self-service profile/password/2FA/tokens allowed); operators manage hosting but cannot manage users, change security settings, notification settings or self-update; admins have full access. Safeguards: cannot demote/delete yourself or remove the last administrator; deleting a user revokes sessions and tokens.
- **API tokens:** Settings gains an API tokens panel for every user (name, expiry 30/90/365 days or never, token prefix, last used). Bearer tokens (`Authorization: Bearer vpsd_…`) inherit the owner's role, bypass cookie CSRF, are stored only as SHA-256 hashes, shown once, and can be revoked immediately. New tables/migrations and endpoints: `GET|POST /api/users`, `PUT|DELETE /api/users/{id}`, `GET|POST /api/tokens`, `DELETE /api/tokens/{id}`; audited as `user.*` and `token.*`.
- Tests cover role enforcement, token creation/redaction/use/revocation, role safeguards and audit; Chromium verifies the Users page, role changes, token create/revoke and operator navigation. Version 0.20.0.

### 0.19.0

- New **Logs** page (System → Logs): live viewer for LibreCP, Caddy, PHP-FPM/slow log, SSH & fail2ban, mail server and every Docker container, with source picker, line count (100–1000), text filter, auto-refresh every 5 s and download. Reads journalctl, capped tail reads of log files (last 1 MB) or `docker logs`; sources are allowlisted and container names validated.
- **Installed app controls** on the App Store installed table for managed container apps: **Update** (pull latest image + recreate stack, data kept), **Restart**, and **Logs** modal (`docker compose logs`). PHP apps keep Files/Admin actions. New APIs: `POST /api/apps/installed/{id}/update`, `POST .../restart`, `GET .../logs`. Audited as `app.update` / `app.restart`.
- Docker integration: `ComposeAction` supports `pull` and dry-run no-ops for pull/restart; new `ComposeLogs`. Tests for log tailing/API allowlist and installed-app actions. Version 0.19.0.

### 0.18.1

- Fixed UFW status parsing: `Status: inactive` was misread as active because “inactive” contains “active”; now only an exact `active` status word counts. Added a regression test.
- Version 0.18.1.

### 0.18.0

- New **Security** page (System → Security) with four panels:
  - **Firewall (UFW):** active/default-policy status, parsed rules from `ufw show added`, add allow rules (port, TCP/UDP, optional IP/CIDR source), delete rules, enable/disable. Enabling is refused unless the effective SSH port has an allow rule. Missing UFW is reported with install hint.
  - **SSH hardening:** effective `sshd -T` values, root authorized_keys presence, and validated edits written to `/etc/ssh/sshd_config.d/99-librecp.conf` (`PasswordAuthentication`, `PermitRootLogin`, `PubkeyAuthentication yes`). Validates with `sshd -t`, reloads `ssh`, rolls back on failure, and refuses access-reducing changes when root has no authorized keys.
  - **Fail2ban:** installed/active status, jails with currently/total banned counts, banned IP list and one-click unban.
  - **Unattended updates:** service status, upgradable and security-update counts (`apt-get -s upgrade`), reboot-required flag and recent unattended-upgrades log.
- New APIs: `GET /api/security`, `POST /api/security/firewall/allow`, `DELETE /api/security/firewall/rule`, `POST /api/security/firewall/enable|disable`, `POST /api/security/fail2ban/unban`, `PUT /api/security/ssh`. Mutating endpoints are disabled in dry-run and audited (`security.firewall`, `security.ssh`, `security.fail2ban`).
- Integration tests for UFW/SSH/fail2ban/updates parsing, command construction and rollback; panel dry-run/API tests. Version 0.18.0.

### 0.17.0

- **Off-site backups:** configure **WebDAV** (Nextcloud/ownCloud/Apache/Storage Box) or **S3-compatible** storage (AWS S3, Backblaze B2, Cloudflare R2, MinIO) on the Backups page. New backups created by scheduled/manual runs upload automatically; an **Upload pending** button syncs existing archives and **Test connection** verifies the destination.
- Optional **client-side encryption**: AES-256-GCM with a scrypt-derived key (random salt + nonce, `LIBRECP-ENC1` header); encrypted uploads get a `.enc` suffix while local archives stay unchanged.
- WebDAV creates missing collections with MKCOL and Basic Auth; S3 uses path-style AWS SigV4. Secrets (WebDAV password, S3 keys, encryption passphrase) are stored in panel settings and never returned by the API; blank fields keep saved values.
- Backups record `offsite_at` / `offsite_error` (additive migration), show Off-site / Off-site pending badges, and include per-upload audit entries. APIs: `GET|PUT /api/backups/offsite`, `POST /api/backups/offsite/test`, `POST /api/backups/offsite/run`. Version 0.17.0.

### 0.16.0

- **One-click restore for website and database backups:** a Restore button on ready site/database backup rows calls `POST /api/backups/{id}/restore` with explicit `{confirm:true}`. Site restores extract the tar.gz to a temp directory beside the site root, preserve ownership/mode, and atomically swap it into place; database restores import the `.sql` dump (MySQL/MariaDB directly, PostgreSQL resets the public schema first).
- Every restore first creates an automatic **safety backup** of the current state and reports its filename; restores are audited as `backup.restore`. Panel snapshot restore remains manual (stop LibreCP and replace `librecp.db`).
- Unit/httptest coverage for restore command construction, site restore swap/safety/cleanup/audit. Version 0.16.0.

### 0.15.0

- Fixed stale UI on iOS Chrome and other aggressive-cache browsers: frontend assets were served with `Cache-Control: public, max-age=3600`, so phones kept an old `app.js`/page modules for an hour and never showed newly released routes and buttons.
- Static files now always revalidate with `Cache-Control: no-cache, must-revalidate` and content ETags (304 on match). The server automatically rewrites `/app.js` and `/app.css` in index.html and all relative ES-module imports with `?v=<version>`, so every release loads a fresh module graph immediately (also bypassing Cloudflare/browser caches).
- Added static-asset tests for versioned URLs/imports, no-cache headers and ETag 304 handling. Version 0.15.0.

### 0.14.0

- New **Clear cache** button in the dashboard’s System usage panel (with confirmation dialog): flushes dirty buffers (`sync`), drops Linux page cache/dentries/inodes (`/proc/sys/vm/drop_caches`), clears LibreCP’s cached update check, and gracefully reloads `php8.4-fpm` to reset PHP OPcache. Reports freed memory and whether PHP-FPM reloaded; dry-run simulates it; audited as `cache.clear`.
- New API `POST /api/cache/clear`; unit tests for meminfo parsing and the dry-run endpoint/auth; Chromium verifies the confirmation flow and audit. Version 0.14.0.

### 0.13.0

- New **Notifications** page (System → Notifications): configure **Email (SMTP)** and **Telegram** channels, enable alerts, pick events, set disk/memory thresholds (default 85%), send test messages, and review the last 60 delivery attempts.
- Alert monitor runs every 30 seconds and after startup: service down/recovery for installed systemd services (Caddy, PHP-FPM 8.4, Docker, BIND, MariaDB, PostgreSQL, Fail2ban, SSH), disk/memory over threshold with 6-hour repeat and recovery (5-point hysteresis), backup failures from scheduled/manual backup-set runs, and new admin logins (password or 2FA, with IP, method and user agent).
- Service alerts repeat every 30 minutes while down; recovery notifications clear active states. Deduplicated state stored in `alert_state`; deliveries logged in `notification_log`.
- SMTP supports STARTTLS (587), implicit TLS (465) and unencrypted local relays; Telegram uses the Bot API with `chat_id`. Secrets are stored on the server and never returned by the API (blank fields keep existing values).
- New API: `GET|PUT /api/notifications`, `POST /api/notifications/test`; audit entries `notifications.update`, `notifications.test`; unit/httptest and Chromium coverage. Version 0.13.0.

### 0.12.1

- 2FA setup now shows a **scannable QR code** (generated locally as a PNG data URL via `github.com/skip2/go-qrcode`; no external QR service) for the `otpauth://` URI, alongside the manual setup key, copy button and URI fallback. Modal uses a wider layout; image scales responsively.
- Panel tests validate the QR is a real PNG; Chromium verifies the image loads and the manual secret remains visible. Version 0.12.1.

### 0.12.0

- **Two-factor authentication (TOTP):** Settings gains a Two-factor authentication panel. Set up 2FA by adding the generated secret/`otpauth://` URI to any TOTP app, confirm a 6-digit code, and receive 8 one-time recovery codes (shown once, stored only as SHA-256 hashes).
- Password login for a 2FA-enabled account now returns a short-lived, single-use challenge (5 minutes, 5 attempts) instead of a session. The login screen switches to a two-step verification form accepting a TOTP code (RFC 6238 SHA-1, 6 digits, 30s, ±1 period skew) or a recovery code; each recovery code works once.
- Disabling 2FA requires the current password plus a valid TOTP or recovery code. Enable/disable events are audited as `auth.2fa`.
- New endpoints: `POST /api/auth/2fa` (verify login challenge), `GET /api/auth/2fa`, `POST /api/auth/2fa/setup`, `/enable`, `/disable`. Additive migrations add `users.totp_secret`, `totp_enabled`, `recovery_codes`.
- Unit tests cover RFC 6238 vectors, recovery-code consumption, full enable/login/recovery/disable API flow; Chromium test covers Settings setup, TOTP login, recovery-code login, reuse rejection and disable. Version 0.12.0.

### 0.11.0

- Added **Site files** quick link in the sidebar (plus a Dashboard quick link): `#/files?root=site` opens the File manager directly inside a website's document root, reusing the last site root opened this session or falling back to the first website. The Site files tile highlights while active, normal Files still opens the standard file manager, and the left panel lets you switch sites.
- Version 0.11.0.

### 0.10.0

- New **Quick links** grid in the sidebar: Websites, App store, Files, Databases, Email, Docker, Backups and Server tiles with active highlighting.
- Mobile-friendly navigation drawer: larger touch targets (48 px), close button, scrim, Escape-to-close, body scroll lock, safe-area padding, hidden drawer no longer blocks the toggle during its slide-out animation, and auto-close after navigating.
- One-click sidebar toggle is now visible on desktop too: collapses/expands the sidebar and remembers the choice in `localStorage`; on mobile it opens/closes the drawer with synced `aria-expanded` and labels.
- Version 0.10.0.

### 0.9.0

- New dashboard **System usage** panel: live CPU %, memory used/total/available, swap usage with zram detection (device + active compression algorithm like `zram0 zstd`), disk used/total/free, 1/5/15-minute load average and uptime.
- `GET /api/dashboard` now includes a `usage` object from `internal/system/usage.go`; panel refreshes every 5 seconds via the existing polling loop.
- Unit tests for zram algorithm parsing and usage snapshot; responsive 4/2/1-column layout; version 0.9.0.

### 0.8.2

- New App Store entry: **Adminer 6.3.4** (single-file database manager for MySQL/MariaDB and PostgreSQL) under Databases. LibreCP downloads the official `adminer-6.3.4.php`, installs it as `index.php` in a new PHP site with automatic HTTPS, and skips database/admin-account fields since Adminer authenticates with your existing database credentials.
- Single-file PHP app support in the app installer/UI (`no_admin`, raw `.php` download, no database provisioned); App Store now has 10 curated apps.
- New Adminer catalog test; version 0.8.2.

### 0.8.1

- Fix SMF installer: omit `db_type` from the forum-settings POST so SMF 2.1.8 runs `load_database()` and initializes `$db_connection` before `normalize_iri()` and its MySQL version check. Verified full installer flow (database → forum settings → population → admin → congratulations) on Debian 13.
- Version 0.8.1.

### 0.8.0

- New App Store entry: **Simple Machines Forum (SMF) 2.1.8** under Forums. LibreCP downloads the official v2.1.8 release source, copies its bundled installer/Settings template/SQL schema, creates a MariaDB database and drives the SMF web installer over HTTPS (database, forum settings with HTTPS board URL, database population, admin account), then removes the installer files.
- PHP app installs now bring the website up through Caddy before running the app installer, enabling HTTP-based installers such as SMF; rollback still removes the site, database and files on failure.
- New SMF catalog/error-extraction tests; version 0.8.0.

### 0.7.0

- New App Store entry: **Roundcube webmail** (latest 1.7 security release, official `roundcube/roundcubemail` Docker image) under a new **Email** category.
- Compose app templates now support multiple persistent volumes; Roundcube persists both its SQLite database (`/var/roundcube/db`) and generated config (`/var/roundcube/config`).
- Roundcube preconfigures IMAP (`ssl://mail.<domain>` port 993) and SMTP (`tls://mail.<domain>` port 587) from the install domain, sets the Elastic skin, archive/zipdownload plugins and 25 MB uploads. Users log in with their full mailbox address and password.
- Unit tests for Roundcube metadata, volume layout and mail-host derivation; version 0.7.0.

### 0.6.0

- New **automatic backups scheduler**: configure a daily or weekly schedule with a server-local time, choose scopes (panel state, static/PHP website files, MariaDB/PostgreSQL dumps), set retention (1–365 days) and enable/disable it from the Backups page.
- A background scheduler checks every 30 seconds, catches up on missed slots at startup, records running/last-run status, and prevents overlapping runs. “Run now” executes the configured scopes immediately.
- Automatic backups are marked `Auto` in the backups list and stored with the same `0600` local archives; retention prunes only automatic backups older than the configured days (manual backups are never pruned).
- New API: `GET /api/backups/schedule`, `PUT /api/backups/schedule`, `POST /api/backups/schedule/run`; new `backup_schedule` table and additive `backups.auto` migration; audit entry `backup.schedule`.
- New Backups page panel with schedule summary, next/last run, scope badges, configure modal and run-now action; unit/httptest and Chromium coverage; version 0.6.0.

### 0.5.1

- Packaging fix: include the updated `internal/panel/files_test.go` test helper in the release commit so `go vet`/tests pass in CI and the `v0.5.0` source tree is superseded. No runtime changes to the online uploader.
- Version 0.5.1.

### 0.5.0

- **Online uploader for the File manager:** floating Uploads dock with per-file progress/speed, two concurrent transfers, retry/cancel/dismiss/clear controls, minimizable panel, and automatic overwrite confirmation.
- **Large resumable uploads:** files over 8 MB use 4 MB chunked uploads (up to 2 GB) via `/api/files/upload/init`, `/chunk`, `/complete` and cancel via `DELETE /api/files/upload`; offsets are validated and retries resume from the last received byte. Multipart uploads support `mkdirs=1` for nested folder uploads.
- **Folder uploads and clipboard paste:** folder picker and drag-and-dropped directories preserve subfolders; pasted clipboard files/images are queued into the current folder.
- **Upload from URL:** `POST /api/files/upload-url` downloads external files (256 MB cap) with SSRF protections: http/https only, no embedded credentials, private/loopback/link-local/CGNAT/multicast/reserved IPs refused at dial time, max 5 redirects, filename from override/Content-Disposition/URL path.
- **Archive extraction:** `POST /api/files/extract` and an Extract row action for `.zip`, `.tar.gz`, `.tgz`, extracting safely into a new folder via a temp dir + atomic rename.
- New limits returned by `/api/files/roots` (`max_chunked_mb`, `max_url_mb`, `chunk_kb`); audit entries for URL uploads and extraction; unit/httptest and Chromium coverage; version 0.5.0.

### 0.4.0

- New **control panel self-update** on the dashboard: checks GitHub for the latest release, shows an Update button with release notes link, downloads the matching architecture archive, verifies the SHA-256 checksum from `checksums.txt`, extracts safely, atomically replaces the binary and re-execs the panel so the new version starts automatically.
- New API: `GET /api/update/check` (cached 10 minutes, `?force=1` for fresh checks) and `POST /api/update/apply` (auth + CSRF, disabled in dry-run); audit entry `update.apply`.
- New `LIBRECP_UPDATE_API_URL` setting; update panel shows current/latest versions and handles offline/error states.
- Unit/httptest coverage for version comparison, release lookup, checksum verification, binary replacement, failures and re-exec scheduling.
- Version 0.4.0.

### 0.3.1

- phpBB installer: download requests now use a CLI user agent accepted by `download.phpbb.com` (the previous custom agent was rejected with HTTP 403 from datacenter IPs).
- Flarum installer: `php flarum install` now receives a relative `--config=config.php` path (Flarum joins it with the install base directory), fixing the config-not-found exception during extension setup.
- Installer error summaries now include both the start and end of command output, so PHP CLI failures are readable in the panel.
- Version 0.3.1.

### 0.3.0

- New **App store** page under Hosting with one-click installers for WordPress, phpBB, Flarum, Uptime Kuma, Vaultwarden, Gitea and n8n.
- PHP installers: official archive download with safe extraction (strip root, reject symlinks/traversal/special files, 250 MB download / 450 MB unpack caps), automatic MariaDB database and user, generated credentials, app configuration, unattended install via the app's own CLI (`wp_install`, `phpbbcli.php install`, `php flarum install`) and Caddy HTTPS site creation.
- Docker installers: managed Compose stacks with persistent volumes, loopback-only ports, Caddy reverse-proxy HTTPS sites, and secrets stored in `0600` stack `.env` files.
- New API: `GET /api/apps`, `POST /api/apps/install`; new `app_installs` table; install modal with live PHP-FPM compatibility checks; installed-apps table; one-time credentials dialog; audit log entries (`app.install`).
- Version 0.3.0.

### 0.2.1

- **PHP-FPM setup:** the installer installs and starts `php-fpm`, `php-cli` and common extensions (mysql, curl, mbstring, xml, zip, gd, intl, bcmath, sqlite3), with `LIBRECP_SKIP_PHP=1` to opt out.
- **No more silent 502s:** `GET /api/php` reports which PHP-FPM sockets are running; the website dialog marks uninstalled versions and rejects missing ones with an `apt install` hint. Server-side validation refuses to save a PHP site when its FPM socket is absent, and the default version follows the highest installed pool (PHP 8.4 on Debian 13).
- Version 0.2.1.

### 0.2.0

- New **File manager** page: browse website roots, upload files (button or drag-and-drop, overwrite confirmation), create and edit text files in an in-browser editor, create folders, rename, download and delete (recursive folder delete requires typed confirmation).
- Confinement and safety: access limited to `LIBRECP_WEB_ROOT` and static/PHP site roots; traversal and symlink escapes rejected; atomic writes; existing mode/owner preserved and parent ownership inherited; uploads capped at 64 MB per request.
- Files shortcuts from the Websites table, hidden-file toggle and folder filtering, activity-log entries for file operations, and responsive/mobile layout.
- Version 0.2.0.

### 0.1.1

- Installer now installs Debian 13's split Docker packages (`docker.io`, `docker-cli`, `docker-compose`) and picks the right Compose package per distribution.
- Fixed the installer reading Debian's `VERSION` from `/etc/os-release` instead of the requested LibreCP release (which produced a malformed download URL).
- Installer now downloads the latest GitHub release by default (`LIBRECP_VERSION` can still pin a tag) and `--help` works when piped through `bash`.
- Docker's "not reachable" panel now shows the correct package commands for Debian and Ubuntu.

### 0.1.0

- Initial public release: websites (Caddy), Docker/Compose, MariaDB/MySQL and PostgreSQL tooling, Docker Mailserver email + DNS helpers, domains, BIND DNS, backups, dashboard, service control, audit log and embedded web UI.

## Security

LibreCP is root-equivalent administration. Put it behind HTTPS, restrict who can reach it, keep the host patched, and back up off-server. Read [SECURITY.md](SECURITY.md) before exposing it to the internet.

## License

[MIT](LICENSE) © 2026 Shafiq Noorzai
