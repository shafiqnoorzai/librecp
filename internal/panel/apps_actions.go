package panel

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/shafiqnoorzai/vpsdeck/internal/integrations"
	"github.com/shafiqnoorzai/vpsdeck/internal/store"
)

func (s *Server) composeAppInstall(r *http.Request) (store.AppInstall, integrations.AppDefinition, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return store.AppInstall{}, integrations.AppDefinition{}, appError(http.StatusNotFound, "Installed app not found.")
	}
	inst, err := s.store.AppInstallByID(id)
	if err != nil {
		return store.AppInstall{}, integrations.AppDefinition{}, appError(http.StatusNotFound, "Installed app not found.")
	}
	app, ok := integrations.AppByID(inst.AppID)
	if !ok || app.Kind != "compose" || strings.TrimSpace(inst.StackSlug) == "" {
		return inst, app, appError(http.StatusBadRequest, "Update, restart and logs are available for container apps deployed as managed VPSDeck stacks.")
	}
	return inst, app, nil
}

func (s *Server) handleAppUpdate(w http.ResponseWriter, r *http.Request) {
	inst, app, err := s.composeAppInstall(r)
	if err != nil {
		s.failApp(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	if err := s.docker.ComposeAction(ctx, inst.StackSlug, "pull"); err != nil {
		s.audit(r, "app.update", inst.Domain, "failed", err.Error())
		s.fail(w, http.StatusBadGateway, "Could not pull the latest image: "+err.Error())
		return
	}
	if err := s.docker.ComposeAction(ctx, inst.StackSlug, "up"); err != nil {
		s.audit(r, "app.update", inst.Domain, "failed", err.Error())
		s.fail(w, http.StatusBadGateway, "Image pulled, but recreating the app failed: "+err.Error())
		return
	}
	detail := fmt.Sprintf("Docker Compose · updated %s", time.Now().UTC().Format("2006-01-02 15:04 UTC"))
	_ = s.store.UpdateAppInstallStatus(inst.ID, "installed", detail)
	s.audit(r, "app.update", inst.Domain, "success", "Pulled latest image and recreated "+app.Name+" ("+inst.StackSlug+")")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "message": fmt.Sprintf("%s updated to the latest image. Volumes and data were kept.", app.Name),
	})
}

func (s *Server) handleAppRestart(w http.ResponseWriter, r *http.Request) {
	inst, app, err := s.composeAppInstall(r)
	if err != nil {
		s.failApp(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := s.docker.ComposeAction(ctx, inst.StackSlug, "restart"); err != nil {
		s.audit(r, "app.restart", inst.Domain, "failed", err.Error())
		s.fail(w, http.StatusBadGateway, "Could not restart the app: "+err.Error())
		return
	}
	s.audit(r, "app.restart", inst.Domain, "success", "Restarted "+app.Name+" ("+inst.StackSlug+")")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": app.Name + " restarted."})
}

func (s *Server) handleAppLogs(w http.ResponseWriter, r *http.Request) {
	inst, _, err := s.composeAppInstall(r)
	if err != nil {
		s.failApp(w, err)
		return
	}
	tail, _ := strconv.Atoi(r.URL.Query().Get("lines"))
	if tail <= 0 {
		tail = 200
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	logs, err := s.docker.ComposeLogs(ctx, inst.StackSlug, tail)
	if err != nil {
		s.fail(w, http.StatusBadGateway, "Could not read app logs: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs, "domain": inst.Domain, "stack": inst.StackSlug})
}

func (s *Server) failApp(w http.ResponseWriter, err error) {
	status, msg := appErrorStatus(err)
	s.fail(w, status, msg)
}
