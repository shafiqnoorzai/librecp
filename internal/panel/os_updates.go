package panel

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/store"
	"github.com/shafiqnoorzai/librecp/internal/system"
)

const (
	osProtectedServicesSetting = "os_protected_services"
	osUpdatesCheckedAtSetting  = "os_updates_checked_at"
)

var aptUpgradableFromRe = regexp.MustCompile(`\[upgradable from: ([^\]]+)\]`)

// parseAptUpgradable parses `apt list --upgradable` output (LC_ALL=C).
func parseAptUpgradable(out string) []store.OSUpdate {
	list := []store.OSUpdate{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Listing") || strings.HasPrefix(line, "WARNING") || strings.HasPrefix(line, "N:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.Contains(fields[0], "/") {
			continue
		}
		parts := strings.SplitN(fields[0], "/", 2)
		u := store.OSUpdate{Package: parts[0], Candidate: fields[1]}
		repo := strings.ToLower(parts[1])
		u.Security = strings.Contains(repo, "security")
		if m := aptUpgradableFromRe.FindStringSubmatch(line); m != nil {
			u.Installed = m[1]
		}
		if u.Package == "" {
			continue
		}
		list = append(list, u)
	}
	return list
}

// checkOSUpdates refreshes the package lists and stores the upgradable packages.
func (s *Server) checkOSUpdates(ctx context.Context) ([]store.OSUpdate, error) {
	if _, err := s.runner.LookPath("apt-get"); err != nil {
		return nil, fmt.Errorf("apt-get is not available on this server; LibreCP OS updates target Debian and Ubuntu")
	}
	cctx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	env := []string{"DEBIAN_FRONTEND=noninteractive", "LC_ALL=C"}
	// Best effort refresh of the package lists; a stale cache still lists what it knows.
	_, _, _ = s.runner.Run(cctx, "", env, "apt-get", "update", "-qq")
	out, stderr, err := s.runner.Run(cctx, "", []string{"LC_ALL=C"}, "apt", "list", "--upgradable")
	if err != nil {
		return nil, fmt.Errorf("%s", system.CommandError("apt list --upgradable", stderr, err))
	}
	list := parseAptUpgradable(string(out))
	checkedAt := s.nowTime().Unix()
	if err := s.store.ReplaceOSUpdates(list, checkedAt); err != nil {
		return nil, err
	}
	_ = s.store.SetSetting(osUpdatesCheckedAtSetting, strconv.FormatInt(checkedAt, 10))
	return list, nil
}

// protectedServices returns the operator's protected service names.
func (s *Server) protectedServices() []string {
	raw, _ := s.store.GetSetting(osProtectedServicesSetting)
	out := []string{}
	seen := map[string]bool{}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }) {
		name := strings.ToLower(strings.TrimSpace(part))
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// packageProtected reports whether upgrading pkg could restart one of the
// protected services (matched by service name prefix, e.g. postgresql protects
// postgresql-16 and postgresql@16-main).
func packageProtected(pkg string, protected []string) string {
	p := strings.ToLower(pkg)
	for _, svc := range protected {
		base := strings.TrimSuffix(strings.ToLower(svc), ".service")
		base = strings.TrimSuffix(base, "@")
		if base == "" {
			continue
		}
		if p == base || strings.HasPrefix(p, base+"-") || strings.HasPrefix(p, base+"_") || strings.HasPrefix(p, base) {
			return svc
		}
	}
	return ""
}

func (s *Server) osUpdatesView() map[string]any {
	items, _ := s.store.ListOSUpdates()
	checkedAt, _ := s.store.GetSetting(osUpdatesCheckedAtSetting)
	checkedUnix, _ := strconv.ParseInt(checkedAt, 10, 64)
	runs, _ := s.store.ListOSUpdateRuns(20)
	return map[string]any{
		"items": items, "checked_at": checkedUnix, "runs": runs,
		"busy": s.osUpdateBus.Load(), "protected_services": s.protectedServices(),
	}
}

func (s *Server) handleGetOSUpdates(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.osUpdatesView())
}

