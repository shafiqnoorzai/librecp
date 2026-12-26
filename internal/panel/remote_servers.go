package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/shafiqnoorzai/vpsdeck/internal/config"
	"github.com/shafiqnoorzai/vpsdeck/internal/store"
	"github.com/shafiqnoorzai/vpsdeck/internal/system"
)

type remoteMetrics struct {
	Hostname      string  `json:"hostname,omitempty"`
	CPUCores      int     `json:"cpu_cores,omitempty"`
	CPU           float64 `json:"cpu,omitempty"`
	MemoryPercent float64 `json:"memory_percent,omitempty"`
	SwapPercent   float64 `json:"swap_percent,omitempty"`
	DiskPercent   float64 `json:"disk_percent,omitempty"`
	Load1         float64 `json:"load1,omitempty"`
	Uptime        uint64  `json:"uptime,omitempty"`
}

func validateRemoteServerURL(raw string) (string, error) {
	raw = strings.TrimSpace(strings.TrimRight(raw, "/"))
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("server URL must be a valid http:// or https:// URL")
	}
	if u.User != nil {
		return "", fmt.Errorf("do not embed credentials in the server URL; use an API token instead")
	}
	return raw, nil
}

func (s *Server) handleListRemoteServers(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListRemoteServers()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load remote servers.")
		return
	}
	host := system.GetHostInfo()
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"local": map[string]any{"hostname": host.Hostname, "version": config.Version, "cpu_cores": host.CPUCores, "load1": host.Load1, "memory_percent": host.MemoryUsage, "disk_percent": host.DiskUsage, "uptime": host.Uptime},
	})
}

type remoteServerRequest struct {
	Name       string `json:"name"`
	URL        string `json:"url"`
	Token      string `json:"token"`
	ClearToken bool   `json:"clear_token"`
}

func (s *Server) handleCreateRemoteServer(w http.ResponseWriter, r *http.Request) {
	var req remoteServerRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 80 {
		s.fail(w, http.StatusBadRequest, "Enter a server name up to 80 characters.")
		return
	}
	u, err := validateRemoteServerURL(req.URL)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	srv, err := s.store.CreateRemoteServer(store.RemoteServer{Name: name, URL: u, Token: strings.TrimSpace(req.Token)})
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not save the server.")
		return
	}
	s.audit(r, "remote.create", name, "success", "Added remote server "+u)
	checked, _ := s.checkRemoteServer(r.Context(), srv)
	writeJSON(w, http.StatusCreated, checked)
}

func (s *Server) handleUpdateRemoteServer(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Server not found.")
		return
	}
	existing, err := s.store.RemoteServerByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Server not found.")
		return
	}
	var req remoteServerRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 80 {
		s.fail(w, http.StatusBadRequest, "Enter a server name up to 80 characters.")
		return
	}
	u, err := validateRemoteServerURL(req.URL)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	existing.Name, existing.URL = name, u
	if req.ClearToken {
		existing.Token = ""
	} else if strings.TrimSpace(req.Token) != "" {
		existing.Token = strings.TrimSpace(req.Token)
	}
	if err := s.store.UpdateRemoteServer(existing); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not update the server.")
		return
	}
	existing.HasToken = existing.Token != ""
	s.audit(r, "remote.update", name, "success", "Updated remote server")
	writeJSON(w, http.StatusOK, existing)
}

func (s *Server) handleDeleteRemoteServer(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Server not found.")
		return
	}
	srv, err := s.store.RemoteServerByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Server not found.")
		return
	}
	if err := s.store.DeleteRemoteServer(id); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not delete the server.")
		return
	}
	s.audit(r, "remote.delete", srv.Name, "success", "Removed remote server")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Remote server removed."})
}

func remoteHTTPGet(ctx context.Context, client *http.Client, url, token string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "VPSDeck-remote")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, body, nil
}

