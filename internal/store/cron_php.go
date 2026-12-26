package store

func (s *Store) ListCronJobs() ([]CronJob, error) {
	rows, err := s.db.Query(`SELECT id,name,schedule,command,enabled,created_at,updated_at FROM cron_jobs ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CronJob{}
	for rows.Next() {
		var j CronJob
		var enabled int
		if err := rows.Scan(&j.ID, &j.Name, &j.Schedule, &j.Command, &enabled, &j.CreatedAt, &j.UpdatedAt); err != nil {
			return nil, err
		}
		j.Enabled = enabled != 0
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) CronJobByID(id int64) (CronJob, error) {
	var j CronJob
	var enabled int
	err := s.db.QueryRow(`SELECT id,name,schedule,command,enabled,created_at,updated_at FROM cron_jobs WHERE id = ?`, id).
		Scan(&j.ID, &j.Name, &j.Schedule, &j.Command, &enabled, &j.CreatedAt, &j.UpdatedAt)
	j.Enabled = enabled != 0
	return j, err
}

func (s *Store) CreateCronJob(j CronJob) (CronJob, error) {
	ts := now()
	enabled := 0
	if j.Enabled {
		enabled = 1
	}
	res, err := s.db.Exec(`INSERT INTO cron_jobs(name,schedule,command,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?)`,
		j.Name, j.Schedule, j.Command, enabled, ts, ts)
	if err != nil {
		return CronJob{}, err
	}
	j.ID, _ = res.LastInsertId()
	j.CreatedAt, j.UpdatedAt = ts, ts
	return j, nil
}

func (s *Store) UpdateCronJob(j CronJob) error {
	enabled := 0
	if j.Enabled {
		enabled = 1
	}
	_, err := s.db.Exec(`UPDATE cron_jobs SET name=?, schedule=?, command=?, enabled=?, updated_at=? WHERE id=?`,
		j.Name, j.Schedule, j.Command, enabled, now(), j.ID)
	return err
}

func (s *Store) DeleteCronJob(id int64) error {
	_, err := s.db.Exec(`DELETE FROM cron_jobs WHERE id = ?`, id)
	return err
}

// DefaultSitePHPSettings returns the defaults used when a site has no overrides.
func DefaultSitePHPSettings(siteID int64) SitePHPSettings {
	return SitePHPSettings{SiteID: siteID, MemoryLimit: "128M", UploadMaxFilesize: "64M", PostMaxSize: "64M", MaxExecutionTime: 30, DisplayErrors: "Off"}
}

func (s *Store) GetSitePHPSettings(siteID int64) (SitePHPSettings, error) {
	x := DefaultSitePHPSettings(siteID)
	err := s.db.QueryRow(`SELECT memory_limit,upload_max_filesize,post_max_size,max_execution_time,display_errors,updated_at FROM site_php_settings WHERE site_id = ?`, siteID).
		Scan(&x.MemoryLimit, &x.UploadMaxFilesize, &x.PostMaxSize, &x.MaxExecutionTime, &x.DisplayErrors, &x.UpdatedAt)
	if err != nil {
		if err.Error() == "sql: no rows in result set" {
			return x, nil
		}
		return x, err
	}
	return x, nil
}

func (s *Store) SaveSitePHPSettings(x SitePHPSettings) error {
	x.UpdatedAt = now()
	_, err := s.db.Exec(`INSERT INTO site_php_settings(site_id,memory_limit,upload_max_filesize,post_max_size,max_execution_time,display_errors,updated_at)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(site_id) DO UPDATE SET memory_limit=excluded.memory_limit, upload_max_filesize=excluded.upload_max_filesize,
			post_max_size=excluded.post_max_size, max_execution_time=excluded.max_execution_time, display_errors=excluded.display_errors, updated_at=excluded.updated_at`,
		x.SiteID, x.MemoryLimit, x.UploadMaxFilesize, x.PostMaxSize, x.MaxExecutionTime, x.DisplayErrors, x.UpdatedAt)
	return err
}
