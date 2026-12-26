package panel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/shafiqnoorzai/vpsdeck/internal/store"
)

type fakeGitRunner struct {
	calls []string
}

func (f *fakeGitRunner) Run(ctx context.Context, stdin string, env []string, name string, args ...string) ([]byte, []byte, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	if name == "git" && strings.Contains(strings.Join(args, " "), "rev-parse") {
		return []byte("abc1234\n"), nil, nil
	}
	return nil, nil, nil
}
func (f *fakeGitRunner) LookPath(file string) (string, error) {
	if file == "git" {
		return "/usr/bin/git", nil
	}
	return "", errors.New("not found")
}

func TestGitDeployAPI(t *testing.T) {
	srv, c, cfg := newFileTestServer(t)
	fr := &fakeGitRunner{}
	srv.runner = fr
	root := filepath.Join(cfg.WebRoot, "git.example.com")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	site, err := srv.store.CreateSite(store.Site{Name: "Git Site", Domain: "git.example.com", Type: "static", RootPath: root, TLSMode: "auto", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(site.ID, 10)
	c.expect("PUT", "/api/sites/"+id+"/git", map[string]any{"repo_url": "javascript:alert(1)", "branch": "main"}, 400)
	c.expect("PUT", "/api/sites/"+id+"/git", map[string]any{"repo_url": "https://github.com/example/repo.git", "branch": "../bad"}, 400)
	cfgRes := c.expect("PUT", "/api/sites/"+id+"/git", map[string]any{"repo_url": "https://github.com/example/repo.git", "branch": "main"}, 200)
	if cfgRes["ok"] != true {
		t.Fatalf("config save failed: %v", cfgRes)
	}
	dep := c.expect("POST", "/api/sites/"+id+"/git/deploy", map[string]any{}, 200)
	if dep["commit"] != "abc1234" {
		t.Errorf("deploy response wrong: %v", dep)
	}
	joined := strings.Join(fr.calls, "\n")
	if !strings.Contains(joined, "git -C "+root+" clone --depth 1 --branch main -- https://github.com/example/repo.git .") {
		t.Errorf("clone command not issued:\n%s", joined)
	}
	// Existing repo path: fetch + reset, data/files preserved.
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	fr.calls = nil
	c.expect("POST", "/api/sites/"+id+"/git/deploy", map[string]any{}, 200)
	joined = strings.Join(fr.calls, "\n")
	if !strings.Contains(joined, "fetch --depth 1 origin main") || !strings.Contains(joined, "reset --hard FETCH_HEAD") {
		t.Errorf("existing repo deploy commands wrong:\n%s", joined)
	}
	got := c.expect("GET", "/api/sites/"+id+"/git", nil, 200)
	if got["has_git"] != true || m(got["deploy"])["last_commit"] != "abc1234" || m(got["deploy"])["last_status"] != "success" {
		t.Errorf("deploy state wrong: %v", got)
	}
	// Non-empty root without .git refuses first deploy.
	root2 := filepath.Join(cfg.WebRoot, "git2.example.com")
	if err := os.MkdirAll(root2, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root2, "index.html"), []byte("x"), 0o644)
	site2, _ := srv.store.CreateSite(store.Site{Name: "Git Two", Domain: "git2.example.com", Type: "static", RootPath: root2, TLSMode: "auto", Status: "active"})
	id2 := strconv.FormatInt(site2.ID, 10)
	c.expect("PUT", "/api/sites/"+id2+"/git", map[string]any{"repo_url": "git@github.com:example/repo.git", "branch": "main"}, 200)
	c.expect("POST", "/api/sites/"+id2+"/git/deploy", map[string]any{}, 400)
	// Proxy site and invalid ID.
	proxy, _ := srv.store.CreateSite(store.Site{Name: "Proxy", Domain: "p.example.com", Type: "proxy", Upstream: "127.0.0.1:1", TLSMode: "auto", Status: "active"})
	c.expect("GET", "/api/sites/"+strconv.FormatInt(proxy.ID, 10)+"/git", nil, 400)
	c.expect("GET", "/api/sites/99999/git", nil, 404)
	act := c.expect("GET", "/api/activity?q=site.git", nil, 200)
	if len(arr(act["items"])) < 2 {
		t.Errorf("expected git audit entries: %v", act["items"])
	}
}

func TestRemoteServersAPI(t *testing.T) {
	_, c, _ := newFileTestServer(t)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/health":
			_, _ = w.Write([]byte(`{"status":"ok","version":"9.9.9"}`))
		case "/api/dashboard":
			if r.Header.Get("Authorization") != "Bearer remote-tok" {
				http.Error(w, `{"error":"unauthorized"}`, 401)
				return
			}
			_, _ = w.Write([]byte(`{"host":{"hostname":"edge-1","cpu_cores":4,"load1":0.4,"uptime":12345},"metrics":{"cpu":12.5,"memory":40.2,"disk":55.5},"usage":{"memory_percent":41.0,"swap_percent":2.0,"disk_percent":56.0,"load1":0.42}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()
	c.expect("POST", "/api/remote-servers", map[string]any{"name": "Bad", "url": "ftp://x"}, 400)
	created := c.expect("POST", "/api/remote-servers", map[string]any{"name": "Edge 1", "url": remote.URL, "token": "remote-tok"}, 201)
	if created["last_status"] != "online" || created["last_version"] != "9.9.9" || created["has_token"] != true {
		t.Fatalf("remote create/check wrong: %v", created)
	}
	if _, leaked := created["token"]; leaked {
		t.Error("remote server API leaked token")
	}
	var metrics map[string]any
	if err := json.Unmarshal([]byte(created["last_metrics"].(string)), &metrics); err != nil || metrics["hostname"] != "edge-1" || metrics["cpu"].(float64) != 12.5 {
		t.Errorf("remote metrics wrong: %v %v", metrics, err)
	}
	list := c.expect("GET", "/api/remote-servers", nil, 200)
	if len(arr(list["items"])) != 1 || m(list["local"])["version"] == "" {
		t.Errorf("remote list wrong: %v", list)
	}
	// Degraded when token is wrong; still online health.
	dec := c.expect("POST", "/api/remote-servers", map[string]any{"name": "Edge 2", "url": remote.URL, "token": "wrong"}, 201)
	if dec["last_status"] != "degraded" {
		t.Errorf("wrong token should be degraded: %v", dec)
	}
	id := strconv.FormatInt(int64(created["id"].(float64)), 10)
	upd := c.expect("PUT", "/api/remote-servers/"+id, map[string]any{"name": "Edge One", "url": remote.URL}, 200)
	if upd["name"] != "Edge One" || upd["has_token"] != true {
		t.Errorf("update should keep token: %v", upd)
	}
	check := c.expect("POST", "/api/remote-servers/"+id+"/check", map[string]any{}, 200)
	if check["last_status"] != "online" {
		t.Errorf("recheck failed: %v", check)
	}
	all := c.expect("POST", "/api/remote-servers/check-all", map[string]any{}, 200)
	if len(arr(all["items"])) != 2 {
		t.Errorf("check-all wrong: %v", all)
	}
	c.expect("DELETE", "/api/remote-servers/"+id, nil, 200)
	c.expect("DELETE", "/api/remote-servers/"+id, nil, 404)
}

func TestDeliverabilityHelpers(t *testing.T) {
	if findSPF([]string{"google-site-verification=x", "v=spf1 mx ~all"}) != "v=spf1 mx ~all" || findSPF([]string{"v=spf1 -all"}) == "" {
		t.Error("SPF detection wrong")
	}
	if rec, p := findDMARC([]string{"v=DMARC1; p=quarantine; rua=mailto:x@example.com"}); rec == "" || p != "quarantine" {
		t.Errorf("DMARC parse failed: %q %q", rec, p)
	}
	if findDKIM([]string{"v=DKIM1; k=rsa; p=abc"}) == "" || findDKIM([]string{"nothing"}) != "" {
		t.Error("DKIM detection wrong")
	}
	if parseQueueCount("Mail queue is empty\n") != 0 {
		t.Error("empty queue parse wrong")
	}
	out := "-Queue ID-  --Size-- ----Arrival Time---- -Sender/Recipient-------\nA1B2C3D4E5*     1234 Sat Dec 26 10:00:00 sender@example.com\nB2C3D4E5F6       999 Sat Dec 26 10:01:00 other@example.com\n"
	if n := parseQueueCount(out); n != 2 {
		t.Errorf("queue count = %d, want 2", n)
	}
	// Handler works with no mail domains configured.
	_, c, _ := newFileTestServer(t)
	res := c.expect("GET", "/api/mail/deliverability", nil, 200)
	if _, ok := res["domains"]; !ok {
		t.Errorf("deliverability response missing domains: %v", res)
	}
}
