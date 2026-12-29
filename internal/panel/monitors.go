package panel

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/store"
)

const (
	monitorMinInterval    = 30
	monitorMaxInterval    = 3600
	monitorDefaultInt     = 60
	monitorAlertCooldown  = 30 * time.Minute
	monitorRawRetention   = 7 * 24 * time.Hour
	monitorDailyRetention = 90 * 24 * time.Hour
)

func validMonitorTarget(kind, target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return fmt.Errorf("target is required")
	}
	switch kind {
	case "http":
		u, err := url.Parse(target)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("HTTP monitor target must be a URL like https://example.com")
		}
		return nil
	case "tcp":
		host, port, err := net.SplitHostPort(target)
		if err != nil || host == "" || port == "" {
			return fmt.Errorf("TCP monitor target must be host:port like db.example.com:5432")
		}
		if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
			return fmt.Errorf("TCP port must be between 1 and 65535")
		}
		return nil
	default:
		return fmt.Errorf("monitor kind must be http or tcp")
	}
}

// checkMonitor performs one HTTP or TCP check and returns the new state.
func (s *Server) checkMonitor(ctx context.Context, m store.Monitor) store.MonitorState {
	now := s.nowTime().Unix()
	st := store.MonitorState{MonitorID: m.ID, CheckedAt: now}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	switch m.Kind {
	case "tcp":
		start := time.Now()
		d := net.Dialer{Timeout: 8 * time.Second}
		conn, err := d.DialContext(cctx, "tcp", m.Target)
		st.LatencyMS = time.Since(start).Milliseconds()
		if err != nil {
			st.Error = truncateHealthError(err.Error())
			return st
		}
		_ = conn.Close()
		st.OK = true
		return st
	default:
		req, err := http.NewRequestWithContext(cctx, http.MethodGet, m.Target, nil)
		if err != nil {
			st.Error = "invalid URL: " + truncateHealthError(err.Error())
			return st
		}
		req.Header.Set("User-Agent", "LibreCP-Monitor/1.0")
		start := time.Now()
		resp, err := s.siteHealth.Do(req)
		st.LatencyMS = time.Since(start).Milliseconds()
		if err != nil {
			st.Error = truncateHealthError(err.Error())
			return st
		}
		resp.Body.Close()
		st.StatusCode = resp.StatusCode
		if resp.StatusCode >= 200 && resp.StatusCode < 400 {
			st.OK = true
		} else {
			st.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return st
	}
}

// runMonitorChecks checks every enabled monitor whose interval has elapsed,
// stores results and sends down/recovery alerts plus workflow triggers.
func (s *Server) runMonitorChecks(ctx context.Context) {
	monitors, err := s.store.ListMonitors()
	if err != nil {
		return
	}
	now := s.nowTime().Unix()
	due := make([]store.Monitor, 0, len(monitors))
	for _, m := range monitors {
		if !m.Enabled {
			continue
		}
		if m.State.CheckedAt > 0 && now-m.State.CheckedAt < int64(m.IntervalSec) {
			continue
		}
		due = append(due, m)
	}
	if len(due) == 0 {
		return
	}
	results := make([]store.MonitorState, len(due))
	var wg sync.WaitGroup
	for i := range due {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = s.checkMonitor(ctx, due[i])
		}(i)
	}
	wg.Wait()

	cfg, _ := s.loadNotificationConfig()
	for i, m := range due {
		st := results[i]
		prev := m.State
		if st.OK {
			st.LastOKAt = st.CheckedAt
			st.ConsecutiveFailures = 0
		} else {
			st.LastOKAt = prev.LastOKAt
			st.ConsecutiveFailures = prev.ConsecutiveFailures + 1
		}
		_ = s.store.SaveMonitorState(st)
		_ = s.store.AddMonitorCheck(store.MonitorCheck{MonitorID: m.ID, OK: st.OK, StatusCode: st.StatusCode, LatencyMS: st.LatencyMS, Error: st.Error, CheckedAt: st.CheckedAt})

		key := fmt.Sprintf("monitor:%d", m.ID)
		ast, _ := s.store.AlertState(key)
		if !st.OK && st.ConsecutiveFailures >= 2 && !ast.Active {
			subject := "Monitor down: " + m.Name
			body := fmt.Sprintf("Monitor %q (%s %s) failed %d checks in a row.\n\nTarget: %s\nError: %s\nLast success: %s\nHost: %s",
				m.Name, m.Kind, m.Target, st.ConsecutiveFailures, m.Target, st.Error, lastOKText(st.LastOKAt), hostnameForAlert()) + notificationTrailer()
			s.dispatchNotification(cfg, "monitor.down", subject, body)
			ast.Active = true
			ast.LastSentAt = now
			ast.Detail = st.Error
			ast.UpdatedAt = now
			_ = s.store.SaveAlertState(ast)
			s.fireWorkflows(ctx, "monitor_down", map[string]string{"monitor": m.Name, "target": m.Target, "error": st.Error, "kind": m.Kind})
		} else if st.OK && ast.Active {
			subject := "Monitor recovered: " + m.Name
			body := fmt.Sprintf("Monitor %q (%s %s) is answering again.\n\nTarget: %s\nLatency: %d ms\nHost: %s",
				m.Name, m.Kind, m.Target, m.Target, st.LatencyMS, hostnameForAlert()) + notificationTrailer()
			s.dispatchNotification(cfg, "monitor.down", subject, body)
			ast.Active = false
			ast.LastSentAt = now
			ast.Detail = fmt.Sprintf("ok (%d ms)", st.LatencyMS)
			ast.UpdatedAt = now
			_ = s.store.SaveAlertState(ast)
			s.fireWorkflows(ctx, "monitor_up", map[string]string{"monitor": m.Name, "target": m.Target, "latency_ms": strconv.FormatInt(st.LatencyMS, 10), "kind": m.Kind})
		}
	}

	// Prune raw checks (7 days) and daily rollups (90 days) once in a while.
	if now%3600 < 15 {
		_ = s.store.PruneMonitorChecks(now - int64(monitorRawRetention/time.Second))
		_ = s.store.PruneMonitorDaily(time.Unix(now-int64(monitorDailyRetention/time.Second), 0).UTC().Format("2006-01-02"))
		_ = s.store.PruneSiteDaily(time.Unix(now-int64(monitorDailyRetention/time.Second), 0).UTC().Format("2006-01-02"))
	}
}

