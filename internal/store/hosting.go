package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// ---------- Domains ----------

const domainSelect = `SELECT d.id,d.name,d.registrar,d.expires_at,d.nameservers,d.notes,
	(SELECT COUNT(*) FROM dns_records r WHERE r.domain_id = d.id),
	(SELECT COUNT(*) FROM sites s WHERE s.domain = d.name OR (',' || s.aliases || ',') LIKE ('%,' || d.name || ',%')),
	d.created_at,d.updated_at FROM domains d`

func scanDomain(row interface{ Scan(...any) error }) (Domain, error) {
	var d Domain
	err := row.Scan(&d.ID, &d.Name, &d.Registrar, &d.ExpiresAt, &d.Nameservers, &d.Notes, &d.RecordCount, &d.SiteCount, &d.CreatedAt, &d.UpdatedAt)
	return d, err
}

func (s *Store) ListDomains() ([]Domain, error) {
	rows, err := s.db.Query(domainSelect + ` ORDER BY d.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Domain{}
	for rows.Next() {
		d, err := scanDomain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) DomainByID(id int64) (Domain, error) {
	return scanDomain(s.db.QueryRow(domainSelect+` WHERE d.id = ?`, id))
}

func (s *Store) DomainByName(name string) (Domain, error) {
	return scanDomain(s.db.QueryRow(domainSelect+` WHERE d.name = ? COLLATE NOCASE`, name))
}

func (s *Store) CreateDomain(d Domain) (Domain, error) {
	ts := now()
	res, err := s.db.Exec(`INSERT INTO domains(name,registrar,expires_at,nameservers,notes,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
		d.Name, d.Registrar, d.ExpiresAt, d.Nameservers, d.Notes, ts, ts)
	if err != nil {
		return Domain{}, err
	}
	d.ID, _ = res.LastInsertId()
	d.CreatedAt, d.UpdatedAt = ts, ts
	return d, nil
}

func (s *Store) UpdateDomain(d Domain) error {
	ts := now()
	res, err := s.db.Exec(`UPDATE domains SET name=?,registrar=?,expires_at=?,nameservers=?,notes=?,updated_at=? WHERE id=?`,
		d.Name, d.Registrar, d.ExpiresAt, d.Nameservers, d.Notes, ts, d.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	d.UpdatedAt = ts
	return nil
}

func (s *Store) DeleteDomain(id int64) error {
	res, err := s.db.Exec(`DELETE FROM domains WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ---------- DNS records ----------

func (s *Store) ListDNSRecords(domainID int64) ([]DNSRecord, error) {
	rows, err := s.db.Query(`SELECT r.id,r.domain_id,d.name,r.name,r.type,r.content,r.ttl,r.priority,r.created_at,r.updated_at
		FROM dns_records r JOIN domains d ON d.id = r.domain_id WHERE r.domain_id = ? ORDER BY r.type, r.name, r.id`, domainID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DNSRecord{}
	for rows.Next() {
		var r DNSRecord
		if err := rows.Scan(&r.ID, &r.DomainID, &r.Domain, &r.Name, &r.Type, &r.Content, &r.TTL, &r.Priority, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) DNSRecordByID(id int64) (DNSRecord, error) {
	var r DNSRecord
	err := s.db.QueryRow(`SELECT r.id,r.domain_id,d.name,r.name,r.type,r.content,r.ttl,r.priority,r.created_at,r.updated_at
		FROM dns_records r JOIN domains d ON d.id = r.domain_id WHERE r.id = ?`, id).
		Scan(&r.ID, &r.DomainID, &r.Domain, &r.Name, &r.Type, &r.Content, &r.TTL, &r.Priority, &r.CreatedAt, &r.UpdatedAt)
	return r, err
}

func (s *Store) CreateDNSRecord(r DNSRecord) (DNSRecord, error) {
	ts := now()
	res, err := s.db.Exec(`INSERT INTO dns_records(domain_id,name,type,content,ttl,priority,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
		r.DomainID, r.Name, r.Type, r.Content, r.TTL, r.Priority, ts, ts)
	if err != nil {
		return DNSRecord{}, err
	}
	r.ID, _ = res.LastInsertId()
	r.CreatedAt, r.UpdatedAt = ts, ts
	return r, nil
}

func (s *Store) UpdateDNSRecord(r DNSRecord) error {
	ts := now()
	res, err := s.db.Exec(`UPDATE dns_records SET name=?,type=?,content=?,ttl=?,priority=?,updated_at=? WHERE id=?`,
		r.Name, r.Type, r.Content, r.TTL, r.Priority, ts, r.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	r.UpdatedAt = ts
	return nil
}

func (s *Store) DeleteDNSRecord(id int64) error {
	res, err := s.db.Exec(`DELETE FROM dns_records WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DNSRecordExists(domainID int64, name, typ, content string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM dns_records WHERE domain_id=? AND lower(name)=lower(?) AND upper(type)=upper(?) AND lower(content)=lower(?)`,
		domainID, name, typ, content).Scan(&n)
	return n > 0, err
}

// ---------- Sites ----------

const siteSelect = `SELECT id,name,domain,aliases,type,root_path,upstream,php_version,tls_mode,cert_file,key_file,status,hsts,hsts_subdomains,redirects,custom_headers,static_cache_ttl,created_at,updated_at FROM sites`

func decodeSiteEdge(hsts, hstsSub bool, redirectsRaw, headersRaw string, ttl int) SiteEdge {
	e := SiteEdge{HSTS: hsts, HSTSSubdomains: hstsSub, StaticCacheTTL: ttl, Redirects: []SiteRedirect{}, CustomHeaders: []SiteHeader{}}
	if strings.TrimSpace(redirectsRaw) != "" {
		_ = json.Unmarshal([]byte(redirectsRaw), &e.Redirects)
	}
	if strings.TrimSpace(headersRaw) != "" {
		_ = json.Unmarshal([]byte(headersRaw), &e.CustomHeaders)
	}
	if e.Redirects == nil {
		e.Redirects = []SiteRedirect{}
	}
	if e.CustomHeaders == nil {
		e.CustomHeaders = []SiteHeader{}
	}
	return e
}

func siteEdgeColumns(e SiteEdge) (hsts, hstsSub int, redirectsRaw, headersRaw string, ttl int) {
	if e.HSTS {
		hsts = 1
	}
	if e.HSTSSubdomains {
		hstsSub = 1
	}
	red := e.Redirects
	if red == nil {
		red = []SiteRedirect{}
	}
	hdrs := e.CustomHeaders
	if hdrs == nil {
		hdrs = []SiteHeader{}
	}
	rb, _ := json.Marshal(red)
	hb, _ := json.Marshal(hdrs)
	return hsts, hstsSub, string(rb), string(hb), e.StaticCacheTTL
}

func scanSite(row interface{ Scan(...any) error }) (Site, error) {
	var x Site
	var hsts, hstsSub int
	var redirectsRaw, headersRaw string
	err := row.Scan(&x.ID, &x.Name, &x.Domain, &x.Aliases, &x.Type, &x.RootPath, &x.Upstream, &x.PHPVersion, &x.TLSMode, &x.CertFile, &x.KeyFile, &x.Status,
		&hsts, &hstsSub, &redirectsRaw, &headersRaw, &x.Edge.StaticCacheTTL, &x.CreatedAt, &x.UpdatedAt)
	if err != nil {
		return x, err
	}
	x.Edge = decodeSiteEdge(hsts != 0, hstsSub != 0, redirectsRaw, headersRaw, x.Edge.StaticCacheTTL)
	return x, nil
}

func (s *Store) ListSites() ([]Site, error) {
	rows, err := s.db.Query(siteSelect + ` ORDER BY domain`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Site{}
	for rows.Next() {
		x, err := scanSite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) SiteByID(id int64) (Site, error) {
	return scanSite(s.db.QueryRow(siteSelect+` WHERE id = ?`, id))
}

func (s *Store) CreateSite(x Site) (Site, error) {
	ts := now()
	hsts, sub, red, hdr, ttl := siteEdgeColumns(x.Edge)
	res, err := s.db.Exec(`INSERT INTO sites(name,domain,aliases,type,root_path,upstream,php_version,tls_mode,cert_file,key_file,status,hsts,hsts_subdomains,redirects,custom_headers,static_cache_ttl,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		x.Name, x.Domain, x.Aliases, x.Type, x.RootPath, x.Upstream, x.PHPVersion, x.TLSMode, x.CertFile, x.KeyFile, x.Status, hsts, sub, red, hdr, ttl, ts, ts)
	if err != nil {
		return Site{}, err
	}
	x.ID, _ = res.LastInsertId()
	x.CreatedAt, x.UpdatedAt = ts, ts
	x.Edge = decodeSiteEdge(hsts != 0, sub != 0, red, hdr, ttl)
	return x, nil
}

func (s *Store) UpdateSite(x Site) error {
	ts := now()
	hsts, sub, red, hdr, ttl := siteEdgeColumns(x.Edge)
	res, err := s.db.Exec(`UPDATE sites SET name=?,domain=?,aliases=?,type=?,root_path=?,upstream=?,php_version=?,tls_mode=?,cert_file=?,key_file=?,status=?,hsts=?,hsts_subdomains=?,redirects=?,custom_headers=?,static_cache_ttl=?,updated_at=? WHERE id=?`,
		x.Name, x.Domain, x.Aliases, x.Type, x.RootPath, x.Upstream, x.PHPVersion, x.TLSMode, x.CertFile, x.KeyFile, x.Status, hsts, sub, red, hdr, ttl, ts, x.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	x.UpdatedAt = ts
	return nil
}

func (s *Store) DeleteSite(id int64) error {
	_, _ = s.db.Exec(`DELETE FROM site_health WHERE site_id = ?`, id)
	res, err := s.db.Exec(`DELETE FROM sites WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// IsNotFound reports whether err wraps sql.ErrNoRows.
func IsNotFound(err error) bool { return errors.Is(err, sql.ErrNoRows) }
