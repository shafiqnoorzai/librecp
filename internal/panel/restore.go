package panel

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/integrations"
	"github.com/shafiqnoorzai/librecp/internal/store"
)

type restoreBackupRequest struct {
	Confirm bool `json:"confirm"`
}

func (s *Server) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Backup not found.")
		return
	}
	var req restoreBackupRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if !req.Confirm {
		s.fail(w, http.StatusBadRequest, "Set confirm to true to restore this backup.")
		return
	}
	b, err := s.store.BackupByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Backup not found.")
		return
	}
	if b.Status != "ready" {
		s.fail(w, http.StatusBadRequest, "Only completed backups can be restored.")
		return
	}
	if filepath.Base(b.Filename) != b.Filename || b.Filename == "" {
		s.fail(w, http.StatusBadRequest, "Backup filename is invalid.")
		return
	}
	archive := filepath.Join(s.backupsDir(), b.Filename)
	if fi, err := os.Stat(archive); err != nil || !fi.Mode().IsRegular() {
		s.fail(w, http.StatusNotFound, "Backup file is missing from disk.")
		return
	}
	switch b.Kind {
	case "site":
		sites, err := s.store.ListSites()
		if err != nil {
			s.fail(w, http.StatusInternalServerError, "Could not load websites.")
			return
		}
		var site *store.Site
		for i := range sites {
			if sites[i].Domain == b.Target && sites[i].Type != "proxy" {
				site = &sites[i]
				break
			}
		}
		if site == nil || strings.TrimSpace(site.RootPath) == "" {
			s.fail(w, http.StatusNotFound, "The website for this backup ("+b.Target+") no longer exists.")
			return
		}
		safety, err := s.restoreSiteBackup(archive, *site)
		if err != nil {
			s.audit(r, "backup.restore", b.Target, "failed", err.Error())
			s.fail(w, http.StatusInternalServerError, "Restore failed: "+err.Error())
			return
		}
		s.audit(r, "backup.restore", b.Target, "success", "Restored from "+b.Filename+"; safety backup "+safety.Filename)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "kind": "site", "target": b.Target, "safety_backup": safety,
			"message": fmt.Sprintf("Restored %s files from %s. A safety copy of the previous files was saved as %s.", b.Target, b.Filename, safety.Filename),
		})
	case "database":
		parts := strings.SplitN(b.Target, "/", 2)
		if len(parts) != 2 || !integrations.IsValidIdentifier(parts[1]) {
			s.fail(w, http.StatusBadRequest, "Database backup target is invalid.")
			return
		}
		engine, dbName := parts[0], parts[1]
		if engine != "mysql" && engine != "postgres" {
			s.fail(w, http.StatusBadRequest, "Unsupported database engine for restore.")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Minute)
		defer cancel()
		safety, serr := s.createDatabaseBackup(ctx, engine, dbName, true)
		if serr != nil {
			s.audit(r, "backup.restore", b.Target, "failed", "Safety backup failed: "+serr.Error())
			s.fail(w, http.StatusInternalServerError, "Could not create a safety backup before restoring, so the restore was aborted: "+serr.Error())
			return
		}
		if err := s.db.RestoreDatabase(ctx, engine, dbName, archive); err != nil {
			s.audit(r, "backup.restore", b.Target, "failed", err.Error())
			s.fail(w, http.StatusInternalServerError, "Restore failed: "+err.Error()+" (a safety dump was saved as "+safety.Filename+")")
			return
		}
		s.audit(r, "backup.restore", b.Target, "success", "Restored from "+b.Filename+"; safety backup "+safety.Filename)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "kind": "database", "target": b.Target, "safety_backup": safety,
			"message": fmt.Sprintf("Restored database %s from %s. A safety dump of the previous state was saved as %s.", dbName, b.Filename, safety.Filename),
		})
	case "panel":
		safety, restarting, err := s.stagePanelRestoreArchive(archive)
		if err != nil {
			s.audit(r, "backup.restore", "panel state", "failed", err.Error())
			s.fail(w, http.StatusBadRequest, "Panel restore failed: "+err.Error())
			return
		}
		msg := "Panel restore staged. Restart LibreCP to apply it."
		if restarting {
			msg = "Panel restore staged; LibreCP is restarting to apply the restored database."
		}
		s.audit(r, "backup.restore", "panel state", "success", "Staged panel snapshot from "+b.Filename+"; safety backup "+safety.Filename)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "kind": "panel", "target": "panel state", "safety_backup": safety, "restarting": restarting,
			"message": msg,
		})
	default:
		s.fail(w, http.StatusBadRequest, "This backup kind cannot be restored.")
	}
}