// StartMonitorLoop runs due monitor checks every 10 seconds.
func (s *Server) StartMonitorLoop(ctx context.Context) {
	go func() {
		s.runMonitorChecks(ctx)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.runMonitorChecks(ctx)
			}
		}
	}()
}

// ---------- Monitor handlers ----------

type monitorRequest struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Target      string `json:"target"`
	IntervalSec int    `json:"interval_sec"`
	Enabled     *bool  `json:"enabled"`
}

func validateMonitorRequest(req monitorRequest) (store.Monitor, error) {
	out := store.Monitor{
		Name: strings.TrimSpace(req.Name), Kind: strings.ToLower(strings.TrimSpace(req.Kind)),
		Target: strings.TrimSpace(req.Target), IntervalSec: req.IntervalSec, Enabled: true,
	}
	if out.Name == "" {
		return out, fmt.Errorf("name is required")
	}
	if len(out.Name) > 80 {
		return out, fmt.Errorf("name must be 80 characters or fewer")
	}
	if out.Kind == "" {
		out.Kind = "http"
	}
	if err := validMonitorTarget(out.Kind, out.Target); err != nil {
		return out, err
	}
	if out.IntervalSec == 0 {
		out.IntervalSec = monitorDefaultInt
	}
	if out.IntervalSec < monitorMinInterval || out.IntervalSec > monitorMaxInterval {
		return out, fmt.Errorf("interval must be between %d and %d seconds", monitorMinInterval, monitorMaxInterval)
	}
	if req.Enabled != nil {
		out.Enabled = *req.Enabled
	}
	return out, nil
}

func (s *Server) handleListMonitors(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListMonitors()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load monitors.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateMonitor(w http.ResponseWriter, r *http.Request) {
	var req monitorRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	m, err := validateMonitorRequest(req)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.store.CreateMonitor(m)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not create the monitor.")
		return
	}
	s.audit(r, "monitor.create", created.Name, "success", created.Kind+" "+created.Target)
	writeJSON(w, http.StatusCreated, map[string]any{"monitor": created})
}

func (s *Server) handleGetMonitor(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Monitor not found.")
		return
	}
	m, err := s.store.MonitorByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Monitor not found.")
		return
	}
	fromDay := s.nowTime().UTC().AddDate(0, 0, -89).Format("2006-01-02")
	daily, _ := s.store.ListMonitorDaily(id, fromDay)
	checks, _ := s.store.ListMonitorChecks(id, 50)
	writeJSON(w, http.StatusOK, map[string]any{"monitor": m, "daily": daily, "checks": checks})
}

func (s *Server) handleUpdateMonitor(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Monitor not found.")
		return
	}
	existing, err := s.store.MonitorByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Monitor not found.")
		return
	}
	var req monitorRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	m, err := validateMonitorRequest(req)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	m.ID = existing.ID
	m.CreatedAt = existing.CreatedAt
	if err := s.store.UpdateMonitor(m); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not save the monitor.")
		return
	}
	s.audit(r, "monitor.update", m.Name, "success", m.Kind+" "+m.Target)
	updated, _ := s.store.MonitorByID(id)
	writeJSON(w, http.StatusOK, map[string]any{"monitor": updated})
}

