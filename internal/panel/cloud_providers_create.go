package panel

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/shafiqnoorzai/vpsdeck/internal/integrations"
)

func (s *Server) handleCloudProviderOptions(w http.ResponseWriter, r *http.Request) {
	provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	info, ok := cloudProviderInfo(provider)
	if !ok {
		s.fail(w, http.StatusBadRequest, "Unknown cloud provider.")
		return
	}
	token, _ := s.store.GetSetting(cloudProviderKeyPrefix + provider)
	if strings.TrimSpace(token) == "" {
		s.fail(w, http.StatusBadRequest, info.Name+" is not connected. Add an API token first.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	opts, err := integrations.NewCloudAPI(provider, token).Options(ctx)
	if err != nil {
		s.fail(w, http.StatusBadGateway, "Could not load "+info.Name+" options: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, opts)
}

func (s *Server) handleCloudCreateServer(w http.ResponseWriter, r *http.Request) {
	provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	info, ok := cloudProviderInfo(provider)
	if !ok {
		s.fail(w, http.StatusBadRequest, "Unknown cloud provider.")
		return
	}
	token, _ := s.store.GetSetting(cloudProviderKeyPrefix + provider)
	if strings.TrimSpace(token) == "" {
		s.fail(w, http.StatusBadRequest, info.Name+" is not connected. Add an API token first.")
		return
	}
	var req integrations.CloudCreateRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Region = strings.TrimSpace(req.Region)
	req.Size = strings.TrimSpace(req.Size)
	req.Image = strings.TrimSpace(req.Image)
	req.SSHKey = strings.TrimSpace(req.SSHKey)
	if req.Name == "" || req.Region == "" || req.Size == "" || req.Image == "" || req.SSHKey == "" {
		s.fail(w, http.StatusBadRequest, "Name, region, size, OS image and SSH key are all required.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	server, err := integrations.NewCloudAPI(provider, token).CreateServer(ctx, req)
	if err != nil {
		s.audit(r, "cloud.server_create", provider+"/"+req.Name, "failed", err.Error())
		s.fail(w, http.StatusBadGateway, "Could not create server: "+err.Error())
		return
	}
	s.audit(r, "cloud.server_create", provider+"/"+server.ID, "success", "Created "+req.Name+" in "+req.Region+" ("+req.Size+")")
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "server": server, "message": "Server " + server.Name + " is being created at " + info.Name + "."})
}

func (s *Server) handleCloudDeleteServer(w http.ResponseWriter, r *http.Request) {
	provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	info, ok := cloudProviderInfo(provider)
	if !ok {
		s.fail(w, http.StatusBadRequest, "Unknown cloud provider.")
		return
	}
	token, _ := s.store.GetSetting(cloudProviderKeyPrefix + provider)
	if strings.TrimSpace(token) == "" {
		s.fail(w, http.StatusBadRequest, info.Name+" is not connected. Add an API token first.")
		return
	}
	id := r.PathValue("id")
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if err := integrations.NewCloudAPI(provider, token).DeleteServer(ctx, id); err != nil {
		s.audit(r, "cloud.server_delete", provider+"/"+id, "failed", err.Error())
		s.fail(w, http.StatusBadGateway, "Could not delete server: "+err.Error())
		return
	}
	s.audit(r, "cloud.server_delete", provider+"/"+id, "success", "Deleted server at "+info.Name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Server deleted at " + info.Name + "."})
}
