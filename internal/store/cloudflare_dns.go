package store

func (s *Store) ListCloudflareDNSRecords(siteID int64) ([]CloudflareDNSRecord, error) {
	rows, err := s.db.Query(`SELECT id,site_id,zone_id,record_id,name,type,created_by_librecp,created_at,updated_at FROM cloudflare_dns_records WHERE site_id = ? ORDER BY id ASC`, siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CloudflareDNSRecord{}
	for rows.Next() {
		var r CloudflareDNSRecord
		var owned int
		if err := rows.Scan(&r.ID, &r.SiteID, &r.ZoneID, &r.RecordID, &r.Name, &r.Type, &owned, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.CreatedByLibreCP = owned != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) SaveCloudflareDNSRecord(r CloudflareDNSRecord) (CloudflareDNSRecord, error) {
	ts := now()
	owned := 0
	if r.CreatedByLibreCP {
		owned = 1
	}
	if r.ID == 0 {
		r.CreatedAt = ts
		res, err := s.db.Exec(`INSERT INTO cloudflare_dns_records(site_id,zone_id,record_id,name,type,created_by_librecp,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			r.SiteID, r.ZoneID, r.RecordID, r.Name, r.Type, owned, ts, ts)
		if err != nil {
			return r, err
		}
		r.ID, _ = res.LastInsertId()
		r.UpdatedAt = ts
		return r, nil
	}
	_, err := s.db.Exec(`UPDATE cloudflare_dns_records SET zone_id=?, record_id=?, name=?, type=?, created_by_librecp=?, updated_at=? WHERE id=?`,
		r.ZoneID, r.RecordID, r.Name, r.Type, owned, ts, r.ID)
	r.UpdatedAt = ts
	return r, err
}

func (s *Store) DeleteCloudflareDNSRecord(id int64) error {
	_, err := s.db.Exec(`DELETE FROM cloudflare_dns_records WHERE id = ?`, id)
	return err
}
