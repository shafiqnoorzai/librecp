package integrations

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/store"
	"github.com/shafiqnoorzai/librecp/internal/system"
)

// Caddy renders site blocks and reloads Caddy through its validated CLI.
type Caddy struct {
	Bin       string
	Caddyfile string
	SitesDir  string
	DataDir   string
	DryRun    bool
	Runner    system.Runner
}

// SyncResult describes what happened when generated config was applied.
type SyncResult struct {
	Applied bool     `json:"applied"`
	DryRun  bool     `json:"dry_run"`
	Message string   `json:"message"`
	Files   []string `json:"files"`
}

// SiteAddresses returns the primary domain followed by any aliases.
func SiteAddresses(site store.Site) []string {
	out := []string{site.Domain}
	for _, a := range SplitList(site.Aliases) {
		if a != "" && a != site.Domain {
			out = append(out, a)
		}
	}
	return out
}

// SplitList splits a comma or whitespace separated user list.
func SplitList(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
	out := make([]string, 0, len(fields))
	seen := map[string]bool{}
	for _, f := range fields {
		f = strings.ToLower(strings.TrimSpace(f))
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

// RenderSite produces the Caddyfile block for one site.
func (c *Caddy) RenderSite(site store.Site) string {
	addrs := make([]string, 0, 4)
	for _, host := range SiteAddresses(site) {
		if site.TLSMode == "off" {
			addrs = append(addrs, "http://"+host)
		} else {
			addrs = append(addrs, host)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Managed by LibreCP (site %d). Manual edits will be overwritten.\n", site.ID)
	fmt.Fprintf(&b, "%s {\n", strings.Join(addrs, ", "))
	if site.TLSMode == "custom" {
		fmt.Fprintf(&b, "\ttls %s %s\n", strconv.Quote(site.CertFile), strconv.Quote(site.KeyFile))
	} else if site.TLSMode == "internal" {
		b.WriteString("\ttls internal\n")
	}
	if site.Type == "proxy" {
		fmt.Fprintf(&b, "\treverse_proxy %s\n", site.Upstream)
	} else {
		fmt.Fprintf(&b, "\troot * %s\n", strconv.Quote(site.RootPath))
		b.WriteString("\tencode zstd gzip\n")
		if site.Type == "php" {
			ver := site.PHPVersion
			if ver == "" {
				ver = "8.2"
			}
			fmt.Fprintf(&b, "\tphp_fastcgi unix//run/php/php%s-fpm.sock\n", ver)
		}
		b.WriteString("\tfile_server {\n")
		b.WriteString("\t\thide .git .env* .htpasswd .htaccess .user.ini .npmrc\n")
		b.WriteString("\t}\n")
	}
	// Per-site edge controls: redirects, HSTS/custom headers and static caching.
	for i, r := range site.Edge.Redirects {
		from := strings.TrimSpace(r.From)
		to := strings.TrimSpace(r.To)
		if from == "" || to == "" {
			continue
		}
		status := r.Status
		if status == 0 {
			status = 301
		}
		fmt.Fprintf(&b, "\t@librecp_redir_%d path %s\n", i, from)
		fmt.Fprintf(&b, "\tredir @librecp_redir_%d %s %d\n", i, to, status)
	}
	b.WriteString("\theader {\n")
	b.WriteString("\t\tX-Content-Type-Options \"nosniff\"\n")
	b.WriteString("\t\tX-Frame-Options \"SAMEORIGIN\"\n")
	b.WriteString("\t\tReferrer-Policy \"strict-origin-when-cross-origin\"\n")
	b.WriteString("\t\t-Server\n")
	if site.Edge.HSTS && site.TLSMode != "off" {
		hsts := "max-age=31536000"
		if site.Edge.HSTSSubdomains {
			hsts += "; includeSubDomains"
		}
		fmt.Fprintf(&b, "\t\tStrict-Transport-Security %s\n", strconv.Quote(hsts))
	}
	for _, h := range site.Edge.CustomHeaders {
		name := strings.TrimSpace(h.Name)
		if name == "" {
			continue
		}
		fmt.Fprintf(&b, "\t\t%s %s\n", name, strconv.Quote(strings.TrimSpace(h.Value)))
	}
	b.WriteString("\t}\n")
	if site.Edge.StaticCacheTTL > 0 {
		b.WriteString("\t@librecp_static path *.css *.js *.mjs *.png *.jpg *.jpeg *.gif *.svg *.ico *.webp *.avif *.woff *.woff2 *.ttf *.otf *.mp4 *.webm *.mp3 *.pdf\n")
		fmt.Fprintf(&b, "\theader @librecp_static Cache-Control \"public, max-age=%d\"\n", site.Edge.StaticCacheTTL)
	}
	b.WriteString("}\n")
	return b.String()
}

// Sync writes every active site to the sites directory, validates the resulting
// Caddyfile, and reloads Caddy. Any failed validation or reload restores the
// previous snippets so the live config never stays broken.
func (c *Caddy) Sync(ctx context.Context, sites []store.Site) (SyncResult, error) {
	res := SyncResult{DryRun: c.DryRun, Files: []string{}}
	if err := os.MkdirAll(c.SitesDir, 0o755); err != nil {
		return res, fmt.Errorf("create Caddy sites dir: %w", err)
	}
	if !c.DryRun {
		if err := c.checkCaddyfileImport(); err != nil {
			return res, err
		}
	}
	backup, err := snapshotDir(c.SitesDir, func(name string) bool {
		return strings.HasPrefix(name, "site-") && strings.HasSuffix(name, ".caddy")
	})
	if err != nil {
		return res, err
	}
	restore := func() {
		_ = restoreDir(c.SitesDir, backup, func(name string) bool {
			return strings.HasPrefix(name, "site-") && strings.HasSuffix(name, ".caddy")
		})
	}

	desired := map[string]string{}
	sort.Slice(sites, func(i, j int) bool { return sites[i].ID < sites[j].ID })
	for _, site := range sites {
		if site.Status != "active" {
			continue
		}
		name := fmt.Sprintf("site-%d.caddy", site.ID)
		desired[name] = c.RenderSite(site)
		res.Files = append(res.Files, name)
	}
	for name, content := range desired {
		if err := os.WriteFile(filepath.Join(c.SitesDir, name), []byte(content), 0o644); err != nil {
			restore()
			return res, fmt.Errorf("write Caddy site: %w", err)
		}
	}
	// Remove snippets for sites that were disabled or deleted.
	for name := range backup {
		if _, ok := desired[name]; !ok {
			_ = os.Remove(filepath.Join(c.SitesDir, name))
		}
	}

	if c.DryRun {
		if err := os.MkdirAll(filepath.Dir(c.Caddyfile), 0o755); err != nil {
			restore()
			return res, err
		}
		var b strings.Builder
		b.WriteString("{\n\tadmin off\n}\n")
		if len(desired) > 0 {
			fmt.Fprintf(&b, "import %s\n", strconv.Quote(filepath.Join(c.SitesDir, "*.caddy")))
		}
		if err := os.WriteFile(c.Caddyfile, []byte(b.String()), 0o644); err != nil {
			restore()
			return res, err
		}
		res.Applied = true
		res.Message = "Dry-run: site configs generated and validated locally; Caddy was not reloaded."
		if _, lookErr := c.Runner.LookPath(c.Bin); lookErr == nil {
			if err := c.run(ctx, "validate", "--config", c.Caddyfile, "--adapter", "caddyfile"); err != nil {
				restore()
				return res, fmt.Errorf("Caddy rejected the generated config: %w", err)
			}
		} else {
			res.Message = "Dry-run: site configs generated; caddy binary not found so syntax validation was skipped."
		}
		return res, nil
	}

	if err := c.run(ctx, "validate", "--config", c.Caddyfile, "--adapter", "caddyfile"); err != nil {
		restore()
		return res, fmt.Errorf("Caddy rejected the generated config: %s", err.Error())
	}
	cctx, cancel := system.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if _, stderr, err := c.Runner.Run(cctx, "", nil, "systemctl", "reload", "caddy"); err != nil {
		restore()
		return res, fmt.Errorf("%s", system.CommandError("reload caddy", stderr, err))
	}
	res.Applied = true
	res.Message = fmt.Sprintf("Applied %d site configuration(s) and reloaded Caddy.", len(desired))
	return res, nil
}

func (c *Caddy) checkCaddyfileImport() error {
	b, err := os.ReadFile(c.Caddyfile)
	if err != nil {
		return fmt.Errorf("read %s: %w (install Caddy and run the LibreCP installer)", c.Caddyfile, err)
	}
	clean := strings.ReplaceAll(string(b), `"`, "")
	dir := strings.TrimSuffix(filepath.Clean(c.SitesDir), "/")
	if strings.Contains(clean, dir) {
		return nil
	}
	return fmt.Errorf("%s does not import LibreCP sites. Add this line to the Caddyfile: import %s/*.caddy", c.Caddyfile, dir)
}

func (c *Caddy) run(ctx context.Context, args ...string) error {
	cctx, cancel := system.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_, stderr, err := c.Runner.Run(cctx, "", nil, c.Bin, args...)
	if err != nil {
		return fmt.Errorf("%s", system.CommandError(c.Bin+" "+strings.Join(args, " "), stderr, err))
	}
	return nil
}

func snapshotDir(dir string, match func(string) bool) (map[string][]byte, error) {
	out := map[string][]byte{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !match(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		out[e.Name()] = b
	}
	return out, nil
}

func restoreDir(dir string, backup map[string][]byte, match func(string) bool) error {
	entries, _ := os.ReadDir(dir)
	var firstErr error
	for _, e := range entries {
		if e.IsDir() || !match(e.Name()) {
			continue
		}
		if _, ok := backup[e.Name()]; !ok {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	for name, content := range backup {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
