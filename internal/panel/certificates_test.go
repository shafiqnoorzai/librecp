package panel

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shafiqnoorzai/vpsdeck/internal/store"
)

func writeSelfSignedCert(t *testing.T, path string, dnsNames []string, notAfter time.Time, serial int64) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: dnsNames[0], Organization: []string{"Test CA"}},
		DNSNames:     dnsNames,
		NotBefore:    time.Now().Add(-24 * time.Hour),
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	return certPEM
}

type certTestRunner struct {
	mu        sync.Mutex
	calls     []string
	onReload  func()
	onCertbot func()
}

func (r *certTestRunner) Run(ctx context.Context, stdin string, env []string, name string, args ...string) ([]byte, []byte, error) {
	line := name + " " + strings.Join(args, " ")
	r.mu.Lock()
	r.calls = append(r.calls, line)
	r.mu.Unlock()
	switch {
	case name == "systemctl" && strings.Join(args, " ") == "reload caddy":
		if r.onReload != nil {
			r.onReload()
		}
		return nil, nil, nil
	case name == "certbot":
		if r.onCertbot != nil {
			r.onCertbot()
		}
		return nil, nil, nil
	}
	return nil, []byte("unexpected command: " + line), errors.New("exit status 1")
}

func (r *certTestRunner) LookPath(file string) (string, error) { return "/usr/bin/" + file, nil }

func (r *certTestRunner) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func certBackupCount(t *testing.T, cfgDataDir string) int {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Join(cfgDataDir, "cert-backups"))
	return len(entries)
}

