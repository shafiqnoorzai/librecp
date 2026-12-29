package panel

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/shafiqnoorzai/librecp/internal/store"
)

func TestPanelSnapshotRestoreStagedAndApplied(t *testing.T) {
	srv, c, cfg := newFileTestServer(t)
	orig, err := srv.store.UserByID(1)
	if err != nil {
		t.Fatal(err)
	}
	// Create a panel snapshot backup through the API.
	created := c.expect("POST", "/api/backups", map[string]any{"kind": "panel"}, 201)
	b := m(created)
	backup := m(b["backup"])
	_ = backup
	// Find backup ID from list.
	list := c.expect("GET", "/api/backups", nil, 200)
	items := arr(list["items"])
	if len(items) != 1 {
		t.Fatalf("expected one backup: %v", list)
	}
	backupID := m(items[0])["id"]
	// Mutate current panel DB after the snapshot.
	if err := srv.store.UpdateUserProfile(orig.ID, "Changed After Snapshot", "changed@example.com"); err != nil {
		t.Fatal(err)
	}
	// Restore requires confirmation.
	c.expect("POST", "/api/backups/"+itoaAny(backupID)+"/restore", map[string]any{}, 400)
	res := c.expect("POST", "/api/backups/"+itoaAny(backupID)+"/restore", map[string]any{"confirm": true}, 200)
	if res["ok"] != true || res["kind"] != "panel" || res["restarting"] != false {
		t.Fatalf("panel restore response wrong: %v", res)
	}
	safety := m(res["safety_backup"])
	if safety["kind"] != "panel" || safety["auto"] != true {
		t.Errorf("panel safety snapshot metadata wrong: %v", safety)
	}
	pending := filepath.Join(cfg.DataDir, store.PendingRestoreFilename)
	if fi, err := os.Stat(pending); err != nil || fi.Size() == 0 {
		t.Fatalf("restore-pending.db not staged: %v", err)
	}
	// Before restart the live DB still has the changed name.
	cur, _ := srv.store.UserByID(orig.ID)
	if cur.Name != "Changed After Snapshot" {
		t.Errorf("live DB should be unchanged before restart: %q", cur.Name)
	}
	act := c.expect("GET", "/api/activity?q=backup.restore", nil, 200)
	if len(arr(act["items"])) == 0 {
		t.Error("panel restore not audited")
	}
	// Simulate restart: close the store and reopen (applies pending restore).
	_ = srv.store.Close()
	reopened, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatalf("reopen store after staged restore: %v", err)
	}
	defer reopened.Close()
	restored, err := reopened.UserByID(orig.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Name != orig.Name || restored.Email != orig.Email {
		t.Errorf("panel snapshot not restored after restart: got %+v, want name %q email %q", restored, orig.Name, orig.Email)
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Errorf("pending restore file should be consumed after startup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "librecp.db.pre-restore")); err != nil {
		t.Errorf("pre-restore DB copy missing: %v", err)
	}
}

func itoaAny(v any) string {
	switch x := v.(type) {
	case float64:
		return itoaTest(int(x))
	case int64:
		return itoaTest(int(x))
	case int:
		return itoaTest(x)
	}
	return ""
}
