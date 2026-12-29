package integrations

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebhookSenders(t *testing.T) {
	// Slack.
	var slackBody map[string]any
	slack := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("Slack content-type = %q", r.Header.Get("Content-Type"))
		}
		_ = json.NewDecoder(r.Body).Decode(&slackBody)
		w.WriteHeader(200)
	}))
	defer slack.Close()
	if err := SendSlackWebhook(context.Background(), slack.Client(), slack.URL, "Hello Slack"); err != nil {
		t.Fatalf("Slack send: %v", err)
	}
	if slackBody["text"] != "Hello Slack" {
		t.Errorf("Slack payload wrong: %v", slackBody)
	}
	// Discord.
	var discordBody map[string]any
	discord := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&discordBody)
		w.WriteHeader(204)
	}))
	defer discord.Close()
	if err := SendDiscordWebhook(context.Background(), discord.Client(), discord.URL, "Hello Discord"); err != nil {
		t.Fatalf("Discord send: %v", err)
	}
	if discordBody["content"] != "Hello Discord" {
		t.Errorf("Discord payload wrong: %v", discordBody)
	}
	if _, ok := discordBody["allowed_mentions"]; !ok {
		t.Errorf("Discord payload missing allowed_mentions: %v", discordBody)
	}
	// Discord truncates long messages.
	var longBody map[string]any
	long := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&longBody)
		w.WriteHeader(204)
	}))
	defer long.Close()
	if err := SendDiscordWebhook(context.Background(), long.Client(), long.URL, strings.Repeat("a", 5000)); err != nil {
		t.Fatal(err)
	}
	if n := len(longBody["content"].(string)); n > 2000 {
		t.Errorf("Discord message not truncated: %d", n)
	}
	// Generic webhook with HMAC signature.
	var rawBody []byte
	var sig, event string
	var genericBody map[string]any
	generic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ = io.ReadAll(r.Body)
		sig = r.Header.Get("X-LibreCP-Signature")
		event = r.Header.Get("X-LibreCP-Event")
		_ = json.Unmarshal(rawBody, &genericBody)
		w.WriteHeader(200)
	}))
	defer generic.Close()
	payload := map[string]any{"source": "librecp", "event": "panel.event", "subject": "Test", "message": "Hello generic"}
	if err := SendGenericWebhook(context.Background(), generic.Client(), generic.URL, "topsecret", "panel.event", payload); err != nil {
		t.Fatalf("generic send: %v", err)
	}
	if event != "panel.event" || genericBody["subject"] != "Test" || genericBody["source"] != "librecp" {
		t.Errorf("generic payload/header wrong: event=%q body=%v", event, genericBody)
	}
	mac := hmac.New(sha256.New, []byte("topsecret"))
	mac.Write(rawBody)
	wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if sig != wantSig {
		t.Errorf("signature = %q, want %q", sig, wantSig)
	}
	// Unsigned when no secret.
	if err := SendGenericWebhook(context.Background(), generic.Client(), generic.URL, "", "evt", map[string]any{"ok": true}); err != nil {
		t.Fatal(err)
	}
	if sig != "" {
		t.Errorf("unexpected signature without secret: %q", sig)
	}
	// HTTP errors propagate.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", 500)
	}))
	defer bad.Close()
	if err := SendSlackWebhook(context.Background(), bad.Client(), bad.URL, "x"); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("expected HTTP 500 error, got %v", err)
	}
	if err := ValidateWebhookURL("ftp://example.com"); err == nil {
		t.Error("ftp URL should be rejected")
	}
	if err := ValidateWebhookURL("not-a-url"); err == nil {
		t.Error("malformed URL should be rejected")
	}
}
