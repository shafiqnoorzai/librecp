package integrations

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCloudAddSSHKeyAndBootstrapUserData(t *testing.T) {
	pub := testEd25519Line("laptop@test", 5)
	type fixture struct {
		provider   string
		env        string
		keyPath    string
		keyResp    string
		wantID     string
		createPath string
		createResp string
		image      string
		userData   func(body map[string]any) string
	}
	fixtures := []fixture{
		{
			provider: "hetzner", env: "VPSDECK_HETZNER_API_URL",
			keyPath: "/ssh_keys", keyResp: `{"ssh_key":{"id":77,"name":"laptop"}}`, wantID: "77",
			createPath: "/servers", createResp: `{"server":{"id":1,"name":"n1","status":"initializing","public_net":{"ipv4":{"ip":"203.0.113.9"},"ipv6":{"ip":""}}}}`, image: "i1",
			userData: func(body map[string]any) string { s, _ := body["user_data"].(string); return s },
		},
		{
			provider: "digitalocean", env: "VPSDECK_DIGITALOCEAN_API_URL",
			keyPath: "/account/keys", keyResp: `{"ssh_key":{"id":88,"name":"laptop"}}`, wantID: "88",
			createPath: "/servers", createResp: `{"server":{"id":2,"name":"n2","status":"new"}}`, image: "i1",
			userData: func(body map[string]any) string { s, _ := body["user_data"].(string); return s },
		},
		{
			provider: "vultr", env: "VPSDECK_VULTR_API_URL",
			keyPath: "/ssh-keys", keyResp: `{"ssh_key":{"id":"vkey-9","name":"laptop"}}`, wantID: "vkey-9",
			createPath: "/instances", createResp: `{"instance":{"id":"i-1","label":"n3","status":"pending","main_ip":"0.0.0.0"}}`, image: "1743",
			userData: func(body map[string]any) string {
				s, _ := body["user_data"].(string)
				b, _ := base64.StdEncoding.DecodeString(s)
				return string(b)
			},
		},
		{
			provider: "linode", env: "VPSDECK_LINODE_API_URL",
			keyPath: "/profile/sshkeys", keyResp: `{"id":99,"label":"laptop"}`, wantID: "99",
			createPath: "/linode/instances", createResp: `{"id":5,"label":"n4","status":"provisioning","ipv4":["198.51.100.5"],"ipv6":""}`, image: "i1",
			userData: func(body map[string]any) string {
				md, _ := body["metadata"].(map[string]any)
				s, _ := md["user_data"].(string)
				b, _ := base64.StdEncoding.DecodeString(s)
				return string(b)
			},
		},
	}
	for _, fx := range fixtures {
		t.Run(fx.provider, func(t *testing.T) {
			var mu = make(chan struct{}, 1)
			_ = mu
			var keyBody, createBody map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodPost && r.URL.Path == fx.keyPath:
					_ = json.NewDecoder(r.Body).Decode(&keyBody)
					_, _ = w.Write([]byte(fx.keyResp))
				case r.Method == http.MethodPost && r.URL.Path == fx.createPath:
					_ = json.NewDecoder(r.Body).Decode(&createBody)
					_, _ = w.Write([]byte(fx.createResp))
				case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/profile/sshkeys/"):
					_, _ = w.Write([]byte(`{"key":"ssh-ed25519 AAAATESTKEY"}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			t.Setenv(fx.env, srv.URL)
			api := NewCloudAPI(fx.provider, "tok")
			opt, err := api.AddSSHKey(context.Background(), "laptop", pub)
			if err != nil {
				t.Fatalf("AddSSHKey: %v", err)
			}
			if opt.ID != fx.wantID || opt.Label != "laptop" {
				t.Errorf("AddSSHKey option = %+v, want id %s label laptop", opt, fx.wantID)
			}
			if keyBody == nil {
				t.Fatalf("ssh key POST body was not captured")
			}
			if !strings.Contains(strings.ToLower(mustJSON(t, keyBody)), "ssh-ed25519") {
				t.Errorf("ssh key body missing public key: %v", keyBody)
			}
			if _, err := api.AddSSHKey(context.Background(), "bad", "not a key"); err == nil {
				t.Errorf("invalid public key should be rejected")
			}

			// Without bootstrap: no user_data in the create request.
			if _, err := api.CreateServer(context.Background(), CloudCreateRequest{Name: "plain-1", Region: "r1", Size: "s1", Image: fx.image, SSHKey: "k1"}); err != nil {
				t.Fatalf("CreateServer plain: %v", err)
			}
			if _, has := createBody["user_data"]; has {
				t.Errorf("user_data sent without bootstrap: %v", createBody)
			}
			if _, has := createBody["metadata"]; has {
				t.Errorf("metadata sent without bootstrap: %v", createBody)
			}

			// With bootstrap: cloud-config carries the installer and panel domain.
			if _, err := api.CreateServer(context.Background(), CloudCreateRequest{Name: "boot-1", Region: "r1", Size: "s1", Image: fx.image, SSHKey: "k1", Bootstrap: true, PanelDomain: "panel.example.com"}); err != nil {
				t.Fatalf("CreateServer bootstrap: %v", err)
			}
			ud := fx.userData(createBody)
			for _, want := range []string{"#cloud-config", "VPSDECK_DOMAIN=panel.example.com", "scripts/install.sh", "runcmd"} {
				if !strings.Contains(ud, want) {
					t.Errorf("user_data missing %q:\n%s", want, ud)
				}
			}
		})
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
