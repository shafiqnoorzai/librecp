package panel

import (
	"context"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/shafiqnoorzai/vpsdeck/internal/store"
)

type dnsCheck struct {
	Key      string `json:"key"`
	Record   string `json:"record"`
	Status   string `json:"status"` // ok, warn, fail
	Expected string `json:"expected"`
	Found    string `json:"found"`
	Hint     string `json:"hint,omitempty"`
}

type dnsCheckResult struct {
	Domain     string     `json:"domain"`
	Aliases    []string   `json:"aliases"`
	ServerIPs  []string   `json:"server_ips"`
	MailDomain bool       `json:"mail_domain"`
	Checks     []dnsCheck `json:"checks"`
	Passed     int        `json:"passed"`
	Warnings   int        `json:"warnings"`
	Failed     int        `json:"failed"`
	OK         bool       `json:"ok"`
}

func serverPublicIPs() []string {
	if env := strings.TrimSpace(os.Getenv("VPSDECK_PUBLIC_IPS")); env != "" {
		out := []string{}
		for _, p := range strings.Split(env, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return []string{}
	}
	v4, v6 := []string{}, []string{}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipNet.IP
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
			continue
		}
		if ip.To4() != nil {
			v4 = append(v4, ip.String())
		} else {
			v6 = append(v6, ip.String())
		}
	}
	sort.Strings(v4)
	sort.Strings(v6)
	return append(v4, v6...)
}

func checkARecord(domain string, ips, serverIPs []string) dnsCheck {
	v4 := []string{}
	for _, ip := range serverIPs {
		if parsed := net.ParseIP(ip); parsed != nil && parsed.To4() != nil {
			v4 = append(v4, parsed.String())
		}
	}
	c := dnsCheck{Key: "a", Record: "A", Expected: "A → " + strings.Join(v4, ", ")}
	if len(v4) == 0 {
		c.Expected = "A → this server's IPv4"
	}
	if len(ips) == 0 {
		c.Status = "fail"
		c.Found = "No A/AAAA record"
		c.Hint = "Create an A record for " + domain + " pointing to this server's IPv4 address."
		return c
	}
	foundV4 := []string{}
	for _, ip := range ips {
		if parsed := net.ParseIP(ip); parsed != nil && parsed.To4() != nil {
			foundV4 = append(foundV4, parsed.String())
		}
	}
	c.Found = strings.Join(foundV4, ", ")
	if len(foundV4) == 0 {
		c.Status = "fail"
		c.Found = "No IPv4 A record"
		c.Hint = "Only an AAAA record exists; add an A record pointing to this server's IPv4."
		return c
	}
	for _, got := range foundV4 {
		for _, want := range v4 {
			if got == want {
				c.Status = "ok"
				return c
			}
		}
	}
	c.Status = "fail"
	c.Found = strings.Join(foundV4, ", ")
	c.Hint = "The A record does not point to this server. If the domain is behind Cloudflare proxy, the public A record will show Cloudflare edge IPs instead."
	return c
}

func checkAAAARecord(domain string, ips, serverIPs []string) dnsCheck {
	v6 := []string{}
	for _, ip := range serverIPs {
		if parsed := net.ParseIP(ip); parsed != nil && parsed.To4() == nil {
			v6 = append(v6, parsed.String())
		}
	}
	c := dnsCheck{Key: "aaaa", Record: "AAAA", Expected: "AAAA → " + strings.Join(v6, ", ")}
	if len(v6) == 0 {
		c.Expected = "No server IPv6 (optional)"
	}
	found := []string{}
	for _, ip := range ips {
		if parsed := net.ParseIP(ip); parsed != nil && parsed.To4() == nil {
			found = append(found, parsed.String())
		}
	}
	if len(found) == 0 {
		c.Status = "warn"
		c.Found = "No AAAA record"
		c.Hint = "AAAA is optional; IPv4 A is enough for the site to load."
		return c
	}
	c.Found = strings.Join(found, ", ")
	if len(v6) == 0 {
		c.Status = "warn"
		c.Hint = "This server has no global IPv6 address, but the domain publishes an AAAA record."
		return c
	}
	for _, got := range found {
		for _, want := range v6 {
			if got == want {
				c.Status = "ok"
				return c
			}
		}
	}
	c.Status = "warn"
	c.Hint = "AAAA does not match this server's IPv6 address."
	return c
}

func checkWWW(domain string, hosts, serverIPs []string) dnsCheck {
	c := dnsCheck{Key: "www", Record: "CNAME / www", Expected: "www." + domain + " → CNAME " + domain + " or this server's IP"}
	if len(hosts) == 0 {
		c.Status = "warn"
		c.Found = "No www record"
		c.Hint = "Optional: add a CNAME record www → " + domain + " (or an A record to this server)."
		return c
	}
	c.Found = strings.Join(hosts, ", ")
	want := map[string]bool{}
	for _, ip := range serverIPs {
		want[ip] = true
	}
	for _, h := range hosts {
		if want[h] {
			c.Status = "ok"
			return c
		}
		if parsed := net.ParseIP(h); parsed != nil && want[parsed.String()] {
			c.Status = "ok"
			return c
		}
	}
	c.Status = "fail"
	c.Hint = "www." + domain + " resolves elsewhere. Point it to " + domain + " with a CNAME, or to this server's IP."
	return c
}

