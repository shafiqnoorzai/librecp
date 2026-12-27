package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Cloudflare is a minimal Cloudflare API v4 client.
type Cloudflare struct {
	Token   string
	BaseURL string
	Client  *http.Client
}

type CFZone struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	NameServers []string `json:"name_servers,omitempty"`
}

type CFRecord struct {
	ID       string `json:"id,omitempty"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Content  string `json:"content"`
	TTL      int    `json:"ttl"`
	Proxied  bool   `json:"proxied"`
	Priority int    `json:"priority,omitempty"`
}

type CFTLS struct {
	SSLMode     string `json:"ssl_mode"`
	AlwaysHTTPS string `json:"always_https"`
}

func (c *Cloudflare) base() string {
	b := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if b == "" {
		b = "https://api.cloudflare.com/client/v4"
	}
	return b
}

func (c *Cloudflare) client() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}

func (c *Cloudflare) call(ctx context.Context, method, path string, body any, out any) error {
	if strings.TrimSpace(c.Token) == "" {
		return fmt.Errorf("Cloudflare API token is not configured")
	}
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base()+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "VPSDeck")
	resp, err := c.client().Do(req)
	if err != nil {
		return fmt.Errorf("Cloudflare API request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var env struct {
		Success bool `json:"success"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("Cloudflare returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if !env.Success || resp.StatusCode >= 400 {
		msgs := []string{}
		for _, e := range env.Errors {
			msgs = append(msgs, fmt.Sprintf("%s (code %d)", e.Message, e.Code))
		}
		if len(msgs) == 0 {
			msgs = append(msgs, fmt.Sprintf("HTTP %d", resp.StatusCode))
		}
		return fmt.Errorf("Cloudflare API error: %s", strings.Join(msgs, "; "))
	}
	if out != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return fmt.Errorf("Cloudflare response parse error: %w", err)
		}
	}
	return nil
}

func validCFID(id string) bool {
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

func (c *Cloudflare) ListZones(ctx context.Context) ([]CFZone, error) {
	var zones []CFZone
	if err := c.call(ctx, http.MethodGet, "/zones?per_page=50", nil, &zones); err != nil {
		return nil, err
	}
	return zones, nil
}

func (c *Cloudflare) ListRecords(ctx context.Context, zoneID string) ([]CFRecord, error) {
	if !validCFID(zoneID) {
		return nil, fmt.Errorf("invalid zone id")
	}
	var records []CFRecord
	if err := c.call(ctx, http.MethodGet, "/zones/"+zoneID+"/dns_records?per_page=100", nil, &records); err != nil {
		return nil, err
	}
	return records, nil
}

func (c *Cloudflare) CreateRecord(ctx context.Context, zoneID string, rec CFRecord) (CFRecord, error) {
	if !validCFID(zoneID) {
		return CFRecord{}, fmt.Errorf("invalid zone id")
	}
	if rec.TTL == 0 {
		rec.TTL = 1
	}
	var out CFRecord
	if err := c.call(ctx, http.MethodPost, "/zones/"+zoneID+"/dns_records", rec, &out); err != nil {
		return CFRecord{}, err
	}
	return out, nil
}

func (c *Cloudflare) UpdateRecord(ctx context.Context, zoneID string, rec CFRecord) (CFRecord, error) {
	if !validCFID(zoneID) || !validCFID(rec.ID) {
		return CFRecord{}, fmt.Errorf("invalid zone or record id")
	}
	if rec.TTL == 0 {
		rec.TTL = 1
	}
	payload := struct {
		Type     string `json:"type"`
		Name     string `json:"name"`
		Content  string `json:"content"`
		TTL      int    `json:"ttl"`
		Proxied  bool   `json:"proxied"`
		Priority int    `json:"priority,omitempty"`
	}{rec.Type, rec.Name, rec.Content, rec.TTL, rec.Proxied, rec.Priority}
	var out CFRecord
	if err := c.call(ctx, http.MethodPatch, "/zones/"+zoneID+"/dns_records/"+rec.ID, payload, &out); err != nil {
		return CFRecord{}, err
	}
	return out, nil
}

func (c *Cloudflare) DeleteRecord(ctx context.Context, zoneID, recordID string) error {
	if !validCFID(zoneID) || !validCFID(recordID) {
		return fmt.Errorf("invalid zone or record id")
	}
	return c.call(ctx, http.MethodDelete, "/zones/"+zoneID+"/dns_records/"+recordID, nil, nil)
}

func (c *Cloudflare) GetTLS(ctx context.Context, zoneID string) (CFTLS, error) {
	if !validCFID(zoneID) {
		return CFTLS{}, fmt.Errorf("invalid zone id")
	}
	var ssl, https struct {
		Value string `json:"value"`
	}
	if err := c.call(ctx, http.MethodGet, "/zones/"+zoneID+"/settings/ssl", nil, &ssl); err != nil {
		return CFTLS{}, err
	}
	if err := c.call(ctx, http.MethodGet, "/zones/"+zoneID+"/settings/always_use_https", nil, &https); err != nil {
		return CFTLS{}, err
	}
	return CFTLS{SSLMode: ssl.Value, AlwaysHTTPS: https.Value}, nil
}

func (c *Cloudflare) SetTLS(ctx context.Context, zoneID, sslMode, alwaysHTTPS string) error {
	if !validCFID(zoneID) {
		return fmt.Errorf("invalid zone id")
	}
	if err := c.call(ctx, http.MethodPatch, "/zones/"+zoneID+"/settings/ssl", map[string]string{"value": sslMode}, nil); err != nil {
		return err
	}
	if alwaysHTTPS != "" {
		if err := c.call(ctx, http.MethodPatch, "/zones/"+zoneID+"/settings/always_use_https", map[string]string{"value": alwaysHTTPS}, nil); err != nil {
			return err
		}
	}
	return nil
}
