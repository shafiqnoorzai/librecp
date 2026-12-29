package panel

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/store"
	"github.com/shafiqnoorzai/librecp/internal/system"
)

var certNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// certificateEntry describes one certificate found on the server.
type certificateEntry struct {
	ID         string   `json:"id"`
	CommonName string   `json:"common_name"`
	Domains    []string `json:"domains"`
	Issuer     string   `json:"issuer"`
	NotBefore  int64    `json:"not_before"`
	NotAfter   int64    `json:"not_after"`
	DaysLeft   int      `json:"days_left"`
	Status     string   `json:"status"` // valid, expiring, expired
	Source     string   `json:"source"` // caddy, certbot, custom
	Renewable  bool     `json:"renewable"`
	RenewName  string   `json:"renew_name,omitempty"`
	Path       string   `json:"path"`
	SiteIDs    []int64  `json:"site_ids"`
	Sites      []string `json:"sites"`
	Unused     bool     `json:"unused"`
	// InCaddyConfig is true when the certificate's domains still appear in a
	// Caddy config file (panel.caddy, mail-hostnames.caddy, …) even though no
	// website uses them — such certificates are never cleaned up.
	InCaddyConfig bool `json:"in_caddy_config"`
	// Removable is true for Caddy-managed certificates that no website uses
	// and that are not referenced in Caddy's configuration.
	Removable bool `json:"removable"`
}

func readCertificate(path string) (*x509.Certificate, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return nil, err
	}
	rest := data
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type == "CERTIFICATE" {
			return x509.ParseCertificate(block.Bytes)
		}
	}
	return nil, errors.New("no certificate PEM block found")
}

func certDomains(cert *x509.Certificate) []string {
	domains := append([]string(nil), cert.DNSNames...)
	if len(domains) == 0 && cert.Subject.CommonName != "" {
		domains = []string{cert.Subject.CommonName}
	}
	return domains
}

func certMatchesDomain(pattern, domain string) bool {
	pattern = strings.ToLower(strings.TrimSpace(pattern))
	domain = strings.ToLower(strings.TrimSpace(domain))
	if pattern == domain {
		return true
	}
	if strings.HasPrefix(pattern, "*.") && strings.HasSuffix(domain, pattern[1:]) {
		return true
	}
	return false
}

