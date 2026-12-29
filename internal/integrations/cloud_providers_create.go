package integrations

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// CloudOption is one selectable region, size, image or SSH key.
type CloudOption struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	Extra string  `json:"extra,omitempty"`
	Price float64 `json:"price,omitempty"`
}

// CloudOptions are the create-server dropdown values for one provider.
type CloudOptions struct {
	Regions []CloudOption `json:"regions"`
	Sizes   []CloudOption `json:"sizes"`
	Images  []CloudOption `json:"images"`
	SSHKeys []CloudOption `json:"ssh_keys"`
}

// CloudCreateRequest is the normalized create-server form payload.
type CloudCreateRequest struct {
	Name        string `json:"name"`
	Region      string `json:"region"`
	Size        string `json:"size"`
	Image       string `json:"image"`
	SSHKey      string `json:"ssh_key"`
	Bootstrap   bool   `json:"bootstrap"`
	PanelDomain string `json:"panel_domain,omitempty"`
}

// CloudInitLibreCP returns a cloud-config that installs LibreCP on first boot.
func CloudInitLibreCP(panelDomain string) string {
	install := "curl -fsSL https://raw.githubusercontent.com/shafiqnoorzai/librecp/latest/scripts/install.sh -o /tmp/librecp-install.sh && bash /tmp/librecp-install.sh"
	if d := strings.TrimSpace(panelDomain); d != "" {
		install = "LIBRECP_DOMAIN=" + d + " " + install
	}
	return "#cloud-config\npackage_update: true\nruncmd:\n  - [ sh, -c, " + strconv.Quote(install) + " ]\n"
}

func optionIDValid(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.' || r == ':' || r == '/') {
			return false
		}
	}
	return true
}

