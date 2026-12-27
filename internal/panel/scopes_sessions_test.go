package panel

import (
	"encoding/json"
	"strings"
	"testing"
)

func tokenCall(c *testClient, method, path, token string, body any) (int, map[string]any) {
	status, data, _ := c.raw(method, path, body, "", map[string]string{"Authorization": "Bearer " + token})
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return status, out
}

func loginClient(t *testing.T, base, username, password string) *testClient {
	t.Helper()
	cl := newTestClient(t, base)
	res := cl.expect("POST", "/api/auth/login", map[string]any{"username": username, "password": password}, 200)
	cl.csrf, _ = res["csrf"].(string)
	return cl
}

func TestScopedAPITokens(t *testing.T) {
	_, admin, _ := newFileTestServer(t)
	mk := func(name string, scopes []string) string {
		res := admin.expect("POST", "/api/tokens", map[string]any{"name": name, "expires_days": 30, "scopes": scopes}, 201)
		item := m(res["item"])
		gotScopes, _ := item["scopes"].([]any)
		if len(gotScopes) != len(scopes) {
			t.Errorf("token scopes not returned: %v", item)
		}
		return res["token"].(string)
	}
	// Invalid scope combinations rejected.
	admin.expect("POST", "/api/tokens", map[string]any{"name": "bad", "scopes": []string{}}, 400)
	admin.expect("POST", "/api/tokens", map[string]any{"name": "bad", "scopes": []string{"root"}}, 400)
	admin.expect("POST", "/api/tokens", map[string]any{"name": "bad", "scopes": []string{"read", "nope"}}, 400)

	ro := mk("read-only", []string{"read"})
	if st, _ := tokenCall(admin, "GET", "/api/backups", ro, nil); st != 200 {
		t.Errorf("read token GET backups = %d", st)
	}
	if st, _ := tokenCall(admin, "GET", "/api/users", ro, nil); st != 200 {
		t.Errorf("read token GET users = %d", st)
	}
	if st, out := tokenCall(admin, "POST", "/api/backups", ro, map[string]any{"kind": "panel"}); st != 403 {
		t.Errorf("read token POST backups = %d %v, want 403", st, out)
	}
	if st, _ := tokenCall(admin, "POST", "/api/tokens", ro, map[string]any{"name": "x", "scopes": []string{"read"}}); st != 403 {
		t.Errorf("read token POST tokens = %d, want 403", st)
	}
	if st, _ := tokenCall(admin, "GET", "/api/auth/me", ro, nil); st != 200 {
		t.Errorf("read token /me = %d", st)
	}
	// Sites scope.
	sitesTok := mk("sites", []string{"sites"})
	if st, _ := tokenCall(admin, "GET", "/api/files/roots", sitesTok, nil); st != 200 {
		t.Errorf("sites token GET files = %d", st)
	}
	if st, out := tokenCall(admin, "POST", "/api/files/mkdir", sitesTok, map[string]any{"root": "base", "path": "scope-test"}); st >= 300 {
		t.Errorf("sites token mkdir = %d %v", st, out)
	}
	if st, _ := tokenCall(admin, "GET", "/api/backups", sitesTok, nil); st != 403 {
		t.Errorf("sites token GET backups = %d, want 403", st)
	}
	if st, _ := tokenCall(admin, "GET", "/api/cloud-providers", sitesTok, nil); st != 403 {
		t.Errorf("sites token GET cloud = %d, want 403", st)
	}
	// Backups scope.
	backupsTok := mk("backups", []string{"backups"})
	if st, _ := tokenCall(admin, "GET", "/api/backups", backupsTok, nil); st != 200 {
		t.Errorf("backups token GET = %d", st)
	}
	if st, out := tokenCall(admin, "POST", "/api/backups", backupsTok, map[string]any{"kind": "panel"}); st != 201 {
		t.Errorf("backups token create = %d %v", st, out)
	}
	if st, _ := tokenCall(admin, "GET", "/api/files/roots", backupsTok, nil); st != 403 {
		t.Errorf("backups token GET files = %d, want 403", st)
	}
	// Cloud scope.
	cloudTok := mk("cloud", []string{"cloud"})
	if st, _ := tokenCall(admin, "GET", "/api/cloudflare", cloudTok, nil); st != 200 {
		t.Errorf("cloud token GET cloudflare = %d", st)
	}
	if st, _ := tokenCall(admin, "GET", "/api/cloud-providers", cloudTok, nil); st != 200 {
		t.Errorf("cloud token GET providers = %d", st)
	}
	if st, _ := tokenCall(admin, "GET", "/api/backups", cloudTok, nil); st != 403 {
		t.Errorf("cloud token GET backups = %d, want 403", st)
	}
	// List exposes scopes, not hash/token.
	list := admin.expect("GET", "/api/tokens", nil, 200)
	if len(arr(list["items"])) != 4 {
		t.Fatalf("expected 4 tokens: %v", list)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "token_hash") || strings.Contains(string(raw), ro) {
		t.Error("token list leaked secret/hash")
	}
}

