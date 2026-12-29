package panel

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/integrations"
	"github.com/shafiqnoorzai/librecp/internal/store"
)

const (
	cloudflareAutoDNSKey     = "cloudflare_auto_dns"
	cloudflareAutoProxiedKey = "cloudflare_auto_dns_proxied"
)

func (s *Server) cloudflareAutoDNSEnabled() bool {
	v, _ := s.store.GetSetting(cloudflareAutoDNSKey)
	return strings.TrimSpace(v) != "0"
}

func (s *Server) cloudflareAutoDNSProxied() bool {
	v, _ := s.store.GetSetting(cloudflareAutoProxiedKey)
	return strings.TrimSpace(v) == "1"
}

func (s *Server) cloudflareAPIClient() (*integrations.Cloudflare, error) {
	token, _ := s.store.GetSetting(cloudflareTokenKey)
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("Cloudflare is not connected. Add an API token first.")
	}
	return &integrations.Cloudflare{
		Token: strings.TrimSpace(token), BaseURL: strings.TrimSpace(os.Getenv("LIBRECP_CLOUDFLARE_API_URL")), Client: s.appHTTP,
	}, nil
}

func matchCloudflareZone(zones []integrations.CFZone, domain string) *integrations.CFZone {
	domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	var best *integrations.CFZone
	for i := range zones {
		z := &zones[i]
		zn := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(z.Name), "."))
		if zn == "" {
			continue
		}
		if domain == zn || strings.HasSuffix(domain, "."+zn) {
			if best == nil || len(zn) > len(best.Name) {
				best = z
			}
		}
	}
	return best
}

func fqdnForZone(name, zone string) string {
	name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	zone = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(zone), "."))
	if name == zone || strings.HasSuffix(name, "."+zone) {
		return name
	}
	return name + "." + zone
}

func cloudflareDesiredRecords(domain string, ipv4, ipv6 string, proxied bool) []integrations.CFRecord {
	domain = strings.ToLower(strings.TrimSpace(domain))
	recs := []integrations.CFRecord{}
	if ipv4 != "" {
		recs = append(recs, integrations.CFRecord{Type: "A", Name: domain, Content: ipv4, TTL: 1, Proxied: proxied})
	}
	if ipv6 != "" {
		recs = append(recs, integrations.CFRecord{Type: "AAAA", Name: domain, Content: ipv6, TTL: 1, Proxied: proxied})
	}
	if domain != "" && !strings.HasPrefix(domain, "www.") {
		recs = append(recs, integrations.CFRecord{Type: "CNAME", Name: "www." + domain, Content: domain, TTL: 1, Proxied: proxied})
	}
	return recs
}

func firstPublicIPs() (string, string) {
	var ipv4, ipv6 string
	for _, raw := range serverPublicIPs() {
		ip := net.ParseIP(raw)
		if ip == nil {
			continue
		}
		if ip.To4() != nil && ipv4 == "" {
			ipv4 = ip.String()
		} else if ip.To4() == nil && ipv6 == "" {
			ipv6 = ip.String()
		}
	}
	return ipv4, ipv6
}

func cfLinkKey(name, typ string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), ".")) + "|" + strings.ToUpper(strings.TrimSpace(typ))
}

// cfSyncOperation is one planned Cloudflare DNS change shown in the preview.
type cfSyncOperation struct {
	Action     string `json:"action"` // create, update, delete
	SiteID     int64  `json:"site_id"`
	Domain     string `json:"domain"`
	ZoneID     string `json:"zone_id"`
	ZoneName   string `json:"zone_name,omitempty"`
	RecordID   string `json:"record_id,omitempty"`
	Type       string `json:"type"`
	Name       string `json:"name"`
	Content    string `json:"content,omitempty"`
	OldContent string `json:"old_content,omitempty"`
	Proxied    bool   `json:"proxied"`
	OldProxied bool   `json:"old_proxied,omitempty"`
	Managed    bool   `json:"managed,omitempty"`

	LinkID    int64 `json:"-"`
	LinkOwned bool  `json:"-"`
}

type cfSyncPlan struct {
	Changes       []cfSyncOperation
	Summary       map[string]int
	Relink        []store.CloudflareDNSRecord
	UnlinkIDs     []int64
	Errors        []string
	KeptUnmanaged int
}

func newCfSyncPlan() *cfSyncPlan {
	return &cfSyncPlan{
		Changes: []cfSyncOperation{},
		Summary: map[string]int{"create": 0, "update": 0, "delete": 0, "kept_unmanaged": 0},
	}
}

