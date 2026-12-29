package panel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/store"
)

type mailOpsRunner struct {
	mu        sync.Mutex
	calls     []string
	queue     string
	failQuota bool
}

func (r *mailOpsRunner) Run(ctx context.Context, stdin string, env []string, name string, args ...string) ([]byte, []byte, error) {
	line := name + " " + strings.Join(args, " ")
	r.mu.Lock()
	r.calls = append(r.calls, line)
	r.mu.Unlock()
	if name == "docker" && len(args) >= 4 && args[0] == "inspect" && args[len(args)-1] == "librecp-mail" {
		return []byte("running\n"), nil, nil
	}
	if name == "docker" && len(args) >= 3 && args[0] == "exec" && args[1] == "librecp-mail" {
		sub := strings.Join(args[2:], " ")
		switch {
		case strings.HasPrefix(sub, "postqueue -p"):
			q := r.queue
			if q == "" {
				q = "Mail queue is empty\n"
			}
			return []byte(q), nil, nil
		case strings.HasPrefix(sub, "postqueue -f"):
			return nil, nil, nil
		case strings.HasPrefix(sub, "setup quota set "), strings.HasPrefix(sub, "setup quota del "):
			if r.failQuota {
				return nil, []byte("quota failed"), errors.New("exit status 1")
			}
			return nil, nil, nil
		case strings.HasPrefix(sub, "setup config dkim"):
			return nil, nil, nil
		case strings.HasPrefix(sub, "cat /tmp/docker-mailserver/rspamd/dkim/"):
			return []byte("v=DKIM1; k=rsa; p=NEWDKIMKEY\n"), nil, nil
		}
	}
	return nil, []byte("unexpected command"), errors.New("exit status 1")
}

func (r *mailOpsRunner) LookPath(file string) (string, error) { return "/usr/bin/" + file, nil }

func (r *mailOpsRunner) hasCall(prefix string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.calls {
		if strings.Contains(c, prefix) {
			return true
		}
	}
	return false
}

func TestMailboxQuotaAndQueueFlush(t *testing.T) {
	srv, c, _ := newFileTestServer(t)
	r := &mailOpsRunner{}
	srv.runner = r
	srv.mail.Runner = r
	if err := srv.store.CreateMailDomain("example.com"); err != nil {
		t.Fatal(err)
	}
	mb, err := srv.store.CreateMailbox(store.Mailbox{Email: "hello@example.com", Domain: "example.com", LocalPart: "hello", QuotaMB: 1024})
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(mb.ID, 10)

	// Set a quota.
	res := c.expect("PUT", "/api/email/mailboxes/"+id+"/quota", map[string]any{"quota_mb": 2048}, 200)
	if m(res["mailbox"])["quota_mb"].(float64) != 2048 {
		t.Errorf("quota response wrong: %v", res)
	}
	if !r.hasCall("setup quota set hello@example.com 2048M") {
		t.Errorf("mail server quota command not issued: %v", r.calls)
	}
	ov := c.expect("GET", "/api/email", nil, 200)
	for _, it := range arr(ov["mailboxes"]) {
		if m(it)["email"] == "hello@example.com" && m(it)["quota_mb"].(float64) != 2048 {
			t.Errorf("stored quota not updated: %v", it)
		}
	}
	// 0 removes the limit.
	c.expect("PUT", "/api/email/mailboxes/"+id+"/quota", map[string]any{"quota_mb": 0}, 200)
	if !r.hasCall("setup quota del hello@example.com") {
		t.Errorf("quota del command not issued")
	}
	c.expect("PUT", "/api/email/mailboxes/"+id+"/quota", map[string]any{"quota_mb": -1}, 400)
	c.expect("PUT", "/api/email/mailboxes/"+id+"/quota", map[string]any{"quota_mb": 99999999}, 400)
	c.expect("PUT", "/api/email/mailboxes/999999/quota", map[string]any{"quota_mb": 10}, 404)
	r.failQuota = true
	c.expect("PUT", "/api/email/mailboxes/"+id+"/quota", map[string]any{"quota_mb": 512}, 400)
	r.failQuota = false

	// Queue count in the overview + flush action.
	q := m(ov["queue"])
	if q["count"].(float64) != 0 {
		t.Errorf("empty queue count wrong: %v", q)
	}
	r.queue = "-Queue ID-  --Size-- ----Arrival Time---- -Sender/Recipient-------\nA1B2C3D4E5*     1234 Sat Dec 26 10:00:00 sender@example.com\nB2C3D4E5F6       999 Sat Dec 26 10:01:00 other@example.com\n"
	ov2 := c.expect("GET", "/api/email", nil, 200)
	if m(ov2["queue"])["count"].(float64) != 2 {
		t.Errorf("queue count = %v, want 2", ov2["queue"])
	}
	flush := c.expect("POST", "/api/email/queue/flush", map[string]any{}, 200)
	if flush["ok"] != true || !r.hasCall("postqueue -f") {
		t.Errorf("queue flush wrong: %v calls=%v", flush, r.calls)
	}
	act := c.expect("GET", "/api/activity?q=email.mailbox.quota", nil, 200)
	if len(arr(act["items"])) < 1 {
		t.Errorf("quota audit entries missing")
	}
	act2 := c.expect("GET", "/api/activity?q=email.queue", nil, 200)
	if len(arr(act2["items"])) < 1 {
		t.Errorf("queue audit entries missing")
	}
}

