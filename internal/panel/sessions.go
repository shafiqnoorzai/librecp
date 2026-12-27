package panel

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/shafiqnoorzai/vpsdeck/internal/store"
)

var sessionPrefixRe = regexp.MustCompile(`^[0-9a-f]{16,64}$`)

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	_ = s.store.DeleteExpiredSessions()
	admin := sess.User.Role == "admin" && !tokenAuthFrom(r)
	var filter *int64
	if !admin {
		uid := sess.User.ID
		filter = &uid
	}
	infos, err := s.store.ListSessionInfos(filter)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load sessions.")
		return
	}
	for i := range infos {
		if infos[i].Hash == sess.TokenHash {
			infos[i].Current = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": infos, "can_view_all": admin})
}

func (s *Server) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	if !sessionPrefixRe.MatchString(id) {
		s.fail(w, http.StatusBadRequest, "Invalid session id.")
		return
	}
	if !strings.HasPrefix(sess.TokenHash, "token:") && strings.HasPrefix(sess.TokenHash, id) {
		s.fail(w, http.StatusBadRequest, "You cannot revoke the current session here. Use Sign out instead.")
		return
	}
	var filter *int64
	if sess.User.Role != "admin" {
		uid := sess.User.ID
		filter = &uid
	}
	removed, err := s.store.DeleteSessionByPrefix(id, filter)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not revoke the session.")
		return
	}
	if !removed {
		s.fail(w, http.StatusNotFound, "Session not found.")
		return
	}
	s.audit(r, "session.revoke", "session "+id[:8], "success", "Revoked an active session")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Session revoked."})
}

func (s *Server) handleRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r)
	keep := sess.TokenHash
	if strings.HasPrefix(keep, "token:") {
		keep = ""
	}
	n, err := s.store.DeleteOtherUserSessions(sess.User.ID, keep)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not revoke other sessions.")
		return
	}
	s.audit(r, "session.revoke_others", sess.User.Username, "success", "Signed out other sessions")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revoked": n, "message": "Signed out other sessions."})
}

var _ = store.SessionInfo{}
