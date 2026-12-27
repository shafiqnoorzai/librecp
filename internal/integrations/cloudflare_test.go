package integrations

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCloudflareClient(t *testing.T) {
	var lastAuth, lastMethod string
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth, lastMethod = r.Header.Get("Authorization"), r.Method
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&lastBody)
		}
		w.Header().Set("Content-Type", "application/json")
		if lastAuth != "Bearer tok123" {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":9109,"message":"Invalid access token"}]}`))
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/zones":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"zone1","name":"example.com","status":"active","name_servers":["a.ns.cloudflare.com"]}]}`))
		case r.Method == "GET" && r.URL.Path == "/zones/zone1/dns_records":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"rec1","type":"A","name":"www.example.com","content":"1.2.3.4","ttl":1,"proxied":true}]}`))
		case r.Method == "POST" && r.URL.Path == "/zones/zone1/dns_records":
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"rec2","type":"TXT","name":"test.example.com","content":"hello","ttl":120,"proxied":false}}`))
		case r.Method == "PATCH" && r.URL.Path == "/zones/zone1/dns_records/rec1":
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"rec1","type":"A","name":"www.example.com","content":"5.6.7.8","ttl":300,"proxied":false}}`))
		case r.Method == "DELETE" && r.URL.Path == "/zones/zone1/dns_records/rec1":
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"rec1"}}`))
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/settings/ssl"):
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"ssl","value":"full"}}`))
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/settings/always_use_https"):
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"always_use_https","value":"on"}}`))
		case r.Method == "PATCH":
			_, _ = w.Write([]byte(`{"success":true,"result":{"value":"ok"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cf := &Cloudflare{Token: "tok123", BaseURL: srv.URL, Client: srv.Client()}
	zones, err := cf.ListZones(context.Background())
	if err != nil || len(zones) != 1 || zones[0].Name != "example.com" {
		t.Fatalf("ListZones = %+v, %v", zones, err)
	}
	recs, err := cf.ListRecords(context.Background(), "zone1")
	if err != nil || len(recs) != 1 || !recs[0].Proxied {
		t.Fatalf("ListRecords = %+v, %v", recs, err)
	}
	rec, err := cf.CreateRecord(context.Background(), "zone1", CFRecord{Type: "TXT", Name: "test.example.com", Content: "hello", TTL: 120})
	if err != nil || rec.ID != "rec2" || lastMethod != "POST" || lastBody["type"] != "TXT" {
		t.Fatalf("CreateRecord = %+v, %v body=%v", rec, err, lastBody)
	}
	upd, err := cf.UpdateRecord(context.Background(), "zone1", CFRecord{ID: "rec1", Type: "A", Name: "www.example.com", Content: "5.6.7.8", TTL: 300})
	if err != nil || upd.Content != "5.6.7.8" || lastMethod != "PATCH" || lastBody["content"] != "5.6.7.8" || lastBody["ttl"].(float64) != 300 {
		t.Fatalf("UpdateRecord = %+v, %v body=%v", upd, err, lastBody)
	}
	if _, err := cf.UpdateRecord(context.Background(), "zone1", CFRecord{ID: "bad/id", Type: "A"}); err == nil {
		t.Error("invalid record id should fail")
	}
	if err := cf.DeleteRecord(context.Background(), "zone1", "rec1"); err != nil || lastMethod != "DELETE" {
		t.Fatalf("DeleteRecord: %v", err)
	}
	tls, err := cf.GetTLS(context.Background(), "zone1")
	if err != nil || tls.SSLMode != "full" || tls.AlwaysHTTPS != "on" {
		t.Fatalf("GetTLS = %+v, %v", tls, err)
	}
	if err := cf.SetTLS(context.Background(), "zone1", "strict", "on"); err != nil {
		t.Fatalf("SetTLS: %v", err)
	}
	// Error envelope and invalid ids.
	bad := &Cloudflare{Token: "wrong", BaseURL: srv.URL, Client: srv.Client()}
	if _, err := bad.ListZones(context.Background()); err == nil || !strings.Contains(err.Error(), "Invalid access token") {
		t.Errorf("expected token error, got %v", err)
	}
	if _, err := cf.ListRecords(context.Background(), "bad/id"); err == nil {
		t.Error("invalid zone id should fail")
	}
}