// buildCloudflareSyncPlan compares desired A/AAAA/www CNAME records with the
// current Cloudflare state without mutating anything. Only tracked records
// with CreatedByLibreCP=true are ever planned for deletion; pre-existing or
// adopted records are updated in place at most and kept on cleanup.
func (s *Server) buildCloudflareSyncPlan(parent context.Context, sites []store.Site, force bool) (*cfSyncPlan, error) {
	plan := newCfSyncPlan()
	token, _ := s.store.GetSetting(cloudflareTokenKey)
	if strings.TrimSpace(token) == "" || (!force && !s.cloudflareAutoDNSEnabled()) {
		return plan, nil
	}
	ipv4, ipv6 := firstPublicIPs()
	if ipv4 == "" && ipv6 == "" {
		return plan, fmt.Errorf("no public server IP detected (set LIBRECP_PUBLIC_IPS or check network interfaces)")
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	cf := &integrations.Cloudflare{Token: strings.TrimSpace(token), BaseURL: strings.TrimSpace(os.Getenv("LIBRECP_CLOUDFLARE_API_URL")), Client: s.appHTTP}
	zones, err := cf.ListZones(ctx)
	if err != nil {
		return plan, err
	}
	proxied := s.cloudflareAutoDNSProxied()
	recordsByZone := map[string][]integrations.CFRecord{}
	zoneLoaded := map[string]bool{}
	for _, site := range sites {
		domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(site.Domain), "."))
		if domain == "" {
			continue
		}
		zone := matchCloudflareZone(zones, domain)
		if zone == nil {
			continue
		}
		if !zoneLoaded[zone.ID] {
			recs, rerr := cf.ListRecords(ctx, zone.ID)
			if rerr != nil {
				plan.Errors = append(plan.Errors, site.Domain+": could not list zone records: "+rerr.Error())
				continue
			}
			recordsByZone[zone.ID] = recs
			zoneLoaded[zone.ID] = true
		}
		existing := recordsByZone[zone.ID]
		desired := cloudflareDesiredRecords(domain, ipv4, ipv6, proxied)
		links, _ := s.store.ListCloudflareDNSRecords(site.ID)
		linkByKey := map[string]store.CloudflareDNSRecord{}
		for _, l := range links {
			linkByKey[cfLinkKey(l.Name, l.Type)] = l
		}
		desiredKeys := map[string]bool{}
		for _, want := range desired {
			fqdn := fqdnForZone(want.Name, zone.Name)
			key := cfLinkKey(fqdn, want.Type)
			desiredKeys[key] = true
			want.Name = fqdn
			var found *integrations.CFRecord
			for i := range existing {
				r := &existing[i]
				if strings.EqualFold(strings.TrimSuffix(r.Name, "."), fqdn) && strings.EqualFold(r.Type, want.Type) {
					found = r
					break
				}
			}
			link, hasLink := linkByKey[key]
			if found != nil {
				if hasLink && (link.RecordID != found.ID || link.ZoneID != zone.ID || !strings.EqualFold(link.Name, fqdn) || !strings.EqualFold(link.Type, want.Type)) {
					rel := link
					rel.RecordID, rel.ZoneID, rel.Name, rel.Type = found.ID, zone.ID, fqdn, want.Type
					plan.Relink = append(plan.Relink, rel)
				}
				if found.Content != want.Content || found.Proxied != want.Proxied || found.TTL != want.TTL {
					plan.Changes = append(plan.Changes, cfSyncOperation{
						Action: "update", SiteID: site.ID, Domain: domain, ZoneID: zone.ID, ZoneName: zone.Name,
						RecordID: found.ID, Type: want.Type, Name: fqdn, Content: want.Content, OldContent: found.Content,
						Proxied: want.Proxied, OldProxied: found.Proxied, Managed: hasLink && link.CreatedByLibreCP,
						LinkID: link.ID, LinkOwned: link.CreatedByLibreCP,
					})
					plan.Summary["update"]++
				}
				continue
			}
			plan.Changes = append(plan.Changes, cfSyncOperation{
				Action: "create", SiteID: site.ID, Domain: domain, ZoneID: zone.ID, ZoneName: zone.Name,
				Type: want.Type, Name: fqdn, Content: want.Content, Proxied: want.Proxied, LinkID: link.ID, LinkOwned: link.CreatedByLibreCP,
			})
			plan.Summary["create"]++
		}
		for _, l := range links {
			key := cfLinkKey(l.Name, l.Type)
			if desiredKeys[key] {
				continue
			}
			if l.CreatedByLibreCP {
				op := cfSyncOperation{
					Action: "delete", SiteID: site.ID, Domain: domain, ZoneID: l.ZoneID, RecordID: l.RecordID,
					Type: l.Type, Name: l.Name, Managed: true, LinkID: l.ID, LinkOwned: true,
				}
				for _, z := range zones {
					if z.ID == l.ZoneID {
						op.ZoneName = z.Name
					}
				}
				plan.Changes = append(plan.Changes, op)
				plan.Summary["delete"]++
			} else {
				// Pre-existing record not created by LibreCP: forget the link but never delete it.
				plan.UnlinkIDs = append(plan.UnlinkIDs, l.ID)
				plan.KeptUnmanaged++
				plan.Summary["kept_unmanaged"]++
			}
		}
	}
	return plan, nil
}

