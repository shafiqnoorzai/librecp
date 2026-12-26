package panel

import (
	"context"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type deliveryCheck struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Status string `json:"status"` // ok, warn, fail
	Detail string `json:"detail"`
}

type domainDelivery struct {
	Domain       string          `json:"domain"`
	MailHost     string          `json:"mail_host"`
	Checks       []deliveryCheck `json:"checks"`
	Passed       int             `json:"passed"`
	Total        int             `json:"total"`
	DKIMSelector string          `json:"dkim_selector"`
}

func findSPF(txts []string) string {
	for _, t := range txts {
		t = strings.TrimSpace(strings.Trim(t, `"`))
		if strings.HasPrefix(strings.ToLower(t), "v=spf1") {
			return t
		}
	}
	return ""
}

func findDMARC(txts []string) (string, string) {
	for _, t := range txts {
		t = strings.TrimSpace(strings.Trim(t, `"`))
		if strings.HasPrefix(strings.ToLower(t), "v=dmarc1") {
			policy := ""
			for _, part := range strings.Split(t, ";") {
				part = strings.TrimSpace(part)
				if strings.HasPrefix(strings.ToLower(part), "p=") {
					policy = strings.ToLower(strings.TrimSpace(part[2:]))
				}
			}
			return t, policy
		}
	}
	return "", ""
}

func findDKIM(txts []string) string {
	for _, t := range txts {
		t = strings.TrimSpace(strings.Trim(t, `"`))
		lower := strings.ToLower(t)
		if strings.Contains(lower, "v=dkim1") || strings.Contains(lower, "p=") {
			return t
		}
	}
	return ""
}

