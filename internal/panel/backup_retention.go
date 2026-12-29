package panel

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/shafiqnoorzai/librecp/internal/store"
)

const backupKeepCountSetting = "backup_keep_count"

// backupKeepCount returns how many backups to keep per kind (0 = unlimited / days-based only).
func (s *Server) backupKeepCount() int {
	raw, _ := s.store.GetSetting(backupKeepCountSetting)
	n, _ := strconv.Atoi(strings.TrimSpace(raw))
	if n < 0 {
		n = 0
	}
	if n > 365 {
		n = 365
	}
	return n
}

// pruneBackupsByCount keeps the newest keep backups of each kind, deleting
// older files and their rows. It returns how many were removed.
func (s *Server) pruneBackupsByCount(keep int) int {
	if keep <= 0 {
		return 0
	}
	old, err := s.store.PruneBackupsByKind(keep)
	if err != nil {
		return 0
	}
	removed := 0
	for _, b := range old {
		if b.Filename != "" && filepath.Base(b.Filename) == b.Filename {
			_ = os.Remove(filepath.Join(s.backupsDir(), b.Filename))
		}
		if err := s.store.DeleteBackup(b.ID); err == nil {
			removed++
		}
	}
	return removed
}

func (s *Server) handleGetBackupRetention(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"keep_count": s.backupKeepCount(),
		"destinations": map[string]any{
			"local": map[string]any{"path": s.backupsDir(), "ready": true},
		},
	})
}

func (s *Server) handleUpdateBackupRetention(w http.ResponseWriter, r *http.Request) {
	var req struct {
		KeepCount int `json:"keep_count"`
	}
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.KeepCount < 0 || req.KeepCount > 365 {
		s.fail(w, http.StatusBadRequest, "keep_count must be between 0 (disabled) and 365")
		return
	}
	if err := s.store.SetSetting(backupKeepCountSetting, strconv.Itoa(req.KeepCount)); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not save the retention setting.")
		return
	}
	s.audit(r, "backup.retention", "backups", "success", "keep "+strconv.Itoa(req.KeepCount)+" per kind")
	pruned := 0
	if req.KeepCount > 0 {
		pruned = s.pruneBackupsByCount(req.KeepCount)
	}
	writeJSON(w, http.StatusOK, map[string]any{"keep_count": req.KeepCount, "pruned": pruned})
}

// backupDestinationsView summarises where backups can go (local disk + the configured off-site target).
func (s *Server) backupDestinationsView() map[string]any {
	cfg, _ := s.remoteBackupConfig()
	out := []map[string]any{}
	items, _ := s.store.ListBackups()
	localSize := int64(0)
	localCount := 0
	for _, b := range items {
		localCount++
		localSize += b.Size
	}
	out = append(out, map[string]any{
		"id": "local", "kind": "local", "name": "This server", "ready": true,
		"detail": s.backupsDir(), "backups": localCount, "size": localSize,
	})
	if cfg.Type != "" {
		kind := "sftp"
		switch cfg.Type {
		case "s3":
			kind = "s3"
		case "webdav":
			kind = "webdav"
		}
		name := cfg.Bucket
		if name == "" {
			name = cfg.URL
		}
		out = append(out, map[string]any{
			"id": "offsite", "kind": kind, "name": name, "ready": true,
			"detail": cfg.Prefix, "encrypted": cfg.Encrypt,
		})
	}
	return map[string]any{"items": out, "local_path": s.backupsDir(), "offsite_configured": cfg.Type != ""}
}

func (s *Server) handleBackupDestinations(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.backupDestinationsView())
}

var _ = store.Backup{}