func (s *Server) applyCloudflareSyncPlan(ctx context.Context, cf *integrations.Cloudflare, plan *cfSyncPlan) (created, updated, deleted int, errs []string) {
	errs = append(errs, plan.Errors...)
	for _, op := range plan.Changes {
		switch op.Action {
		case "create":
			rec, err := cf.CreateRecord(ctx, op.ZoneID, integrations.CFRecord{Type: op.Type, Name: op.Name, Content: op.Content, TTL: 1, Proxied: op.Proxied})
			if err != nil {
				errs = append(errs, fmt.Sprintf("create %s %s: %v", op.Type, op.Name, err))
				continue
			}
			if rec.ID == "" {
				errs = append(errs, fmt.Sprintf("create %s %s: Cloudflare returned no record id", op.Type, op.Name))
				continue
			}
			created++
			link := store.CloudflareDNSRecord{
				SiteID: op.SiteID, ZoneID: op.ZoneID, RecordID: rec.ID, Name: op.Name, Type: op.Type, CreatedByLibreCP: true,
			}
			if op.LinkID > 0 {
				link.ID = op.LinkID
			}
			_, _ = s.store.SaveCloudflareDNSRecord(link)
		case "update":
			upd, err := cf.UpdateRecord(ctx, op.ZoneID, integrations.CFRecord{ID: op.RecordID, Type: op.Type, Name: op.Name, Content: op.Content, TTL: 1, Proxied: op.Proxied})
			if err != nil {
				errs = append(errs, fmt.Sprintf("update %s %s: %v", op.Type, op.Name, err))
				continue
			}
			updated++
			if op.LinkID > 0 {
				recID := upd.ID
				if recID == "" {
					recID = op.RecordID
				}
				_, _ = s.store.SaveCloudflareDNSRecord(store.CloudflareDNSRecord{
					ID: op.LinkID, SiteID: op.SiteID, ZoneID: op.ZoneID, RecordID: recID, Name: op.Name, Type: op.Type,
					CreatedByLibreCP: op.LinkOwned,
				})
			}
		case "delete":
			// Hard safety check: never delete a record LibreCP did not create.
			if !op.LinkOwned || !op.Managed {
				continue
			}
			if err := cf.DeleteRecord(ctx, op.ZoneID, op.RecordID); err != nil {
				errs = append(errs, fmt.Sprintf("delete %s %s: %v", op.Type, op.Name, err))
			} else {
				deleted++
			}
			if op.LinkID > 0 {
				_ = s.store.DeleteCloudflareDNSRecord(op.LinkID)
			}
		}
	}
	for _, rel := range plan.Relink {
		_, _ = s.store.SaveCloudflareDNSRecord(rel)
	}
	for _, id := range plan.UnlinkIDs {
		_ = s.store.DeleteCloudflareDNSRecord(id)
	}
	return created, updated, deleted, errs
}

// syncSiteCloudflareDNS runs for site create/update when automation is enabled.
func (s *Server) syncSiteCloudflareDNS(parent context.Context, site store.Site) (int, error) {
	return s.syncSiteCloudflareDNSMode(parent, site, false)
}

