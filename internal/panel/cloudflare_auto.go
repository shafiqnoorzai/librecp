package panel

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/shafiqnoorzai/vpsdeck/internal/integrations"
	"github.com/shafiqnoorzai/vpsdeck/internal/store"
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

// syncSiteCloudflareDNS syncs records for a site when automation is enabled.
func (s *Server) syncSiteCloudflareDNS(parent context.Context, site store.Site) (int, error) {
	return s.syncSiteCloudflareDNSMode(parent, site, false)
}

// syncSiteCloudflareDNSMode creates/updates A, AAAA and www CNAME records for a
// site in its matching Cloudflare zone, and deletes records previously managed
// for the site that are no longer desired (e.g. after a domain change). When
// force is true it runs even if automatic DNS is disabled (explicit sync).
func (s *Server) syncSiteCloudflareDNSMode(parent context.Context, site store.Site, force bool) (int, error) {
	token, _ := s.store.GetSetting(cloudflareTokenKey)
	if strings.TrimSpace(token) == "" || (!force && !s.cloudflareAutoDNSEnabled()) {
		return 0, nil
	}
	domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(site.Domain), "."))
	if domain == "" {
		return 0, nil
	}
	ipv4, ipv6 := firstPublicIPs()
	if ipv4 == "" && ipv6 == "" {
		return 0, fmt.Errorf("no public server IP detected (set VPSDECK_PUBLIC_IPS or check network interfaces)")
	}
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	cf := &integrations.Cloudflare{Token: strings.TrimSpace(token), BaseURL: strings.TrimSpace(os.Getenv("VPSDECK_CLOUDFLARE_API_URL")), Client: s.appHTTP}
	zones, err := cf.ListZones(ctx)
	if err != nil {
		return 0, err
	}
	zone := matchCloudflareZone(zones, domain)
	if zone == nil {
		return 0, nil
	}
	desired := cloudflareDesiredRecords(domain, ipv4, ipv6, s.cloudflareAutoDNSProxied())
	if len(desired) == 0 {
		return 0, nil
	}
	existing, err := cf.ListRecords(ctx, zone.ID)
	if err != nil {
		return 0, err
	}
	links, _ := s.store.ListCloudflareDNSRecords(site.ID)
	linkByKey := map[string]store.CloudflareDNSRecord{}
	for _, l := range links {
		linkByKey[strings.ToLower(l.Name)+"|"+strings.ToUpper(l.Type)] = l
	}
	makeKey := func(name, typ string) string { return strings.ToLower(name) + "|" + strings.ToUpper(typ) }
	desiredKeys := map[string]bool{}
	errs := []string{}
	touched := 0
	for _, want := range desired {
		fqdn := fqdnForZone(want.Name, zone.Name)
		key := makeKey(fqdn, want.Type)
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
		var rec integrations.CFRecord
		if found != nil {
			if found.Content == want.Content && found.Proxied == want.Proxied && found.TTL == want.TTL {
				rec = *found
			} else {
				upd := want
				upd.ID = found.ID
				updated, uerr := cf.UpdateRecord(ctx, zone.ID, upd)
				if uerr != nil {
					errs = append(errs, fmt.Sprintf("%s %s: %v", want.Type, fqdn, uerr))
					continue
				}
				if updated.ID == "" {
					updated.ID = found.ID
				}
				if updated.Name == "" {
					updated.Name = fqdn
				}
				rec = updated
			}
		} else {
			created, cerr := cf.CreateRecord(ctx, zone.ID, want)
			if cerr != nil {
				errs = append(errs, fmt.Sprintf("%s %s: %v", want.Type, fqdn, cerr))
				continue
			}
			if created.Name == "" {
				created.Name = fqdn
			}
			rec = created
		}
		touched++
		if l, ok := linkByKey[key]; ok {
			l.ZoneID, l.RecordID, l.Name, l.Type = zone.ID, rec.ID, fqdn, want.Type
			_, _ = s.store.SaveCloudflareDNSRecord(l)
		} else {
			_, _ = s.store.SaveCloudflareDNSRecord(store.CloudflareDNSRecord{
				SiteID: site.ID, ZoneID: zone.ID, RecordID: rec.ID, Name: fqdn, Type: want.Type,
			})
		}
	}
	// Remove stale records previously managed for this site.
	for _, l := range links {
		key := makeKey(l.Name, l.Type)
		if desiredKeys[key] {
			continue
		}
		if derr := cf.DeleteRecord(ctx, l.ZoneID, l.RecordID); derr != nil {
			errs = append(errs, "delete stale "+l.Type+" "+l.Name+": "+derr.Error())
		}
		_ = s.store.DeleteCloudflareDNSRecord(l.ID)
		touched++
	}
	finalErr := ""
	if len(errs) > 0 {
		finalErr = strings.Join(errs, "; ")
	}
	return touched, func() error {
		if finalErr != "" {
			return fmt.Errorf("%s", finalErr)
		}
		return nil
	}()
}

