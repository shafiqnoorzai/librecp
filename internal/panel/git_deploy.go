package panel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/store"
	"github.com/shafiqnoorzai/librecp/internal/system"
)

var gitBranchRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)
var gitSSHRe = regexp.MustCompile(`^git@[A-Za-z0-9.-]+:[A-Za-z0-9._/~-]+$`)

func validateGitRepo(repo string) (string, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" || len(repo) > 500 || strings.ContainsAny(repo, " \t\r\n\x00") || strings.HasPrefix(repo, "-") {
		return "", errors.New("enter a valid Git repository URL (https://, ssh:// or git@host:path)")
	}
	if gitSSHRe.MatchString(repo) {
		return repo, nil
	}
	u, err := url.Parse(repo)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "ssh") || u.Host == "" {
		return "", errors.New("repository URL must start with https://, http://, ssh:// or git@host:path")
	}
	// Never put HTTP deploy tokens in remote URLs: Git persists the origin URL
	// in .git/config, which lives inside the website document root. Use an SSH
	// deploy key for private repositories instead.
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("repository URLs must not contain query parameters or fragments")
	}
	if (u.Scheme == "https" || u.Scheme == "http") && u.User != nil {
		return "", errors.New("do not embed credentials in repository URLs; configure an SSH deploy key for private repositories")
	}
	if u.Scheme == "ssh" && u.User != nil {
		if _, hasPass := u.User.Password(); hasPass {
			return "", errors.New("SSH repository URLs must not contain a password; configure an SSH deploy key")
		}
	}
	return repo, nil
}

func validateGitBranch(b string) (string, error) {
	b = strings.TrimSpace(b)
	if b == "" {
		b = "main"
	}
	if !gitBranchRe.MatchString(b) || strings.Contains(b, "..") || strings.HasPrefix(b, "-") || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") {
		return "", errors.New("branch name may contain letters, digits, dot, underscore, slash and dash")
	}
	return b, nil
}

func (s *Server) gitSite(r *http.Request) (store.Site, error) {
	id, err := strconvParseID(r.PathValue("id"))
	if err != nil {
		return store.Site{}, appError(http.StatusNotFound, "Website not found.")
	}
	site, err := s.store.SiteByID(id)
	if err != nil {
		return store.Site{}, appError(http.StatusNotFound, "Website not found.")
	}
	if site.Type == "proxy" {
		return site, appError(http.StatusBadRequest, "Git deployment is only available for static and PHP websites.")
	}
	if strings.TrimSpace(site.RootPath) == "" {
		return site, appError(http.StatusBadRequest, "This website has no document root.")
	}
	return site, nil
}

func (s *Server) runGit(ctx context.Context, root string, args ...string) (string, string, error) {
	if _, err := s.runner.LookPath("git"); err != nil {
		return "", "", errors.New("git is not installed on this server (install the git package first)")
	}
	full := append([]string{"-C", root}, args...)
	cctx, cancel := system.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	out, stderr, err := s.runner.Run(cctx, "", []string{"GIT_TERMINAL_PROMPT=0"}, "git", full...)
	return string(out), string(stderr), err
}

// publicGitDeploy removes embedded URL credentials before a deployment record
// is returned to a browser or API client.
func publicGitDeploy(cfg store.GitDeploy) store.GitDeploy {
	u, err := url.Parse(cfg.RepoURL)
	if err != nil {
		cfg.RepoURL = ""
		return cfg
	}
	if u.User != nil {
		u.User = nil
	}
	// Query strings and fragments are not part of a supported Git remote
	// configuration and may contain credentials in legacy records.
	u.RawQuery = ""
	u.Fragment = ""
	cfg.RepoURL = u.String()
	return cfg
}

func redactGitCredentials(message, repo string) string {
	safe := publicGitDeploy(store.GitDeploy{RepoURL: repo}).RepoURL
	message = strings.ReplaceAll(message, repo, safe)
	if u, err := url.Parse(repo); err == nil && u.User != nil {
		message = strings.ReplaceAll(message, u.User.String(), "[redacted]")
	}
	return message
}

func (s *Server) handleGetGitDeploy(w http.ResponseWriter, r *http.Request) {
	site, err := s.gitSite(r)
	if err != nil {
		s.failApp(w, err)
		return
	}
	cfg, err := s.store.GetGitDeploy(site.ID)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load Git settings.")
		return
	}
	hasGit := false
	if fi, err := os.Stat(filepath.Join(site.RootPath, ".git")); err == nil && fi.IsDir() {
		hasGit = true
	}
	writeJSON(w, http.StatusOK, map[string]any{"site_id": site.ID, "domain": site.Domain, "root_path": site.RootPath, "has_git": hasGit, "deploy": publicGitDeploy(cfg)})
}

type gitConfigRequest struct {
	RepoURL string `json:"repo_url"`
	Branch  string `json:"branch"`
}

