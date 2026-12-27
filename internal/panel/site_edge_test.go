package panel

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/shafiqnoorzai/vpsdeck/internal/store"
)

func TestSiteEdgeSettingsAPI(t *testing.T) {
	srv, c, cfg := newFileTestServer(t)
	root := filepath.Join(cfg.WebRoot, "edge.example.com")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	site, err := srv.store.CreateSite(store.Site{Name: "Edge", Domain: "edge.example.com", Type: "static", RootPath: root, TLSMode: "auto", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(site.ID, 10)

	got := c.expect("GET", "/api/sites/"+id+"/edge", nil, 200)
	edge := m(got["edge"])
	if edge["hsts"] != false || edge["static_cache_ttl"].(float64) != 0 || len(arr(edge["redirects"])) != 0 || len(arr(edge["custom_headers"])) != 0 {
		t.Errorf("default edge settings wrong: %v", edge)
	}
	c.expect("GET", "/api/sites/99999/edge", nil, 404)

	// Validation refusals.
	c.expect("PUT", "/api/sites/"+id+"/edge", map[string]any{"redirects": []map[string]any{{"from": "old", "to": "/new", "status": 301}}}, 400)
	c.expect("PUT", "/api/sites/"+id+"/edge", map[string]any{"redirects": []map[string]any{{"from": "/old", "to": "javascript:alert(1)", "status": 301}}}, 400)
	c.expect("PUT", "/api/sites/"+id+"/edge", map[string]any{"redirects": []map[string]any{{"from": "/old", "to": "/new", "status": 999}}}, 400)
	c.expect("PUT", "/api/sites/"+id+"/edge", map[string]any{"redirects": []map[string]any{{"from": "/old", "to": "has space"}}}, 400)
	c.expect("PUT", "/api/sites/"+id+"/edge", map[string]any{"custom_headers": []map[string]any{{"name": "Bad Name", "value": "x"}}}, 400)
	c.expect("PUT", "/api/sites/"+id+"/edge", map[string]any{"custom_headers": []map[string]any{{"name": "Strict-Transport-Security", "value": "max-age=1"}}}, 400)
	c.expect("PUT", "/api/sites/"+id+"/edge", map[string]any{"static_cache_ttl": 30}, 400)
	c.expect("PUT", "/api/sites/"+id+"/edge", map[string]any{"hsts": true}, 200)

	// HSTS is refused when TLS is off.
	off, err := srv.store.CreateSite(store.Site{Name: "Off", Domain: "off.example.com", Type: "static", RootPath: filepath.Join(cfg.WebRoot, "off.example.com"), TLSMode: "off", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	c.expect("PUT", "/api/sites/"+strconv.FormatInt(off.ID, 10)+"/edge", map[string]any{"hsts": true}, 400)

	// Valid save.
	payload := map[string]any{
		"hsts":             true,
		"hsts_subdomains":  true,
		"redirects":        []map[string]any{{"from": "/old", "to": "/new-home", "status": 301}, {"from": "/docs/*", "to": "https://docs.example.com{uri}", "status": 302}},
		"custom_headers":   []map[string]any{{"name": "X-Robots-Tag", "value": "noindex"}, {"name": "Permissions-Policy", "value": "camera=()"}},
		"static_cache_ttl": 604800,
	}
	res := c.expect("PUT", "/api/sites/"+id+"/edge", payload, 200)
	saved := m(res["edge"])
	if saved["hsts"] != true || saved["hsts_subdomains"] != true || saved["static_cache_ttl"].(float64) != 604800 {
		t.Errorf("saved edge settings wrong: %v", saved)
	}
	if len(arr(saved["redirects"])) != 2 || len(arr(saved["custom_headers"])) != 2 {
		t.Errorf("saved redirects/headers wrong: %v", saved)
	}

	cfgRes := c.expect("GET", "/api/sites/"+id+"/config", nil, 200)
	conf := cfgRes["config"].(string)
	for _, want := range []string{
		"@vpsdeck_redir_0 path /old",
		"redir @vpsdeck_redir_0 /new-home 301",
		"@vpsdeck_redir_1 path /docs/*",
		"redir @vpsdeck_redir_1 https://docs.example.com{uri} 302",
		`Strict-Transport-Security "max-age=31536000; includeSubDomains"`,
		`X-Robots-Tag "noindex"`,
		`Permissions-Policy "camera=()"`,
		"@vpsdeck_static path *.css",
		`Cache-Control "public, max-age=604800"`,
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("rendered Caddy config missing %q:\n%s", want, conf)
		}
	}

	// A regular website update keeps the edge settings.
	c.expect("PUT", "/api/sites/"+id, map[string]any{
		"name": "Edge", "domain": "edge.example.com", "aliases": "", "type": "static",
		"root_path": root, "tls_mode": "auto", "status": "active",
	}, 200)
	got2 := c.expect("GET", "/api/sites/"+id+"/edge", nil, 200)
	if m(got2["edge"])["hsts"] != true || len(arr(m(got2["edge"])["redirects"])) != 2 {
		t.Errorf("website update did not preserve edge settings: %v", got2["edge"])
	}

	act := c.expect("GET", "/api/activity?q=site.edge", nil, 200)
	if len(arr(act["items"])) < 1 {
		t.Errorf("site.edge audit entry missing")
	}

	// Clearing the settings removes the directives again.
	c.expect("PUT", "/api/sites/"+id+"/edge", map[string]any{"hsts": false, "redirects": []any{}, "custom_headers": []any{}, "static_cache_ttl": 0}, 200)
	cfgRes2 := c.expect("GET", "/api/sites/"+id+"/config", nil, 200)
	conf2 := cfgRes2["config"].(string)
	if strings.Contains(conf2, "vpsdeck_redir") || strings.Contains(conf2, "Strict-Transport-Security") || strings.Contains(conf2, "vpsdeck_static") {
		t.Errorf("cleared edge settings still rendered:\n%s", conf2)
	}
}
