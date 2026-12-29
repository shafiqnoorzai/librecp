package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCloudProvidersAPI(t *testing.T) {
	var actionPath string
	var actionAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			actionPath, actionAuth = r.URL.Path, r.Header.Get("Authorization")
			_, _ = w.Write([]byte(`{"action":{}}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer good-token" {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":{"message":"unauthorized"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"servers":[{"id":123,"name":"prod-1","status":"running","public_net":{"ipv4":{"ip":"203.0.113.10"},"ipv6":{"ip":""}},"server_type":{"name":"cx33"},"location":{"name":"fsn1"}}]}`))
	}))
	defer srv.Close()
	t.Setenv("LIBRECP_HETZNER_API_URL", srv.URL)
	_, c, _ := newFileTestServer(t)
	// Initial list: providers present, none configured.
	list := c.expect("GET", "/api/cloud-providers", nil, 200)
	provs := arr(list["providers"])
	if len(provs) != 4 {
		t.Fatalf("expected 4 providers, got %v", provs)
	}
	ids := map[string]bool{}
	for _, p := range provs {
		ids[m(p)["id"].(string)] = true
		if m(p)["configured"] != false {
			t.Errorf("provider should start unconfigured: %v", p)
		}
	}
	for _, id := range []string{"hetzner", "digitalocean", "vultr", "linode"} {
		if !ids[id] {
			t.Errorf("missing provider %s", id)
		}
	}
	c.expect("PUT", "/api/cloud-providers/unknown", map[string]any{"token": "x"}, 400)
	c.expect("PUT", "/api/cloud-providers/hetzner", map[string]any{"token": ""}, 400)
	// Wrong token rejected with provider message.
	bad := c.expect("PUT", "/api/cloud-providers/hetzner", map[string]any{"token": "bad"}, 400)
	_ = bad
	// Good token verified and saved.
	conn := c.expect("PUT", "/api/cloud-providers/hetzner", map[string]any{"token": "good-token"}, 200)
	if conn["configured"] != true || len(arr(conn["servers"])) != 1 {
		t.Fatalf("connect response wrong: %v", conn)
	}
	if _, leaked := conn["token"]; leaked {
		t.Error("provider API leaked token")
	}
	// List returns server details parsed.
	list = c.expect("GET", "/api/cloud-providers", nil, 200)
	var hezt map[string]any
	for _, p := range arr(list["providers"]) {
		if m(p)["id"] == "hetzner" {
			hezt = m(p)
		}
	}
	if hezt == nil || hezt["configured"] != true || hezt["error"] != nil {
		t.Fatalf("hetzner provider view wrong: %v", hezt)
	}
	srvRow := m(arr(hezt["servers"])[0])
	if srvRow["name"] != "prod-1" || srvRow["public_ipv4"] != "203.0.113.10" || srvRow["status"] != "running" {
		t.Errorf("server parse wrong: %v", srvRow)
	}
	// Action.
	act := c.expect("POST", "/api/cloud-providers/hetzner/servers/123/action", map[string]any{"action": "reboot"}, 200)
	if act["ok"] != true || actionPath != "/servers/123/actions/reboot" || actionAuth != "Bearer good-token" {
		t.Errorf("action wrong: resp=%v path=%q auth=%q", act, actionPath, actionAuth)
	}
	c.expect("POST", "/api/cloud-providers/hetzner/servers/123/action", map[string]any{"action": "destroy"}, 400)
	c.expect("POST", "/api/cloud-providers/hetzner/servers/../action", map[string]any{"action": "reboot"}, 404)
	c.expect("POST", "/api/cloud-providers/unknown/servers/123/action", map[string]any{"action": "reboot"}, 400)
	// Disconnect.
	disc := c.expect("PUT", "/api/cloud-providers/hetzner", map[string]any{"clear_token": true}, 200)
	if disc["configured"] != false {
		t.Errorf("disconnect failed: %v", disc)
	}
	c.expect("POST", "/api/cloud-providers/hetzner/servers/123/action", map[string]any{"action": "start"}, 400)
	// Audit.
	audit := c.expect("GET", "/api/activity?q=cloud.", nil, 200)
	if len(arr(audit["items"])) < 3 {
		t.Errorf("expected cloud audit entries, got %v", audit["items"])
	}
	// Server token never appears in API output.
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "good-token") {
		t.Error("API output leaked provider token")
	}
}
