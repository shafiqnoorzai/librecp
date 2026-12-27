package panel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/shafiqnoorzai/vpsdeck/internal/integrations"
)

func validCFRecordID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

const cloudflareTokenKey = "cloudflare_api_token"

func (s *Server) cloudflareClient() (*integrations.Cloudflare, error) {
	token, _ := s.store.GetSetting(cloudflareTokenKey)
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("Cloudflare is not connected. Add an API token first.")
	}
	return &integrations.Cloudflare{Token: strings.TrimSpace(token), BaseURL: strings.TrimSpace(os.Getenv("VPSDECK_CLOUDFLARE_API_URL")), Client: s.appHTTP}, nil
}

func (s *Server) handleGetCloudflare(w http.ResponseWriter, r *http.Request) {
	token, _ := s.store.GetSetting(cloudflareTokenKey)
	out := map[string]any{
		"configured": strings.TrimSpace(token) != "", "zones": []integrations.CFZone{},
		"auto_dns": s.cloudflareAutoDNSEnabled(), "auto_dns_proxied": s.cloudflareAutoDNSProxied(),
	}
	if strings.TrimSpace(token) == "" {
		writeJSON(w, http.StatusOK, out)
		return
	}
	cf, _ := s.cloudflareClient()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	zones, err := cf.ListZones(ctx)
	if err != nil {
		out["error"] = err.Error()
		writeJSON(w, http.StatusOK, out)
		return
	}
	out["zones"] = zones
	writeJSON(w, http.StatusOK, out)
}

type cloudflareConnectRequest struct {
	Token          string `json:"token"`
	ClearToken     bool   `json:"clear_token"`
	AutoDNS        *bool  `json:"auto_dns"`
	AutoDNSProxied *bool  `json:"auto_dns_proxied"`
}

func (s *Server) saveCloudflareAutoSettings(req cloudflareConnectRequest) {
	if req.AutoDNS != nil {
		val := "0"
		if *req.AutoDNS {
			val = "1"
		}
		_ = s.store.SetSetting(cloudflareAutoDNSKey, val)
	}
	if req.AutoDNSProxied != nil {
		val := "0"
		if *req.AutoDNSProxied {
			val = "1"
		}
		_ = s.store.SetSetting(cloudflareAutoProxiedKey, val)
	}
}

func (s *Server) handleUpdateCloudflare(w http.ResponseWriter, r *http.Request) {
	var req cloudflareConnectRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.saveCloudflareAutoSettings(req)
	if req.ClearToken {
		_ = s.store.SetSetting(cloudflareTokenKey, "")
		s.audit(r, "cloudflare.update", "Cloudflare", "success", "Disconnected Cloudflare")
		writeJSON(w, http.StatusOK, map[string]any{
			"configured": false, "zones": []integrations.CFZone{},
			"auto_dns": s.cloudflareAutoDNSEnabled(), "auto_dns_proxied": s.cloudflareAutoDNSProxied(),
		})
		return
	}
	tok := strings.TrimSpace(req.Token)
	if tok == "" {
		existing, _ := s.store.GetSetting(cloudflareTokenKey)
		if strings.TrimSpace(existing) != "" && (req.AutoDNS != nil || req.AutoDNSProxied != nil) {
			s.audit(r, "cloudflare.update", "Cloudflare DNS automation", "success", fmt.Sprintf("auto_dns=%v proxied=%v", s.cloudflareAutoDNSEnabled(), s.cloudflareAutoDNSProxied()))
			cf := &integrations.Cloudflare{Token: strings.TrimSpace(existing), BaseURL: strings.TrimSpace(os.Getenv("VPSDECK_CLOUDFLARE_API_URL")), Client: s.appHTTP}
			ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			defer cancel()
			zones, _ := cf.ListZones(ctx)
			if zones == nil {
				zones = []integrations.CFZone{}
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"configured": true, "zones": zones,
				"auto_dns": s.cloudflareAutoDNSEnabled(), "auto_dns_proxied": s.cloudflareAutoDNSProxied(),
			})
			return
		}
		s.fail(w, http.StatusBadRequest, "Enter a Cloudflare API token.")
		return
	}
	cf := &integrations.Cloudflare{Token: tok, BaseURL: strings.TrimSpace(os.Getenv("VPSDECK_CLOUDFLARE_API_URL")), Client: s.appHTTP}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	zones, err := cf.ListZones(ctx)
	if err != nil {
		s.fail(w, http.StatusBadRequest, "Token check failed: "+err.Error())
		return
	}
	if err := s.store.SetSetting(cloudflareTokenKey, tok); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not save the Cloudflare token.")
		return
	}
	s.audit(r, "cloudflare.update", "Cloudflare", "success", "Connected Cloudflare API token")
	writeJSON(w, http.StatusOK, map[string]any{
		"configured": true, "zones": zones,
		"auto_dns": s.cloudflareAutoDNSEnabled(), "auto_dns_proxied": s.cloudflareAutoDNSProxied(),
	})
}

func (s *Server) handleCloudflareRecords(w http.ResponseWriter, r *http.Request) {
	cf, err := s.cloudflareClient()
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	zone := r.PathValue("zone")
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	recs, err := cf.ListRecords(ctx, zone)
	if err != nil {
		s.fail(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"records": recs})
}

type cfRecordRequest struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	Proxied bool   `json:"proxied"`
}

