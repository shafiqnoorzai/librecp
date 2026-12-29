# Feature research and scope

LibreCP's feature set was assembled from the public feature pages and documentation of established server control panels and the tools it integrates with (reviewed December 2026). The goal was not to clone any one panel, but to cover the jobs a single-VPS operator actually needs on Debian and Ubuntu.

## Sources reviewed

| Project / tool | What was reviewed | What it contributed |
| --- | --- | --- |
| [CloudPanel](https://www.cloudpanel.io/features/) | Feature overview | Domains, databases, cron/file management framing, Debian/Ubuntu focus |
| [Hestia Control Panel](https://hestiacp.com/features.html) and its [README](https://github.com/hestiacp/hestiacp) | Feature list, supported OS matrix (Debian 12/13, Ubuntu 22.04–26.04) | Web + PHP, DNS (BIND), mail with antivirus/spam, MariaDB/MySQL + PostgreSQL, Let's Encrypt, firewall/brute-force protection |
| [Virtualmin](https://www.virtualmin.com/features/) | Feature overview | Sites, WordPress, mailboxes/aliases/autoresponders, local and external DNS, database export/import, SSL automation, backup, delegated users, fail2ban/firewalld |
| [1Panel](https://1panel.pro/) | Product overview and app catalogue | Modern UI expectations, container-first app deployment, database and website tooling, backups, file/log management |
| [Coolify](https://github.com/coollabsio/coolify) | README feature table | Docker/Compose deployment, reverse proxy with automatic HTTPS, server monitoring and logs |
| [CyberPanel](https://cyberpanel.net/features) | Feature page (returned mostly commercial FAQ content) | Cross-check only |
| [Docker Mailserver documentation](https://docker-mailserver.github.io/docker-mailserver/latest/) | Usage, account management, `setup` CLI, Rspamd DKIM, TLS pages | Mail architecture (Postfix + Dovecot + Rspamd), ports, account/alias/quota/DKIM commands, DNS requirements (MX/SPF/DKIM/DMARC/PTR) |
| Docker's CLI documentation / live output | `docker ps`, `stats`, `images`, `volume ls`, `network ls`, `compose ls`, `inspect` JSON formats | Docker integration data model |
| [BIND 9 reference](https://bind9.readthedocs.io/) | Zone/configuration reference | Zone file rendering and single include file strategy |
| [Caddy documentation](https://caddyserver.com/docs/) | Caddyfile directives, validation CLI | Site block templates, `caddy validate`, reload flow |

> **Search note:** the hosted web-search backend returned zero results during this build, so research was done by fetching the official pages above directly. Docker Mailserver command behaviour (for example `setup config dkim --force domain … selector mail` and the Rspamd `<domain>-<selector>.public.dns.txt` output file) was verified against its upstream scripts and tests.

## Feature matrix

| Capability | Common in panels | LibreCP 0.45.0 |
| --- | --- | --- |
| Static, PHP and reverse-proxy websites | Yes | Yes — Caddy blocks with validation and rollback |
| Automatic HTTPS / custom certificates | Yes | Yes — Let's Encrypt via Caddy, internal, custom files, or HTTP only |
| Certificate expiry dashboard & renewal | Sometimes | Yes — Certificates page lists Caddy, Certbot and custom certificates with expiry, days left, status, issuer and matched website; one-click Renew (Caddy: move cert aside + reload; Certbot: `certbot renew --force-renewal`), Renew all, a “Hide unused” filter for certificates not matched to any website, and cleanup of unused Caddy-managed leftovers (Caddy-config-referenced, Certbot and custom certificates are protected) |
| Domain aliases | Yes | Yes — CNAME/A serve the same site and get their own certificate |
| DNS records and zone export | Yes | Yes — A, AAAA, CNAME, MX, TXT, NS, SRV, CAA; BIND zone render, check, reload, export |
| Domain renewal tracking | Sometimes | Yes — registrar, expiry, nameservers, notes; expiring-soon indicators |
| Local DNS publishing | Yes (Hestia/Virtualmin) | Yes — BIND 9 with `named-checkzone` validation and atomically restored failures |
| External DNS providers (Cloudflare, Route 53…) | Yes in Virtualmin/1Panel | Not in 0.45.0 — zone export and copy-ready records provided instead |
| Docker containers (run, start/stop, logs, inspect) | Yes | Yes — with CPU/memory stats and masked secret env vars |
| Docker Compose stacks | Yes (Coolify/1Panel) | Yes — managed stacks with validated deploy, edit/redeploy, restart, down and remove |
| Images, volumes, networks | Yes | Yes — list, pull/create, remove |
| MySQL/MariaDB management | Yes | Yes — databases, users, privileges, SQL console, password reset, dumps |
| PostgreSQL management | Yes | Yes — same workflow through `psql` and `pg_dump` |
| Database SQL console | Sometimes | Yes — 1,000-row cap, 20 s timeout, read/write statements audited |
| Mail domains, mailboxes, quotas, aliases | Yes | Yes — Docker Mailserver `setup` CLI integration; mailbox quota editing, catch-all via `@domain` alias, mail queue panel + flush |
| DKIM / SPF / DMARC / MX helpers | Yes | Yes — per-domain DNS checklist, copy buttons, Rspamd DKIM generation, add-to-zone for local BIND zones or the matching Cloudflare zone |
| Webmail | Yes (Roundcube) | Yes — one-click Roundcube 1.7 (latest security release) with persistent SQLite/config, preconfigured IMAP/SMTP over TLS; log in with your mailbox credentials |
| Backups | Yes (local + remote) | Local archives and dumps with download, scheduled automatic backups (daily/weekly, scopes, 1–365 day retention, run now), one-click restore for websites, databases and panel snapshots with safety backups, off-site upload + browse/download/decrypt/restore to WebDAV or S3-compatible storage with optional AES-256-GCM encryption |
| Firewall / brute-force UI | Yes | Read-only posture checks; service control via systemd; UFW/fail2ban automation is roadmap |
| File manager | Yes | Yes — browse website roots, upload (64 MB multipart, 2 GB resumable chunked uploads, folder upload, clipboard paste, queue with progress/retry/cancel), upload from URL (256 MB, SSRF-protected), one-click archive extraction, edit text in the browser, folders, rename, download, recursive delete; path/symlink confined |
| Web terminal | Yes | Not yet |
| Multi-user / reseller roles | Yes | Single administrator account + audit log |
| Monitoring | Yes | Live CPU/memory/swap-zram/disk usage panel with load and uptime, 30-minute history, service status, and per-website HTTP health checks (Up/Down + latency, 60 s monitor, on-demand Check health) with website-down and certificate-expiry alerts |
| Mobile experience | Yes | Responsive layout, mobile-friendly sidebar drawer with Quick links grid, 48 px touch targets, close button/scrim/Escape, one-click toggle (desktop collapse persisted), 390×844 verified |
| Global search / command palette | Sometimes | Yes — Ctrl+K (⌘K) palette: jump to any page, website, database or container with keyboard navigation and deep links |
| Per-site PHP limits | Yes | Yes — `.user.ini` managed block per PHP website: memory_limit, upload_max_filesize, post_max_size, max_execution_time, display_errors (validated, existing lines preserved) |
| Per-site redirects, HSTS, headers & caching | Yes | Yes — Edge settings per website: path redirects (301/302/307/308), HSTS (+ includeSubDomains), custom response headers and static-asset Cache-Control, rendered into Caddy with validation and rollback |
| Server / panel restart | Yes | Yes — admin-only Restart panel (self re-exec, services untouched) and Reboot server (`systemctl reboot`, typed REBOOT confirmation), dry-run safe and audited |
| Cloud provider APIs (Hetzner / DigitalOcean / Vultr / Linode) | Yes | Yes — connect API tokens, list servers, create servers with region/size/OS/SSH-key dropdowns plus inline SSH key upload, optional cloud-init LibreCP bootstrap, delete with typed confirmation, start/stop/reboot |
| Website DNS checks | Yes | Yes — per-site DNS check modal: A/AAAA/www (CNAME)/MX/SPF compared with server IPs and mail hosting, OK/Warning/Missing/Wrong badges with expected vs found and hints |
| Cloudflare DNS/TLS | Yes | Yes — API token connection, zone records (A/AAAA/CNAME/TXT/MX) create/list/edit/delete, proxy toggle, SSL mode + Always Use HTTPS, automatic A/AAAA/www CNAME creation, update and cleanup for websites, one-click sync for existing sites with ownership tracking + confirmation diff preview, and a per-website DNS check comparing expected records with the Cloudflare zone (OK / Missing / Wrong per record, with a Fix with sync action) |
| Git deployment / staging | Yes | Git deploy per static/PHP website: repo URL + branch, clone on empty root, fetch/reset on later deploys; every deploy snapshots the site (before-deploy + deployed state, newest 10 kept) and the Git modal lists releases with one-click rollback (safety snapshot first); no separate staging environment yet |
| Mail deliverability | Yes | Deliverability page: SPF, DKIM, DMARC policy, MX, A/AAAA, PTR checks per mail domain + Postfix queue status |
| Multi-server management | Yes | Servers page: local + remote LibreCP instances over the REST API with Bearer tokens, health/version/metrics checks (monitoring/automation foundation; no remote mutations yet) |
| Users, roles & API tokens | Yes | Yes — Administrator / Operator / Viewer roles enforced server-side, admin Users page, per-user API bearer tokens with scopes (read-only, sites, backups, cloud), expiry and revoke; Active sessions list with per-session revoke and sign out other sessions |
| Logs viewer | Yes | Yes — Logs page for LibreCP, Caddy, PHP-FPM, SSH/fail2ban, mail and Docker containers with source picker, filter, auto-refresh and download |
| Firewall / fail2ban / SSH hardening / unattended updates | Yes | Yes — Security page: UFW rules + enable/disable with SSH guard, SSH drop-in validation/reload/rollback with key safety check, SSH key manager (list/add/remove authorized_keys with fingerprints), fail2ban jails + unban, unattended-upgrades & pending update counts |
| 2FA | Yes | Yes — TOTP authenticator apps with ±30s window, 8 one-time recovery codes, two-step login challenge, enable/disable in Settings, audit entries, optional "require 2FA for all administrators" policy with forced enrollment at sign-in |
| Cron / scheduled tasks | Yes | Yes — managed cron editor (validated 5-field schedules, presets, enable/disable, edit/delete, writes /etc/cron.d/librecp-managed as root) |
| One-click app catalogue | Yes | Yes — 10 curated apps: WordPress, phpBB, Flarum, Simple Machines Forum (native PHP installs), Adminer, Roundcube (webmail), Uptime Kuma, Vaultwarden, Gitea, n8n (managed Compose stacks); installed container apps get Update/Restart/Logs; more via the Compose editor |
| Control panel self-update | Sometimes | Yes — dashboard Update button, GitHub release check, SHA-256 verified archive, atomic binary replace and automatic re-exec |

## Product decisions

- **Single binary + embedded UI.** The Go server embeds the full frontend (HTML, CSS, JS modules, fonts), so deployment is one binary and one SQLite file. No Node.js runtime is needed on the VPS.
- **Integrate the distro's real tools.** Caddy, BIND, Docker, MariaDB/MySQL, PostgreSQL and Docker Mailserver are the source of truth for their domains. LibreCP orchestrates them through CLI calls without a shell, validates generated files, and restores previous configs when a reload fails.
- **SQLite mirrors only panel metadata.** Mailboxes, aliases and DKIM values are mirrored for display because Docker Mailserver is authoritative; passwords are never stored. DNS records, domains, website settings, users, sessions and audit history live in SQLite.
- **Safe by construction.** Argument arrays instead of shell strings, strict identifier/hostname/port validation, CSRF tokens, HTTP-only session cookies, bcrypt(11), CSP and clickjacking headers, secret env masking in the inspect drawer, typed confirmation for destructive actions.
- **File manager without a filesystem backdoor.** 0.2.0 adds file management scoped to `LIBRECP_WEB_ROOT` and static/PHP site roots. Relative paths are parsed strictly (no `..`, absolute paths, NUL or control characters), every parent component is checked with `Lstat` so symlinks are never followed, and writes are atomic with mode/owner preservation. This covers the file-management need without exposing `/etc` or the rest of the host.
- **One-click installs that finish the job.** 0.3.0's App store pairs official PHP archives with each app's own unattended installer (`wp_install`, `phpbbcli.php install`, `php flarum install`) and generates a dedicated MariaDB database/user plus admin credentials. Container apps use the same validated Compose deployment and Caddy HTTPS proxy as manual stacks. Archives are extracted with strict path/symlink/size checks, application admin passwords are shown once and never stored, and failed installs roll back the site, database, files and stack they created.
- **Panel updates from the panel itself.** 0.4.0 adds a dashboard update check against GitHub releases and a verified self-update: checksum from the release's `checksums.txt`, safe extraction, atomic replacement beside the running binary, then re-exec in place so the service keeps the same PID and sessions survive. SSH is only needed if something breaks.
