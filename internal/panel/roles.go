package panel

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/shafiqnoorzai/vpsdeck/internal/store"
)

const tokenAuthKey ctxKey = 2

func (s *Server) sessionFromAPIToken(r *http.Request) (*store.Session, bool) {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if h == "" {
		return nil, false
	}
	parts := strings.SplitN(h, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return nil, false
	}
	raw := strings.TrimSpace(parts[1])
	if !strings.HasPrefix(raw, "vpsd_") {
		return nil, false
	}
	tok, err := s.store.APITokenByHash(hashToken(raw))
	if err != nil {
		return nil, false
	}
	now := s.nowTime().Unix()
	if tok.ExpiresAt > 0 && tok.ExpiresAt < now {
		_, _ = s.store.DeleteAPIToken(tok.ID, tok.UserID)
		return nil, false
	}
	user, err := s.store.UserByID(tok.UserID)
	if err != nil {
		return nil, false
	}
	_ = s.store.TouchAPIToken(tok.ID)
	return &store.Session{
		TokenHash: fmt.Sprintf("token:%d", tok.ID), UserID: user.ID, User: user,
	}, true
}

func tokenAuthFrom(r *http.Request) bool {
	v, _ := r.Context().Value(tokenAuthKey).(bool)
	return v
}

func selfServicePath(path string) bool {
	switch {
	case path == "/api/auth/logout", path == "/api/auth/password", path == "/api/auth/profile":
		return true
	case strings.HasPrefix(path, "/api/auth/2fa"):
		return true
	case strings.HasPrefix(path, "/api/tokens"):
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
		role = "admin"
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
	if sess == nil || (sess.User.Role != "admin" && sess.User.Role != "") {
		writeError(w, http.StatusForbidden, "Administrator access is required.")
		return false
	}
	return true
}

var _ = context.Background
