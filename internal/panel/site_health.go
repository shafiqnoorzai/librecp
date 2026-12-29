package panel

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/store"
)

const (
	siteHealthInterval = 60 * time.Second
	siteAlertCooldown  = 30 * time.Minute
)

// newSiteHealthClient builds the HTTP client used for website health checks.
// TLS verification is skipped so sites using Caddy's internal CA (or a
// self-signed certificate) still report Up; this client never carries secrets.
func newSiteHealthClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // health check only
			Proxy:             http.ProxyFromEnvironment,
			MaxIdleConns:      8,
			IdleConnTimeout:   30 * time.Second,
			DisableKeepAlives: true,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
}

// checkSiteHealth performs one GET request against a website and classifies
// 2xx/3xx responses as healthy.
func (s *Server) checkSiteHealth(ctx context.Context, site store.Site) store.SiteHealth {
	scheme := "https"
	if site.TLSMode == "off" {
		scheme = "http"
	}
	url := scheme + "://" + site.Domain + "/"
	res := store.SiteHealth{SiteID: site.ID, URL: url, CheckedAt: time.Now().Unix()}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, url, nil)
	if err != nil {
		res.Error = "invalid URL: " + err.Error()
		return res
	}
	req.Header.Set("User-Agent", "LibreCP-HealthCheck/1.0")
	start := time.Now()
	resp, err := s.siteHealth.Do(req)
	res.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		res.Error = truncateHealthError(err.Error())
		return res
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	res.StatusCode = resp.StatusCode
	if resp.StatusCode >= 200 && resp.StatusCode < 400 {
		res.OK = true
	} else {
		res.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return res
}

func truncateHealthError(msg string) string {
	msg = strings.TrimSpace(msg)
	if len(msg) > 200 {
		msg = msg[:200] + "…"
	}
	return msg
}

func lastOKText(ts int64) string {
	if ts <= 0 {
		return "never"
	}
	return time.Unix(ts, 0).UTC().Format("2006-01-02 15:04 UTC")
}

// runSiteHealthChecks probes every active website concurrently, saves the
// results and (when the site-down alert is enabled) sends down/recovery alerts.
func (s *Server) runSiteHealthChecks(ctx context.Context) []store.SiteHealth {
	sites, err := s.store.ListSites()
	if err != nil {
		return []store.SiteHealth{}
	}
	now := s.nowTime().Unix()
	prevMap := map[int64]store.SiteHealth{}
	if rows, err := s.store.ListSiteHealth(); err == nil {
		for _, h := range rows {
			prevMap[h.SiteID] = h
		}
	}
	results := make([]store.SiteHealth, len(sites))
	var wg sync.WaitGroup
	for i, site := range sites {
		if site.Status != "active" {
			continue
		}
		wg.Add(1)
		go func(i int, site store.Site) {
			defer wg.Done()
			results[i] = s.checkSiteHealth(ctx, site)
		}(i, site)
	}
	wg.Wait()

	cfg, _ := s.loadNotificationConfig()
	alertsOn := cfg.Enabled && cfg.EventSiteDown && len(s.notificationChannels(cfg)) > 0
	out := make([]store.SiteHealth, 0, len(sites))
	for i, site := range sites {
		h := results[i]
		if site.Status != "active" {
			if prev, ok := prevMap[site.ID]; ok {
				out = append(out, prev)
			}
			continue
		}
		prev := prevMap[site.ID]
		if h.CheckedAt == 0 {
			h.CheckedAt = now
		}
		if h.OK {
			h.LastOKAt = now
			h.ConsecutiveFailures = 0
		} else {
			h.LastOKAt = prev.LastOKAt
			h.ConsecutiveFailures = prev.ConsecutiveFailures + 1
		}
		_ = s.store.SaveSiteHealth(h)
		_ = s.store.AddSiteDaily(site.ID, h.OK, now)
		out = append(out, h)
		key := "site:" + strings.ToLower(site.Domain)
		st, _ := s.store.AlertState(key)
		if !h.OK && h.ConsecutiveFailures >= 2 {
			if st.Active && now-st.LastSentAt < int64(siteAlertCooldown/time.Second) {
				continue
			}
			if alertsOn {
				subject := "Website down: " + site.Domain
				body := fmt.Sprintf("HTTP health check for %s failed %d times in a row.\n\nURL: %s\nError: %s\nLast success: %s\nHost: %s",
					site.Domain, h.ConsecutiveFailures, h.URL, h.Error, lastOKText(h.LastOKAt), hostnameForAlert()) + notificationTrailer()
				s.dispatchNotification(cfg, "site.down", subject, body)
			}
			wasActive := st.Active
			st.Active = true
			st.LastSentAt = now
			st.Detail = h.Error
			st.UpdatedAt = now
			_ = s.store.SaveAlertState(st)
			if !wasActive {
				s.fireWorkflows(ctx, "site_down", map[string]string{"site": site.Domain, "url": h.URL, "error": h.Error})
			}
		} else if h.OK && st.Active {
			if alertsOn {
				subject := "Website recovered: " + site.Domain
				body := fmt.Sprintf("HTTP health check for %s is passing again (HTTP %d in %d ms).\n\nURL: %s\nHost: %s",
					site.Domain, h.StatusCode, h.LatencyMS, h.URL, hostnameForAlert()) + notificationTrailer()
				s.dispatchNotification(cfg, "site.down", subject, body)
			}
			st.Active = false
			st.LastSentAt = now
			st.Detail = fmt.Sprintf("HTTP %d", h.StatusCode)
			st.UpdatedAt = now
			_ = s.store.SaveAlertState(st)
			s.fireWorkflows(ctx, "site_up", map[string]string{"site": site.Domain, "url": h.URL})
		}
	}
	return out
}

// StartSiteHealthMonitor runs the periodic website HTTP health checks.
func (s *Server) StartSiteHealthMonitor(ctx context.Context) {
	go func() {
		s.runSiteHealthChecks(ctx)
		ticker := time.NewTicker(siteHealthInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.runSiteHealthChecks(ctx)
			}
		}
	}()
}

// handleCheckSitesHealth runs health checks immediately and returns the results.
func (s *Server) handleCheckSitesHealth(w http.ResponseWriter, r *http.Request) {
	items := s.runSiteHealthChecks(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "checked_at": s.nowTime().Unix()})
}
