package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/integrations"
	"github.com/shafiqnoorzai/librecp/internal/store"
)

const (
	notificationSettingKey = "notifications"
	alertCooldown          = 6 * time.Hour
	serviceAlertCooldown   = 30 * time.Minute
	recoveryHysteresis     = 5.0
)

// NotificationConfig is persisted as JSON in the settings table. Secret fields
// are included in storage but omitted from API responses.
type NotificationConfig struct {
	Enabled           bool    `json:"enabled"`
	EmailEnabled      bool    `json:"email_enabled"`
	SMTPHost          string  `json:"smtp_host"`
	SMTPPort          int     `json:"smtp_port"`
	SMTPSecurity      string  `json:"smtp_security"`
	SMTPUsername      string  `json:"smtp_username"`
	SMTPPassword      string  `json:"smtp_password,omitempty"`
	SMTPFrom          string  `json:"smtp_from"`
	SMTPTo            string  `json:"smtp_to"`
	TelegramEnabled   bool    `json:"telegram_enabled"`
	TelegramToken     string  `json:"telegram_token,omitempty"`
	TelegramChatID    string  `json:"telegram_chat_id"`
	SlackEnabled      bool    `json:"slack_enabled"`
	SlackWebhookURL   string  `json:"slack_webhook_url,omitempty"`
	DiscordEnabled    bool    `json:"discord_enabled"`
	DiscordWebhookURL string  `json:"discord_webhook_url,omitempty"`
	WebhookEnabled    bool    `json:"webhook_enabled"`
	WebhookURL        string  `json:"webhook_url,omitempty"`
	WebhookSecret     string  `json:"webhook_secret,omitempty"`
	EventServiceDown  bool    `json:"event_service_down"`
	EventDiskHigh     bool    `json:"event_disk_high"`
	EventMemoryHigh   bool    `json:"event_memory_high"`
	EventBackupFail   bool    `json:"event_backup_failed"`
	EventAdminLogin   bool    `json:"event_admin_login"`
	EventPanelEvents  bool    `json:"event_panel_events"`
	EventCertExpiring bool    `json:"event_cert_expiring"`
	EventSiteDown     bool    `json:"event_site_down"`
	EventMonitorDown  bool    `json:"event_monitor_down"`
	DiskThreshold     float64 `json:"disk_threshold"`
	MemoryThreshold   float64 `json:"memory_threshold"`
	CertExpiryDays    int     `json:"cert_expiry_days"`
}

func defaultNotificationConfig() NotificationConfig {
	return NotificationConfig{
		Enabled: false, SMTPPort: 587, SMTPSecurity: "starttls",
		EventServiceDown: true, EventDiskHigh: true, EventMemoryHigh: true, EventBackupFail: true, EventAdminLogin: true,
		EventCertExpiring: true, EventSiteDown: true, EventMonitorDown: true,
		DiskThreshold: 85, MemoryThreshold: 85, CertExpiryDays: 14,
	}
}

func (s *Server) loadNotificationConfig() (NotificationConfig, error) {
	cfg := defaultNotificationConfig()
	raw, err := s.store.GetSetting(notificationSettingKey)
	if err != nil {
		return cfg, err
	}
	if strings.TrimSpace(raw) == "" {
		return cfg, nil
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return defaultNotificationConfig(), err
	}
	if cfg.DiskThreshold == 0 {
		cfg.DiskThreshold = 85
	}
	if cfg.MemoryThreshold == 0 {
		cfg.MemoryThreshold = 85
	}
	if cfg.CertExpiryDays == 0 {
		cfg.CertExpiryDays = 14
	}
	return cfg, nil
}

func (s *Server) saveNotificationConfig(cfg NotificationConfig) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.store.SetSetting(notificationSettingKey, string(raw))
}

func sanitizedNotificationConfig(cfg NotificationConfig) NotificationConfig {
	out := cfg
	out.SMTPPassword = ""
	out.TelegramToken = ""
	out.SlackWebhookURL = ""
	out.DiscordWebhookURL = ""
	out.WebhookURL = ""
	out.WebhookSecret = ""
	return out
}

