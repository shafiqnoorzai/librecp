package panel

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/shafiqnoorzai/vpsdeck/internal/integrations"
	"github.com/shafiqnoorzai/vpsdeck/internal/store"
	"github.com/shafiqnoorzai/vpsdeck/internal/system"
)

// tryPublishMailDNSCloudflare best-effort creates missing mail DNS records in
// the Cloudflare zone that hosts domain. It is a no-op when Cloudflare is not
// connected or the domain is not inside a visible zone.
func (s *Server) tryPublishMailDNSCloudflare(ctx context.Context, domain string) (int, string) {
	md, err := s.store.MailDomainByName(domain)
	if err != nil {
		return 0, ""
	}
	hostname := s.mailHostname()
	if hostname == "" {
		return 0, ""
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cf, zone, records, ok := s.cloudflareMailRecords(cctx, domain)
	if cf == nil || zone == nil || !ok {
		return 0, ""
	}
	reqs := mailDNSRequirements(domain, hostname, md.DKIMSelector, md.DKIMPublicKey, records, system.PrimaryIPv4(), true)
	created := 0
	for _, req := range reqs {
		if req.Present || !req.Manageable || req.Content == "" {
			continue
		}
		name := req.Name
		if name == "@" || name == "" {
			name = zone.Name
		} else {
			name = name + "." + zone.Name
		}
		rec := integrations.CFRecord{Type: req.Type, Name: name, Content: req.Content, TTL: 1, Proxied: false, Priority: req.Priority}
		if _, cerr := cf.CreateRecord(cctx, zone.ID, rec); cerr != nil {
			continue
		}
		created++
	}
	if created == 0 {
		return 0, ""
	}
	return created, fmt.Sprintf(" %d DNS record(s) were added to the Cloudflare zone %s.", created, zone.Name)
}

type mailDNSRequirement struct {
	Key        string `json:"key"`
	Label      string `json:"label"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Content    string `json:"content"`
	Priority   int    `json:"priority"`
	TTL        int    `json:"ttl"`
	Purpose    string `json:"purpose"`
	Manageable bool   `json:"manageable"`
	Present    bool   `json:"present"`
	Note       string `json:"note,omitempty"`
}

func (s *Server) mailHostname() string {
	h, _ := s.store.GetSetting("mail_hostname")
	return h
}

// cfDNSRecordsAsStore converts Cloudflare zone records into the relative-name
// DNSRecord shape used by mailDNSRequirements (surrounding TXT quotes stripped).
func cfDNSRecordsAsStore(zoneName string, recs []integrations.CFRecord) []store.DNSRecord {
	zone := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(zoneName), "."))
	out := make([]store.DNSRecord, 0, len(recs))
	for _, r := range recs {
		name := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(r.Name), "."))
		rel := name
		if name == zone {
			rel = "@"
		} else if strings.HasSuffix(name, "."+zone) {
			rel = strings.TrimSuffix(name, "."+zone)
		}
		content := strings.TrimSpace(r.Content)
		if len(content) >= 2 && content[0] == '"' && content[len(content)-1] == '"' {
			content = content[1 : len(content)-1]
		}
		out = append(out, store.DNSRecord{Name: rel, Type: strings.ToUpper(strings.TrimSpace(r.Type)), Content: content})
	}
	return out
}

// cloudflareMailRecords finds the Cloudflare zone that hosts domain and returns
// its DNS records converted for mailDNSRequirements. ok is false when
// Cloudflare is not connected, the domain is not inside a visible zone, or the
// zone records could not be listed.
func (s *Server) cloudflareMailRecords(ctx context.Context, domain string) (*integrations.Cloudflare, *integrations.CFZone, []store.DNSRecord, bool) {
	token, _ := s.store.GetSetting(cloudflareTokenKey)
	if strings.TrimSpace(token) == "" {
		return nil, nil, nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cf, err := s.cloudflareAPIClient()
	if err != nil {
		return nil, nil, nil, false
	}
	zones, err := cf.ListZones(ctx)
	if err != nil {
		return nil, nil, nil, false
	}
	zone := matchCloudflareZone(zones, domain)
	if zone == nil {
		return cf, nil, nil, false
	}
	recs, err := cf.ListRecords(ctx, zone.ID)
	if err != nil {
		return cf, zone, nil, false
	}
	return cf, zone, cfDNSRecordsAsStore(zone.Name, recs), true
}

func mailDNSRequirements(domain, hostname, dkimSelector, dkimKey string, dnsRecords []store.DNSRecord, serverIP string, zoneManaged bool) []mailDNSRequirement {
	has := func(name, typ, content string) bool {
		for _, r := range dnsRecords {
			if strings.EqualFold(r.Name, name) && strings.EqualFold(r.Type, typ) && strings.EqualFold(r.Content, content) {
				return true
			}
		}
		return false
	}
	mk := func(key, label, name, typ, content string, priority int, purpose string, inZoneScope bool) mailDNSRequirement {
		return mailDNSRequirement{
			Key: key, Label: label, Name: name, Type: typ, Content: content, Priority: priority, TTL: 3600,
			Purpose: purpose, Manageable: zoneManaged && inZoneScope, Present: zoneManaged && inZoneScope && content != "" && has(name, typ, content),
		}
	}
	out := []mailDNSRequirement{}
	if hostname == "" {
		hostname = "mail." + domain
	}
	out = append(out, mk("mx", "MX record", "@", "MX", hostname, 10, "Routes inbound mail for "+domain+" to your mail server.", true))
	spf := "v=spf1 mx ~all"
	out = append(out, mk("spf", "SPF record", "@", "TXT", spf, 0, "Lists the servers allowed to send mail for "+domain+".", true))
	dmarc := "v=DMARC1; p=none; rua=mailto:postmaster@" + domain
	out = append(out, mk("dmarc", "DMARC policy", "_dmarc", "TXT", dmarc, 0, "Tells receivers what to do with mail that fails SPF or DKIM.", true))
	if dkimKey != "" {
		sel := dkimSelector
		if sel == "" {
			sel = "mail"
		}
		r := mk("dkim", "DKIM key", sel+"._domainkey", "TXT", dkimKey, 0, "Signs outbound mail so receivers can verify it came from you.", true)
		out = append(out, r)
	}

	// A record for the mail server host itself (for example mail.example.com).
	if serverIP != "" || hostname != "" {
		rel := ""
		inZone := false
		if hostname == domain {
			rel = "@"
			inZone = true
		} else if strings.HasSuffix(hostname, "."+domain) {
			rel = strings.TrimSuffix(hostname, "."+domain)
			inZone = true
		} else {
			rel = hostname
			inZone = false
		}
		r := mk("mail_a", "Mail host A record", rel, "A", serverIP, 0, "Points "+hostname+" at this server ("+serverIP+").", inZone)
		if !inZone {
			r.Note = "Hostname " + hostname + " is outside " + domain + "; add this A record in the zone that owns it."
			r.Present = false
		}
		out = append(out, r)
	}
	return out
}

func (s *Server) handleEmailOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st := s.mail.Status(ctx)
	hostname := s.mailHostname()
	adminEmail, _ := s.store.GetSetting("mail_admin_email")
	domains, _ := s.store.ListMailDomains()
	mailboxes, _ := s.store.ListMailboxes()
	aliases, _ := s.store.ListMailAliases()
	serverIP := system.PrimaryIPv4()
	queueCount := 0
	queueError := ""
	if s.runner != nil {
		qctx, qcancel := context.WithTimeout(ctx, 10*time.Second)
		out, stderr, qerr := s.runner.Run(qctx, "", nil, "docker", "exec", s.cfg.MailContainer, "postqueue", "-p")
		qcancel()
		if qerr != nil {
			queueError = strings.TrimSpace(string(stderr))
			if queueError == "" {
				queueError = qerr.Error()
			}
		} else {
			queueCount = parseQueueCount(string(out))
		}
	}

	type domainView struct {
		store.MailDomain
		DNS         []mailDNSRequirement `json:"dns"`
		DNSProvider string               `json:"dns_provider"` // bind, cloudflare, external
	}
	views := make([]domainView, 0, len(domains))
	for _, md := range domains {
		v := domainView{MailDomain: md, DNSProvider: "external"}
		zoneManaged := false
		var records []store.DNSRecord
		if d, err := s.store.DomainByName(md.Domain); err == nil {
			zoneManaged = true
			v.DNSProvider = "bind"
			records, _ = s.store.ListDNSRecords(d.ID)
		} else if _, zone, cfRecs, ok := s.cloudflareMailRecords(ctx, md.Domain); ok && zone != nil {
			zoneManaged = true
			v.DNSProvider = "cloudflare"
			records = cfRecs
		}
		// If the mail hostname belongs to a different managed zone, pull its A record too.
		hostnameInDomain := hostname == md.Domain || strings.HasSuffix(hostname, "."+md.Domain)
		if !hostnameInDomain && hostname != "" {
			if hd, err := s.store.DomainByName(parentDomain(hostname)); err == nil {
				if recs, err := s.store.ListDNSRecords(hd.ID); err == nil {
					for _, x := range recs {
						x.Name = hostname
						records = append(records, x)
					}
				}
			}
		}
		v.DNS = mailDNSRequirements(md.Domain, hostname, md.DKIMSelector, md.DKIMPublicKey, records, serverIP, zoneManaged)
		views = append(views, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"container":   st,
		"hostname":    hostname,
		"admin_email": adminEmail,
		"dry_run":     s.cfg.DryRun,
		"data_dir":    filepath.Join(s.cfg.DataDir, "mail"),
		"certs_dir":   s.mail.CertsDir(),
		"domains":     views,
		"mailboxes":   mailboxes,
		"aliases":     aliases,
		"server_ip":   serverIP,
		"queue":       map[string]any{"count": queueCount, "error": queueError},
	})
}

func parentDomain(host string) string {
	parts := strings.Split(strings.Trim(host, "."), ".")
	if len(parts) <= 2 {
		return strings.Join(parts, ".")
	}
	return strings.Join(parts[len(parts)-2:], ".")
}

func (s *Server) handleDeployMail(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hostname   string `json:"hostname"`
		AdminEmail string `json:"admin_email"`
	}
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	hostname, err := integrations.NormalizeDomain(req.Hostname)
	if err != nil || !strings.Contains(hostname, ".") {
		s.fail(w, http.StatusBadRequest, "Enter the mail server hostname, for example mail.example.com.")
		return
	}
	req.AdminEmail = strings.TrimSpace(req.AdminEmail)
	if req.AdminEmail != "" && !integrations.IsValidEmail(req.AdminEmail) {
		s.fail(w, http.StatusBadRequest, "Enter a valid postmaster email address, or leave it empty.")
		return
	}
	if err := s.mail.Deploy(r.Context(), hostname, req.AdminEmail); err != nil {
		s.audit(r, "email.deploy", hostname, "failed", err.Error())
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	_ = s.store.SetSetting("mail_hostname", hostname)
	_ = s.store.SetSetting("mail_admin_email", req.AdminEmail)
	s.audit(r, "email.deploy", hostname, "success", "Docker Mailserver stack deployed")
	msg := "Mail server deployed. Pulling the image can take a few minutes; refresh status shortly."
	if s.cfg.DryRun {
		msg = "Dry-run: mail stack files were written and validated, but the container was not started."
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "hostname": hostname, "message": msg})
}

func (s *Server) handleAddMailDomain(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Domain string `json:"domain"`
	}
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	domain, err := integrations.NormalizeDomain(req.Domain)
	if err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.CreateMailDomain(domain); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") || strings.Contains(strings.ToLower(err.Error()), "constraint") {
			s.fail(w, http.StatusConflict, domain+" is already a mail domain.")
			return
		}
		s.fail(w, http.StatusInternalServerError, "Could not add the mail domain.")
		return
	}
	msg := "Mail domain added. Add a mailbox, then publish its DNS records."
	if n, note := s.tryPublishMailDNSCloudflare(r.Context(), domain); n > 0 {
		msg += note
		s.audit(r, "email.dns_auto", domain, "success", fmt.Sprintf("Created %d mail DNS record(s) in Cloudflare", n))
	}
	s.audit(r, "email.domain.add", domain, "success", "Mail domain added")
	writeJSON(w, http.StatusCreated, map[string]any{"domain": domain, "message": msg})
}

func (s *Server) handleDeleteMailDomain(w http.ResponseWriter, r *http.Request) {
	domain := strings.ToLower(r.PathValue("domain"))
	md, err := s.store.MailDomainByName(domain)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Mail domain not found.")
		return
	}
	if md.MailboxCount > 0 || md.AliasCount > 0 {
		s.fail(w, http.StatusConflict, fmt.Sprintf("Remove %d mailbox(es) and %d alias(es) before deleting this mail domain.", md.MailboxCount, md.AliasCount))
		return
	}
	if err := s.store.DeleteMailDomain(domain); err != nil {
		s.fail(w, http.StatusInternalServerError, "Could not delete the mail domain.")
		return
	}
	s.audit(r, "email.domain.delete", domain, "success", "Mail domain removed")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Mail domain removed."})
}

func (s *Server) handleGenerateDKIM(w http.ResponseWriter, r *http.Request) {
	domain := strings.ToLower(r.PathValue("domain"))
	if _, err := s.store.MailDomainByName(domain); err != nil {
		s.fail(w, http.StatusNotFound, "Mail domain not found.")
		return
	}
	key, err := s.mail.GenerateDKIM(r.Context(), domain)
	if err != nil {
		s.audit(r, "email.dkim", domain, "failed", err.Error())
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.SetMailDKIM(domain, "mail", key); err != nil {
		s.fail(w, http.StatusInternalServerError, "DKIM key was generated but could not be saved.")
		return
	}
	msg := "DKIM key generated. Publish the DNS record shown below."
	if n, note := s.tryPublishMailDNSCloudflare(r.Context(), domain); n > 0 {
		msg += note
		s.audit(r, "email.dns_auto", domain, "success", fmt.Sprintf("Created %d mail DNS record(s) in Cloudflare", n))
	}
	s.audit(r, "email.dkim", domain, "success", "DKIM key generated for selector mail")
	writeJSON(w, http.StatusOK, map[string]any{"domain": domain, "selector": "mail", "public_key": key, "message": msg})
}

func (s *Server) handleConfigureMailDNS(w http.ResponseWriter, r *http.Request) {
	domain := strings.ToLower(r.PathValue("domain"))
	if _, err := s.store.MailDomainByName(domain); err != nil {
		s.fail(w, http.StatusNotFound, "Mail domain not found.")
		return
	}
	hostname := s.mailHostname()
	if hostname == "" {
		s.fail(w, http.StatusBadRequest, "Deploy the mail server first so VPSDeck knows its hostname.")
		return
	}
	md, _ := s.store.MailDomainByName(domain)
	zd, err := s.store.DomainByName(domain)
	if err != nil {
		s.configureMailDNSCloudflare(w, r, domain, md, hostname)
		return
	}
	recs, _ := s.store.ListDNSRecords(zd.ID)
	reqs := mailDNSRequirements(domain, hostname, md.DKIMSelector, md.DKIMPublicKey, recs, system.PrimaryIPv4(), true)
	created := []string{}
	skipped := []string{}
	for _, req := range reqs {
		if req.Present {
			skipped = append(skipped, req.Name+" "+req.Type+" (already present)")
			continue
		}
		if !req.Manageable || req.Content == "" {
			skipped = append(skipped, req.Name+" "+req.Type+" (manage at your DNS provider)")
			continue
		}
		name, typ, content, ttl, priority, err := integrations.NormalizeDNSRecord(req.Name, req.Type, req.Content, req.TTL, req.Priority)
		if err != nil {
			skipped = append(skipped, req.Name+" "+req.Type+" ("+err.Error()+")")
			continue
		}
		exists, _ := s.store.DNSRecordExists(zd.ID, name, typ, content)
		if exists {
			skipped = append(skipped, req.Name+" "+req.Type+" (already present)")
			continue
		}
		if _, err := s.store.CreateDNSRecord(store.DNSRecord{DomainID: zd.ID, Name: name, Type: typ, Content: content, TTL: ttl, Priority: priority}); err != nil {
			s.fail(w, http.StatusInternalServerError, "Could not add DNS record "+req.Label+".")
			return
		}
		created = append(created, fmt.Sprintf("%s %s", req.Name, req.Type))
	}
	message := "All required mail DNS records already exist in the zone."
	warning := ""
	if len(created) > 0 {
		message = fmt.Sprintf("Added %d DNS record(s) to %s. Apply the zone to publish them.", len(created), domain)
	}
	if len(created) > 0 || len(skipped) > 0 {
		if _, err := s.syncDNS(r.Context()); err != nil {
			warning = err.Error()
		}
	}
	s.audit(r, "email.dns", domain, "success", message)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "created": created, "skipped": skipped, "warning": warning, "message": message})
}

// configureMailDNSCloudflare publishes missing mail DNS records (MX, SPF,
// DMARC, DKIM) into the Cloudflare zone that hosts a mail domain, for domains
// that are not managed by VPSDeck's local BIND DNS.
func (s *Server) configureMailDNSCloudflare(w http.ResponseWriter, r *http.Request, domain string, md store.MailDomain, hostname string) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	cf, zone, records, ok := s.cloudflareMailRecords(ctx, domain)
	if cf == nil {
		if token, _ := s.store.GetSetting(cloudflareTokenKey); strings.TrimSpace(token) != "" {
			s.fail(w, http.StatusBadGateway, "Could not reach Cloudflare to look up the zone for "+domain+".")
			return
		}
		s.fail(w, http.StatusBadRequest, domain+" is not in Domains (VPSDeck's local DNS) and Cloudflare is not connected. Add the domain under Domains first, connect Cloudflare, or create the records shown at your DNS provider.")
		return
	}
	if zone == nil {
		s.fail(w, http.StatusBadRequest, domain+" is not in Domains (VPSDeck's local DNS) and no matching Cloudflare zone was found. Add the domain under Domains first, or create the records shown at your DNS provider.")
		return
	}
	if !ok {
		s.fail(w, http.StatusBadGateway, "Could not list Cloudflare DNS records for "+domain+".")
		return
	}
	reqs := mailDNSRequirements(domain, hostname, md.DKIMSelector, md.DKIMPublicKey, records, system.PrimaryIPv4(), true)
	created := []string{}
	skipped := []string{}
	errs := []string{}
	for _, req := range reqs {
		if req.Present {
			skipped = append(skipped, req.Name+" "+req.Type+" (already present)")
			continue
		}
		if !req.Manageable || req.Content == "" {
			skipped = append(skipped, req.Name+" "+req.Type+" (manage at your DNS provider)")
			continue
		}
		name := req.Name
		if name == "@" || name == "" {
			name = zone.Name
		} else {
			name = name + "." + zone.Name
		}
		rec := integrations.CFRecord{Type: req.Type, Name: name, Content: req.Content, TTL: 1, Proxied: false, Priority: req.Priority}
		if _, cerr := cf.CreateRecord(ctx, zone.ID, rec); cerr != nil {
			errs = append(errs, fmt.Sprintf("%s %s: %v", req.Name, req.Type, cerr))
			continue
		}
		created = append(created, req.Name+" "+req.Type)
	}
	message := "All required mail DNS records already exist in Cloudflare zone " + zone.Name + "."
	if len(created) > 0 {
		message = fmt.Sprintf("Added %d DNS record(s) to Cloudflare zone %s.", len(created), zone.Name)
	}
	if len(errs) > 0 {
		message += fmt.Sprintf(" %d record(s) failed.", len(errs))
	}
	status := "success"
	if len(errs) > 0 && len(created) == 0 {
		status = "failed"
	}
	s.audit(r, "email.dns", domain, status, message)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": len(errs) == 0, "created": created, "skipped": skipped, "errors": errs,
		"provider": "cloudflare", "zone": zone.Name, "message": message,
	})
}

func (s *Server) handleAddMailbox(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Domain      string `json:"domain"`
		LocalPart   string `json:"local_part"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
		QuotaMB     int    `json:"quota_mb"`
	}
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	domain, err := integrations.NormalizeDomain(req.Domain)
	if err != nil {
		s.fail(w, http.StatusBadRequest, "Choose a mail domain first.")
		return
	}
	if _, err := s.store.MailDomainByName(domain); err != nil {
		s.fail(w, http.StatusBadRequest, "Add "+domain+" as a mail domain first.")
		return
	}
	local := strings.ToLower(strings.TrimSpace(req.LocalPart))
	if !integrations.IsValidLocalPart(local) {
		s.fail(w, http.StatusBadRequest, "Mailbox name must use lowercase letters, digits, dot, dash, underscore or plus (up to 64 characters).")
		return
	}
	display := strings.TrimSpace(req.DisplayName)
	if len(display) > 100 {
		s.fail(w, http.StatusBadRequest, "Display name must be 100 characters or fewer.")
		return
	}
	if req.QuotaMB < 0 || req.QuotaMB > 10*1024*1024 {
		s.fail(w, http.StatusBadRequest, "Quota is out of range.")
		return
	}
	generated := false
	if req.Password == "" {
		pw, err := generatePassword(20)
		if err != nil {
			s.fail(w, http.StatusInternalServerError, "Could not generate a password.")
			return
		}
		req.Password = pw
		generated = true
	}
	if len(req.Password) < 8 || len(req.Password) > 128 {
		s.fail(w, http.StatusBadRequest, "Mailbox password must be 8-128 characters.")
		return
	}
	email := local + "@" + domain
	existing, _ := s.store.ListMailboxes()
	for _, mb := range existing {
		if strings.EqualFold(mb.Email, email) {
			s.fail(w, http.StatusConflict, email+" already exists.")
			return
		}
	}
	if err := s.mail.AddMailbox(r.Context(), email, req.Password, req.QuotaMB); err != nil {
		s.audit(r, "email.mailbox.add", email, "failed", err.Error())
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	mb, err := s.store.CreateMailbox(store.Mailbox{Email: email, Domain: domain, LocalPart: local, DisplayName: display, QuotaMB: req.QuotaMB})
	if err != nil {
		_ = s.mail.DeleteMailbox(r.Context(), email)
		s.fail(w, http.StatusInternalServerError, "Mailbox was created in Docker Mailserver but could not be saved in VPSDeck.")
		return
	}
	s.audit(r, "email.mailbox.add", email, "success", "Mailbox created")
	writeJSON(w, http.StatusCreated, map[string]any{
		"mailbox": mb, "password": req.Password, "generated": generated,
		"message": "Mailbox created. Copy the password now; it is not stored by VPSDeck.",
	})
}

func (s *Server) handleDeleteMailbox(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusBadRequest, "Invalid mailbox id.")
		return
	}
	mb, err := s.store.MailboxByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Mailbox not found.")
		return
	}
	if err := s.mail.DeleteMailbox(r.Context(), mb.Email); err != nil {
		s.audit(r, "email.mailbox.delete", mb.Email, "failed", err.Error())
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.DeleteMailbox(id); err != nil {
		s.fail(w, http.StatusInternalServerError, "Mailbox was deleted from the mail server but its VPSDeck record could not be removed.")
		return
	}
	s.audit(r, "email.mailbox.delete", mb.Email, "success", "Mailbox and stored mail deleted")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": mb.Email + " was deleted."})
}

