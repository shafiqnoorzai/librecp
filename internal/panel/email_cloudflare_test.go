package panel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/shafiqnoorzai/vpsdeck/internal/integrations"
)

func TestMailDNSCloudflarePublish(t *testing.T) {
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
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	t.Setenv("VPSDECK_CLOUDFLARE_API_URL", mock.URL)
	t.Setenv("VPSDECK_PUBLIC_IPS", "203.0.113.30")
	srv, c, _ := newFileTestServer(t)
	if err := srv.store.SetSetting("mail_hostname", "mail.forum.test"); err != nil {
		t.Fatal(err)
	}
	if err := srv.store.CreateMailDomain("example.com"); err != nil {
		t.Fatal(err)
	}
	if err := srv.store.SetMailDKIM("example.com", "mail", "v=DKIM1; k=rsa; p=TESTKEY"); err != nil {
		t.Fatal(err)
	}
	c.expect("PUT", "/api/cloudflare", map[string]any{"token": "cf-token"}, 200)

	// Overview: the zone is detected through Cloudflare; the four records are missing but manageable.
	ov := c.expect("GET", "/api/email", nil, 200)
	var dv map[string]any
	for _, d := range arr(ov["domains"]) {
		if m(d)["domain"] == "example.com" {
			dv = m(d)
		}
	}
	if dv == nil {
		t.Fatalf("mail domain missing from overview: %v", ov["domains"])
	}
	if dv["dns_provider"] != "cloudflare" {
		t.Errorf("dns_provider = %v, want cloudflare", dv["dns_provider"])
	}
	missing := map[string]bool{}
	for _, rq := range arr(dv["dns"]) {
		q := m(rq)
		if q["present"] == false && q["manageable"] == true {
			missing[q["key"].(string)] = true
		}
	}
	for _, k := range []string{"mx", "spf", "dmarc", "dkim"} {
		if !missing[k] {
			t.Errorf("requirement %s should be missing+manageable in Cloudflare: %v", k, dv["dns"])
		}
	}

	// Publish the missing records to Cloudflare.
	res := c.expect("POST", "/api/email/domains/example.com/dns", map[string]any{}, 200)
	if res["provider"] != "cloudflare" || res["ok"] != true {
		t.Fatalf("cloudflare mail dns response wrong: %v", res)
	}
	if len(arr(res["created"])) != 4 {
		t.Fatalf("expected 4 created records, got %v", res["created"])
	}
	mu.Lock()
	var mx, spf, dmarc, dkim *cfMockRecord
	for _, rec := range records {
		r := rec
		switch {
		case r.Type == "MX" && r.Name == "example.com":
			mx = &r
		case r.Type == "TXT" && r.Name == "example.com":
			spf = &r
		case r.Type == "TXT" && r.Name == "_dmarc.example.com":
			dmarc = &r
		case r.Type == "TXT" && r.Name == "mail._domainkey.example.com":
			dkim = &r
		}
	}
	mu.Unlock()
	if mx == nil || mx.Content != "mail.forum.test" || mx.Priority != 10 {
		t.Errorf("MX record wrong: %+v", mx)
	}
	if spf == nil || spf.Content != "v=spf1 mx ~all" {
		t.Errorf("SPF record wrong: %+v", spf)
	}
	if dmarc == nil || !strings.Contains(dmarc.Content, "v=DMARC1") || !strings.Contains(dmarc.Content, "postmaster@example.com") {
		t.Errorf("DMARC record wrong: %+v", dmarc)
	}
	if dkim == nil || dkim.Content != "v=DKIM1; k=rsa; p=TESTKEY" {
		t.Errorf("DKIM record wrong: %+v", dkim)
	}

	// Second publish is a no-op and the overview now reports the records present.
	res2 := c.expect("POST", "/api/email/domains/example.com/dns", map[string]any{}, 200)
	if len(arr(res2["created"])) != 0 {
		t.Errorf("second publish created records: %v", res2["created"])
	}
	ov2 := c.expect("GET", "/api/email", nil, 200)
	for _, d := range arr(ov2["domains"]) {
		if m(d)["domain"] != "example.com" {
			continue
		}
		for _, rq := range arr(m(d)["dns"]) {
			q := m(rq)
			if q["manageable"] == true && q["present"] != true {
				t.Errorf("requirement not present after publish: %v", q)
			}
		}
	}
	act := c.expect("GET", "/api/activity?q=email.dns", nil, 200)
	if len(arr(act["items"])) < 2 {
		t.Errorf("email.dns audit entries missing: %v", act["items"])
	}
}

func TestCFDNSRecordsAsStore(t *testing.T) {
	recs := cfDNSRecordsAsStore("Example.COM", []integrations.CFRecord{
		{Type: "TXT", Name: "example.com", Content: `"v=spf1 mx ~all"`},
		{Type: "MX", Name: "example.com", Content: "mail.forum.test", Priority: 10},
		{Type: "A", Name: "mail.other.test", Content: "203.0.113.30"},
	})
	if len(recs) != 3 {
		t.Fatalf("expected 3 records, got %d", len(recs))
	}
	if recs[0].Name != "@" || recs[0].Content != "v=spf1 mx ~all" || recs[0].Type != "TXT" {
		t.Errorf("TXT conversion wrong: %+v", recs[0])
	}
	if recs[1].Name != "@" || recs[1].Type != "MX" || recs[1].Content != "mail.forum.test" {
		t.Errorf("MX conversion wrong: %+v", recs[1])
	}
	if recs[2].Name != "mail.other.test" {
		t.Errorf("out-of-zone record should keep its full name: %+v", recs[2])
	}
}
