package store

import (
	"strings"
	"testing"
)

func TestSecretsEncryptedAtRestAndMigrated(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting("cloud_provider_token_hetzner", "hetzner-secret-token"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting("backup_offsite_password", "backup-pass"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting("notifications", `{"smtp_password":"smtp-secret"}`); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting("mail_hostname", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	var raw string
	_ = s.db.QueryRow(`SELECT value FROM settings WHERE key = 'cloud_provider_token_hetzner'`).Scan(&raw)
	if !strings.HasPrefix(raw, secretPrefix) || strings.Contains(raw, "hetzner-secret-token") {
		t.Fatalf("provider token not encrypted at rest: %q", raw)
	}
	_ = s.db.QueryRow(`SELECT value FROM settings WHERE key = 'notifications'`).Scan(&raw)
	if !strings.HasPrefix(raw, secretPrefix) || strings.Contains(raw, "smtp-secret") {
		t.Fatalf("notifications JSON not encrypted at rest: %q", raw)
	}
	_ = s.db.QueryRow(`SELECT value FROM settings WHERE key = 'mail_hostname'`).Scan(&raw)
	if raw != "mail.example.com" {
		t.Errorf("non-secret setting should remain plain: %q", raw)
	}
	got, err := s.GetSetting("cloud_provider_token_hetzner")
	if err != nil || got != "hetzner-secret-token" {
		t.Errorf("GetSetting decrypt = %q, %v", got, err)
	}
	// Remote server token column encrypted at rest.
	rs, err := s.CreateRemoteServer(RemoteServer{Name: "edge", URL: "https://edge.example.com", Token: "remote-secret-token"})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.db.QueryRow(`SELECT token FROM remote_servers WHERE id = ?`, rs.ID).Scan(&raw)
	if !strings.HasPrefix(raw, secretPrefix) || strings.Contains(raw, "remote-secret-token") {
		t.Fatalf("remote server token not encrypted at rest: %q", raw)
	}
	loaded, err := s.RemoteServerByID(rs.ID)
	if err != nil || loaded.Token != "remote-secret-token" || !loaded.HasToken {
		t.Errorf("remote token decrypt wrong: %+v %v", loaded, err)
	}
	s.Close()

	// Re-open with same key file: values decrypt; legacy plaintext rows migrate.
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, _ = s2.GetSetting("cloud_provider_token_hetzner")
	if got != "hetzner-secret-token" {
		t.Errorf("token after reopen = %q", got)
	}
	// Insert plaintext rows as if from an older version, close, reopen.
	_, _ = s2.db.Exec(`INSERT INTO settings(key,value) VALUES('cloudflare_api_token','legacy-cf-token')`)
	_, _ = s2.db.Exec(`INSERT INTO remote_servers(name,url,token,created_at) VALUES('legacy','https://x','legacy-remote-token',1)`)
	s2.Close()
	s3, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s3.Close()
	_ = s3.db.QueryRow(`SELECT value FROM settings WHERE key='cloudflare_api_token'`).Scan(&raw)
	if !strings.HasPrefix(raw, secretPrefix) {
		t.Errorf("legacy cloudflare token was not migrated: %q", raw)
	}
	if v, _ := s3.GetSetting("cloudflare_api_token"); v != "legacy-cf-token" {
		t.Errorf("migrated cloudflare token = %q", v)
	}
	var rsID int64
	_ = s3.db.QueryRow(`SELECT id FROM remote_servers WHERE name='legacy'`).Scan(&rsID)
	_ = s3.db.QueryRow(`SELECT token FROM remote_servers WHERE id=?`, rsID).Scan(&raw)
	if !strings.HasPrefix(raw, secretPrefix) {
		t.Errorf("legacy remote token was not migrated: %q", raw)
	}
	if r, err := s3.RemoteServerByID(rsID); err != nil || r.Token != "legacy-remote-token" {
		t.Errorf("migrated remote token = %+v %v", r, err)
	}
}
