package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// CloudProviderInfo describes a supported cloud provider.
type CloudProviderInfo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	TokenHint  string `json:"token_hint"`
	TokenURL   string `json:"token_url"`
	ConsoleURL string `json:"console_url"`
}

// GenericCloudProviders lists the providers LibreCP can manage with an API token.
func GenericCloudProviders() []CloudProviderInfo {
	return []CloudProviderInfo{
		{ID: "hetzner", Name: "Hetzner Cloud", TokenHint: "Read & Write API token from Hetzner Console → Security → API tokens", TokenURL: "https://console.hetzner.cloud/", ConsoleURL: "https://console.hetzner.cloud/"},
		{ID: "digitalocean", Name: "DigitalOcean", TokenHint: "Personal access token with read/write scope", TokenURL: "https://cloud.digitalocean.com/account/api/tokens", ConsoleURL: "https://cloud.digitalocean.com/"},
		{ID: "vultr", Name: "Vultr", TokenHint: "API token from Vultr Customer Portal → Account → API", TokenURL: "https://my.vultr.com/settings/#settingsapi", ConsoleURL: "https://my.vultr.com/"},
		{ID: "linode", Name: "Linode (Akamai)", TokenHint: "Personal access token with Linodes read/write", TokenURL: "https://cloud.linode.com/profile/tokens", ConsoleURL: "https://cloud.linode.com/"},
	}
}

// CloudServer is a normalized server across providers.
type CloudServer struct {
	Provider    string  `json:"provider"`
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Status      string  `json:"status"`
	Region      string  `json:"region"`
	Type        string  `json:"type"`
	PublicIPv4  string  `json:"public_ipv4"`
	PublicIPv6  string  `json:"public_ipv6,omitempty"`
	PrivateIP   string  `json:"private_ip,omitempty"`
	MonthlyCost float64 `json:"monthly_cost,omitempty"`
	CreatedAt   string  `json:"created_at,omitempty"`
}

type CloudAPI struct {
	Provider string
	Token    string
	BaseURL  string
	Client   *http.Client
}

func NewCloudAPI(provider, token string) *CloudAPI {
	base, env := "", ""
	switch provider {
	case "hetzner":
		base, env = "https://api.hetzner.cloud/v1", "LIBRECP_HETZNER_API_URL"
	case "digitalocean":
		base, env = "https://api.digitalocean.com/v2", "LIBRECP_DIGITALOCEAN_API_URL"
	case "vultr":
		base, env = "https://api.vultr.com/v2", "LIBRECP_VULTR_API_URL"
	case "linode":
		base, env = "https://api.linode.com/v4", "LIBRECP_LINODE_API_URL"
	}
	if v := strings.TrimSpace(os.Getenv(env)); v != "" && env != "" {
		base = v
	}
	return &CloudAPI{Provider: provider, Token: strings.TrimSpace(token), BaseURL: strings.TrimRight(base, "/"), Client: &http.Client{Timeout: 25 * time.Second}}
}

func validCloudProvider(p string) bool {
	return p == "hetzner" || p == "digitalocean" || p == "vultr" || p == "linode"
}

func validCloudServerID(id string) bool {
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

func (c *CloudAPI) do(ctx context.Context, method, path string, body any, out any) error {
	if !validCloudProvider(c.Provider) {
		return fmt.Errorf("unsupported cloud provider %q", c.Provider)
	}
	if c.Token == "" {
		return fmt.Errorf("%s API token is not configured", c.Provider)
	}
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", "LibreCP")
	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: 25 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s API request failed: %w", c.Provider, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s API returned HTTP %d: %s", c.Provider, resp.StatusCode, cloudErrorMessage(raw))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("%s response parse error: %w", c.Provider, err)
		}
	}
	return nil
}

