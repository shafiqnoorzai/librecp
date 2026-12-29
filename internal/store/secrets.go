package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const secretPrefix = "enc:v1:"

// loadOrCreateSecretKey returns the 32-byte master key used to encrypt secrets
// at rest. LIBRECP_SECRET_KEY (base64/hex 32 bytes, or a passphrase hashed with
// SHA-256) takes precedence; otherwise <dataDir>/secret.key is created with 0600.
func loadOrCreateSecretKey(dataDir string) ([]byte, error) {
	if env := strings.TrimSpace(os.Getenv("LIBRECP_SECRET_KEY")); env != "" {
		if b, err := base64.StdEncoding.DecodeString(env); err == nil && len(b) == 32 {
			return b, nil
		}
		if b, err := hex.DecodeString(env); err == nil && len(b) == 32 {
			return b, nil
		}
		sum := sha256.Sum256([]byte(env))
		return sum[:], nil
	}
	path := filepath.Join(dataDir, "secret.key")
	if b, err := os.ReadFile(path); err == nil {
		if len(b) != 32 {
			return nil, fmt.Errorf("secret key file %s is invalid (must be 32 bytes)", path)
		}
		_ = os.Chmod(path, 0o600)
		return b, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dataDir, ".secret-key-*")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return nil, err
	}
	if _, err := tmp.Write(key); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return nil, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return nil, err
	}
	return key, nil
}

func (s *Store) sealSecret(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	if len(s.secretKey) != 32 {
		return "", errors.New("secret key is not initialized")
	}
	block, err := aes.NewCipher(s.secretKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, nonce, []byte(plain), nil)
	return secretPrefix + base64.StdEncoding.EncodeToString(append(nonce, sealed...)), nil
}

func (s *Store) openSecret(stored string) (string, error) {
	if stored == "" || !strings.HasPrefix(stored, secretPrefix) {
		return stored, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, secretPrefix))
	if err != nil {
		return "", fmt.Errorf("decode encrypted secret: %w", err)
	}
	if len(s.secretKey) != 32 {
		return "", errors.New("secret key is not initialized")
	}
	block, err := aes.NewCipher(s.secretKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("encrypted secret is truncated")
	}
	nonce, ct := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", errors.New("could not decrypt secret (wrong LIBRECP_SECRET_KEY or secret.key changed)")
	}
	return string(plain), nil
}

// secretSettingKey reports whether a settings row holds a credential.
func secretSettingKey(key string) bool {
	k := strings.ToLower(key)
	if k == "notifications" {
		return true // JSON contains SMTP password / Telegram bot token
	}
	for _, word := range []string{"password", "passphrase", "secret", "token"} {
		if strings.Contains(k, word) {
			return true
		}
	}
	return false
}

func (s *Store) migrateSecrets() error {
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return err
	}
	type kv struct{ k, v string }
	var updates []kv
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			return err
		}
		if v != "" && secretSettingKey(k) && !strings.HasPrefix(v, secretPrefix) {
			sealed, err := s.sealSecret(v)
			if err != nil {
				rows.Close()
				return fmt.Errorf("encrypt setting %s: %w", k, err)
			}
			updates = append(updates, kv{k, sealed})
		}
	}
	rows.Close()
	for _, u := range updates {
		if _, err := s.db.Exec(`UPDATE settings SET value = ? WHERE key = ?`, u.v, u.k); err != nil {
			return err
		}
	}
	// Encrypt legacy plaintext remote-server tokens.
	rrows, err := s.db.Query(`SELECT id, token FROM remote_servers WHERE token <> ''`)
	if err != nil {
		return err
	}
	type tk struct {
		id int64
		v  string
	}
	var tokenUpdates []tk
	for rrows.Next() {
		var id int64
		var v string
		if err := rrows.Scan(&id, &v); err != nil {
			rrows.Close()
			return err
		}
		if !strings.HasPrefix(v, secretPrefix) {
			sealed, err := s.sealSecret(v)
			if err != nil {
				rrows.Close()
				return err
			}
			tokenUpdates = append(tokenUpdates, tk{id, sealed})
		}
	}
	rrows.Close()
	for _, u := range tokenUpdates {
		if _, err := s.db.Exec(`UPDATE remote_servers SET token = ? WHERE id = ?`, u.v, u.id); err != nil {
			return err
		}
	}

	// Encrypt legacy plaintext authenticator secrets. They are needed to verify
	// TOTP codes, so keep them recoverable with the same local master key used
	// for other panel credentials.
	urows, err := s.db.Query(`SELECT id, totp_secret FROM users WHERE totp_secret <> ''`)
	if err != nil {
		return err
	}
	type userSecret struct {
		id int64
		v  string
	}
	var userUpdates []userSecret
	for urows.Next() {
		var id int64
		var v string
		if err := urows.Scan(&id, &v); err != nil {
			urows.Close()
			return err
		}
		if !strings.HasPrefix(v, secretPrefix) {
			sealed, err := s.sealSecret(v)
			if err != nil {
				urows.Close()
				return fmt.Errorf("encrypt user TOTP secret for user %d: %w", id, err)
			}
			userUpdates = append(userUpdates, userSecret{id, sealed})
		}
	}
	if err := urows.Err(); err != nil {
		urows.Close()
		return err
	}
	urows.Close()
	for _, u := range userUpdates {
		if _, err := s.db.Exec(`UPDATE users SET totp_secret = ? WHERE id = ?`, u.v, u.id); err != nil {
			return err
		}
	}

	// Git repository URLs may contain HTTPS deploy-token credentials. Encrypt
	// the complete URL because it is needed by Git for subsequent deployments.
	grows, err := s.db.Query(`SELECT site_id, repo_url FROM git_deploys WHERE repo_url <> ''`)
	if err != nil {
		return err
	}
	type gitSecret struct {
		siteID int64
		v      string
	}
	var gitUpdates []gitSecret
	for grows.Next() {
		var siteID int64
		var v string
		if err := grows.Scan(&siteID, &v); err != nil {
			grows.Close()
			return err
		}
		if !strings.HasPrefix(v, secretPrefix) {
			sealed, err := s.sealSecret(v)
			if err != nil {
				grows.Close()
				return fmt.Errorf("encrypt Git deployment URL for site %d: %w", siteID, err)
			}
			gitUpdates = append(gitUpdates, gitSecret{siteID, sealed})
		}
	}
	if err := grows.Err(); err != nil {
		grows.Close()
		return err
	}
	grows.Close()
	for _, g := range gitUpdates {
		if _, err := s.db.Exec(`UPDATE git_deploys SET repo_url = ? WHERE site_id = ?`, g.v, g.siteID); err != nil {
			return err
		}
	}
	return nil
}