func (s *Server) handleMailboxPassword(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusBadRequest, "Invalid mailbox id.")
		return
	}
	mb, err := s.store.MailboxByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Mailbox not found.")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	generated := false
	if req.Password == "" {
		pw, err := generatePassword(20)
		if err != nil {
			s.fail(w, http.StatusInternalServerError, "Could not generate a password.")
			return
		}
		req.Password = pw
		generated = true
	}
	if len(req.Password) < 8 || len(req.Password) > 128 {
		s.fail(w, http.StatusBadRequest, "Mailbox password must be 8-128 characters.")
		return
	}
	if err := s.mail.UpdateMailboxPassword(r.Context(), mb.Email, req.Password); err != nil {
		s.audit(r, "email.mailbox.password", mb.Email, "failed", err.Error())
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "email.mailbox.password", mb.Email, "success", "Mailbox password changed")
	writeJSON(w, http.StatusOK, map[string]any{"password": req.Password, "generated": generated, "message": "Password updated. Copy it now; it is not stored by VPSDeck."})
}

func (s *Server) handleMailboxQuota(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusBadRequest, "Invalid mailbox id.")
		return
	}
	mb, err := s.store.MailboxByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Mailbox not found.")
		return
	}
	var req struct {
		QuotaMB int `json:"quota_mb"`
	}
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.QuotaMB < 0 || req.QuotaMB > 10*1024*1024 {
		s.fail(w, http.StatusBadRequest, "Quota must be between 0 (unlimited) and 10485760 MB.")
		return
	}
	if err := s.mail.SetMailboxQuota(r.Context(), mb.Email, req.QuotaMB); err != nil {
		s.audit(r, "email.mailbox.quota", mb.Email, "failed", err.Error())
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.UpdateMailboxQuota(mb.ID, req.QuotaMB); err != nil {
		s.fail(w, http.StatusInternalServerError, "Quota changed in Docker Mailserver but could not be saved in VPSDeck.")
		return
	}
	label := "unlimited"
	if req.QuotaMB > 0 {
		label = fmt.Sprintf("%d MB", req.QuotaMB)
	}
	s.audit(r, "email.mailbox.quota", mb.Email, "success", "Mailbox quota set to "+label)
	mb.QuotaMB = req.QuotaMB
	writeJSON(w, http.StatusOK, map[string]any{"mailbox": mb, "message": "Mailbox quota updated to " + label + "."})
}

