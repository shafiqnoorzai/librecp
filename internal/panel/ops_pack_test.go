package panel

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/store"
)

func TestMonitorsCRUDAndCheck(t *testing.T) {
	srv, c, _ := newAppTestServer(t)

	// Validation failures.
	c.expect("POST", "/api/monitors", map[string]any{"name": "", "kind": "http", "target": "https://example.com"}, 400)
	c.expect("POST", "/api/monitors", map[string]any{"name": "bad", "kind": "http", "target": "example.com"}, 400)
	c.expect("POST", "/api/monitors", map[string]any{"name": "bad", "kind": "tcp", "target": "example.com"}, 400)
	c.expect("POST", "/api/monitors", map[string]any{"name": "bad", "kind": "udp", "target": "1.2.3.4:53"}, 400)
	c.expect("POST", "/api/monitors", map[string]any{"name": "bad", "kind": "http", "target": "https://example.com", "interval_sec": 5}, 400)

	// A local HTTP target for the real check.
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer up.Close()

	created := c.expect("POST", "/api/monitors", map[string]any{
		"name": "shop", "kind": "http", "target": up.URL, "interval_sec": 30,
	}, 201)
	mon := m(created["monitor"])
	id := int64(mon["id"].(float64))
	if id == 0 || mon["name"] != "shop" {
		t.Fatalf("unexpected monitor: %v", mon)
	}

	// Check now against the test server → OK.
	res := c.expect("POST", "/api/monitors/"+itoa(id)+"/check", map[string]any{}, 200)
	st := m(res["state"])
	if st["ok"] != true || int(st["status_code"].(float64)) != 200 {
		t.Fatalf("check result not ok: %v", st)
	}

	// Detail returns daily rollup + checks.
	detail := c.expect("GET", "/api/monitors/"+itoa(id), nil, 200)
	if len(arr(detail["daily"])) != 1 || len(arr(detail["checks"])) != 1 {
		t.Fatalf("expected rollup + check: %v", detail)
	}

	// Update + list.
	upd := c.expect("PUT", "/api/monitors/"+itoa(id), map[string]any{
		"name": "shop-2", "kind": "http", "target": up.URL, "interval_sec": 60, "enabled": false,
	}, 200)
	if m(upd["monitor"])["name"] != "shop-2" {
		t.Fatalf("update failed: %v", upd)
	}
	list := c.expect("GET", "/api/monitors", nil, 200)
	if len(arr(list["items"])) != 1 {
		t.Fatalf("expected 1 monitor: %v", list)
	}

	// Failure path: closed port over TCP.
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	bad := c.expect("POST", "/api/monitors", map[string]any{"name": "down", "kind": "http", "target": closedURL, "interval_sec": 30}, 201)
	badID := int64(m(bad["monitor"])["id"].(float64))
	failRes := c.expect("POST", "/api/monitors/"+itoa(badID)+"/check", map[string]any{}, 200)
	if m(failRes["state"])["ok"] != false {
		t.Fatalf("expected failed check: %v", failRes)
	}

	// Threshold: two consecutive failures fire the down transition/alert state.
	// Age the last check so the periodic loop picks the monitor up again.
	if m2, err := srv.store.MonitorByID(badID); err == nil {
		m2.State.CheckedAt = time.Now().Unix() - 120
		_ = srv.store.SaveMonitorState(m2.State)
	}
	srv.runMonitorChecks(t.Context())
	alertState, err := srv.store.AlertState("monitor:" + itoa(badID))
	if err != nil {
		t.Fatal(err)
	}
	if !alertState.Active {
		t.Errorf("expected monitor alert state active after 2 failures")
	}

	c.expect("DELETE", "/api/monitors/"+itoa(id), nil, 200)
	c.expect("GET", "/api/monitors/"+itoa(id), nil, 404)
}