func (c *CloudAPI) Options(ctx context.Context) (CloudOptions, error) {
	out := CloudOptions{Regions: []CloudOption{}, Sizes: []CloudOption{}, Images: []CloudOption{}, SSHKeys: []CloudOption{}}
	switch c.Provider {
	case "hetzner":
		var loc struct {
			Locations []struct {
				Name    string `json:"name"`
				City    string `json:"city"`
				Country string `json:"country"`
			} `json:"locations"`
		}
		if err := c.do(ctx, http.MethodGet, "/locations?per_page=50", nil, &loc); err != nil {
			return out, err
		}
		for _, l := range loc.Locations {
			label := l.Name
			if l.City != "" {
				label += " — " + l.City + ", " + l.Country
			}
			out.Regions = append(out.Regions, CloudOption{ID: l.Name, Label: label})
		}
		var st struct {
			ServerTypes []struct {
				Name   string  `json:"name"`
				Cores  int     `json:"cores"`
				Memory float64 `json:"memory"`
				Disk   int     `json:"disk"`
				Prices []struct {
					Location string `json:"location"`
					Monthly  struct {
						Net string `json:"net"`
					} `json:"price_monthly"`
				} `json:"prices"`
			} `json:"server_types"`
		}
		if err := c.do(ctx, http.MethodGet, "/server_types?per_page=50", nil, &st); err != nil {
			return out, err
		}
		for _, s := range st.ServerTypes {
			price := 0.0
			for _, p := range s.Prices {
				if v, err := strconv.ParseFloat(p.Monthly.Net, 64); err == nil && (price == 0 || v < price) {
					price = v
				}
			}
			out.Sizes = append(out.Sizes, CloudOption{ID: s.Name, Label: fmt.Sprintf("%s — %d vCPU, %g GB RAM, %d GB disk", s.Name, s.Cores, s.Memory, s.Disk), Price: price})
		}
		var img struct {
			Images []struct {
				ID          int64  `json:"id"`
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"images"`
		}
		if err := c.do(ctx, http.MethodGet, "/images?type=system&status=available&per_page=50", nil, &img); err != nil {
			return out, err
		}
		for _, im := range img.Images {
			label := im.Description
			if label == "" {
				label = im.Name
			}
			out.Images = append(out.Images, CloudOption{ID: strconv.FormatInt(im.ID, 10), Label: fmt.Sprintf("%s (%s)", im.Name, label)})
		}
		var keys struct {
			SSHKeys []struct {
				ID   int64  `json:"id"`
				Name string `json:"name"`
			} `json:"ssh_keys"`
		}
		if err := c.do(ctx, http.MethodGet, "/ssh_keys?per_page=50", nil, &keys); err != nil {
			return out, err
		}
		for _, k := range keys.SSHKeys {
			out.SSHKeys = append(out.SSHKeys, CloudOption{ID: strconv.FormatInt(k.ID, 10), Label: k.Name})
		}
	case "digitalocean":
		var reg struct {
			Regions []struct {
				Slug      string `json:"slug"`
				Name      string `json:"name"`
				Available bool   `json:"available"`
			} `json:"regions"`
		}
		if err := c.do(ctx, http.MethodGet, "/regions?per_page=200", nil, &reg); err != nil {
			return out, err
		}
		for _, r := range reg.Regions {
			if !r.Available {
				continue
			}
			out.Regions = append(out.Regions, CloudOption{ID: r.Slug, Label: r.Slug + " — " + r.Name})
		}
		var sizes struct {
			Sizes []struct {
				Slug      string  `json:"slug"`
				VCPUs     int     `json:"vcpus"`
				Memory    int     `json:"memory"`
				Disk      int     `json:"disk"`
				Price     float64 `json:"price_monthly"`
				Available bool    `json:"available"`
			} `json:"sizes"`
		}
		if err := c.do(ctx, http.MethodGet, "/sizes?per_page=200", nil, &sizes); err != nil {
			return out, err
		}
		for _, s := range sizes.Sizes {
			if !s.Available {
				continue
			}
			out.Sizes = append(out.Sizes, CloudOption{ID: s.Slug, Label: fmt.Sprintf("%s — %d vCPU, %g GB RAM, %d GB disk", s.Slug, s.VCPUs, float64(s.Memory)/1024, s.Disk), Price: s.Price})
		}
		var images struct {
			Images []struct {
				ID           int64  `json:"id"`
				Slug         string `json:"slug"`
				Name         string `json:"name"`
				Distribution string `json:"distribution"`
			} `json:"images"`
		}
		if err := c.do(ctx, http.MethodGet, "/images?type=distribution&per_page=200", nil, &images); err != nil {
			return out, err
		}
		for _, im := range images.Images {
			id := im.Slug
			if id == "" {
				id = strconv.FormatInt(im.ID, 10)
			}
			out.Images = append(out.Images, CloudOption{ID: id, Label: im.Slug + " — " + im.Name})
		}
		var keys struct {
			SSHKeys []struct {
				ID   int64  `json:"id"`
				Name string `json:"name"`
			} `json:"ssh_keys"`
		}
		if err := c.do(ctx, http.MethodGet, "/account/keys?per_page=200", nil, &keys); err != nil {
			return out, err
		}
		for _, k := range keys.SSHKeys {
			out.SSHKeys = append(out.SSHKeys, CloudOption{ID: strconv.FormatInt(k.ID, 10), Label: k.Name})
		}
	case "vultr":
		var reg struct {
			Regions []struct {
				ID      string `json:"id"`
				City    string `json:"city"`
				Country string `json:"country"`
			} `json:"regions"`
		}
		if err := c.do(ctx, http.MethodGet, "/regions", nil, &reg); err != nil {
			return out, err
		}
		for _, r := range reg.Regions {
			out.Regions = append(out.Regions, CloudOption{ID: r.ID, Label: r.ID + " — " + r.City + ", " + r.Country})
		}
		var plans struct {
			Plans []struct {
				ID          string  `json:"id"`
				VCPU        int     `json:"vcpu_count"`
				RAM         int     `json:"ram"`
				Disk        int     `json:"disk"`
				MonthlyCost float64 `json:"monthly_cost"`
				Type        string  `json:"type"`
			} `json:"plans"`
		}
		if err := c.do(ctx, http.MethodGet, "/plans?per_page=500", nil, &plans); err != nil {
			return out, err
		}
		for _, p := range plans.Plans {
			out.Sizes = append(out.Sizes, CloudOption{ID: p.ID, Label: fmt.Sprintf("%s — %d vCPU, %g GB RAM, %d GB disk", p.ID, p.VCPU, float64(p.RAM)/1024, p.Disk), Price: p.MonthlyCost, Extra: p.Type})
		}
		var osList struct {
			OS []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
				Arch string `json:"arch"`
			} `json:"os"`
		}
		if err := c.do(ctx, http.MethodGet, "/os", nil, &osList); err != nil {
			return out, err
		}
		for _, o := range osList.OS {
			out.Images = append(out.Images, CloudOption{ID: strconv.Itoa(o.ID), Label: o.Name})
		}
		var keys struct {
			SSHKeys []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"ssh_keys"`
		}
		if err := c.do(ctx, http.MethodGet, "/ssh-keys", nil, &keys); err != nil {
			return out, err
		}
		for _, k := range keys.SSHKeys {
			out.SSHKeys = append(out.SSHKeys, CloudOption{ID: k.ID, Label: k.Name})
		}
	case "linode":
		var reg struct {
			Data []struct {
				ID           string   `json:"id"`
				Label        string   `json:"label"`
				Capabilities []string `json:"capabilities"`
			} `json:"data"`
		}
		if err := c.do(ctx, http.MethodGet, "/regions?page_size=500", nil, &reg); err != nil {
			return out, err
		}
		for _, r := range reg.Data {
			ok := len(r.Capabilities) == 0
			for _, cap := range r.Capabilities {
				if strings.EqualFold(cap, "Linodes") {
					ok = true
				}
			}
			if ok {
				out.Regions = append(out.Regions, CloudOption{ID: r.ID, Label: r.ID + " — " + r.Label})
			}
		}
		var types struct {
			Data []struct {
				ID     string `json:"id"`
				Label  string `json:"label"`
				VCPUs  int    `json:"vcpus"`
				Memory int    `json:"memory"`
				Disk   int    `json:"disk"`
				Price  struct {
					Monthly float64 `json:"monthly"`
				} `json:"price"`
			} `json:"data"`
		}
		if err := c.do(ctx, http.MethodGet, "/linode/types?page_size=500", nil, &types); err != nil {
			return out, err
		}
		for _, s := range types.Data {
			out.Sizes = append(out.Sizes, CloudOption{ID: s.ID, Label: fmt.Sprintf("%s — %d vCPU, %g GB RAM, %g GB disk", s.ID, s.VCPUs, float64(s.Memory)/1024, float64(s.Disk)/1024), Price: s.Price.Monthly})
		}
		var images struct {
			Data []struct {
				ID         string `json:"id"`
				Label      string `json:"label"`
				Public     bool   `json:"public"`
				Deprecated bool   `json:"deprecated"`
			} `json:"data"`
		}
		if err := c.do(ctx, http.MethodGet, "/images?page_size=500", nil, &images); err != nil {
			return out, err
		}
		for _, im := range images.Data {
			if im.Public && !im.Deprecated && im.ID != "any" {
				out.Images = append(out.Images, CloudOption{ID: im.ID, Label: im.Label})
			}
		}
		var keys struct {
			Data []struct {
				ID    int64  `json:"id"`
				Label string `json:"label"`
			} `json:"data"`
		}
		if err := c.do(ctx, http.MethodGet, "/profile/sshkeys?page_size=500", nil, &keys); err != nil {
			return out, err
		}
		for _, k := range keys.Data {
			out.SSHKeys = append(out.SSHKeys, CloudOption{ID: strconv.FormatInt(k.ID, 10), Label: k.Label})
		}
	default:
		return out, fmt.Errorf("unsupported cloud provider %q", c.Provider)
	}
	return out, nil
}

func numericOrString(id string) any {
	if n, err := strconv.ParseInt(id, 10, 64); err == nil {
		return n
	}
	return id
}

func randomRootPassword() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return "Vd-" + strings.NewReplacer("+", "A", "/", "B", "=", "C").Replace(base64.RawStdEncoding.EncodeToString(b)) + "!9"
}