func (s *Server) handleFlushMailQueue(w http.ResponseWriter, r *http.Request) {
	out, err := s.mail.FlushQueue(r.Context())
	if err != nil {
		s.audit(r, "email.queue", "postfix", "failed", err.Error())
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "email.queue", "postfix", "success", "Mail queue flushed (postqueue -f)")
	msg := "Mail queue flushed."
	if strings.TrimSpace(out) != "" {
		msg = "Mail queue flushed: " + strings.TrimSpace(out)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
}

func (s *Server) handleAddAlias(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Domain      string `json:"domain"`
		Source      string `json:"source"`
		Destination string `json:"destination"`
	}
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	domain, err := integrations.NormalizeDomain(req.Domain)
	if err != nil {
		s.fail(w, http.StatusBadRequest, "Choose a mail domain.")
		return
	}
	if _, err := s.store.MailDomainByName(domain); err != nil {
		s.fail(w, http.StatusBadRequest, "Add "+domain+" as a mail domain first.")
		return
	}
	source := strings.ToLower(strings.TrimSpace(req.Source))
	if source == "" {
		s.fail(w, http.StatusBadRequest, "Enter the alias address.")
		return
	}
	switch {
	case source == "@" || source == "@"+domain:
		source = "@" + domain
	case strings.Contains(source, "@"):
		parts := strings.SplitN(source, "@", 2)
		if parts[1] != domain {
			s.fail(w, http.StatusBadRequest, "The alias source must belong to "+domain+".")
			return
		}
		if !integrations.IsValidLocalPart(parts[0]) {
			s.fail(w, http.StatusBadRequest, "Alias name is not valid.")
			return
		}
		source = parts[0] + "@" + domain
	default:
		if !integrations.IsValidLocalPart(source) {
			s.fail(w, http.StatusBadRequest, "Alias name must use lowercase letters, digits, dot, dash, underscore or plus.")
			return
		}
		source = source + "@" + domain
	}
	dest := strings.ToLower(strings.TrimSpace(req.Destination))
	if !integrations.IsValidEmail(dest) {
		s.fail(w, http.StatusBadRequest, "Enter a valid destination email address.")
		return
	}
	if dest == source {
		s.fail(w, http.StatusBadRequest, "The alias source and destination must be different.")
		return
	}
	if err := s.mail.AddAlias(r.Context(), source, dest); err != nil {
		s.audit(r, "email.alias.add", source, "failed", err.Error())
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	alias, err := s.store.CreateMailAlias(store.MailAlias{Source: source, Destination: dest, Domain: domain})
	if err != nil {
		_ = s.mail.DeleteAlias(r.Context(), source, dest)
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			s.fail(w, http.StatusConflict, "That alias already exists.")
			return
		}
		s.fail(w, http.StatusInternalServerError, "Alias created in Docker Mailserver but could not be saved in VPSDeck.")
		return
	}
	s.audit(r, "email.alias.add", source, "success", "Alias forwards to "+dest)
	writeJSON(w, http.StatusCreated, map[string]any{"alias": alias, "message": "Alias created."})
}

func (s *Server) handleDeleteAlias(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, http.StatusBadRequest, "Invalid alias id.")
		return
	}
	alias, err := s.store.MailAliasByID(id)
	if err != nil {
		s.fail(w, http.StatusNotFound, "Alias not found.")
		return
	}
	if err := s.mail.DeleteAlias(r.Context(), alias.Source, alias.Destination); err != nil {
		s.audit(r, "email.alias.delete", alias.Source, "failed", err.Error())
		s.fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.DeleteMailAlias(id); err != nil {
		s.fail(w, http.StatusInternalServerError, "Alias removed from the mail server but its record could not be removed.")
		return
	}
	s.audit(r, "email.alias.delete", alias.Source, "success", "Alias removed")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Alias removed."})
}