// syncSiteCloudflareDNSMode syncs one site. When force is true it runs even if
// automatic DNS is disabled (explicit sync button).
func (s *Server) syncSiteCloudflareDNSMode(parent context.Context, site store.Site, force bool) (int, error) {
	token, _ := s.store.GetSetting(cloudflareTokenKey)
	if strings.TrimSpace(token) == "" || (!force && !s.cloudflareAutoDNSEnabled()) {
		return 0, nil
	}
	plan, err := s.buildCloudflareSyncPlan(parent, []store.Site{site}, force)
	if err != nil {
		return 0, err
	}
	if len(plan.Changes) == 0 && len(plan.Relink) == 0 && len(plan.UnlinkIDs) == 0 {
		if len(plan.Errors) > 0 {
			return 0, fmt.Errorf("%s", strings.Join(plan.Errors, "; "))
		}
		return 0, nil
	}
	cf, err := s.cloudflareAPIClient()
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	created, updated, deleted, errs := s.applyCloudflareSyncPlan(ctx, cf, plan)
	if len(errs) > 0 {
		return created + updated + deleted, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return created + updated + deleted, nil
}

// cleanupSiteCloudflareDNS deletes only Cloudflare records LibreCP created for
// the site; pre-existing records that were merely adopted are left untouched.
func (s *Server) cleanupSiteCloudflareDNS(parent context.Context, siteID int64) (int, error) {
	links, err := s.store.ListCloudflareDNSRecords(siteID)
	if err != nil || len(links) == 0 {
		return 0, err
	}
	var cf *integrations.Cloudflare
	if token, _ := s.store.GetSetting(cloudflareTokenKey); strings.TrimSpace(token) != "" {
		cf, _ = s.cloudAPIClientForCleanup()
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	errs := []string{}
	deleted := 0
	for _, l := range links {
		if l.CreatedByLibreCP && cf != nil {
			if derr := cf.DeleteRecord(ctx, l.ZoneID, l.RecordID); derr != nil {
				errs = append(errs, fmt.Sprintf("%s %s: %v", l.Type, l.Name, derr))
			} else {
				deleted++
			}
		}
		_ = s.store.DeleteCloudflareDNSRecord(l.ID)
	}
	if len(errs) > 0 {
		return deleted, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return deleted, nil
}

func (s *Server) cloudAPIClientForCleanup() (*integrations.Cloudflare, error) {
	token, _ := s.store.GetSetting(cloudflareTokenKey)
	return &integrations.Cloudflare{Token: strings.TrimSpace(token), BaseURL: strings.TrimSpace(os.Getenv("LIBRECP_CLOUDFLARE_API_URL")), Client: s.appHTTP}, nil
}

type cloudflareSyncRequest struct {
	Preview bool `json:"preview"`
	Confirm bool `json:"confirm"`
}

// handleCloudflareSyncSites previews or applies DNS sync for all existing sites.
func (s *Server) handleCloudflareSyncSites(w http.ResponseWriter, r *http.Request) {
	if _, err := s.cloudflareAPIClient(); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var req cloudflareSyncRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if !req.Preview && !req.Confirm {
		s.fail(w, http.StatusBadRequest, "Send preview:true to review the DNS diff, then confirm:true to apply it.")
		return
	}
	sites, err := s.store.ListSites()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load websites.")
		return
	}
	plan, err := s.buildCloudflareSyncPlan(r.Context(), sites, true)
	if err != nil {
		s.fail(w, http.StatusBadGateway, "Could not plan Cloudflare DNS sync: "+err.Error())
		return
	}
	if req.Preview {
		writeJSON(w, http.StatusOK, map[string]any{
			"preview": true, "checked": len(sites), "changes": plan.Changes, "summary": plan.Summary,
			"kept_unmanaged": plan.KeptUnmanaged, "errors": plan.Errors, "ok": len(plan.Errors) == 0,
		})
		return
	}
	cf, err := s.cloudflareAPIClient()
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	created, updated, deleted, errs := s.applyCloudflareSyncPlan(ctx, cf, plan)
	syncedSites := map[int64]bool{}
	for _, op := range plan.Changes {
		if op.Action != "delete" {
			syncedSites[op.SiteID] = true
		}
	}
	records := created + updated + deleted
	failed := len(errs)
	status := "success"
	if failed > 0 && records == 0 {
		status = "failed"
	} else if failed > 0 {
		status = "partial"
	}
	detail := fmt.Sprintf("Checked %d websites; created %d, updated %d, deleted %d DNS record(s); kept %d unmanaged",
		len(sites), created, updated, deleted, plan.KeptUnmanaged)
	if failed > 0 {
		detail += fmt.Sprintf("; %d error(s)", failed)
	}
	s.audit(r, "cloudflare.dns_sync", "existing websites", status, detail)
	msg := fmt.Sprintf("Checked %d website(s): created %d, updated %d, deleted %d DNS record(s).", len(sites), created, updated, deleted)
	if plan.KeptUnmanaged > 0 {
		msg += fmt.Sprintf(" Kept %d pre-existing record(s) not created by LibreCP.", plan.KeptUnmanaged)
	}
	if failed > 0 {
		msg += fmt.Sprintf(" %d error(s).", failed)
	}
	if errs == nil {
		errs = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": failed == 0, "checked": len(sites), "synced_sites": len(syncedSites), "records": records,
		"created": created, "updated": updated, "deleted": deleted, "kept_unmanaged": plan.KeptUnmanaged,
		"failed": failed, "errors": errs, "message": msg,
	})
}