func (s *Server) handleCloudflareCreateRecord(w http.ResponseWriter, r *http.Request) {
	cf, err := s.cloudflareClient()
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var req cfRecordRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Type = strings.ToUpper(strings.TrimSpace(req.Type))
	req.Name = strings.TrimSpace(req.Name)
	req.Content = strings.TrimSpace(req.Content)
	if req.Type != "A" && req.Type != "AAAA" && req.Type != "CNAME" && req.Type != "TXT" && req.Type != "MX" {
		s.fail(w, http.StatusBadRequest, "Record type must be A, AAAA, CNAME, TXT or MX.")
		return
	}
	if req.Name == "" || req.Content == "" || len(req.Name) > 255 || len(req.Content) > 2048 {
		s.fail(w, http.StatusBadRequest, "Enter a record name and content.")
		return
	}
	if req.TTL == 0 {
		req.TTL = 1
	}
	if req.TTL != 1 && (req.TTL < 30 || req.TTL > 86400) {
		s.fail(w, http.StatusBadRequest, "TTL must be 1 (auto) or between 30 and 86400 seconds.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	rec, err := cf.CreateRecord(ctx, r.PathValue("zone"), integrations.CFRecord{Type: req.Type, Name: req.Name, Content: req.Content, TTL: req.TTL, Proxied: req.Proxied && req.Type != "TXT" && req.Type != "MX"})
	if err != nil {
		s.fail(w, http.StatusBadGateway, err.Error())
		return
	}
	s.audit(r, "cloudflare.dns_create", req.Type+" "+req.Name, "success", "Created Cloudflare record -> "+req.Content)
	writeJSON(w, http.StatusCreated, rec)
}

func (s *Server) handleCloudflareUpdateRecord(w http.ResponseWriter, r *http.Request) {
	cf, err := s.cloudflareClient()
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var req cfRecordRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Type = strings.ToUpper(strings.TrimSpace(req.Type))
	req.Name = strings.TrimSpace(req.Name)
	req.Content = strings.TrimSpace(req.Content)
	if req.Type != "A" && req.Type != "AAAA" && req.Type != "CNAME" && req.Type != "TXT" && req.Type != "MX" {
		s.fail(w, http.StatusBadRequest, "Record type must be A, AAAA, CNAME, TXT or MX.")
		return
	}
	if req.Name == "" || req.Content == "" || len(req.Name) > 255 || len(req.Content) > 2048 {
		s.fail(w, http.StatusBadRequest, "Enter a record name and content.")
		return
	}
	if req.TTL == 0 {
		req.TTL = 1
	}
	if req.TTL != 1 && (req.TTL < 30 || req.TTL > 86400) {
		s.fail(w, http.StatusBadRequest, "TTL must be 1 (auto) or between 30 and 86400 seconds.")
		return
	}
	if !validCFRecordID(r.PathValue("record")) {
		s.fail(w, http.StatusBadRequest, "Invalid record id.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	rec, err := cf.UpdateRecord(ctx, r.PathValue("zone"), integrations.CFRecord{
		ID: r.PathValue("record"), Type: req.Type, Name: req.Name, Content: req.Content, TTL: req.TTL,
		Proxied: req.Proxied && req.Type != "TXT" && req.Type != "MX",
	})
	if err != nil {
		s.fail(w, http.StatusBadGateway, err.Error())
		return
	}
	s.audit(r, "cloudflare.dns_update", req.Type+" "+req.Name, "success", "Updated Cloudflare record -> "+req.Content)
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleCloudflareDeleteRecord(w http.ResponseWriter, r *http.Request) {
	cf, err := s.cloudflareClient()
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := cf.DeleteRecord(ctx, r.PathValue("zone"), r.PathValue("record")); err != nil {
		s.fail(w, http.StatusBadGateway, err.Error())
		return
	}
	s.audit(r, "cloudflare.dns_delete", r.PathValue("record"), "success", "Deleted Cloudflare DNS record")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "DNS record deleted."})
}

func (s *Server) handleCloudflareGetTLS(w http.ResponseWriter, r *http.Request) {
	cf, err := s.cloudflareClient()
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	tls, err := cf.GetTLS(ctx, r.PathValue("zone"))
	if err != nil {
		s.fail(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, tls)
}

type cfTLSRequest struct {
	SSLMode     string `json:"ssl_mode"`
	AlwaysHTTPS string `json:"always_https"`
}

func (s *Server) handleCloudflareSetTLS(w http.ResponseWriter, r *http.Request) {
	cf, err := s.cloudflareClient()
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var req cfTLSRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	req.SSLMode = strings.ToLower(strings.TrimSpace(req.SSLMode))
	req.AlwaysHTTPS = strings.ToLower(strings.TrimSpace(req.AlwaysHTTPS))
	if req.SSLMode != "off" && req.SSLMode != "flexible" && req.SSLMode != "full" && req.SSLMode != "strict" {
		s.fail(w, http.StatusBadRequest, "SSL mode must be off, flexible, full or strict.")
		return
	}
	if req.AlwaysHTTPS != "on" && req.AlwaysHTTPS != "off" {
		s.fail(w, http.StatusBadRequest, "Always HTTPS must be on or off.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := cf.SetTLS(ctx, r.PathValue("zone"), req.SSLMode, req.AlwaysHTTPS); err != nil {
		s.fail(w, http.StatusBadGateway, err.Error())
		return
	}
	s.audit(r, "cloudflare.tls", r.PathValue("zone"), "success", "SSL mode="+req.SSLMode+", always_https="+req.AlwaysHTTPS)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Cloudflare TLS settings updated."})
}
