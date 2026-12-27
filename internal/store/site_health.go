package store

import "database/sql"

// ListSiteHealth returns the latest health check row for every checked site.
func (s *Store) ListSiteHealth() ([]SiteHealth, error) {
	rows, err := s.db.Query(`SELECT site_id,url,ok,status_code,latency_ms,error,checked_at,consecutive_failures,last_ok_at FROM site_health ORDER BY site_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteHealth{}
	for rows.Next() {
		var h SiteHealth
		var ok int
		if err := rows.Scan(&h.SiteID, &h.URL, &ok, &h.StatusCode, &h.LatencyMS, &h.Error, &h.CheckedAt, &h.ConsecutiveFailures, &h.LastOKAt); err != nil {
			return nil, err
		}
		h.OK = ok != 0
		out = append(out, h)
	}
	return out, rows.Err()
}

// SiteHealthByID returns the latest health check for one site (zero value when never checked).
func (s *Store) SiteHealthByID(siteID int64) (SiteHealth, error) {
	h := SiteHealth{SiteID: siteID}
	var ok int
	err := s.db.QueryRow(`SELECT url,ok,status_code,latency_ms,error,checked_at,consecutive_failures,last_ok_at FROM site_health WHERE site_id = ?`, siteID).
		Scan(&h.URL, &ok, &h.StatusCode, &h.LatencyMS, &h.Error, &h.CheckedAt, &h.ConsecutiveFailures, &h.LastOKAt)
	if err == sql.ErrNoRows {
		return h, nil
	}
	h.OK = ok != 0
	return h, err
}

// SaveSiteHealth upserts a site's latest health check.
func (s *Store) SaveSiteHealth(h SiteHealth) error {
	ok := 0
	if h.OK {
		ok = 1
	}
	_, err := s.db.Exec(`INSERT INTO site_health(site_id,url,ok,status_code,latency_ms,error,checked_at,consecutive_failures,last_ok_at)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(site_id) DO UPDATE SET url=excluded.url, ok=excluded.ok, status_code=excluded.status_code, latency_ms=excluded.latency_ms,
			error=excluded.error, checked_at=excluded.checked_at, consecutive_failures=excluded.consecutive_failures, last_ok_at=excluded.last_ok_at`,
		h.SiteID, h.URL, ok, h.StatusCode, h.LatencyMS, h.Error, h.CheckedAt, h.ConsecutiveFailures, h.LastOKAt)
	return err
}

// DeleteSiteHealth removes the health row for a site.
func (s *Store) DeleteSiteHealth(siteID int64) error {
	_, err := s.db.Exec(`DELETE FROM site_health WHERE site_id = ?`, siteID)
	return err
}