func parseRecipients(list string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == ' ' }) {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func validateNotificationConfig(cfg NotificationConfig) error {
	if cfg.SMTPPort < 0 || cfg.SMTPPort > 65535 {
		return fmt.Errorf("SMTP port must be between 1 and 65535")
	}
	sec := strings.ToLower(strings.TrimSpace(cfg.SMTPSecurity))
	if sec == "" {
		sec = "starttls"
	}
	if sec != "starttls" && sec != "tls" && sec != "none" {
		return fmt.Errorf("SMTP security must be starttls, tls or none")
	}
	if cfg.DiskThreshold < 50 || cfg.DiskThreshold > 99 {
		return fmt.Errorf("disk alert threshold must be between 50 and 99")
	}
	if cfg.MemoryThreshold < 50 || cfg.MemoryThreshold > 99 {
		return fmt.Errorf("memory alert threshold must be between 50 and 99")
	}
	if cfg.Enabled && !cfg.EmailEnabled && !cfg.TelegramEnabled && !cfg.SlackEnabled && !cfg.DiscordEnabled && !cfg.WebhookEnabled {
		return fmt.Errorf("enable at least one notification channel before turning alerts on")
	}
	if cfg.SlackEnabled {
		if err := integrations.ValidateWebhookURL(cfg.SlackWebhookURL); err != nil {
			return fmt.Errorf("Slack webhook URL is invalid: %w", err)
		}
	}
	if cfg.DiscordEnabled {
		if err := integrations.ValidateWebhookURL(cfg.DiscordWebhookURL); err != nil {
			return fmt.Errorf("Discord webhook URL is invalid: %w", err)
		}
	}
	if cfg.WebhookEnabled {
		if err := integrations.ValidateWebhookURL(cfg.WebhookURL); err != nil {
			return fmt.Errorf("generic webhook URL is invalid: %w", err)
		}
	}
	if cfg.EmailEnabled {
		if strings.TrimSpace(cfg.SMTPHost) == "" || cfg.SMTPPort <= 0 {
			return fmt.Errorf("SMTP host and port are required for email alerts")
		}
		if strings.TrimSpace(cfg.SMTPFrom) == "" || len(parseRecipients(cfg.SMTPTo)) == 0 {
			return fmt.Errorf("email From and To addresses are required for email alerts")
		}
	}
	if cfg.TelegramEnabled {
		if strings.TrimSpace(cfg.TelegramToken) == "" || strings.TrimSpace(cfg.TelegramChatID) == "" {
			return fmt.Errorf("Telegram bot token and chat ID are required for Telegram alerts")
		}
	}
	return nil
}

type notificationView struct {
	NotificationConfig
	SMTPPasswordSet   bool `json:"smtp_password_set"`
	TelegramTokenSet  bool `json:"telegram_token_set"`
	SlackWebhookSet   bool `json:"slack_webhook_set"`
	DiscordWebhookSet bool `json:"discord_webhook_set"`
	WebhookURLSet     bool `json:"webhook_url_set"`
	WebhookSecretSet  bool `json:"webhook_secret_set"`
}

func notificationViewOf(cfg NotificationConfig) notificationView {
	return notificationView{
		NotificationConfig: sanitizedNotificationConfig(cfg),
		SMTPPasswordSet:    cfg.SMTPPassword != "", TelegramTokenSet: cfg.TelegramToken != "",
		SlackWebhookSet: cfg.SlackWebhookURL != "", DiscordWebhookSet: cfg.DiscordWebhookURL != "",
		WebhookURLSet: cfg.WebhookURL != "", WebhookSecretSet: cfg.WebhookSecret != "",
	}
}

func (s *Server) handleGetNotifications(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.loadNotificationConfig()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load notification settings.")
		return
	}
	logs, _ := s.store.ListNotificationLogs(60)
	writeJSON(w, http.StatusOK, map[string]any{
		"config": notificationViewOf(cfg),
		"logs":   logs,
	})
}

