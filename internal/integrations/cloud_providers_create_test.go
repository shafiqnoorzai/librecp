package integrations

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

type cpFixture struct {
	provider, env string
	routes        map[string]string // "METHOD /path" -> response JSON (path matched without query)
	createPath    string
	deletePath    string
	createResp    string
	wantName      string
	wantIP        string
}

func TestCloudProviderOptionsCreateDelete(t *testing.T) {
	fixtures := []cpFixture{
		{
			provider: "hetzner", env: "VPSDECK_HETZNER_API_URL",
			routes: map[string]string{
				"GET /locations":    `{"locations":[{"name":"fsn1","city":"Falkenstein","country":"DE"}]}`,
				"GET /server_types": `{"server_types":[{"name":"cx33","cores":4,"memory":8,"disk":80,"prices":[{"location":"fsn1","price_monthly":{"net":"8.49"}}]}]}`,
				"GET /images":       `{"images":[{"id":100,"name":"ubuntu-24.04","description":"Ubuntu 24.04"}]}`,
				"GET /ssh_keys":     `{"ssh_keys":[{"id":7,"name":"mykey"}]}`,
			},
			createPath: "/servers", deletePath: "/servers/555",
			createResp: `{"server":{"id":555,"name":"new-1","status":"initializing","public_net":{"ipv4":{"ip":"203.0.113.50"},"ipv6":{"ip":""}}}}`,
			wantName:   "new-1", wantIP: "203.0.113.50",
		},
		{
			provider: "digitalocean", env: "VPSDECK_DIGITALOCEAN_API_URL",
			routes: map[string]string{
				"GET /regions":      `{"regions":[{"slug":"fra1","name":"Frankfurt 1","available":true}]}`,
				"GET /sizes":        `{"sizes":[{"slug":"s-2vcpu-4gb","vcpus":2,"memory":4096,"disk":80,"price_monthly":24,"available":true}]}`,
				"GET /images":       `{"images":[{"id":1,"slug":"ubuntu-24-04-x64","name":"Ubuntu 24.04","distribution":"Ubuntu"}]}`,
				"GET /account/keys": `{"ssh_keys":[{"id":9,"name":"dokey"}]}`,
			},
			createPath: "/servers", deletePath: "/servers/777",
			createResp: `{"server":{"id":777,"name":"new-do","status":"new"}}`,
			wantName:   "new-do", wantIP: "",
		},
		{
			provider: "vultr", env: "VPSDECK_VULTR_API_URL",
			routes: map[string]string{
				"GET /regions":  `{"regions":[{"id":"ams","city":"Amsterdam","country":"NL"}]}`,
				"GET /plans":    `{"plans":[{"id":"vc2-1c-1gb","vcpu_count":1,"ram":1024,"disk":25,"monthly_cost":6,"type":"vc2"}]}`,
				"GET /os":       `{"os":[{"id":1743,"name":"Ubuntu 24.04 x64","arch":"x64"}]}`,
				"GET /ssh-keys": `{"ssh_keys":[{"id":"key-uuid-1","name":"vkey"}]}`,
			},
			createPath: "/instances", deletePath: "/instances/inst-uuid-9",
			createResp: `{"instance":{"id":"inst-uuid-9","label":"new-v","status":"pending","main_ip":"0.0.0.0"}}`,
			wantName:   "new-v", wantIP: "",
		},
		{
			provider: "linode", env: "VPSDECK_LINODE_API_URL",
			routes: map[string]string{
				"GET /regions":            `{"data":[{"id":"eu-central","label":"Frankfurt, DE","capabilities":["Linodes"]}]}`,
				"GET /linode/types":       `{"data":[{"id":"g6-standard-2","label":"Linode 4GB","vcpus":2,"memory":4096,"disk":81920,"price":{"monthly":24}}]}`,
				"GET /images":             `{"data":[{"id":"linode/ubuntu24.04","label":"Ubuntu 24.04 LTS","public":true,"deprecated":false}]}`,
				"GET /profile/sshkeys":    `{"data":[{"id":11,"label":"lkey"}]}`,
				"GET /profile/sshkeys/11": `{"key":"ssh-ed25519 AAAATEST"}`,
			},
			createPath: "/linode/instances", deletePath: "/linode/instances/888",
			createResp: `{"id":888,"label":"new-l","status":"provisioning","ipv4":["198.51.100.60"],"ipv6":"2001:db8::60"}`,
			wantName:   "new-l", wantIP: "198.51.100.60",
		},
	}
	for _, fx := range fixtures {
		t.Run(fx.provider, func(t *testing.T) {
			var createBody map[string]any
			var deleted bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				path := r.URL.Path
				if r.Method == http.MethodPost && path == fx.createPath {
					_ = json.NewDecoder(r.Body).Decode(&createBody)
					_, _ = w.Write([]byte(fx.createResp))
					return
				}
				if r.Method == http.MethodDelete && path == fx.deletePath {
					deleted = true
					_, _ = w.Write([]byte(`{}`))
					return
				}
				if body, ok := fx.routes[r.Method+" "+path]; ok {
					_, _ = w.Write([]byte(body))
					return
				}
				http.NotFound(w, r)
			}))
			defer srv.Close()
			t.Setenv(fx.env, srv.URL)
			api := NewCloudAPI(fx.provider, "tok")
			opts, err := api.Options(context.Background())
			if err != nil {
				t.Fatalf("Options: %v", err)
			}
			if len(opts.Regions) == 0 || len(opts.Sizes) == 0 || len(opts.Images) == 0 || len(opts.SSHKeys) == 0 {
				t.Fatalf("missing options: %+v", opts)
			}
			req := CloudCreateRequest{Name: fx.wantName, Region: opts.Regions[0].ID, Size: opts.Sizes[0].ID, Image: opts.Images[0].ID, SSHKey: opts.SSHKeys[0].ID}
			srvObj, err := api.CreateServer(context.Background(), req)
			if err != nil {
				t.Fatalf("CreateServer: %v", err)
			}
			if srvObj.Name != fx.wantName || srvObj.Provider != fx.provider || srvObj.ID == "" || srvObj.PublicIPv4 != fx.wantIP {
				t.Errorf("created server wrong: %+v", srvObj)
			}
			if createBody == nil {
				t.Fatal("create body not sent")
			}
			// Provider-specific create body checks.
			switch fx.provider {
			case "hetzner":
				if createBody["location"] != req.Region || createBody["server_type"] != req.Size || createBody["name"] != req.Name {
					t.Errorf("hetzner body wrong: %v", createBody)
				}
			case "digitalocean":
				if createBody["region"] != req.Region || createBody["size"] != req.Size || createBody["image"] != req.Image || createBody["name"] != req.Name {
					t.Errorf("DO body wrong: %v", createBody)
				}
			case "vultr":
				if createBody["region"] != req.Region || createBody["plan"] != req.Size || createBody["os_id"].(float64) != 1743 || createBody["label"] != req.Name {
					t.Errorf("vultr body wrong: %v", createBody)
				}
			case "linode":
				if createBody["region"] != req.Region || createBody["type"] != req.Size || createBody["image"] != req.Image || createBody["label"] != req.Name {
					t.Errorf("linode body wrong: %v", createBody)
				}
				keys, _ := createBody["authorized_keys"].([]any)
				if len(keys) != 1 || keys[0] != "ssh-ed25519 AAAATEST" || createBody["root_pass"] == "" {
					t.Errorf("linode ssh key/root_pass wrong: %v", createBody)
				}
			}
			if err := api.DeleteServer(context.Background(), reqSSHIDCheck(srvObj.ID)); err != nil || !deleted {
				t.Errorf("DeleteServer err=%v deleted=%v", err, deleted)
			}
			if _, err := api.CreateServer(context.Background(), CloudCreateRequest{Name: "-bad", Region: "x", Size: "y", Image: "z", SSHKey: "k"}); err == nil {
				t.Error("invalid name should fail")
			}
			if _, err := api.CreateServer(context.Background(), CloudCreateRequest{Name: "ok", Region: "", Size: "y", Image: "z", SSHKey: "k"}); err == nil {
				t.Error("missing region should fail")
			}
		})
	}
}

func reqSSHIDCheck(id string) string { return id }
