package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shafiqnoorzai/librecp/internal/store"
)

func TestCloudflareSiteCheck(t *testing.T) {
	records := []cfMockRecord{
		{ID: "r1", Type: "A", Name: "example.com", Content: "203.0.113.30", TTL: 1},
		{ID: "r2", Type: "CNAME", Name: "www.example.com", Content: "old.example.org", TTL: 1},
		{ID: "r3", Type: "A", Name: "prox.example.com", Content: "203.0.113.30", TTL: 1, Proxied: true},
		{ID: "r4", Type: "AAAA", Name: "prox.example.com", Content: "2001:db8::30", TTL: 1, Proxied: true},
		{ID: "r5", Type: "CNAME", Name: "www.prox.example.com", Content: "prox.example.com", TTL: 1},
	}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer cf-token" {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"message":"Invalid access token"}]}`))
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/zones":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"zone1","name":"example.com","status":"active"}]}`))
		case r.Method == "GET" && r.URL.Path == "/zones/zone1/dns_records":
			raw, _ := json.Marshal(map[string]any{"success": true, "result": records})
			_, _ = w.Write(raw)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	t.Setenv("LIBRECP_CLOUDFLARE_API_URL", mock.URL)
	t.Setenv("LIBRECP_PUBLIC_IPS", "203.0.113.30,2001:db8::30")
	srv, c, cfg := newFileTestServer(t)
	if _, err := srv.store.CreateSite(store.Site{Name: "Example", Domain: "example.com", Type: "static", RootPath: filepath.Join(cfg.WebRoot, "example.com"), TLSMode: "auto", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.store.CreateSite(store.Site{Name: "Prox", Domain: "prox.example.com", Type: "static", RootPath: filepath.Join(cfg.WebRoot, "prox.example.com"), TLSMode: "auto", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.store.CreateSite(store.Site{Name: "Other", Domain: "other.org", Type: "static", RootPath: filepath.Join(cfg.WebRoot, "other.org"), TLSMode: "auto", Status: "active"}); err != nil {
		t.Fatal(err)
	}

	// Not connected -> 400.
	c.expect("GET", "/api/cloudflare/site-check", nil, 400)
	c.expect("PUT", "/api/cloudflare", map[string]any{"token": "cf-token"}, 200)

	res := c.expect("GET", "/api/cloudflare/site-check", nil, 200)
	if res["checked"].(float64) != 3 {
		t.Fatalf("checked = %v, want 3", res["checked"])
	}
	if res["ipv4"] != "203.0.113.30" || res["ipv6"] != "2001:db8::30" || res["proxied"] != false {
		t.Errorf("top-level comparison context wrong: %v %v %v", res["ipv4"], res["ipv6"], res["proxied"])
	}
	sum := m(res["summary"])
	if sum["wrong"].(float64) != 2 || sum["no_zone"].(float64) != 1 || sum["ok"].(float64) != 0 || sum["missing"].(float64) != 0 {
		t.Errorf("summary wrong: %v", sum)
	}
	rs := m(res["record_summary"])
	if rs["ok"].(float64) != 2 || rs["wrong"].(float64) != 3 || rs["missing"].(float64) != 1 {
		t.Errorf("record summary wrong: %v", rs)
	}
	byDomain := map[string]map[string]any{}
	for _, it := range arr(res["sites"]) {
		s := m(it)
		byDomain[s["domain"].(string)] = s
	}

	ex := byDomain["example.com"]
	if ex["status"] != "wrong" || ex["zone"] != "example.com" {
		t.Errorf("example.com site check wrong: %v", ex)
	}
	exChecks := arr(ex["checks"])
	if len(exChecks) != 3 {
		t.Fatalf("expected 3 checks for example.com, got %v", exChecks)
	}
	want := []struct{ typ, status string }{{"A", "ok"}, {"AAAA", "missing"}, {"CNAME", "wrong"}}
	for i, w := range want {
		ch := m(exChecks[i])
		if ch["type"] != w.typ || ch["status"] != w.status {
			t.Errorf("check %d = %v, want %s %s", i, ch, w.typ, w.status)
		}
	}
	if m(exChecks[1])["expected"] != "2001:db8::30" {
		t.Errorf("missing AAAA check should show expected IPv6: %v", exChecks[1])
	}
	cname := m(exChecks[2])
	if cname["found"] != "old.example.org" || !strings.Contains(cname["detail"].(string), "old.example.org") || !strings.Contains(cname["detail"].(string), "example.com") {
		t.Errorf("wrong CNAME check detail off: %v", cname)
	}

	px := byDomain["prox.example.com"]
	if px["status"] != "wrong" {
		t.Errorf("prox.example.com should be wrong due to proxy state: %v", px)
	}
	for _, ch := range arr(px["checks"]) {
		cm := m(ch)
		if (cm["type"] == "A" || cm["type"] == "AAAA") && (cm["status"] != "wrong" || !strings.Contains(cm["detail"].(string), "Proxied in Cloudflare")) {
			t.Errorf("proxy mismatch not flagged: %v", cm)
		}
	}

	if oth := byDomain["other.org"]; oth["status"] != "no_zone" || len(arr(oth["checks"])) != 0 {
		t.Errorf("other.org should be no_zone: %v", oth)
	}
}