// CreateServer provisions a new server at the provider.
func (c *CloudAPI) CreateServer(ctx context.Context, req CloudCreateRequest) (CloudServer, error) {
	req.Name = strings.TrimSpace(req.Name)
	if len(req.Name) < 1 || len(req.Name) > 63 || strings.ContainsAny(req.Name, " \t\r\n\x00") || strings.HasPrefix(req.Name, "-") || strings.HasSuffix(req.Name, "-") {
		return CloudServer{}, fmt.Errorf("name must be 1-63 characters with letters, digits, dots, underscores or dashes (not starting/ending with dash)")
	}
	for label, v := range map[string]string{"region": req.Region, "size": req.Size, "image": req.Image, "SSH key": req.SSHKey} {
		if !optionIDValid(v) {
			return CloudServer{}, fmt.Errorf("select a valid %s", label)
		}
	}
	userData := ""
	if req.Bootstrap {
		userData = CloudInitLibreCP(req.PanelDomain)
	}
	switch c.Provider {
	case "hetzner":
		body := map[string]any{
			"name": req.Name, "server_type": req.Size, "image": numericOrString(req.Image), "location": req.Region,
			"ssh_keys": []any{numericOrString(req.SSHKey)},
		}
		if userData != "" {
			body["user_data"] = userData
		}
		var resp struct {
			Server struct {
				ID        int64  `json:"id"`
				Name      string `json:"name"`
				Status    string `json:"status"`
				PublicNet struct {
					IPv4 struct {
						IP string `json:"ip"`
					} `json:"ipv4"`
					IPv6 struct {
						IP string `json:"ip"`
					} `json:"ipv6"`
				} `json:"public_net"`
			} `json:"server"`
		}
		if err := c.do(ctx, http.MethodPost, "/servers", body, &resp); err != nil {
			return CloudServer{}, err
		}
		return CloudServer{Provider: "hetzner", ID: fmt.Sprintf("%d", resp.Server.ID), Name: resp.Server.Name, Status: resp.Server.Status, Region: req.Region, Type: req.Size, PublicIPv4: resp.Server.PublicNet.IPv4.IP, PublicIPv6: resp.Server.PublicNet.IPv6.IP}, nil
	case "digitalocean":
		body := map[string]any{"name": req.Name, "region": req.Region, "size": req.Size, "image": req.Image, "ssh_keys": []any{numericOrString(req.SSHKey)}, "ipv6": true, "monitoring": true}
		if userData != "" {
			body["user_data"] = userData
		}
		var resp struct {
			Server struct {
				ID     int64  `json:"id"`
				Name   string `json:"name"`
				Status string `json:"status"`
			} `json:"server"`
		}
		if err := c.do(ctx, http.MethodPost, "/servers", body, &resp); err != nil {
			return CloudServer{}, err
		}
		return CloudServer{Provider: "digitalocean", ID: fmt.Sprintf("%d", resp.Server.ID), Name: resp.Server.Name, Status: resp.Server.Status, Region: req.Region, Type: req.Size}, nil
	case "vultr":
		osID, err := strconv.Atoi(req.Image)
		if err != nil {
			return CloudServer{}, fmt.Errorf("Vultr OS image must be numeric")
		}
		key := numericOrString(req.SSHKey)
		body := map[string]any{"region": req.Region, "plan": req.Size, "os_id": osID, "sshkey_id": []any{key}, "label": req.Name, "hostname": req.Name}
		if userData != "" {
			body["user_data"] = base64.StdEncoding.EncodeToString([]byte(userData))
		}
		var resp struct {
			Instance struct {
				ID     string `json:"id"`
				Label  string `json:"label"`
				Status string `json:"status"`
				MainIP string `json:"main_ip"`
			} `json:"instance"`
		}
		if err := c.do(ctx, http.MethodPost, "/instances", body, &resp); err != nil {
			return CloudServer{}, err
		}
		ip := resp.Instance.MainIP
		if ip == "0.0.0.0" {
			ip = ""
		}
		return CloudServer{Provider: "vultr", ID: resp.Instance.ID, Name: resp.Instance.Label, Status: resp.Instance.Status, Region: req.Region, Type: req.Size, PublicIPv4: ip}, nil
	case "linode":
		var keyResp struct {
			Key string `json:"key"`
		}
		if err := c.do(ctx, http.MethodGet, "/profile/sshkeys/"+req.SSHKey, nil, &keyResp); err != nil {
			return CloudServer{}, fmt.Errorf("could not load Linode SSH key: %w", err)
		}
		if strings.TrimSpace(keyResp.Key) == "" {
			return CloudServer{}, fmt.Errorf("Linode SSH key has no public key content")
		}
		body := map[string]any{"region": req.Region, "type": req.Size, "image": req.Image, "label": req.Name, "authorized_keys": []string{keyResp.Key}, "root_pass": randomRootPassword()}
		if userData != "" {
			body["metadata"] = map[string]any{"user_data": base64.StdEncoding.EncodeToString([]byte(userData))}
		}
		var resp struct {
			ID     int64    `json:"id"`
			Label  string   `json:"label"`
			Status string   `json:"status"`
			IPv4   []string `json:"ipv4"`
			IPv6   string   `json:"ipv6"`
		}
		if err := c.do(ctx, http.MethodPost, "/linode/instances", body, &resp); err != nil {
			return CloudServer{}, err
		}
		srv := CloudServer{Provider: "linode", ID: fmt.Sprintf("%d", resp.ID), Name: resp.Label, Status: resp.Status, Region: req.Region, Type: req.Size, PublicIPv6: resp.IPv6}
		if len(resp.IPv4) > 0 {
			srv.PublicIPv4 = resp.IPv4[0]
		}
		return srv, nil
	}
	return CloudServer{}, fmt.Errorf("unsupported cloud provider %q", c.Provider)
}

