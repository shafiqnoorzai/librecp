package panel

import "testing"

func TestServerPowerEndpoints(t *testing.T) {
	_, admin, _ := newFileTestServer(t)
	// Panel restart.
	admin.expect("POST", "/api/server/restart-panel", map[string]any{}, 400)
	admin.expect("POST", "/api/server/restart-panel", map[string]any{"confirm": false}, 400)
	res := admin.expect("POST", "/api/server/restart-panel", map[string]any{"confirm": true}, 200)
	if res["ok"] != true || res["restarting"] != false || res["dry_run"] != true {
		t.Errorf("dry-run restart-panel response wrong: %v", res)
	}
	// Server reboot requires typed confirmation string.
	admin.expect("POST", "/api/server/reboot", map[string]any{}, 400)
	admin.expect("POST", "/api/server/reboot", map[string]any{"confirm": true}, 400)
	admin.expect("POST", "/api/server/reboot", map[string]any{"confirm": "nope"}, 400)
	rres := admin.expect("POST", "/api/server/reboot", map[string]any{"confirm": "REBOOT"}, 200)
	if rres["ok"] != true || rres["restarting"] != false || rres["dry_run"] != true {
		t.Errorf("dry-run server reboot response wrong: %v", rres)
	}
	// Non-admin users are refused.
	admin.expect("POST", "/api/users", map[string]any{"name": "Ops", "username": "powerop", "email": "powerop@example.com", "password": "LibreCP-Operator-2026!", "role": "operator"}, 201)
	op := loginClient(t, admin.base, "powerop", "LibreCP-Operator-2026!")
	op.expect("POST", "/api/server/restart-panel", map[string]any{"confirm": true}, 403)
	op.expect("POST", "/api/server/reboot", map[string]any{"confirm": "REBOOT"}, 403)
	// Audit entries recorded.
	act := admin.expect("GET", "/api/activity?q=server.", nil, 200)
	if len(arr(act["items"])) < 2 {
		t.Errorf("expected server power audit entries: %v", act["items"])
	}
}
