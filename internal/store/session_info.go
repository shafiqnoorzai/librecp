package store

// SessionInfo is a safe, non-secret view of an active session.
type SessionInfo struct {
	ID        string `json:"id"`
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	IP        string `json:"ip"`
	UserAgent string `json:"user_agent"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
	Current   bool   `json:"current"`
	Hash      string `json:"-"`
}

// ListSessionInfos returns non-expired sessions, optionally limited to one user.
func (s *Store) ListSessionInfos(userID *int64) ([]SessionInfo, error) {
	q := `SELECT s.token_hash,s.user_id,u.username,s.ip,s.user_agent,s.created_at,s.expires_at
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.expires_at > ?`
	args := []any{now()}
	if userID != nil {
		q += ` AND s.user_id = ?`
		args = append(args, *userID)
	}
	q += ` ORDER BY s.created_at DESC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SessionInfo{}
	for rows.Next() {
		var x SessionInfo
		if err := rows.Scan(&x.Hash, &x.UserID, &x.Username, &x.IP, &x.UserAgent, &x.CreatedAt, &x.ExpiresAt); err != nil {
			return nil, err
		}
		if len(x.Hash) >= 16 {
			x.ID = x.Hash[:16]
		} else {
			x.ID = x.Hash
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// DeleteSessionByPrefix removes a session by its 16+ hex hash prefix, limited
// to userID when provided. It reports whether a row was removed.
func (s *Store) DeleteSessionByPrefix(prefix string, userID *int64) (bool, error) {
	q := `DELETE FROM sessions WHERE token_hash LIKE ?`
	args := []any{prefix + "%"}
	if userID != nil {
		q += ` AND user_id = ?`
		args = append(args, *userID)
	}
	res, err := s.db.Exec(q, args...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// DeleteOtherUserSessions deletes all sessions for userID except keepHash.
func (s *Store) DeleteOtherUserSessions(userID int64, keepHash string) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`, userID, keepHash)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}
