package panel

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestRequireTwoFactorForAdmins(t *testing.T) {
	srv, c, _ := newFileTestServer(t)

	// Policy cannot be enabled while the acting admin has no 2FA of their own.
	c.expect("PUT", "/api/auth/2fa/require", map[string]any{"required": true}, 400)
	state := c.expect("GET", "/api/auth/2fa", nil, 200)
	if state["required_for_admins"] != false || state["is_admin"] != true {
		t.Fatalf("unexpected 2FA state: %v", state)
	}

	// Enable 2FA for the current admin.
	setup := c.expect("POST", "/api/auth/2fa/setup", map[string]any{}, 200)
	secret, _ := setup["secret"].(string)
	c.expect("POST", "/api/auth/2fa/enable", map[string]any{"code": totpCodeMust(t, secret, time.Now())}, 200)

	// Non-admin accounts cannot change the policy.
	hash, _ := bcrypt.GenerateFromPassword([]byte("VPSDeck-Operator-2026!"), 11)
	if _, err := srv.store.CreateUserWithRole("op1", "op1@example.com", "Operator One", string(hash), "operator"); err != nil {
		t.Fatal(err)
	}
	op := newTestClient(t, c.base)
	opLogin := op.expect("POST", "/api/auth/login", map[string]any{"username": "op1", "password": "VPSDeck-Operator-2026!"}, 200)
	op.csrf, _ = opLogin["csrf"].(string)
	op.expect("PUT", "/api/auth/2fa/require", map[string]any{"required": true}, 403)

	// Now enable the policy.
	res := c.expect("PUT", "/api/auth/2fa/require", map[string]any{"required": true}, 200)
	if res["ok"] != true || res["required_for_admins"] != true {
		t.Fatalf("enable policy response wrong: %v", res)
	}
	state = c.expect("GET", "/api/auth/2fa", nil, 200)
	if state["required_for_admins"] != true {
		t.Errorf("policy not persisted: %v", state)
	}

	// A password-only login for an admin without 2FA returns a setup challenge,
	// not a session. Create a second admin who has not enabled 2FA yet.
	hash2, _ := bcrypt.GenerateFromPassword([]byte("VPSDeck-Admin2-2026!"), 11)
	if _, err := srv.store.CreateUserWithRole("admin2", "admin2@example.com", "Admin Two", string(hash2), "admin"); err != nil {
		t.Fatal(err)
	}
	admin := newTestClient(t, c.base)
	login := admin.expect("POST", "/api/auth/login", map[string]any{"username": "admin2", "password": "VPSDeck-Admin2-2026!"}, 200)
	if login["two_factor_setup_required"] != true || login["challenge"] == "" || login["authenticated"] == true {
		t.Fatalf("expected a 2FA setup challenge, got %v", login)
	}
	admin.expect("GET", "/api/auth/me", nil, 401)

	// Start enrollment through the challenge.
	s := admin.expect("POST", "/api/auth/2fa/setup-challenge", map[string]any{"challenge": login["challenge"]}, 200)
	newSecret, _ := s["secret"].(string)
	if len(newSecret) < 20 || !strings.HasPrefix(s["otpauth_uri"].(string), "otpauth://totp/VPSDeck:") || !strings.HasPrefix(s["qr_data_url"].(string), "data:image/png;base64,") {
		t.Fatalf("setup-challenge response wrong: %v", s)
	}
	admin.expect("POST", "/api/auth/2fa/enable-challenge", map[string]any{"challenge": login["challenge"], "code": "000000"}, 400)
	enabled := admin.expect("POST", "/api/auth/2fa/enable-challenge", map[string]any{"challenge": login["challenge"], "code": totpCodeMust(t, newSecret, time.Now())}, 200)
	if enabled["authenticated"] != true || len(arr(enabled["recovery_codes"])) != 8 {
		t.Fatalf("enable-challenge response wrong: %v", enabled)
	}
	admin.csrf, _ = enabled["csrf"].(string)
	admin.expect("GET", "/api/auth/me", nil, 200)
	if m(enabled["user"])["two_factor_enabled"] != true {
		t.Errorf("user should report 2FA enabled: %v", enabled["user"])
	}
	// Challenge is single-use after enabling.
	replay := newTestClient(t, c.base)
	replay.expect("POST", "/api/auth/2fa/enable-challenge", map[string]any{"challenge": login["challenge"], "code": totpCodeMust(t, newSecret, time.Now())}, 401)

	// Subsequent logins now use the normal TOTP verification flow.
	next := newTestClient(t, c.base)
	login2 := next.expect("POST", "/api/auth/login", map[string]any{"username": "admin2", "password": "VPSDeck-Admin2-2026!"}, 200)
	if login2["two_factor_required"] != true || login2["two_factor_setup_required"] == true {
		t.Fatalf("expected normal TOTP challenge after enrollment: %v", login2)
	}
	verify := next.expect("POST", "/api/auth/2fa", map[string]any{"challenge": login2["challenge"], "code": totpCodeMust(t, newSecret, time.Now())}, 200)
	if verify["authenticated"] != true {
		t.Fatalf("TOTP verification failed: %v", verify)
	}

	// The operator (no 2FA, not an admin) still signs in directly.
	op2 := newTestClient(t, c.base)
	opLogin2 := op2.expect("POST", "/api/auth/login", map[string]any{"username": "op1", "password": "VPSDeck-Operator-2026!"}, 200)
	if opLogin2["authenticated"] != true {
		t.Errorf("operator should not be forced into 2FA: %v", opLogin2)
	}

	// Turn the policy off again.
	c.expect("PUT", "/api/auth/2fa/require", map[string]any{"required": false}, 200)
	state = c.expect("GET", "/api/auth/2fa", nil, 200)
	if state["required_for_admins"] != false {
		t.Errorf("policy not cleared: %v", state)
	}
	act := c.expect("GET", "/api/activity?q=auth.2fa_policy", nil, 200)
	if len(arr(act["items"])) < 2 {
		t.Errorf("policy audit entries missing: %v", act["items"])
	}
}
