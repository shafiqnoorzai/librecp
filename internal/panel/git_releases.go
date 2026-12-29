package panel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/store"
)

// gitReleaseKeep is how many release snapshots are kept per website.
const gitReleaseKeep = 10

var (
	gitReleaseArchiveRe = regexp.MustCompile(`^[A-Za-z0-9._-]+\.tar\.gz$`)
	gitReleaseTrimRe    = regexp.MustCompile(`[^A-Za-z0-9]+`)
)

func (s *Server) gitReleasesDir(siteID int64) string {
	return filepath.Join(s.cfg.DataDir, "git-releases", strconv.FormatInt(siteID, 10))
}

func gitCommitFilePart(commit string) string {
	c := gitReleaseTrimRe.ReplaceAllString(commit, "")
	if len(c) > 16 {
		c = c[:16]
	}
	if c == "" {
		c = "nogit"
	}
	return c
}

// createGitReleaseSnapshot archives a website's document root and records it
// as a release. kind is "deploy", "before_deploy" or "before_rollback".
func (s *Server) createGitReleaseSnapshot(site store.Site, commit, branch, kind string) (store.GitRelease, error) {
	root := filepath.Clean(site.RootPath)
	fi, err := os.Lstat(root)
	if err != nil {
		return store.GitRelease{}, fmt.Errorf("document root is not readable: %v", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return store.GitRelease{}, errors.New("document root is not a regular directory")
	}
	dir := s.gitReleasesDir(site.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return store.GitRelease{}, err
	}
	base := fmt.Sprintf("release-%s-%s", time.Now().UTC().Format("20060102-150405"), gitCommitFilePart(commit))
	filename := uniqueBackupName(dir, base, ".tar.gz")
	size, err := archiveSiteRoot(root, filepath.Join(dir, filename))
	if err != nil {
		return store.GitRelease{}, err
	}
	rel, err := s.store.CreateGitRelease(store.GitRelease{SiteID: site.ID, Commit: commit, Branch: branch, Kind: kind, Archive: filename, Size: size})
	if err != nil {
		_ = os.Remove(filepath.Join(dir, filename))
		return store.GitRelease{}, err
	}
	return rel, nil
}

// pruneGitReleases removes the oldest release snapshots beyond gitReleaseKeep.
func (s *Server) pruneGitReleases(siteID int64) {
	items, err := s.store.ListGitReleases(siteID)
	if err != nil || len(items) <= gitReleaseKeep {
		return
	}
	dir := s.gitReleasesDir(siteID)
	for _, rel := range items[gitReleaseKeep:] {
		if gitReleaseArchiveRe.MatchString(rel.Archive) {
			_ = os.Remove(filepath.Join(dir, rel.Archive))
		}
		_ = s.store.DeleteGitRelease(rel.ID)
	}
}

func (s *Server) handleListGitReleases(w http.ResponseWriter, r *http.Request) {
	site, err := s.gitSite(r)
	if err != nil {
		s.failApp(w, err)
		return
	}
	items, err := s.store.ListGitReleases(site.ID)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load Git releases.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "keep": gitReleaseKeep})
}

type gitRollbackRequest struct {
	ReleaseID int64 `json:"release_id"`
	Confirm   bool  `json:"confirm"`
}

func (s *Server) handleRollbackGit(w http.ResponseWriter, r *http.Request) {
	site, err := s.gitSite(r)
	if err != nil {
		s.failApp(w, err)
		return
	}
	var req gitRollbackRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if !req.Confirm {
		s.fail(w, http.StatusBadRequest, "Set confirm to true to roll back to this release.")
		return
	}
	if req.ReleaseID <= 0 {
		s.fail(w, http.StatusBadRequest, "Choose a release to roll back to.")
		return
	}
	rel, err := s.store.GitReleaseByID(req.ReleaseID, site.ID)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Release not found.")
		return
	}
	if !gitReleaseArchiveRe.MatchString(rel.Archive) {
		s.fail(w, http.StatusBadRequest, "Release archive name is invalid.")
		return
	}
	archive := filepath.Join(s.gitReleasesDir(site.ID), rel.Archive)
	if fi, err := os.Stat(archive); err != nil || !fi.Mode().IsRegular() {
		s.fail(w, http.StatusNotFound, "The release archive is missing from disk.")
		return
	}
	cfg, _ := s.store.GetGitDeploy(site.ID)
	// Snapshot the current files first so the rollback itself can be undone.
	curCommit := ""
	cctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	if out, _, err := s.runGit(cctx, filepath.Clean(site.RootPath), "rev-parse", "--short", "HEAD"); err == nil {
		curCommit = strings.TrimSpace(string(out))
	}
	cancel()
	safety, err := s.createGitReleaseSnapshot(site, curCommit, cfg.Branch, "before_rollback")
	if err != nil {
		s.audit(r, "site.git_rollback", site.Domain, "failed", "safety snapshot failed: "+err.Error())
		s.fail(w, http.StatusInternalServerError, "Could not save a safety snapshot of the current files, so the rollback was aborted: "+err.Error())
		return
	}
	if err := swapSiteRootFromArchive(archive, site); err != nil {
		s.audit(r, "site.git_rollback", site.Domain, "failed", err.Error())
		s.fail(w, http.StatusInternalServerError, "Rollback failed: "+err.Error())
		return
	}
	commit := rel.Commit
	if commit == "" {
		commit = "unknown"
	}
	cfg.SiteID = site.ID
	cfg.LastCommit = rel.Commit
	cfg.LastStatus = "success"
	cfg.LastDetail = fmt.Sprintf("Rolled back to release #%d (commit %s, %s)", rel.ID, commit, rel.Kind)
	cfg.LastDeployedAt = time.Now().Unix()
	_ = s.store.SaveGitDeploy(cfg)
	s.pruneGitReleases(site.ID)
	s.audit(r, "site.git_rollback", site.Domain, "success", fmt.Sprintf("Rolled back to release #%d (commit %s); safety release #%d", rel.ID, commit, safety.ID))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "release": rel, "safety_release": safety, "deploy": cfg,
		"message": fmt.Sprintf("Rolled back to release #%d (commit %s). The previous files were saved as release #%d.", rel.ID, commit, safety.ID),
	})
}
