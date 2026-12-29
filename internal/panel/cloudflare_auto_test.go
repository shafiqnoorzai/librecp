package panel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type cfMockRecord struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Content  string `json:"content"`
	TTL      int    `json:"ttl"`
	Proxied  bool   `json:"proxied"`
	Priority int    `json:"priority,omitempty"`
}

func TestCloudflareAutoDNSOnSiteLifecycle(t *testing.T) {
	var mu sync.Mutex
	records := map[string]cfMockRecord{}
	nextID := 0
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer cf-token" {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":9109,"message":"Invalid access token"}]}`))
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "GET" && r.URL.Path == "/zones":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"zone1","name":"example.com","status":"active"}]}`))
		case r.Method == "GET" && r.URL.Path == "/zones/zone1/dns_records":
			list := make([]cfMockRecord, 0, len(records))
			for _, rec := range records {
				list = append(list, rec)
			}
			raw, _ := json.Marshal(map[string]any{"success": true, "result": list})
			_, _ = w.Write(raw)
		case r.Method == "POST" && r.URL.Path == "/zones/zone1/dns_records":
			var rec cfMockRecord
			_ = json.NewDecoder(r.Body).Decode(&rec)
			nextID++
			rec.ID = fmt.Sprintf("rec%d", nextID)
			records[rec.ID] = rec
			raw, _ := json.Marshal(map[string]any{"success": true, "result": rec})
			_, _ = w.Write(raw)
		case r.Method == "PATCH" && strings.HasPrefix(r.URL.Path, "/zones/zone1/dns_records/"):
			id := strings.TrimPrefix(r.URL.Path, "/zones/zone1/dns_records/")
			if _, ok := records[id]; !ok {
				w.WriteHeader(404)
				_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":81044,"message":"Record does not exist"}]}`))
				return
			}
			var rec cfMockRecord
			_ = json.NewDecoder(r.Body).Decode(&rec)
			rec.ID = id
			records[id] = rec
			raw, _ := json.Marshal(map[string]any{"success": true, "result": rec})
			_, _ = w.Write(raw)
		case r.Method == "DELETE" && strings.HasPrefix(r.URL.Path, "/zones/zone1/dns_records/"):
			id := strings.TrimPrefix(r.URL.Path, "/zones/zone1/dns_records/")
			delete(records, id)
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"` + id + `"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	t.Setenv("LIBRECP_CLOUDFLARE_API_URL", mock.URL)
	t.Setenv("LIBRECP_PUBLIC_IPS", "203.0.113.20,2001:db8::20")
	srv, c, cfg := newFileTestServer(t)
	// Connect Cloudflare with default automation enabled.
	conn := c.expect("PUT", "/api/cloudflare", map[string]any{"token": "cf-token"}, 200)
	if conn["configured"] != true || conn["auto_dns"] != true || conn["auto_dns_proxied"] != false {
		t.Fatalf("cloudflare connect flags wrong: %v", conn)
	}

	siteBody := func(name, domain string) map[string]any {
		return map[string]any{"name": name, "domain": domain, "type": "static", "root_path": filepath.Join(cfg.WebRoot, domain), "tls_mode": "auto", "status": "active"}
	}
	// Create website -> A, AAAA and www CNAME created automatically.
	created := c.expect("POST", "/api/sites", siteBody("Auto Site", "auto.example.com"), 201)
	siteID := int(m(created["site"])["id"].(float64))
	mu.Lock()
	names := map[string]cfMockRecord{}
	for _, rec := range records {
		names[rec.Type+" "+rec.Name] = rec
	}
	mu.Unlock()
	if rec, ok := names["A auto.example.com"]; !ok || rec.Content != "203.0.113.20" || rec.Proxied {
		t.Errorf("A record not created correctly: %+v", names)
	}
	if rec, ok := names["AAAA auto.example.com"]; !ok || rec.Content != "2001:db8::20" {
		t.Errorf("AAAA record not created correctly: %+v", names)
	}
	if rec, ok := names["CNAME www.auto.example.com"]; !ok || rec.Content != "auto.example.com" {
		t.Errorf("www CNAME not created correctly: %+v", names)
	}
	links, _ := srv.store.ListCloudflareDNSRecords(int64(siteID))
	if len(links) != 3 {
		t.Errorf("expected 3 linked DNS records, got %+v", links)
	}
	// Existing matching record is updated in place (no duplicate).
	mu.Lock()
	records["existingA"] = cfMockRecord{ID: "existingA", Type: "A", Name: "auto2.example.com", Content: "198.51.100.1", TTL: 1}
	mu.Unlock()
	c.expect("POST", "/api/sites", siteBody("Auto Two", "auto2.example.com"), 201)
	mu.Lock()
	for id, rec := range records {
		if rec.Type == "A" && rec.Name == "auto2.example.com" && rec.Content != "203.0.113.20" {
			t.Errorf("existing A record not updated: %s %+v", id, rec)
		}
	}
	mu.Unlock()
	// Update website domain -> old records removed, new ones created.
	updBody := siteBody("Auto Site", "renamed.example.com")
	updBody["id"] = siteID
	c.expect("PUT", fmt.Sprintf("/api/sites/%d", siteID), updBody, 200)
	mu.Lock()
	for _, rec := range records {
		if strings.HasSuffix(rec.Name, "auto.example.com") || strings.Contains(rec.Name, "www.auto.example.com") {
			t.Errorf("stale record after domain change: %+v", rec)
		}
	}
	renamed := map[string]cfMockRecord{}
	for _, rec := range records {
		if strings.HasSuffix(rec.Name, "renamed.example.com") {
			renamed[rec.Type+" "+rec.Name] = rec
		}
	}
	mu.Unlock()
	if len(renamed) != 3 || renamed["A renamed.example.com"].Content != "203.0.113.20" || renamed["CNAME www.renamed.example.com"].Content != "renamed.example.com" {
		t.Errorf("renamed domain records wrong: %+v", renamed)
	}
	links, _ = srv.store.ListCloudflareDNSRecords(int64(siteID))
	for _, l := range links {
		if !strings.HasSuffix(l.Name, "renamed.example.com") {
			t.Errorf("stale DNS link after domain change: %+v", l)
		}
	}
	// Delete website -> all tracked records cleaned up.
	c.expect("DELETE", fmt.Sprintf("/api/sites/%d", siteID), nil, 200)
	mu.Lock()
	for _, rec := range records {
		if strings.HasSuffix(rec.Name, "renamed.example.com") {
			t.Errorf("record not cleaned up on delete: %+v", rec)
		}
	}
	mu.Unlock()
	if links, _ := srv.store.ListCloudflareDNSRecords(int64(siteID)); len(links) != 0 {
		t.Errorf("DNS links not removed on delete: %+v", links)
	}

	// Disable automation -> no records created.
	saved := c.expect("PUT", "/api/cloudflare", map[string]any{"auto_dns": false}, 200)
	if saved["auto_dns"] != false || saved["configured"] != true {
		t.Errorf("auto_dns toggle failed: %v", saved)
	}
	c.expect("POST", "/api/sites", siteBody("Off Site", "off.example.com"), 201)
	mu.Lock()
	for _, rec := range records {
		if strings.HasSuffix(rec.Name, "off.example.com") {
			t.Errorf("record created while auto_dns disabled: %+v", rec)
		}
	}
	mu.Unlock()
	// Enable with proxy -> new records proxied.
	c.expect("PUT", "/api/cloudflare", map[string]any{"auto_dns": true, "auto_dns_proxied": true}, 200)
	c.expect("POST", "/api/sites", siteBody("Prox Site", "prox.example.com"), 201)
	mu.Lock()
	proxCount := 0
	for _, rec := range records {
		if strings.HasSuffix(rec.Name, "prox.example.com") {
			proxCount++
			if !rec.Proxied {
				t.Errorf("expected proxied record: %+v", rec)
			}
		}
	}
	mu.Unlock()
	if proxCount != 3 {
		t.Errorf("expected 3 proxied records, got %d", proxCount)
	}
	act := c.expect("GET", "/api/activity?q=cloudflare.dns_auto", nil, 200)
	if len(arr(act["items"])) == 0 {
		t.Error("auto DNS changes not audited")
	}
}