// AddSSHKey uploads a public key to the provider account and returns it as a
// selectable option for CreateServer.
func (c *CloudAPI) AddSSHKey(ctx context.Context, name, publicKey string) (CloudOption, error) {
	name = strings.TrimSpace(name)
	line := strings.TrimSpace(publicKey)
	if len(name) < 1 || len(name) > 63 || strings.ContainsAny(name, " \t\r\n\x00") {
		return CloudOption{}, fmt.Errorf("key name must be 1-63 characters without spaces")
	}
	if _, err := ParseSSHPublicKey(line); err != nil {
		return CloudOption{}, err
	}
	line = strings.Join(strings.Fields(line), " ")
	switch c.Provider {
	case "hetzner":
		var resp struct {
			SSHKey struct {
				ID   int64  `json:"id"`
				Name string `json:"name"`
			} `json:"ssh_key"`
		}
		if err := c.do(ctx, http.MethodPost, "/ssh_keys", map[string]any{"name": name, "public_key": line}, &resp); err != nil {
			return CloudOption{}, err
		}
		label := resp.SSHKey.Name
		if label == "" {
			label = name
		}
		return CloudOption{ID: strconv.FormatInt(resp.SSHKey.ID, 10), Label: label}, nil
	case "digitalocean":
		var resp struct {
			SSHKey struct {
				ID   int64  `json:"id"`
				Name string `json:"name"`
			} `json:"ssh_key"`
		}
		if err := c.do(ctx, http.MethodPost, "/account/keys", map[string]any{"name": name, "public_key": line}, &resp); err != nil {
			return CloudOption{}, err
		}
		label := resp.SSHKey.Name
		if label == "" {
			label = name
		}
		return CloudOption{ID: strconv.FormatInt(resp.SSHKey.ID, 10), Label: label}, nil
	case "vultr":
		var resp struct {
			SSHKey struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"ssh_key"`
		}
		if err := c.do(ctx, http.MethodPost, "/ssh-keys", map[string]any{"name": name, "ssh_key": line}, &resp); err != nil {
			return CloudOption{}, err
		}
		label := resp.SSHKey.Name
		if label == "" {
			label = name
		}
		return CloudOption{ID: resp.SSHKey.ID, Label: label}, nil
	case "linode":
		var resp struct {
			ID    int64  `json:"id"`
			Label string `json:"label"`
		}
		if err := c.do(ctx, http.MethodPost, "/profile/sshkeys", map[string]any{"label": name, "ssh_key": line}, &resp); err != nil {
			return CloudOption{}, err
		}
		label := resp.Label
		if label == "" {
			label = name
		}
		return CloudOption{ID: strconv.FormatInt(resp.ID, 10), Label: label}, nil
	}
	return CloudOption{}, fmt.Errorf("unsupported cloud provider %q", c.Provider)
}

// DeleteServer destroys a server at the provider.
func (c *CloudAPI) DeleteServer(ctx context.Context, id string) error {
	if !validCloudServerID(id) {
		return fmt.Errorf("invalid server id")
	}
	switch c.Provider {
	case "hetzner":
		return c.do(ctx, http.MethodDelete, "/servers/"+id, nil, nil)
	case "digitalocean":
		return c.do(ctx, http.MethodDelete, "/servers/"+id, nil, nil)
	case "vultr":
		return c.do(ctx, http.MethodDelete, "/instances/"+id, nil, nil)
	case "linode":
		return c.do(ctx, http.MethodDelete, "/linode/instances/"+id, nil, nil)
	}
	return fmt.Errorf("unsupported cloud provider %q", c.Provider)
}

var _ = time.Second
