package panel

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/shafiqnoorzai/librecp/internal/store"
)

const (
	tokenAuthKey  ctxKey = 2
	tokenScopeKey ctxKey = 3
)

func (s *Server) sessionFromAPIToken(r *http.Request) (*store.Session, []string, bool) {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if h == "" {
		return nil, nil, false
	}
	parts := strings.SplitN(h, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return nil, nil, false
	}
	raw := strings.TrimSpace(parts[1])
	if !strings.HasPrefix(raw, "vpsd_") {
		return nil, nil, false
	}
	tok, err := s.store.APITokenByHash(hashToken(raw))
	if err != nil {
		return nil, nil, false
	}
	now := s.nowTime().Unix()
	if tok.ExpiresAt > 0 && tok.ExpiresAt < now {
		_, _ = s.store.DeleteAPIToken(tok.ID, tok.UserID)
		return nil, nil, false
	}
	user, err := s.store.UserByID(tok.UserID)
	if err != nil {
		return nil, nil, false
	}
	_ = s.store.TouchAPIToken(tok.ID)
	return &store.Session{
		TokenHash: fmt.Sprintf("token:%d", tok.ID), UserID: user.ID, User: user,
	}, tok.Scopes, true
}

func tokenAuthFrom(r *http.Request) bool {
	v, _ := r.Context().Value(tokenAuthKey).(bool)
	return v
}

func tokenScopesFrom(r *http.Request) []string {
	v, _ := r.Context().Value(tokenScopeKey).([]string)
	return v
}

func scopeArea(path string) string {
	switch {
	case path == "/api/sites" || strings.HasPrefix(path, "/api/sites/"):
		return "sites"
	case strings.HasPrefix(path, "/api/files"), strings.HasPrefix(path, "/api/domains"), strings.HasPrefix(path, "/api/dns"), strings.HasPrefix(path, "/api/cron"), strings.HasPrefix(path, "/api/apps"), strings.HasPrefix(path, "/api/certificates"):
		return "sites"
	case strings.HasPrefix(path, "/api/backups"):
		return "backups"
	case strings.HasPrefix(path, "/api/cloud-providers"), strings.HasPrefix(path, "/api/cloudflare"), strings.HasPrefix(path, "/api/remote-servers"):
		return "cloud"
	case strings.HasPrefix(path, "/api/monitors"), strings.HasPrefix(path, "/api/incidents"), strings.HasPrefix(path, "/api/status-pages"), strings.HasPrefix(path, "/api/log-archive"), strings.HasPrefix(path, "/api/os-updates"), strings.HasPrefix(path, "/api/workflows"):
		return "ops"
	}
	return ""
}

// tokenScopeAllowed applies the API token's explicit permission scopes.
//   - read:    GET/HEAD/OPTIONS on any endpoint allowed by the owner's role
//   - sites:   /api/sites, /api/files, /api/domains, /api/dns, /api/cron, /api/apps
//   - backups: /api/backups (local + off-site)
//   - cloud:   /api/cloud-providers, /api/cloudflare, /api/remote-servers
//
// /api/auth/me is always readable so clients can verify a token.
func tokenScopeAllowed(r *http.Request, scopes []string) (bool, string) {
	has := map[string]bool{}
	for _, sc := range scopes {
		has[strings.ToLower(strings.TrimSpace(sc))] = true
	}
	method := r.Method
	safe := method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
	path := r.URL.Path
	if path == "/api/auth/me" {
		return true, ""
	}
	if has["read"] && safe {
		return true, ""
	}
	if area := scopeArea(path); area != "" && has[area] {
		return true, ""
	}
	return false, "This API token's permissions do not allow " + method + " " + path + ". Create a token with the required scope (read, sites, backups or cloud)."
}

func viewerRestrictedReadPath(path string) bool {
	switch {
	case strings.HasPrefix(path, "/api/files") && path != "/api/files/roots",
		strings.HasPrefix(path, "/api/backups"),
		strings.HasPrefix(path, "/api/cron"),
		strings.HasPrefix(path, "/api/logs"),
		strings.HasPrefix(path, "/api/docker/"):
		return true
	default:
		return false
	}
}

func selfServicePath(path string) bool {
	switch {
	case path == "/api/auth/logout", path == "/api/auth/password", path == "/api/auth/profile":
		return true
	case strings.HasPrefix(path, "/api/auth/2fa"):
		return true
	case strings.HasPrefix(path, "/api/tokens"):
		return true
	case strings.HasPrefix(path, "/api/sessions"):
		return true
	}
	return false
}

// roleAllowed enforces the three panel roles:
//   - admin: everything
//   - operator: everything except user management, security changes, notifications config and self-update
//   - viewer: read-only except self-service (profile, password, 2FA, own API tokens, logout)
func (s *Server) roleAllowed(r *http.Request, role string) (bool, string) {
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" {
		return false, "Unknown account role."
	}
	method := r.Method
	safe := method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
	path := r.URL.Path
	if role != "admin" && strings.HasPrefix(r.URL.Path, "/api/users") {
		return false, "Administrator access is required."
	}
	switch role {
	case "admin":
		return true, ""
	case "viewer":
		if safe && viewerRestrictedReadPath(path) {
			return false, "Viewer accounts cannot access sensitive files, backups, logs, cron jobs or Docker details."
		}
		if safe || selfServicePath(path) {
			return true, ""
		}
		return false, "Your viewer account is read-only and cannot make changes."
	case "operator":
		if strings.HasPrefix(path, "/api/users") {
			return false, "Operator accounts cannot manage users."
		}
		if !safe {
			if strings.HasPrefix(path, "/api/security") {
				return false, "Operator accounts cannot change security settings."
			}
			if path == "/api/update/apply" {
				return false, "Operator accounts cannot update the control panel."
			}
			if strings.HasPrefix(path, "/api/notifications") {
				return false, "Operator accounts cannot change notification settings."
			}
		}
		return true, ""
	default:
		return false, "Unknown account role."
	}
}

// requireAdmin is a convenience for handlers where middleware alone is not enough.
func requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	sess := sessionFrom(r)
	if sess == nil || !strings.EqualFold(strings.TrimSpace(sess.User.Role), "admin") {
		writeError(w, http.StatusForbidden, "Administrator access is required.")
		return false
	}
	return true
}

var _ = context.Background
