package panel

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/store"
)

const (
	logArchiveSettingEnabled = "log_archive_enabled"
	logArchiveSettingMaskIP  = "log_archive_mask_ip"
	logArchiveRetention      = 30 * 24 * time.Hour
	logArchiveMaxPerSource   = 400
)

var (
	logLevelErrorRe = regexp.MustCompile(`(?i)(\b(error|fatal|panic|crit|critical|emerg|exception|traceback)\b|"level"\s*:\s*"(error|fatal|panic)"|level=(error|fatal|panic)|\[error\]|<error>)`)
	logLevelWarnRe  = regexp.MustCompile(`(?i)(\bwarn(ing)?\b|"level"\s*:\s*"warn(ing)?"|level=warn(ing)?|\[warn(ing)?\])`)
	logSecretRe     = regexp.MustCompile(`(?i)(password|passwd|pass|secret|token|api[_-]?key|authorization|access[_-]?key|private[_-]?key)(\s*[:=]\s*|\s+)("[^"]*"|'[^']*'|[^\s,;"']+)`)
	logBearerRe     = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/-]+=*`)
	logIPRe         = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
)

func (s *Server) logArchiveEnabled() bool {
	v, _ := s.store.GetSetting(logArchiveSettingEnabled)
	if strings.TrimSpace(v) == "" {
		return true
	}
	return v == "1" || strings.EqualFold(v, "true")
}

func (s *Server) logArchiveMaskMode() string {
	v, _ := s.store.GetSetting(logArchiveSettingMaskIP)
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "partial", "hash":
		return strings.ToLower(strings.TrimSpace(v))
	}
	return "off"
}

// maskLogLine removes secrets and (optionally) masks IP addresses.
func maskLogLine(line, ipMode string) string {
	line = logBearerRe.ReplaceAllString(line, "${1}[redacted]")
	line = logSecretRe.ReplaceAllStringFunc(line, func(m string) string {
		loc := logSecretRe.FindStringSubmatchIndex(m)
		if len(loc) < 6 {
			return m
		}
		// Keep the key name and separator, replace the value.
		return m[:loc[4]] + "[redacted]"
	})
	switch ipMode {
	case "partial":
		line = logIPRe.ReplaceAllStringFunc(line, func(ip string) string {
			parts := strings.Split(ip, ".")
			if len(parts) == 4 {
				return parts[0] + "." + parts[1] + "." + parts[2] + ".x"
			}
			return ip
		})
	case "hash":
		line = logIPRe.ReplaceAllStringFunc(line, func(ip string) string {
			sum := sha1.Sum([]byte(ip))
			return "ip-" + hex.EncodeToString(sum[:])[:8]
		})
	}
	return line
}

func logLevelOf(line string) string {
	if logLevelErrorRe.MatchString(line) {
		return "error"
	}
	if logLevelWarnRe.MatchString(line) {
		return "warn"
	}
	return "info"
}

var journalShortISORe = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}[+-]\d{4})\s+(.*)$`)
var dockerTSRe = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z)\s?(.*)$`)

// parseJournalLine splits a `journalctl -o short-iso` line into time and message.
func parseJournalLine(line string, fallback int64) (int64, string) {
	if m := journalShortISORe.FindStringSubmatch(line); m != nil {
		if t, err := time.Parse("2006-01-02T15:04:05-0700", m[1]); err == nil {
			return t.Unix(), m[2]
		}
	}
	return fallback, line
}

// parseDockerLine splits a `docker logs -t` line into time and message.
func parseDockerLine(line string, fallback int64) (int64, string) {
	if m := dockerTSRe.FindStringSubmatch(line); m != nil {
		if t, err := time.Parse(time.RFC3339Nano, m[1]); err == nil {
			return t.Unix(), m[2]
		}
	}
	return fallback, line
}

// collectLogsOnce pulls new journal and Docker log lines into the archive.
// It returns the number of lines stored.
func (s *Server) collectLogsOnce(ctx context.Context) int {
	if !s.logArchiveEnabled() {
		return 0
	}
	ipMode := s.logArchiveMaskMode()
	now := s.nowTime().Unix()
	sources := s.logSources(ctx)
	stored := 0
	for _, src := range sources {
		if src.Kind != "journal" && src.Kind != "docker" {
			continue
		}
		cursor, _ := s.store.LogCursor(src.ID)
		since := cursor + 1
		if cursor == 0 {
			since = now - 3600 // first collection: last hour only
		}
		var text string
		switch src.Kind {
		case "journal":
			if _, err := s.runner.LookPath("journalctl"); err != nil {
				continue
			}
			args := []string{"--since", "@" + strconv.FormatInt(since, 10), "--no-pager", "-o", "short-iso", "-n", strconv.Itoa(logArchiveMaxPerSource)}
			for _, u := range src.Units {
				args = append(args, "-u", u)
			}
			cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			out, _, err := s.runner.Run(cctx, "", nil, "journalctl", args...)
			cancel()
			if err != nil && len(out) == 0 {
				continue
			}
			text = string(out)
		case "docker":
			if !logContainerNameRe.MatchString(src.Container) {
				continue
			}
			cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			out, _, err := s.runner.Run(cctx, "", nil, "docker", "logs", "--since", strconv.FormatInt(since, 10), "-t", "--tail", strconv.Itoa(logArchiveMaxPerSource), src.Container)
			cancel()
			if err != nil && len(out) == 0 {
				continue
			}
			text = string(out)
		}
		entries := []store.LogEntry{}
		maxTS := cursor
		for _, raw := range strings.Split(text, "\n") {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				continue
			}
			var ts int64
			var msg string
			if src.Kind == "journal" {
				ts, msg = parseJournalLine(raw, now)
			} else {
				ts, msg = parseDockerLine(raw, now)
			}
			if ts <= cursor {
				continue
			}
			msg = maskLogLine(msg, ipMode)
			if len(msg) > 4000 {
				msg = msg[:4000] + "…"
			}
			entries = append(entries, store.LogEntry{Source: src.ID, Level: logLevelOf(msg), Message: msg, Ts: ts})
			if ts > maxTS {
				maxTS = ts
			}
		}
		if len(entries) == 0 {
			continue
		}
		if err := s.store.InsertLogEntries(entries); err != nil {
			log.Printf("log archive: insert %s: %v", src.ID, err)
			continue
		}
		_ = s.store.SetLogCursor(src.ID, maxTS)
		stored += len(entries)
	}
	if now%600 < 30 {
		_ = s.store.PruneLogEntries(now - int64(logArchiveRetention/time.Second))
	}
	return stored
}

// StartLogCollector archives journal and Docker logs every 30 seconds.
func (s *Server) StartLogCollector(ctx context.Context) {
	go func() {
		s.collectLogsOnce(ctx)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.collectLogsOnce(ctx)
			}
		}
	}()
}

// ---------- Log archive handlers ----------

func parseLogQuery(r *http.Request) store.LogQuery {
	q := r.URL.Query()
	out := store.LogQuery{
		Query:  q.Get("q"),
		Level:  q.Get("level"),
		Source: q.Get("source"),
	}
	if v, err := strconv.ParseInt(q.Get("since"), 10, 64); err == nil {
		out.Since = v
	}
	if v, err := strconv.ParseInt(q.Get("until"), 10, 64); err == nil {
		out.Until = v
	}
	if v, err := strconv.Atoi(q.Get("limit")); err == nil {
		out.Limit = v
	}
	if v, err := strconv.Atoi(q.Get("offset")); err == nil && v > 0 {
		out.Offset = v
	}
	// Friendly ranges: 1h, 6h, 24h, 7d, 30d
	switch q.Get("range") {
	case "1h":
		out.Since = time.Now().Add(-time.Hour).Unix()
	case "6h":
		out.Since = time.Now().Add(-6 * time.Hour).Unix()
	case "24h":
		out.Since = time.Now().Add(-24 * time.Hour).Unix()
	case "7d":
		out.Since = time.Now().AddDate(0, 0, -7).Unix()
	case "30d":
		out.Since = time.Now().AddDate(0, 0, -30).Unix()
	}
	return out
}

func (s *Server) handleLogArchive(w http.ResponseWriter, r *http.Request) {
	q := parseLogQuery(r)
	items, total, err := s.store.QueryLogEntries(q)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not search the log archive.")
		return
	}
	sources, _ := s.store.LogArchiveSources()
	info, warn, errs, _ := s.store.LogArchiveStats(time.Now().Add(-24 * time.Hour).Unix())
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "total": total, "sources": sources,
		"stats":    map[string]int{"info": info, "warn": warn, "error": errs},
		"settings": map[string]any{"enabled": s.logArchiveEnabled(), "mask_ip": s.logArchiveMaskMode()},
	})
}

func (s *Server) handleLogArchiveCollect(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	n := s.collectLogsOnce(ctx)
	writeJSON(w, http.StatusOK, map[string]any{"collected": n})
}

func (s *Server) handleLogArchiveSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		var req struct {
			Enabled bool   `json:"enabled"`
			MaskIP  string `json:"mask_ip"`
		}
		if err := decodeJSON(r, &req); err != nil {
			s.fail(w, http.StatusBadRequest, err.Error())
			return
		}
		mask := strings.ToLower(strings.TrimSpace(req.MaskIP))
		if mask != "off" && mask != "partial" && mask != "hash" {
			s.fail(w, http.StatusBadRequest, "mask_ip must be off, partial or hash")
			return
		}
		enabled := "0"
		if req.Enabled {
			enabled = "1"
		}
		_ = s.store.SetSetting(logArchiveSettingEnabled, enabled)
		_ = s.store.SetSetting(logArchiveSettingMaskIP, mask)
		s.audit(r, "logs.settings", "log archive", "success", fmt.Sprintf("enabled=%s mask_ip=%s", enabled, mask))
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": s.logArchiveEnabled(), "mask_ip": s.logArchiveMaskMode()})
}

func (s *Server) handleLogArchiveDelete(w http.ResponseWriter, r *http.Request) {
	q := parseLogQuery(r)
	if q.Since == 0 && q.Until == 0 && strings.TrimSpace(q.Query) == "" && (q.Source == "" || q.Source == "all") && (q.Level == "" || q.Level == "all") {
		s.fail(w, http.StatusBadRequest, "Narrow the deletion with a time range, source, level or search first.")
		return
	}
	deleted, err := s.store.DeleteLogEntries(q)
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not delete archived log lines.")
		return
	}
	s.audit(r, "logs.delete", "log archive", "success", fmt.Sprintf("%d lines (source=%s level=%s)", deleted, q.Source, q.Level))
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}
