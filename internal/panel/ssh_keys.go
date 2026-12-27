package panel

import (
	"net/http"
	"strings"

	"github.com/shafiqnoorzai/vpsdeck/internal/integrations"
)

func (s *Server) handleListSSHKeys(w http.ResponseWriter, r *http.Request) {
	keys, exists, err := integrations.ReadAuthorizedKeys(s.cfg.AuthorizedKeys)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not read authorized_keys.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": s.cfg.AuthorizedKeys, "exists": exists, "keys": keys, "dry_run": s.cfg.DryRun})
}

type sshKeyRequest struct {
	PublicKey string `json:"public_key"`
}

func (s *Server) handleAddSSHKey(w http.ResponseWriter, r *http.Request) {
	var req sshKeyRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.PublicKey) == "" {
		s.fail(w, http.StatusBadRequest, "Paste an SSH public key (for example the contents of your ~/.ssh/id_ed25519.pub).")
		return
	}
	key, err := integrations.AddAuthorizedKey(s.cfg.AuthorizedKeys, req.PublicKey)
	if err != nil {
		s.audit(r, "security.ssh_key", "authorized_keys", "failed", err.Error())
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	label := key.Comment
	if label == "" {
		label = key.Fingerprint
	}
	s.audit(r, "security.ssh_key", label, "success", "Added SSH key "+key.Fingerprint+" ("+key.Type+")")
	keys, _, _ := integrations.ReadAuthorizedKeys(s.cfg.AuthorizedKeys)
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "key": key, "keys": keys, "message": "SSH key added to authorized_keys."})
}

func (s *Server) handleDeleteSSHKey(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if len(id) != 64 {
		s.fail(w, http.StatusBadRequest, "Invalid SSH key id.")
		return
	}
	label := id[:12] + "…"
	if keys, _, err := integrations.ReadAuthorizedKeys(s.cfg.AuthorizedKeys); err == nil {
		for _, k := range keys {
			if k.ID == id {
				if k.Comment != "" {
					label = k.Comment
				} else {
					label = k.Fingerprint
				}
				break
			}
		}
	}
	removed, err := integrations.RemoveAuthorizedKey(s.cfg.AuthorizedKeys, id)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not update authorized_keys.")
		return
	}
	if !removed {
		s.fail(w, http.StatusNotFound, "SSH key not found.")
		return
	}
	s.audit(r, "security.ssh_key", label, "success", "Removed SSH key from authorized_keys")
	keys, _, _ := integrations.ReadAuthorizedKeys(s.cfg.AuthorizedKeys)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "keys": keys, "message": "SSH key removed from authorized_keys."})
}