func (s *Server) handleUpdateNotifications(w http.ResponseWriter, r *http.Request) {
	var in NotificationConfig
	if err := decodeJSON(r, &in); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	existing, _ := s.loadNotificationConfig()
	cfg := in
	cfg.SMTPHost = strings.TrimSpace(cfg.SMTPHost)
	cfg.SMTPUsername = strings.TrimSpace(cfg.SMTPUsername)
	cfg.SMTPFrom = strings.TrimSpace(cfg.SMTPFrom)
	cfg.SMTPTo = strings.TrimSpace(cfg.SMTPTo)
	cfg.TelegramChatID = strings.TrimSpace(cfg.TelegramChatID)
	cfg.SMTPSecurity = strings.ToLower(strings.TrimSpace(cfg.SMTPSecurity))
	if cfg.SMTPSecurity == "" {
		cfg.SMTPSecurity = "starttls"
	}
	if cfg.SMTPPort == 0 {
		cfg.SMTPPort = 587
	}
	cfg.WebhookURL = strings.TrimSpace(cfg.WebhookURL)
	cfg.SlackWebhookURL = strings.TrimSpace(cfg.SlackWebhookURL)
	cfg.DiscordWebhookURL = strings.TrimSpace(cfg.DiscordWebhookURL)
	if cfg.SMTPPassword == "" {
		cfg.SMTPPassword = existing.SMTPPassword
	}
	if cfg.TelegramToken == "" {
		cfg.TelegramToken = existing.TelegramToken
	}
	if cfg.SlackWebhookURL == "" {
		cfg.SlackWebhookURL = existing.SlackWebhookURL
	}
	if cfg.DiscordWebhookURL == "" {
		cfg.DiscordWebhookURL = existing.DiscordWebhookURL
	}
	if cfg.WebhookURL == "" {
		cfg.WebhookURL = existing.WebhookURL
	}
	if cfg.WebhookSecret == "" {
		cfg.WebhookSecret = existing.WebhookSecret
	}
	if cfg.DiskThreshold == 0 {
		cfg.DiskThreshold = 85
	}
	if cfg.MemoryThreshold == 0 {
		cfg.MemoryThreshold = 85
	}
	if cfg.CertExpiryDays == 0 {
		cfg.CertExpiryDays = 14
	}
	if cfg.CertExpiryDays < 1 || cfg.CertExpiryDays > 90 {
		s.fail(w, http.StatusBadRequest, "Certificate expiry threshold must be between 1 and 90 days.")
		return
	}
	if err := validateNotificationConfig(cfg); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.saveNotificationConfig(cfg); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not save notification settings.")
		return
	}
	state := "disabled"
	if cfg.Enabled {
		var channels []string
		if cfg.EmailEnabled {
			channels = append(channels, "email")
		}
		if cfg.TelegramEnabled {
			channels = append(channels, "telegram")
		}
		if cfg.SlackEnabled {
			channels = append(channels, "slack")
		}
		if cfg.DiscordEnabled {
			channels = append(channels, "discord")
		}
		if cfg.WebhookEnabled {
			channels = append(channels, "webhook")
		}
		state = "enabled via " + strings.Join(channels, " + ")
	}
	s.audit(r, "notifications.update", "alert settings", "success", state)
	logs, _ := s.store.ListNotificationLogs(60)
	writeJSON(w, http.StatusOK, map[string]any{
		"config": notificationViewOf(cfg),
		"logs":   logs,
	})
}

func (s *Server) sendNotification(cfg NotificationConfig, channel, event, subject, body string) error {
	var err error
	switch channel {
	case "email":
		err = s.notifySMTP(integrations.SMTPConfig{
			Host: cfg.SMTPHost, Port: cfg.SMTPPort, Security: cfg.SMTPSecurity,
			Username: cfg.SMTPUsername, Password: cfg.SMTPPassword, From: cfg.SMTPFrom, To: parseRecipients(cfg.SMTPTo),
		}, subject, body)
	case "telegram":
		err = s.notifyTelegram(s.telegramAPIURL, cfg.TelegramToken, cfg.TelegramChatID, subject+"\n\n"+body, s.notifyHTTP)
	case "slack":
		err = integrations.SendSlackWebhook(context.Background(), s.notifyHTTP, cfg.SlackWebhookURL, formatWebhookText(subject, body))
	case "discord":
		err = integrations.SendDiscordWebhook(context.Background(), s.notifyHTTP, cfg.DiscordWebhookURL, formatWebhookText(subject, body))
	case "webhook":
		host, _ := os.Hostname()
		payload := map[string]any{
			"source": "librecp", "event": event, "subject": subject, "message": body,
			"host": host, "timestamp": time.Now().UTC().Format(time.RFC3339),
		}
		err = integrations.SendGenericWebhook(context.Background(), s.notifyHTTP, cfg.WebhookURL, cfg.WebhookSecret, event, payload)
	default:
		err = fmt.Errorf("unknown notification channel %q", channel)
	}
	entry := store.NotificationLog{Event: event, Channel: channel, Subject: subject, Status: "sent"}
	if err != nil {
		entry.Status = "failed"
		entry.Error = err.Error()
	}
	if lerr := s.store.AddNotificationLog(entry); lerr != nil {
		log.Printf("notification log: %v", lerr)
	}
	return err
}

func formatWebhookText(subject, body string) string {
	return "*" + subject + "*\n" + body
}