func (s *Server) checkRemoteServer(parent context.Context, srv store.RemoteServer) (store.RemoteServer, error) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 15 * time.Second}
	now := time.Now().Unix()
	status, version, detail, metrics := "offline", "", "", remoteMetrics{}
	code, body, err := remoteHTTPGet(ctx, client, srv.URL+"/api/health", "")
	if err != nil {
		detail = "health check failed: " + err.Error()
	} else if code != 200 {
		detail = fmt.Sprintf("health check returned HTTP %d", code)
	} else {
		var h struct {
			Status  string `json:"status"`
			Version string `json:"version"`
		}
		_ = json.Unmarshal(body, &h)
		version = h.Version
		if h.Status == "ok" {
			status = "online"
			if srv.Token == "" {
				detail = "Health OK (no API token — metrics unavailable)"
			} else {
				code2, body2, err2 := remoteHTTPGet(ctx, client, srv.URL+"/api/dashboard", srv.Token)
				if err2 != nil {
					status = "degraded"
					detail = "Health OK, dashboard failed: " + err2.Error()
				} else if code2 != 200 {
					status = "degraded"
					detail = fmt.Sprintf("Health OK, dashboard returned HTTP %d (check API token/role)", code2)
				} else {
					var d struct {
						Host struct {
							Hostname string  `json:"hostname"`
							CPUCores int     `json:"cpu_cores"`
							Load1    float64 `json:"load1"`
							Uptime   uint64  `json:"uptime"`
						} `json:"host"`
						Metrics struct {
							CPU    float64 `json:"cpu"`
							Memory float64 `json:"memory"`
							Disk   float64 `json:"disk"`
						} `json:"metrics"`
						Usage struct {
							MemoryPercent float64 `json:"memory_percent"`
							SwapPercent   float64 `json:"swap_percent"`
							DiskPercent   float64 `json:"disk_percent"`
							Load1         float64 `json:"load1"`
						} `json:"usage"`
					}
					if json.Unmarshal(body2, &d) == nil {
						metrics = remoteMetrics{
							Hostname: d.Host.Hostname, CPUCores: d.Host.CPUCores, CPU: d.Metrics.CPU,
							MemoryPercent: d.Usage.MemoryPercent, SwapPercent: d.Usage.SwapPercent, DiskPercent: d.Usage.DiskPercent,
							Load1: d.Usage.Load1, Uptime: d.Host.Uptime,
						}
						if metrics.MemoryPercent == 0 {
							metrics.MemoryPercent = d.Metrics.Memory
						}
						if metrics.DiskPercent == 0 {
							metrics.DiskPercent = d.Metrics.Disk
						}
						if metrics.CPUCores == 0 {
							metrics.CPUCores = d.Host.CPUCores
						}
						if metrics.Load1 == 0 {
							metrics.Load1 = d.Host.Load1
						}
						detail = "Online"
					} else {
						status = "degraded"
						detail = "Dashboard response could not be parsed"
					}
				}
			}
		} else {
			detail = "health endpoint reported status " + h.Status
		}
	}
	mjson, _ := json.Marshal(metrics)
	_ = s.store.UpdateRemoteServerStatus(srv.ID, now, status, version, detail, string(mjson))
	srv.LastCheckedAt, srv.LastStatus, srv.LastVersion, srv.LastDetail, srv.LastMetrics = now, status, version, detail, string(mjson)
	return srv, nil
}

func (s *Server) handleCheckRemoteServer(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Server not found.")
		return
	}
	srv, err := s.store.RemoteServerByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Server not found.")
		return
	}
	checked, _ := s.checkRemoteServer(r.Context(), srv)
	s.audit(r, "remote.check", checked.Name, checked.LastStatus, checked.LastDetail)
	writeJSON(w, http.StatusOK, checked)
}

func (s *Server) handleCheckAllRemoteServers(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListRemoteServers()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load remote servers.")
		return
	}
	updated := make([]store.RemoteServer, 0, len(items))
	for _, srv := range items {
		checked, _ := s.checkRemoteServer(r.Context(), srv)
		updated = append(updated, checked)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": updated})
}