func TestStatusPagesAndPublicRender(t *testing.T) {
	_, c, _ := newAppTestServer(t)

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer up.Close()
	mon := m(c.expect("POST", "/api/monitors", map[string]any{"name": "api", "kind": "http", "target": up.URL, "interval_sec": 30}, 201)["monitor"])
	mid := int64(mon["id"].(float64))
	c.expect("POST", "/api/monitors/"+itoa(mid)+"/check", map[string]any{}, 200)

	page := m(c.expect("POST", "/api/status-pages", map[string]any{
		"slug": "my-status", "title": "Acme Status", "description": "Everything here", "visibility": "public",
	}, 201)["page"])
	pid := int64(page["id"].(float64))

	// Bad slug / bad items.
	c.expect("POST", "/api/status-pages", map[string]any{"slug": "Bad Slug!", "title": "x"}, 400)
	c.expect("PUT", "/api/status-pages/"+itoa(pid)+"/items", map[string]any{"items": []any{
		map[string]any{"kind": "monitor", "ref_id": 99999, "mode": "on"},
	}}, 400)

	saved := c.expect("PUT", "/api/status-pages/"+itoa(pid)+"/items", map[string]any{"items": []any{
		map[string]any{"kind": "monitor", "ref_id": mid, "name": "Public API", "mode": "on"},
	}}, 200)
	if len(arr(m(saved["page"])["items"])) != 1 {
		t.Fatalf("items not saved: %v", saved)
	}

	// Public JSON (no auth): 200 and operational.
	anon := newTestClient(t, strings.TrimSuffix(c.base, "/"))
	status, body, _ := anon.raw("GET", "/status/my-status.json", nil, "", nil)
	if status != 200 {
		t.Fatalf("public status json = %d: %s", status, body)
	}
	if !strings.Contains(string(body), `"state":"operational"`) || !strings.Contains(string(body), `"Public API"`) {
		t.Errorf("unexpected status json: %s", body)
	}
	// Public HTML page.
	status, body, _ = anon.raw("GET", "/status/my-status", nil, "", nil)
	if status != 200 || !strings.Contains(string(body), "Acme Status") || !strings.Contains(string(body), "Operational") {
		t.Fatalf("public status html = %d: %s", status, body)
	}
	// Badge.
	status, body, _ = anon.raw("GET", "/status/my-status/badge.svg", nil, "", nil)
	if status != 200 || !strings.Contains(string(body), "<svg") {
		t.Fatalf("badge = %d: %s", status, body)
	}
	// Unknown slug → 404.
	status, _, _ = anon.raw("GET", "/status/nope.json", nil, "", nil)
	if status != 404 {
		t.Errorf("unknown status page = %d, want 404", status)
	}

	// Private page hides from anonymous visitors but works for the signed-in client.
	c.expect("PUT", "/api/status-pages/"+itoa(pid), map[string]any{
		"slug": "my-status", "title": "Acme Status", "visibility": "private",
	}, 200)
	status, _, _ = anon.raw("GET", "/status/my-status.json", nil, "", nil)
	if status != 404 {
		t.Errorf("private status page visible anonymously: %d", status)
	}
	status, _, _ = c.raw("GET", "/status/my-status.json", nil, c.csrf, nil)
	if status != 200 {
		t.Errorf("private status page not visible to owner: %d", status)
	}

	// Incidents: create, update, appear on the page.
	inc := m(c.expect("POST", "/api/incidents", map[string]any{
		"title": "API slow", "impact": "degraded", "status": "investigating", "message": "Looking into it",
	}, 201)["incident"])
	iid := int64(inc["id"].(float64))
	c.expect("PUT", "/api/incidents/"+itoa(iid), map[string]any{"status": "resolved", "message": "Fixed"}, 200)
	list := c.expect("GET", "/api/incidents", nil, 200)
	if len(arr(list["items"])) != 1 {
		t.Fatalf("expected 1 incident: %v", list)
	}
	c.expect("DELETE", "/api/incidents/"+itoa(iid), nil, 200)
}

