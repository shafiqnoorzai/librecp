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
	req.PanelDomain = strings.ToLower(strings.TrimSpace(req.PanelDomain))
	if req.Name == "" || req.Region == "" || req.Size == "" || req.Image == "" || req.SSHKey == "" {
		s.fail(w, http.StatusBadRequest, "Name, region, size, OS image and SSH key are all required.")
		return
	}
	if req.PanelDomain != "" {
		d, derr := integrations.NormalizeDomain(req.PanelDomain)
		if derr != nil || !strings.Contains(d, ".") {
			s.fail(w, http.StatusBadRequest, "Panel domain must be a fully qualified domain such as panel.example.com.")
			return
		}
		req.PanelDomain = d
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	server, err := integrations.NewCloudAPI(provider, token).CreateServer(ctx, req)
	if err != nil {
		s.audit(r, "cloud.server_create", provider+"/"+req.Name, "failed", err.Error())
		s.fail(w, http.StatusBadGateway, "Could not create server: "+err.Error())
		return
	}
	detail := "Created " + req.Name + " in " + req.Region + " (" + req.Size + ")"
	if req.Bootstrap {
		detail += " with VPSDeck cloud-init bootstrap"
	}
	s.audit(r, "cloud.server_create", provider+"/"+server.ID, "success", detail)
	msg := "Server " + server.Name + " is being created at " + info.Name + "."
	if req.Bootstrap {
		msg += " VPSDeck will install automatically on first boot via cloud-init."
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "server": server, "message": msg})
}

func (s *Server) handleCloudAddSSHKey(w http.ResponseWriter, r *http.Request) {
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
	var req struct {
		Name      string `json:"name"`
		PublicKey string `json:"public_key"`
	}
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	key, err := integrations.NewCloudAPI(provider, token).AddSSHKey(ctx, req.Name, req.PublicKey)
	if err != nil {
		s.audit(r, "cloud.ssh_key", provider, "failed", err.Error())
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "cloud.ssh_key", provider+"/"+key.Label, "success", "Uploaded SSH key "+key.ID+" to "+info.Name)
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "key": key, "message": "SSH key added to " + info.Name + "."})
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