func checkMXRecord(domain string, mxHosts []string, expectedHost string, mailDomain bool) dnsCheck {
	c := dnsCheck{Key: "mx", Record: "MX", Expected: "MX → " + expectedHost}
	if expectedHost == "" {
		c.Expected = "MX (optional unless hosting email)"
	}
	if len(mxHosts) == 0 {
		c.Found = "No MX record"
		if mailDomain {
			c.Status = "fail"
			c.Hint = "This domain is hosted for email here; add an MX record pointing to " + expectedHost + "."
		} else {
			c.Status = "warn"
			c.Hint = "No MX record; only needed if this domain receives email."
		}
		return c
	}
	c.Found = strings.Join(mxHosts, ", ")
	if expectedHost == "" {
		c.Status = "ok"
		return c
	}
	for _, h := range mxHosts {
		if strings.EqualFold(strings.TrimSuffix(h, "."), strings.TrimSuffix(expectedHost, ".")) {
			c.Status = "ok"
			return c
		}
	}
	if mailDomain {
		c.Status = "fail"
		c.Hint = "MX points somewhere other than " + expectedHost + "."
	} else {
		c.Status = "warn"
		c.Hint = "MX does not point to " + expectedHost + "."
	}
	return c
}

func checkSPFRecord(domain string, txts []string, mailDomain bool) dnsCheck {
	c := dnsCheck{Key: "spf", Record: "SPF (TXT)", Expected: "v=spf1 … TXT record"}
	for _, t := range txts {
		t = strings.TrimSpace(strings.Trim(t, `"`))
		if strings.HasPrefix(strings.ToLower(t), "v=spf1") {
			c.Status = "ok"
			c.Found = t
			return c
		}
	}
	c.Found = "No SPF TXT record"
	if mailDomain {
		c.Status = "fail"
		c.Hint = "This domain sends email here; add a TXT record such as v=spf1 mx ~all."
	} else {
		c.Status = "warn"
		c.Hint = "No SPF record; only needed if this domain sends email."
	}
	return c
}

func (s *Server) handleSiteDNSCheck(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Website not found.")
		return
	}
	site, err := s.store.SiteByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Website not found.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	domain := strings.TrimSpace(site.Domain)
	serverIPs := serverPublicIPs()
	mailDomain := false
	if mds, err := s.store.ListMailDomains(); err == nil {
		for _, md := range mds {
			if strings.EqualFold(md.Domain, domain) {
				mailDomain = true
			}
		}
	}
	expectedMail := ""
	if mailDomain {
		expectedMail = "mail." + domain
		if host := s.mailHostname(); host != "" {
			expectedMail = host
		}
	}
	res := dnsCheckResult{Domain: domain, ServerIPs: serverIPs, MailDomain: mailDomain, Checks: []dnsCheck{}}
	for _, a := range strings.Split(site.Aliases, ",") {
		if a = strings.TrimSpace(a); a != "" {
			res.Aliases = append(res.Aliases, a)
		}
	}
	ips, _ := net.DefaultResolver.LookupIP(ctx, "ip", domain)
	ipStrings := make([]string, 0, len(ips))
	for _, ip := range ips {
		ipStrings = append(ipStrings, ip.String())
	}
	res.Checks = append(res.Checks, checkARecord(domain, ipStrings, serverIPs), checkAAAARecord(domain, ipStrings, serverIPs))
	wwwCtx, wwwCancel := context.WithTimeout(ctx, 5*time.Second)
	wwwHosts, _ := net.DefaultResolver.LookupHost(wwwCtx, "www."+domain)
	wwwCancel()
	res.Checks = append(res.Checks, checkWWW(domain, wwwHosts, serverIPs))
	mxCtx, mxCancel := context.WithTimeout(ctx, 5*time.Second)
	mxs, _ := net.DefaultResolver.LookupMX(mxCtx, domain)
	mxCancel()
	mxHosts := []string{}
	for _, mx := range mxs {
		mxHosts = append(mxHosts, strings.TrimSuffix(mx.Host, "."))
	}
	res.Checks = append(res.Checks, checkMXRecord(domain, mxHosts, expectedMail, mailDomain))
	txtCtx, txtCancel := context.WithTimeout(ctx, 5*time.Second)
	txts, _ := net.DefaultResolver.LookupTXT(txtCtx, domain)
	txtCancel()
	res.Checks = append(res.Checks, checkSPFRecord(domain, txts, mailDomain))
	for _, c := range res.Checks {
		switch c.Status {
		case "ok":
			res.Passed++
		case "warn":
			res.Warnings++
		default:
			res.Failed++
		}
	}
	res.OK = res.Failed == 0
	writeJSON(w, http.StatusOK, res)
}

var _ = store.Site{}
