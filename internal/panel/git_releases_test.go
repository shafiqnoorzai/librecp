package panel

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/shafiqnoorzai/librecp/internal/store"
)

func TestGitReleasesAndRollback(t *testing.T) {
	srv, c, cfg := newFileTestServer(t)
	srv.runner = &fakeGitRunner{}
	root := filepath.Join(cfg.WebRoot, "rel.example.com")
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("version-one"), 0o644); err != nil {
		t.Fatal(err)
	}
	site, err := srv.store.CreateSite(store.Site{Name: "Rel Site", Domain: "rel.example.com", Type: "static", RootPath: root, TLSMode: "auto", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(site.ID, 10)
	c.expect("PUT", "/api/sites/"+id+"/git", map[string]any{"repo_url": "https://github.com/example/repo.git", "branch": "main"}, 200)

	// Deploy snapshots the previous files (before_deploy) and the deployed state (deploy).
	c.expect("POST", "/api/sites/"+id+"/git/deploy", map[string]any{}, 200)
	list := c.expect("GET", "/api/sites/"+id+"/git/releases", nil, 200)
	items := arr(list["items"])
	if len(items) != 2 {
		t.Fatalf("expected 2 releases after first deploy, got %d: %v", len(items), items)
	}
	byKind := map[string]int64{}
	for _, it := range items {
		r := m(it)
		byKind[r["kind"].(string)] = int64(r["id"].(float64))
		if r["commit"] != "abc1234" || r["archive"] == "" {
			t.Errorf("release fields wrong: %v", r)
		}
	}
	if byKind["deploy"] == 0 || byKind["before_deploy"] == 0 {
		t.Fatalf("expected deploy + before_deploy releases, got %v", byKind)
	}

	// The documented content of the before_deploy snapshot is version-one; change
	// the live files and roll back to it.
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("version-two"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.expect("POST", "/api/sites/"+id+"/git/rollback", map[string]any{"release_id": byKind["before_deploy"]}, 400)
	c.expect("POST", "/api/sites/"+id+"/git/rollback", map[string]any{"release_id": 999999, "confirm": true}, 404)
	roll := c.expect("POST", "/api/sites/"+id+"/git/rollback", map[string]any{"release_id": byKind["before_deploy"], "confirm": true}, 200)
	if roll["ok"] != true || m(roll["safety_release"])["kind"] != "before_rollback" {
		t.Fatalf("rollback response wrong: %v", roll)
	}
	got, err := os.ReadFile(filepath.Join(root, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "version-one" {
		t.Errorf("rollback did not restore the snapshot; index.html = %q", string(got))
	}
	list = c.expect("GET", "/api/sites/"+id+"/git/releases", nil, 200)
	sawSafety := false
	for _, it := range arr(list["items"]) {
		if m(it)["kind"] == "before_rollback" {
			sawSafety = true
		}
	}
	if !sawSafety {
		t.Errorf("before_rollback safety release missing: %v", list["items"])
	}
	gotCfg := c.expect("GET", "/api/sites/"+id+"/git", nil, 200)
	dep := m(gotCfg["deploy"])
	if dep["last_commit"] != "abc1234" || !strings.Contains(dep["last_detail"].(string), "Rolled back") {
		t.Errorf("deploy record not updated by rollback: %v", dep)
	}
	act := c.expect("GET", "/api/activity?q=site.git_rollback", nil, 200)
	if len(arr(act["items"])) < 1 {
		t.Errorf("rollback audit entry missing")
	}

	// A release whose archive is gone cannot be rolled back.
	missing := m(roll["release"])
	arch := filepath.Join(srv.gitReleasesDir(site.ID), missing["archive"].(string))
	if err := os.Remove(arch); err != nil {
		t.Fatal(err)
	}
	c.expect("POST", "/api/sites/"+id+"/git/rollback", map[string]any{"release_id": byKind["before_deploy"], "confirm": true}, 404)

	// Reverse-proxy sites are not git deployable.
	proxy, _ := srv.store.CreateSite(store.Site{Name: "Proxy", Domain: "relproxy.example.com", Type: "proxy", Upstream: "127.0.0.1:1", TLSMode: "auto", Status: "active"})
	c.expect("GET", "/api/sites/"+strconv.FormatInt(proxy.ID, 10)+"/git/releases", nil, 400)
}

func TestGitReleasePrune(t *testing.T) {
	srv, _, cfg := newFileTestServer(t)
	root := filepath.Join(cfg.WebRoot, "prune.example.com")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	site, err := srv.store.CreateSite(store.Site{Name: "Prune", Domain: "prune.example.com", Type: "static", RootPath: root, TLSMode: "auto", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < gitReleaseKeep+2; i++ {
		if _, err := srv.createGitReleaseSnapshot(site, "commit"+strconv.Itoa(i), "main", "deploy"); err != nil {
			t.Fatalf("snapshot %d: %v", i, err)
		}
	}
	srv.pruneGitReleases(site.ID)
	list, err := srv.store.ListGitReleases(site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != gitReleaseKeep {
		t.Fatalf("expected %d releases after prune, got %d", gitReleaseKeep, len(list))
	}
	if list[0].Commit != "commit11" || list[len(list)-1].Commit != "commit2" {
		t.Errorf("prune kept wrong releases: newest=%s oldest=%s", list[0].Commit, list[len(list)-1].Commit)
	}
	entries, err := os.ReadDir(srv.gitReleasesDir(site.ID))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != gitReleaseKeep {
		t.Errorf("expected %d archives on disk after prune, got %d", gitReleaseKeep, len(entries))
	}
}

func TestGitDeployAPIHidesRepositoryCredentials(t *testing.T) {
	srv, c, cfg := newFileTestServer(t)
	root := filepath.Join(cfg.WebRoot, "git-secret.example.com")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	site, err := srv.store.CreateSite(store.Site{Name: "Git Secret", Domain: "git-secret.example.com", Type: "static", RootPath: root, TLSMode: "auto", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(site.ID, 10)
	const legacyRepo = "https://deploy-user:deploy-token@example.com/org/private.git"
	if err := srv.store.SaveGitDeploy(store.GitDeploy{SiteID: site.ID, RepoURL: legacyRepo, Branch: "main"}); err != nil {
		t.Fatal(err)
	}
	loaded := c.expect("GET", "/api/sites/"+id+"/git", nil, 200)
	if got := m(loaded["deploy"])["repo_url"]; got != "https://example.com/org/private.git" {
		t.Fatalf("get response exposed or mangled legacy repository credentials: %v", got)
	}
	internal, err := srv.store.GetGitDeploy(site.ID)
	if err != nil || internal.RepoURL != legacyRepo {
		t.Fatalf("legacy repository URL was not preserved internally: %q, %v", internal.RepoURL, err)
	}
	c.expect("PUT", "/api/sites/"+id+"/git", map[string]any{"repo_url": legacyRepo, "branch": "main"}, 400)
	updated := c.expect("PUT", "/api/sites/"+id+"/git", map[string]any{"repo_url": "https://github.com/example/private.git", "branch": "main"}, 200)
	if got := m(updated["deploy"])["repo_url"]; got != "https://github.com/example/private.git" {
		t.Fatalf("safe repository URL response wrong: %v", got)
	}
}

func TestValidateGitRepoRejectsEmbeddedCredentials(t *testing.T) {
	if _, err := validateGitRepo("https://deploy-user:deploy-token@example.com/org/private.git"); err == nil {
		t.Fatal("HTTPS repository URL with embedded credentials should be rejected")
	}
	if _, err := validateGitRepo("ssh://git:password@example.com/org/private.git"); err == nil {
		t.Fatal("SSH repository URL with an embedded password should be rejected")
	}
	if _, err := validateGitRepo("https://github.com/org/private.git?access_token=secret"); err == nil {
		t.Fatal("repository URL with a query string should be rejected")
	}
	if got := publicGitDeploy(store.GitDeploy{RepoURL: "https://github.com/org/private.git?access_token=secret"}).RepoURL; got != "https://github.com/org/private.git" {
		t.Fatalf("legacy repository query credentials were not redacted: %q", got)
	}
	if got, err := validateGitRepo("git@github.com:org/private.git"); err != nil || got != "git@github.com:org/private.git" {
		t.Fatalf("SSH deploy-key URL rejected: %q, %v", got, err)
	}
}