func (s *Server) notificationChannels(cfg NotificationConfig) []string {
	if !cfg.Enabled {
		return nil
	}
	var out []string
	if cfg.EmailEnabled && strings.TrimSpace(cfg.SMTPHost) != "" && len(parseRecipients(cfg.SMTPTo)) > 0 {
		out = append(out, "email")
	}
	if cfg.TelegramEnabled && strings.TrimSpace(cfg.TelegramToken) != "" && strings.TrimSpace(cfg.TelegramChatID) != "" {
		out = append(out, "telegram")
	}
	if cfg.SlackEnabled && strings.TrimSpace(cfg.SlackWebhookURL) != "" {
		out = append(out, "slack")
	}
	if cfg.DiscordEnabled && strings.TrimSpace(cfg.DiscordWebhookURL) != "" {
		out = append(out, "discord")
	}
	if cfg.WebhookEnabled && strings.TrimSpace(cfg.WebhookURL) != "" {
		out = append(out, "webhook")
	}
	return out
}

func (s *Server) dispatchNotification(cfg NotificationConfig, event, subject, body string) {
	channels := s.notificationChannels(cfg)
	if len(channels) == 0 {
		return
	}
	for _, ch := range channels {
		if err := s.sendNotification(cfg, ch, event, subject, body); err != nil {
			log.Printf("notification %s/%s failed: %v", event, ch, err)
		}
	}
}

func (s *Server) dispatchNotificationAsync(cfg NotificationConfig, event, subject, body string) {
	if len(s.notificationChannels(cfg)) == 0 {
		return
	}
	go s.dispatchNotification(cfg, event, subject, body)
}

func eventEnabled(cfg NotificationConfig, event string) bool {
	switch event {
	case "service.down":
		return cfg.EventServiceDown
	case "disk.high":
		return cfg.EventDiskHigh
	case "memory.high":
		return cfg.EventMemoryHigh
	case "backup.failed":
		return cfg.EventBackupFail
	case "admin.login":
		return cfg.EventAdminLogin
	case "panel.event":
		return cfg.EventPanelEvents
	case "cert.expiring":
		return cfg.EventCertExpiring
	case "site.down":
		return cfg.EventSiteDown
	case "monitor.down":
		return cfg.EventMonitorDown
	}
	return false
}

func (s *Server) notifyEvent(event, subject, body string) {
	cfg, err := s.loadNotificationConfig()
	if err != nil || !cfg.Enabled || !eventEnabled(cfg, event) {
		return
	}
	if len(s.notificationChannels(cfg)) == 0 {
		return
	}
	s.dispatchNotificationAsync(cfg, event, subject, body)
}

func notificationTrailer() string {
	host, _ := os.Hostname()
	return fmt.Sprintf("\n\nSent by LibreCP on %s at %s", host, time.Now().Format("2006-01-02 15:04:05 MST"))
}

func (s *Server) notifyAdminLogin(r *http.Request, user store.User, method string) {
	subject := fmt.Sprintf("New admin login: %s", user.Username)
	body := fmt.Sprintf("A new administrator sign-in was recorded.\n\nUser: %s\nMethod: %s\nIP address: %s\nUser agent: %s\nTime: %s",
		user.Username, method, clientIP(r), r.UserAgent(), time.Now().Format("2006-01-02 15:04:05 MST")) + notificationTrailer()
	s.notifyEvent("admin.login", subject, body)
}

func (s *Server) notifyBackupFailure(trigger string, res BackupRunResult) {
	if res.Failed == 0 {
		return
	}
	subject := fmt.Sprintf("Backup failures: %d failed", res.Failed)
	lines := []string{fmt.Sprintf("A %s backup run finished with %d failure(s) and %d success(es).", trigger, res.Failed, res.Created)}
	for i, e := range res.Errors {
		if i >= 6 {
			lines = append(lines, fmt.Sprintf("…and %d more", len(res.Errors)-i))
			break
		}
		lines = append(lines, "• "+e)
	}
	body := strings.Join(lines, "\n") + notificationTrailer()
	s.notifyEvent("backup.failed", subject, body)
}