func (s *Server) handleCheckOSUpdates(w http.ResponseWriter, r *http.Request) {
	if _, err := s.checkOSUpdates(r.Context()); err != nil {
		s.fail(w, http.StatusBadGateway, err.Error())
		return
	}
	s.audit(r, "os_updates.check", "system packages", "success", "")
	writeJSON(w, http.StatusOK, s.osUpdatesView())
}

type osInstallRequest struct {
	Packages     []string `json:"packages"`
	All          bool     `json:"all"`
	SecurityOnly bool     `json:"security_only"`
	Confirm      bool     `json:"confirm"`
	Force        bool     `json:"force"`
}

func (s *Server) handleInstallOSUpdates(w http.ResponseWriter, r *http.Request) {
	var req osInstallRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.osUpdateBus.Load() {
		s.fail(w, http.StatusConflict, "An update install is already running. Wait for it to finish.")
		return
	}
	items, err := s.store.ListOSUpdates()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load the update list.")
		return
	}
	byName := map[string]store.OSUpdate{}
	for _, u := range items {
		byName[u.Package] = u
	}
	targets := []string{}
	if req.All || req.SecurityOnly {
		for _, u := range items {
			if req.SecurityOnly && !u.Security {
				continue
			}
			targets = append(targets, u.Package)
		}
	} else {
		for _, p := range req.Packages {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if _, ok := byName[p]; !ok {
				s.fail(w, http.StatusBadRequest, "Package is not in the waiting update list: "+p)
				return
			}
			targets = append(targets, p)
		}
	}
	if len(targets) == 0 {
		s.fail(w, http.StatusBadRequest, "Choose at least one package to install.")
		return
	}
	protected := s.protectedServices()
	blocked := []string{}
	for _, p := range targets {
		if svc := packageProtected(p, protected); svc != "" {
			blocked = append(blocked, p+" (may restart "+svc+")")
		} else if u := byName[p]; u.Held {
			blocked = append(blocked, p+" (held)")
		}
	}
	if len(blocked) > 0 && !req.Force {
		s.fail(w, http.StatusBadRequest, "These updates are protected or held: "+strings.Join(blocked, ", ")+". Send force: true to install them anyway.")
		return
	}
	if !req.Confirm {
		s.fail(w, http.StatusBadRequest, fmt.Sprintf("Set confirm to true to install %d update(s): %s", len(targets), strings.Join(targets, ", ")))
		return
	}
	s.osUpdateBus.Store(true)
	pkgsJSON := strings.Join(targets, ",")
	run, err := s.store.CreateOSUpdateRun("install", pkgsJSON, "Installing "+strconv.Itoa(len(targets))+" package(s)")
	if err != nil {
		s.osUpdateBus.Store(false)
		s.fail(w, http.StatusInternalServerError, "Could not record the update run.")
		return
	}
	s.audit(r, "os_updates.install", strings.Join(targets, ","), "success", "started")
	go s.runOSInstall(run.ID, targets)
	writeJSON(w, http.StatusAccepted, map[string]any{"run": run, "packages": targets})
}

