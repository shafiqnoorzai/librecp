package panel

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/shafiqnoorzai/vpsdeck/internal/integrations"
	"github.com/shafiqnoorzai/vpsdeck/internal/store"
)

func (s *Server) handleOffsiteListFiles(w http.ResponseWriter, r *http.Request) {
	cfg, _ := s.remoteBackupConfig()
	if cfg.Type == "" {
		s.fail(w, http.StatusBadRequest, "Configure an off-site destination first.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	files, err := integrations.ListRemoteBackups(ctx, s.appHTTP, cfg)
	if err != nil {
		s.fail(w, http.StatusBadGateway, "Could not list off-site backups: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files, "provider": cfg.Type, "prefix": cfg.Prefix, "encrypted": cfg.Encrypt})
}

func (s *Server) handleOffsiteDownloadFile(w http.ResponseWriter, r *http.Request) {
	cfg, _ := s.remoteBackupConfig()
	if cfg.Type == "" {
		s.fail(w, http.StatusBadRequest, "Configure an off-site destination first.")
		return
	}
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		s.fail(w, http.StatusBadRequest, "Missing backup key.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	name, data, err := integrations.DownloadRemoteBackup(ctx, s.appHTTP, cfg, key)
	if err != nil {
		s.fail(w, http.StatusBadGateway, "Download failed: "+err.Error())
		return
	}
	s.audit(r, "backup.offsite_download", key, "success", "Downloaded remote backup "+name)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(name, `"`, "")+`"`)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	_, _ = w.Write(data)
}

var (
	siteBackupNameRe = regexp.MustCompile(`^site-(.+)-(\d{8}-\d{6})\.tar\.gz$`)
	dbBackupNameRe   = regexp.MustCompile(`^db-(mysql|postgres)-(.+)-(\d{8}-\d{6})\.sql$`)
)

type offsiteRestoreRequest struct {
	Key     string `json:"key"`
	Confirm bool   `json:"confirm"`
}

func (s *Server) handleOffsiteRestoreFile(w http.ResponseWriter, r *http.Request) {
	var req offsiteRestoreRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if !req.Confirm {
		s.fail(w, http.StatusBadRequest, "Set confirm to true to restore an off-site backup.")
		return
	}
	cfg, _ := s.remoteBackupConfig()
	if cfg.Type == "" {
		s.fail(w, http.StatusBadRequest, "Configure an off-site destination first.")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	name, data, err := integrations.DownloadRemoteBackup(ctx, s.appHTTP, cfg, req.Key)
	if err != nil {
		s.fail(w, http.StatusBadGateway, "Could not download remote backup: "+err.Error())
		return
	}
	if len(data) == 0 {
		s.fail(w, http.StatusBadRequest, "Remote backup is empty.")
		return
	}
	if err := os.MkdirAll(s.backupsDir(), 0o700); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not prepare backups directory.")
		return
	}
	tmp, err := os.CreateTemp(s.backupsDir(), "offsite-restore-*")
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not create temporary restore file.")
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		s.fail(w, http.StatusInternalServerError, "Could not write temporary restore file.")
		return
	}
	_ = tmp.Chmod(0o600)
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	auditFail := func(msg string) {
		s.audit(r, "backup.offsite_restore", req.Key, "failed", msg)
		s.fail(w, http.StatusUnprocessableEntity, msg)
	}
	switch {
	case strings.HasPrefix(name, "panel-") && strings.HasSuffix(name, ".tar.gz"):
		safety, restarting, err := s.stagePanelRestoreArchive(tmpPath)
		if err != nil {
			auditFail("Panel restore failed: " + err.Error())
			return
		}
		msg := "Panel restore staged. Restart VPSDeck to apply it."
		if restarting {
			msg = "Off-site panel snapshot restored; VPSDeck is restarting to apply it."
		}
		s.audit(r, "backup.offsite_restore", name, "success", "Restored panel snapshot from off-site; safety backup "+safety.Filename)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "kind": "panel", "restarting": restarting, "safety_backup": safety, "message": msg})
	case strings.HasPrefix(name, "site-") && strings.HasSuffix(name, ".tar.gz"):
		m := siteBackupNameRe.FindStringSubmatch(name)
		if m == nil {
			auditFail("Could not parse website backup filename " + name)
			return
		}
		domain := m[1]
		sites, err := s.store.ListSites()
		if err != nil {
			auditFail("Could not load websites.")
			return
		}
		var site *store.Site
		for i := range sites {
			if sites[i].Domain == domain && sites[i].Type != "proxy" {
				site = &sites[i]
				break
			}
		}
		if site == nil {
			auditFail("Website " + domain + " no longer exists.")
			return
		}
		safety, err := s.restoreSiteBackup(tmpPath, *site)
		if err != nil {
			auditFail("Website restore failed: " + err.Error())
			return
		}
		s.audit(r, "backup.offsite_restore", name, "success", "Restored "+domain+" from off-site; safety backup "+safety.Filename)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "kind": "site", "target": domain, "safety_backup": safety, "message": "Restored " + domain + " from off-site backup " + name + ". Safety backup: " + safety.Filename})
	case strings.HasPrefix(name, "db-") && strings.HasSuffix(name, ".sql"):
		m := dbBackupNameRe.FindStringSubmatch(name)
		if m == nil {
			auditFail("Could not parse database backup filename " + name)
			return
		}
		engine, database := m[1], m[2]
		if !integrations.IsValidIdentifier(database) {
			auditFail("Invalid database name in backup filename.")
			return
		}
		safety, serr := s.createDatabaseBackup(ctx, engine, database, true)
		if serr != nil {
			auditFail("Could not create safety dump before restore: " + serr.Error())
			return
		}
		if err := s.db.RestoreDatabase(ctx, engine, database, tmpPath); err != nil {
			auditFail("Database restore failed: " + err.Error() + " (safety dump " + safety.Filename + ")")
			return
		}
		s.audit(r, "backup.offsite_restore", name, "success", "Restored database "+engine+"/"+database+" from off-site; safety backup "+safety.Filename)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "kind": "database", "target": engine + "/" + database, "safety_backup": safety, "message": "Restored database " + database + " from off-site backup " + name + ". Safety dump: " + safety.Filename})
	default:
		auditFail("Unrecognized backup filename " + name + ". Download it instead and restore it manually.")
	}
}