func TestLogArchiveMaskingAndQueries(t *testing.T) {
	if got := logLevelOf("level=error something broke"); got != "error" {
		t.Errorf("error level = %q", got)
	}
	if got := logLevelOf("WARN: disk almost full"); got != "warn" {
		t.Errorf("warn level = %q", got)
	}
	if got := logLevelOf("started fine"); got != "info" {
		t.Errorf("info level = %q", got)
	}
	masked := maskLogLine(`login failed password=hunter2 token: abc123 Authorization: Bearer xyz.abc`, "off")
	for _, secret := range []string{"hunter2", "abc123", "xyz.abc"} {
		if strings.Contains(masked, secret) {
			t.Errorf("secret %q not redacted: %s", secret, masked)
		}
	}
	if got := maskLogLine("client 203.0.113.7 connected", "partial"); !strings.Contains(got, "203.0.113.x") {
		t.Errorf("partial IP mask failed: %s", got)
	}
	if got := maskLogLine("client 203.0.113.7 connected", "hash"); !strings.Contains(got, "ip-") || strings.Contains(got, "203.0.113.7") {
		t.Errorf("hash IP mask failed: %s", got)
	}
	if ts, msg := parseDockerLine("2026-12-29T06:40:00.123456789Z hello world", 0); ts == 0 || msg != "hello world" {
		t.Errorf("docker line parse: %d %q", ts, msg)
	}
	if ts, msg := parseJournalLine("2026-12-29T06:40:00+0000 host unit[1]: hi there", 0); ts == 0 || msg != "host unit[1]: hi there" {
		t.Errorf("journal line parse: %d %q", ts, msg)
	}

	srv, c, _ := newAppTestServer(t)
	now := time.Now().Unix()
	err := srv.store.InsertLogEntries([]store.LogEntry{
		{Source: "docker:app", Level: "error", Message: "db connection refused", Ts: now - 10},
		{Source: "docker:app", Level: "info", Message: "started", Ts: now - 20},
		{Source: "caddy", Level: "warn", Message: "slow request", Ts: now - 30},
	})
	if err != nil {
		t.Fatal(err)
	}
	out := c.expect("GET", "/api/log-archive?q=refused", nil, 200)
	if int(out["total"].(float64)) != 1 || len(arr(out["items"])) != 1 {
		t.Fatalf("log search wrong: %v", out)
	}
	out = c.expect("GET", "/api/log-archive?level=warn", nil, 200)
	if int(out["total"].(float64)) != 1 {
		t.Fatalf("level filter wrong: %v", out)
	}
	out = c.expect("GET", "/api/log-archive?source=caddy", nil, 200)
	if int(out["total"].(float64)) != 1 {
		t.Fatalf("source filter wrong: %v", out)
	}

	// Unfiltered delete is refused.
	c.expect("POST", "/api/log-archive/delete", map[string]any{}, 400)
	del := c.expect("POST", "/api/log-archive/delete?level=error", map[string]any{}, 200)
	if int(del["deleted"].(float64)) != 1 {
		t.Fatalf("delete wrong: %v", del)
	}

	// Settings round-trip.
	c.expect("PUT", "/api/log-archive/settings", map[string]any{"enabled": false, "mask_ip": "hash"}, 200)
	got := c.expect("GET", "/api/log-archive/settings", nil, 200)
	if got["enabled"] != false || got["mask_ip"] != "hash" {
		t.Fatalf("settings wrong: %v", got)
	}
	c.expect("PUT", "/api/log-archive/settings", map[string]any{"enabled": true, "mask_ip": "bogus"}, 400)
}

