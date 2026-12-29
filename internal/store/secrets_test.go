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

func TestTOTPSecretsEncryptedAtRestAndLegacyMigrated(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.CreateUser("totp-user", "totp@example.com", "TOTP User", "hash")
	if err != nil {
		t.Fatal(err)
	}
	const secret = "JBSWY3DPEHPK3PXP"
	if err := s.SetUserTOTPSecret(u.ID, secret); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.db.QueryRow(`SELECT totp_secret FROM users WHERE id = ?`, u.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, secretPrefix) || strings.Contains(raw, secret) {
		t.Fatalf("pending TOTP secret not encrypted at rest: %q", raw)
	}
	loaded, err := s.UserByID(u.ID)
	if err != nil || loaded.TOTPSecret != secret {
		t.Fatalf("UserByID TOTP decrypt = %q, %v", loaded.TOTPSecret, err)
	}
	if err := s.EnableUserTOTP(u.ID, secret, "recovery-hashes"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSession(Session{TokenHash: "totp-session", UserID: u.ID, CSRFToken: "csrf", CreatedAt: 1, ExpiresAt: 9999999999}); err != nil {
		t.Fatal(err)
	}
	// Simulate a database created by a release that stored TOTP secrets in
	// plaintext, then verify startup migration encrypts it without breaking use.
	if _, err := s.db.Exec(`UPDATE users SET totp_secret = ? WHERE id = ?`, "legacy-totp-secret", u.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if err := s2.db.QueryRow(`SELECT totp_secret FROM users WHERE id = ?`, u.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, secretPrefix) || strings.Contains(raw, "legacy-totp-secret") {
		t.Fatalf("legacy TOTP secret not migrated: %q", raw)
	}
	loaded, err = s2.UserByID(u.ID)
	if err != nil || loaded.TOTPSecret != "legacy-totp-secret" {
		t.Fatalf("migrated TOTP secret decrypt = %q, %v", loaded.TOTPSecret, err)
	}
	sess, err := s2.SessionByHash("totp-session")
	if err != nil || sess.User.TOTPSecret != "legacy-totp-secret" {
		t.Fatalf("session user TOTP decrypt = %q, %v", sess.User.TOTPSecret, err)
	}
	list, err := s2.ListUsers()
	if err != nil || len(list) != 1 || list[0].TOTPSecret != "legacy-totp-secret" {
		t.Fatalf("ListUsers TOTP decrypt = %+v, %v", list, err)
	}
}


func TestGitDeployURLsEncryptedAtRestAndMigrated(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	site, err := s.CreateSite(Site{Name: "Git secret", Domain: "git-secret.example.com", Type: "static", RootPath: "/tmp/git-secret"})
	if err != nil {
		t.Fatal(err)
	}
	const repo = "https://deploy-user:deploy-token@example.com/org/private.git"
	if err := s.SaveGitDeploy(GitDeploy{SiteID: site.ID, RepoURL: repo, Branch: "main"}); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.db.QueryRow(`SELECT repo_url FROM git_deploys WHERE site_id = ?`, site.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, secretPrefix) || strings.Contains(raw, "deploy-token") {
		t.Fatalf("Git deployment URL not encrypted at rest: %q", raw)
	}
	got, err := s.GetGitDeploy(site.ID)
	if err != nil || got.RepoURL != repo {
		t.Fatalf("Git deployment URL decrypt = %q, %v", got.RepoURL, err)
	}
	// Simulate a legacy release that stored the repository URL in plaintext.
	if _, err := s.db.Exec(`UPDATE git_deploys SET repo_url = ? WHERE site_id = ?`, repo, site.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if err := s2.db.QueryRow(`SELECT repo_url FROM git_deploys WHERE site_id = ?`, site.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, secretPrefix) || strings.Contains(raw, "deploy-token") {
		t.Fatalf("legacy Git deployment URL not migrated: %q", raw)
	}
	got, err = s2.GetGitDeploy(site.ID)
	if err != nil || got.RepoURL != repo {
		t.Fatalf("migrated Git deployment URL decrypt = %q, %v", got.RepoURL, err)
	}
}
