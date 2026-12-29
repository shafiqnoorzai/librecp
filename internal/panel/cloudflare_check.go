package panel

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/integrations"
)

// cfSiteCheckRecord is one expected record compared with the Cloudflare zone.
type cfSiteCheckRecord struct {
	Type            string `json:"type"`
	Name            string `json:"name"`
	Expected        string `json:"expected"`
	Found           string `json:"found,omitempty"`
	ProxiedExpected bool   `json:"proxied_expected"`
	ProxiedFound    bool   `json:"proxied_found"`
	Status          string `json:"status"` // ok, missing, wrong
	Detail          string `json:"detail,omitempty"`
}

// cfSiteCheck is the comparison result for one website.
type cfSiteCheck struct {
	SiteID int64               `json:"site_id"`
	Domain string              `json:"domain"`
	Zone   string              `json:"zone,omitempty"`
	Status string              `json:"status"` // ok, wrong, missing, no_zone, error
	Error  string              `json:"error,omitempty"`
	Checks []cfSiteCheckRecord `json:"checks"`
}

// handleCloudflareSiteCheck compares every website's desired Cloudflare records
// (A, AAAA and www CNAME, as created by the DNS automation) with the records
// actually present in the matching Cloudflare zone. It is read-only.
func (s *Server) handleCloudflareSiteCheck(w http.ResponseWriter, r *http.Request) {
	cf, err := s.cloudflareAPIClient()
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	sites, err := s.store.ListSites()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load websites.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	zones, err := cf.ListZones(ctx)
	if err != nil {
		s.fail(w, http.StatusBadGateway, "Could not list Cloudflare zones: "+err.Error())
		return
	}
	ipv4, ipv6 := firstPublicIPs()
	proxied := s.cloudflareAutoDNSProxied()
	recordsByZone := map[string][]integrations.CFRecord{}
	zoneErrs := map[string]string{}
	summary := map[string]int{"ok": 0, "wrong": 0, "missing": 0, "no_zone": 0, "error": 0}
	recordSummary := map[string]int{"ok": 0, "wrong": 0, "missing": 0}
	out := make([]cfSiteCheck, 0, len(sites))
	for _, site := range sites {
		domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(site.Domain), "."))
		sc := cfSiteCheck{SiteID: site.ID, Domain: site.Domain, Checks: []cfSiteCheckRecord{}}
		zone := matchCloudflareZone(zones, domain)
		if zone == nil {
			sc.Status = "no_zone"
			summary["no_zone"]++
			out = append(out, sc)
			continue
		}
		sc.Zone = zone.Name
		recs, loaded := recordsByZone[zone.ID]
		if !loaded {
			if zerr, failed := zoneErrs[zone.ID]; failed {
				sc.Status, sc.Error = "error", zerr
				summary["error"]++
				out = append(out, sc)
				continue
			}
			list, lerr := cf.ListRecords(ctx, zone.ID)
			if lerr != nil {
				zoneErrs[zone.ID] = lerr.Error()
				sc.Status, sc.Error = "error", lerr.Error()
				summary["error"]++
				out = append(out, sc)
				continue
			}
			recordsByZone[zone.ID] = list
			recs = list
		}
		desired := cloudflareDesiredRecords(domain, ipv4, ipv6, proxied)
		missing, wrong := 0, 0
		for _, want := range desired {
			fqdn := fqdnForZone(want.Name, zone.Name)
			chk := cfSiteCheckRecord{Type: want.Type, Name: fqdn, Expected: want.Content, ProxiedExpected: want.Proxied, Status: "missing"}
			var found *integrations.CFRecord
			for i := range recs {
				rec := &recs[i]
				if strings.EqualFold(strings.TrimSuffix(rec.Name, "."), fqdn) && strings.EqualFold(rec.Type, want.Type) {
					found = rec
					break
				}
			}
			if found == nil {
				missing++
				chk.Detail = "No " + want.Type + " record for " + fqdn + " in Cloudflare zone " + zone.Name + "."
			} else {
				chk.Found = found.Content
				chk.ProxiedFound = found.Proxied
				switch {
				case !strings.EqualFold(found.Content, want.Content):
					wrong++
					chk.Status = "wrong"
					chk.Detail = "Points to " + found.Content + " instead of " + want.Content + "."
				case found.Proxied != want.Proxied:
					wrong++
					chk.Status = "wrong"
					if found.Proxied {
						chk.Detail = "Proxied in Cloudflare, but the DNS automation expects this record DNS-only."
					} else {
						chk.Detail = "DNS-only in Cloudflare, but the DNS automation expects this record proxied."
					}
				default:
					chk.Status = "ok"
				}
			}
			recordSummary[chk.Status]++
			sc.Checks = append(sc.Checks, chk)
		}
		switch {
		case wrong > 0:
			sc.Status = "wrong"
		case missing > 0:
			sc.Status = "missing"
		default:
			sc.Status = "ok"
		}
		summary[sc.Status]++
		out = append(out, sc)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"checked": len(sites), "sites": out, "summary": summary, "record_summary": recordSummary,
		"ipv4": ipv4, "ipv6": ipv6, "proxied": proxied,
	})
}
