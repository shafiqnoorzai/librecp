package store

import (
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const PendingRestoreFilename = "restore-pending.db"

// ValidatePanelDB checks that path is a readable SQLite database containing the
// core VPSDeck tables. It is used before staging a panel snapshot restore.
func ValidatePanelDB(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	header := make([]byte, 16)
	_, rerr := io.ReadFull(f, header)
	f.Close()
	if rerr != nil || string(header) != "SQLite format 3\x00" {
		return fmt.Errorf("file is not a SQLite database")
	}
	abs, _ := filepath.Abs(path)
	q := url.Values{}
	q.Add("mode", "ro")
	dsn := (&url.URL{Scheme: "file", Path: abs, RawQuery: q.Encode()}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var check string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&check); err != nil || !strings.EqualFold(strings.TrimSpace(check), "ok") {
		return fmt.Errorf("SQLite integrity check failed")
	}
	for _, table := range []string{"users", "sessions", "settings"} {
		var name string
		if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name = ?`, table).Scan(&name); err != nil {
			return fmt.Errorf("panel snapshot is missing table %q", table)
		}
	}
	var users int
	if err := db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil || users < 1 {
		return fmt.Errorf("panel snapshot has no users")
	}
	return nil
}

func copyFileMode(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// applyPendingPanelRestore swaps a validated staged panel DB into place before
// the store opens the database. The previous DB is kept as vpsdeck.db.pre-restore.
func applyPendingPanelRestore(dataDir string) error {
	pending := filepath.Join(dataDir, PendingRestoreFilename)
	fi, err := os.Stat(pending)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Size() == 0 {
		_ = os.Remove(pending)
		return nil
	}
	if err := ValidatePanelDB(pending); err != nil {
		_ = os.Rename(pending, pending+".invalid")
		return nil
	}
	dbPath := filepath.Join(dataDir, "vpsdeck.db")
	if _, err := os.Stat(dbPath); err == nil {
		_ = os.Remove(dbPath + ".pre-restore")
		if err := copyFileMode(dbPath, dbPath+".pre-restore", 0o600); err != nil {
			return fmt.Errorf("backup current panel database: %w", err)
		}
	}
	_ = os.Remove(dbPath + "-wal")
	_ = os.Remove(dbPath + "-shm")
	_ = os.Chmod(pending, 0o600)
	if err := os.Rename(pending, dbPath); err != nil {
		return fmt.Errorf("apply staged panel restore: %w", err)
	}
	return nil
}
