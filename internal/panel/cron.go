package panel

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/shafiqnoorzai/vpsdeck/internal/store"
)

const defaultCronFile = "/etc/cron.d/vpsdeck-managed"

var cronPartRe = regexp.MustCompile(`^(\*|\d+|\d+-\d+)(/\d+)?$`)

func validCronField(field string, min, max int) bool {
	if field == "" {
		return false
	}
	for _, part := range strings.Split(field, ",") {
		m := cronPartRe.FindStringSubmatch(part)
		if m == nil {
			return false
		}
		base, step := m[1], ""
		if len(m) > 2 {
			step = strings.TrimPrefix(m[2], "/")
		}
		if step != "" {
			n, err := strconv.Atoi(step)
			if err != nil || n < 1 || n > max {
				return false
			}
		}
		if base != "*" {
			lo, hi := 0, 0
			if strings.Contains(base, "-") {
				parts := strings.SplitN(base, "-", 2)
				var e1, e2 error
				lo, e1 = strconv.Atoi(parts[0])
				hi, e2 = strconv.Atoi(parts[1])
				if e1 != nil || e2 != nil || lo < min || hi > max || lo > hi {
					return false
				}
			} else {
				v, err := strconv.Atoi(base)
				if err != nil || v < min || v > max {
					return false
				}
			}
		}
	}
	return true
}

func validateCronJob(name, schedule, command string) (string, string, string, error) {
	name = strings.TrimSpace(name)
	command = strings.TrimSpace(command)
	schedule = strings.Join(strings.Fields(schedule), " ")
	if name == "" || len(name) > 80 || strings.ContainsAny(name, "\r\n\x00") {
		return "", "", "", errors.New("name must be 1-80 characters on one line")
	}
	if command == "" || len(command) > 500 || strings.ContainsAny(command, "\r\n\x00") {
		return "", "", "", errors.New("command must be 1-500 characters on one line")
	}
	fields := strings.Fields(schedule)
	if len(fields) != 5 {
		return "", "", "", errors.New("schedule must have 5 fields: minute hour day-of-month month day-of-week")
	}
	bounds := [][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	for i, f := range fields {
		if !validCronField(f, bounds[i][0], bounds[i][1]) {
			return "", "", "", fmt.Errorf("invalid cron field %d (%q)", i+1, f)
		}
	}
	return name, schedule, command, nil
}

func renderCronFile(jobs []store.CronJob) string {
	var b strings.Builder
	b.WriteString("# Managed by VPSDeck — do not edit manually; changes are overwritten.\n")
	b.WriteString("# Cron jobs run as root. Manage them in VPSDeck → System → Cron.\n\n")
	for _, j := range jobs {
		status := ""
		prefix := ""
		if !j.Enabled {
			status = " (disabled)"
			prefix = "# "
		}
		safeName := strings.NewReplacer("\r", " ", "\n", " ").Replace(j.Name)
		fmt.Fprintf(&b, "# job %d: %s%s\n", j.ID, safeName, status)
		fmt.Fprintf(&b, "%s%s root %s\n\n", prefix, j.Schedule, j.Command)
	}
	return b.String()
}

func writeCronFile(path string, jobs []store.CronJob) error {
	if path == "" {
		return errors.New("cron file path is empty")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".vpsdeck-cron-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.WriteString(renderCronFile(jobs)); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func (s *Server) cronAvailableForMutation() bool {
	return !(s.cfg.DryRun && s.cronFile == defaultCronFile)
}

func (s *Server) syncCronFile() error {
	jobs, err := s.store.ListCronJobs()
	if err != nil {
		return err
	}
	return writeCronFile(s.cronFile, jobs)
}

func (s *Server) handleListCron(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.store.ListCronJobs()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load cron jobs.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": jobs, "file": s.cronFile, "dry_run": s.cfg.DryRun})
}

type cronJobRequest struct {
	Name     string `json:"name"`
	Schedule string `json:"schedule"`
	Command  string `json:"command"`
	Enabled  *bool  `json:"enabled"`
}

func (s *Server) handleCreateCron(w http.ResponseWriter, r *http.Request) {
	if !s.cronAvailableForMutation() {
		s.fail(w, http.StatusBadRequest, "Cron changes are disabled in dry-run mode.")
		return
	}
	var req cronJobRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	name, schedule, command, err := validateCronJob(req.Name, req.Schedule, req.Command)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	job, err := s.store.CreateCronJob(store.CronJob{Name: name, Schedule: schedule, Command: command, Enabled: enabled})
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not save the cron job.")
		return
	}
	if err := s.syncCronFile(); err != nil {
		s.fail(w, http.StatusInternalServerError, "Job saved, but writing the cron file failed: "+err.Error())
		return
	}
	s.audit(r, "cron.create", name, "success", schedule+" · "+command)
	writeJSON(w, http.StatusCreated, job)
}

func (s *Server) handleUpdateCron(w http.ResponseWriter, r *http.Request) {
	if !s.cronAvailableForMutation() {
		s.fail(w, http.StatusBadRequest, "Cron changes are disabled in dry-run mode.")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Cron job not found.")
		return
	}
	existing, err := s.store.CronJobByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Cron job not found.")
		return
	}
	var req cronJobRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	name, schedule, command, err := validateCronJob(req.Name, req.Schedule, req.Command)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	enabled := existing.Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	existing.Name, existing.Schedule, existing.Command, existing.Enabled = name, schedule, command, enabled
	if err := s.store.UpdateCronJob(existing); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not update the cron job.")
		return
	}
	if err := s.syncCronFile(); err != nil {
		s.fail(w, http.StatusInternalServerError, "Job saved, but writing the cron file failed: "+err.Error())
		return
	}
	s.audit(r, "cron.update", name, "success", fmt.Sprintf("enabled=%v · %s · %s", enabled, schedule, command))
	writeJSON(w, http.StatusOK, existing)
}

func (s *Server) handleDeleteCron(w http.ResponseWriter, r *http.Request) {
	if !s.cronAvailableForMutation() {
		s.fail(w, http.StatusBadRequest, "Cron changes are disabled in dry-run mode.")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Cron job not found.")
		return
	}
	job, err := s.store.CronJobByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Cron job not found.")
		return
	}
	if err := s.store.DeleteCronJob(id); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not delete the cron job.")
		return
	}
	if err := s.syncCronFile(); err != nil {
		s.fail(w, http.StatusInternalServerError, "Job deleted, but writing the cron file failed: "+err.Error())
		return
	}
	s.audit(r, "cron.delete", job.Name, "success", "Deleted cron job "+job.Schedule)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Cron job deleted."})
}

var _ = time.Now
