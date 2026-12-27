# Architecture

VPSDeck is a single Go binary with an embedded single-page frontend and an embedded SQLite database.

```mermaid
flowchart LR
    subgraph Browser["Browser (embedded SPA)"]
        UI["Vanilla JS modules<br/>no build step"]
    end

    subgraph VPSDeck["vpsdeck serve (Go)"]
        API["net/http API<br/>sessions · CSRF · audit"]
        Panel["internal/panel<br/>REST handlers"]
        Integrations["internal/integrations<br/>Caddy · BIND · Docker · DB · Mail"]
        Store["internal/store<br/>SQLite"]
        Sys["internal/system<br/>metrics · services · runner"]
    end

    subgraph Host["Debian / Ubuntu host"]
        Caddy["Caddy<br/>Caddyfile + /etc/caddy/vpsdeck"]
        BIND["BIND 9<br/>zones.conf + /var/lib/bind/vpsdeck"]
        Docker["Docker Engine + Compose"]
        DMS["vpsdeck-mail container<br/>(Docker Mailserver)"]
        DB["MariaDB / MySQL<br/>PostgreSQL"]
        Systemd["systemd units"]
    end

    UI -->|"JSON + X-CSRF-Token"| API
    API --> Panel
    Panel --> Store
    Panel --> Sys
    Panel --> Integrations
    Integrations -->|"write, validate, reload"| Caddy
    Integrations -->|"zone files, check, reload"| BIND
    Integrations -->|"CLI (argv arrays)"| Docker
    Integrations -->|"docker exec / compose"| DMS
    Integrations -->|"mysql/psql/dump CLIs"| DB
    Sys -->|"systemctl"| Systemd
```

## Packages

| Path | Responsibility |
| --- | --- |
| `cmd/vpsdeck` | CLI entrypoint: `serve`, `doctor`, `version`, `help`; graceful shutdown |
| `internal/config` | Environment-driven configuration with Debian/Ubuntu defaults and dry-run path derivation |
| `internal/store` | SQLite schema, migrations, all persistence queries and models |
| `internal/system` | `Runner` abstraction (`LocalRunner` uses `exec.CommandContext` without a shell), host facts, `/proc`-based metrics collector, systemd services, security posture |
| `internal/integrations` | Caddy, BIND, Docker/Compose, MariaDB/PostgreSQL, Docker Mailserver, the confined file manager (`files.go`), app catalog/install helpers (`apps.go`) and the release updater (`updater.go`), plus validators |
| `internal/panel` | HTTP server, routes, auth/session middleware, CSRF, audit logging, handlers, backups, file manager, app-store installers and panel self-update |
| `web` + `web/static` | Embedded SPA: `app.js`, `js/runtime.js`, `js/ui.js`, thirteen page modules (including `files.js` and `apps.js`), one stylesheet, self-hosted fonts |
| `scripts/install.sh` | Self-contained Debian/Ubuntu installer |
| `packaging/` | Reference systemd unit and environment file |

## Request lifecycle

1. The SPA calls `/api/...` with the session cookie (`vpsdeck_session`, HttpOnly, SameSite=Lax, `Secure` when the request arrived over HTTPS or `VPSDECK_SECURE_COOKIES=1`).
2. `auth` middleware hashes the cookie token (SHA-256), loads the session + user from SQLite, rejects expired sessions, and for `POST`/`PUT`/`PATCH`/`DELETE` compares the `X-CSRF-Token` header with the session's CSRF token using constant-time comparison.
3. Handlers validate input, perform work, write an audit row (`activity`) with user, action, target, status, detail and IP, then return JSON. Errors are always `{"error":"..."}` with a meaningful status code.
4. Security headers on every response: strict CSP (`script-src 'self'`, no inline scripts, local fonts), `X-Content-Type-Options`, `X-Frame-Options: DENY`, `Referrer-Policy`, `Permissions-Policy`.
5. Login attempts are rate limited per IP (8 per 5 minutes) and reset on success. Setup is only possible while no user exists, guarded by a mutex.

## Integration mechanics

### Websites (Caddy)

- Each active site is rendered to `site-<id>.caddy` in `VPSDECK_CADDY_SITES_DIR` (default `/etc/caddy/vpsdeck`). The main Caddyfile imports that directory with `import /etc/caddy/vpsdeck/*.caddy`.
- `Caddy.Sync` takes a snapshot of existing `site-*.caddy` files, writes the desired state, removes snippets for disabled/deleted sites, then:
  - **live mode:** checks the Caddyfile imports the sites directory, runs `caddy validate --config <Caddyfile> --adapter caddyfile`, then `systemctl reload caddy`. Any failure restores the snapshot.
  - **dry-run mode:** generates the snippets plus a standalone `generated/caddy/Caddyfile` under the data directory and validates it with `caddy validate` when the binary exists. Caddy is never reloaded.
- Site types:
  - `static`: `root *`, `encode zstd gzip`, `file_server`.
  - `php`: same plus `php_fastcgi unix//run/php/php<version>-fpm.sock`. Before saving a PHP site, validation checks that the socket exists (or points at `VPSDECK_PHP_SOCKET_DIR`); `GET /api/php` reports the running pools to the UI, and the default version is the highest installed (8.4 on Debian 13). The installer installs `php-fpm`, `php-cli` and common extensions and starts the FPM service.
  - `proxy`: `reverse_proxy <upstream>`.
