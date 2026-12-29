package store

import (
	"database/sql"
	"fmt"
)

func (s *Store) GetGitDeploy(siteID int64) (GitDeploy, error) {
	x := GitDeploy{SiteID: siteID, Branch: "main"}
	var storedURL string
	err := s.db.QueryRow(`SELECT repo_url,branch,last_commit,last_status,last_detail,last_deployed_at,updated_at FROM git_deploys WHERE site_id = ?`, siteID).
		Scan(&storedURL, &x.Branch, &x.LastCommit, &x.LastStatus, &x.LastDetail, &x.LastDeployedAt, &x.UpdatedAt)
	if err == sql.ErrNoRows {
		return x, nil
	}
	if err != nil {
		return x, err
	}
	x.RepoURL, err = s.openSecret(storedURL)
	if err != nil {
		return GitDeploy{}, fmt.Errorf("decrypt Git deployment repository URL: %w", err)
	}
	return x, nil
}

func (s *Store) SaveGitDeploy(x GitDeploy) error {
	ts := now()
	if x.UpdatedAt == 0 {
		x.UpdatedAt = ts
	}
	storedURL, err := s.sealSecret(x.RepoURL)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO git_deploys(site_id,repo_url,branch,last_commit,last_status,last_detail,last_deployed_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(site_id) DO UPDATE SET repo_url=excluded.repo_url, branch=excluded.branch, last_commit=excluded.last_commit,
			last_status=excluded.last_status, last_detail=excluded.last_detail, last_deployed_at=excluded.last_deployed_at, updated_at=excluded.updated_at`,
		x.SiteID, storedURL, x.Branch, x.LastCommit, x.LastStatus, x.LastDetail, x.LastDeployedAt, ts)
	return err
}

func (s *Store) ListRemoteServers() ([]RemoteServer, error) {
	rows, err := s.db.Query(`SELECT id,name,url,token,created_at,last_checked_at,last_status,last_version,last_detail,last_metrics FROM remote_servers ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RemoteServer{}
	for rows.Next() {
		var r RemoteServer
		var rawToken, rawMetrics string
		if err := rows.Scan(&r.ID, &r.Name, &r.URL, &rawToken, &r.CreatedAt, &r.LastCheckedAt, &r.LastStatus, &r.LastVersion, &r.LastDetail, &rawMetrics); err != nil {
			return nil, err
		}
		tok, err := s.openSecret(rawToken)
		if err != nil {
			return nil, fmt.Errorf("decrypt remote server token: %w", err)
		}
		r.Token = tok
		r.LastMetrics = rawMetrics
		r.HasToken = r.Token != ""
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) RemoteServerByID(id int64) (RemoteServer, error) {
	var r RemoteServer
	var rawToken string
	err := s.db.QueryRow(`SELECT id,name,url,token,created_at,last_checked_at,last_status,last_version,last_detail,last_metrics FROM remote_servers WHERE id = ?`, id).
		Scan(&r.ID, &r.Name, &r.URL, &rawToken, &r.CreatedAt, &r.LastCheckedAt, &r.LastStatus, &r.LastVersion, &r.LastDetail, &r.LastMetrics)
	if err != nil {
		return r, err
	}
	tok, err := s.openSecret(rawToken)
	if err != nil {
		return r, fmt.Errorf("decrypt remote server token: %w", err)
	}
	r.Token = tok
	r.HasToken = r.Token != ""
	return r, nil
}

func (s *Store) CreateRemoteServer(r RemoteServer) (RemoteServer, error) {
	r.CreatedAt = now()
	rawToken, err := s.sealSecret(r.Token)
	if err != nil {
		return RemoteServer{}, err
	}
	res, err := s.db.Exec(`INSERT INTO remote_servers(name,url,token,created_at) VALUES(?,?,?,?)`, r.Name, r.URL, rawToken, r.CreatedAt)
	if err != nil {
		return RemoteServer{}, err
	}
	r.ID, _ = res.LastInsertId()
	r.HasToken = r.Token != ""
	return r, nil
}

func (s *Store) UpdateRemoteServer(r RemoteServer) error {
	rawToken, err := s.sealSecret(r.Token)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE remote_servers SET name=?, url=?, token=? WHERE id=?`, r.Name, r.URL, rawToken, r.ID)
	return err
}

func (s *Store) UpdateRemoteServerStatus(id int64, checkedAt int64, status, version, detail, metrics string) error {
	_, err := s.db.Exec(`UPDATE remote_servers SET last_checked_at=?, last_status=?, last_version=?, last_detail=?, last_metrics=? WHERE id=?`,
		checkedAt, status, version, detail, metrics, id)
	return err
}

func (s *Store) DeleteRemoteServer(id int64) error {
	_, err := s.db.Exec(`DELETE FROM remote_servers WHERE id = ?`, id)
	return err
}