func cloudErrorMessage(raw []byte) string {
	var env struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(raw, &env) == nil {
		if env.Error.Message != "" {
			return env.Error.Message
		}
		if env.Message != "" {
			return env.Message
		}
		if len(env.Errors) > 0 && env.Errors[0].Message != "" {
			return env.Errors[0].Message
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 240 {
		s = s[:240]
	}
	return s
}

func (c *CloudAPI) ListServers(ctx context.Context) ([]CloudServer, error) {
	out := []CloudServer{}
	switch c.Provider {
	case "hetzner":
		var resp struct {
			Servers []struct {
				ID        int64  `json:"id"`
				Name      string `json:"name"`
				Status    string `json:"status"`
				Created   string `json:"created"`
				PublicNet struct {
					IPv4 struct {
						IP string `json:"ip"`
					} `json:"ipv4"`
					IPv6 struct {
						IP string `json:"ip"`
					} `json:"ipv6"`
				} `json:"public_net"`
				PrivateNet []struct {
					IP string `json:"ip"`
				} `json:"private_net"`
				ServerType struct {
					Name string `json:"name"`
				} `json:"server_type"`
				Location struct {
					Name string `json:"name"`
				} `json:"location"`
			} `json:"servers"`
		}
		if err := c.do(ctx, http.MethodGet, "/servers?per_page=50", nil, &resp); err != nil {
			return nil, err
		}
		for _, s := range resp.Servers {
			srv := CloudServer{Provider: "hetzner", ID: fmt.Sprintf("%d", s.ID), Name: s.Name, Status: s.Status, Region: s.Location.Name, Type: s.ServerType.Name, PublicIPv4: s.PublicNet.IPv4.IP, PublicIPv6: s.PublicNet.IPv6.IP, CreatedAt: s.Created}
			if len(s.PrivateNet) > 0 {
				srv.PrivateIP = s.PrivateNet[0].IP
			}
			out = append(out, srv)
		}
	case "digitalocean":
		var resp struct {
			Servers []struct {
				ID        int64  `json:"id"`
				Name      string `json:"name"`
				Status    string `json:"status"`
				CreatedAt string `json:"created_at"`
				Region    struct {
					Slug string `json:"slug"`
				} `json:"region"`
				Size struct {
					Slug         string  `json:"slug"`
					PriceMonthly float64 `json:"price_monthly"`
				} `json:"size"`
				Networks struct {
					V4 []struct {
						IP   string `json:"ip"`
						Type string `json:"type"`
					} `json:"v4"`
					V6 []struct {
						IP   string `json:"ip"`
						Type string `json:"type"`
					} `json:"v6"`
				} `json:"networks"`
			} `json:"servers"`
		}
		if err := c.do(ctx, http.MethodGet, "/servers?per_page=200", nil, &resp); err != nil {
			return nil, err
		}
		for _, s := range resp.Servers {
			srv := CloudServer{Provider: "digitalocean", ID: fmt.Sprintf("%d", s.ID), Name: s.Name, Status: s.Status, Region: s.Region.Slug, Type: s.Size.Slug, MonthlyCost: s.Size.PriceMonthly, CreatedAt: s.CreatedAt}
			for _, n := range s.Networks.V4 {
				if n.Type == "public" && srv.PublicIPv4 == "" {
					srv.PublicIPv4 = n.IP
				} else if n.Type == "private" && srv.PrivateIP == "" {
					srv.PrivateIP = n.IP
				}
			}
			for _, n := range s.Networks.V6 {
				if n.Type == "public" && srv.PublicIPv6 == "" {
					srv.PublicIPv6 = n.IP
				}
			}
			out = append(out, srv)
		}
	case "vultr":
		var resp struct {
			Instances []struct {
				ID          string `json:"id"`
				Label       string `json:"label"`
				Status      string `json:"status"`
				MainIP      string `json:"main_ip"`
				V6MainIP    string `json:"v6_main_ip"`
				Region      string `json:"region"`
				Plan        string `json:"plan"`
				DateCreated string `json:"date_created"`
			} `json:"instances"`
		}
		if err := c.do(ctx, http.MethodGet, "/instances", nil, &resp); err != nil {
			return nil, err
		}
		for _, s := range resp.Instances {
			ipv4 := s.MainIP
			if ipv4 == "0.0.0.0" {
				ipv4 = ""
			}
			out = append(out, CloudServer{Provider: "vultr", ID: s.ID, Name: s.Label, Status: s.Status, Region: s.Region, Type: s.Plan, PublicIPv4: ipv4, PublicIPv6: s.V6MainIP, CreatedAt: s.DateCreated})
		}
	case "linode":
		var resp struct {
			Data []struct {
				ID      int64    `json:"id"`
				Label   string   `json:"label"`
				Status  string   `json:"status"`
				IPv4    []string `json:"ipv4"`
				IPv6    string   `json:"ipv6"`
				Region  string   `json:"region"`
				Type    string   `json:"type"`
				Created string   `json:"created"`
			} `json:"data"`
		}
		if err := c.do(ctx, http.MethodGet, "/linode/instances?page_size=500", nil, &resp); err != nil {
			return nil, err
		}
		for _, s := range resp.Data {
			srv := CloudServer{Provider: "linode", ID: fmt.Sprintf("%d", s.ID), Name: s.Label, Status: s.Status, Region: s.Region, Type: s.Type, PublicIPv6: s.IPv6, CreatedAt: s.Created}
			if len(s.IPv4) > 0 {
				srv.PublicIPv4 = s.IPv4[0]
			}
			for _, ip := range s.IPv4[1:] {
				if strings.HasPrefix(ip, "192.168.") {
					srv.PrivateIP = ip
				}
			}
			out = append(out, srv)
		}
	default:
		return nil, fmt.Errorf("unsupported cloud provider %q", c.Provider)
	}
	return out, nil
}

// CloudServerAction performs start, stop or reboot on one provider server.
func (c *CloudAPI) CloudServerAction(ctx context.Context, id, action string) error {
	if !validCloudServerID(id) {
		return fmt.Errorf("invalid server id")
	}
	if action != "start" && action != "stop" && action != "reboot" {
		return fmt.Errorf("action must be start, stop or reboot")
	}
	switch c.Provider {
	case "hetzner":
		path := map[string]string{"start": "poweron", "stop": "poweroff", "reboot": "reboot"}[action]
		return c.do(ctx, http.MethodPost, "/servers/"+id+"/actions/"+path, map[string]any{}, nil)
	case "digitalocean":
		typ := map[string]string{"start": "power_on", "stop": "power_off", "reboot": "reboot"}[action]
		return c.do(ctx, http.MethodPost, "/servers/"+id+"/actions", map[string]string{"type": typ}, nil)
	case "vultr":
		path := map[string]string{"start": "start", "stop": "halt", "reboot": "reboot"}[action]
		return c.do(ctx, http.MethodPost, "/instances/"+id+"/"+path, map[string]any{}, nil)
	case "linode":
		path := map[string]string{"start": "boot", "stop": "shutdown", "reboot": "reboot"}[action]
		return c.do(ctx, http.MethodPost, "/linode/instances/"+id+"/"+path, map[string]any{}, nil)
	}
	return fmt.Errorf("unsupported cloud provider %q", c.Provider)
}