func TestOSUpdatesParsingSettingsAndConfirm(t *testing.T) {
	out := "Listing...\ncurl/trixie-security 8.14.1-2 amd64 [upgradable from: 8.14.1-1]\nopenssl/trixie 3.5.1-1 amd64 [upgradable from: 3.5.0-1]\n"
	list := parseAptUpgradable(out)
	if len(list) != 2 || !list[0].Security || list[0].Package != "curl" || list[0].Installed != "8.14.1-1" || list[0].Candidate != "8.14.1-2" {
		t.Fatalf("apt parse wrong: %+v", list)
	}
	if list[1].Security {
		t.Errorf("openssl should not be security: %+v", list[1])
	}
	if svc := packageProtected("postgresql-16", []string{"postgresql.service"}); svc == "" {
		t.Errorf("postgresql-16 should be protected by postgresql.service")
	}
	if svc := packageProtected("curl", []string{"postgresql.service"}); svc != "" {
		t.Errorf("curl should not be protected: %q", svc)
	}

	srv, c, _ := newAppTestServer(t)
	// Settings round-trip.
	c.expect("PUT", "/api/os-updates/settings", map[string]any{"protected_services": "postgresql.service, docker.service"}, 200)
	got := c.expect("GET", "/api/os-updates/settings", nil, 200)
	if got["protected_services"] == nil || len(arr(got["protected_services"])) != 2 {
		t.Fatalf("protected services wrong: %v", got)
	}
	// Seed an update list, then check install requires confirmation.
	if err := srv.store.ReplaceOSUpdates([]store.OSUpdate{{Package: "curl", Installed: "1", Candidate: "2", Security: true}}, 123); err != nil {
		t.Fatal(err)
	}
	view := c.expect("GET", "/api/os-updates", nil, 200)
	if len(arr(view["items"])) != 1 {
		t.Fatalf("os updates view: %v", view)
	}
	c.expect("POST", "/api/os-updates/install", map[string]any{"packages": []string{"curl"}}, 400)
	c.expect("POST", "/api/os-updates/install", map[string]any{"packages": []string{"nope"}, "confirm": true}, 400)
	// Protected package needs force.
	if err := srv.store.ReplaceOSUpdates([]store.OSUpdate{{Package: "postgresql-16", Installed: "1", Candidate: "2"}}, 123); err != nil {
		t.Fatal(err)
	}
	c.expect("POST", "/api/os-updates/install", map[string]any{"packages": []string{"postgresql-16"}, "confirm": true}, 400)
	// Hold validation.
	c.expect("POST", "/api/os-updates/hold", map[string]any{"packages": []string{}, "hold": true}, 400)
	c.expect("POST", "/api/os-updates/hold", map[string]any{"packages": []string{"curl;rm"}, "hold": true}, 400)
}

