package store

import "database/sql"

// CreateGitRelease records a snapshot of a website's deployed files.
func (s *Store) CreateGitRelease(x GitRelease) (GitRelease, error) {
	if x.CreatedAt == 0 {
		x.CreatedAt = now()
	}
	res, err := s.db.Exec(`INSERT INTO git_releases(site_id,commit_hash,branch,kind,archive,size_bytes,created_at) VALUES(?,?,?,?,?,?,?)`,
		x.SiteID, x.Commit, x.Branch, x.Kind, x.Archive, x.Size, x.CreatedAt)
	if err != nil {
		return GitRelease{}, err
	}
	x.ID, _ = res.LastInsertId()
	return x, nil
}

// ListGitReleases returns a website's releases, newest first.
func (s *Store) ListGitReleases(siteID int64) ([]GitRelease, error) {
	rows, err := s.db.Query(`SELECT id,site_id,commit_hash,branch,kind,archive,size_bytes,created_at FROM git_releases WHERE site_id = ? ORDER BY created_at DESC, id DESC`, siteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GitRelease{}
	for rows.Next() {
		var r GitRelease
		if err := rows.Scan(&r.ID, &r.SiteID, &r.Commit, &r.Branch, &r.Kind, &r.Archive, &r.Size, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GitReleaseByID loads one release belonging to a website.
func (s *Store) GitReleaseByID(id, siteID int64) (GitRelease, error) {
	var r GitRelease
	err := s.db.QueryRow(`SELECT id,site_id,commit_hash,branch,kind,archive,size_bytes,created_at FROM git_releases WHERE id = ? AND site_id = ?`, id, siteID).
		Scan(&r.ID, &r.SiteID, &r.Commit, &r.Branch, &r.Kind, &r.Archive, &r.Size, &r.CreatedAt)
	if err == sql.ErrNoRows {
		return r, sql.ErrNoRows
	}
	return r, err
}

// DeleteGitRelease removes a release record (the caller removes its archive).
func (s *Store) DeleteGitRelease(id int64) error {
	_, err := s.db.Exec(`DELETE FROM git_releases WHERE id = ?`, id)
	return err
}