func (s *Server) handleUpdateGitDeploy(w http.ResponseWriter, r *http.Request) {
	site, err := s.gitSite(r)
	if err != nil {
		s.failApp(w, err)
		return
	}
	var req gitConfigRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	repo, err := validateGitRepo(req.RepoURL)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	branch, err := validateGitBranch(req.Branch)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, _ := s.store.GetGitDeploy(site.ID)
	cfg.SiteID = site.ID
	cfg.RepoURL = repo
	cfg.Branch = branch
	if err := s.store.SaveGitDeploy(cfg); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not save Git deployment settings.")
		return
	}
	s.audit(r, "site.git_config", site.Domain, "success", "Git repo configured for branch "+branch)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deploy": publicGitDeploy(cfg), "message": "Git deployment settings saved."})
}

func (s *Server) handleDeployGit(w http.ResponseWriter, r *http.Request) {
	site, err := s.gitSite(r)
	if err != nil {
		s.failApp(w, err)
		return
	}
	cfg, err := s.store.GetGitDeploy(site.ID)
	if err != nil || cfg.RepoURL == "" {
		s.fail(w, http.StatusBadRequest, "Configure a repository URL and branch first.")
		return
	}
	repo, err := validateGitRepo(cfg.RepoURL)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	branch, err := validateGitBranch(cfg.Branch)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	root := filepath.Clean(site.RootPath)
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		s.fail(w, http.StatusBadRequest, "The website document root is not a regular directory.")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	hasGit := false
	if fi, err := os.Stat(filepath.Join(root, ".git")); err == nil && fi.IsDir() {
		hasGit = true
	}
	failDeploy := func(msg string) {
		msg = redactGitCredentials(msg, repo)
		cfg.LastStatus = "failed"
		cfg.LastDetail = msg
		cfg.LastDeployedAt = time.Now().Unix()
		_ = s.store.SaveGitDeploy(cfg)
		s.audit(r, "site.git_deploy", site.Domain, "failed", msg)
		s.fail(w, http.StatusBadGateway, msg)
	}
	if !hasGit {
		entries, _ := os.ReadDir(root)
		if len(entries) > 0 {
			s.fail(w, http.StatusBadRequest, "Document root must be empty for the first Git deploy. Back up or clear existing files first.")
			return
		}
		out, stderr, err := s.runGit(ctx, root, "clone", "--depth", "1", "--branch", branch, "--", repo, ".")
		if err != nil {
			msg := "git clone failed: " + strings.TrimSpace(stderr)
			if strings.TrimSpace(out) != "" {
				msg += " " + strings.TrimSpace(out)
			}
			failDeploy(msg)
			return
		}
	} else {
		curCommit := ""
		if out, _, err := s.runGit(ctx, root, "rev-parse", "--short", "HEAD"); err == nil {
			curCommit = strings.TrimSpace(out)
		}
		if _, err := s.createGitReleaseSnapshot(site, curCommit, branch, "before_deploy"); err != nil {
			failDeploy("could not save a snapshot of the current files before deploying: " + err.Error())
			return
		}
		if _, stderr, err := s.runGit(ctx, root, "remote", "set-url", "origin", repo); err != nil {
			if _, stderr2, err2 := s.runGit(ctx, root, "remote", "add", "origin", repo); err2 != nil {
				failDeploy("could not configure origin remote: " + strings.TrimSpace(stderr) + " " + strings.TrimSpace(stderr2))
				return
			}
		}
		if _, stderr, err := s.runGit(ctx, root, "fetch", "--depth", "1", "origin", branch); err != nil {
			failDeploy("git fetch failed: " + strings.TrimSpace(stderr))
			return
		}
		if _, stderr, err := s.runGit(ctx, root, "reset", "--hard", "FETCH_HEAD"); err != nil {
			failDeploy("git reset failed: " + strings.TrimSpace(stderr))
			return
		}
	}
	commit := ""
	if out, _, err := s.runGit(ctx, root, "rev-parse", "--short", "HEAD"); err == nil {
		commit = strings.TrimSpace(out)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		if err := chownTree(root, int(st.Uid), int(st.Gid)); err != nil {
			failDeploy("files deployed, but setting ownership failed: " + err.Error())
			return
		}
	}
	detail := "Deployed branch " + branch
	if commit != "" {
		detail += " at " + commit
	}
	release, snapErr := s.createGitReleaseSnapshot(site, commit, branch, "deploy")
	var relID int64
	if snapErr != nil {
		detail += " (release snapshot failed: " + snapErr.Error() + ")"
	} else {
		relID = release.ID
		s.pruneGitReleases(site.ID)
	}
	cfg.LastCommit = commit
	cfg.LastStatus = "success"
	cfg.LastDetail = detail
	cfg.LastDeployedAt = time.Now().Unix()
	_ = s.store.SaveGitDeploy(cfg)
	s.audit(r, "site.git_deploy", site.Domain, "success", cfg.LastDetail)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "commit": commit, "release_id": relID, "deploy": publicGitDeploy(cfg), "message": "Deployed from Git: " + cfg.LastDetail})
}

func strconvParseID(s string) (int64, error) {
	var id int64
	_, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &id)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid id")
	}
	return id, nil
}