func evalDeliverability(ctx context.Context, md storeMailDomainLike) domainDelivery {
	domain := md.Domain
	selector := strings.TrimSpace(md.DKIMSelector)
	if selector == "" {
		selector = "mail"
	}
	d := domainDelivery{Domain: domain, DKIMSelector: selector, Checks: []deliveryCheck{}}
	lookupTXT := func(name string) []string {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		txts, err := net.DefaultResolver.LookupTXT(c, name)
		if err != nil {
			return nil
		}
		return txts
	}
	// SPF
	if spf := findSPF(lookupTXT(domain)); spf != "" {
		d.Checks = append(d.Checks, deliveryCheck{Key: "spf", Label: "SPF", Status: "ok", Detail: spf})
	} else {
		d.Checks = append(d.Checks, deliveryCheck{Key: "spf", Label: "SPF", Status: "fail", Detail: "No v=spf1 TXT record found at " + domain})
	}
	// DKIM
	if dkim := findDKIM(lookupTXT(selector + "._domainkey." + domain)); dkim != "" {
		detail := "Key published at " + selector + "._domainkey." + domain
		d.Checks = append(d.Checks, deliveryCheck{Key: "dkim", Label: "DKIM", Status: "ok", Detail: detail})
	} else {
		d.Checks = append(d.Checks, deliveryCheck{Key: "dkim", Label: "DKIM", Status: "fail", Detail: "No TXT record at " + selector + "._domainkey." + domain})
	}
	// DMARC
	if rec, policy := findDMARC(lookupTXT("_dmarc." + domain)); rec != "" {
		status := "ok"
		detail := rec
		if policy == "none" || policy == "" {
			status = "warn"
			detail = "p=none (monitoring only): " + rec
		}
		d.Checks = append(d.Checks, deliveryCheck{Key: "dmarc", Label: "DMARC", Status: status, Detail: detail})
	} else {
		d.Checks = append(d.Checks, deliveryCheck{Key: "dmarc", Label: "DMARC", Status: "fail", Detail: "No v=DMARC1 TXT record at _dmarc." + domain})
	}
	// MX
	mailHost := "mail." + domain
	mxOK := false
	mxDetail := "No MX records found for " + domain
	mxc, mxcancel := context.WithTimeout(ctx, 5*time.Second)
	mxs, mxerr := net.DefaultResolver.LookupMX(mxc, domain)
	mxcancel()
	if mxerr == nil && len(mxs) > 0 {
		hosts := []string{}
		for _, mx := range mxs {
			hosts = append(hosts, strings.TrimSuffix(mx.Host, "."))
		}
		mailHost = hosts[0]
		mxOK = true
		mxDetail = strings.Join(hosts, ", ")
	}
	mxStatus := "ok"
	if !mxOK {
		mxStatus = "fail"
	}
	d.Checks = append(d.Checks, deliveryCheck{Key: "mx", Label: "MX", Status: mxStatus, Detail: mxDetail})
	d.MailHost = mailHost
	// A/AAAA + PTR for mail host
	hc, hcancel := context.WithTimeout(ctx, 5*time.Second)
	ips, herr := net.DefaultResolver.LookupHost(hc, mailHost)
	hcancel()
	if herr == nil && len(ips) > 0 {
		d.Checks = append(d.Checks, deliveryCheck{Key: "a", Label: "Mail host A/AAAA", Status: "ok", Detail: strings.Join(ips, ", ")})
	} else {
		d.Checks = append(d.Checks, deliveryCheck{Key: "a", Label: "Mail host A/AAAA", Status: "warn", Detail: "Could not resolve " + mailHost})
	}
	if len(ips) > 0 {
		pc, pcancel := context.WithTimeout(ctx, 5*time.Second)
		ptrs, perr := net.DefaultResolver.LookupAddr(pc, ips[0])
		pcancel()
		if perr == nil && len(ptrs) > 0 {
			ptr := strings.TrimSuffix(ptrs[0], ".")
			status := "ok"
			if !strings.EqualFold(ptr, mailHost) {
				status = "warn"
			}
			d.Checks = append(d.Checks, deliveryCheck{Key: "ptr", Label: "PTR (reverse DNS)", Status: status, Detail: ptr})
		} else {
			d.Checks = append(d.Checks, deliveryCheck{Key: "ptr", Label: "PTR (reverse DNS)", Status: "warn", Detail: "No PTR record for " + ips[0]})
		}
	} else {
		d.Checks = append(d.Checks, deliveryCheck{Key: "ptr", Label: "PTR (reverse DNS)", Status: "warn", Detail: "Skipped (no IP resolved)"})
	}
	d.Total = len(d.Checks)
	for _, c := range d.Checks {
		if c.Status == "ok" {
			d.Passed++
		}
	}
	return d
}

type storeMailDomainLike struct {
	Domain       string
	DKIMSelector string
}

var postQueueIDRe = regexp.MustCompile(`^[0-9A-Fa-f]{6,}[*!]?\s`)

func parseQueueCount(out string) int {
	if strings.Contains(strings.ToLower(out), "mail queue is empty") {
		return 0
	}
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if postQueueIDRe.MatchString(strings.TrimSpace(line)) {
			n++
		}
	}
	return n
}

func (s *Server) handleDeliverability(w http.ResponseWriter, r *http.Request) {
	mdRows, err := s.store.ListMailDomains()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not load mail domains.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	domains := make([]domainDelivery, 0, len(mdRows))
	for _, md := range mdRows {
		domains = append(domains, evalDeliverability(ctx, storeMailDomainLike{Domain: md.Domain, DKIMSelector: md.DKIMSelector}))
	}
	queue := map[string]any{"count": 0, "detail": "", "error": ""}
	if s.runner != nil {
		qctx, qcancel := context.WithTimeout(ctx, 10*time.Second)
		out, stderr, qerr := s.runner.Run(qctx, "", nil, "docker", "exec", s.cfg.MailContainer, "postqueue", "-p")
		qcancel()
		if qerr != nil {
			queue["error"] = strings.TrimSpace(string(stderr))
			if queue["error"] == "" {
				queue["error"] = qerr.Error()
			}
		} else {
			text := string(out)
			queue["count"] = parseQueueCount(text)
			queue["detail"] = strings.TrimSpace(text)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"domains": domains, "queue": queue, "checked_at": time.Now().Unix()})
}