func buildCertificateEntry(cert *x509.Certificate, source, path, renewName string, renewable bool, sites []store.Site, now time.Time) certificateEntry {
	domains := certDomains(cert)
	days := int(math.Floor(cert.NotAfter.Sub(now).Hours() / 24))
	status := "valid"
	if days < 0 {
		status = "expired"
	} else if days <= 30 {
		status = "expiring"
	}
	issuer := cert.Issuer.CommonName
	if len(cert.Issuer.Organization) > 0 {
		issuer = strings.TrimSpace(cert.Issuer.Organization[0] + " " + cert.Issuer.CommonName)
	}
	entry := certificateEntry{
		ID: source + "|" + filepath.Clean(path), CommonName: cert.Subject.CommonName, Domains: domains,
		Issuer: issuer, NotBefore: cert.NotBefore.Unix(), NotAfter: cert.NotAfter.Unix(),
		DaysLeft: days, Status: status, Source: source, Renewable: renewable, RenewName: renewName,
		Path: filepath.Clean(path), SiteIDs: []int64{}, Sites: []string{},
	}
	seenSite := map[int64]bool{}
	for _, site := range sites {
		siteDomains := append([]string{site.Domain}, splitSiteAliases(site.Aliases)...)
		matched := false
		for _, sd := range siteDomains {
			for _, cd := range domains {
				if certMatchesDomain(cd, sd) {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if matched && !seenSite[site.ID] {
			seenSite[site.ID] = true
			entry.SiteIDs = append(entry.SiteIDs, site.ID)
			entry.Sites = append(entry.Sites, site.Domain)
		}
	}
	return entry
}

func splitSiteAliases(aliases string) []string {
	parts := strings.FieldsFunc(aliases, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// collectCertificates scans Caddy's certificate storage, Certbot's live
// directory and per-site custom certificate paths.
func (s *Server) collectCertificates(now time.Time) []certificateEntry {
	sites, _ := s.store.ListSites()
	seen := map[string]bool{}
	out := []certificateEntry{}

	// Caddy-managed certificates: certificates/<issuer>/<name>/<name>.crt
	caddyRoot := filepath.Join(s.cfg.CaddyDataDir, "certificates")
	if issuers, err := os.ReadDir(caddyRoot); err == nil {
		for _, is := range issuers {
			if !is.IsDir() {
				continue
			}
			issuerDir := filepath.Join(caddyRoot, is.Name())
			domDirs, err := os.ReadDir(issuerDir)
			if err != nil {
				continue
			}
			for _, dd := range domDirs {
				if !dd.IsDir() {
					continue
				}
				dir := filepath.Join(issuerDir, dd.Name())
				files, err := os.ReadDir(dir)
				if err != nil {
					continue
				}
				for _, f := range files {
					if f.IsDir() || !strings.HasSuffix(f.Name(), ".crt") {
						continue
					}
					path := filepath.Join(dir, f.Name())
					if seen[path] {
						continue
					}
					cert, err := readCertificate(path)
					if err != nil {
						continue
					}
					seen[path] = true
					out = append(out, buildCertificateEntry(cert, "caddy", path, dd.Name(), true, sites, now))
				}
			}
		}
	}

	// Certbot certificates: <letsencrypt>/live/<name>/cert.pem
	liveDir := filepath.Join(s.cfg.LetsEncryptDir, "live")
	if dirs, err := os.ReadDir(liveDir); err == nil {
		for _, d := range dirs {
			if !d.IsDir() {
				continue
			}
			path := filepath.Join(liveDir, d.Name(), "cert.pem")
			cert, err := readCertificate(path)
			if err != nil {
				continue
			}
			if seen[path] {
				continue
			}
			_, rerr := os.Stat(filepath.Join(s.cfg.LetsEncryptDir, "renewal", d.Name()+".conf"))
			seen[path] = true
			out = append(out, buildCertificateEntry(cert, "certbot", path, d.Name(), rerr == nil, sites, now))
		}
	}

	// Custom certificates configured on websites.
	for _, site := range sites {
		if strings.ToLower(site.TLSMode) != "custom" || strings.TrimSpace(site.CertFile) == "" {
			continue
		}
		path := filepath.Clean(site.CertFile)
		if seen[path] {
			continue
		}
		cert, err := readCertificate(path)
		if err != nil {
			continue
		}
		seen[path] = true
		out = append(out, buildCertificateEntry(cert, "custom", path, "", false, sites, now))
	}

	// Mark certificates that no website uses. Any domain that still appears in
	// a Caddy config file (panel.caddy, mail-hostnames.caddy, …) is protected
	// from cleanup even when no website matches it.
	cfgText := strings.ToLower(s.caddyConfigText())
	for i := range out {
		if len(out[i].SiteIDs) != 0 {
			continue
		}
		out[i].Unused = true
		out[i].InCaddyConfig = certDomainsInConfig(out[i].Domains, cfgText)
		out[i].Removable = out[i].Source == "caddy" && !out[i].InCaddyConfig
	}

	statusOrder := map[string]int{"expired": 0, "expiring": 1, "valid": 2}
	sort.SliceStable(out, func(i, j int) bool {
		if statusOrder[out[i].Status] != statusOrder[out[j].Status] {
			return statusOrder[out[i].Status] < statusOrder[out[j].Status]
		}
		if out[i].NotAfter != out[j].NotAfter {
			return out[i].NotAfter < out[j].NotAfter
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// caddyConfigText concatenates the main Caddyfile and every file in the Caddy
// sites directory so cleanup can avoid removing certificates whose domains are
// still referenced by manually managed Caddy blocks.
func (s *Server) caddyConfigText() string {
	var b strings.Builder
	if data, err := os.ReadFile(s.cfg.Caddyfile); err == nil {
		b.Write(data)
		b.WriteByte('\n')
	}
	if entries, err := os.ReadDir(s.cfg.CaddySitesDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if data, err := os.ReadFile(filepath.Join(s.cfg.CaddySitesDir, e.Name())); err == nil {
				b.Write(data)
				b.WriteByte('\n')
			}
		}
	}
	return b.String()
}

// certDomainsInConfig reports whether any of the certificate's domains appears
// in the (lower-cased) Caddy config text.
func certDomainsInConfig(domains []string, lowerConfig string) bool {
	if lowerConfig == "" {
		return false
	}
	for _, d := range domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" {
			continue
		}
		if strings.Contains(lowerConfig, d) {
			return true
		}
		if strings.HasPrefix(d, "*.") && strings.Contains(lowerConfig, d[2:]) {
			return true
		}
	}
	return false
}

func (s *Server) handleListCertificates(w http.ResponseWriter, r *http.Request) {
	now := s.nowTime()
	items := s.collectCertificates(now)
	summary := map[string]int{"total": len(items), "valid": 0, "expiring": 0, "expired": 0, "unused": 0, "removable": 0}
	for _, it := range items {
		summary[it.Status]++
		if it.Unused {
			summary["unused"]++
		}
		if it.Removable {
			summary["removable"]++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "summary": summary, "now": now.Unix(),
		"caddy_data_dir": s.cfg.CaddyDataDir, "letsencrypt_dir": s.cfg.LetsEncryptDir,
	})
}

type certCleanupRequest struct {
	Confirm bool `json:"confirm"`
}

// handleCleanupCertificates removes Caddy-managed certificates that no website
// matches and that no Caddy config file references. Certbot and custom
// certificates are never touched.
func (s *Server) handleCleanupCertificates(w http.ResponseWriter, r *http.Request) {
	var req certCleanupRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if !req.Confirm {
		s.fail(w, http.StatusBadRequest, "Set confirm to true to remove unused certificates.")
		return
	}
	items := s.collectCertificates(s.nowTime())
	removed := []certificateEntry{}
	failures := []string{}
	root := filepath.Join(s.cfg.CaddyDataDir, "certificates")
	for _, it := range items {
		if !it.Removable {
			continue
		}
		if !certNameRe.MatchString(it.RenewName) || strings.Contains(it.RenewName, "..") {
			failures = append(failures, it.RenewName+": invalid certificate name")
			continue
		}
		dir, err := s.findCaddyCertDir(it.RenewName)
		if err != nil {
			failures = append(failures, it.RenewName+": "+err.Error())
			continue
		}
		if rel, err := filepath.Rel(root, dir); err != nil || strings.HasPrefix(rel, "..") {
			failures = append(failures, it.RenewName+": certificate folder is outside Caddy storage")
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			failures = append(failures, it.RenewName+": "+err.Error())
			s.audit(r, "certificates.cleanup", it.RenewName, "failed", err.Error())
			continue
		}
		removed = append(removed, it)
		s.audit(r, "certificates.cleanup", it.RenewName, "success", "Removed unused Caddy certificate ("+strings.Join(it.Domains, ", ")+")")
	}
	msg := fmt.Sprintf("Removed %d unused certificate(s).", len(removed))
	if len(removed) == 0 {
		msg = "No unused certificates to remove."
	}
	if len(failures) > 0 {
		msg += fmt.Sprintf(" %d failed.", len(failures))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": len(failures) == 0, "removed": len(removed), "removed_items": removed,
		"failures": failures, "message": msg,
	})
}

func (s *Server) findCaddyCertDir(name string) (string, error) {
	root := filepath.Join(s.cfg.CaddyDataDir, "certificates")
	issuers, err := os.ReadDir(root)
	if err != nil {
		return "", fmt.Errorf("Caddy certificate storage is not readable at %s", root)
	}
	for _, is := range issuers {
		if !is.IsDir() {
			continue
		}
		dir := filepath.Join(root, is.Name(), name)
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			return dir, nil
		}
	}
	return "", fmt.Errorf("certificate folder %q was not found in Caddy storage", name)
}

// moveFilePreserve moves src to dst, falling back to copy + remove across
// filesystems while keeping the file's mode and owner.
func moveFilePreserve(src, dst string) error {
	fi, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		_ = os.Chown(dst, int(st.Uid), int(st.Gid))
	}
	return os.Remove(src)
}

// renewCaddyCertificate forces Caddy to issue a fresh certificate for one
// storage name: the old files are moved aside, Caddy is reloaded and LibreCP
// waits for a new certificate with a different serial number. If Caddy does
// not deliver in time the old files are restored.
func (s *Server) renewCaddyCertificate(ctx context.Context, name string) (certificateEntry, error) {
	if !certNameRe.MatchString(name) || strings.Contains(name, "..") {
		return certificateEntry{}, errors.New("invalid certificate name")
	}
	dir, err := s.findCaddyCertDir(name)
	if err != nil {
		return certificateEntry{}, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return certificateEntry{}, err
	}
	crtName := ""
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".crt") {
			crtName = e.Name()
			break
		}
	}
	if crtName == "" {
		return certificateEntry{}, errors.New("no certificate file found in Caddy storage for " + name)
	}
	oldCert, err := readCertificate(filepath.Join(dir, crtName))
	if err != nil {
		return certificateEntry{}, fmt.Errorf("could not read the current certificate: %w", err)
	}
	backup := filepath.Join(s.cfg.DataDir, "cert-backups", fmt.Sprintf("%s-%s", name, time.Now().UTC().Format("20060102-150405")))
	if err := os.MkdirAll(backup, 0o700); err != nil {
		return certificateEntry{}, err
	}
	var moved []string
	restore := func() {
		for _, n := range moved {
			_ = moveFilePreserve(filepath.Join(backup, n), filepath.Join(dir, n))
		}
		_ = os.RemoveAll(backup)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if err := moveFilePreserve(filepath.Join(dir, e.Name()), filepath.Join(backup, e.Name())); err != nil {
			restore()
			return certificateEntry{}, fmt.Errorf("could not move the current certificate aside: %w", err)
		}
		moved = append(moved, e.Name())
	}
	reload := func() error {
		rctx, cancel := system.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		if _, stderr, err := s.runner.Run(rctx, "", nil, "systemctl", "reload", "caddy"); err != nil {
			return fmt.Errorf("%s", system.CommandError("reload caddy", stderr, err))
		}
		return nil
	}
	if err := reload(); err != nil {
		restore()
		_ = reload()
		return certificateEntry{}, fmt.Errorf("Caddy reload failed: %w", err)
	}
	timeout := s.certRenewTimeout
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	interval := s.certRenewInterval
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	for {
		if nc, rerr := readCertificate(filepath.Join(dir, crtName)); rerr == nil && nc.SerialNumber.Cmp(oldCert.SerialNumber) != 0 {
			_ = os.RemoveAll(backup)
			sites, _ := s.store.ListSites()
			return buildCertificateEntry(nc, "caddy", filepath.Join(dir, crtName), name, true, sites, time.Now()), nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(interval):
		}
	}
	restore()
	_ = reload()
	return certificateEntry{}, fmt.Errorf("Caddy did not issue a renewed certificate within %s; the previous certificate was restored. Make sure %s is still served by Caddy and check its logs", timeout, name)
}

func (s *Server) renewCertbotCertificate(ctx context.Context, name string) (certificateEntry, error) {
	if !certNameRe.MatchString(name) || strings.Contains(name, "..") {
		return certificateEntry{}, errors.New("invalid certificate name")
	}
	liveFile := filepath.Join(s.cfg.LetsEncryptDir, "live", name, "cert.pem")
	oldCert, err := readCertificate(liveFile)
	if err != nil {
		return certificateEntry{}, fmt.Errorf("certificate %q was not found: %w", name, err)
	}
	if _, err := s.runner.LookPath(s.cfg.CertbotBin); err != nil {
		return certificateEntry{}, errors.New("certbot is not installed on this server")
	}
	cctx, cancel := system.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if _, stderr, err := s.runner.Run(cctx, "", nil, s.cfg.CertbotBin, "renew", "--force-renewal", "--cert-name", name, "--non-interactive"); err != nil {
		return certificateEntry{}, fmt.Errorf("%s", system.CommandError("certbot renew", stderr, err))
	}
	newCert, err := readCertificate(liveFile)
	if err != nil {
		return certificateEntry{}, fmt.Errorf("certbot finished, but the renewed certificate could not be read: %w", err)
	}
	if newCert.SerialNumber.Cmp(oldCert.SerialNumber) == 0 {
		return certificateEntry{}, errors.New("certbot finished but the certificate was not replaced (Let's Encrypt may be rate-limiting; try again later)")
	}
	sites, _ := s.store.ListSites()
	return buildCertificateEntry(newCert, "certbot", liveFile, name, true, sites, time.Now()), nil
}

type certRenewRequest struct {
	Source  string `json:"source"`
	Name    string `json:"name"`
	All     bool   `json:"all"`
	Confirm bool   `json:"confirm"`
}

type certRenewResult struct {
	Source      string            `json:"source"`
	Name        string            `json:"name"`
	OK          bool              `json:"ok"`
	Error       string            `json:"error,omitempty"`
	Certificate *certificateEntry `json:"certificate,omitempty"`
}

func (s *Server) handleRenewCertificate(w http.ResponseWriter, r *http.Request) {
	var req certRenewRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if !req.Confirm {
		s.fail(w, http.StatusBadRequest, "Set confirm to true to renew certificates. Renewal requests a new certificate from the certificate authority.")
		return
	}
	if !req.All && (strings.TrimSpace(req.Source) == "" || !certNameRe.MatchString(req.Name) || strings.Contains(req.Name, "..")) {
		s.fail(w, http.StatusBadRequest, "Provide a certificate source (caddy or certbot) and a valid certificate name, or set all to true.")
		return
	}
	if req.All {
		items := s.collectCertificates(s.nowTime())
		results := make([]certRenewResult, 0)
		renewed, failed := 0, 0
		for _, it := range items {
			if !it.Renewable || it.Source != "caddy" {
				continue
			}
			entry, err := s.renewCaddyCertificate(r.Context(), it.RenewName)
			if err != nil {
				failed++
				results = append(results, certRenewResult{Source: it.Source, Name: it.RenewName, Error: err.Error()})
				s.audit(r, "certificates.renew", it.RenewName, "failed", err.Error())
				continue
			}
			renewed++
			results = append(results, certRenewResult{Source: it.Source, Name: it.RenewName, OK: true, Certificate: &entry})
			s.audit(r, "certificates.renew", it.RenewName, "success", "Renewed Caddy certificate; new expiry "+time.Unix(entry.NotAfter, 0).UTC().Format(time.RFC3339))
		}
		// Certbot certificates are renewed together with one certbot invocation.
		if names := s.renewableCertbotNames(items); len(names) > 0 {
			if _, err := s.runner.LookPath(s.cfg.CertbotBin); err != nil {
				failed++
				results = append(results, certRenewResult{Source: "certbot", Name: strings.Join(names, ", "), Error: "certbot is not installed on this server"})
			} else {
				cctx, cancel := system.WithTimeout(r.Context(), 5*time.Minute)
				_, stderr, err := s.runner.Run(cctx, "", nil, s.cfg.CertbotBin, "renew", "--force-renewal", "--non-interactive")
				cancel()
				if err != nil {
					failed++
					results = append(results, certRenewResult{Source: "certbot", Name: strings.Join(names, ", "), Error: system.CommandError("certbot renew", stderr, err)})
					s.audit(r, "certificates.renew", "certbot", "failed", err.Error())
				} else {
					renewed++
					results = append(results, certRenewResult{Source: "certbot", Name: strings.Join(names, ", "), OK: true})
					s.audit(r, "certificates.renew", "certbot", "success", "Renewed Certbot certificates: "+strings.Join(names, ", "))
				}
			}
		}
		msg := fmt.Sprintf("Renewed %d certificate(s).", renewed)
		if failed > 0 {
			msg += fmt.Sprintf(" %d failed.", failed)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": failed == 0, "renewed": renewed, "failed": failed, "results": results, "message": msg})
		return
	}
	switch req.Source {
	case "caddy":
		entry, err := s.renewCaddyCertificate(r.Context(), req.Name)
		if err != nil {
			s.audit(r, "certificates.renew", req.Name, "failed", err.Error())
			s.fail(w, http.StatusBadGateway, err.Error())
			return
		}
		s.audit(r, "certificates.renew", req.Name, "success", "Renewed Caddy certificate; new expiry "+time.Unix(entry.NotAfter, 0).UTC().Format(time.RFC3339))
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "certificate": entry, "message": "Certificate renewed for " + strings.Join(entry.Domains, ", ") + "."})
	case "certbot":
		entry, err := s.renewCertbotCertificate(r.Context(), req.Name)
		if err != nil {
			s.audit(r, "certificates.renew", req.Name, "failed", err.Error())
			s.fail(w, http.StatusBadGateway, err.Error())
			return
		}
		s.audit(r, "certificates.renew", req.Name, "success", "Renewed Certbot certificate; new expiry "+time.Unix(entry.NotAfter, 0).UTC().Format(time.RFC3339))
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "certificate": entry, "message": "Certificate renewed for " + strings.Join(entry.Domains, ", ") + "."})
	case "":
		s.fail(w, http.StatusBadRequest, "Provide a certificate source and name, or set all to true.")
	default:
		s.fail(w, http.StatusBadRequest, "This certificate is managed outside LibreCP and cannot be renewed here.")
	}
}

func (s *Server) renewableCertbotNames(items []certificateEntry) []string {
	var names []string
	for _, it := range items {
		if it.Source == "certbot" && it.Renewable && it.RenewName != "" {
			names = append(names, it.RenewName)
		}
	}
	return names
}
