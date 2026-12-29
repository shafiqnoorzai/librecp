package panel

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"
)

func requireAdminSession(w http.ResponseWriter, r *http.Request) bool {
	sess := sessionFrom(r)
	if sess == nil || (sess.User.Role != "admin" && sess.User.Role != "") {
		writeError(w, http.StatusForbidden, "Administrator access is required.")
		return false
	}
	return true
}

type panelRestartRequest struct {
	Confirm bool `json:"confirm"`
}

func (s *Server) handleRestartPanel(w http.ResponseWriter, r *http.Request) {
	if !requireAdminSession(w, r) {
		return
	}
	var req panelRestartRequest
	if err := decodeJSON(r, &req); err != nil || !req.Confirm {
		s.fail(w, http.StatusBadRequest, "Set confirm to true to restart the LibreCP panel.")
		return
	}
	if s.cfg.DryRun {
		s.audit(r, "server.restart_panel", "panel", "success", "Dry-run: panel restart simulated")
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "restarting": false, "dry_run": true,
			"message": "Dry-run mode: panel restart simulated (the panel was not restarted).",
		})
		return
	}
	if err := s.schedulePanelRestart(); err != nil {
		s.audit(r, "server.restart_panel", "panel", "failed", err.Error())
		s.fail(w, http.StatusInternalServerError, "Could not schedule a panel restart: "+err.Error())
		return
	}
	s.audit(r, "server.restart_panel", "panel", "success", "Panel restart scheduled (self re-exec)")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "restarting": true,
		"message": "LibreCP is restarting. Websites and other services are unaffected; the panel will be back in a few seconds.",
	})
}

type serverRebootRequest struct {
	Confirm string `json:"confirm"`
}

func (s *Server) handleServerReboot(w http.ResponseWriter, r *http.Request) {
	if !requireAdminSession(w, r) {
		return
	}
	var req serverRebootRequest
	if err := decodeJSON(r, &req); err != nil || !strings.EqualFold(strings.TrimSpace(req.Confirm), "REBOOT") {
		s.fail(w, http.StatusBadRequest, `Type REBOOT in confirm to reboot the whole server.`)
		return
	}
	if s.cfg.DryRun {
		s.audit(r, "server.reboot", "server", "success", "Dry-run: server reboot simulated")
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "restarting": false, "dry_run": true,
			"message": "Dry-run mode: server reboot simulated (the server was not rebooted).",
		})
		return
	}
	s.audit(r, "server.reboot", "server", "success", "Server reboot scheduled via systemctl reboot")
	// Delay slightly so the HTTP response and audit log are flushed before the host goes down.
	go func() {
		time.Sleep(1500 * time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, stderr, err := s.runner.Run(ctx, "", nil, "systemctl", "reboot"); err != nil {
			log.Printf("server reboot: systemctl reboot failed: %v: %s", err, strings.TrimSpace(string(stderr)))
		}
	}()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "restarting": true,
		"message": "Server reboot scheduled. All websites, databases, mail and containers will be offline until the server finishes booting.",
	})
}
