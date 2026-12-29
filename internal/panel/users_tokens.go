package panel

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/shafiqnoorzai/librecp/internal/integrations"
	"github.com/shafiqnoorzai/librecp/internal/store"
)

func validRole(role string) bool {
	return role == "admin" || role == "operator" || role == "viewer"
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load users.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": users})
}

type createUserRequest struct {
	Name     string `json:"name"`
	Username string `json:"username"`
	Email    string `json:"email"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req createUserRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Username = strings.TrimSpace(req.Username)
	req.Email = strings.TrimSpace(req.Email)
	req.Role = strings.ToLower(strings.TrimSpace(req.Role))
	if req.Role == "" {
		req.Role = "viewer"
	}
	if req.Name == "" || len(req.Name) > 80 {
		s.fail(w, http.StatusBadRequest, "Enter a name up to 80 characters.")
		return
	}
	if !usernameRe.MatchString(req.Username) {
		s.fail(w, http.StatusBadRequest, "Username must be 3-32 characters using letters, digits, dot, dash or underscore.")
		return
	}
	if !integrations.IsValidEmail(req.Email) {
		s.fail(w, http.StatusBadRequest, "Enter a valid email address.")
		return
	}
	if !validRole(req.Role) {
		s.fail(w, http.StatusBadRequest, "Role must be admin, operator or viewer.")
		return
	}
	if err := validateAdminPassword(req.Password); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := s.store.UserByUsername(req.Username); err == nil {
		s.fail(w, http.StatusConflict, "That username is already taken.")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), 11)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not secure the password.")
		return
	}
	user, err := s.store.CreateUserWithRole(req.Username, req.Email, req.Name, string(hash), req.Role)
	if err != nil {
		s.fail(w, http.StatusConflict, "Could not create the user (username or email may already exist).")
		return
	}
	s.audit(r, "user.create", user.Username, "success", "Created "+req.Role+" account")
	writeJSON(w, http.StatusCreated, user)
}

type updateUserRequest struct {
	Role string `json:"role"`
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "User not found.")
		return
	}
	var req updateUserRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Role = strings.ToLower(strings.TrimSpace(req.Role))
	if !validRole(req.Role) {
		s.fail(w, http.StatusBadRequest, "Role must be admin, operator or viewer.")
		return
	}
	target, err := s.store.UserByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "User not found.")
		return
	}
	if id == sess.User.ID {
		s.fail(w, http.StatusBadRequest, "You cannot change your own role. Ask another administrator.")
		return
	}
	if target.Role == "admin" && req.Role != "admin" {
		n, _ := s.store.CountAdmins()
		if n <= 1 {
			s.fail(w, http.StatusBadRequest, "At least one administrator account is required.")
			return
		}
	}
	if err := s.store.UpdateUserRole(id, req.Role); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not update the user.")
		return
	}
	s.audit(r, "user.update", target.Username, "success", "Role changed from "+target.Role+" to "+req.Role)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": target.Username + " is now " + req.Role + "."})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "User not found.")
		return
	}
	if id == sess.User.ID {
		s.fail(w, http.StatusBadRequest, "You cannot delete your own account.")
		return
	}
	target, err := s.store.UserByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "User not found.")
		return
	}
	if target.Role == "admin" {
		n, _ := s.store.CountAdmins()
		if n <= 1 {
			s.fail(w, http.StatusBadRequest, "At least one administrator account is required.")
			return
		}
	}
	_ = s.store.DeleteAllUserSessions(id)
	if err := s.store.DeleteUser(id); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not delete the user.")
		return
	}
	s.audit(r, "user.delete", target.Username, "success", "Deleted "+target.Role+" account")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "User " + target.Username + " deleted."})
}

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	tokens, err := s.store.ListAPITokens(sess.User.ID)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load API tokens.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": tokens})
}

type createTokenRequest struct {
	Name        string   `json:"name"`
	ExpiresDays int      `json:"expires_days"`
	Scopes      []string `json:"scopes"`
}

var validTokenScopes = map[string]bool{"read": true, "sites": true, "backups": true, "cloud": true, "ops": true}

func normalizeTokenScopes(raw []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range raw {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || seen[s] {
			continue
		}
		if !validTokenScopes[s] {
			return nil, fmt.Errorf("unknown token scope %q (valid: read, sites, backups, cloud, ops)", s)
		}
		seen[s] = true
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("select at least one permission for the token")
	}
	return out, nil
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	var req createTokenRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 60 {
		s.fail(w, http.StatusBadRequest, "Enter a token name up to 60 characters.")
		return
	}
	if req.ExpiresDays < 0 || req.ExpiresDays > 365 {
		s.fail(w, http.StatusBadRequest, "Expiry must be between 1 and 365 days (or 0 for no expiry).")
		return
	}
	scopes, err := normalizeTokenScopes(req.Scopes)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	randPart, err := randomToken(32)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not generate a token.")
		return
	}
	plain := "vpsd_" + randPart
	prefix := randPart[:12]
	var expires int64
	if req.ExpiresDays > 0 {
		expires = time.Now().AddDate(0, 0, req.ExpiresDays).Unix()
	}
	stored, err := s.store.CreateAPIToken(store.APIToken{
		UserID: sess.User.ID, Name: req.Name, Prefix: prefix, TokenHash: hashToken(plain), Scopes: scopes, ExpiresAt: expires,
	})
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not save the API token.")
		return
	}
	s.audit(r, "token.create", req.Name, "success", "Created API token "+prefix+"… for "+sess.User.Username)
	writeJSON(w, http.StatusCreated, map[string]any{"token": plain, "item": stored, "message": "Save this token now — it is shown only once."})
}

func (s *Server) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "API token not found.")
		return
	}
	ok, err := s.store.DeleteAPIToken(id, sess.User.ID)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not delete the API token.")
		return
	}
	if !ok {
		s.fail(w, http.StatusNotFound, "API token not found.")
		return
	}
	s.audit(r, "token.delete", fmt.Sprintf("token %d", id), "success", "Revoked API token")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "API token revoked."})
}
