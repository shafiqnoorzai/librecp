package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---------- Monitors ----------

// Monitor is an external uptime check (HTTP or TCP).
type Monitor struct {
	ID          int64        `json:"id"`
	Name        string       `json:"name"`
	Kind        string       `json:"kind"` // http | tcp
	Target      string       `json:"target"`
	IntervalSec int          `json:"interval_sec"`
	Enabled     bool         `json:"enabled"`
	CreatedAt   int64        `json:"created_at"`
	UpdatedAt   int64        `json:"updated_at"`
	State       MonitorState `json:"state"`
}

// MonitorState is the latest result for a monitor.
type MonitorState struct {
	MonitorID           int64  `json:"monitor_id"`
	OK                  bool   `json:"ok"`
	StatusCode          int    `json:"status_code"`
	LatencyMS           int64  `json:"latency_ms"`
	Error               string `json:"error,omitempty"`
	CheckedAt           int64  `json:"checked_at"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
	LastOKAt            int64  `json:"last_ok_at"`
}

// MonitorCheck is one individual check result.
type MonitorCheck struct {
	ID         int64  `json:"id"`
	MonitorID  int64  `json:"monitor_id"`
	OK         bool   `json:"ok"`
	StatusCode int    `json:"status_code"`
	LatencyMS  int64  `json:"latency_ms"`
	Error      string `json:"error,omitempty"`
	CheckedAt  int64  `json:"checked_at"`
}

// MonitorDaily is a per-day uptime rollup kept for 90-day bars.
type MonitorDaily struct {
	MonitorID    int64  `json:"monitor_id"`
	Day          string `json:"day"`
	Checks       int    `json:"checks"`
	OK           int    `json:"ok"`
	AvgLatencyMS int64  `json:"avg_latency_ms"`
	MaxLatencyMS int64  `json:"max_latency_ms"`
}

func scanMonitor(row interface{ Scan(...any) error }) (Monitor, error) {
	var m Monitor
	var enabled int
	var stOK, stCode, stFails int
	var stLatency, stChecked, stLastOK int64
	var stErr string
	err := row.Scan(&m.ID, &m.Name, &m.Kind, &m.Target, &m.IntervalSec, &enabled, &m.CreatedAt, &m.UpdatedAt,
		&stOK, &stCode, &stLatency, &stErr, &stChecked, &stFails, &stLastOK)
	if err != nil {
		return m, err
	}
	m.Enabled = enabled != 0
	m.State = MonitorState{MonitorID: m.ID, OK: stOK != 0, StatusCode: stCode, LatencyMS: stLatency, Error: stErr,
		CheckedAt: stChecked, ConsecutiveFailures: stFails, LastOKAt: stLastOK}
	return m, nil
}

const monitorSelect = `SELECT m.id,m.name,m.kind,m.target,m.interval_sec,m.enabled,m.created_at,m.updated_at,
    COALESCE(s.ok,0),COALESCE(s.status_code,0),COALESCE(s.latency_ms,0),COALESCE(s.error,''),COALESCE(s.checked_at,0),COALESCE(s.consecutive_failures,0),COALESCE(s.last_ok_at,0)
    FROM monitors m LEFT JOIN monitor_state s ON s.monitor_id = m.id`

// ListMonitors returns every monitor with its latest state.
func (s *Store) ListMonitors() ([]Monitor, error) {
	rows, err := s.db.Query(monitorSelect + ` ORDER BY m.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Monitor{}
	for rows.Next() {
		m, err := scanMonitor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MonitorByID loads one monitor with its latest state.
func (s *Store) MonitorByID(id int64) (Monitor, error) {
	return scanMonitor(s.db.QueryRow(monitorSelect+` WHERE m.id = ?`, id))
}

// CreateMonitor inserts a monitor and an empty state row.
func (s *Store) CreateMonitor(m Monitor) (Monitor, error) {
	ts := now()
	if m.CreatedAt == 0 {
		m.CreatedAt = ts
	}
	m.UpdatedAt = ts
	res, err := s.db.Exec(`INSERT INTO monitors(name,kind,target,interval_sec,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
		m.Name, m.Kind, m.Target, m.IntervalSec, bit(m.Enabled), m.CreatedAt, m.UpdatedAt)
	if err != nil {
		return Monitor{}, err
	}
	id, _ := res.LastInsertId()
	_, _ = s.db.Exec(`INSERT OR IGNORE INTO monitor_state(monitor_id) VALUES(?)`, id)
	m.ID = id
	return s.MonitorByID(id)
}

// UpdateMonitor saves editable fields.
func (s *Store) UpdateMonitor(m Monitor) error {
	m.UpdatedAt = now()
	_, err := s.db.Exec(`UPDATE monitors SET name=?,kind=?,target=?,interval_sec=?,enabled=?,updated_at=? WHERE id=?`,
		m.Name, m.Kind, m.Target, m.IntervalSec, bit(m.Enabled), m.UpdatedAt, m.ID)
	return err
}

// DeleteMonitor removes a monitor and its history.
func (s *Store) DeleteMonitor(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM monitor_checks WHERE monitor_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM monitor_daily WHERE monitor_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM monitor_state WHERE monitor_id = ?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM monitors WHERE id = ?`, id)
	return err
}

// SaveMonitorState upserts the latest state for a monitor.
func (s *Store) SaveMonitorState(st MonitorState) error {
	_, err := s.db.Exec(`INSERT INTO monitor_state(monitor_id,ok,status_code,latency_ms,error,checked_at,consecutive_failures,last_ok_at)
        VALUES(?,?,?,?,?,?,?,?)
        ON CONFLICT(monitor_id) DO UPDATE SET ok=excluded.ok,status_code=excluded.status_code,latency_ms=excluded.latency_ms,
        error=excluded.error,checked_at=excluded.checked_at,consecutive_failures=excluded.consecutive_failures,last_ok_at=excluded.last_ok_at`,
		st.MonitorID, bit(st.OK), st.StatusCode, st.LatencyMS, st.Error, st.CheckedAt, st.ConsecutiveFailures, st.LastOKAt)
	return err
}

// AddMonitorCheck stores one check and updates the daily rollup.
func (s *Store) AddMonitorCheck(c MonitorCheck) error {
	if _, err := s.db.Exec(`INSERT INTO monitor_checks(monitor_id,ok,status_code,latency_ms,error,checked_at) VALUES(?,?,?,?,?,?)`,
		c.MonitorID, bit(c.OK), c.StatusCode, c.LatencyMS, c.Error, c.CheckedAt); err != nil {
		return err
	}
	day := utcDay(c.CheckedAt)
	okInc := 0
	if c.OK {
		okInc = 1
	}
	_, err := s.db.Exec(`INSERT INTO monitor_daily(monitor_id,day,checks,ok,avg_latency_ms,max_latency_ms) VALUES(?,?,1,?,?,?)
        ON CONFLICT(monitor_id,day) DO UPDATE SET
            avg_latency_ms = CAST((monitor_daily.avg_latency_ms * monitor_daily.checks + excluded.avg_latency_ms) / (monitor_daily.checks + 1) AS INTEGER),
            max_latency_ms = MAX(monitor_daily.max_latency_ms, excluded.max_latency_ms),
            checks = monitor_daily.checks + 1,
            ok = monitor_daily.ok + excluded.ok`,
		c.MonitorID, day, okInc, c.LatencyMS, c.LatencyMS)
	return err
}

// utcDay formats a unix timestamp as YYYY-MM-DD in UTC.
func utcDay(ts int64) string {
	if ts == 0 {
		return ""
	}
	return time.Unix(ts, 0).UTC().Format("2006-01-02")
}

// PruneMonitorChecks deletes raw checks older than cutoff.
func (s *Store) PruneMonitorChecks(cutoff int64) error {
	_, err := s.db.Exec(`DELETE FROM monitor_checks WHERE checked_at < ?`, cutoff)
	return err
}

// PruneMonitorDaily deletes daily rollups older than the given day (YYYY-MM-DD).
func (s *Store) PruneMonitorDaily(beforeDay string) error {
	_, err := s.db.Exec(`DELETE FROM monitor_daily WHERE day < ?`, beforeDay)
	return err
}

// ListMonitorChecks returns recent raw checks for a monitor, newest first.
func (s *Store) ListMonitorChecks(monitorID int64, limit int) ([]MonitorCheck, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT id,monitor_id,ok,status_code,latency_ms,error,checked_at FROM monitor_checks WHERE monitor_id = ? ORDER BY id DESC LIMIT ?`, monitorID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MonitorCheck{}
	for rows.Next() {
		var c MonitorCheck
		var ok int
		if err := rows.Scan(&c.ID, &c.MonitorID, &ok, &c.StatusCode, &c.LatencyMS, &c.Error, &c.CheckedAt); err != nil {
			return nil, err
		}
		c.OK = ok != 0
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListMonitorDaily returns daily rollups for a monitor from a day onward (ascending).
func (s *Store) ListMonitorDaily(monitorID int64, fromDay string) ([]MonitorDaily, error) {
	rows, err := s.db.Query(`SELECT monitor_id,day,checks,ok,avg_latency_ms,max_latency_ms FROM monitor_daily WHERE monitor_id = ? AND day >= ? ORDER BY day ASC`, monitorID, fromDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MonitorDaily{}
	for rows.Next() {
		var d MonitorDaily
		if err := rows.Scan(&d.MonitorID, &d.Day, &d.Checks, &d.OK, &d.AvgLatencyMS, &d.MaxLatencyMS); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SiteDaily is a per-day uptime rollup for a website health check.
type SiteDaily struct {
	SiteID int64  `json:"site_id"`
	Day    string `json:"day"`
	Checks int    `json:"checks"`
	OK     int    `json:"ok"`
}

// AddSiteDaily records one website health check in the daily rollup.
func (s *Store) AddSiteDaily(siteID int64, ok bool, ts int64) error {
	okInc := 0
	if ok {
		okInc = 1
	}
	_, err := s.db.Exec(`INSERT INTO site_daily(site_id,day,checks,ok) VALUES(?,?,1,?)
        ON CONFLICT(site_id,day) DO UPDATE SET checks = site_daily.checks + 1, ok = site_daily.ok + excluded.ok`,
		siteID, utcDay(ts), okInc)
	return err
}

// ListSiteDaily returns daily rollups for a site from a day onward (ascending).
func (s *Store) ListSiteDaily(siteID int64, fromDay string) ([]SiteDaily, error) {
	rows, err := s.db.Query(`SELECT site_id,day,checks,ok FROM site_daily WHERE site_id = ? AND day >= ? ORDER BY day ASC`, siteID, fromDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteDaily{}
	for rows.Next() {
		var d SiteDaily
		if err := rows.Scan(&d.SiteID, &d.Day, &d.Checks, &d.OK); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// PruneSiteDaily removes rollups older than the given day.
func (s *Store) PruneSiteDaily(beforeDay string) error {
	_, err := s.db.Exec(`DELETE FROM site_daily WHERE day < ?`, beforeDay)
	return err
}

// ---------- Incidents ----------

// Incident is a status-page announcement written by an operator.
type Incident struct {
	ID         int64            `json:"id"`
	Title      string           `json:"title"`
	Impact     string           `json:"impact"` // degraded | partial_outage | major_outage
	Status     string           `json:"status"` // investigating | identified | monitoring | resolved
	Message    string           `json:"message"`
	PageID     int64            `json:"page_id"`
	CreatedAt  int64            `json:"created_at"`
	UpdatedAt  int64            `json:"updated_at"`
	ResolvedAt int64            `json:"resolved_at"`
	Updates    []IncidentUpdate `json:"updates,omitempty"`
}

// IncidentUpdate is one update posted to an incident.
type IncidentUpdate struct {
	ID         int64  `json:"id"`
	IncidentID int64  `json:"incident_id"`
	Status     string `json:"status"`
	Message    string `json:"message"`
	CreatedAt  int64  `json:"created_at"`
}

// ListIncidents returns incidents newest first, optionally only unresolved.
func (s *Store) ListIncidents(onlyOpen bool) ([]Incident, error) {
	q := `SELECT id,title,impact,status,message,page_id,created_at,updated_at,resolved_at FROM incidents`
	if onlyOpen {
		q += ` WHERE status <> 'resolved'`
	}
	q += ` ORDER BY id DESC LIMIT 100`
	rows, err := s.db.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Incident{}
	for rows.Next() {
		var in Incident
		if err := rows.Scan(&in.ID, &in.Title, &in.Impact, &in.Status, &in.Message, &in.PageID, &in.CreatedAt, &in.UpdatedAt, &in.ResolvedAt); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		ups, err := s.incidentUpdates(out[i].ID)
		if err == nil {
			out[i].Updates = ups
		}
	}
	return out, nil
}

func (s *Store) incidentUpdates(id int64) ([]IncidentUpdate, error) {
	rows, err := s.db.Query(`SELECT id,incident_id,status,message,created_at FROM incident_updates WHERE incident_id = ? ORDER BY id ASC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IncidentUpdate{}
	for rows.Next() {
		var u IncidentUpdate
		if err := rows.Scan(&u.ID, &u.IncidentID, &u.Status, &u.Message, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// IncidentByID loads an incident with its updates.
func (s *Store) IncidentByID(id int64) (Incident, error) {
	var in Incident
	err := s.db.QueryRow(`SELECT id,title,impact,status,message,page_id,created_at,updated_at,resolved_at FROM incidents WHERE id = ?`, id).
		Scan(&in.ID, &in.Title, &in.Impact, &in.Status, &in.Message, &in.PageID, &in.CreatedAt, &in.UpdatedAt, &in.ResolvedAt)
	if err != nil {
		return in, err
	}
	in.Updates, _ = s.incidentUpdates(in.ID)
	return in, nil
}

// CreateIncident posts a new incident.
func (s *Store) CreateIncident(in Incident) (Incident, error) {
	ts := now()
	if in.CreatedAt == 0 {
		in.CreatedAt = ts
	}
	in.UpdatedAt = ts
	if in.Status == "resolved" {
		in.ResolvedAt = ts
	}
	res, err := s.db.Exec(`INSERT INTO incidents(title,impact,status,message,page_id,created_at,updated_at,resolved_at) VALUES(?,?,?,?,?,?,?,?)`,
		in.Title, in.Impact, in.Status, in.Message, in.PageID, in.CreatedAt, in.UpdatedAt, in.ResolvedAt)
	if err != nil {
		return Incident{}, err
	}
	id, _ := res.LastInsertId()
	_, _ = s.db.Exec(`INSERT INTO incident_updates(incident_id,status,message,created_at) VALUES(?,?,?,?)`, id, in.Status, in.Message, ts)
	return s.IncidentByID(id)
}

// AddIncidentUpdate appends an update and moves the incident's status.
func (s *Store) AddIncidentUpdate(id int64, status, message string) (Incident, error) {
	in, err := s.IncidentByID(id)
	if err != nil {
		return in, err
	}
	ts := now()
	if status == "" {
		status = in.Status
	}
	in.Status = status
	in.UpdatedAt = ts
	if status == "resolved" {
		in.ResolvedAt = ts
	}
	if _, err := s.db.Exec(`UPDATE incidents SET status=?,updated_at=?,resolved_at=? WHERE id=?`, in.Status, ts, in.ResolvedAt, id); err != nil {
		return in, err
	}
	if _, err := s.db.Exec(`INSERT INTO incident_updates(incident_id,status,message,created_at) VALUES(?,?,?,?)`, id, status, message, ts); err != nil {
		return in, err
	}
	return s.IncidentByID(id)
}

// DeleteIncident removes an incident and its updates.
func (s *Store) DeleteIncident(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM incident_updates WHERE incident_id = ?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM incidents WHERE id = ?`, id)
	return err
}

// ---------- Status pages ----------

// StatusPage is a public (or workspace-only) uptime page.
type StatusPage struct {
	ID          int64            `json:"id"`
	Slug        string           `json:"slug"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Visibility  string           `json:"visibility"` // public | private
	Enabled     bool             `json:"enabled"`
	Notice      string           `json:"notice"`
	NoticeType  string           `json:"notice_type"` // notice | maintenance | incident
	ShowUptime  bool             `json:"show_uptime"`
	CreatedAt   int64            `json:"created_at"`
	UpdatedAt   int64            `json:"updated_at"`
	Items       []StatusPageItem `json:"items"`
}

// StatusPageItem is one monitor or website shown on a status page.
type StatusPageItem struct {
	ID       int64  `json:"id"`
	PageID   int64  `json:"page_id"`
	Kind     string `json:"kind"` // monitor | site
	RefID    int64  `json:"ref_id"`
	Name     string `json:"name"`
	Mode     string `json:"mode"` // on | problems
	Position int    `json:"position"`
}

func scanStatusPage(row interface{ Scan(...any) error }) (StatusPage, error) {
	var p StatusPage
	var enabled, showUp int
	err := row.Scan(&p.ID, &p.Slug, &p.Title, &p.Description, &p.Visibility, &enabled, &p.Notice, &p.NoticeType, &showUp, &p.CreatedAt, &p.UpdatedAt)
	p.Enabled = enabled != 0
	p.ShowUptime = showUp != 0
	return p, err
}

const statusPageCols = `id,slug,title,description,visibility,enabled,notice,notice_type,show_uptime,created_at,updated_at`

// ListStatusPages returns every status page with its items.
func (s *Store) ListStatusPages() ([]StatusPage, error) {
	rows, err := s.db.Query(`SELECT ` + statusPageCols + ` FROM status_pages ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatusPage{}
	for rows.Next() {
		p, err := scanStatusPage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if items, err := s.StatusPageItems(out[i].ID); err == nil {
			out[i].Items = items
		}
	}
	return out, nil
}

// StatusPageByID loads one page with its items.
func (s *Store) StatusPageByID(id int64) (StatusPage, error) {
	p, err := scanStatusPage(s.db.QueryRow(`SELECT `+statusPageCols+` FROM status_pages WHERE id = ?`, id))
	if err != nil {
		return p, err
	}
	p.Items, _ = s.StatusPageItems(p.ID)
	return p, nil
}

// StatusPageBySlug loads one page by its URL slug.
func (s *Store) StatusPageBySlug(slug string) (StatusPage, error) {
	p, err := scanStatusPage(s.db.QueryRow(`SELECT `+statusPageCols+` FROM status_pages WHERE slug = ? COLLATE NOCASE`, slug))
	if err != nil {
		return p, err
	}
	p.Items, _ = s.StatusPageItems(p.ID)
	return p, nil
}

// StatusPageItems lists the items on a page in display order.
func (s *Store) StatusPageItems(pageID int64) ([]StatusPageItem, error) {
	rows, err := s.db.Query(`SELECT id,page_id,kind,ref_id,name,mode,position FROM status_page_items WHERE page_id = ? ORDER BY position ASC, id ASC`, pageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatusPageItem{}
	for rows.Next() {
		var it StatusPageItem
		if err := rows.Scan(&it.ID, &it.PageID, &it.Kind, &it.RefID, &it.Name, &it.Mode, &it.Position); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// CreateStatusPage inserts a page.
func (s *Store) CreateStatusPage(p StatusPage) (StatusPage, error) {
	ts := now()
	if p.CreatedAt == 0 {
		p.CreatedAt = ts
	}
	p.UpdatedAt = ts
	res, err := s.db.Exec(`INSERT INTO status_pages(slug,title,description,visibility,enabled,notice,notice_type,show_uptime,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		p.Slug, p.Title, p.Description, p.Visibility, bit(p.Enabled), p.Notice, p.NoticeType, bit(p.ShowUptime), p.CreatedAt, p.UpdatedAt)
	if err != nil {
		return StatusPage{}, err
	}
	id, _ := res.LastInsertId()
	return s.StatusPageByID(id)
}

// UpdateStatusPage saves a page's settings.
func (s *Store) UpdateStatusPage(p StatusPage) error {
	p.UpdatedAt = now()
	_, err := s.db.Exec(`UPDATE status_pages SET slug=?,title=?,description=?,visibility=?,enabled=?,notice=?,notice_type=?,show_uptime=?,updated_at=? WHERE id=?`,
		p.Slug, p.Title, p.Description, p.Visibility, bit(p.Enabled), p.Notice, p.NoticeType, bit(p.ShowUptime), p.UpdatedAt, p.ID)
	return err
}

// DeleteStatusPage removes a page and its items.
func (s *Store) DeleteStatusPage(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM status_page_items WHERE page_id = ?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM status_pages WHERE id = ?`, id)
	return err
}

// ReplaceStatusPageItems swaps the full item list for a page.
func (s *Store) ReplaceStatusPageItems(pageID int64, items []StatusPageItem) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM status_page_items WHERE page_id = ?`, pageID); err != nil {
		return err
	}
	for i, it := range items {
		if _, err := tx.Exec(`INSERT INTO status_page_items(page_id,kind,ref_id,name,mode,position) VALUES(?,?,?,?,?,?)`,
			pageID, it.Kind, it.RefID, it.Name, it.Mode, i); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---------- Log archive ----------

// LogEntry is one archived log line.
type LogEntry struct {
	ID      int64  `json:"id"`
	Source  string `json:"source"`
	Level   string `json:"level"` // info | warn | error
	Message string `json:"message"`
	Ts      int64  `json:"ts"`
}

// LogQuery filters archived log lines.
type LogQuery struct {
	Query  string
	Level  string
	Source string
	Since  int64
	Until  int64
	Limit  int
	Offset int
}

// InsertLogEntries stores a batch of lines in one transaction.
func (s *Store) InsertLogEntries(entries []LogEntry) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO log_entries(source,level,message,ts) VALUES(?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, e := range entries {
		if _, err := stmt.Exec(e.Source, e.Level, e.Message, e.Ts); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// QueryLogEntries searches the archive, newest first, with a total count.
func (s *Store) QueryLogEntries(q LogQuery) ([]LogEntry, int, error) {
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 200
	}
	where := []string{"1=1"}
	args := []any{}
	if q.Query = strings.TrimSpace(q.Query); q.Query != "" {
		where = append(where, "message LIKE ?")
		args = append(args, "%"+q.Query+"%")
	}
	if q.Level != "" && q.Level != "all" {
		where = append(where, "level = ?")
		args = append(args, q.Level)
	}
	if q.Source != "" && q.Source != "all" {
		where = append(where, "source = ?")
		args = append(args, q.Source)
	}
	if q.Since > 0 {
		where = append(where, "ts >= ?")
		args = append(args, q.Since)
	}
	if q.Until > 0 {
		where = append(where, "ts <= ?")
		args = append(args, q.Until)
	}
	clause := " WHERE " + strings.Join(where, " AND ")
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM log_entries`+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(`SELECT id,source,level,message,ts FROM log_entries`+clause+` ORDER BY ts DESC, id DESC LIMIT ? OFFSET ?`, append(args, q.Limit, q.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []LogEntry{}
	for rows.Next() {
		var e LogEntry
		if err := rows.Scan(&e.ID, &e.Source, &e.Level, &e.Message, &e.Ts); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// DeleteLogEntries removes archived lines matching the query and returns how many went.
func (s *Store) DeleteLogEntries(q LogQuery) (int64, error) {
	where := []string{"1=1"}
	args := []any{}
	if q.Query = strings.TrimSpace(q.Query); q.Query != "" {
		where = append(where, "message LIKE ?")
		args = append(args, "%"+q.Query+"%")
	}
	if q.Level != "" && q.Level != "all" {
		where = append(where, "level = ?")
		args = append(args, q.Level)
	}
	if q.Source != "" && q.Source != "all" {
		where = append(where, "source = ?")
		args = append(args, q.Source)
	}
	if q.Since > 0 {
		where = append(where, "ts >= ?")
		args = append(args, q.Since)
	}
	if q.Until > 0 {
		where = append(where, "ts <= ?")
		args = append(args, q.Until)
	}
	res, err := s.db.Exec(`DELETE FROM log_entries WHERE `+strings.Join(where, " AND "), args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// LogArchiveSources lists the distinct sources present in the archive.
func (s *Store) LogArchiveSources() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT source FROM log_entries ORDER BY source`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var src string
		if err := rows.Scan(&src); err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, rows.Err()
}

// LogArchiveStats returns line counts by level for the last day.
func (s *Store) LogArchiveStats(since int64) (info, warn, errCount int, err error) {
	err = s.db.QueryRow(`SELECT
        COALESCE(SUM(CASE WHEN level='info' THEN 1 ELSE 0 END),0),
        COALESCE(SUM(CASE WHEN level='warn' THEN 1 ELSE 0 END),0),
        COALESCE(SUM(CASE WHEN level='error' THEN 1 ELSE 0 END),0)
        FROM log_entries WHERE ts >= ?`, since).Scan(&info, &warn, &errCount)
	return
}

// PruneLogEntries deletes archived lines older than cutoff.
func (s *Store) PruneLogEntries(cutoff int64) error {
	_, err := s.db.Exec(`DELETE FROM log_entries WHERE ts < ?`, cutoff)
	return err
}

// LogCursor returns the last collected timestamp for a source.
func (s *Store) LogCursor(source string) (int64, error) {
	var ts int64
	err := s.db.QueryRow(`SELECT last_ts FROM log_cursors WHERE source = ?`, source).Scan(&ts)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return ts, err
}

// SetLogCursor records how far a source has been collected.
func (s *Store) SetLogCursor(source string, ts int64) error {
	_, err := s.db.Exec(`INSERT INTO log_cursors(source,last_ts) VALUES(?,?) ON CONFLICT(source) DO UPDATE SET last_ts = MAX(last_ts, excluded.last_ts)`, source, ts)
	return err
}

// ---------- OS updates ----------

// OSUpdate is one upgradable package from the system package manager.
type OSUpdate struct {
	Package   string `json:"package"`
	Installed string `json:"installed"`
	Candidate string `json:"candidate"`
	Security  bool   `json:"security"`
	Held      bool   `json:"held"`
	CheckedAt int64  `json:"checked_at"`
}

// OSUpdateRun records an install attempt.
type OSUpdateRun struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"`
	Packages   string `json:"packages"`
	Status     string `json:"status"`
	Detail     string `json:"detail"`
	StartedAt  int64  `json:"started_at"`
	FinishedAt int64  `json:"finished_at"`
}

// ReplaceOSUpdates swaps the cached update list.
func (s *Store) ReplaceOSUpdates(list []OSUpdate, checkedAt int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM os_updates`); err != nil {
		return err
	}
	for _, u := range list {
		if _, err := tx.Exec(`INSERT INTO os_updates(package,installed,candidate,security,checked_at) VALUES(?,?,?,?,?)`,
			u.Package, u.Installed, u.Candidate, bit(u.Security), checkedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListOSUpdates returns the cached updates with their hold state.
func (s *Store) ListOSUpdates() ([]OSUpdate, error) {
	rows, err := s.db.Query(`SELECT u.package,u.installed,u.candidate,u.security,u.checked_at, CASE WHEN h.package IS NULL THEN 0 ELSE 1 END
        FROM os_updates u LEFT JOIN os_update_holds h ON h.package = u.package ORDER BY u.security DESC, u.package ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OSUpdate{}
	for rows.Next() {
		var u OSUpdate
		var sec, held int
		if err := rows.Scan(&u.Package, &u.Installed, &u.Candidate, &sec, &u.CheckedAt, &held); err != nil {
			return nil, err
		}
		u.Security = sec != 0
		u.Held = held != 0
		out = append(out, u)
	}
	return out, rows.Err()
}

// SetOSUpdateHeld marks or unmarks a package as held.
func (s *Store) SetOSUpdateHeld(pkg string, held bool) error {
	if held {
		_, err := s.db.Exec(`INSERT INTO os_update_holds(package,held_at) VALUES(?,?) ON CONFLICT(package) DO NOTHING`, pkg, now())
		return err
	}
	_, err := s.db.Exec(`DELETE FROM os_update_holds WHERE package = ?`, pkg)
	return err
}

// CreateOSUpdateRun inserts a running install record.
func (s *Store) CreateOSUpdateRun(kind, packages, detail string) (OSUpdateRun, error) {
	run := OSUpdateRun{Kind: kind, Packages: packages, Status: "running", Detail: detail, StartedAt: now()}
	res, err := s.db.Exec(`INSERT INTO os_update_runs(kind,packages,status,detail,started_at) VALUES(?,?,?,?,?)`,
		run.Kind, run.Packages, run.Status, run.Detail, run.StartedAt)
	if err != nil {
		return run, err
	}
	run.ID, _ = res.LastInsertId()
	return run, nil
}

// FinishOSUpdateRun marks a run finished.
func (s *Store) FinishOSUpdateRun(id int64, status, detail string) error {
	_, err := s.db.Exec(`UPDATE os_update_runs SET status=?,detail=?,finished_at=? WHERE id=?`, status, detail, now(), id)
	return err
}

// ListOSUpdateRuns returns recent install runs, newest first.
func (s *Store) ListOSUpdateRuns(limit int) ([]OSUpdateRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.Query(`SELECT id,kind,packages,status,detail,started_at,finished_at FROM os_update_runs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OSUpdateRun{}
	for rows.Next() {
		var r OSUpdateRun
		if err := rows.Scan(&r.ID, &r.Kind, &r.Packages, &r.Status, &r.Detail, &r.StartedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---------- Workflows ----------

// Workflow is a triggered sequence of steps.
type Workflow struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Enabled       bool   `json:"enabled"`
	TriggerType   string `json:"trigger_type"` // manual | schedule | webhook | monitor_down | monitor_up | site_down | site_up | backup_failed
	TriggerConfig string `json:"trigger_config"`
	Steps         string `json:"steps"`
	WebhookToken  string `json:"webhook_token,omitempty"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
	LastRunAt     int64  `json:"last_run_at"`
}

// WorkflowRun is one execution of a workflow.
type WorkflowRun struct {
	ID           int64  `json:"id"`
	WorkflowID   int64  `json:"workflow_id"`
	WorkflowName string `json:"workflow_name"`
	Trigger      string `json:"trigger"`
	Status       string `json:"status"` // running | success | failed
	Detail       string `json:"detail"`
	Log          string `json:"log"`
	StartedAt    int64  `json:"started_at"`
	FinishedAt   int64  `json:"finished_at"`
}

func scanWorkflow(row interface{ Scan(...any) error }) (Workflow, error) {
	var w Workflow
	var enabled int
	err := row.Scan(&w.ID, &w.Name, &enabled, &w.TriggerType, &w.TriggerConfig, &w.Steps, &w.WebhookToken, &w.CreatedAt, &w.UpdatedAt, &w.LastRunAt)
	w.Enabled = enabled != 0
	return w, err
}

const workflowCols = `id,name,enabled,trigger_type,trigger_config,steps,webhook_token,created_at,updated_at,last_run_at`

// ListWorkflows returns every workflow.
func (s *Store) ListWorkflows() ([]Workflow, error) {
	rows, err := s.db.Query(`SELECT ` + workflowCols + ` FROM workflows ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Workflow{}
	for rows.Next() {
		w, err := scanWorkflow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// WorkflowByID loads one workflow.
func (s *Store) WorkflowByID(id int64) (Workflow, error) {
	return scanWorkflow(s.db.QueryRow(`SELECT `+workflowCols+` FROM workflows WHERE id = ?`, id))
}

// WorkflowByToken loads an enabled webhook-triggered workflow by its token.
func (s *Store) WorkflowByToken(token string) (Workflow, error) {
	return scanWorkflow(s.db.QueryRow(`SELECT `+workflowCols+` FROM workflows WHERE webhook_token = ? AND trigger_type = 'webhook' AND enabled = 1`, token))
}

// CreateWorkflow inserts a workflow.
func (s *Store) CreateWorkflow(w Workflow) (Workflow, error) {
	ts := now()
	w.CreatedAt, w.UpdatedAt = ts, ts
	res, err := s.db.Exec(`INSERT INTO workflows(name,enabled,trigger_type,trigger_config,steps,webhook_token,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
		w.Name, bit(w.Enabled), w.TriggerType, w.TriggerConfig, w.Steps, w.WebhookToken, w.CreatedAt, w.UpdatedAt)
	if err != nil {
		return Workflow{}, err
	}
	id, _ := res.LastInsertId()
	return s.WorkflowByID(id)
}

// UpdateWorkflow saves a workflow.
func (s *Store) UpdateWorkflow(w Workflow) error {
	w.UpdatedAt = now()
	_, err := s.db.Exec(`UPDATE workflows SET name=?,enabled=?,trigger_type=?,trigger_config=?,steps=?,webhook_token=?,updated_at=? WHERE id=?`,
		w.Name, bit(w.Enabled), w.TriggerType, w.TriggerConfig, w.Steps, w.WebhookToken, w.UpdatedAt, w.ID)
	return err
}

// DeleteWorkflow removes a workflow and its runs.
func (s *Store) DeleteWorkflow(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM workflow_runs WHERE workflow_id = ?`, id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM workflows WHERE id = ?`, id)
	return err
}

// TouchWorkflowRun updates last_run_at.
func (s *Store) TouchWorkflowRun(id, ts int64) error {
	_, err := s.db.Exec(`UPDATE workflows SET last_run_at=? WHERE id=?`, ts, id)
	return err
}

// CreateWorkflowRun inserts a running run.
func (s *Store) CreateWorkflowRun(r WorkflowRun) (WorkflowRun, error) {
	if r.StartedAt == 0 {
		r.StartedAt = now()
	}
	if r.Status == "" {
		r.Status = "running"
	}
	res, err := s.db.Exec(`INSERT INTO workflow_runs(workflow_id,workflow_name,trigger,status,detail,log,started_at) VALUES(?,?,?,?,?,?,?)`,
		r.WorkflowID, r.WorkflowName, r.Trigger, r.Status, r.Detail, r.Log, r.StartedAt)
	if err != nil {
		return r, err
	}
	r.ID, _ = res.LastInsertId()
	return r, nil
}

// FinishWorkflowRun completes a run with its log output.
func (s *Store) FinishWorkflowRun(id int64, status, detail, logText string) error {
	_, err := s.db.Exec(`UPDATE workflow_runs SET status=?,detail=?,log=?,finished_at=? WHERE id=?`, status, detail, logText, now(), id)
	return err
}

// ListWorkflowRuns returns recent runs, optionally for one workflow.
func (s *Store) ListWorkflowRuns(workflowID int64, limit int) ([]WorkflowRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT id,workflow_id,workflow_name,trigger,status,detail,log,started_at,finished_at FROM workflow_runs`
	args := []any{}
	if workflowID > 0 {
		q += ` WHERE workflow_id = ?`
		args = append(args, workflowID)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkflowRun{}
	for rows.Next() {
		var r WorkflowRun
		if err := rows.Scan(&r.ID, &r.WorkflowID, &r.WorkflowName, &r.Trigger, &r.Status, &r.Detail, &r.Log, &r.StartedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// WorkflowRunByID loads one run.
func (s *Store) WorkflowRunByID(id int64) (WorkflowRun, error) {
	var r WorkflowRun
	err := s.db.QueryRow(`SELECT id,workflow_id,workflow_name,trigger,status,detail,log,started_at,finished_at FROM workflow_runs WHERE id=?`, id).
		Scan(&r.ID, &r.WorkflowID, &r.WorkflowName, &r.Trigger, &r.Status, &r.Detail, &r.Log, &r.StartedAt, &r.FinishedAt)
	return r, err
}

// PruneWorkflowRuns keeps the newest keep runs per workflow.
func (s *Store) PruneWorkflowRuns(keep int) error {
	if keep <= 0 {
		keep = 100
	}
	_, err := s.db.Exec(`DELETE FROM workflow_runs WHERE id NOT IN (
        SELECT id FROM workflow_runs r2 WHERE r2.workflow_id = workflow_runs.workflow_id ORDER BY r2.id DESC LIMIT ?)`, keep)
	return err
}

// PruneBackupsByKind keeps the newest keep backups of each kind and returns the deleted rows.
func (s *Store) PruneBackupsByKind(keep int) ([]Backup, error) {
	if keep <= 0 {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT id,kind,target,filename,size,status,created_at,auto,offsite_at,offsite_error FROM backups
        WHERE id NOT IN (SELECT id FROM backups b2 WHERE b2.kind = backups.kind ORDER BY b2.id DESC LIMIT ?)`, keep)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Backup{}
	for rows.Next() {
		var b Backup
		var auto int
		if err := rows.Scan(&b.ID, &b.Kind, &b.Target, &b.Filename, &b.Size, &b.Status, &b.CreatedAt, &auto, &b.OffsiteAt, &b.OffsiteError); err != nil {
			return nil, err
		}
		b.Auto = auto != 0
		out = append(out, b)
	}
	return out, rows.Err()
}