func (s *Server) handleTestNotification(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Channel string `json:"channel"`
	}
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, err := s.loadNotificationConfig()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load notification settings.")
		return
	}
	channel := strings.ToLower(strings.TrimSpace(req.Channel))
	if channel != "email" && channel != "telegram" && channel != "slack" && channel != "discord" && channel != "webhook" {
		s.fail(w, http.StatusBadRequest, "Choose email, telegram, slack, discord or webhook.")
		return
	}
	if channel == "email" && (strings.TrimSpace(cfg.SMTPHost) == "" || len(parseRecipients(cfg.SMTPTo)) == 0) {
		s.fail(w, http.StatusBadRequest, "Save SMTP host, From and To before sending a test email.")
		return
	}
	if channel == "telegram" && (cfg.TelegramToken == "" || cfg.TelegramChatID == "") {
		s.fail(w, http.StatusBadRequest, "Save the Telegram bot token and chat ID before sending a test message.")
		return
	}
	if channel == "slack" && strings.TrimSpace(cfg.SlackWebhookURL) == "" {
		s.fail(w, http.StatusBadRequest, "Save a Slack webhook URL before sending a test message.")
		return
	}
	if channel == "discord" && strings.TrimSpace(cfg.DiscordWebhookURL) == "" {
		s.fail(w, http.StatusBadRequest, "Save a Discord webhook URL before sending a test message.")
		return
	}
	if channel == "webhook" && strings.TrimSpace(cfg.WebhookURL) == "" {
		s.fail(w, http.StatusBadRequest, "Save a generic webhook URL before sending a test message.")
		return
	}
	subject := "LibreCP test notification"
	body := fmt.Sprintf("This is a test alert from LibreCP.\n\nChannel: %s\nEvent: test\nTime: %s", channel, time.Now().Format("2006-01-02 15:04:05 MST")) + notificationTrailer()
	if err := s.sendNotification(cfg, channel, "test", subject, body); err != nil {
		s.audit(r, "notifications.test", channel, "failed", err.Error())
		s.fail(w, http.StatusBadGateway, fmt.Sprintf("Test %s failed: %v", channel, err))
		return
	}
	s.audit(r, "notifications.test", channel, "success", "Test notification sent")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": fmt.Sprintf("Test %s notification sent.", channel)})
}

// ---------- Alert monitor ----------

func alertEventKey(metric string) string {
	if metric == "disk" {
		return "disk.high"
	}
	return "memory.high"
}

func (s *Server) checkThresholdAlert(cfg NotificationConfig, metric, label string, value, threshold float64, now time.Time) {
	state, _ := s.store.AlertState(metric)
	event := alertEventKey(metric)
	nowUnix := now.Unix()
	if value >= threshold {
		repeatAfter := int64(alertCooldown / time.Second)
		if state.Active && nowUnix-state.LastSentAt < repeatAfter {
			return
		}
		subject := fmt.Sprintf("%s: %.1f%%", label, value)
		body := fmt.Sprintf("%s usage is %.1f%%, at or above the %.0f%% threshold.\n\nHost: %s", label, value, threshold, hostnameForAlert()) + notificationTrailer()
		s.dispatchNotification(cfg, event, subject, body)
		state.Active = true
		state.LastSentAt = nowUnix
		state.Detail = fmt.Sprintf("%.1f%%", value)
		state.UpdatedAt = nowUnix
		_ = s.store.SaveAlertState(state)
		return
	}
	if state.Active && value < threshold-recoveryHysteresis {
		subject := fmt.Sprintf("%s recovered: %.1f%%", label, value)
		body := fmt.Sprintf("%s usage is back to %.1f%% (below the %.0f%% threshold).\n\nHost: %s", label, value, threshold, hostnameForAlert()) + notificationTrailer()
		s.dispatchNotification(cfg, event, subject, body)
		state.Active = false
		state.LastSentAt = nowUnix
		state.Detail = fmt.Sprintf("%.1f%%", value)
		state.UpdatedAt = nowUnix
		_ = s.store.SaveAlertState(state)
	}
}

func hostnameForAlert() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "server"
	}
	return h
}

