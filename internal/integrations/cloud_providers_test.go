package integrations

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCloudProvidersListAndActions(t *testing.T) {
	tests := []struct {
		provider, env, listBody, wantName, wantIP, actionPath string
	}{
		{"hetzner", "VPSDECK_HETZNER_API_URL", `{"servers":[{"id":101,"name":"cx33-edge","status":"running","created":"2026-11-27T10:00:00Z","public_net":{"ipv4":{"ip":"91.107.129.160"},"ipv6":{"ip":"2a01:4f8::1"}},"private_net":[{"ip":"10.0.0.2"}],"server_type":{"name":"cx33"},"location":{"name":"fsn1"}}]}`, "cx33-edge", "91.107.129.160", "/servers/101/actions/poweroff"},
		{"digitalocean", "VPSDECK_DIGITALOCEAN_API_URL", `{"servers":[{"id":202,"name":"do-web","status":"active","created_at":"2026-11-27T10:00:00Z","region":{"slug":"fra1"},"size":{"slug":"s-2vcpu-4gb","price_monthly":24},"networks":{"v4":[{"ip":"203.0.113.5","type":"public"},{"ip":"10.1.0.5","type":"private"}],"v6":[{"ip":"2001:db8::5","type":"public"}]}}]}`, "do-web", "203.0.113.5", "/servers/202/actions"},
		{"vultr", "VPSDECK_VULTR_API_URL", `{"instances":[{"id":"abc-123","label":"vultr-box","status":"running","main_ip":"198.51.100.8","v6_main_ip":"2001:db8::8","region":"ams","plan":"vc2-2c-4gb","date_created":"2026-11-27T10:00:00Z"}]}`, "vultr-box", "198.51.100.8", "/instances/abc-123/halt"},
		{"linode", "VPSDECK_LINODE_API_URL", `{"data":[{"id":404,"label":"linode-1","status":"running","ipv4":["192.0.2.44","192.168.1.5"],"ipv6":"2001:db8::44","region":"eu-central","type":"g6-standard-2","created":"2026-11-27T10:00:00Z"}]}`, "linode-1", "192.0.2.44", "/linode/instances/404/reboot"},
	}
	for _, tc := range tests {
		t.Run(tc.provider, func(t *testing.T) {
			var actionMethod, actionPath string
			var actionBody map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Header.Get("Authorization") != "Bearer secret-token" {
					w.WriteHeader(401)
					_, _ = w.Write([]byte(`{"message":"invalid token","error":{"message":"invalid token"}}`))
					return
				}
				if r.Method == http.MethodPost {
					actionMethod, actionPath = r.Method, r.URL.Path
					_ = json.NewDecoder(r.Body).Decode(&actionBody)
					_, _ = w.Write([]byte(`{"ok":true}`))
					return
				}
				_, _ = w.Write([]byte(tc.listBody))
			}))
			defer srv.Close()
			t.Setenv(tc.env, srv.URL)
			api := NewCloudAPI(tc.provider, "secret-token")
			servers, err := api.ListServers(context.Background())
			if err != nil || len(servers) != 1 {
				t.Fatalf("ListServers = %+v, %v", servers, err)
			}
			s := servers[0]
			if s.Name != tc.wantName || s.PublicIPv4 != tc.wantIP || s.Status == "" || s.Region == "" || s.Type == "" {
				t.Errorf("parsed server wrong: %+v", s)
			}
			action := map[string]string{"hetzner": "stop", "digitalocean": "stop", "vultr": "stop", "linode": "reboot"}[tc.provider]
			if err := api.CloudServerAction(context.Background(), s.ID, action); err != nil {
				t.Fatalf("CloudServerAction: %v", err)
			}
			if actionMethod != "POST" || actionPath != tc.actionPath {
				t.Errorf("action request = %s %s, want POST %s", actionMethod, actionPath, tc.actionPath)
			}
			if tc.provider == "digitalocean" && actionBody["type"] != "power_off" {
				t.Errorf("DO action body = %v", actionBody)
			}
			// Bad token error message.
			bad := NewCloudAPI(tc.provider, "wrong")
			if _, err := bad.ListServers(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid token") {
				t.Errorf("bad token error = %v", err)
			}
			if err := api.CloudServerAction(context.Background(), s.ID, "deploy"); err == nil {
				t.Error("unknown action should fail")
			}
			if err := api.CloudServerAction(context.Background(), "../bad", "start"); err == nil {
				t.Error("invalid id should fail")
			}
		})
	}
}