func TestCertificatesListing(t *testing.T) {
	srv, c, cfg := newFileTestServer(t)
	now := time.Now()
	caddyDir := filepath.Join(cfg.CaddyDataDir, "certificates", "acme-v02.api.letsencrypt.org-directory")
	writeSelfSignedCert(t, filepath.Join(caddyDir, "example.com", "example.com.crt"), []string{"example.com", "www.example.com"}, now.AddDate(0, 0, 10), 101)
	writeSelfSignedCert(t, filepath.Join(caddyDir, "other.com", "other.com.crt"), []string{"other.com"}, now.AddDate(0, 0, 200), 102)
	writeSelfSignedCert(t, filepath.Join(cfg.LetsEncryptDir, "live", "mail.example.com", "cert.pem"), []string{"mail.example.com"}, now.AddDate(0, 0, 60), 103)
	if err := os.MkdirAll(filepath.Join(cfg.LetsEncryptDir, "renewal"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.LetsEncryptDir, "renewal", "mail.example.com.conf"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	customPath := filepath.Join(cfg.DataDir, "custom-cert.pem")
	writeSelfSignedCert(t, customPath, []string{"custom.example.com"}, now.AddDate(0, 0, 90), 104)

	site, err := srv.store.CreateSite(store.Site{Name: "Example", Domain: "example.com", Type: "static", RootPath: filepath.Join(cfg.WebRoot, "example.com"), TLSMode: "auto", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.store.CreateSite(store.Site{Name: "Custom", Domain: "custom.example.com", Type: "static", RootPath: filepath.Join(cfg.WebRoot, "custom.example.com"), TLSMode: "custom", CertFile: customPath, KeyFile: "/tmp/does-not-matter.key", Status: "active"}); err != nil {
		t.Fatal(err)
	}

	res := c.expect("GET", "/api/certificates", nil, 200)
	sum := m(res["summary"])
	if sum["total"].(float64) != 4 || sum["expiring"].(float64) != 1 || sum["valid"].(float64) != 3 || sum["expired"].(float64) != 0 {
		t.Fatalf("summary wrong: %v", sum)
	}
	items := arr(res["items"])
	if len(items) != 4 {
		t.Fatalf("expected 4 certificates, got %d: %v", len(items), items)
	}
	first := m(items[0])
	if first["status"] != "expiring" || first["source"] != "caddy" || first["renewable"] != true || first["renew_name"] != "example.com" {
		t.Errorf("expiring caddy certificate should sort first: %v", first)
	}
	ids := arr(first["site_ids"])
	if len(ids) != 1 || ids[0].(float64) != float64(site.ID) {
		t.Errorf("certificate not matched to its website: %v", first["site_ids"])
	}
	if first["issuer"] != "Test CA example.com" {
		t.Errorf("issuer unexpected: %v", first["issuer"])
	}
	foundCertbot, foundCustom := false, false
	for _, it := range items {
		r := m(it)
		switch r["source"] {
		case "certbot":
			foundCertbot = true
			if r["renewable"] != true || r["renew_name"] != "mail.example.com" {
				t.Errorf("certbot entry wrong: %v", r)
			}
		case "custom":
			foundCustom = true
			if r["renewable"] != false || (r["renew_name"] != nil && r["renew_name"] != "") {
				t.Errorf("custom entry should not be renewable: %v", r)
			}
			if len(arr(r["site_ids"])) != 1 {
				t.Errorf("custom certificate not matched to its website: %v", r)
			}
		}
	}
	if !foundCertbot || !foundCustom {
		t.Errorf("certbot/custom entries missing (certbot=%v custom=%v)", foundCertbot, foundCustom)
	}

	// A server with no certificate storage returns an empty list, not an error.
	srv2, c2, _ := newFileTestServer(t)
	_ = srv2
	empty := c2.expect("GET", "/api/certificates", nil, 200)
	if len(arr(empty["items"])) != 0 || m(empty["summary"])["total"].(float64) != 0 {
		t.Errorf("fresh server should list no certificates: %v", empty)
	}
}

func TestRenewCaddyCertificate(t *testing.T) {
	srv, c, cfg := newFileTestServer(t)
	srv.certRenewTimeout = 2 * time.Second
	srv.certRenewInterval = 20 * time.Millisecond
	dir := filepath.Join(cfg.CaddyDataDir, "certificates", "issuer-x", "renew.example.com")
	crt := filepath.Join(dir, "renew.example.com.crt")
	writeSelfSignedCert(t, crt, []string{"renew.example.com"}, time.Now().AddDate(0, 0, 5), 201)
	if err := os.WriteFile(filepath.Join(dir, "renew.example.com.key"), []byte("oldkey"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "renew.example.com.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &certTestRunner{}
	runner.onReload = func() {
		writeSelfSignedCert(t, crt, []string{"renew.example.com"}, time.Now().AddDate(0, 0, 90), 202)
	}
	srv.runner = runner

	c.expect("POST", "/api/certificates/renew", map[string]any{"source": "caddy", "name": "renew.example.com"}, 400)
	c.expect("POST", "/api/certificates/renew", map[string]any{"source": "caddy", "name": "../../etc", "confirm": true}, 400)
	c.expect("POST", "/api/certificates/renew", map[string]any{"source": "caddy", "name": "nope.example.com", "confirm": true}, 502)

	res := c.expect("POST", "/api/certificates/renew", map[string]any{"source": "caddy", "name": "renew.example.com", "confirm": true}, 200)
	cert := m(res["certificate"])
	if cert["status"] != "valid" || cert["source"] != "caddy" || cert["renewable"] != true {
		t.Errorf("renewed certificate wrong: %v", cert)
	}
	if !strings.Contains(res["message"].(string), "renew.example.com") {
		t.Errorf("message lacks domain: %v", res["message"])
	}
	if n := certBackupCount(t, cfg.DataDir); n != 0 {
		t.Errorf("certificate backup folder not cleaned up: %d entries", n)
	}
	reloads := 0
	for _, call := range runner.calls {
		if call == "systemctl reload caddy" {
			reloads++
		}
	}
	if reloads != 1 {
		t.Errorf("expected one caddy reload, got %d: %v", reloads, runner.calls)
	}
}

func TestRenewCaddyCertificateRestoresOnTimeout(t *testing.T) {
	srv, c, cfg := newFileTestServer(t)
	srv.certRenewTimeout = 150 * time.Millisecond
	srv.certRenewInterval = 20 * time.Millisecond
	dir := filepath.Join(cfg.CaddyDataDir, "certificates", "issuer-x", "stuck.example.com")
	crt := filepath.Join(dir, "stuck.example.com.crt")
	original := writeSelfSignedCert(t, crt, []string{"stuck.example.com"}, time.Now().AddDate(0, 0, 3), 301)
	if err := os.WriteFile(filepath.Join(dir, "stuck.example.com.key"), []byte("oldkey"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &certTestRunner{} // reload never produces a new certificate
	srv.runner = runner

	c.expect("POST", "/api/certificates/renew", map[string]any{"source": "caddy", "name": "stuck.example.com", "confirm": true}, 502)
	got, err := os.ReadFile(crt)
	if err != nil {
		t.Fatalf("certificate file missing after failed renewal: %v", err)
	}
	if string(got) != string(original) {
		t.Errorf("the original certificate was not restored after the timeout")
	}
	if _, err := os.Stat(filepath.Join(dir, "stuck.example.com.key")); err != nil {
		t.Errorf("key file was not restored: %v", err)
	}
	if runner.callCount() < 2 {
		t.Errorf("expected the reload to be retried after restoring, calls: %v", runner.calls)
	}
	if n := certBackupCount(t, cfg.DataDir); n != 0 {
		t.Errorf("certificate backup folder not cleaned up: %d entries", n)
	}
}

func TestRenewCertbotCertificate(t *testing.T) {
	srv, c, cfg := newFileTestServer(t)
	live := filepath.Join(cfg.LetsEncryptDir, "live", "mail.example.com", "cert.pem")
	writeSelfSignedCert(t, live, []string{"mail.example.com"}, time.Now().AddDate(0, 0, 20), 401)
	if err := os.MkdirAll(filepath.Join(cfg.LetsEncryptDir, "renewal"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.LetsEncryptDir, "renewal", "mail.example.com.conf"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &certTestRunner{}
	runner.onCertbot = func() {
		writeSelfSignedCert(t, live, []string{"mail.example.com"}, time.Now().AddDate(0, 0, 90), 402)
	}
	srv.runner = runner

	res := c.expect("POST", "/api/certificates/renew", map[string]any{"source": "certbot", "name": "mail.example.com", "confirm": true}, 200)
	cert := m(res["certificate"])
	if cert["source"] != "certbot" || cert["status"] != "valid" {
		t.Errorf("renewed certbot certificate wrong: %v", cert)
	}
	found := false
	for _, call := range runner.calls {
		if strings.Contains(call, "certbot renew --force-renewal --cert-name mail.example.com") {
			found = true
		}
	}
	if !found {
		t.Errorf("certbot renew command not issued: %v", runner.calls)
	}
}

func TestRenewAllCertificates(t *testing.T) {
	srv, c, cfg := newFileTestServer(t)
	srv.certRenewTimeout = 2 * time.Second
	srv.certRenewInterval = 20 * time.Millisecond
	dir := filepath.Join(cfg.CaddyDataDir, "certificates", "issuer-x", "all.example.com")
	crt := filepath.Join(dir, "all.example.com.crt")
	writeSelfSignedCert(t, crt, []string{"all.example.com"}, time.Now().AddDate(0, 0, 4), 501)
	live := filepath.Join(cfg.LetsEncryptDir, "live", "mail.example.com", "cert.pem")
	writeSelfSignedCert(t, live, []string{"mail.example.com"}, time.Now().AddDate(0, 0, 4), 502)
	if err := os.MkdirAll(filepath.Join(cfg.LetsEncryptDir, "renewal"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.LetsEncryptDir, "renewal", "mail.example.com.conf"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &certTestRunner{}
	runner.onReload = func() {
		writeSelfSignedCert(t, crt, []string{"all.example.com"}, time.Now().AddDate(0, 0, 90), 503)
	}
	runner.onCertbot = func() {
		writeSelfSignedCert(t, live, []string{"mail.example.com"}, time.Now().AddDate(0, 0, 90), 504)
	}
	srv.runner = runner

	c.expect("POST", "/api/certificates/renew", map[string]any{"all": true}, 400)
	res := c.expect("POST", "/api/certificates/renew", map[string]any{"all": true, "confirm": true}, 200)
	if res["renewed"].(float64) != 2 || res["failed"].(float64) != 0 || res["ok"] != true {
		t.Fatalf("renew-all response wrong: %v", res)
	}
	results := arr(res["results"])
	if len(results) != 2 {
		t.Fatalf("expected 2 renew results, got %v", results)
	}
}

func TestCertificatesUnusedAndCleanup(t *testing.T) {
	srv, c, cfg := newFileTestServer(t)
	now := time.Now()
	caddyDir := filepath.Join(cfg.CaddyDataDir, "certificates", "issuer-x")
	writeSelfSignedCert(t, filepath.Join(caddyDir, "example.com", "example.com.crt"), []string{"example.com"}, now.AddDate(0, 0, 60), 601)
	leftoverCrt := filepath.Join(caddyDir, "leftover.example.com", "leftover.example.com.crt")
	writeSelfSignedCert(t, leftoverCrt, []string{"leftover.example.com"}, now.AddDate(0, 0, 30), 602)
	if err := os.WriteFile(filepath.Join(caddyDir, "leftover.example.com", "leftover.example.com.key"), []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	panelCrt := filepath.Join(caddyDir, "panel.example.com", "panel.example.com.crt")
	writeSelfSignedCert(t, panelCrt, []string{"panel.example.com"}, now.AddDate(0, 0, 200), 603)
	writeSelfSignedCert(t, filepath.Join(cfg.LetsEncryptDir, "live", "mail.example.com", "cert.pem"), []string{"mail.example.com"}, now.AddDate(0, 0, 60), 604)

	// panel.example.com is referenced by a hand-managed Caddy snippet.
	if err := os.MkdirAll(cfg.CaddySitesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.CaddySitesDir, "panel.caddy"), []byte("panel.example.com {\n\treverse_proxy 127.0.0.1:8080\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.store.CreateSite(store.Site{Name: "Example", Domain: "example.com", Type: "static", RootPath: filepath.Join(cfg.WebRoot, "example.com"), TLSMode: "auto", Status: "active"}); err != nil {
		t.Fatal(err)
	}

	res := c.expect("GET", "/api/certificates", nil, 200)
	sum := m(res["summary"])
	if sum["total"].(float64) != 4 || sum["unused"].(float64) != 3 || sum["removable"].(float64) != 1 {
		t.Fatalf("summary wrong: %v", sum)
	}
	byName := map[string]map[string]any{}
	for _, it := range arr(res["items"]) {
		r := m(it)
		byName[r["renew_name"].(string)] = r
	}
	if byName["example.com"]["unused"] != false || byName["example.com"]["removable"] != false {
		t.Errorf("matched certificate flagged unused: %v", byName["example.com"])
	}
	if byName["leftover.example.com"]["unused"] != true || byName["leftover.example.com"]["in_caddy_config"] != false || byName["leftover.example.com"]["removable"] != true {
		t.Errorf("leftover certificate flags wrong: %v", byName["leftover.example.com"])
	}
	if byName["panel.example.com"]["unused"] != true || byName["panel.example.com"]["in_caddy_config"] != true || byName["panel.example.com"]["removable"] != false {
		t.Errorf("panel certificate should be protected by Caddy config: %v", byName["panel.example.com"])
	}
	if byName["mail.example.com"]["unused"] != true || byName["mail.example.com"]["removable"] != false {
		t.Errorf("certbot certificate must never be removable: %v", byName["mail.example.com"])
	}

	c.expect("POST", "/api/certificates/cleanup", map[string]any{}, 400)
	clean := c.expect("POST", "/api/certificates/cleanup", map[string]any{"confirm": true}, 200)
	if clean["removed"].(float64) != 1 || clean["ok"] != true {
		t.Fatalf("cleanup response wrong: %v", clean)
	}
	if len(arr(clean["removed_items"])) != 1 || m(arr(clean["removed_items"])[0])["renew_name"] != "leftover.example.com" {
		t.Errorf("cleanup removed wrong certificate: %v", clean["removed_items"])
	}
	if _, err := os.Stat(filepath.Join(caddyDir, "leftover.example.com")); !os.IsNotExist(err) {
		t.Errorf("leftover certificate folder still on disk (err=%v)", err)
	}
	if _, err := os.Stat(panelCrt); err != nil {
		t.Errorf("protected Caddy-config certificate was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.LetsEncryptDir, "live", "mail.example.com", "cert.pem")); err != nil {
		t.Errorf("certbot certificate was removed: %v", err)
	}
	after := c.expect("GET", "/api/certificates", nil, 200)
	if m(after["summary"])["removable"].(float64) != 0 || m(after["summary"])["unused"].(float64) != 2 {
		t.Errorf("summary after cleanup wrong: %v", after["summary"])
	}
	// A second cleanup is a no-op.
	again := c.expect("POST", "/api/certificates/cleanup", map[string]any{"confirm": true}, 200)
	if again["removed"].(float64) != 0 {
		t.Errorf("second cleanup should remove nothing: %v", again)
	}
	act := c.expect("GET", "/api/activity?q=certificates.cleanup", nil, 200)
	if len(arr(act["items"])) < 1 {
		t.Errorf("cleanup audit entry missing")
	}
}
