package panel

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/store"
)

var statusSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,48}$`)

// StatusBar is one day's uptime on a status page.
type StatusBar struct {
	Day    string  `json:"day"`
	Uptime float64 `json:"uptime"` // -1 when there is no data for the day
	Checks int     `json:"checks"`
}

// StatusItemView is one monitor or website as shown on a status page.
type StatusItemView struct {
	Kind       string      `json:"kind"`
	RefID      int64       `json:"ref_id"`
	Name       string      `json:"name"`
	Status     string      `json:"status"` // operational | degraded | down | unknown
	StatusCode int         `json:"status_code"`
	LatencyMS  int64       `json:"latency_ms"`
	Error      string      `json:"error,omitempty"`
	Uptime90   float64     `json:"uptime_90"`
	Bars       []StatusBar `json:"bars"`
}

// StatusView is the computed public view of a status page.
type StatusView struct {
	Page      store.StatusPage `json:"page"`
	State     string           `json:"state"` // operational | degraded | partial_outage | major_outage
	Items     []StatusItemView `json:"items"`
	Incidents []store.Incident `json:"incidents"`
	UpdatedAt int64            `json:"updated_at"`
}

func (s *Server) statusBarDays() []string {
	today := s.nowTime().UTC()
	days := make([]string, 0, 90)
	for i := 89; i >= 0; i-- {
		days = append(days, today.AddDate(0, 0, -i).Format("2006-01-02"))
	}
	return days
}

func percent(ok, total int) float64 {
	if total <= 0 {
		return -1
	}
	return float64(int(float64(ok)*1000/float64(total)+0.5)) / 10
}

func (s *Server) buildMonitorItem(m store.Monitor, name, mode string) (StatusItemView, bool) {
	st := m.State
	item := StatusItemView{Kind: "monitor", RefID: m.ID, Name: name, LatencyMS: st.LatencyMS, StatusCode: st.StatusCode, Error: st.Error}
	switch {
	case st.CheckedAt == 0:
		item.Status = "unknown"
	case st.OK:
		item.Status = "operational"
	case st.ConsecutiveFailures >= 2:
		item.Status = "down"
	default:
		item.Status = "degraded"
	}
	days := s.statusBarDays()
	fromDay := days[0]
	daily, _ := s.store.ListMonitorDaily(m.ID, fromDay)
	byDay := map[string]store.MonitorDaily{}
	for _, d := range daily {
		byDay[d.Day] = d
	}
	totalChecks, totalOK := 0, 0
	item.Bars = make([]StatusBar, 0, len(days))
	for _, day := range days {
		d, ok := byDay[day]
		if !ok || d.Checks == 0 {
			item.Bars = append(item.Bars, StatusBar{Day: day, Uptime: -1})
			continue
		}
		item.Bars = append(item.Bars, StatusBar{Day: day, Uptime: percent(d.OK, d.Checks), Checks: d.Checks})
		totalChecks += d.Checks
		totalOK += d.OK
	}
	item.Uptime90 = percent(totalOK, totalChecks)
	if mode == "problems" && item.Status == "operational" {
		return item, false
	}
	return item, true
}

func (s *Server) buildSiteItem(site store.Site, health store.SiteHealth, name, mode string) (StatusItemView, bool) {
	item := StatusItemView{Kind: "site", RefID: site.ID, Name: name, LatencyMS: health.LatencyMS, StatusCode: health.StatusCode, Error: health.Error}
	switch {
	case health.CheckedAt == 0:
		item.Status = "unknown"
	case health.OK:
		item.Status = "operational"
	case health.ConsecutiveFailures >= 2:
		item.Status = "down"
	default:
		item.Status = "degraded"
	}
	days := s.statusBarDays()
	daily, _ := s.store.ListSiteDaily(site.ID, days[0])
	byDay := map[string]store.SiteDaily{}
	for _, d := range daily {
		byDay[d.Day] = d
	}
	totalChecks, totalOK := 0, 0
	item.Bars = make([]StatusBar, 0, len(days))
	for _, day := range days {
		d, ok := byDay[day]
		if !ok || d.Checks == 0 {
			item.Bars = append(item.Bars, StatusBar{Day: day, Uptime: -1})
			continue
		}
		item.Bars = append(item.Bars, StatusBar{Day: day, Uptime: percent(d.OK, d.Checks), Checks: d.Checks})
		totalChecks += d.Checks
		totalOK += d.OK
	}
	item.Uptime90 = percent(totalOK, totalChecks)
	if mode == "problems" && item.Status == "operational" {
		return item, false
	}
	return item, true
}

func incidentOpenForPage(inc store.Incident, pageID int64) bool {
	return inc.Status != "resolved" && (inc.PageID == 0 || inc.PageID == pageID)
}

// buildStatusView computes the public state of a status page.
func (s *Server) buildStatusView(page store.StatusPage) StatusView {
	view := StatusView{Page: page, State: "operational", Items: []StatusItemView{}, Incidents: []store.Incident{}, UpdatedAt: s.nowTime().Unix()}
	healthBySite := map[int64]store.SiteHealth{}
	if rows, err := s.store.ListSiteHealth(); err == nil {
		for _, h := range rows {
			healthBySite[h.SiteID] = h
		}
	}
	for _, it := range page.Items {
		name := it.Name
		switch it.Kind {
		case "monitor":
			m, err := s.store.MonitorByID(it.RefID)
			if err != nil {
				continue
			}
			if name == "" {
				name = m.Name
			}
			if v, ok := s.buildMonitorItem(m, name, it.Mode); ok {
				view.Items = append(view.Items, v)
			}
		case "site":
			site, err := s.store.SiteByID(it.RefID)
			if err != nil {
				continue
			}
			if name == "" {
				name = site.Domain
			}
			if v, ok := s.buildSiteItem(site, healthBySite[site.ID], name, it.Mode); ok {
				view.Items = append(view.Items, v)
			}
		}
	}
	down, degraded := 0, 0
	for _, it := range view.Items {
		switch it.Status {
		case "down":
			down++
		case "degraded":
			degraded++
		}
	}
	switch {
	case down > 0 && down*2 >= len(view.Items):
		view.State = "major_outage"
	case down > 0:
		view.State = "partial_outage"
	case degraded > 0:
		view.State = "degraded"
	}
	if incidents, err := s.store.ListIncidents(false); err == nil {
		for _, in := range incidents {
			if in.PageID != 0 && in.PageID != page.ID {
				continue
			}
			if in.ResolvedAt > 0 && in.ResolvedAt < s.nowTime().AddDate(0, 0, -14).Unix() {
				continue
			}
			view.Incidents = append(view.Incidents, in)
			if incidentOpenForPage(in, page.ID) {
				switch in.Impact {
				case "major_outage":
					view.State = "major_outage"
				case "partial_outage":
					if view.State != "major_outage" {
						view.State = "partial_outage"
					}
				case "degraded":
					if view.State == "operational" {
						view.State = "degraded"
					}
				}
			}
		}
	}
	return view
}

// ---------- Status page handlers ----------

type statusPageRequest struct {
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Visibility  string `json:"visibility"`
	Enabled     *bool  `json:"enabled"`
	Notice      string `json:"notice"`
	NoticeType  string `json:"notice_type"`
	ShowUptime  *bool  `json:"show_uptime"`
}

func (s *Server) handleListStatusPages(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListStatusPages()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load status pages.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateStatusPage(w http.ResponseWriter, r *http.Request) {
	var req statusPageRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	p := store.StatusPage{Slug: strings.ToLower(strings.TrimSpace(req.Slug)), Title: strings.TrimSpace(req.Title),
		Description: strings.TrimSpace(req.Description), Visibility: strings.ToLower(strings.TrimSpace(req.Visibility)),
		Enabled: true, Notice: strings.TrimSpace(req.Notice), NoticeType: strings.ToLower(strings.TrimSpace(req.NoticeType)), ShowUptime: true}
	if !statusSlugRe.MatchString(p.Slug) {
		s.fail(w, http.StatusBadRequest, "slug must be 2-49 lowercase letters, digits or dashes (for example status)")
		return
	}
	if p.Title == "" {
		p.Title = "Status"
	}
	if p.Visibility == "" {
		p.Visibility = "public"
	}
	if p.Visibility != "public" && p.Visibility != "private" {
		s.fail(w, http.StatusBadRequest, "visibility must be public or private")
		return
	}
	if p.NoticeType == "" {
		p.NoticeType = "notice"
	}
	if p.NoticeType != "notice" && p.NoticeType != "maintenance" && p.NoticeType != "incident" {
		s.fail(w, http.StatusBadRequest, "notice_type must be notice, maintenance or incident")
		return
	}
	if req.Enabled != nil {
		p.Enabled = *req.Enabled
	}
	if req.ShowUptime != nil {
		p.ShowUptime = *req.ShowUptime
	}
	created, err := s.store.CreateStatusPage(p)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			s.fail(w, http.StatusBadRequest, "A status page with that slug already exists.")
			return
		}
		s.fail(w, http.StatusInternalServerError, "Could not create the status page.")
		return
	}
	s.audit(r, "status_page.create", created.Slug, "success", created.Title)
	writeJSON(w, http.StatusCreated, map[string]any{"page": created})
}

func (s *Server) handleUpdateStatusPage(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Status page not found.")
		return
	}
	existing, err := s.store.StatusPageByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Status page not found.")
		return
	}
	var req statusPageRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	p := existing
	if req.Slug != "" {
		p.Slug = strings.ToLower(strings.TrimSpace(req.Slug))
	}
	if p.Slug != existing.Slug && !statusSlugRe.MatchString(p.Slug) {
		s.fail(w, http.StatusBadRequest, "slug must be 2-49 lowercase letters, digits or dashes")
		return
	}
	if req.Title != "" {
		p.Title = strings.TrimSpace(req.Title)
	}
	p.Description = strings.TrimSpace(req.Description)
	if req.Visibility != "" {
		p.Visibility = strings.ToLower(strings.TrimSpace(req.Visibility))
	}
	if p.Visibility != "public" && p.Visibility != "private" {
		s.fail(w, http.StatusBadRequest, "visibility must be public or private")
		return
	}
	if req.Enabled != nil {
		p.Enabled = *req.Enabled
	}
	p.Notice = strings.TrimSpace(req.Notice)
	if req.NoticeType != "" {
		p.NoticeType = strings.ToLower(strings.TrimSpace(req.NoticeType))
	}
	if p.NoticeType != "notice" && p.NoticeType != "maintenance" && p.NoticeType != "incident" {
		s.fail(w, http.StatusBadRequest, "notice_type must be notice, maintenance or incident")
		return
	}
	if req.ShowUptime != nil {
		p.ShowUptime = *req.ShowUptime
	}
	if err := s.store.UpdateStatusPage(p); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not save the status page.")
		return
	}
	s.audit(r, "status_page.update", p.Slug, "success", p.Title)
	saved, _ := s.store.StatusPageByID(id)
	writeJSON(w, http.StatusOK, map[string]any{"page": saved})
}

func (s *Server) handleDeleteStatusPage(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Status page not found.")
		return
	}
	p, err := s.store.StatusPageByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Status page not found.")
		return
	}
	if err := s.store.DeleteStatusPage(id); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not delete the status page.")
		return
	}
	s.audit(r, "status_page.delete", p.Slug, "success", "")
	writeJSON(w, http.StatusOK, map[string]any{"message": "Status page deleted."})
}

func (s *Server) handleSetStatusPageItems(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Status page not found.")
		return
	}
	if _, err := s.store.StatusPageByID(id); err != nil {
		s.fail(w, http.StatusNotFound, "Status page not found.")
		return
	}
	var req struct {
		Items []store.StatusPageItem `json:"items"`
	}
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Items) > 200 {
		s.fail(w, http.StatusBadRequest, "a status page can show up to 200 items")
		return
	}
	clean := make([]store.StatusPageItem, 0, len(req.Items))
	for _, it := range req.Items {
		it.Kind = strings.ToLower(strings.TrimSpace(it.Kind))
		it.Mode = strings.ToLower(strings.TrimSpace(it.Mode))
		it.Name = strings.TrimSpace(it.Name)
		if it.Kind != "monitor" && it.Kind != "site" {
			s.fail(w, http.StatusBadRequest, "item kind must be monitor or site")
			return
		}
		if it.Mode == "" {
			it.Mode = "on"
		}
		if it.Mode != "on" && it.Mode != "problems" {
			s.fail(w, http.StatusBadRequest, "item mode must be on or problems")
			return
		}
		if it.Kind == "monitor" {
			if _, err := s.store.MonitorByID(it.RefID); err != nil {
				s.fail(w, http.StatusBadRequest, "monitor not found")
				return
			}
		} else if _, err := s.store.SiteByID(it.RefID); err != nil {
			s.fail(w, http.StatusBadRequest, "site not found")
			return
		}
		if len(it.Name) > 80 {
			it.Name = it.Name[:80]
		}
		clean = append(clean, it)
	}
	if err := s.store.ReplaceStatusPageItems(id, clean); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not save the status page items.")
		return
	}
	s.audit(r, "status_page.items", strconv.FormatInt(id, 10), "success", fmt.Sprintf("%d items", len(clean)))
	saved, _ := s.store.StatusPageByID(id)
	writeJSON(w, http.StatusOK, map[string]any{"page": saved})
}

// ---------- Public status endpoints ----------

// statusPageForRequest loads a page for public access, writing 404/403 when it is not available.
func (s *Server) statusPageForRequest(w http.ResponseWriter, r *http.Request, slug string) (store.StatusPage, bool) {
	page, err := s.store.StatusPageBySlug(slug)
	if err != nil || !page.Enabled {
		writeError(w, http.StatusNotFound, "Status page not found.")
		return page, false
	}
	if page.Visibility == "private" {
		// Private pages require an authenticated session.
		if s.sessionFromRequest(r) == nil {
			writeError(w, http.StatusNotFound, "Status page not found.")
			return page, false
		}
	}
	return page, true
}

func statusColor(status string) string {
	switch status {
	case "operational":
		return "#16a34a"
	case "degraded":
		return "#d97706"
	case "down", "major_outage":
		return "#dc2626"
	case "partial_outage":
		return "#ea580c"
	}
	return "#6b7280"
}

func statusLabel(status string) string {
	switch status {
	case "operational":
		return "Operational"
	case "degraded":
		return "Degraded"
	case "down":
		return "Down"
	case "unknown":
		return "Not checked yet"
	}
	return strings.ReplaceAll(status, "_", " ")
}

func barColor(uptime float64) string {
	if uptime < 0 {
		return "#e5e7eb"
	}
	if uptime >= 99.5 {
		return "#16a34a"
	}
	if uptime >= 90 {
		return "#d97706"
	}
	return "#dc2626"
}

func renderStatusHTML(v StatusView) string {
	esc := html.EscapeString
	var b strings.Builder
	page := v.Page
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>`)
	b.WriteString(esc(page.Title))
	b.WriteString(` · Status</title><style>
body{margin:0;font-family:system-ui,-apple-system,"Segoe UI",Roboto,sans-serif;background:#f8fafc;color:#0f172a}
.wrap{max-width:860px;margin:0 auto;padding:40px 20px 60px}
h1{font-size:26px;margin:0 0 6px}p.sub{color:#64748b;margin:0 0 24px}
.overall{display:flex;align-items:center;gap:10px;border-radius:10px;padding:14px 18px;font-weight:600;background:#fff;border:1px solid #e2e8f0;margin-bottom:18px}
.dot{width:12px;height:12px;border-radius:50%;display:inline-block}
.notice{border-radius:10px;padding:12px 16px;margin-bottom:18px;background:#fef3c7;border:1px solid #fcd34d;font-size:14px}
.card{background:#fff;border:1px solid #e2e8f0;border-radius:10px;padding:16px 18px;margin-bottom:14px}
.row{display:flex;justify-content:space-between;align-items:center;gap:12px}
.name{font-weight:600}.state{font-size:13px;font-weight:600}
.bars{display:flex;gap:2px;margin-top:12px;height:26px;align-items:flex-end}
.bar{flex:1;border-radius:2px;min-width:2px;height:26px}
.meta{color:#64748b;font-size:12px;margin-top:6px}
.inc{border-left:4px solid #dc2626;background:#fff;border-radius:8px;padding:12px 16px;margin-bottom:10px;border-top:1px solid #e2e8f0;border-right:1px solid #e2e8f0;border-bottom:1px solid #e2e8f0}
.inc h3{margin:0 0 4px;font-size:15px}.inc .tag{font-size:12px;font-weight:600;color:#b91c1c}
.inc p{margin:6px 0 0;font-size:14px;color:#334155;white-space:pre-wrap}
.inc .upd{margin-top:8px;padding-top:8px;border-top:1px dashed #e2e8f0;font-size:13px;color:#475569}
footer{margin-top:30px;color:#94a3b8;font-size:12px}
</style></head><body><div class="wrap">`)
	b.WriteString(`<h1>` + esc(page.Title) + `</h1>`)
	if page.Description != "" {
		b.WriteString(`<p class="sub">` + esc(page.Description) + `</p>`)
	}
	b.WriteString(`<div class="overall"><span class="dot" style="background:` + statusColor(v.State) + `"></span><span>` + esc(statusLabel(v.State)) + `</span></div>`)
	if page.Notice != "" {
		bg := "#fef3c7"
		if page.NoticeType == "incident" {
			bg = "#fee2e2"
		} else if page.NoticeType == "maintenance" {
			bg = "#e0f2fe"
		}
		b.WriteString(`<div class="notice" style="background:` + bg + `"><strong>` + esc(strings.ToUpper(page.NoticeType[:1])+page.NoticeType[1:]) + `:</strong> ` + esc(page.Notice) + `</div>`)
	}
	for _, in := range v.Incidents {
		if in.Status == "resolved" && in.ResolvedAt == 0 {
			continue
		}
		border := "#16a34a"
		if in.Status != "resolved" {
			border = "#dc2626"
		}
		b.WriteString(`<div class="inc" style="border-left-color:` + border + `"><div class="row"><h3>` + esc(in.Title) + `</h3><span class="tag">` + esc(statusLabel(in.Status)) + `</span></div>`)
		b.WriteString(`<p>` + esc(in.Message) + `</p>`)
		for _, u := range in.Updates {
			b.WriteString(`<div class="upd"><strong>` + esc(statusLabel(u.Status)) + `</strong> · ` + esc(time.Unix(u.CreatedAt, 0).UTC().Format("2006-01-02 15:04 UTC")) + ` — ` + esc(u.Message) + `</div>`)
		}
		b.WriteString(`</div>`)
	}
	for _, it := range v.Items {
		b.WriteString(`<div class="card"><div class="row"><span class="name">` + esc(it.Name) + `</span><span class="state" style="color:` + statusColor(it.Status) + `">` + esc(statusLabel(it.Status)) + `</span></div>`)
		if page.ShowUptime {
			b.WriteString(`<div class="bars">`)
			for _, bar := range it.Bars {
				title := bar.Day
				if bar.Uptime >= 0 {
					title += fmt.Sprintf(" — %.1f%% uptime", bar.Uptime)
				} else {
					title += " — no data"
				}
				b.WriteString(`<span class="bar" title="` + esc(title) + `" style="background:` + barColor(bar.Uptime) + `"></span>`)
			}
			b.WriteString(`</div>`)
			up := "no data yet"
			if it.Uptime90 >= 0 {
				up = fmt.Sprintf("%.2f%% uptime over 90 days", it.Uptime90)
			}
			b.WriteString(`<div class="meta">` + esc(up) + `</div>`)
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`<footer>Updated ` + esc(time.Unix(v.UpdatedAt, 0).UTC().Format("2006-01-02 15:04 UTC")) + ` · Powered by LibreCP</footer></div></body></html>`)
	return b.String()
}

func (s *Server) handlePublicStatus(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	wantJSON := strings.HasSuffix(slug, ".json")
	if wantJSON {
		slug = strings.TrimSuffix(slug, ".json")
	}
	page, ok := s.statusPageForRequest(w, r, slug)
	if !ok {
		return
	}
	view := s.buildStatusView(page)
	if wantJSON {
		writeJSON(w, http.StatusOK, view)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(renderStatusHTML(view)))
}

func (s *Server) handlePublicStatusBadge(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	page, ok := s.statusPageForRequest(w, r, slug)
	if !ok {
		return
	}
	view := s.buildStatusView(page)
	label := statusLabel(view.State)
	color := statusColor(view.State)
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="150" height="20" role="img" aria-label="status: %s"><rect width="60" height="20" fill="#1e293b"/><rect x="60" width="90" height="20" fill="%s"/><g fill="#fff" font-family="Verdana,sans-serif" font-size="11"><text x="8" y="14">status</text><text x="68" y="14">%s</text></g></svg>`, html.EscapeString(label), color, html.EscapeString(label))
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(svg))
}

var _ = context.Background