func TestActiveSessionsListAndRevoke(t *testing.T) {
	_, admin, _ := newFileTestServer(t)
	second := loginClient(t, admin.base, "filetest", "VPSDeck-File-Test-2026!")
	// Admin sees both sessions; current marked; IDs are 16-char prefixes and no hash exposed.
	list := admin.expect("GET", "/api/sessions", nil, 200)
	items := arr(list["items"])
	if len(items) < 2 || list["can_view_all"] != true {
		t.Fatalf("expected >=2 sessions for admin: %v", list)
	}
	curCount := 0
	var currentID, otherID string
	for _, it := range items {
		s := m(it)
		id, _ := s["id"].(string)
		if len(id) != 16 {
			t.Errorf("session id should be 16 chars: %v", s)
		}
		if _, leaked := s["hash"]; leaked {
			t.Error("session list leaked hash")
		}
		if s["current"] == true {
			curCount++
			currentID = id
		} else if otherID == "" {
			otherID = id
		}
	}
	if curCount != 1 || otherID == "" {
		t.Fatalf("current/other session detection wrong: %v", items)
	}
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), `"token_hash"`) {
		t.Error("session list exposed token_hash")
	}
	// Revoke current session via API is refused.
	admin.expect("DELETE", "/api/sessions/"+currentID, nil, 400)
	// Revoke the second session.
	rev := admin.expect("DELETE", "/api/sessions/"+otherID, nil, 200)
	if rev["ok"] != true {
		t.Errorf("revoke response wrong: %v", rev)
	}
	second.expect("GET", "/api/auth/me", nil, 401)
	// Invalid id.
	admin.expect("DELETE", "/api/sessions/not-a-session-id", nil, 400)
	// Sign out other sessions.
	third := loginClient(t, admin.base, "filetest", "VPSDeck-File-Test-2026!")
	admin.expect("POST", "/api/sessions/revoke-others", map[string]any{}, 200)
	third.expect("GET", "/api/auth/me", nil, 401)
	admin.expect("GET", "/api/auth/me", nil, 200)

	// Non-admin users only see their own sessions and cannot revoke others.
	viewer := admin.expect("POST", "/api/users", map[string]any{"name": "Viewer", "username": "sessview", "email": "sessview@example.com", "password": "VPSDeck-Viewer-2026!", "role": "viewer"}, 201)
	_ = viewer
	view := loginClient(t, admin.base, "sessview", "VPSDeck-Viewer-2026!")
	vlist := view.expect("GET", "/api/sessions", nil, 200)
	vitems := arr(vlist["items"])
	if len(vitems) != 1 || vlist["can_view_all"] != false || m(vitems[0])["current"] != true {
		t.Errorf("viewer session list wrong: %v", vlist)
	}
	// Viewer cannot revoke the admin's current session (filtered to own user -> 404).
	view.expect("DELETE", "/api/sessions/"+currentID, nil, 404)
	// Viewer can revoke all own other sessions (self-service) and admin can revoke viewer sessions.
	view.expect("POST", "/api/sessions/revoke-others", map[string]any{}, 200)
	// Audit entries for revocations.
	act := admin.expect("GET", "/api/activity?q=session.", nil, 200)
	if len(arr(act["items"])) < 2 {
		t.Errorf("expected session audit entries: %v", act["items"])
	}
}
