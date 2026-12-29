package store

import "strings"

// ListUsers returns all panel users (newest last).
func (s *Store) ListUsers() ([]User, error) {
	rows, err := s.db.Query(`SELECT id,username,email,name,password_hash,role,created_at,last_login_at,totp_secret,totp_enabled,recovery_codes FROM users ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := s.scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CreateUserWithRole creates a user with an explicit role.
func (s *Store) CreateUserWithRole(username, email, name, hash, role string) (User, error) {
	ts := now()
	res, err := s.db.Exec(`INSERT INTO users(username,email,name,password_hash,role,created_at) VALUES(?,?,?,?,?,?)`,
		username, email, name, hash, role, ts)
	if err != nil {
		return User{}, err
	}
	id, _ := res.LastInsertId()
	return User{ID: id, Username: username, Email: email, Name: name, Role: role, CreatedAt: ts}, nil
}

func (s *Store) UpdateUserRole(id int64, role string) error {
	_, err := s.db.Exec(`UPDATE users SET role = ? WHERE id = ?`, role, id)
	return err
}

func (s *Store) CountAdmins() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&n)
	return n, err
}

func (s *Store) DeleteUser(id int64) error {
	_, err := s.db.Exec(`DELETE FROM users WHERE id = ?`, id)
	return err
}

// DeleteAllUserSessions removes every session for a user.
func (s *Store) DeleteAllUserSessions(userID int64) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}

func encodeTokenScopes(scopes []string) string {
	return strings.Join(scopes, ",")
}

func decodeTokenScopes(raw string) []string {
	out := []string{}
	for _, s := range strings.Split(raw, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (s *Store) CreateAPIToken(t APIToken) (APIToken, error) {
	if t.CreatedAt == 0 {
		t.CreatedAt = now()
	}
	if t.Scopes == nil {
		t.Scopes = []string{}
	}
	res, err := s.db.Exec(`INSERT INTO api_tokens(user_id,name,prefix,token_hash,scopes,created_at,last_used_at,expires_at) VALUES(?,?,?,?,?,?,?,?)`,
		t.UserID, t.Name, t.Prefix, t.TokenHash, encodeTokenScopes(t.Scopes), t.CreatedAt, t.LastUsedAt, t.ExpiresAt)
	if err != nil {
		return APIToken{}, err
	}
	t.ID, _ = res.LastInsertId()
	return t, nil
}

func (s *Store) ListAPITokens(userID int64) ([]APIToken, error) {
	rows, err := s.db.Query(`SELECT id,user_id,name,prefix,token_hash,scopes,created_at,last_used_at,expires_at FROM api_tokens WHERE user_id = ? ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIToken{}
	for rows.Next() {
		var t APIToken
		var scopes string
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.TokenHash, &scopes, &t.CreatedAt, &t.LastUsedAt, &t.ExpiresAt); err != nil {
			return nil, err
		}
		t.Scopes = decodeTokenScopes(scopes)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) APITokenByHash(hash string) (APIToken, error) {
	var t APIToken
	var scopes string
	err := s.db.QueryRow(`SELECT id,user_id,name,prefix,token_hash,scopes,created_at,last_used_at,expires_at FROM api_tokens WHERE token_hash = ?`, hash).
		Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.TokenHash, &scopes, &t.CreatedAt, &t.LastUsedAt, &t.ExpiresAt)
	t.Scopes = decodeTokenScopes(scopes)
	return t, err
}

func (s *Store) TouchAPIToken(id int64) error {
	_, err := s.db.Exec(`UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, now(), id)
	return err
}

// DeleteAPIToken deletes a token owned by userID. It reports whether a row was removed.
func (s *Store) DeleteAPIToken(id, userID int64) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM api_tokens WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
