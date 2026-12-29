package integrations

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ValidateWebhookURL checks an http(s) webhook endpoint URL.
func ValidateWebhookURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("webhook URL is required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("webhook URL must be a valid http:// or https:// URL")
	}
	return nil
}

func postWebhook(ctx context.Context, client *http.Client, url string, body []byte, headers map[string]string) error {
	if err := ValidateWebhookURL(url); err != nil {
		return err
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(url), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "LibreCP")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("webhook request failed: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(respBody))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return fmt.Errorf("webhook returned HTTP %d: %s", resp.StatusCode, msg)
	}
	return nil
}

// SendSlackWebhook posts a text message to a Slack incoming webhook.
func SendSlackWebhook(ctx context.Context, client *http.Client, url, text string) error {
	if len(text) > 39000 {
		text = text[:39000]
	}
	body, _ := json.Marshal(map[string]any{"text": text})
	return postWebhook(ctx, client, url, body, nil)
}

// SendDiscordWebhook posts a message to a Discord webhook.
func SendDiscordWebhook(ctx context.Context, client *http.Client, url, text string) error {
	if len(text) > 1900 {
		text = text[:1900] + "…"
	}
	body, _ := json.Marshal(map[string]any{"content": text, "allowed_mentions": map[string]any{"parse": []string{}}})
	return postWebhook(ctx, client, url, body, nil)
}

// SendGenericWebhook posts an arbitrary JSON payload, optionally signing the
// raw body with HMAC-SHA256 (X-LibreCP-Signature: sha256=<hex>).
func SendGenericWebhook(ctx context.Context, client *http.Client, url, secret, event string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	headers := map[string]string{}
	if event != "" {
		headers["X-LibreCP-Event"] = event
	}
	if secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		headers["X-LibreCP-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	return postWebhook(ctx, client, url, body, headers)
}
