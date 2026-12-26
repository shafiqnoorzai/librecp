package panel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shafiqnoorzai/vpsdeck/internal/store"
)

func TestCronAPIAndManagedFile(t *testing.T) {
	srv, c, cfg := newFileTestServer(t)
	srv.cronFile = filepath.Join(cfg.DataDir, "cron.d", "vpsdeck-managed")
	list := c.expect("GET", "/api/cron", nil, 200)
	if len(arr(list["items"])) != 0 {
		t.Fatalf("expected no cron jobs: %v", list)
	}
	// Validation.
	c.expect("POST", "/api/cron", map[string]any{"name": "Bad", "schedule": "61 * * * *", "command": "echo x"}, 400)
	c.expect("POST", "/api/cron", map[string]any{"name": "Bad", "schedule": "* * * *", "command": "echo x"}, 400)
	c.expect("POST", "/api/cron", map[string]any{"name": "Bad", "schedule": "* * * * *", "command": "echo x\necho y"}, 400)
	c.expect("POST", "/api/cron", map[string]any{"name": "", "schedule": "* * * * *", "command": "echo x"}, 400)
	// Create.
	job := c.expect("POST", "/api/cron", map[string]any{"name": "Nightly cleanup", "schedule": "0 3 * * *", "command": "/usr/bin/echo nightly >/dev/null 2>&1", "enabled": true}, 201)
	id := itoaTest(int(job["id"].(float64)))
	data, err := os.ReadFile(srv.cronFile)
	if err != nil || !strings.Contains(string(data), "0 3 * * * root /usr/bin/echo nightly >/dev/null 2>&1") {
		t.Fatalf("cron file not written correctly: %v %q", err, data)
	}
	if !strings.Contains(string(data), "# job "+id+": Nightly cleanup") {
		t.Errorf("cron file missing job comment: %s", data)
	}
	// Disable via PUT.
	c.expect("PUT", "/api/cron/"+id, map[string]any{"name": "Nightly cleanup", "schedule": "0 3 * * *", "command": "/usr/bin/echo nightly >/dev/null 2>&1", "enabled": false}, 200)
	data, _ = os.ReadFile(srv.cronFile)
	if !strings.Contains(string(data), "# 0 3 * * * root /usr/bin/echo nightly") {
		t.Errorf("disabled job should be commented in cron file: %s", data)
	}
	// Update schedule/command.
	up := c.expect("PUT", "/api/cron/"+id, map[string]any{"name": "Hourly check", "schedule": "*/15 * * * *", "command": "/usr/bin/true", "enabled": true}, 200)
	if up["name"] != "Hourly check" || up["enabled"] != true {
		t.Errorf("update response wrong: %v", up)
	}
	data, _ = os.ReadFile(srv.cronFile)
	if !strings.Contains(string(data), "*/15 * * * * root /usr/bin/true") {
		t.Errorf("updated job missing from cron file: %s", data)
	}
	got := c.expect("GET", "/api/cron", nil, 200)
	if len(arr(got["items"])) != 1 || m(arr(got["items"])[0])["name"] != "Hourly check" {
		t.Errorf("cron list wrong: %v", got)
	}
	// Delete.
	c.expect("DELETE", "/api/cron/"+id, nil, 200)
	data, _ = os.ReadFile(srv.cronFile)
	if strings.Contains(string(data), "*/15 * * * * root /usr/bin/true") {
		t.Errorf("deleted job still in cron file: %s", data)
	}
	c.expect("DELETE", "/api/cron/99999", nil, 404)
	act := c.expect("GET", "/api/activity?q=cron.", nil, 200)
	if len(arr(act["items"])) < 3 {
		t.Errorf("expected cron audit entries: %v", act["items"])
	}
}

func TestPHPSettingsAPI(t *testing.T) {
	srv, c, cfg := newFileTestServer(t)
	root := filepath.Join(cfg.WebRoot, "php-settings.example.com")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".user.ini"), []byte("; existing user setting\nmemory_limit = 64M\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	site, err := srv.store.CreateSite(store.Site{Name: "PHP App", Domain: "php-settings.example.com", Type: "php", RootPath: root, PHPVersion: "8.4", TLSMode: "auto", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	proxy, err := srv.store.CreateSite(store.Site{Name: "Proxy", Domain: "proxy.example.com", Type: "proxy", Upstream: "127.0.0.1:8080", TLSMode: "auto", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	client := itoaTest(int(site.ID))
	// Defaults.
	def := c.expect("GET", "/api/sites/"+client+"/php-settings", nil, 200)
	if def["memory_limit"] != "128M" || def["max_execution_time"].(float64) != 30 || def["display_errors"] != "Off" {
		t.Errorf("default PHP settings wrong: %v", def)
	}
	// Save valid settings.
	payload := map[string]any{"memory_limit": "256M", "upload_max_filesize": "128m", "post_max_size": "128M", "max_execution_time": 120, "display_errors": "on"}
	res := c.expect("PUT", "/api/sites/"+client+"/php-settings", payload, 200)
	if res["ok"] != true {
		t.Errorf("save response wrong: %v", res)
	}
	ini, _ := os.ReadFile(filepath.Join(root, ".user.ini"))
	text := string(ini)
	for _, want := range []string{"; existing user setting", "memory_limit = 256M", "upload_max_filesize = 128M", "post_max_size = 128M", "max_execution_time = 120", "display_errors = On", phpBlockBegin, phpBlockEnd} {
		if !strings.Contains(text, want) {
			t.Errorf(".user.ini missing %q:\n%s", want, text)
		}
	}
	if strings.Count(text, phpBlockBegin) != 1 {
		t.Errorf("expected exactly one managed block:\n%s", text)
	}
	// Second save replaces the managed block, preserving custom lines.
	payload["memory_limit"] = "512M"
	c.expect("PUT", "/api/sites/"+client+"/php-settings", payload, 200)
	ini, _ = os.ReadFile(filepath.Join(root, ".user.ini"))
	if strings.Count(string(ini), phpBlockBegin) != 1 || !strings.Contains(string(ini), "memory_limit = 512M") || !strings.Contains(string(ini), "; existing user setting") {
		t.Errorf("managed block merge wrong:\n%s", ini)
	}
	got := c.expect("GET", "/api/sites/"+client+"/php-settings", nil, 200)
	if got["memory_limit"] != "512M" || got["display_errors"] != "On" || got["max_execution_time"].(float64) != 120 {
		t.Errorf("saved PHP settings not returned: %v", got)
	}
	// Validation & site type.
	c.expect("PUT", "/api/sites/"+client+"/php-settings", map[string]any{"memory_limit": "5000G", "upload_max_filesize": "64M", "post_max_size": "64M", "max_execution_time": 30, "display_errors": "Off"}, 400)
	c.expect("PUT", "/api/sites/"+client+"/php-settings", map[string]any{"memory_limit": "256M", "upload_max_filesize": "64M", "post_max_size": "64M", "max_execution_time": 0, "display_errors": "Off"}, 400)
	c.expect("PUT", "/api/sites/"+client+"/php-settings", map[string]any{"memory_limit": "256M", "upload_max_filesize": "64M", "post_max_size": "64M", "max_execution_time": 30, "display_errors": "maybe"}, 400)
	c.expect("GET", "/api/sites/"+itoaTest(int(proxy.ID))+"/php-settings", nil, 400)
	act := c.expect("GET", "/api/activity?q=site.php_settings", nil, 200)
	if len(arr(act["items"])) < 2 {
		t.Errorf("expected php settings audit entries: %v", act["items"])
	}
}
