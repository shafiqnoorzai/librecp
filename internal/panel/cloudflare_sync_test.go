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

	"github.com/shafiqnoorzai/vpsdeck/internal/store"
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
	t.Setenv("VPSDECK_CLOUDFLARE_API_URL", mock.URL)
	t.Setenv("VPSDECK_PUBLIC_IPS", "203.0.113.30,2001:db8::30")
	srv, c, cfg := newFileTestServer(t)
	// Not connected -> 400.
	c.expect("POST", "/api/cloudflare/sync-sites", map[string]any{}, 400)
	// Create existing sites directly (bypassing create hook, like sites created before automation).
	s1, err := srv.store.CreateSite(store.Site{Name: "Existing", Domain: "existing.example.com", Type: "static", RootPath: filepath.Join(cfg.WebRoot, "existing.example.com"), TLSMode: "auto", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.store.CreateSite(store.Site{Name: "Other", Domain: "other.example.org", Type: "static", RootPath: filepath.Join(cfg.WebRoot, "other.example.org"), TLSMode: "auto", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	c.expect("PUT", "/api/cloudflare", map[string]any{"token": "cf-token"}, 200)
	// Disable automatic DNS; explicit sync must still work.
	c.expect("PUT", "/api/cloudflare", map[string]any{"auto_dns": false}, 200)
	res := c.expect("POST", "/api/cloudflare/sync-sites", map[string]any{}, 200)
	if res["ok"] != true || res["checked"].(float64) != 2 || res["synced_sites"].(float64) != 1 || res["records"].(float64) != 3 || res["failed"].(float64) != 0 {
		t.Fatalf("sync response wrong: %v", res)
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
	if len(byName) != 3 {
		t.Errorf("unexpected records for non-zone site or duplicates: %+v", byName)
	}
	links, _ := srv.store.ListCloudflareDNSRecords(s1.ID)
	if len(links) != 3 {
		t.Errorf("expected 3 links for sync, got %+v", links)
	}
	// Second sync updates in place, no duplicates.
	res2 := c.expect("POST", "/api/cloudflare/sync-sites", map[string]any{}, 200)
	if res2["ok"] != true || res2["records"].(float64) != 3 {
		t.Errorf("second sync response wrong: %v", res2)
	}
	mu.Lock()
	if len(records) != 3 {
		t.Errorf("second sync created duplicates: %+v", records)
	}
	mu.Unlock()
	act := c.expect("GET", "/api/activity?q=cloudflare.dns_sync", nil, 200)
	if len(arr(act["items"])) < 2 {
		t.Errorf("expected cloudflare.dns_sync audit entries: %v", act["items"])
	}
}
