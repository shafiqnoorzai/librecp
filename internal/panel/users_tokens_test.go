package panel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestUsersRolesAndAPITokens(t *testing.T) {
	_, admin, _ := newFileTestServer(t)
	// Admin user list.
	list := admin.expect("GET", "/api/users", nil, 200)
	if len(arr(list["items"])) != 1 {
		t.Fatalf("expected one initial user: %v", list)
	}
	// Validation.
	admin.expect("POST", "/api/users", map[string]any{"name": "X", "username": "x", "email": "bad", "password": "LibreCP-Operator-2026!", "role": "operator"}, 400)
	admin.expect("POST", "/api/users", map[string]any{"name": "X Y", "username": "xy", "email": "x@example.com", "password": "LibreCP-Operator-2026!", "role": "root"}, 400)
	admin.expect("POST", "/api/users", map[string]any{"name": "X Y", "username": "xuser", "email": "x@example.com", "password": "short", "role": "viewer"}, 400)
	// Create operator and viewer.
	op := admin.expect("POST", "/api/users", map[string]any{"name": "Ops Person", "username": "opuser", "email": "op@example.com", "password": "LibreCP-Operator-2026!", "role": "operator"}, 201)
	viewer := admin.expect("POST", "/api/users", map[string]any{"name": "View Person", "username": "viewuser", "email": "view@example.com", "password": "LibreCP-Viewer-2026!", "role": "viewer"}, 201)
	admin.expect("POST", "/api/users", map[string]any{"name": "Dup", "username": "opuser", "email": "dup@example.com", "password": "LibreCP-Operator-2026!", "role": "operator"}, 409)
	opID, viewerID := int(op["id"].(float64)), int(viewer["id"].(float64))

	// Operator session.
	opClient := newTestClient(t, admin.base)
	login := opClient.expect("POST", "/api/auth/login", map[string]any{"username": "opuser", "password": "LibreCP-Operator-2026!"}, 200)
	opClient.csrf, _ = login["csrf"].(string)
	opClient.expect("GET", "/api/settings", nil, 200)
	opClient.expect("GET", "/api/security", nil, 200)
	opClient.expect("GET", "/api/users", nil, 403)
	opClient.expect("PUT", "/api/users/"+itoaTest(viewerID), map[string]any{"role": "operator"}, 403)
	opClient.expect("POST", "/api/security/firewall/disable", map[string]any{}, 403)
	// Operator can manage their own API tokens and use them without CSRF.
	opToken := opClient.expect("POST", "/api/tokens", map[string]any{"name": "ops-ci", "expires_days": 30, "scopes": []string{"backups"}}, 201)
	opRaw, _ := opToken["token"].(string)
	if !strings.HasPrefix(opRaw, "vpsd_") || len(opRaw) < 40 {
		t.Fatalf("unexpected token format: %q", opRaw)
	}
	// Token list never exposes the secret/hash.
	tl := opClient.expect("GET", "/api/tokens", nil, 200)
	if len(arr(tl["items"])) != 1 || m(arr(tl["items"])[0])["name"] != "ops-ci" {
		t.Errorf("token list wrong: %v", tl)
	}
	if _, leaked := m(arr(tl["items"])[0])["token"]; leaked {
		t.Error("token list leaked token")
	}
	if _, leaked := m(arr(tl["items"])[0])["token_hash"]; leaked {
		t.Error("token list leaked token_hash")
	}
	// Use operator bearer token on a mutating endpoint without CSRF.
	status, raw, _ := opClient.raw("POST", "/api/backups", map[string]any{"kind": "panel"}, "", map[string]string{"Authorization": "Bearer " + opRaw})
	if status != 201 {
		t.Errorf("operator token backup create = %d %s", status, raw)
	}
	status, body := tokenGet(t, admin.base, opRaw, "/api/auth/me")
	if status != 200 || !strings.Contains(string(body), `"role":"operator"`) {
		t.Errorf("operator token me = %d %s", status, body)
	}

	// Viewer session and viewer token (read-only).
	viewClient := newTestClient(t, admin.base)
	vlogin := viewClient.expect("POST", "/api/auth/login", map[string]any{"username": "viewuser", "password": "LibreCP-Viewer-2026!"}, 200)
	viewClient.csrf, _ = vlogin["csrf"].(string)
	viewClient.expect("GET", "/api/files/roots", nil, 200)
	viewClient.expect("POST", "/api/files/mkdir", map[string]any{"root": "base", "path": "nope"}, 403)
	viewClient.expect("GET", "/api/users", nil, 403)
	vToken := viewClient.expect("POST", "/api/tokens", map[string]any{"name": "view-token", "scopes": []string{"read", "sites"}}, 201)
	vRaw := vToken["token"].(string)
	status, raw, _ = viewClient.raw("POST", "/api/files/mkdir", map[string]any{"root": "base", "path": "nope"}, "", map[string]string{"Authorization": "Bearer " + vRaw})
	if status != 403 {
		t.Errorf("viewer token mutation = %d %s, want 403", status, raw)
	}
	status, body = tokenGet(t, admin.base, vRaw, "/api/files/roots")
	if status != 200 {
		t.Errorf("viewer token read = %d %s", status, body)
	}

	// Invalid token rejected.
	status, _ = tokenGet(t, admin.base, "vpsd_deadbeef", "/api/auth/me")
	if status != 401 {
		t.Errorf("invalid token status = %d, want 401", status)
	}

	// Admin token works without CSRF; revocation takes effect immediately.
	tokRes := admin.expect("POST", "/api/tokens", map[string]any{"name": "admin-ci", "expires_days": 90, "scopes": []string{"read", "backups"}}, 201)
	adminRaw := tokRes["token"].(string)
	tokID := int(m(tokRes["item"])["id"].(float64))
	status, raw, _ = admin.raw("POST", "/api/backups", map[string]any{"kind": "panel"}, "", map[string]string{"Authorization": "Bearer " + adminRaw})
	if status != 201 {
		t.Errorf("admin token backup create = %d %s", status, raw)
	}
	admin.expect("DELETE", "/api/tokens/"+itoaTest(tokID), nil, 200)
	status, _ = tokenGet(t, admin.base, adminRaw, "/api/auth/me")
	if status != 401 {
		t.Errorf("revoked token status = %d, want 401", status)
	}

	// Role management safeguards.
	admin.expect("PUT", "/api/users/1", map[string]any{"role": "viewer"}, 400) // self
	admin.expect("PUT", "/api/users/"+itoaTest(opID), map[string]any{"role": "viewer"}, 200)
	admin.expect("PUT", "/api/users/"+itoaTest(opID), map[string]any{"role": "wizard"}, 400)
	// Demoted operator's existing session loses write access immediately.
	opClient.expect("POST", "/api/backups", map[string]any{"kind": "panel"}, 403)
	admin.expect("DELETE", "/api/users/1", nil, 400) // self delete
	admin.expect("DELETE", "/api/users/"+itoaTest(viewerID), nil, 200)
	viewClient.expect("GET", "/api/auth/me", nil, 401) // sessions revoked on delete

	// Audit trail.
	act := admin.expect("GET", "/api/activity?q=user.", nil, 200)
	if len(arr(act["items"])) < 3 {
		t.Errorf("expected user audit entries, got %v", act["items"])
	}
	tact := admin.expect("GET", "/api/activity?q=token.", nil, 200)
	if len(arr(tact["items"])) < 2 {
		t.Errorf("expected token audit entries, got %v", tact["items"])
	}
}

func tokenGet(t *testing.T, base, token, path string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest("GET", base+path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp.StatusCode, buf.Bytes()
}

var _ = json.Marshal