func (s *Server) runAlertMonitorTick(ctx context.Context) {
	cfg, err := s.loadNotificationConfig()
	if err != nil || !cfg.Enabled || len(s.notificationChannels(cfg)) == 0 {
		return
	}
	now := s.nowTime()
	usage := s.notifyUsage()
	if cfg.EventDiskHigh {
		s.checkThresholdAlert(cfg, "disk", "Disk usage high", usage.DiskPercent, cfg.DiskThreshold, now)
	}
	if cfg.EventMemoryHigh {
		s.checkThresholdAlert(cfg, "memory", "Memory usage high", usage.MemoryPercent, cfg.MemoryThreshold, now)
	}
	if cfg.EventServiceDown && s.notifyServices != nil {
		for _, svc := range s.notifyServices(ctx) {
			if !svc.Installed || svc.Name == "librecp" {
				continue
			}
			key := "service:" + svc.Name
			state, _ := s.store.AlertState(key)
			nowUnix := now.Unix()
			if !svc.Active {
				if state.Active && nowUnix-state.LastSentAt < int64(serviceAlertCooldown/time.Second) {
					continue
				}
				subject := "Service down: " + svc.Label
				body := fmt.Sprintf("Service %s (%s) is not active.\n\nState: %s\nHost: %s", svc.Label, svc.Name, svc.State, hostnameForAlert()) + notificationTrailer()
				s.dispatchNotification(cfg, "service.down", subject, body)
				state.Active = true
				state.LastSentAt = nowUnix
				state.Detail = svc.State
				state.UpdatedAt = nowUnix
				_ = s.store.SaveAlertState(state)
			} else if state.Active {
				subject := "Service recovered: " + svc.Label
				body := fmt.Sprintf("Service %s (%s) is active again.\n\nHost: %s", svc.Label, svc.Name, hostnameForAlert()) + notificationTrailer()
				s.dispatchNotification(cfg, "service.down", subject, body)
				state.Active = false
				state.LastSentAt = nowUnix
				state.Detail = "active"
				state.UpdatedAt = nowUnix
				_ = s.store.SaveAlertState(state)
			}
		}
	}
	if cfg.EventCertExpiring {
		s.checkCertificateExpiryAlerts(cfg, now)
	}
}

const certAlertCooldown = 24 * time.Hour

// checkCertificateExpiryAlerts warns about certificates that expire within the
// configured number of days (re-alerting daily) and clears the alert once they
// are renewed or removed.
func (s *Server) checkCertificateExpiryAlerts(cfg NotificationConfig, now time.Time) {
	items := s.collectCertificates(now)
	days := cfg.CertExpiryDays
	if days <= 0 {
		days = 14
	}
	nowUnix := now.Unix()
	repeat := int64(certAlertCooldown / time.Second)
	seen := map[string]bool{}
	for _, c := range items {
		if c.DaysLeft > days {
			continue
		}
		name := c.RenewName
		if name == "" {
			name = c.CommonName
		}
		if name == "" && len(c.Domains) > 0 {
			name = c.Domains[0]
		}
		if name == "" {
			name = c.ID
		}
		key := "cert:" + c.Source + ":" + name
		seen[key] = true
		st, _ := s.store.AlertState(key)
		if st.Active && nowUnix-st.LastSentAt < repeat {
			continue
		}
		subject := fmt.Sprintf("Certificate expiring: %s (%d days left)", name, c.DaysLeft)
		if c.DaysLeft < 0 {
			subject = fmt.Sprintf("Certificate expired: %s", name)
		}
		body := fmt.Sprintf("Certificate for %s (%s, issued by %s) expires on %s — %d day(s) left.\n\nSource: %s\nRenew it from the Certificates page.\nHost: %s",
			strings.Join(c.Domains, ", "), name, c.Issuer, time.Unix(c.NotAfter, 0).UTC().Format("2006-01-02"), c.DaysLeft, c.Source, hostnameForAlert()) + notificationTrailer()
		s.dispatchNotification(cfg, "cert.expiring", subject, body)
		st.Active = true
		st.LastSentAt = nowUnix
		st.Detail = fmt.Sprintf("%d days left", c.DaysLeft)
		st.UpdatedAt = nowUnix
		_ = s.store.SaveAlertState(st)
	}
	states, _ := s.store.ListAlertStates("cert:")
	for _, st := range states {
		if !st.Active || seen[st.Key] {
			continue
		}
		name := st.Key
		if parts := strings.SplitN(st.Key, ":", 3); len(parts) == 3 {
			name = parts[2]
		}
		subject := "Certificate alert cleared: " + name
		body := fmt.Sprintf("The certificate for %s is no longer expiring (renewed, replaced or removed).\n\nHost: %s", name, hostnameForAlert()) + notificationTrailer()
		s.dispatchNotification(cfg, "cert.expiring", subject, body)
		st.Active = false
		st.LastSentAt = nowUnix
		st.Detail = "ok"
		st.UpdatedAt = nowUnix
		_ = s.store.SaveAlertState(st)
	}
}

// StartAlertMonitor runs the background alert loop until ctx is cancelled.
func (s *Server) StartAlertMonitor(ctx context.Context) {
	go func() {
		s.runAlertMonitorTick(ctx)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.runAlertMonitorTick(ctx)
			}
		}
	}()
}