// runOSInstall executes apt-get install for the chosen packages and records the result.
func (s *Server) runOSInstall(runID int64, packages []string) {
	defer s.osUpdateBus.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	args := append([]string{"install", "-y", "--only-upgrade"}, packages...)
	env := []string{"DEBIAN_FRONTEND=noninteractive", "LC_ALL=C"}
	out, stderr, err := s.runner.Run(ctx, "", env, "apt-get", args...)
	if err != nil {
		detail := strings.TrimSpace(string(stderr))
		if detail == "" {
			detail = err.Error()
		}
		if len(detail) > 2000 {
			detail = detail[len(detail)-2000:]
		}
		_ = s.store.FinishOSUpdateRun(runID, "failed", detail)
		s.notifyEvent("backup.failed", "OS update failed", "Installing system updates failed.\n\nPackages: "+strings.Join(packages, ", ")+"\n\n"+detail+"\n\nHost: "+hostnameForAlert())
		return
	}
	detail := lastLines(string(out), 15)
	if strings.TrimSpace(detail) == "" {
		detail = "Installed " + strconv.Itoa(len(packages)) + " package(s)."
	}
	_ = s.store.FinishOSUpdateRun(runID, "success", detail)
	cctx, ccancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer ccancel()
	if _, err := s.checkOSUpdates(cctx); err != nil {
		log.Printf("os updates: re-check after install: %v", err)
	}
}

func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func (s *Server) handleHoldOSUpdates(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Packages []string `json:"packages"`
		Hold     bool     `json:"hold"`
	}
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	pkgs := []string{}
	for _, p := range req.Packages {
		p = strings.TrimSpace(p)
		if p != "" && validPackageName(p) {
			pkgs = append(pkgs, p)
		}
	}
	if len(pkgs) == 0 {
		s.fail(w, http.StatusBadRequest, "Choose at least one package.")
		return
	}
	verb := "hold"
	if !req.Hold {
		verb = "unhold"
	}
	if _, err := s.runner.LookPath("apt-mark"); err != nil {
		s.fail(w, http.StatusBadGateway, "apt-mark is not available on this server.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	_, stderr, err := s.runner.Run(ctx, "", []string{"LC_ALL=C"}, "apt-mark", append([]string{verb}, pkgs...)...)
	if err != nil {
		s.fail(w, http.StatusBadGateway, system.CommandError("apt-mark "+verb, stderr, err))
		return
	}
	for _, p := range pkgs {
		_ = s.store.SetOSUpdateHeld(p, req.Hold)
	}
	s.audit(r, "os_updates."+verb, strings.Join(pkgs, ","), "success", "")
	writeJSON(w, http.StatusOK, s.osUpdatesView())
}

func validPackageName(p string) bool {
	if p == "" || len(p) > 100 {
		return false
	}
	for _, r := range p {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.' || r == '_' || r == ':') {
			return false
		}
	}
	return true
}

func (s *Server) handleOSUpdateSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		var req struct {
			ProtectedServices string `json:"protected_services"`
		}
		if err := decodeJSON(r, &req); err != nil {
			s.fail(w, http.StatusBadRequest, err.Error())
			return
		}
		cleaned := []string{}
		for _, p := range strings.FieldsFunc(req.ProtectedServices, func(r rune) bool { return r == ',' || r == '\n' || r == ' ' || r == '\t' }) {
			name := strings.ToLower(strings.TrimSpace(p))
			if name == "" {
				continue
			}
			if len(name) > 80 || !validPackageName(strings.TrimSuffix(name, ".service")) {
				s.fail(w, http.StatusBadRequest, "Invalid service name: "+p)
				return
			}
			cleaned = append(cleaned, name)
		}
		_ = s.store.SetSetting(osProtectedServicesSetting, strings.Join(cleaned, ", "))
		s.audit(r, "os_updates.settings", "protected services", "success", strings.Join(cleaned, ", "))
	}
	writeJSON(w, http.StatusOK, map[string]any{"protected_services": s.protectedServices()})
}

// StartOSUpdatesLoop checks for package updates at startup and every 6 hours.
func (s *Server) StartOSUpdatesLoop(ctx context.Context) {
	go func() {
		timer := time.NewTimer(45 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				cctx, cancel := context.WithTimeout(ctx, 150*time.Second)
				if _, err := s.checkOSUpdates(cctx); err != nil {
					log.Printf("os updates: %v", err)
				}
				cancel()
				timer.Reset(6 * time.Hour)
			}
		}
	}()
}
