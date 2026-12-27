package store

import "database/sql"

// NotificationLog is one delivery attempt for an alert.
type NotificationLog struct {
	ID        int64  `json:"id"`
	Event     string `json:"event"`
	Channel   string `json:"channel"`
	Subject   string `json:"subject"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
	CreatedAt int64  `json:"created_at"`
}

// AlertState tracks an alert condition's last notification and active flag.
type AlertState struct {
	Key        string
	LastSentAt int64
	Active     bool
	Detail     string
	UpdatedAt  int64
}

func (s *Store) AddNotificationLog(x NotificationLog) error {
	if x.CreatedAt == 0 {
		x.CreatedAt = now()
	}
	_, err := s.db.Exec(`INSERT INTO notification_log(event,channel,subject,status,error,created_at) VALUES(?,?,?,?,?,?)`,
		x.Event, x.Channel, x.Subject, x.Status, x.Error, x.CreatedAt)
	return err
}

func (s *Store) ListNotificationLogs(limit int) ([]NotificationLog, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT id,event,channel,subject,status,error,created_at FROM notification_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NotificationLog{}
	for rows.Next() {
		var x NotificationLog
		if err := rows.Scan(&x.ID, &x.Event, &x.Channel, &x.Subject, &x.Status, &x.Error, &x.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) AlertState(key string) (AlertState, error) {
	st := AlertState{Key: key}
	var active int
	err := s.db.QueryRow(`SELECT last_sent_at,active,detail,updated_at FROM alert_state WHERE key = ?`, key).
		Scan(&st.LastSentAt, &active, &st.Detail, &st.UpdatedAt)
	if err == sql.ErrNoRows {
		return st, nil
	}
	st.Active = active != 0
	return st, err
}

func (s *Store) SaveAlertState(st AlertState) error {
	if st.UpdatedAt == 0 {
		st.UpdatedAt = now()
	}
	active := 0
	if st.Active {
		active = 1
	}
	_, err := s.db.Exec(`INSERT INTO alert_state(key,last_sent_at,active,detail,updated_at) VALUES(?,?,?,?,?)
		ON CONFLICT(key) DO UPDATE SET last_sent_at=excluded.last_sent_at, active=excluded.active, detail=excluded.detail, updated_at=excluded.updated_at`,
		st.Key, st.LastSentAt, active, st.Detail, st.UpdatedAt)
	return err
}

// ListAlertStates returns alert states whose key starts with prefix (empty prefix returns all).
func (s *Store) ListAlertStates(prefix string) ([]AlertState, error) {
	rows, err := s.db.Query(`SELECT key,last_sent_at,active,detail,updated_at FROM alert_state WHERE key LIKE ? ORDER BY key`, prefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AlertState{}
	for rows.Next() {
		var st AlertState
		var active int
		if err := rows.Scan(&st.Key, &st.LastSentAt, &active, &st.Detail, &st.UpdatedAt); err != nil {
			return nil, err
		}
		st.Active = active != 0
		out = append(out, st)
	}
	return out, rows.Err()
}