func TestWorkflowsCRUDAndRun(t *testing.T) {
	if !scheduleDue(`{"interval":"daily","hour":3,"minute":0}`, 0, time.Date(2026, 12, 29, 4, 0, 0, 0, time.UTC).Unix()) {
		t.Errorf("daily schedule should be due after 03:00")
	}
	if scheduleDue(`{"interval":"daily","hour":3,"minute":0}`, time.Date(2026, 12, 29, 3, 1, 0, 0, time.UTC).Unix(), time.Date(2026, 12, 29, 4, 0, 0, 0, time.UTC).Unix()) {
		t.Errorf("daily schedule should not be due twice in a day")
	}

	called := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		w.WriteHeader(200)
	}))
	defer target.Close()

	_, c, _ := newAppTestServer(t)

	// Validation.
	c.expect("POST", "/api/workflows", map[string]any{"name": "", "trigger_type": "manual"}, 400)
	c.expect("POST", "/api/workflows", map[string]any{"name": "x", "trigger_type": "nope"}, 400)
	c.expect("POST", "/api/workflows", map[string]any{"name": "x", "steps": []any{map[string]any{"type": "rm_rf"}}}, 400)
	c.expect("POST", "/api/workflows", map[string]any{"name": "x", "trigger_type": "schedule", "trigger_config": map[string]any{"interval": "monthly"}}, 400)

	steps := []any{
		map[string]any{"type": "http_request", "url": target.URL + "/hook", "method": "POST", "body": `{"wf":"{{workflow}}"}`},
		map[string]any{"type": "if", "key": "trigger", "equals": "manual",
			"steps": []any{map[string]any{"type": "send_alert", "subject": "ran {{workflow}}", "message": "ok"}},
			"else":  []any{map[string]any{"type": "wait", "seconds": 1}},
		},
	}
	wf := m(c.expect("POST", "/api/workflows", map[string]any{
		"name": "ping hook", "trigger_type": "manual", "enabled": true, "steps": steps,
	}, 201)["workflow"])
	wid := int64(wf["id"].(float64))

	run := m(c.expect("POST", "/api/workflows/"+itoa(wid)+"/run", map[string]any{}, 200)["run"])
	if run["status"] != "success" {
		t.Fatalf("workflow run failed: %v", run)
	}
	if called != 1 {
		t.Errorf("http_request step called %d times, want 1", called)
	}
	logText, _ := run["log"].(string)
	if !strings.Contains(logText, "HTTP 200") || !strings.Contains(logText, "send_alert") {
		t.Errorf("unexpected run log: %s", logText)
	}
	runs := c.expect("GET", "/api/workflows/"+itoa(wid)+"/runs", nil, 200)
	if len(arr(runs["items"])) != 1 {
		t.Fatalf("expected 1 run: %v", runs)
	}
	if _, ok := c.expect("GET", "/api/workflow-runs/"+itoa(int64(run["id"].(float64))), nil, 200)["run"]; !ok {
		t.Errorf("workflow run detail missing")
	}

	// Webhook trigger: create with webhook type, then POST anonymously.
	wh := m(c.expect("POST", "/api/workflows", map[string]any{
		"name": "on hook", "trigger_type": "webhook", "enabled": true,
		"steps": []any{map[string]any{"type": "http_request", "url": target.URL + "/wh"}},
	}, 201)["workflow"])
	token, _ := wh["webhook_token"].(string)
	if token == "" {
		t.Fatalf("webhook workflow has no token: %v", wh)
	}
	anon := newTestClient(t, strings.TrimSuffix(c.base, "/"))
	status, body, _ := anon.raw("POST", "/api/workflow-hooks/"+token, map[string]any{"hello": "world"}, "", nil)
	if status != 200 || !strings.Contains(string(body), `"status":"success"`) {
		t.Fatalf("webhook run = %d: %s", status, body)
	}
	status, _, _ = anon.raw("POST", "/api/workflow-hooks/wrong-token", map[string]any{}, "", nil)
	if status != 404 {
		t.Errorf("bad webhook token = %d, want 404", status)
	}

	c.expect("DELETE", "/api/workflows/"+itoa(wid), nil, 200)
	c.expect("GET", "/api/workflows/"+itoa(wid)+"/runs", nil, 200)
}

func TestBackupRetentionAndDestinations(t *testing.T) {
	srv, c, _ := newAppTestServer(t)
	for i := 0; i < 4; i++ {
		if _, err := srv.store.CreateBackup(store.Backup{Kind: "panel", Filename: "panel-" + itoa(int64(i)) + ".tar.gz", Status: "ready"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := srv.store.CreateBackup(store.Backup{Kind: "site", Filename: "site-1.tar.gz", Status: "ready"}); err != nil {
		t.Fatal(err)
	}
	c.expect("PUT", "/api/backups/retention", map[string]any{"keep_count": -1}, 400)
	res := c.expect("PUT", "/api/backups/retention", map[string]any{"keep_count": 2}, 200)
	if int(res["pruned"].(float64)) != 2 {
		t.Fatalf("expected 2 pruned (panel 4→2, site untouched), got %v", res)
	}
	items, _ := srv.store.ListBackups()
	panel, site := 0, 0
	for _, b := range items {
		if b.Kind == "panel" {
			panel++
		} else if b.Kind == "site" {
			site++
		}
	}
	if panel != 2 || site != 1 {
		t.Fatalf("retention counts wrong: panel=%d site=%d", panel, site)
	}
	got := c.expect("GET", "/api/backups/retention", nil, 200)
	if int(got["keep_count"].(float64)) != 2 {
		t.Fatalf("retention get wrong: %v", got)
	}
	dest := c.expect("GET", "/api/backups/destinations", nil, 200)
	if len(arr(dest["items"])) < 1 {
		t.Fatalf("destinations wrong: %v", dest)
	}
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [24]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
