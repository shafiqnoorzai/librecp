package panel

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/shafiqnoorzai/vpsdeck/internal/store"
)

var phpSizeRe = regexp.MustCompile(`^([1-9][0-9]*)([KMG])?$`)

func validatePHPSize(raw, label string) (string, error) {
	v := strings.ToUpper(strings.TrimSpace(raw))
	m := phpSizeRe.FindStringSubmatch(v)
	if m == nil {
		return "", fmt.Errorf("%s must look like 128M, 512M, 1G or 64K", label)
	}
	n, _ := strconv.ParseUint(m[1], 10, 64)
	mult := uint64(1)
	switch m[2] {
	case "K":
		mult = 1 << 10
	case "M":
		mult = 1 << 20
	case "G":
		mult = 1 << 30
	}
	if n*mult > 4<<30 {
		return "", fmt.Errorf("%s cannot exceed 4G", label)
	}
	return v, nil
}

type phpSettingsRequest struct {
	MemoryLimit       string `json:"memory_limit"`
	UploadMaxFilesize string `json:"upload_max_filesize"`
	PostMaxSize       string `json:"post_max_size"`
	MaxExecutionTime  int    `json:"max_execution_time"`
	DisplayErrors     string `json:"display_errors"`
}

func validatePHPSettings(req phpSettingsRequest) (store.SitePHPSettings, error) {
	var out store.SitePHPSettings
	var err error
	if out.MemoryLimit, err = validatePHPSize(req.MemoryLimit, "memory_limit"); err != nil {
		return out, err
	}
	if out.UploadMaxFilesize, err = validatePHPSize(req.UploadMaxFilesize, "upload_max_filesize"); err != nil {
		return out, err
	}
	if out.PostMaxSize, err = validatePHPSize(req.PostMaxSize, "post_max_size"); err != nil {
		return out, err
	}
	if req.MaxExecutionTime < 1 || req.MaxExecutionTime > 3600 {
		return out, fmt.Errorf("max_execution_time must be between 1 and 3600 seconds")
	}
	out.MaxExecutionTime = req.MaxExecutionTime
	switch strings.ToLower(strings.TrimSpace(req.DisplayErrors)) {
	case "on", "1", "true", "yes":
		out.DisplayErrors = "On"
	case "off", "0", "false", "no":
		out.DisplayErrors = "Off"
	default:
		return out, fmt.Errorf("display_errors must be On or Off")
	}
	return out, nil
}

const phpBlockBegin = "; BEGIN VPSDeck PHP settings (managed — changes are overwritten)"
const phpBlockEnd = "; END VPSDeck PHP settings"

func renderPHPBlock(s store.SitePHPSettings) string {
	return phpBlockBegin + "\n" +
		"memory_limit = " + s.MemoryLimit + "\n" +
		"upload_max_filesize = " + s.UploadMaxFilesize + "\n" +
		"post_max_size = " + s.PostMaxSize + "\n" +
		"max_execution_time = " + strconv.Itoa(s.MaxExecutionTime) + "\n" +
		"display_errors = " + s.DisplayErrors + "\n" +
		phpBlockEnd
}

func mergeUserINI(existing string, s store.SitePHPSettings) string {
	lines := strings.Split(strings.ReplaceAll(existing, "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(lines))
	inBlock := false
	for _, line := range lines {
		if strings.TrimSpace(line) == phpBlockBegin {
			inBlock = true
			continue
		}
		if inBlock {
			if strings.TrimSpace(line) == phpBlockEnd {
				inBlock = false
			}
			continue
		}
		kept = append(kept, line)
	}
	for len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
		kept = kept[:len(kept)-1]
	}
	if len(kept) > 0 {
		kept = append(kept, "")
	}
	return strings.Join(kept, "\n") + renderPHPBlock(s) + "\n"
}

func writeUserINI(root string, s store.SitePHPSettings) error {
	target := filepath.Join(root, ".user.ini")
	existing, _ := os.ReadFile(target)
	content := mergeUserINI(string(existing), s)
	mode := os.FileMode(0o644)
	var uid, gid int
	haveOwner := false
	if fi, err := os.Lstat(target); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf(".user.ini is a symbolic link")
		}
		mode = fi.Mode().Perm()
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			uid, gid, haveOwner = int(st.Uid), int(st.Gid), true
		}
	} else if fi, err := os.Stat(root); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			uid, gid, haveOwner = int(st.Uid), int(st.Gid), true
		}
	}
	tmp, err := os.CreateTemp(root, ".vpsdeck-userini-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.WriteString(content); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if haveOwner {
		if err := tmp.Chown(uid, gid); err != nil && os.Geteuid() == 0 {
			cleanup()
			return err
		}
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func (s *Server) phpSiteForRequest(r *http.Request) (store.Site, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return store.Site{}, appError(http.StatusNotFound, "Website not found.")
	}
	site, err := s.store.SiteByID(id)
	if err != nil {
		return store.Site{}, appError(http.StatusNotFound, "Website not found.")
	}
	if site.Type != "php" {
		return site, appError(http.StatusBadRequest, "PHP settings are only available for PHP websites.")
	}
	if strings.TrimSpace(site.RootPath) == "" {
		return site, appError(http.StatusBadRequest, "This website has no document root.")
	}
	return site, nil
}

func (s *Server) handleGetPHPSettings(w http.ResponseWriter, r *http.Request) {
	site, err := s.phpSiteForRequest(r)
	if err != nil {
		s.failApp(w, err)
		return
	}
	settings, err := s.store.GetSitePHPSettings(site.ID)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load PHP settings.")
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) handleUpdatePHPSettings(w http.ResponseWriter, r *http.Request) {
	site, err := s.phpSiteForRequest(r)
	if err != nil {
		s.failApp(w, err)
		return
	}
	var req phpSettingsRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	settings, err := validatePHPSettings(req)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if fi, err := os.Lstat(site.RootPath); err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		s.fail(w, http.StatusBadRequest, "The website document root is not available.")
		return
	}
	settings.SiteID = site.ID
	if err := writeUserINI(site.RootPath, settings); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not write .user.ini: "+err.Error())
		return
	}
	if err := s.store.SaveSitePHPSettings(settings); err != nil {
		s.fail(w, http.StatusInternalServerError, "Settings file written, but saving to the database failed.")
		return
	}
	s.audit(r, "site.php_settings", site.Domain, "success", fmt.Sprintf("memory_limit=%s upload_max_filesize=%s post_max_size=%s max_execution_time=%d display_errors=%s", settings.MemoryLimit, settings.UploadMaxFilesize, settings.PostMaxSize, settings.MaxExecutionTime, settings.DisplayErrors))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "settings": settings, "message": "PHP settings saved to .user.ini. PHP-FPM reads .user.ini changes within about 5 minutes."})
}
