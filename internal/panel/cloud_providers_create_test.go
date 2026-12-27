package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCloudProviderCreateDeleteAPI(t *testing.T) {
	var createBody map[string]any
	var deleted bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/servers":
			_, _ = w.Write([]byte(`{"servers":[]}`))
		case r.Method == "GET" && r.URL.Path == "/locations":
			_, _ = w.Write([]byte(`{"locations":[{"name":"fsn1","city":"Falkenstein","country":"DE"}]}`))
		case r.Method == "GET" && r.URL.Path == "/server_types":
			_, _ = w.Write([]byte(`{"server_types":[{"name":"cx33","cores":4,"memory":8,"disk":80}]}`))
		case r.Method == "GET" && r.URL.Path == "/images":
			_, _ = w.Write([]byte(`{"images":[{"id":100,"name":"ubuntu-24.04","description":"Ubuntu 24.04"}]}`))
		case r.Method == "GET" && r.URL.Path == "/ssh_keys":
			_, _ = w.Write([]byte(`{"ssh_keys":[{"id":7,"name":"mykey"}]}`))
		case r.Method == "POST" && r.URL.Path == "/servers":
			_ = json.NewDecoder(r.Body).Decode(&createBody)
			_, _ = w.Write([]byte(`{"server":{"id":555,"name":"new-1","status":"initializing","public_net":{"ipv4":{"ip":"203.0.113.50"},"ipv6":{}}}}`))
		case r.Method == "DELETE" && r.URL.Path == "/servers/555":
			deleted = true
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("VPSDECK_HETZNER_API_URL", srv.URL)
	_, c, _ := newFileTestServer(t)
	c.expect("PUT", "/api/cloud-providers/hetzner", map[string]any{"token": "tok"}, 200)
	opts := c.expect("GET", "/api/cloud-providers/hetzner/options", nil, 200)
	if len(arr(opts["regions"])) != 1 || len(arr(opts["sizes"])) != 1 || len(arr(opts["images"])) != 1 || len(arr(opts["ssh_keys"])) != 1 {
		t.Fatalf("options wrong: %v", opts)
	}
	if m(arr(opts["sizes"])[0])["id"] != "cx33" || m(arr(opts["ssh_keys"])[0])["id"] != "7" {
		t.Errorf("option ids wrong: %v", opts)
	}
	// Validation.
	c.expect("POST", "/api/cloud-providers/hetzner/servers", map[string]any{"name": "x"}, 400)
	c.expect("POST", "/api/cloud-providers/hetzner/servers", map[string]any{"name": "bad name", "region": "fsn1", "size": "cx33", "image": "100", "ssh_key": "7"}, 502)
	created := c.expect("POST", "/api/cloud-providers/hetzner/servers", map[string]any{"name": "new-1", "region": "fsn1", "size": "cx33", "image": "100", "ssh_key": "7"}, 201)
	if created["ok"] != true || m(created["server"])["name"] != "new-1" || m(created["server"])["public_ipv4"] != "203.0.113.50" {
		t.Errorf("create response wrong: %v", created)
	}
	if createBody["name"] != "new-1" || createBody["location"] != "fsn1" || createBody["server_type"] != "cx33" || createBody["image"].(float64) != 100 {
		t.Errorf("create body wrong: %v", createBody)
	}
	del := c.expect("DELETE", "/api/cloud-providers/hetzner/servers/555", nil, 200)
	if del["ok"] != true || !deleted {
		t.Errorf("delete wrong: %v deleted=%v", del, deleted)
	}
	c.expect("GET", "/api/cloud-providers/unknown/options", nil, 400)
	c.expect("DELETE", "/api/cloud-providers/vultr/servers/abc", nil, 400)
	c.expect("POST", "/api/cloud-providers/hetzner/servers", map[string]any{"name": "x", "region": "fsn1", "size": "cx33", "image": "100", "ssh_key": "7"}, 201) // mock returns same; ensures route reachable
	audit := c.expect("GET", "/api/activity?q=cloud.server_", nil, 200)
	if len(arr(audit["items"])) < 2 {
		t.Errorf("expected cloud.server_create/delete audit entries: %v", audit["items"])
	}
	// Ensure token never leaked in options response.
	rawJSON, _ := json.Marshal(opts)
	if strings.Contains(string(rawJSON), "tok") {
		t.Error("options response leaked token")
	}
}
