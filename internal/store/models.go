package store

// User is a panel administrator.
type User struct {
	ID            int64  `json:"id"`
	Username      string `json:"username"`
	Email         string `json:"email"`
	Name          string `json:"name"`
	PasswordHash  string `json:"-"`
	Role          string `json:"role"`
	CreatedAt     int64  `json:"created_at"`
	LastLoginAt   int64  `json:"last_login_at"`
	TOTPSecret    string `json:"-"`
	TOTPEnabled   bool   `json:"two_factor_enabled"`
	RecoveryCodes string `json:"-"`
}

// Session is an authenticated browser session. Only the token hash is stored.
type Session struct {
	TokenHash string
	UserID    int64
	CSRFToken string
	IP        string
	UserAgent string
	CreatedAt int64
	ExpiresAt int64
	User      User
}

// Activity is one entry in the audit log.
type Activity struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	Action    string `json:"action"`
	Target    string `json:"target"`
	Status    string `json:"status"`
	Detail    string `json:"detail"`
	IP        string `json:"ip"`
	CreatedAt int64  `json:"created_at"`
}

// Domain is a domain name tracked by the panel.
type Domain struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Registrar   string `json:"registrar"`
	ExpiresAt   string `json:"expires_at"`
	Nameservers string `json:"nameservers"`
	Notes       string `json:"notes"`
	RecordCount int    `json:"record_count"`
	SiteCount   int    `json:"site_count"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

// DNSRecord is a record inside a managed zone.
type DNSRecord struct {
	ID        int64  `json:"id"`
	DomainID  int64  `json:"domain_id"`
	Domain    string `json:"domain,omitempty"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Content   string `json:"content"`
	TTL       int    `json:"ttl"`
	Priority  int    `json:"priority"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// Site is a website served by Caddy.
type Site struct {
	ID         int64    `json:"id"`
	Name       string   `json:"name"`
	Domain     string   `json:"domain"`
	Aliases    string   `json:"aliases"`
	Type       string   `json:"type"` // static, php, proxy
	RootPath   string   `json:"root_path"`
	Upstream   string   `json:"upstream"`
	PHPVersion string   `json:"php_version"`
	TLSMode    string   `json:"tls_mode"` // auto, internal, custom, off
	CertFile   string   `json:"cert_file"`
	KeyFile    string   `json:"key_file"`
	Status     string   `json:"status"` // active, disabled
	CreatedAt  int64    `json:"created_at"`
	UpdatedAt  int64    `json:"updated_at"`
	Edge       SiteEdge `json:"edge"`
}

// SiteEdge holds per-website edge controls rendered into the Caddy block.
type SiteEdge struct {
	HSTS           bool           `json:"hsts"`
	HSTSSubdomains bool           `json:"hsts_subdomains"`
	Redirects      []SiteRedirect `json:"redirects"`
	CustomHeaders  []SiteHeader   `json:"custom_headers"`
	StaticCacheTTL int            `json:"static_cache_ttl"`
}

// SiteRedirect is one path redirect rule.
type SiteRedirect struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Status int    `json:"status"`
}

// SiteHeader is one custom response header.
type SiteHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// SiteHealth is the latest HTTP health check result for a website.
type SiteHealth struct {
	SiteID              int64  `json:"site_id"`
	URL                 string `json:"url"`
	OK                  bool   `json:"ok"`
	StatusCode          int    `json:"status_code"`
	LatencyMS           int64  `json:"latency_ms"`
	Error               string `json:"error,omitempty"`
	CheckedAt           int64  `json:"checked_at"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
	LastOKAt            int64  `json:"last_ok_at"`
}

// MailDomain is a domain handled by the bundled Docker Mailserver stack.
type MailDomain struct {
	Domain        string `json:"domain"`
	DKIMSelector  string `json:"dkim_selector"`
	DKIMPublicKey string `json:"dkim_public_key"`
	DKIMCreatedAt int64  `json:"dkim_created_at"`
	CreatedAt     int64  `json:"created_at"`
	MailboxCount  int    `json:"mailbox_count"`
	AliasCount    int    `json:"alias_count"`
}

// Mailbox mirrors an account provisioned in Docker Mailserver.
type Mailbox struct {
	ID          int64  `json:"id"`
	Email       string `json:"email"`
	Domain      string `json:"domain"`
	LocalPart   string `json:"local_part"`
	DisplayName string `json:"display_name"`
	QuotaMB     int    `json:"quota_mb"`
	CreatedAt   int64  `json:"created_at"`
}

