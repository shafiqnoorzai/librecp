package panel

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/store"
)

var workflowPlaceholderRe = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_]+)\s*\}\}`)

// WorkflowStep is one step of a workflow (parsed from the stored JSON).
type WorkflowStep struct {
	Type    string            `json:"type"`
	URL     string            `json:"url,omitempty"`
	Method  string            `json:"method,omitempty"`
	Body    string            `json:"body,omitempty"`
	Subject string            `json:"subject,omitempty"`
	Message string            `json:"message,omitempty"`
	Action  string            `json:"action,omitempty"`
	Kind    string            `json:"kind,omitempty"`
	Name    string            `json:"name,omitempty"`
	What    string            `json:"what,omitempty"`
	Seconds int               `json:"seconds,omitempty"`
	Key     string            `json:"key,omitempty"`
	Equals  string            `json:"equals,omitempty"`
	Steps   []json.RawMessage `json:"steps,omitempty"`
	Else    []json.RawMessage `json:"else,omitempty"`
}

func workflowTriggerTypes() map[string]bool {
	return map[string]bool{
		"manual": true, "schedule": true, "webhook": true,
		"monitor_down": true, "monitor_up": true, "site_down": true, "site_up": true, "backup_failed": true,
	}
}

func workflowStepTypes() map[string]bool {
	return map[string]bool{
		"http_request": true, "send_alert": true, "service_action": true,
		"run_backup": true, "wait": true, "if": true,
	}
}

func validWorkflowSteps(raw string, depth int) error {
	if depth > 3 {
		return fmt.Errorf("workflow steps are nested too deeply")
	}
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var steps []WorkflowStep
	if err := json.Unmarshal([]byte(raw), &steps); err != nil {
		return fmt.Errorf("steps must be a JSON array of step objects")
	}
	if len(steps) > 50 {
		return fmt.Errorf("a workflow can have up to 50 steps")
	}
	for i, st := range steps {
		if !workflowStepTypes()[st.Type] {
			return fmt.Errorf("step %d: unknown step type %q", i+1, st.Type)
		}
		switch st.Type {
		case "http_request":
			if !strings.HasPrefix(st.URL, "http://") && !strings.HasPrefix(st.URL, "https://") {
				return fmt.Errorf("step %d: http_request needs an http(s) url", i+1)
			}
		case "service_action":
			if st.Action != "start" && st.Action != "stop" && st.Action != "restart" {
				return fmt.Errorf("step %d: service_action action must be start, stop or restart", i+1)
			}
			if st.Kind == "" {
				st.Kind = "systemd"
			}
			if st.Kind != "systemd" && st.Kind != "docker" {
				return fmt.Errorf("step %d: service_action kind must be systemd or docker", i+1)
			}
			if strings.TrimSpace(st.Name) == "" {
				return fmt.Errorf("step %d: service_action needs a service name", i+1)
			}
			if st.Kind == "docker" && !logContainerNameRe.MatchString(st.Name) {
				return fmt.Errorf("step %d: invalid container name", i+1)
			}
			if st.Kind == "systemd" && !validPackageName(strings.TrimSuffix(st.Name, ".service")) {
				return fmt.Errorf("step %d: invalid systemd unit name", i+1)
			}
		case "run_backup":
			if st.What == "" {
				st.What = "schedule"
			}
			if st.What != "schedule" && st.What != "panel" {
				return fmt.Errorf("step %d: run_backup what must be schedule or panel", i+1)
			}
		case "wait":
			if st.Seconds < 1 || st.Seconds > 300 {
				return fmt.Errorf("step %d: wait seconds must be between 1 and 300", i+1)
			}
		case "if":
			if strings.TrimSpace(st.Key) == "" {
				return fmt.Errorf("step %d: if needs a key", i+1)
			}
			for _, branch := range [][]json.RawMessage{st.Steps, st.Else} {
				if len(branch) == 0 {
					continue
				}
				b, _ := json.Marshal(branch)
				if err := validWorkflowSteps(string(b), depth+1); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func renderPlaceholders(text string, vars map[string]string) string {
	return workflowPlaceholderRe.ReplaceAllStringFunc(text, func(m string) string {
		key := strings.TrimSpace(workflowPlaceholderRe.FindStringSubmatch(m)[1])
		if v, ok := vars[key]; ok {
			return v
		}
		return m
	})
}

func newWebhookToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}

// scheduleDue reports whether a schedule-triggered workflow should run now.
func scheduleDue(cfgRaw string, lastRun, now int64) bool {
	var cfg struct {
		Interval string `json:"interval"` // hourly | daily | weekly
		Hour     int    `json:"hour"`
		Minute   int    `json:"minute"`
		Weekday  int    `json:"weekday"`
	}
	if json.Unmarshal([]byte(cfgRaw), &cfg) != nil {
		return false
	}
	t := time.Unix(now, 0).UTC()
	switch cfg.Interval {
	case "hourly":
		if t.Minute() < cfg.Minute {
			return false
		}
		slot := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), cfg.Minute, 0, 0, time.UTC).Unix()
		return lastRun < slot
	case "daily", "":
		slot := time.Date(t.Year(), t.Month(), t.Day(), cfg.Hour, cfg.Minute, 0, 0, time.UTC)
		if slot.After(t) {
			slot = slot.AddDate(0, 0, -1)
		}
		return lastRun < slot.Unix()
	case "weekly":
		daysBack := (int(t.Weekday()) - cfg.Weekday + 7) % 7
		slot := time.Date(t.Year(), t.Month(), t.Day(), cfg.Hour, cfg.Minute, 0, 0, time.UTC).AddDate(0, 0, -daysBack)
		if slot.After(t) {
			slot = slot.AddDate(0, 0, -7)
		}
		return lastRun < slot.Unix()
	}
	return false
}

// fireWorkflows starts every enabled workflow with the matching trigger.
func (s *Server) fireWorkflows(ctx context.Context, triggerType string, vars map[string]string) {
	wfs, err := s.store.ListWorkflows()
	if err != nil {
		return
	}
	for _, wf := range wfs {
		if !wf.Enabled || wf.TriggerType != triggerType {
			continue
		}
		wf := wf
		go func() {
			cctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			s.runWorkflow(cctx, wf, triggerType, vars)
		}()
	}
}

// runWorkflow executes a workflow's steps and records the run.
func (s *Server) runWorkflow(ctx context.Context, wf store.Workflow, trigger string, vars map[string]string) store.WorkflowRun {
	if vars == nil {
		vars = map[string]string{}
	}
	if _, ok := vars["trigger"]; !ok {
		vars["trigger"] = trigger
	}
	vars["workflow"] = wf.Name
	run, err := s.store.CreateWorkflowRun(store.WorkflowRun{WorkflowID: wf.ID, WorkflowName: wf.Name, Trigger: trigger, Status: "running"})
	if err != nil {
		log.Printf("workflow %d: create run: %v", wf.ID, err)
		return store.WorkflowRun{}
	}
	_ = s.store.TouchWorkflowRun(wf.ID, run.StartedAt)
	var logBuf strings.Builder
	logf := func(format string, args ...any) {
		fmt.Fprintf(&logBuf, "[%s] %s\n", time.Now().UTC().Format("15:04:05"), fmt.Sprintf(format, args...))
	}
	logf("Workflow %q started (trigger: %s)", wf.Name, trigger)

	var steps []WorkflowStep
	_ = json.Unmarshal([]byte(wf.Steps), &steps)
	failMsg := ""
	if err := s.execWorkflowSteps(ctx, steps, vars, logf, 0); err != nil {
		failMsg = err.Error()
		logf("FAILED: %s", failMsg)
	} else {
		logf("Workflow finished successfully.")
	}
	status := "success"
	detail := "Completed"
	if failMsg != "" {
		status = "failed"
		detail = failMsg
	}
	_ = s.store.FinishWorkflowRun(run.ID, status, detail, logBuf.String())
	_ = s.store.PruneWorkflowRuns(100)
	if status == "failed" {
		cfg, _ := s.loadNotificationConfig()
		subject := fmt.Sprintf("Workflow failed: %s", wf.Name)
		body := fmt.Sprintf("Workflow %q failed.\n\nTrigger: %s\nReason: %s\n\n%s\nHost: %s", wf.Name, trigger, detail, logBuf.String(), hostnameForAlert()) + notificationTrailer()
		s.dispatchNotificationAsync(cfg, "workflow.failed", subject, body)
	}
	out, _ := s.store.WorkflowRunByID(run.ID)
	return out
}

func (s *Server) execWorkflowSteps(ctx context.Context, steps []WorkflowStep, vars map[string]string, logf func(string, ...any), depth int) error {
	for i, st := range steps {
		if ctx.Err() != nil {
			return fmt.Errorf("workflow timed out")
		}
		label := fmt.Sprintf("step %d (%s)", i+1, st.Type)
		switch st.Type {
		case "wait":
			logf("%s: waiting %ds", label, st.Seconds)
			select {
			case <-time.After(time.Duration(st.Seconds) * time.Second):
			case <-ctx.Done():
				return fmt.Errorf("workflow timed out while waiting")
			}
		case "http_request":
			method := strings.ToUpper(strings.TrimSpace(st.Method))
			if method == "" {
				method = http.MethodGet
			}
			url := renderPlaceholders(st.URL, vars)
			body := renderPlaceholders(st.Body, vars)
			var rdr io.Reader
			if body != "" {
				rdr = bytes.NewBufferString(body)
			}
			req, err := http.NewRequestWithContext(ctx, method, url, rdr)
			if err != nil {
				return fmt.Errorf("%s: %v", label, err)
			}
			if body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			req.Header.Set("User-Agent", "LibreCP-Workflow/1.0")
			resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
			if err != nil {
				return fmt.Errorf("%s: %s: %v", label, url, err)
			}
			snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			logf("%s: %s %s → HTTP %d", label, method, url, resp.StatusCode)
			if resp.StatusCode >= 400 {
				return fmt.Errorf("%s: %s answered HTTP %d", label, url, resp.StatusCode)
			}
			_ = snippet
		case "send_alert":
			subject := renderPlaceholders(st.Subject, vars)
			if subject == "" {
				subject = "Workflow: " + vars["workflow"]
			}
			msg := renderPlaceholders(st.Message, vars)
			cfg, _ := s.loadNotificationConfig()
			s.dispatchNotification(cfg, "workflow.alert", subject, msg+notificationTrailer())
			logf("%s: sent alert %q", label, subject)
		case "service_action":
			name := renderPlaceholders(st.Name, vars)
			var cmdName string
			var args []string
			if st.Kind == "docker" {
				if !logContainerNameRe.MatchString(name) {
					return fmt.Errorf("%s: invalid container name", label)
				}
				cmdName, args = "docker", []string{st.Action, name}
			} else {
				unit := name
				if !strings.Contains(unit, ".") {
					unit += ".service"
				}
				cmdName, args = "systemctl", []string{st.Action, unit}
			}
			cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
			_, stderr, err := s.runner.Run(cctx, "", nil, cmdName, args...)
			cancel()
			if err != nil {
				return fmt.Errorf("%s: %s %s %s failed: %s", label, cmdName, st.Action, name, strings.TrimSpace(string(stderr)))
			}
			logf("%s: %s %s %s ok", label, cmdName, st.Action, name)
		case "run_backup":
			if st.What == "panel" {
				b, err := s.createPanelBackup(true)
				if err != nil {
					return fmt.Errorf("%s: panel backup failed: %v", label, err)
				}
				logf("%s: created panel backup %s", label, b.Filename)
			} else {
				sched, err := s.store.BackupSchedule()
				if err != nil {
					return fmt.Errorf("%s: load backup schedule: %v", label, err)
				}
				res, err := s.runBackupSet(ctx, sched, "workflow", nil)
				if err != nil {
					return fmt.Errorf("%s: backup failed: %v", label, err)
				}
				logf("%s: backup run %s — %d created, %d failed", label, res.Status, res.Created, res.Failed)
				if res.Failed > 0 {
					return fmt.Errorf("%s: %d backup(s) failed", label, res.Failed)
				}
			}
		case "if":
			left := vars[st.Key]
			right := renderPlaceholders(st.Equals, vars)
			branch := st.Else
			taken := "else"
			if left == right {
				branch = st.Steps
				taken = "then"
			}
			logf("%s: %s == %q → %s", label, st.Key, right, taken)
			parsed := make([]WorkflowStep, 0, len(branch))
			for _, raw := range branch {
				var sub WorkflowStep
				if err := json.Unmarshal(raw, &sub); err != nil {
					return fmt.Errorf("%s: invalid nested step: %v", label, err)
				}
				parsed = append(parsed, sub)
			}
			if err := s.execWorkflowSteps(ctx, parsed, vars, logf, depth+1); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s: unknown step type", label)
		}
	}
	return nil
}

// StartWorkflowLoop runs schedule-triggered workflows every 30 seconds.
func (s *Server) StartWorkflowLoop(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				wfs, err := s.store.ListWorkflows()
				if err != nil {
					continue
				}
				now := s.nowTime().Unix()
				for _, wf := range wfs {
					if !wf.Enabled || wf.TriggerType != "schedule" {
						continue
					}
					if !scheduleDue(wf.TriggerConfig, wf.LastRunAt, now) {
						continue
					}
					wf := wf
					go func() {
						cctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
						defer cancel()
						s.runWorkflow(cctx, wf, "schedule", map[string]string{"trigger": "schedule"})
					}()
				}
			}
		}
	}()
}

// ---------- Workflow handlers ----------

type workflowRequest struct {
	Name          string          `json:"name"`
	Enabled       *bool           `json:"enabled"`
	TriggerType   string          `json:"trigger_type"`
	TriggerConfig json.RawMessage `json:"trigger_config"`
	Steps         json.RawMessage `json:"steps"`
}

func validateWorkflowRequest(req workflowRequest) (store.Workflow, error) {
	w := store.Workflow{Name: strings.TrimSpace(req.Name), TriggerType: strings.ToLower(strings.TrimSpace(req.TriggerType)),
		TriggerConfig: "{}", Steps: "[]", Enabled: false}
	if w.Name == "" {
		return w, fmt.Errorf("name is required")
	}
	if len(w.Name) > 80 {
		return w, fmt.Errorf("name must be 80 characters or fewer")
	}
	if w.TriggerType == "" {
		w.TriggerType = "manual"
	}
	if !workflowTriggerTypes()[w.TriggerType] {
		return w, fmt.Errorf("unknown trigger type %q", w.TriggerType)
	}
	if len(req.TriggerConfig) > 0 && strings.TrimSpace(string(req.TriggerConfig)) != "" && string(req.TriggerConfig) != "null" {
		w.TriggerConfig = string(req.TriggerConfig)
	}
	if len(req.Steps) > 0 && strings.TrimSpace(string(req.Steps)) != "" && string(req.Steps) != "null" {
		w.Steps = string(req.Steps)
	}
	if w.TriggerType == "schedule" {
		var cfg struct {
			Interval string `json:"interval"`
			Hour     int    `json:"hour"`
			Minute   int    `json:"minute"`
			Weekday  int    `json:"weekday"`
		}
		if err := json.Unmarshal([]byte(w.TriggerConfig), &cfg); err != nil {
			return w, fmt.Errorf("trigger_config must be valid JSON")
		}
		switch cfg.Interval {
		case "hourly", "daily", "weekly":
		default:
			return w, fmt.Errorf("schedule interval must be hourly, daily or weekly")
		}
		if cfg.Hour < 0 || cfg.Hour > 23 || cfg.Minute < 0 || cfg.Minute > 59 || cfg.Weekday < 0 || cfg.Weekday > 6 {
			return w, fmt.Errorf("schedule time is out of range")
		}
	}
	if err := validWorkflowSteps(w.Steps, 0); err != nil {
		return w, err
	}
	if req.Enabled != nil {
		w.Enabled = *req.Enabled
	}
	return w, nil
}

func (s *Server) handleListWorkflows(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListWorkflows()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load workflows.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCreateWorkflow(w http.ResponseWriter, r *http.Request) {
	var req workflowRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	wf, err := validateWorkflowRequest(req)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if wf.TriggerType == "webhook" {
		wf.WebhookToken = newWebhookToken()
	}
	created, err := s.store.CreateWorkflow(wf)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not create the workflow.")
		return
	}
	s.audit(r, "workflow.create", created.Name, "success", created.TriggerType)
	writeJSON(w, http.StatusCreated, map[string]any{"workflow": created})
}

func (s *Server) handleUpdateWorkflow(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Workflow not found.")
		return
	}
	existing, err := s.store.WorkflowByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Workflow not found.")
		return
	}
	var req workflowRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	wf, err := validateWorkflowRequest(req)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	wf.ID = existing.ID
	wf.CreatedAt = existing.CreatedAt
	wf.WebhookToken = existing.WebhookToken
	if wf.TriggerType == "webhook" && wf.WebhookToken == "" {
		wf.WebhookToken = newWebhookToken()
	}
	if err := s.store.UpdateWorkflow(wf); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not save the workflow.")
		return
	}
	s.audit(r, "workflow.update", wf.Name, "success", wf.TriggerType)
	updated, _ := s.store.WorkflowByID(id)
	writeJSON(w, http.StatusOK, map[string]any{"workflow": updated})
}

func (s *Server) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Workflow not found.")
		return
	}
	wf, err := s.store.WorkflowByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Workflow not found.")
		return
	}
	if err := s.store.DeleteWorkflow(id); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not delete the workflow.")
		return
	}
	s.audit(r, "workflow.delete", wf.Name, "success", "")
	writeJSON(w, http.StatusOK, map[string]any{"message": "Workflow deleted."})
}

func (s *Server) handleRunWorkflow(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Workflow not found.")
		return
	}
	wf, err := s.store.WorkflowByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Workflow not found.")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	run := s.runWorkflow(ctx, wf, "manual", map[string]string{"trigger": "manual"})
	s.audit(r, "workflow.run", wf.Name, "success", run.Status)
	writeJSON(w, http.StatusOK, map[string]any{"run": run})
}

func (s *Server) handleListWorkflowRuns(w http.ResponseWriter, r *http.Request) {
	var id int64
	if v := r.PathValue("id"); v != "" {
		id, _ = strconv.ParseInt(v, 10, 64)
	}
	runs, err := s.store.ListWorkflowRuns(id, 50)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load workflow runs.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": runs})
}

func (s *Server) handleGetWorkflowRun(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Run not found.")
		return
	}
	run, err := s.store.WorkflowRunByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Run not found.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": run})
}

// handleWorkflowWebhook is the public trigger: POST /api/workflow-hooks/{token}.
func (s *Server) handleWorkflowWebhook(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	wf, err := s.store.WorkflowByToken(token)
	if err != nil {
		writeError(w, http.StatusNotFound, "Workflow not found.")
		return
	}
	vars := map[string]string{"trigger": "webhook"}
	var payload map[string]any
	if r.Body != nil {
		if b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20)); err == nil && len(b) > 0 {
			if json.Unmarshal(b, &payload) == nil {
				for k, v := range payload {
					switch t := v.(type) {
					case string:
						vars[k] = t
					case float64:
						vars[k] = strconv.FormatFloat(t, 'f', -1, 64)
					case bool:
						vars[k] = strconv.FormatBool(t)
					}
				}
				vars["payload"] = string(b)
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	run := s.runWorkflow(ctx, wf, "webhook", vars)
	writeJSON(w, http.StatusOK, map[string]any{"run": run})
}