// extractPanelDBFromArchive pulls librecp.db out of a panel snapshot archive
// into a temp file inside the data directory and validates it.
func (s *Server) extractPanelDBFromArchive(archivePath string) (string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("backup is not a valid tar.gz archive")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	tmp, err := os.CreateTemp(s.cfg.DataDir, ".panel-restore-*.db")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	found := false
	const maxDB = int64(2 << 30)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			tmp.Close()
			os.Remove(tmpName)
			return "", fmt.Errorf("invalid backup archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if filepath.Base(hdr.Name) != "librecp.db" {
			continue
		}
		if hdr.Size <= 0 || hdr.Size > maxDB {
			tmp.Close()
			os.Remove(tmpName)
			return "", fmt.Errorf("panel database in archive has an invalid size")
		}
		if _, err := io.Copy(tmp, io.LimitReader(tr, maxDB)); err != nil {
			tmp.Close()
			os.Remove(tmpName)
			return "", err
		}
		found = true
		break
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	if !found {
		os.Remove(tmpName)
		return "", fmt.Errorf("archive does not contain librecp.db; is this a panel snapshot backup?")
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	if err := store.ValidatePanelDB(tmpName); err != nil {
		os.Remove(tmpName)
		return "", fmt.Errorf("panel database validation failed: %w", err)
	}
	return tmpName, nil
}

// stagePanelRestoreArchive validates a panel snapshot, creates a safety backup
// of the current panel, stages restore-pending.db for the next startup and (in
// production) triggers a self re-exec so the restore is applied immediately.
func (s *Server) stagePanelRestoreArchive(archivePath string) (store.Backup, bool, error) {
	dbPath, err := s.extractPanelDBFromArchive(archivePath)
	if err != nil {
		return store.Backup{}, false, err
	}
	defer os.Remove(dbPath)
	safety, err := s.createPanelBackup(true)
	if err != nil {
		return store.Backup{}, false, fmt.Errorf("could not create a safety snapshot; restore aborted: %w", err)
	}
	pending := filepath.Join(s.cfg.DataDir, store.PendingRestoreFilename)
	tmpPending := pending + ".tmp"
	if err := copyFile0600(dbPath, tmpPending); err != nil {
		os.Remove(tmpPending)
		return store.Backup{}, false, err
	}
	if err := os.Rename(tmpPending, pending); err != nil {
		os.Remove(tmpPending)
		return store.Backup{}, false, err
	}
	restarting := false
	if !s.cfg.DryRun {
		if err := s.schedulePanelRestart(); err != nil {
			return safety, false, fmt.Errorf("restore staged, but automatic restart failed (%v); restart LibreCP manually to apply it", err)
		}
		restarting = true
	}
	return safety, restarting, nil
}

func copyFile0600(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func (s *Server) schedulePanelRestart() error {
	exe, err := s.selfUpdateExecutable()
	if err != nil {
		return err
	}
	reexec := s.reexec
	if reexec == nil {
		reexec = reexecSelf
	}
	delay := s.updateDelay
	if delay <= 0 {
		delay = 800 * time.Millisecond
	}
	time.AfterFunc(delay, func() {
		if err := reexec(exe); err != nil {
			log.Printf("panel restore: could not re-exec %s: %v", exe, err)
		}
	})
	return nil
}

// restoreSiteBackup extracts a site archive to a temp directory beside the
// document root, then atomically swaps it into place. A safety backup of the
// current files is created first and returned so the caller can report it.
func (s *Server) restoreSiteBackup(archive string, site store.Site) (store.Backup, error) {
	safety, err := s.createSiteBackup(site, true)
	if err != nil {
		return store.Backup{}, fmt.Errorf("could not create safety backup: %w", err)
	}
	if err := swapSiteRootFromArchive(archive, site); err != nil {
		return store.Backup{}, err
	}
	return safety, nil
}

// swapSiteRootFromArchive extracts a site tar.gz beside the document root and
// atomically swaps it into place, keeping the root's owner and mode.
func swapSiteRootFromArchive(archive string, site store.Site) error {
	root := filepath.Clean(site.RootPath)
	info, err := os.Lstat(root)
	if err != nil {
		return fmt.Errorf("site root is not readable: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("site root is not a regular directory")
	}
	parent := filepath.Dir(root)
	tmp, err := os.MkdirTemp(parent, ".librecp-restore-*")
	if err != nil {
		return fmt.Errorf("could not create restore directory: %w", err)
	}
	keepTmp := false
	defer func() {
		if !keepTmp {
			_ = os.RemoveAll(tmp)
		}
	}()
	if err := integrations.ExtractArchive(archive, "tar.gz", tmp, 0); err != nil {
		return fmt.Errorf("backup archive is invalid: %w", err)
	}
	var uid, gid int
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		uid, gid = int(st.Uid), int(st.Gid)
	}
	if err := os.Chmod(tmp, info.Mode().Perm()); err != nil {
		return err
	}
	if err := chownTree(tmp, uid, gid); err != nil {
		return fmt.Errorf("could not set restored file ownership: %w", err)
	}
	old := root + ".librecp-old-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := os.Rename(root, old); err != nil {
		return fmt.Errorf("could not move the current site aside: %w", err)
	}
	if err := os.Rename(tmp, root); err != nil {
		_ = os.Rename(old, root)
		return fmt.Errorf("could not swap restored files into place: %w", err)
	}
	keepTmp = true
	if err := os.RemoveAll(old); err != nil {
		return fmt.Errorf("restored files are in place, but the old directory %s could not be removed: %w", old, err)
	}
	return nil
}