func (s *Server) handleDeleteMonitor(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Monitor not found.")
		return
	}
	m, err := s.store.MonitorByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Monitor not found.")
		return
	}
	if err := s.store.DeleteMonitor(id); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not delete the monitor.")
		return
	}
	s.audit(r, "monitor.delete", m.Name, "success", m.Kind+" "+m.Target)
	writeJSON(w, http.StatusOK, map[string]any{"message": "Monitor deleted."})
}

func (s *Server) handleCheckMonitorNow(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Monitor not found.")
		return
	}
	m, err := s.store.MonitorByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Monitor not found.")
		return
	}
	st := s.checkMonitor(r.Context(), m)
	prev := m.State
	if st.OK {
		st.LastOKAt = st.CheckedAt
	} else {
		st.LastOKAt = prev.LastOKAt
		st.ConsecutiveFailures = prev.ConsecutiveFailures + 1
	}
	_ = s.store.SaveMonitorState(st)
	_ = s.store.AddMonitorCheck(store.MonitorCheck{MonitorID: m.ID, OK: st.OK, StatusCode: st.StatusCode, LatencyMS: st.LatencyMS, Error: st.Error, CheckedAt: st.CheckedAt})
	writeJSON(w, http.StatusOK, map[string]any{"state": st})
}

// ---------- Incidents ----------

type incidentRequest struct {
	Title   string `json:"title"`
	Impact  string `json:"impact"`
	Status  string `json:"status"`
	Message string `json:"message"`
	PageID  int64  `json:"page_id"`
}

func validIncidentImpact(v string) bool {
	switch v {
	case "degraded", "partial_outage", "major_outage":
		return true
	}
	return false
}

func validIncidentStatus(v string) bool {
	switch v {
	case "investigating", "identified", "monitoring", "resolved":
		return true
	}
	return false
}

func (s *Server) handleListIncidents(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListIncidents(false)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load incidents.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateIncident(w http.ResponseWriter, r *http.Request) {
	var req incidentRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	in := store.Incident{Title: strings.TrimSpace(req.Title), Impact: strings.ToLower(strings.TrimSpace(req.Impact)),
		Status: strings.ToLower(strings.TrimSpace(req.Status)), Message: strings.TrimSpace(req.Message), PageID: req.PageID}
	if in.Title == "" {
		s.fail(w, http.StatusBadRequest, "title is required")
		return
	}
	if in.Impact == "" {
		in.Impact = "degraded"
	}
	if !validIncidentImpact(in.Impact) {
		s.fail(w, http.StatusBadRequest, "impact must be degraded, partial_outage or major_outage")
		return
	}
	if in.Status == "" {
		in.Status = "investigating"
	}
	if !validIncidentStatus(in.Status) {
		s.fail(w, http.StatusBadRequest, "status must be investigating, identified, monitoring or resolved")
		return
	}
	created, err := s.store.CreateIncident(in)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not post the incident.")
		return
	}
	s.audit(r, "incident.create", created.Title, "success", created.Impact+" / "+created.Status)
	writeJSON(w, http.StatusCreated, map[string]any{"incident": created})
}

func (s *Server) handleUpdateIncident(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Incident not found.")
		return
	}
	if _, err := s.store.IncidentByID(id); err != nil {
		s.fail(w, http.StatusNotFound, "Incident not found.")
		return
	}
	var req struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Status = strings.ToLower(strings.TrimSpace(req.Status))
	if req.Status != "" && !validIncidentStatus(req.Status) {
		s.fail(w, http.StatusBadRequest, "status must be investigating, identified, monitoring or resolved")
		return
	}
	if strings.TrimSpace(req.Message) == "" && req.Status == "" {
		s.fail(w, http.StatusBadRequest, "send a status, a message or both")
		return
	}
	updated, err := s.store.AddIncidentUpdate(id, req.Status, strings.TrimSpace(req.Message))
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not update the incident.")
		return
	}
	s.audit(r, "incident.update", updated.Title, "success", updated.Status)
	writeJSON(w, http.StatusOK, map[string]any{"incident": updated})
}

func (s *Server) handleDeleteIncident(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Incident not found.")
		return
	}
	in, err := s.store.IncidentByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Incident not found.")
		return
	}
	if err := s.store.DeleteIncident(id); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not delete the incident.")
		return
	}
	s.audit(r, "incident.delete", in.Title, "success", "")
	writeJSON(w, http.StatusOK, map[string]any{"message": "Incident deleted."})
}
