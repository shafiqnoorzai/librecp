package panel

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shafiqnoorzai/vpsdeck/internal/store"
	"github.com/shafiqnoorzai/vpsdeck/internal/system"
)

type fakeHealthTransport struct {
	mu     sync.Mutex
	status map[string]int
	down   map[string]bool
}

func (f *fakeHealthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := req.URL.Hostname()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down[host] {
		return nil, errors.New("dial tcp: i/o timeout")
	}
	code := f.status[host]
	if code == 0 {
		code = 200
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header), Request: req}, nil
}

func TestSiteHealthChecksAndAlerts(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		w.WriteHeader(204)
	}))
	defer hook.Close()

	srv, c, cfg := newFileTestServer(t)
	ft := &fakeHealthTransport{status: map[string]int{"good.example.com": 200, "bad.example.com": 502}, down: map[string]bool{}}
	srv.siteHealth = &http.Client{Transport: ft}
	if _, err := srv.store.CreateSite(store.Site{Name: "Good", Domain: "good.example.com", Type: "static", RootPath: filepath.Join(cfg.WebRoot, "good.example.com"), TLSMode: "auto", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.store.CreateSite(store.Site{Name: "Bad", Domain: "bad.example.com", Type: "static", RootPath: filepath.Join(cfg.WebRoot, "bad.example.com"), TLSMode: "auto", Status: "active"}); err != nil {
		t.Fatal(err)
	}

	// Config validation + defaults for the new alert fields.
	c.expect("PUT", "/api/notifications", map[string]any{
		"enabled": true, "webhook_enabled": true, "webhook_url": hook.URL,
		"event_site_down": true, "event_cert_expiring": true, "cert_expiry_days": 200,
		"disk_threshold": 85, "memory_threshold": 85,
	}, 400)
	saved := c.expect("PUT", "/api/notifications", map[string]any{
		"enabled": true, "webhook_enabled": true, "webhook_url": hook.URL,
		"event_site_down": true, "event_cert_expiring": true, "cert_expiry_days": 10,
		"disk_threshold": 85, "memory_threshold": 85,
	}, 200)
	cfgOut := m(saved["config"])
	if cfgOut["event_site_down"] != true || cfgOut["event_cert_expiring"] != true || cfgOut["cert_expiry_days"].(float64) != 10 {
		t.Fatalf("notification config new fields wrong: %v", cfgOut)
	}

	// First run: bad site fails once (no alert yet), good site is up.
	res1 := c.expect("POST", "/api/sites/health/check", map[string]any{}, 200)
	byDomain := map[string]map[string]any{}
	sites, _ := srv.store.ListSites()
	for _, it := range arr(res1["items"]) {
		h := m(it)
		for _, s := range sites {
			if s.ID == int64(h["site_id"].(float64)) {
				byDomain[s.Domain] = h
			}
		}
	}
	if byDomain["good.example.com"]["ok"] != true || byDomain["good.example.com"]["status_code"].(float64) != 200 {
		t.Errorf("good site health wrong: %v", byDomain["good.example.com"])
	}
	if byDomain["bad.example.com"]["ok"] != false || byDomain["bad.example.com"]["error"] != "HTTP 502" || byDomain["bad.example.com"]["consecutive_failures"].(float64) != 1 {
		t.Errorf("bad site health wrong: %v", byDomain["bad.example.com"])
	}
	mu.Lock()
	if len(bodies) != 0 {
		t.Errorf("no alert expected after a single failure, got %v", bodies)
	}
	mu.Unlock()

	// Second failure in a row -> "Website down" alert.
	c.expect("POST", "/api/sites/health/check", map[string]any{}, 200)
	mu.Lock()
	if len(bodies) != 1 || !strings.Contains(bodies[0], "Website down: bad.example.com") {
		t.Errorf("expected one website-down alert, got %v", bodies)
	}
	mu.Unlock()
	st, _ := srv.store.AlertState("site:bad.example.com")
	if !st.Active {
		t.Errorf("site alert state should be active")
	}

	// Recovery -> "Website recovered" alert and state cleared.
	ft.mu.Lock()
	ft.status["bad.example.com"] = 200
	ft.mu.Unlock()
	c.expect("POST", "/api/sites/health/check", map[string]any{}, 200)
	mu.Lock()
	if len(bodies) != 2 || !strings.Contains(bodies[1], "Website recovered: bad.example.com") {
		t.Errorf("expected a recovery alert, got %v", bodies)
	}
	mu.Unlock()
	st, _ = srv.store.AlertState("site:bad.example.com")
	if st.Active {
		t.Errorf("site alert state should be cleared after recovery")
	}

	// GET /api/sites includes the health rows.
	list := c.expect("GET", "/api/sites", nil, 200)
	health := arr(list["health"])
	if len(health) != 2 {
		t.Errorf("expected 2 health rows in /api/sites, got %v", health)
	}
	for _, h := range health {
		hm := m(h)
		if hm["checked_at"].(float64) == 0 {
			t.Errorf("health row missing checked_at: %v", hm)
		}
	}

	// Deleting a site removes its health row.
	badSite := int64(byDomain["bad.example.com"]["site_id"].(float64))
	if err := srv.store.DeleteSite(badSite); err != nil {
		t.Fatal(err)
	}
	rows, _ := srv.store.ListSiteHealth()
	if len(rows) != 1 {
		t.Errorf("health rows after site delete = %d, want 1", len(rows))
	}
}

func TestCertificateExpiryAlerts(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		w.WriteHeader(204)
	}))
	defer hook.Close()

	srv, c, cfg := newFileTestServer(t)
	srv.notifyUsage = func() system.UsageInfo { return system.UsageInfo{DiskPercent: 10, MemoryPercent: 10} }
	srv.notifyServices = nil
	c.expect("PUT", "/api/notifications", map[string]any{
		"enabled": true, "webhook_enabled": true, "webhook_url": hook.URL,
		"event_cert_expiring": true, "cert_expiry_days": 10,
		"disk_threshold": 85, "memory_threshold": 85,
	}, 200)

	dir := filepath.Join(cfg.CaddyDataDir, "certificates", "issuer-x", "x.example.com")
	crt := filepath.Join(dir, "x.example.com.crt")
	writeSelfSignedCert(t, crt, []string{"x.example.com"}, time.Now().AddDate(0, 0, 5), 901)

	srv.runAlertMonitorTick(context.Background())
	mu.Lock()
	if len(bodies) != 1 || !strings.Contains(bodies[0], "Certificate expiring: x.example.com") {
		t.Fatalf("expected certificate expiry alert, got %v", bodies)
	}
	mu.Unlock()
	st, _ := srv.store.AlertState("cert:caddy:x.example.com")
	if !st.Active {
		t.Errorf("certificate alert state should be active")
	}

	// Same tick again: still expiring, but inside the 24h cooldown -> no repeat.
	srv.runAlertMonitorTick(context.Background())
	mu.Lock()
	if len(bodies) != 1 {
		t.Errorf("expected no repeat alert inside cooldown, got %d", len(bodies))
	}
	mu.Unlock()

	// Renewed certificate -> "alert cleared" notification and state reset.
	writeSelfSignedCert(t, crt, []string{"x.example.com"}, time.Now().AddDate(0, 0, 90), 902)
	srv.runAlertMonitorTick(context.Background())
	mu.Lock()
	if len(bodies) != 2 || !strings.Contains(bodies[1], "Certificate alert cleared: x.example.com") {
		t.Errorf("expected certificate cleared alert, got %v", bodies)
	}
	mu.Unlock()
	st, _ = srv.store.AlertState("cert:caddy:x.example.com")
	if st.Active {
		t.Errorf("certificate alert state should be cleared after renewal")
	}
}
