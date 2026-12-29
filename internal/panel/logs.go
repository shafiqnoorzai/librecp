package panel

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/system"
)

type logSource struct {
	ID        string
	Label     string
	Group     string
	Kind      string // journal, file, docker
	Units     []string
	File      string
	Container string
}

func (s *Server) logSources(ctx context.Context) []logSource {
	srcs := []logSource{
		{ID: "librecp", Label: "LibreCP panel (journal)", Group: "Panel", Kind: "journal", Units: []string{"librecp"}},
		{ID: "caddy", Label: "Caddy web server (journal)", Group: "Web", Kind: "journal", Units: []string{"caddy"}},
		{ID: "php-fpm", Label: "PHP-FPM error log", Group: "Web", Kind: "file", File: "/var/log/php8.4-fpm.log"},
		{ID: "php-slow", Label: "PHP-FPM slow requests", Group: "Web", Kind: "file", File: "/var/log/php8.4-fpm-slow.log"},
		{ID: "auth", Label: "SSH & fail2ban (journal)", Group: "System", Kind: "journal", Units: []string{"ssh", "fail2ban"}},
	}
	if strings.TrimSpace(s.cfg.MailContainer) != "" {
		srcs = append(srcs, logSource{ID: "mail", Label: "Mail server (" + s.cfg.MailContainer + ")", Group: "Mail", Kind: "docker", Container: s.cfg.MailContainer})
	}
	// List Docker containers via the configured docker CLI.
	if s.runner != nil {
		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		out, _, err := s.runner.Run(cctx, "", nil, "docker", "ps", "--format", "{{.Names}}")
		cancel()
		if err == nil {
			names := []string{}
			for _, line := range strings.Split(string(out), "\n") {
				name := strings.TrimSpace(line)
				if name != "" && logContainerNameRe.MatchString(name) {
					names = append(names, name)
				}
			}
			sort.Strings(names)
			for _, name := range names {
				srcs = append(srcs, logSource{ID: "docker:" + name, Label: "Container: " + name, Group: "Docker", Kind: "docker", Container: name})
			}
		}
	}
	return srcs
}

var logContainerNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

func tailLogFile(path string, maxLines int) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	const maxBytes = 1 << 20
	start := int64(0)
	if fi.Size() > maxBytes {
		start = fi.Size() - maxBytes
	}
	if _, err := f.Seek(start, 0); err != nil {
		return "", err
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 256*1024)
	lines := []string{}
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n"), nil
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	source := strings.TrimSpace(r.URL.Query().Get("source"))
	if source == "" {
		source = "librecp"
	}
	lines, err := strconv.Atoi(r.URL.Query().Get("lines"))
	if err != nil || lines <= 0 {
		lines = 200
	}
	if lines < 20 {
		lines = 20
	}
	if lines > 1000 {
		lines = 1000
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	srcs := s.logSources(ctx)
	var chosen *logSource
	sourcesJSON := make([]map[string]string, 0, len(srcs))
	for i := range srcs {
		sourcesJSON = append(sourcesJSON, map[string]string{"id": srcs[i].ID, "label": srcs[i].Label, "group": srcs[i].Group})
		if srcs[i].ID == source {
			chosen = &srcs[i]
		}
	}
	if chosen == nil {
		s.fail(w, http.StatusBadRequest, "Unknown log source. Refresh the page and pick one of the available sources.")
		return
	}
	var content string
	switch chosen.Kind {
	case "journal":
		if _, err := s.runner.LookPath("journalctl"); err != nil {
			s.fail(w, http.StatusBadGateway, "journalctl is not available on this server.")
			return
		}
		args := []string{"-n", strconv.Itoa(lines), "--no-pager", "-o", "short-iso"}
		for _, u := range chosen.Units {
			args = append(args, "-u", u)
		}
		out, stderr, err := s.runner.Run(ctx, "", nil, "journalctl", args...)
		if err != nil && len(out) == 0 {
			s.fail(w, http.StatusBadGateway, "Could not read journal: "+system.CommandError("journalctl", stderr, err))
			return
		}
		content = string(out)
	case "file":
		text, err := tailLogFile(chosen.File, lines)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				content = "(log file not found at " + chosen.File + ")"
			} else {
				s.fail(w, http.StatusInternalServerError, "Could not read log file: "+err.Error())
				return
			}
		} else {
			content = text
		}
	case "docker":
		if lines > 2000 {
			lines = 2000
		}
		text, err := s.docker.Logs(ctx, chosen.Container, lines)
		if err != nil {
			s.fail(w, http.StatusBadGateway, err.Error())
			return
		}
		content = text
	default:
		s.fail(w, http.StatusBadRequest, "Unsupported log source.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"source": source, "lines": content, "sources": sourcesJSON, "generated_at": time.Now().Unix(),
	})
}
