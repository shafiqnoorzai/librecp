package panel

import (
	"os"
	"strings"
	"testing"
)

func TestDNSCheckHelpers(t *testing.T) {
	server4 := []string{"91.107.129.160", "2a01:4f8:c010:d6f::1"}

	// A record.
	if c := checkARecord("example.com", []string{"91.107.129.160", "2a01:4f8:c010:d6f::1"}, server4); c.Status != "ok" {
		t.Errorf("A matching = %+v", c)
	}
	if c := checkARecord("example.com", []string{"203.0.113.9"}, server4); c.Status != "fail" || !strings.Contains(c.Found, "203.0.113.9") {
		t.Errorf("A mismatch = %+v", c)
	}
	if c := checkARecord("example.com", nil, server4); c.Status != "fail" || !strings.HasPrefix(c.Found, "No ") {
		t.Errorf("A missing = %+v", c)
	}
	if c := checkARecord("example.com", []string{"2a01:4f8:c010:d6f::1"}, server4); c.Status != "fail" || !strings.Contains(c.Found, "No IPv4") {
		t.Errorf("A ipv6-only = %+v", c)
	}
	// AAAA.
	if c := checkAAAARecord("example.com", []string{"91.107.129.160", "2a01:4f8:c010:d6f::1"}, server4); c.Status != "ok" {
		t.Errorf("AAAA matching = %+v", c)
	}
	if c := checkAAAARecord("example.com", []string{"91.107.129.160"}, server4); c.Status != "warn" {
		t.Errorf("AAAA missing should warn = %+v", c)
	}
	if c := checkAAAARecord("example.com", []string{"2001:db8::1"}, server4); c.Status != "warn" {
		t.Errorf("AAAA mismatch should warn = %+v", c)
	}
	// www / CNAME.
	if c := checkWWW("example.com", []string{"91.107.129.160"}, server4); c.Status != "ok" {
		t.Errorf("www resolves to server = %+v", c)
	}
	if c := checkWWW("example.com", nil, server4); c.Status != "warn" || c.Found != "No www record" {
		t.Errorf("www missing = %+v", c)
	}
	if c := checkWWW("example.com", []string{"198.51.100.7"}, server4); c.Status != "fail" {
		t.Errorf("www elsewhere = %+v", c)
	}
	// MX.
	if c := checkMXRecord("forum.af", []string{"mail.forum.af"}, "mail.forum.af", true); c.Status != "ok" {
		t.Errorf("MX match = %+v", c)
	}
	if c := checkMXRecord("forum.af", nil, "mail.forum.af", true); c.Status != "fail" || c.Found != "No MX record" {
		t.Errorf("MX missing for mail domain = %+v", c)
	}
	if c := checkMXRecord("forum.af", []string{"other.mail.tld"}, "mail.forum.af", true); c.Status != "fail" {
		t.Errorf("MX wrong for mail domain = %+v", c)
	}
	if c := checkMXRecord("site.example.com", nil, "", false); c.Status != "warn" {
		t.Errorf("MX missing for non-mail domain should warn = %+v", c)
	}
	// SPF.
	if c := checkSPFRecord("forum.af", []string{"v=spf1 mx ~all"}, true); c.Status != "ok" || c.Found != "v=spf1 mx ~all" {
		t.Errorf("SPF ok = %+v", c)
	}
	if c := checkSPFRecord("forum.af", []string{"google-site-verification=x"}, true); c.Status != "fail" {
		t.Errorf("SPF missing for mail domain = %+v", c)
	}
	if c := checkSPFRecord("site.example.com", nil, false); c.Status != "warn" {
		t.Errorf("SPF missing for website domain should warn = %+v", c)
	}
	// Public IPs override.
	t.Setenv("VPSDECK_PUBLIC_IPS", "203.0.113.1, 2001:db8::1")
	if got := serverPublicIPs(); len(got) != 2 || got[0] != "203.0.113.1" || got[1] != "2001:db8::1" {
		t.Errorf("serverPublicIPs env override = %v", got)
	}
	os.Unsetenv("VPSDECK_PUBLIC_IPS")
}
