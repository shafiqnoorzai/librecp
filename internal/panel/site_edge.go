package panel

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/shafiqnoorzai/librecp/internal/store"
)

const (
	edgeMaxRedirects = 20
	edgeMaxHeaders   = 20
	edgeMaxCacheTTL  = 31536000 // one year
)

var (
	edgeRedirectFromRe = regexp.MustCompile(`^/[A-Za-z0-9._~!$&'()*+,;=:@%/-]*$`)
	edgeHeaderNameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,63}$`)
)

// validateSiteEdge checks per-site redirects, custom headers, HSTS and cache
// settings before they are rendered into the Caddyfile.
func validateSiteEdge(in store.SiteEdge) (store.SiteEdge, error) {
	out := store.SiteEdge{
		HSTS: in.HSTS, HSTSSubdomains: in.HSTSSubdomains, StaticCacheTTL: in.StaticCacheTTL,
		Redirects: []store.SiteRedirect{}, CustomHeaders: []store.SiteHeader{},
	}
	if out.StaticCacheTTL < 0 || out.StaticCacheTTL > edgeMaxCacheTTL {
		return out, fmt.Errorf("static cache TTL must be between 0 and %d seconds", edgeMaxCacheTTL)
	}
	if out.StaticCacheTTL > 0 && out.StaticCacheTTL < 60 {
		return out, fmt.Errorf("static cache TTL must be at least 60 seconds (or 0 to turn caching off)")
	}
	if len(in.Redirects) > edgeMaxRedirects {
		return out, fmt.Errorf("at most %d redirects are allowed", edgeMaxRedirects)
	}
	seenFrom := map[string]bool{}
	for i, r := range in.Redirects {
		from := strings.TrimSpace(r.From)
		to := strings.TrimSpace(r.To)
		if from == "" || to == "" {
			return out, fmt.Errorf("redirect %d: enter both the path to match and the destination", i+1)
		}
		if len(from) > 200 || !edgeRedirectFromRe.MatchString(from) || strings.Contains(from, "..") {
			return out, fmt.Errorf("redirect %d: path must start with / and may use letters, digits and . _ ~ - / * (no spaces)", i+1)
		}
		if len(to) > 500 || strings.ContainsAny(to, " \t\r\n\"\\") {
			return out, fmt.Errorf("redirect %d: destination must not contain spaces, quotes, backslashes or control characters", i+1)
		}
		if !strings.HasPrefix(to, "/") && !strings.HasPrefix(to, "http://") && !strings.HasPrefix(to, "https://") {
			return out, fmt.Errorf("redirect %d: destination must start with / or http(s)://", i+1)
		}
		if (strings.HasPrefix(to, "http://") || strings.HasPrefix(to, "https://")) && len(to) <= len("https://") {
			return out, fmt.Errorf("redirect %d: destination URL is incomplete", i+1)
		}
		status := r.Status
		if status == 0 {
			status = 301
		}
		if status != 301 && status != 302 && status != 307 && status != 308 {
			return out, fmt.Errorf("redirect %d: status must be 301, 302, 307 or 308", i+1)
		}
		key := strings.ToLower(from)
		if seenFrom[key] {
			return out, fmt.Errorf("redirect %d: path %s is listed more than once", i+1, from)
		}
		seenFrom[key] = true
		out.Redirects = append(out.Redirects, store.SiteRedirect{From: from, To: to, Status: status})
	}
	if len(in.CustomHeaders) > edgeMaxHeaders {
		return out, fmt.Errorf("at most %d custom headers are allowed", edgeMaxHeaders)
	}
	seenHeader := map[string]bool{}
	for i, h := range in.CustomHeaders {
		name := strings.TrimSpace(h.Name)
		value := strings.TrimSpace(h.Value)
		if name == "" || value == "" {
			return out, fmt.Errorf("header %d: enter both the header name and value", i+1)
		}
		if !edgeHeaderNameRe.MatchString(name) {
			return out, fmt.Errorf("header %d: name must use letters, digits and dashes", i+1)
		}
		if len(value) > 500 || strings.ContainsAny(value, "\r\n") {
			return out, fmt.Errorf("header %d: value must be a single line of at most 500 characters", i+1)
		}
		lower := strings.ToLower(name)
		if lower == "strict-transport-security" {
			return out, fmt.Errorf("use the HSTS toggle instead of a Strict-Transport-Security header")
		}
		if seenHeader[lower] {
			return out, fmt.Errorf("header %d: %s is listed more than once", i+1, name)
		}
		seenHeader[lower] = true
		out.CustomHeaders = append(out.CustomHeaders, store.SiteHeader{Name: name, Value: value})
	}
	return out, nil
}

func (s *Server) edgeSite(r *http.Request) (store.Site, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return store.Site{}, appError(http.StatusNotFound, "Website not found.")
	}
	site, err := s.store.SiteByID(id)
	if err != nil {
		return store.Site{}, appError(http.StatusNotFound, "Website not found.")
	}
	return site, nil
}

func (s *Server) handleGetSiteEdge(w http.ResponseWriter, r *http.Request) {
	site, err := s.edgeSite(r)
	if err != nil {
		s.failApp(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site_id": site.ID, "domain": site.Domain, "tls_mode": site.TLSMode, "edge": site.Edge})
}

func (s *Server) handleUpdateSiteEdge(w http.ResponseWriter, r *http.Request) {
	site, err := s.edgeSite(r)
	if err != nil {
		s.failApp(w, err)
		return
	}
	var in store.SiteEdge
	if err := decodeJSON(r, &in); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	edge, err := validateSiteEdge(in)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if edge.HSTS && site.TLSMode == "off" {
		s.fail(w, http.StatusBadRequest, "HSTS needs HTTPS — this website's TLS mode is Off. Turn on TLS or disable HSTS.")
		return
	}
	old := site.Edge
	site.Edge = edge
	if err := s.store.UpdateSite(site); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not save edge settings.")
		return
	}
	sites, _ := s.store.ListSites()
	result, err := s.caddy.Sync(r.Context(), sites)
	if err != nil {
		site.Edge = old
		_ = s.store.UpdateSite(site)
		if restored, rerr := s.store.ListSites(); rerr == nil {
			_, _ = s.caddy.Sync(r.Context(), restored)
		}
		s.audit(r, "site.edge", site.Domain, "failed", err.Error())
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "site.edge", site.Domain, "success", fmt.Sprintf("Edge settings saved: %d redirect(s), %d header(s), HSTS=%v, static cache %ds", len(edge.Redirects), len(edge.CustomHeaders), edge.HSTS, edge.StaticCacheTTL))
	writeJSON(w, http.StatusOK, map[string]any{"edge": edge, "apply": result, "message": "Edge settings saved. " + result.Message})
}
