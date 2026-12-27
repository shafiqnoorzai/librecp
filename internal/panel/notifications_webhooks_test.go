package panel

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWebhookNotificationChannelsAndPanelEvents(t *testing.T) {
	var mu sync.Mutex
	counts := map[string]int{}
	var lastSlack, lastDiscord, lastGeneric map[string]any
	var lastSig, lastEvent string
	newMock := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			var obj map[string]any
			_ = json.Unmarshal(body, &obj)
			mu.Lock()
			counts[name]++
			switch name {
			case "slack":
				lastSlack = obj
			case "discord":
				lastDiscord = obj
			case "webhook":
				lastGeneric = obj
				lastSig = r.Header.Get("X-VPSDeck-Signature")
				lastEvent = r.Header.Get("X-VPSDeck-Event")
			}
			mu.Unlock()
			w.WriteHeader(204)
		}))
	}
	slack, discord, generic := newMock("slack"), newMock("discord"), newMock("webhook")
	defer slack.Close()
	defer discord.Close()
	defer generic.Close()

	_, c, _ := newFileTestServer(t)
	// Validation: enabled with no channels rejected; enabled webhook with bad URL rejected.
	c.expect("PUT", "/api/notifications", map[string]any{"enabled": true, "disk_threshold": 85, "memory_threshold": 85}, 400)
	c.expect("PUT", "/api/notifications", map[string]any{"enabled": true, "webhook_enabled": true, "webhook_url": "ftp://bad", "disk_threshold": 85, "memory_threshold": 85}, 400)
	// Save all three webhook channels + panel events.
	saved := c.expect("PUT", "/api/notifications", map[string]any{
		"enabled": true, "slack_enabled": true, "slack_webhook_url": slack.URL,
		"discord_enabled": true, "discord_webhook_url": discord.URL,
		"webhook_enabled": true, "webhook_url": generic.URL, "webhook_secret": "whsec-123",
		"event_service_down": true, "event_disk_high": true, "event_memory_high": true, "event_backup_failed": true, "event_admin_login": true, "event_panel_events": true,
		"disk_threshold": 85, "memory_threshold": 85,
	}, 200)
	cfg := m(saved["config"])
	for _, key := range []string{"slack_webhook_url", "discord_webhook_url", "webhook_url", "webhook_secret"} {
		if v, leaked := cfg[key]; leaked && v != "" {
			t.Errorf("notification API leaked %s: %v", key, cfg)
		}
	}
	if cfg["slack_webhook_set"] != true || cfg["discord_webhook_set"] != true || cfg["webhook_url_set"] != true || cfg["webhook_secret_set"] != true || cfg["event_panel_events"] != true {
		t.Errorf("webhook set flags wrong: %v", cfg)
	}
	// Settings update with blank URLs keeps existing saved URLs.
	c.expect("PUT", "/api/notifications", map[string]any{
		"enabled": true, "slack_enabled": true, "discord_enabled": true, "webhook_enabled": true,
		"event_panel_events": false, "disk_threshold": 85, "memory_threshold": 85,
	}, 200)
	// Test each channel.
	for _, ch := range []string{"slack", "discord", "webhook"} {
		res := c.expect("POST", "/api/notifications/test", map[string]any{"channel": ch}, 200)
		if res["ok"] != true {
			t.Errorf("test %s response wrong: %v", ch, res)
		}
	}
	mu.Lock()
	if counts["slack"] != 1 || counts["discord"] != 1 || counts["webhook"] != 1 {
		t.Errorf("webhook test counts wrong: %v", counts)
	}
	if !strings.Contains(lastSlack["text"].(string), "VPSDeck test notification") {
		t.Errorf("Slack test text wrong: %v", lastSlack)
	}
	if !strings.Contains(lastDiscord["content"].(string), "VPSDeck test notification") {
		t.Errorf("Discord test text wrong: %v", lastDiscord)
	}
	if lastEvent != "test" || !strings.HasPrefix(lastSig, "sha256=") || lastGeneric["source"] != "vpsdeck" || lastGeneric["event"] != "test" {
		t.Errorf("generic webhook payload wrong: event=%q sig=%q body=%v", lastEvent, lastSig, lastGeneric)
	}
	mu.Unlock()

	// Enable panel events and trigger an audited mutation -> webhook deliveries.
	c.expect("PUT", "/api/notifications", map[string]any{
		"enabled": true, "slack_enabled": true, "discord_enabled": true, "webhook_enabled": true,
		"event_panel_events": true, "disk_threshold": 85, "memory_threshold": 85,
	}, 200)
	mu.Lock()
	before := counts["webhook"]
	mu.Unlock()
	c.expect("POST", "/api/backups", map[string]any{"kind": "panel"}, 201)
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		got := counts["webhook"] > before
		ev := lastEvent
		body := lastGeneric
		sig := lastSig
		mu.Unlock()
		if got {
			if ev != "panel.event" {
				t.Errorf("panel event header = %q, want panel.event", ev)
			}
			subj, _ := body["subject"].(string)
			if !strings.HasPrefix(subj, "[VPSDeck]") {
				t.Errorf("panel event subject wrong: %v", body)
			}
			if !strings.HasPrefix(sig, "sha256=") {
				t.Errorf("panel event missing signature: %q", sig)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("panel event webhook not received; counts=%v", counts)
		}
		time.Sleep(25 * time.Millisecond)
	}
	// Delivery log includes all channels.
	st := c.expect("GET", "/api/notifications", nil, 200)
	logs := arr(st["logs"])
	seen := map[string]bool{}
	for _, l := range logs {
		seen[m(l)["channel"].(string)] = true
	}
	for _, ch := range []string{"slack", "discord", "webhook"} {
		if !seen[ch] {
			t.Errorf("notification log missing channel %s: %v", ch, logs)
		}
	}
}
