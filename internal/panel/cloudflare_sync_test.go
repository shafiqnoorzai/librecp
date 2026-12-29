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

	"github.com/shafiqnoorzai/librecp/internal/store"
)

func TestCloudflareSyncExistingSites(t *testing.T) {
	var mu sync.Mutex
	records := map[string]cfMockRecord{}
	nextID := 0
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer cf-token" {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"message":"Invalid access token"}]}`))
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "GET" && r.URL.Path == "/zones":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"zone1","name":"example.com","status":"active"}]}`))
		case r.Method == "GET" && r.URL.Path == "/zones/zone1/dns_records":
			list := []cfMockRecord{}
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
			var rec cfMockRecord
			_ = json.NewDecoder(r.Body).Decode(&rec)
			rec.ID = id
			records[id] = rec
			raw, _ := json.Marshal(map[string]any{"success": true, "result": rec})
			_, _ = w.Write(raw)
		case r.Method == "DELETE" && strings.HasPrefix(r.URL.Path, "/zones/zone1/dns_records/"):
			delete(records, strings.TrimPrefix(r.URL.Path, "/zones/zone1/dns_records/"))
			_, _ = w.Write([]byte(`{"success":true,"result":{}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	t.Setenv("LIBRECP_CLOUDFLARE_API_URL", mock.URL)
	t.Setenv("LIBRECP_PUBLIC_IPS", "203.0.113.30,2001:db8::30")
	srv, c, cfg := newFileTestServer(t)
	// Not connected -> 400.
	c.expect("POST", "/api/cloudflare/sync-sites", map[string]any{"preview": true}, 400)
	// Existing sites created directly (like sites created before automation).
	s1, err := srv.store.CreateSite(store.Site{Name: "Existing", Domain: "existing.example.com", Type: "static", RootPath: filepath.Join(cfg.WebRoot, "existing.example.com"), TLSMode: "auto", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.store.CreateSite(store.Site{Name: "Other", Domain: "other.example.org", Type: "static", RootPath: filepath.Join(cfg.WebRoot, "other.example.org"), TLSMode: "auto", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	// Site with pre-existing manual records that LibreCP must never delete.
	manualRoot := filepath.Join(cfg.WebRoot, "manual.example.com")
	manual, err := srv.store.CreateSite(store.Site{Name: "Manual", Domain: "manual.example.com", Type: "static", RootPath: manualRoot, TLSMode: "auto", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	records["manualA"] = cfMockRecord{ID: "manualA", Type: "A", Name: "manual.example.com", Content: "198.51.100.9", TTL: 1}
	mu.Unlock()
	c.expect("PUT", "/api/cloudflare", map[string]any{"token": "cf-token"}, 200)
	// Disable automatic DNS; explicit sync must still work.
	c.expect("PUT", "/api/cloudflare", map[string]any{"auto_dns": false}, 200)

	// Applying without preview/confirm is refused.
	c.expect("POST", "/api/cloudflare/sync-sites", map[string]any{}, 400)
	c.expect("POST", "/api/cloudflare/sync-sites", map[string]any{"confirm": false}, 400)

	// Preview shows a diff (2 creates for existing, 1 update + 2 creates for manual) without mutating Cloudflare.
	prev := c.expect("POST", "/api/cloudflare/sync-sites", map[string]any{"preview": true}, 200)
	if prev["preview"] != true || prev["checked"].(float64) != 3 {
		t.Fatalf("preview response wrong: %v", prev)
	}
	changes := arr(prev["changes"])
	if len(changes) != 6 {
		t.Fatalf("expected 6 planned changes, got %d: %v", len(changes), changes)
	}
	var sawUpdate bool
	for _, ch := range changes {
		op := m(ch)
		if op["action"] == "update" && op["type"] == "A" && op["name"] == "manual.example.com" {
			if op["old_content"] != "198.51.100.9" || op["content"] != "203.0.113.30" {
				t.Errorf("preview update diff wrong: %v", op)
			}
			sawUpdate = true
		}
	}
	if !sawUpdate {
		t.Errorf("preview missing manual A update: %v", changes)
	}
	mu.Lock()
	if len(records) != 1 {
		t.Errorf("preview mutated Cloudflare records: %+v", records)
	}
	mu.Unlock()

	// Apply confirmed changes.
	res := c.expect("POST", "/api/cloudflare/sync-sites", map[string]any{"confirm": true}, 200)
	if res["ok"] != true || res["checked"].(float64) != 3 || res["synced_sites"].(float64) != 2 || res["created"].(float64) != 5 || res["updated"].(float64) != 1 || res["deleted"].(float64) != 0 || res["failed"].(float64) != 0 {
		t.Fatalf("apply response wrong: %v", res)
	}
	mu.Lock()
	byName := map[string]cfMockRecord{}
	for _, rec := range records {
		byName[rec.Type+" "+rec.Name] = rec
	}
	mu.Unlock()
	if byName["A existing.example.com"].Content != "203.0.113.30" || byName["AAAA existing.example.com"].Content != "2001:db8::30" || byName["CNAME www.existing.example.com"].Content != "existing.example.com" {
		t.Errorf("synced records wrong: %+v", byName)
	}
	if len(byName) != 6 { // 3 existing + 3 manual (A updated in place + AAAA + www)
		t.Errorf("unexpected records: %+v", byName)
	}
	if byName["A manual.example.com"].ID != "manualA" || byName["A manual.example.com"].Content != "203.0.113.30" {
		t.Errorf("manual A should be updated in place, not recreated: %+v", byName["A manual.example.com"])
	}
	links, _ := srv.store.ListCloudflareDNSRecords(s1.ID)
	if len(links) != 3 {
		t.Errorf("expected 3 owned links for existing site, got %+v", links)
	}
	// Preview again: everything in sync, no changes.
	prev2 := c.expect("POST", "/api/cloudflare/sync-sites", map[string]any{"preview": true}, 200)
	if len(arr(prev2["changes"])) != 0 {
		t.Errorf("expected no changes after sync: %v", prev2)
	}
	res2 := c.expect("POST", "/api/cloudflare/sync-sites", map[string]any{"confirm": true}, 200)
	if res2["created"].(float64) != 0 || res2["updated"].(float64) != 0 || res2["deleted"].(float64) != 0 {
		t.Errorf("second apply should be a no-op: %v", res2)
	}
	mu.Lock()
	if len(records) != 6 {
		t.Errorf("second apply created duplicates: %+v", records)
	}
	mu.Unlock()

	// Delete manual site: only LibreCP-created AAAA/www are removed; manual A stays.
	c.expect("DELETE", fmt.Sprintf("/api/sites/%d", manual.ID), nil, 200)
	mu.Lock()
	stillA := false
	for _, rec := range records {
		if rec.Type == "A" && rec.Name == "manual.example.com" {
			stillA = true
		}
		if strings.HasSuffix(rec.Name, "manual.example.com") && rec.Type != "A" {
			t.Errorf("LibreCP-created record not deleted: %+v", rec)
		}
	}
	mu.Unlock()
	if !stillA {
		t.Error("pre-existing manual A record was deleted by site cleanup")
	}

	act := c.expect("GET", "/api/activity?q=cloudflare.dns_sync", nil, 200)
	if len(arr(act["items"])) < 2 {
		t.Errorf("expected cloudflare.dns_sync audit entries: %v", act["items"])
	}
}