- TLS modes: `auto` (Caddy/Let's Encrypt), `internal` (`tls internal`), `custom` (`tls <cert> <key>`), `off` (`http://` addresses).
- Document roots must be inside `VPSDECK_WEB_ROOT` unless `VPSDECK_ALLOW_EXTERNAL_ROOTS=1`. New static/PHP roots get a starter `index.html`.
- A duplicate domain or overlapping alias returns `409 Conflict`; a newly added site is rolled back if Caddy rejects the generated config.
- **Per-site edge controls (0.39.0):** `store.Site.Edge` (`hsts`, `hsts_subdomains`, `redirects`, `custom_headers`, `static_cache_ttl`; columns on `sites`, additive migration) is rendered by `Caddy.RenderSite`: redirects become `@vpsdeck_redir_<n> path <from>` + `redir` lines, HSTS (only when TLS is not off) and custom headers join the `header` block, and a `@vpsdeck_static` path matcher gets `Cache-Control: public, max-age=<ttl>`. `panel/site_edge.go` validates inputs (path/URL rules, status codes, header names/values, TTL bounds, HSTS requires TLS) and exposes `GET/PUT /api/sites/{id}/edge`; the PUT saves, syncs Caddy, and restores the old settings + re-syncs on failure (audit `site.edge`). UI: the shield button in Websites opens the edge modal.

### App store

- `GET /api/apps` returns the curated catalog (`internal/integrations/apps.go`) plus `app_installs` records and detected PHP-FPM versions. `POST /api/apps/install` validates the request, serializes installs with a mutex, and runs either the PHP or Compose installer with a 10-minute background context so a client disconnect does not leave a half-finished install.
- **PHP app sequence (WordPress, phpBB, Flarum):**
  1. Choose the highest installed PHP-FPM version meeting `php_min` (or use the requested one) and require its socket under `VPSDECK_PHP_SOCKET_DIR`.
  2. Download the official archive over HTTPS into a temp directory (`MaxAppArchiveDownload` 250 MB) and extract it safely: top-level strip, no absolute paths or `..`, no symlinks/hard links/special files, 450 MB/25,000-file caps, permissions normalised to 0644/0755 (`ExtractArchive`).
  3. Create the site document root under `VPSDECK_WEB_ROOT`, chown the tree to `www-data`, create a dedicated MariaDB database and user with generated credentials (`s.db.CreateDatabase`).
  4. Write app configuration:
     - WordPress: `wp-config.php` (DB constants, random salts, `WP_HOME`/`WP_SITEURL`), then run `wp_install()` in a one-off PHP CLI script.
     - phpBB: official `install/phpbbcli.php install <config.yml> -n` with `mysqli`, HTTPS server vars and the admin/board settings; remove `install/` afterwards.
     - Flarum: official `flarum` CLI with a JSON config (`driver: mariadb`, base URL, admin, forum title); the prebuilt archive already contains `vendor/`, so no Composer is needed.
     PHP CLI runs as `www-data` with `cmd.Dir` set to the site root and `SysProcAttr.Credential` when the panel runs as root (`runPHPAs`).
  5. Create the PHP website record, sync Caddy (validation + rollback), save the `app_installs` row, and return one-time credentials. Any failure drops the database, deletes the site (and syncs Caddy), and removes the document root.
- **Compose app sequence (Roundcube, Uptime Kuma, Vaultwarden, Gitea, n8n):** pick a free loopback port, generate a slug `<app>-<4 random chars>`, render a single-service Compose YAML (`BuildAppCompose`) with a named `data` volume (plus `data2` for Roundcube's config directory) and loopback port binding, write secrets to a `0600` `.env` (for `VAULTWARDEN_ADMIN_TOKEN`), and deploy through `Docker.DeployCompose` (which validates with `docker compose config -q` and rolls back on failure). Roundcube's env derives `ssl://mail.<base-domain>:993` and `tls://mail.<base-domain>:587` from the install domain, uses SQLite and enables archive/zipdownload plugins; its stack also joins the `vpsdeck-mail_default` external network (Docker isolates bridge networks, so this is what lets the webmail container reach the Docker Mailserver — the mail compose advertises the mail hostname as a network alias; install fails with a clear message when the mail network does not exist). Then create a proxy website pointing at `127.0.0.1:<port>`, sync Caddy, save the install record, and return the app URL plus generated credentials. Rollback brings the stack down and removes the stack directory, site and record.
- Archive extraction, download limits, password generation, app config templates, Compose YAML generation and PHP selection are unit-tested in `internal/integrations/apps_test.go`; panel tests cover catalog/validation, Compose deployment, env files and download-failure cleanup.

### Control panel updates

- `GET /api/update/check` calls `CheckForUpdate` (`internal/integrations/updater.go`) against `VPSDECK_UPDATE_API_URL` (GitHub's latest-release endpoint by default), compares the release tag with `config.Version`, and returns current/latest/update-available plus release notes URL and the matching `vpsdeck-linux-<GOARCH>.tar.gz` / `checksums.txt` asset URLs. Results are cached for 10 minutes; `?force=1` bypasses the cache. The response also reports `can_update` and a reason (dry-run mode, non-Linux, unwritable binary directory).
- `POST /api/update/apply` re-checks GitHub (never trusts a stale cache), requires an update, then:
  1. Downloads `checksums.txt` and the release archive into a `0700` temp directory with size caps.
  2. Compares the archive SHA-256 with the release checksum before unpacking; mismatch aborts.
  3. Extracts with `ExtractArchive` (same traversal/symlink/size protections as the app store) and requires a Linux ELF `vpsdeck` binary in the archive.
  4. Writes the new binary to a temp file beside the running executable, `chmod 0755`, `fsync` and atomic `os.Rename` over the target.
  5. Audits `update.apply`, returns `{ok, version, restarting:true}` and schedules `syscall.Exec` of the replaced binary with the same argv/env. The process keeps its PID under systemd; SQLite sessions and CSRF tokens survive. The SPA polls `/api/health` until the new version responds, then reloads.
- If replacement or re-exec fails, the error is returned/logged; the old process keeps running and the next restart picks up the new binary. Self-update is rejected in dry-run mode and when the binary directory is not writable.
- Tests cover version comparison, release lookup/filtering, checksum mismatch, non-ELF rejection, atomic replacement, failure paths, dry-run rejection and the re-exec callback.

### Authentication

- Users are stored in SQLite with bcrypt password hashes; sessions store only SHA-256 token hashes with HttpOnly cookies (12 h, or 7 days with “remember me”), per-session CSRF tokens, login rate limiting, and audit logging.
- TOTP two-factor authentication (`internal/panel/twofa.go`): `users.totp_secret`, `totp_enabled`, `recovery_codes` (SHA-256 hashes). Setup/verify use RFC 6238 SHA-1 6-digit codes with ±1 period skew. Login with 2FA enabled returns a single-use 5-minute challenge stored hashed in `Server.twofaChallenges`; `POST /api/auth/2fa` verifies TOTP or consumes one recovery code, then starts the session. Challenge attempts are capped at 5 and IP-rate-limited; enable/disable endpoints require an authenticated session + CSRF, and disable requires the current password plus a valid code.
- **Required 2FA for administrators (0.43.0):** setting `require_admin_2fa`. When on, `handleLogin` returns `two_factor_setup_required` with a 15-minute challenge for admin accounts without TOTP; `POST /api/auth/2fa/setup-challenge` issues the secret/QR, `POST /api/auth/2fa/enable-challenge` verifies the code, enables TOTP, generates recovery codes and starts the session. `PUT /api/auth/2fa/require` (admin only, audited as `auth.2fa_policy`) toggles the policy and refuses to enable it unless the acting admin already has 2FA. `GET /api/auth/2fa` adds `required_for_admins` and `is_admin`. The login page renders the forced-enrollment screen (QR, secret, code, recovery codes). Tests: `twofa_policy_test.go`.
- Tests: `twofa_test.go` covers RFC 6238 vectors, recovery code consumption, full setup → login challenge → TOTP/recovery verification → reuse rejection → disable flow; Chromium verifies the Settings modal, login form and recovery code display.

### File manager

- Allowed roots are built on every request from `VPSDECK_WEB_ROOT` (location id `base`) plus each static/PHP site's document root (`site-<id>`). Proxy sites are skipped; roots outside the web root are only included when `VPSDECK_ALLOW_EXTERNAL_ROOTS=1`.
- The SPA sends only a location id and a path relative to that root — never a filesystem path. `CleanRelPath` rejects `..`, absolute paths, backslashes, NUL/control characters and over-long components; `lstatParentChain` walks every parent with `Lstat` and refuses symlinks. The location root itself comes from trusted configuration.
- Reads: `List` returns type/size/mtime/mode plus an `editable` hint (text extension and ≤ 1 MiB). `ReadText` rejects directories, symlinks, binaries (NUL or invalid UTF-8) and files over 1 MiB.
- Writes (`WriteText`, uploads) use a temp file + chmod/chown + rename in the destination directory. Existing files keep their mode and owner; new files/folders inherit the parent directory's owner with 0644/0755 so web-server processes can still manage them. Editor saves are capped at 2 MiB; upload requests at 64 MiB.
- Upload conflicts are checked before writing anything; a 409 returns the conflict list so the UI can ask to overwrite. Overwrites replace files atomically and preserve regular-file mode/owner.
- Rename only changes the final component in place. Delete removes files/symlinks directly; folders need `recursive=1` (the UI requires typing the folder name) and the location root can never be renamed or deleted.
- **Online uploader (0.5.0):** drag-and-drop files and folders to preserve structure, a folder picker, clipboard paste, upload from URL (http/https only, SSRF-safe dialer blocking private/loopback/link-local/CGNAT/multicast IPs, max 5 redirects, 256 MB), and a minimizable Uploads dock with per-file progress, speed, two concurrent transfers, retry/cancel/dismiss/clear. Files over 8 MB use 4 MB resumable chunks up to 2 GB (`upload/init`, `upload/chunk`, `upload/complete`, abort via `DELETE /api/files/upload`), with offset validation and server-side session expiry. Archive files get an Extract action via `ExtractFile`, which validates the archive, unpacks with `ExtractArchive` into a temp folder beside the target and renames atomically on success.
- Every mutation is recorded in the activity log as `file.write`, `file.mkdir`, `file.upload`, `file.rename`, `file.delete` or `file.extract` with the location and relative path, never file contents.

### DNS & domains (BIND)

- Domains and DNS records live in SQLite. Records are validated and normalised before saving: A/AAAA via `net.ParseIP`, hostnames via label rules, CAA and SRV syntax, TTL 60–86400, priority 0–65535, relative names (`@`, `*`, `_dmarc`, `mail._domainkey`, …).
- `RenderZone` creates a standards-shaped primary zone: `$ORIGIN`, SOA with serial, default `ns1`/`ns2` (or explicit apex NS records), TTLs, quoted/split TXT strings (255-byte chunks), fully qualified CNAME/MX/NS/SRV targets.
- `BIND.Sync` stages each zone in a temp directory, runs `named-checkzone <domain> <file>` when available, writes `db.<domain>` files to `VPSDECK_DNS_ZONES_DIR`, writes a single aggregate `zones.conf` to `VPSDECK_DNS_CONF_DIR`, runs `named-checkconf` (live mode) and `systemctl reload named`, restoring all previous files on any failure. Serials advance monotonically even for two applies within the same second.
- The installer adds one line to `/etc/bind/named.conf.local`: `include "/etc/bind/vpsdeck/zones.conf";`. No glob support is required from BIND.
- Zone export and DNS lookups (`A`, `AAAA`, `CNAME`, `MX`, `TXT`, `NS`, `SRV`, and `CAA` via `dig`) are available even when BIND is absent.

### Docker

- `Docker` wraps the Docker CLI (`-a --no-trunc` JSON lines for containers, stats merged by name because `docker stats` reports short IDs, images, volumes, networks, `compose ls`). No Docker SDK is required.
- Container creation validates image references, names, port mappings, environment keys, volume mappings, restart policy, network and hostname before building an argv array for `docker run -d`. Values are never passed through a shell.
- Compose stacks live under `<data>/stacks/<slug>/docker-compose.yml` (mode 0600, directory 0700) and are deployed as project `vpsdeck-<slug>`. A new or edited file is validated with `docker compose config -q`; on failure the previous file is restored. External Compose projects on the host are listed read-only.
- Inspect returns a compact detail model. The UI masks environment values whose keys look sensitive (`PASS`, `TOKEN`, `SECRET`, `KEY`, `CREDENTIAL`, `AUTH`) and offers a reveal toggle.
- Dry-run skips `compose up` but still validates the file; direct container/image/volume/network actions are always live Docker operations.

### Databases

- **MariaDB / MySQL:** uses `mysql` (or `mariadb`) over the local socket as `root` by default. Queries go through `information_schema` / `mysql.user` and a batch/raw TSV parser for the SQL console. Database creation runs `CREATE DATABASE`, `CREATE USER` (host `localhost`, or `%` when remote access is enabled) and `GRANT` with backtick-quoted identifiers and escaped literals.
- **PostgreSQL:** uses `runuser -u postgres -- psql` by default (`VPSDECK_PSQL_OS_USER=none` disables `runuser`). Creation runs `CREATE ROLE … LOGIN PASSWORD` then `CREATE DATABASE … OWNER`; a failed `CREATE DATABASE` drops the freshly created role. SQL console output uses `psql --csv` and Go's CSV reader.
- **SQL console:** 1,000-row result cap, 20-second command timeout, 100 KB statement cap, database name must be a strict identifier. Every query is audited with its first 160 characters.
- **Dumps:** `mysqldump`/`mariadb-dump --single-transaction --quick --routines --triggers --events` or `pg_dump --no-owner --no-privileges`; written with mode 0600 into the backups directory and recorded as a `database` backup.
- Passwords are generated with `crypto/rand` (24 chars), returned once in the response, and never stored.

### Email (Docker Mailserver)

- `Mail.Deploy` prepares `<data>/mail/` with Compose and env files and persistent DMS volumes (`config`, `mail-data`, `mail-state`, `mail-logs`), plus `certs/` mounted at `/etc/ssl/mail/`.
- TLS: if `/etc/letsencrypt/live/<hostname>/{fullchain.pem,privkey.pem}` exist they are copied; otherwise a 2048-bit RSA self-signed certificate is generated with Go's `crypto/x509`. Trusted TLS requires replacing the certificate files and restarting the container.
- Environment: Rspamd enabled (spam/DKIM), OpenDKIM/OpenDMARC/policyd-spf legacy services disabled, ClamAV off (memory saving), quotas on, spoof protection on, manual TLS paths, optional `POSTMASTER_ADDRESS`.
- Account operations call `docker exec vpsdeck-mail setup …`:
  - `setup email add <email> <password>` then `setup quota set <email> <n>M` (rolled back with `setup email del -y` if quota fails)
  - `setup email del -y <email>`, `setup email update <email> <password>`
  - `setup alias add|del`
  - `setup config dkim --force domain <domain> selector mail`, then reads `/tmp/docker-mailserver/rspamd/dkim/<domain>-mail.public.dns.txt`
- The panel mirrors mail domains, mailboxes and aliases in SQLite for display and counts. Operations fail cleanly if the container is not deployed or not running. If the mirror insert fails after DMS succeeded, the DMS change is rolled back.
- Email DNS checklist: MX (`@ → mail host`, priority 10), SPF (`v=spf1 mx ~all`), DMARC (`v=DMARC1; p=none; rua=mailto:postmaster@<domain>`), DKIM (`mail._domainkey`), and a host A record when the mail hostname sits inside the managed zone. "Add missing records to zone" inserts missing values into the local DNS zone and runs the BIND sync.
- **Mail DNS via Cloudflare (0.35.0):** `cloudflareMailRecords` matches a mail domain (one not in BIND Domains) against the connected Cloudflare zones (10 s timeout) and converts zone records with `cfDNSRecordsAsStore` (relative names, TXT quotes stripped); `handleEmailOverview` sets `dns_provider` (`bind`/`cloudflare`/`external`) on each domain view so requirements are evaluated against the Cloudflare zone. `handleConfigureMailDNS` falls back to `configureMailDNSCloudflare`, which creates only missing in-zone MX/SPF/DMARC/DKIM records through `integrations.Cloudflare.CreateRecord` (MX priority 10; `CFRecord` carries `priority` on create/update) and audits `email.dns`. `handleSiteDNSCheck` now expects the configured mail hostname (`mailHostname()`) rather than `mail.<domain>`. Tests: `TestMailDNSCloudflarePublish`, `TestCFDNSRecordsAsStore`.
- **Mail ops (0.44.0):** `Mail.SetMailboxQuota` (`setup quota set <email> <n>M`, `setup quota del` for 0), `Mail.QueueStatus`/`Mail.FlushQueue` (`postqueue -p` / `postqueue -f`); `PUT /api/email/mailboxes/{id}/quota` and `POST /api/email/queue/flush` in `panel/email.go`, with `queue` count added to `GET /api/email`. `tryPublishMailDNSCloudflare` best-effort creates missing mail DNS records in the Cloudflare zone after `POST /api/email/domains` and `POST /api/email/domains/{domain}/dkim` (audited `email.dns_auto`; no-op without a matching zone). UI: quota button + modal, Mail queue panel with Flush. Tests: `email_ops_test.go`.

- **Create/delete (0.25.0):** `CloudAPI.Options` loads regions/sizes/images/SSH keys per provider; `CloudAPI.CreateServer` validates the name and IDs and maps to each provider's create API; `CloudAPI.DeleteServer` destroys by ID. Panel handlers `handleCloudProviderOptions`, `handleCloudCreateServer`, `handleCloudDeleteServer` expose the options/create/delete endpoints and audit actions. Frontend `providers.js` adds Create server modal dropdowns and typed-confirmation Delete buttons; tests `TestCloudProviderOptionsCreateDelete`, `TestCloudProviderCreateDeleteAPI`.

- **Panel/server power controls (0.31.0):** admin-only endpoints `POST /api/server/restart-panel` (requires `confirm:true`) and `POST /api/server/reboot` (requires `confirm:"REBOOT"`). Panel restart uses the same self re-exec mechanism as updates/panel restore after ~800ms; server reboot responds first, audits, then runs `systemctl reboot` after 1.5s via the system runner. Both are simulated in dry-run, blocked for non-admin roles (middleware role check plus handler guard), and audited. UI hides buttons for non-admin and uses typed `REBOOT` confirmation.
- **Cloudflare sync ownership & diff (0.32.0):** `cloudflare_dns_records.created_by_vpsdeck` (migrated default 0) records ownership. `buildCloudflareSyncPlan` only emits `delete` for owned links; unmanaged stale links are unlinked locally (`UnlinkIDs`) and counted as `kept_unmanaged`. `applyCloudflareSyncPlan` enforces a second safety check (`LinkOwned && Managed`) before any delete. `POST /api/cloudflare/sync-sites` supports `{preview:true}` (read-only plan: create/update/delete ops with old/new content/proxied) and `{confirm:true}` (re-plans then applies); any other body is 400. The Cloudflare UI renders the preview diff in a confirmation modal before applying. Tests in `cloudflare_sync_test.go` and `cloudflare_auto_test.go`.
- **Cloudflare sync existing sites (0.30.0):** `POST /api/cloudflare/sync-sites` requires a configured Cloudflare token and iterates all sites with `syncSiteCloudflareDNSMode(..., force=true)`; it only creates/updates desired A/AAAA/www CNAME records and deletes records tracked in `cloudflare_dns_records` for the site that are no longer desired. Non-matching zones return no-op. Summary + errors audited as `cloudflare.dns_sync`; UI Sync button asks for confirmation before running.
- **Cloudflare auto DNS (0.29.0):** `panel/cloudflare_auto.go` syncs A/AAAA/www CNAME records via the stored Cloudflare token when `cloudflare_auto_dns` is not `0`; it matches the longest zone suffix, updates existing records by name/type in place, tracks record IDs in `cloudflare_dns_records`, and removes stale records on domain change or site delete. Failures never block website create/update/delete; they are audited as `cloudflare.dns_auto` failed. `cloudflare_auto_dns_proxied=1` sets proxied=true; default is DNS-only so Caddy can issue certificates directly. Tests: `TestCloudflareAutoDNSOnSiteLifecycle`.

### Webhooks and panel events

- `integrations/notify_webhooks.go`: `ValidateWebhookURL`, `SendSlackWebhook`, `SendDiscordWebhook`, `SendGenericWebhook` (HMAC-SHA256 signature header). `panel/notifications.go` adds Slack/Discord/generic fields to `NotificationConfig`, channel selection, test support, and `formatWebhookText`. `s.audit` calls `notifyEvent("panel.event", …)` for audited actions when `EventPanelEvents` is enabled (excluding auth.login/logout and notification config/test). UI `pages/notifications.js` adds three webhook cards + panel events checkbox. Tests: `TestWebhookSenders`, `TestWebhookNotificationChannelsAndPanelEvents`.
- **Website health checks & alerting depth (0.40.0):** `panel/site_health.go` probes every active site with an HTTP GET (`checkSiteHealth`; TLS verification skipped so internal/self-signed certificates still count; 2xx/3xx = Up). `runSiteHealthChecks` runs the sites concurrently, stores results in the new `site_health` table (URL, status, latency, error, consecutive failures, last OK — `GET /api/sites` returns `health`; `POST /api/sites/health/check` runs checks on demand), and when notifications are enabled with `event_site_down` fires a **Website down** alert after two consecutive failures (30-minute cooldown, `alert_state` key `site:<domain>`) plus a **Website recovered** alert. `StartSiteHealthMonitor` ticks every 60 s next to the backup scheduler and alert monitor. `runAlertMonitorTick` also calls `checkCertificateExpiryAlerts`: certificates from `collectCertificates` expiring within `cert_expiry_days` (default 14, 1–90) trigger a daily **Certificate expiring** alert (`cert:<source>:<name>` state) and a cleared alert once renewed or removed. Tests: `TestSiteHealthChecksAndAlerts`, `TestCertificateExpiryAlerts`.

### Scoped tokens and sessions

- `api_tokens.scopes` is stored comma-separated and exposed as a JSON array. `panel/roles.go` implements `sessionFromAPIToken` returning scopes and `tokenScopeAllowed`; `auth.go` applies role checks then scope checks before CSRF (bearer requests skip CSRF). `panel/sessions.go` + `store/session_info.go` list non-expired sessions with 16-char hash prefixes and support revoke by prefix (own user unless admin), revoke-others, and current-session protection. Settings UI adds scope checkboxes, permissions column, Active sessions panel and revoke actions; tests `TestScopedAPITokens`, `TestActiveSessionsListAndRevoke`.

### Secrets and restore internals

- `internal/store/secrets.go`: key loading (`VPSDECK_SECRET_KEY` or `<dataDir>/secret.key` 0600), AES-256-GCM `sealSecret`/`openSecret` (`enc:v1:` prefix), sensitive-key matching (password/passphrase/secret/token + `notifications` JSON), legacy settings and remote-server token migration at `Open`. Store `GetSetting`/`SetSetting` and remote-server methods encrypt/decrypt transparently.
- `internal/store/panel_restore.go`: `ValidatePanelDB` (SQLite header, `PRAGMA integrity_check`, users/sessions/settings tables, ≥1 user) and `applyPendingPanelRestore` called at `Open` before opening the DB (copies current DB to `vpsdeck.db.pre-restore`, removes stale WAL/SHM, renames `restore-pending.db` into place).
- `panel/restore.go`: panel snapshot extraction from tar.gz (limits, avoids devices/symlinks), staging + self re-exec; `panel/offsite_restore.go`: remote file list, streaming download/decryption, filename parsing (`panel-*`, `site-<domain>-<ts>.tar.gz`, `db-<engine>-<db>-<ts>.sql`) and restore dispatch with safety backups.
- `integrations/remote_backup_list.go`: WebDAV PROPFIND list + GET download, S3 ListObjectsV2 + GET with SigV4, `.enc` decryption. Tests: `store/secrets_test.go`, `panel/restore_panel_test.go`, `panel/offsite_restore_test.go`.

### Cloud providers

- `internal/integrations/cloud_providers.go` defines normalized `CloudServer`/`CloudAPI` clients for Hetzner, DigitalOcean, Vultr and Linode (list + start/stop/reboot with per-provider endpoints and error message parsing). `panel/cloud_providers.go` stores tokens in `cloud_provider_token_<id>` settings, validates tokens via `ListServers` before saving, lists providers concurrently, and exposes `GET /api/cloud-providers`, `PUT /api/cloud-providers/{provider}`, `POST /api/cloud-providers/{provider}/servers/{id}/action`. UI `pages/providers.js`. Tests cover each provider's parsing/action paths and the panel API (token redaction, validation, actions, disconnect, audit).
- **Cloud create depth (0.45.0):** `CloudAPI.AddSSHKey` uploads a validated public key (per-provider POST) and returns a selectable `CloudOption`; `POST /api/cloud-providers/{provider}/ssh-keys` exposes it (audited `cloud.ssh_key`). `CloudCreateRequest` adds `bootstrap` + `panel_domain`: `CloudInitVPSDeck` renders a `#cloud-config` running the installer (`VPSDECK_DOMAIN=…` when set), sent as `user_data` (Hetzner, DigitalOcean), base64 `user_data` (Vultr) or `metadata.user_data` (Linode). UI: inline **Add key** form and the cloud-init checkbox in the create modal. Tests: `cloud_providers_bootstrap_test.go`.

### Cloudflare, Git, deliverability and remote servers

- Cloudflare client (`internal/integrations/cloudflare.go`) + `panel/cloudflare.go`: token in settings, zones/records/TLS endpoints and `pages/cloudflare.js`.
- **Cloudflare website DNS check (0.36.0):** `GET /api/cloudflare/site-check` (`panel/cloudflare_check.go`) is read-only: it lists zones and (cached per zone) records, builds expected records with `cloudflareDesiredRecords` (public IPs + `cloudflare_auto_dns_proxied`), and for each site compares name/type/content/proxied. Results: per-site `status` (ok, wrong, missing, no_zone, error), per-record checks with `expected`/`found`/`detail`, and `summary`/`record_summary` counts. UI `pages/cloudflare.js` adds **Check websites** → a modal with an “Only show problems” filter and a **Fix with sync** button that posts `POST /api/cloudflare/sync-sites {confirm:true}`, shows the result, re-runs the check and repaints the modal in place (button hidden once no problems remain). Tests: `cloudflare_check_test.go`.
- Git deploy (`panel/git_deploy.go`, `git_deploys` table, Websites modal): URL/branch validation, clone/fetch/reset via Runner, ownership restore, audit.
- **Git releases & rollback (0.33.0):** `panel/git_releases.go` + `git_releases` table; archives live under `<data>/git-releases/<site>/` and the newest `gitReleaseKeep` (10) are kept. `handleDeployGit` records a `before_deploy` snapshot before a redeploy and a `deploy` snapshot after success; `GET /api/sites/{id}/git/releases` lists them and `POST /api/sites/{id}/git/rollback` (`{release_id, confirm:true}`) first saves a `before_rollback` safety release, then swaps the chosen archive into the root via `swapSiteRootFromArchive` (shared with site backup restore: safe extract, ownership/mode preserved, atomic rename swap). Audited as `site.git_rollback`; the Websites Git modal renders the release table and a rollback confirmation.
- **Certificates & renewal (0.33.0):** `panel/certificates.go` scans `<CaddyDataDir>/certificates/<issuer>/<name>/*.crt`, `<LetsEncryptDir>/live/<name>/cert.pem` (renewable when `renewal/<name>.conf` exists) and website `CertFile` paths for `tls_mode=custom`; `certificateEntry` reports domains, issuer, expiry, `days_left`, `status` (expired / expiring ≤30 days / valid), matched websites and `renewable`. `GET /api/certificates`; `POST /api/certificates/renew` takes `{source:"caddy"|"certbot", name, confirm:true}` or `{all:true, confirm:true}`. Caddy renewal moves the certificate dir's files to `<data>/cert-backups/<name>-<ts>`, runs `systemctl reload caddy`, polls (default 45 s, `certRenewTimeout`) for a certificate with a different serial, and restores the originals + reloads again on timeout; Certbot renewal runs `certbot renew --force-renewal --cert-name <name>`. Audited as `certificates.renew`; UI `pages/certificates.js`. Each `certificateEntry` also carries `unused` (no website match), `in_caddy_config` (one of its domains appears in the main Caddyfile or a file in `CaddySitesDir`) and `removable` (Caddy-sourced, unused and not config-referenced); `GET /api/certificates` summary adds `unused`/`removable`. `POST /api/certificates/cleanup` (`{confirm:true}`) removes the storage folder of every removable certificate (name validated, path confined under `<CaddyDataDir>/certificates`, audited as `certificates.cleanup`); Certbot/custom certificates and Caddy-config-referenced domains are never touched. The page has a “Hide unused” checkbox and a “Clean up unused (N)” action showing a confirmation dialog.
- Deliverability (`panel/deliverability.go`, `pages/deliverability.js`): per-mail-domain DNS checks with `net.DefaultResolver` + `docker exec postqueue -p` queue count; pure helpers `findSPF/findDMARC/findDKIM/parseQueueCount` tested.
- Remote servers (`panel/remote_servers.go`, `remote_servers` table, `pages/servers.js`): CRUD + GET-only checks (`/api/health`, `/api/dashboard`) with optional Bearer token; token redacted in API and UI.
- Tests: `TestCloudflareClient`, `TestGitDeployAPI`, `TestGitReleasesAndRollback`, `TestGitReleasePrune`, `TestCertificatesListing`, `TestRenewCaddyCertificate`, `TestRenewCaddyCertificateRestoresOnTimeout`, `TestRenewCertbotCertificate`, `TestRenewAllCertificates`, `TestRemoteServersAPI`, `TestDeliverabilityHelpers`.

### Cron and PHP settings

- `cron_jobs` + `panel/cron.go`: validate 5-field cron expressions (`validCronField`) and single-line commands, render all jobs (enabled active, disabled commented) to `s.cronFile` (`VPSDECK_CRON_FILE` env or `/etc/cron.d/vpsdeck-managed`) via temp-file + rename, and expose `GET|POST /api/cron`, `PUT|DELETE /api/cron/{id}`.
- `site_php_settings` + `panel/php_settings.go`: validates PHP size/time/display settings, merges a marker-delimited managed block into `<site root>/.user.ini` preserving existing lines and ownership/mode, then saves DB settings; APIs `GET|PUT /api/sites/{id}/php-settings`. Frontend `pages/cron.js` and the PHP settings modal in `pages/websites.js` provide the UI; tests `TestCronAPIAndManagedFile`, `TestPHPSettingsAPI`.

### Users, roles and API tokens

- `users.role` is one of `admin`, `operator`, `viewer`; sessions join the live user row so role changes are immediate. `panel/roles.go` enforces access in `s.auth`; `panel/users_tokens.go` implements user CRUD and token create/list/delete. `api_tokens` stores `user_id`, `name`, `prefix`, `token_hash` (SHA-256), timestamps and optional `expires_at`; Bearer auth in `auth.go` synthesizes a session with `tokenAuthKey` and skips CSRF. Tests: `TestUsersRolesAndAPITokens` (role matrix, token redaction/use/revocation, last-admin/self safeguards); Chromium Users + tokens flow.
- Frontend: `pages/users.js` (admin-only nav item, create/role select/delete) and the API tokens panel in `pages/settings.js` (create modal with one-time credential display, revoke).

### Logs and app actions

- `GET /api/logs?source=&lines=` resolves allowlisted sources (journal units `vpsdeck`/`caddy`/`auth`, files `/var/log/php8.4-fpm.log` + slow log via 1 MB tail, Docker containers via `docker logs`) and returns lines plus the source list. Frontend `pages/logs.js` handles source/line selection, client-side filter, auto-refresh timer and download.
- `POST /api/apps/installed/{id}/update|restart` and `GET /api/apps/installed/{id}/logs` operate only on managed Compose app records with a `stack_slug`; `Docker.ComposeAction` supports pull/up/restart and `Docker.ComposeLogs` runs `docker compose logs`. `TestAppActionEndpoints`, `TestLogsAPI`, `TestTailLogFile` cover the handlers.

### Security center

- `GET /api/security` aggregates `integrations.FirewallStatusInfo` (UFW status + `ufw show added`), `SSHStatusInfo` (`sshd -T`), `Fail2banStatusInfo` (`fail2ban-client status` + per-jail details), and `UpdatesStatusInfo` (unattended-upgrades service, `/var/run/reboot-required`, log tail, `apt-get -s upgrade` counts).
- Mutations (`POST /api/security/firewall/allow`, `DELETE /api/security/firewall/rule`, `POST .../enable|disable`, `POST /api/security/fail2ban/unban`, `PUT /api/security/ssh`) require auth + CSRF, are rejected in dry-run, validate inputs, and audit to `security.firewall` / `security.fail2ban` / `security.ssh`. UFW enable refuses unless the SSH port has an allow rule. SSH hardening writes `/etc/ssh/sshd_config.d/99-vpsdeck.conf`, runs `sshd -t`, reloads `ssh`, restores the previous file on failure, and refuses password/root-login weakening without root authorized_keys.
- **SSH key manager (0.43.0):** `integrations/ssh_keys.go` parses/normalizes `authorized_keys` lines (`ParseSSHPublicKey`, SHA256 fingerprint, hex ID), appends validated keys (0600 atomic write, `~/.ssh` 0700, duplicates rejected) and removes by ID preserving comments/other lines. `GET/POST/DELETE /api/security/ssh-keys` (panel `ssh_keys.go`) are admin-only (operator role blocked by the `/api/security` rule), audited as `security.ssh_key`, and use `config.AuthorizedKeys` (`VPSDECK_AUTHORIZED_KEYS`, dry-run `<data>/generated/ssh/authorized_keys`). UI: the Security page’s **SSH keys** panel. Tests: `ssh_keys_test.go` (integrations + panel).
- Tests: `internal/integrations/security_test.go` parses UFW/SSH/fail2ban/apt output and verifies commands/rollback; `internal/panel/security_test.go` verifies status aggregation and dry-run guards.

### Backups

- Stored under `<data>/backups` (0700), files mode 0600, with metadata in SQLite.
- `panel`: consistent SQLite snapshot via `VACUUM INTO`, tarred with a `metadata.json`.
- `site`: `tar.gz` of a static/PHP document root; regular files and directories only (symlinks and special files skipped).
- `database`: SQL dump from the Databases page.
- Downloads stream the file with `Content-Disposition: attachment`.
- **Restore (0.16.0):** `POST /api/backups/{id}/restore` with `{confirm:true}`. Site restores create a safety backup, extract the archive to a temp directory beside the root (safe `ExtractArchive`), chown/chmod to the root, then rename the current root aside and swap the restored tree in. Database restores create a safety dump then run the SQL via `mysql`/`psql` stdin through the configured runner (PostgreSQL resets `public` first). Panel snapshot restore remains manual while VPSDeck is stopped.
- **Off-site upload (0.17.0):** settings live in the `settings` table (`backup_offsite_*`). `internal/integrations/remote_backup.go` implements WebDAV MKCOL/PUT, path-style S3 SigV4 PUT, and optional AES-256-GCM + scrypt encryption (`.enc` suffix). `uploadOffsiteBatch` runs after backup-set creation (scheduled/manual) and from `POST /api/backups/offsite/run`; `backups.offsite_at` / `offsite_error` record results. `GET /api/backups/offsite` returns configuration with secrets redacted; `PUT` validates and preserves blank secret fields; `POST /test` uploads a small connectivity test file.
- **Scheduled automatic backups:** a single `backup_schedule` row stores enabled/frequency (daily or weekly)/weekday/hour/minute/keep_days/scope flags and last-run state. `StartBackupScheduler(ctx)` runs `runBackupSchedulerTick` every 30 seconds (and once at startup to catch up missed slots); due checks compare `last_run_at` with `mostRecentBackupOccurrence`, so enabling a schedule anchors `last_run_at` to now and waits for the next slot. `runBackupSet` is protected by `backupRunMu` (`ErrBackupBusy` on overlap), creates `Auto` panel/site/database backups for the selected scopes, prunes auto backups older than `keep_days` (manual backups untouched), records status/detail and writes an activity entry. `POST /api/backups/schedule/run` invokes the same set with `trigger=manual`. The UI computes next/last run from the schedule view (`GET /api/backups/schedule`) and exposes Configure/Run now controls.

## Data model

```mermaid
erDiagram
    users ||--o{ sessions : has
    users ||--o{ activity : performs
    domains ||--o{ dns_records : contains
    mail_domains ||--o{ mailboxes : groups
    mail_domains ||--o{ aliases : groups
    backups
    sites
    settings
```

- `users`, `sessions` (SHA-256 token hash, CSRF token, expiry), `settings`, `activity`
- `domains` (1) → `dns_records` (N) with `ON DELETE CASCADE`
- `sites` (domains and aliases unique across sites, enforced in validation)
- `mail_domains`, `mailboxes`, `aliases` (mirror of Docker Mailserver state)
- `backups` — add `auto` flag (migration adds the column to existing databases), plus `backup_schedule` (single-row schedule and last-run status)
- `app_installs` (app id/name, domain, site id, root/database identifiers, admin user/path, stack slug, status/detail, timestamps; never passwords)
- `git_deploys` (per-site repo/branch/last result) and `git_releases` (site id, `commit_hash`, branch, kind `deploy|before_deploy|before_rollback`, archive filename, size, created_at)

Migrations run on startup with `CREATE TABLE IF NOT EXISTS`; SQLite uses WAL mode, foreign keys, and a 5-second busy timeout. A single connection is used to keep write transactions simple.

## Frontend

- No bundler or npm packages are required. `web/static/index.html` loads `theme.js` (sets the colour theme before paint) and `app.js` as an ES module with `type="module"`.
- `app.js` owns auth rendering, the shell, navigation and error boundaries. `js/runtime.js` holds state, fetch/CSRF handling and lifecycle timers/cleanups. `js/ui.js` provides icons, formatting, modals, confirmation dialogs, toasts, credentials panels and downloads.
- `js/command-palette.js` implements the global Ctrl+K palette: pages from the nav config plus websites, databases and containers loaded from `/api/sites`, `/api/databases` and `/api/docker` (20 s cache). Selecting navigates to `#/websites?q=…` (filtered list), `#/databases?engine=…&db=…` (engine tab + highlighted row) or `#/docker?inspect=…` (inspect drawer); a topbar Search button opens it too.
- `js/pages/about.js` is the About page: version, MIT license and the GitHub repository address (`https://github.com/shafiqnoorzai/vpsdeck`) with links to the repository, releases, issues and README.
- Each page module (`js/pages/*.js`) renders into a fresh detached view container, so a slow response from a previous route can never overwrite a newer page. Event handlers are delegated on the view root; inline HTML is always escaped with `esc()`.
- All assets (fonts: Bricolage Grotesque, DM Sans, IBM Plex Mono) are self-hosted from `web/static`; there are no external CDN calls.
- Responsive breakpoints cover 1280, 1080, 940, 720 and 480 px. `prefers-reduced-motion` disables transitions and animations.

## Testing strategy

- `internal/integrations`: pure validation tests, zone/site rendering checks, and fake-runner tests for Caddy/BIND rollback, Docker argv construction and parsing, Compose validation/rollback, SQL quoting/parsing, Mailserver command/DKIM/quota flows, file-manager confinement/atomic writes/upload conflicts/symlink rejection (`files_test.go`), app-store catalog, secure archive extraction, download limits, config/Compose templates and password generation (`apps_test.go`), and update version comparison, release lookup, checksum verification and binary replacement (`updater_test.go`).
- `internal/store`: CRUD, uniqueness, cascades, session expiry cleanup.
- `internal/panel`: an end-to-end `httptest` flow covering setup, cookies, CSRF, auth rate limiting helpers, site CRUD/rollback, domain/DNS/zone export/apply, backups/download, read-only overviews, profile/password changes, logout/login, SPA fallback and 404s; plus dedicated flows for the file manager (`files_test.go`, `uploads_test.go`: chunked uploads, mkdirs, conflict/overwrite, URL upload + SSRF guards, archive extraction), the app store (`apps_test.go`: catalog/validation, Compose deploy, secret env wiring, download-failure cleanup) and panel self-update (`update_test.go`: check/apply, checksum/non-ELF failures, re-exec scheduling, dry-run rejection).
- `internal/system`: `/proc` parsing, collector ring/run loop, service validation, error formatting.
- During development the UI was exercised in headless Chromium with a Puppeteer script covering every page, CRUD flows, modals, SQL console, mail/DNS actions, backups, theme switching and a 390×844 mobile viewport. Demo data used local shims for Docker Mailserver and database clients; real host Docker was used read-only for container listing/inspect/logs.