// handleCloudflareSyncSites creates/updates managed DNS records for all
// existing websites (explicit one-click sync; works even if auto DNS is off).
func (s *Server) handleCloudflareSyncSites(w http.ResponseWriter, r *http.Request) {
	token, _ := s.store.GetSetting(cloudflareTokenKey)
	if strings.TrimSpace(token) == "" {
		s.fail(w, http.StatusBadRequest, "Cloudflare is not connected. Add an API token first.")
		return
	}
	sites, err := s.store.ListSites()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load websites.")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	totalRecords := 0
	touchedSites := 0
	failed := 0
	errs := []string{}
	for _, site := range sites {
		n, serr := s.syncSiteCloudflareDNSMode(ctx, site, true)
		if serr != nil {
			failed++
			errs = append(errs, site.Domain+": "+serr.Error())
			continue
		}
		if n > 0 {
			touchedSites++
			totalRecords += n
		}
	}
	status := "success"
	if failed > 0 && touchedSites == 0 {
		status = "failed"
	} else if failed > 0 {
		status = "partial"
	}
	detail := fmt.Sprintf("Checked %d websites; synced %d DNS record(s) across %d site(s)", len(sites), totalRecords, touchedSites)
	if failed > 0 {
		detail += fmt.Sprintf(", %d failed", failed)
	}
	s.audit(r, "cloudflare.dns_sync", "existing websites", status, detail)
	msg := fmt.Sprintf("Checked %d website(s): %d DNS record(s) synced across %d site(s).", len(sites), totalRecords, touchedSites)
	if failed > 0 {
		msg += fmt.Sprintf(" %d site(s) failed.", failed)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": failed == 0, "checked": len(sites), "synced_sites": touchedSites, "records": totalRecords,
		"failed": failed, "errors": errs, "message": msg,
	})
}

// cleanupSiteCloudflareDNS deletes all Cloudflare records tracked for a site.
func (s *Server) cleanupSiteCloudflareDNS(parent context.Context, siteID int64) (int, error) {
	links, err := s.store.ListCloudflareDNSRecords(siteID)
	if err != nil || len(links) == 0 {
		return 0, err
	}
	token, _ := s.store.GetSetting(cloudflareTokenKey)
	if strings.TrimSpace(token) == "" {
		for _, l := range links {
			_ = s.store.DeleteCloudflareDNSRecord(l.ID)
		}
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	cf := &integrations.Cloudflare{Token: strings.TrimSpace(token), BaseURL: strings.TrimSpace(os.Getenv("VPSDECK_CLOUDFLARE_API_URL")), Client: s.appHTTP}
	errs := []string{}
	n := 0
	for _, l := range links {
		if derr := cf.DeleteRecord(ctx, l.ZoneID, l.RecordID); derr != nil {
			errs = append(errs, fmt.Sprintf("%s %s: %v", l.Type, l.Name, derr))
		}
		_ = s.store.DeleteCloudflareDNSRecord(l.ID)
		n++
	}
	if len(errs) > 0 {
		return n, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return n, nil
}
