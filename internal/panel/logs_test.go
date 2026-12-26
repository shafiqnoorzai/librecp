package panel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shafiqnoorzai/vpsdeck/internal/store"
)

func TestTailLogFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "test.log")
	if err := os.WriteFile(p, []byte("one\ntwo\nthree\nfour\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := tailLogFile(p, 2)
	if err != nil || out != "three\nfour" {
		t.Errorf("tailLogFile = %q, %v", out, err)
	}
	if _, err := tailLogFile(filepath.Join(t.TempDir(), "missing.log"), 5); !os.IsNotExist(err) {
		t.Errorf("missing file error = %v", err)
	}
}

func TestLogsAPI(t *testing.T) {
	_, c, _ := newFileTestServer(t)
	c.expect("GET", "/api/logs?source=not-a-source", nil, 400)
	out := c.expect("GET", "/api/logs?source=php-fpm&lines=10", nil, 200)
	if out["source"] != "php-fpm" {
		t.Errorf("log source response wrong: %v", out)
	}
	sources := arr(out["sources"])
	if len(sources) < 4 {
		t.Errorf("expected built-in log sources, got %v", sources)
	}
	found := false
	for _, s := range sources {
		if m(s)["id"] == "vpsdeck" {
			found = true
		}
	}
	if !found {
		t.Error("vpsdeck log source missing")
	}
	if !strings.Contains(out["lines"].(string), "") {
		t.Error("lines field not a string")
	}
}

func TestAppActionEndpoints(t *testing.T) {
	srv, c, cfg := newFileTestServer(t)
	// Create a managed stack file and an installed compose app record.
	stackDir := filepath.Join(cfg.DataDir, "stacks", "demo-stack")
	if err := os.MkdirAll(stackDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stackDir, "docker-compose.yml"), []byte("services:\n  app:\n    image: roundcube/roundcubemail:latest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	inst, err := srv.store.CreateAppInstall(store.AppInstall{
		AppID: "roundcube", AppName: "Roundcube", Domain: "mail.example.com", StackSlug: "demo-stack", AdminPath: "/", Status: "installed",
	})
	if err != nil {
		t.Fatal(err)
	}
	php, err := srv.store.CreateAppInstall(store.AppInstall{
		AppID: "wordpress", AppName: "WordPress", Domain: "wp.example.com", SiteID: 1, AdminPath: "/wp-admin/", Status: "installed",
	})
	if err != nil {
		t.Fatal(err)
	}
	id := itoaTest(int(inst.ID))
	out := c.expect("GET", "/api/apps/installed/"+id+"/logs?lines=100", nil, 200)
	if !strings.Contains(out["logs"].(string), "dry-run") {
		t.Errorf("expected dry-run log placeholder, got %v", out["logs"])
	}
	up := c.expect("POST", "/api/apps/installed/"+id+"/update", map[string]any{}, 200)
	if up["ok"] != true {
		t.Errorf("update response wrong: %v", up)
	}
	if rs := c.expect("POST", "/api/apps/installed/"+id+"/restart", map[string]any{}, 200); rs["ok"] != true {
		t.Errorf("restart response wrong: %v", rs)
	}
	c.expect("POST", "/api/apps/installed/99999/update", map[string]any{}, 404)
	c.expect("POST", "/api/apps/installed/"+itoaTest(int(php.ID))+"/update", map[string]any{}, 400)
	c.expect("GET", "/api/apps/installed/"+itoaTest(int(php.ID))+"/logs", nil, 400)
	// Activity audit recorded.
	act := c.expect("GET", "/api/activity?q=app.", nil, 200)
	if len(arr(act["items"])) < 2 {
		t.Errorf("expected app.update/app.restart audit entries, got %v", act["items"])
	}
}