// MailAlias is a forwarding address.
type MailAlias struct {
	ID          int64  `json:"id"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Domain      string `json:"domain"`
	CreatedAt   int64  `json:"created_at"`
}

// Backup records one archive or database dump on local disk.
type Backup struct {
	ID           int64  `json:"id"`
	Kind         string `json:"kind"` // panel, site, database
	Target       string `json:"target"`
	Filename     string `json:"filename"`
	Size         int64  `json:"size"`
	Status       string `json:"status"`
	Auto         bool   `json:"auto"`
	OffsiteAt    int64  `json:"offsite_at"`
	OffsiteError string `json:"offsite_error,omitempty"`
	CreatedAt    int64  `json:"created_at"`
}

// APIToken is a bearer credential for automation. Only the SHA-256 hash is stored.
type APIToken struct {
	ID         int64    `json:"id"`
	UserID     int64    `json:"user_id"`
	Name       string   `json:"name"`
	Prefix     string   `json:"prefix"`
	TokenHash  string   `json:"-"`
	Scopes     []string `json:"scopes"`
	CreatedAt  int64    `json:"created_at"`
	LastUsedAt int64    `json:"last_used_at"`
	ExpiresAt  int64    `json:"expires_at"`
}

// CloudflareDNSRecord links a LibreCP website to a DNS record managed in Cloudflare.
type CloudflareDNSRecord struct {
	ID               int64  `json:"id"`
	SiteID           int64  `json:"site_id"`
	ZoneID           string `json:"zone_id"`
	RecordID         string `json:"record_id"`
	Name             string `json:"name"`
	Type             string `json:"type"`
	CreatedByLibreCP bool   `json:"created_by_librecp"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
}

// GitDeploy stores per-website Git deployment configuration and last result.
type GitDeploy struct {
	SiteID         int64  `json:"site_id"`
	RepoURL        string `json:"repo_url"`
	Branch         string `json:"branch"`
	LastCommit     string `json:"last_commit"`
	LastStatus     string `json:"last_status"`
	LastDetail     string `json:"last_detail"`
	LastDeployedAt int64  `json:"last_deployed_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

// GitRelease is a saved snapshot of a website's deployed files, used for rollback.
type GitRelease struct {
	ID        int64  `json:"id"`
	SiteID    int64  `json:"site_id"`
	Commit    string `json:"commit"`
	Branch    string `json:"branch"`
	Kind      string `json:"kind"` // deploy, before_deploy, before_rollback
	Archive   string `json:"archive"`
	Size      int64  `json:"size_bytes"`
	CreatedAt int64  `json:"created_at"`
}

// RemoteServer is another LibreCP instance monitored from this panel.
type RemoteServer struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	URL           string `json:"url"`
	Token         string `json:"-"`
	HasToken      bool   `json:"has_token"`
	CreatedAt     int64  `json:"created_at"`
	LastCheckedAt int64  `json:"last_checked_at"`
	LastStatus    string `json:"last_status"`
	LastVersion   string `json:"last_version"`
	LastDetail    string `json:"last_detail"`
	LastMetrics   string `json:"last_metrics"`
}

// CronJob is one LibreCP-managed cron entry written to /etc/cron.d.
type CronJob struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Schedule  string `json:"schedule"`
	Command   string `json:"command"`
	Enabled   bool   `json:"enabled"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// SitePHPSettings are per-website PHP directives written to .user.ini.
type SitePHPSettings struct {
	SiteID            int64  `json:"site_id"`
	MemoryLimit       string `json:"memory_limit"`
	UploadMaxFilesize string `json:"upload_max_filesize"`
	PostMaxSize       string `json:"post_max_size"`
	MaxExecutionTime  int    `json:"max_execution_time"`
	DisplayErrors     string `json:"display_errors"`
	UpdatedAt         int64  `json:"updated_at"`
}

// BackupSchedule stores the single automatic-backup schedule (row id = 1).
type BackupSchedule struct {
	Enabled          bool   `json:"enabled"`
	Frequency        string `json:"frequency"` // daily or weekly
	Weekday          int    `json:"weekday"`   // 0 = Sunday … 6 = Saturday
	Hour             int    `json:"hour"`
	Minute           int    `json:"minute"`
	KeepDays         int    `json:"keep_days"`
	IncludePanel     bool   `json:"include_panel"`
	IncludeSites     bool   `json:"include_sites"`
	IncludeDatabases bool   `json:"include_databases"`
	LastRunAt        int64  `json:"last_run_at"`
	LastFinishedAt   int64  `json:"last_finished_at"`
	LastStatus       string `json:"last_status"`
	LastDetail       string `json:"last_detail"`
	UpdatedAt        int64  `json:"updated_at"`
}

// AppInstall records one one-click app store installation. Passwords are never
// stored here; they are returned once in the install response.
type AppInstall struct {
	ID        int64  `json:"id"`
	AppID     string `json:"app_id"`
	AppName   string `json:"app_name"`
	Domain    string `json:"domain"`
	SiteID    int64  `json:"site_id"`
	RootPath  string `json:"root_path"`
	DBName    string `json:"db_name,omitempty"`
	DBUser    string `json:"db_user,omitempty"`
	AdminUser string `json:"admin_user,omitempty"`
	AdminPath string `json:"admin_path,omitempty"`
	StackSlug string `json:"stack_slug,omitempty"`
	Status    string `json:"status"`
	Detail    string `json:"detail,omitempty"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}
