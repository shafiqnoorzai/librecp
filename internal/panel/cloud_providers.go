package panel

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/shafiqnoorzai/vpsdeck/internal/integrations"
)

const cloudProviderKeyPrefix = "cloud_provider_token_"

func (s *Server) cloudProviderView(ctx context.Context, info integrations.CloudProviderInfo) map[string]any {
	token, _ := s.store.GetSetting(cloudProviderKeyPrefix + info.ID)
	out := map[string]any{
		"id": info.ID, "name": info.Name, "token_hint": info.TokenHint, "token_url": info.TokenURL, "console_url": info.ConsoleURL,
		"configured": strings.TrimSpace(token) != "", "servers": []integrations.CloudServer{},
	}
	if strings.TrimSpace(token) == "" {
		return out
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	servers, err := integrations.NewCloudAPI(info.ID, token).ListServers(cctx)
	if err != nil {
		out["error"] = err.Error()
		return out
	}
	out["servers"] = servers
	return out
}

func (s *Server) handleListCloudProviders(w http.ResponseWriter, r *http.Request) {
	infos := integrations.GenericCloudProviders()
	views := make([]map[string]any, len(infos))
	var wg sync.WaitGroup
	for i, info := range infos {
		wg.Add(1)
		go func(i int, info integrations.CloudProviderInfo) {
			defer wg.Done()
			views[i] = s.cloudProviderView(r.Context(), info)
		}(i, info)
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"providers": views})
}

type cloudProviderConnectRequest struct {
	Token      string `json:"token"`
	ClearToken bool   `json:"clear_token"`
}

func cloudProviderInfo(id string) (integrations.CloudProviderInfo, bool) {
	for _, p := range integrations.GenericCloudProviders() {
		if p.ID == id {
			return p, true
		}
	}
	return integrations.CloudProviderInfo{}, false
}

func (s *Server) handleUpdateCloudProvider(w http.ResponseWriter, r *http.Request) {
	provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	info, ok := cloudProviderInfo(provider)
	if !ok {
		s.fail(w, http.StatusBadRequest, "Unknown cloud provider.")
		return
	}
	var req cloudProviderConnectRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.ClearToken {
		_ = s.store.SetSetting(cloudProviderKeyPrefix+provider, "")
		s.audit(r, "cloud.disconnect", info.Name, "success", "Disconnected provider token")
		writeJSON(w, http.StatusOK, s.cloudProviderView(r.Context(), info))
		return
	}
	tok := strings.TrimSpace(req.Token)
	if tok == "" {
		s.fail(w, http.StatusBadRequest, "Enter an API token.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	servers, err := integrations.NewCloudAPI(provider, tok).ListServers(ctx)
	if err != nil {
		s.audit(r, "cloud.connect", info.Name, "failed", err.Error())
		s.fail(w, http.StatusBadRequest, "Token check failed: "+err.Error())
		return
	}
	if err := s.store.SetSetting(cloudProviderKeyPrefix+provider, tok); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not save the provider token.")
		return
	}
	s.audit(r, "cloud.connect", info.Name, "success", "Connected API token")
	view := s.cloudProviderView(ctx, info)
	view["servers"] = servers
	writeJSON(w, http.StatusOK, view)
}

type cloudServerActionRequest struct {
	Action string `json:"action"`
}

func (s *Server) handleCloudServerAction(w http.ResponseWriter, r *http.Request) {
	provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	info, ok := cloudProviderInfo(provider)
	if !ok {
		s.fail(w, http.StatusBadRequest, "Unknown cloud provider.")
		return
	}
	id := r.PathValue("id")
	var req cloudServerActionRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	if req.Action != "start" && req.Action != "stop" && req.Action != "reboot" {
		s.fail(w, http.StatusBadRequest, "Action must be start, stop or reboot.")
		return
	}
	token, _ := s.store.GetSetting(cloudProviderKeyPrefix + provider)
	if strings.TrimSpace(token) == "" {
		s.fail(w, http.StatusBadRequest, info.Name+" is not connected. Add an API token first.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := integrations.NewCloudAPI(provider, token).CloudServerAction(ctx, id, req.Action); err != nil {
		s.audit(r, "cloud.server_action", provider+"/"+id, "failed", req.Action+": "+err.Error())
		s.fail(w, http.StatusBadGateway, err.Error())
		return
	}
	s.audit(r, "cloud.server_action", provider+"/"+id, "success", "Server action: "+req.Action)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Server " + req.Action + " requested."})
}