func TestMailDNSAutoPublishOnDomainAndDKIM(t *testing.T) {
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
			rec.ID = "rec" + strconv.Itoa(nextID)
			records[rec.ID] = rec
			raw, _ := json.Marshal(map[string]any{"success": true, "result": rec})
			_, _ = w.Write(raw)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	t.Setenv("LIBRECP_CLOUDFLARE_API_URL", mock.URL)
	t.Setenv("LIBRECP_PUBLIC_IPS", "203.0.113.30")
	srv, c, _ := newFileTestServer(t)
	r := &mailOpsRunner{}
	srv.runner = r
	srv.mail.Runner = r
	if err := srv.store.SetSetting("mail_hostname", "mail.forum.test"); err != nil {
		t.Fatal(err)
	}
	c.expect("PUT", "/api/cloudflare", map[string]any{"token": "cf-token"}, 200)

	// Adding a mail domain in a Cloudflare-hosted zone publishes MX/SPF/DMARC.
	add := c.expect("POST", "/api/email/domains", map[string]any{"domain": "example.com"}, 201)
	msg, _ := add["message"].(string)
	if !strings.Contains(msg, "Cloudflare") {
		t.Errorf("domain add message should mention Cloudflare publishing: %q", msg)
	}
	mu.Lock()
	types := map[string]int{}
	for _, rec := range records {
		types[rec.Type+":"+rec.Name]++
	}
	mu.Unlock()
	if types["MX:example.com"] != 1 || types["TXT:example.com"] != 1 || types["TXT:_dmarc.example.com"] != 1 {
		t.Errorf("auto-published records wrong: %v", types)
	}

	// Generating DKIM also publishes the DKIM TXT record.
	dk := c.expect("POST", "/api/email/domains/example.com/dkim", map[string]any{}, 200)
	if !strings.Contains(dk["message"].(string), "Cloudflare") {
		t.Errorf("dkim message should mention Cloudflare publishing: %v", dk["message"])
	}
	mu.Lock()
	var dkimRec *cfMockRecord
	for _, rec := range records {
		if rec.Name == "mail._domainkey.example.com" {
			rr := rec
			dkimRec = &rr
		}
	}
	mu.Unlock()
	if dkimRec == nil || !strings.Contains(dkimRec.Content, "NEWDKIMKEY") {
		t.Errorf("DKIM TXT not auto-published: %v", dkimRec)
	}
	act := c.expect("GET", "/api/activity?q=email.dns_auto", nil, 200)
	if len(arr(act["items"])) < 1 {
		t.Errorf("email.dns_auto audit entries missing")
	}
	_ = time.Now()
}
