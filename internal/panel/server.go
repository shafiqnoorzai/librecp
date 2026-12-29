package panel

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shafiqnoorzai/librecp/internal/config"
	"github.com/shafiqnoorzai/librecp/internal/integrations"
	"github.com/shafiqnoorzai/librecp/internal/store"
	"github.com/shafiqnoorzai/librecp/internal/system"
	"github.com/shafiqnoorzai/librecp/web"
)

const sessionCookie = "librecp_session"

// Server is the HTTP application: it owns routing, sessions and every
// integration used by the handlers.
type Server struct {
	cfg     config.Config
	store   *store.Store
	runner  system.Runner
	metrics *system.Collector
	started time.Time

	caddy  *integrations.Caddy
	bind   *integrations.BIND
	docker *integrations.Docker
	db     *integrations.Database
	mail   *integrations.Mail
	files  *integrations.FileManager

	appHTTP    *http.Client
	appMu      sync.Mutex
	siteHealth *http.Client

	uploadMu      sync.Mutex
	fileURLClient *http.Client

	updateMu      sync.Mutex
	updateAPIURL  string
	updateExe     string
	reexec        func(string) error
	updateDelay   time.Duration
	updateCacheMu sync.Mutex
	updateCache   *integrations.UpdateInfo
	updateCacheAt time.Time

	backupRunMu sync.Mutex
	backupBusy  atomic.Bool
	clock       func() time.Time
	cronFile    string

	opsMu       sync.Mutex
	osUpdateBus atomic.Bool
	workflowBus atomic.Bool

	certRenewTimeout  time.Duration
	certRenewInterval time.Duration

	twofaMu         sync.Mutex
	twofaChallenges map[string]twoFactorChallenge

	notifyHTTP     *http.Client
	notifySMTP     func(integrations.SMTPConfig, string, string) error
	notifyTelegram func(string, string, string, string, *http.Client) error
	telegramAPIURL string
	notifyUsage    func() system.UsageInfo
	notifyServices func(context.Context) []system.Service

	mux    *http.ServeMux
	static fs.FS

	setupMu sync.Mutex
	limiter *rateLimiter
}

// New constructs a Server and registers all routes.
func New(cfg config.Config, st *store.Store, runner system.Runner, metrics *system.Collector) *Server {
	if runner == nil {
		runner = system.LocalRunner{}
	}
	s := &Server{
		cfg:        cfg,
		store:      st,
		runner:     runner,
		metrics:    metrics,
		started:    time.Now(),
		static:     web.Static(),
		limiter:    newRateLimiter(8, 5*time.Minute),
		appHTTP:    &http.Client{Timeout: 8 * time.Minute},
		siteHealth: newSiteHealthClient(),

		updateAPIURL: cfg.UpdateAPIURL,
		reexec:       reexecSelf,
		updateDelay:  600 * time.Millisecond,

		notifyHTTP:     &http.Client{Timeout: 20 * time.Second},
		notifySMTP:     integrations.SendSMTP,
		notifyTelegram: integrations.SendTelegram,
		telegramAPIURL: "https://api.telegram.org",
		notifyUsage:    system.SystemUsage,
		cronFile: func() string {
			if v := strings.TrimSpace(os.Getenv("LIBRECP_CRON_FILE")); v != "" {
				return v
			}
			return defaultCronFile
		}(),
		certRenewTimeout:  45 * time.Second,
		certRenewInterval: 250 * time.Millisecond,
	}
	s.notifyServices = func(ctx context.Context) []system.Service { return system.Services(ctx, s.runner) }
	s.caddy = &integrations.Caddy{Bin: cfg.CaddyBin, Caddyfile: cfg.Caddyfile, SitesDir: cfg.CaddySitesDir, DataDir: cfg.DataDir, DryRun: cfg.DryRun, Runner: runner}
	s.bind = &integrations.BIND{ZoneDir: cfg.ZoneDir, ConfDir: cfg.DNSConfDir, CheckZone: cfg.NamedCheckZone, CheckConf: cfg.NamedCheckConf, DryRun: cfg.DryRun, Runner: runner}
	s.docker = &integrations.Docker{Bin: cfg.DockerBin, DataDir: cfg.DataDir, DryRun: cfg.DryRun, Runner: runner}
	s.db = integrations.NewDatabase(runner)
	s.mail = &integrations.Mail{Container: cfg.MailContainer, DataDir: cfg.DataDir, DryRun: cfg.DryRun, Runner: runner, Docker: s.docker}
	s.files = &integrations.FileManager{}
	s.mux = http.NewServeMux()
	s.routes()
	return s
}

func (s *Server) routes() {
	m := s.mux
	// Public endpoints.
	m.HandleFunc("GET /api/health", s.handleHealth)
	m.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	m.HandleFunc("POST /api/auth/setup", s.handleSetup)
	m.HandleFunc("POST /api/auth/login", s.handleLogin)
	m.HandleFunc("POST /api/auth/logout", s.handleLogout)
	m.Handle("GET /api/auth/me", s.auth(http.HandlerFunc(s.handleMe)))
	m.Handle("POST /api/auth/password", s.auth(http.HandlerFunc(s.handleChangePassword)))
	m.Handle("POST /api/auth/2fa", http.HandlerFunc(s.handleTwoFactorVerify))
	m.Handle("POST /api/auth/2fa/setup-challenge", http.HandlerFunc(s.handleTwoFactorSetupChallenge))
	m.Handle("POST /api/auth/2fa/enable-challenge", http.HandlerFunc(s.handleTwoFactorEnableChallenge))
	m.Handle("PUT /api/auth/2fa/require", s.auth(http.HandlerFunc(s.handleSetTwoFactorRequirement)))
	m.Handle("GET /api/auth/2fa", s.auth(http.HandlerFunc(s.handleGetTwoFactor)))
	m.Handle("POST /api/auth/2fa/setup", s.auth(http.HandlerFunc(s.handleSetupTwoFactor)))
	m.Handle("POST /api/auth/2fa/enable", s.auth(http.HandlerFunc(s.handleEnableTwoFactor)))
	m.Handle("POST /api/auth/2fa/disable", s.auth(http.HandlerFunc(s.handleDisableTwoFactor)))
	m.Handle("PUT /api/auth/profile", s.auth(http.HandlerFunc(s.handleProfile)))
	m.Handle("GET /api/users", s.auth(http.HandlerFunc(s.handleListUsers)))
	m.Handle("POST /api/users", s.auth(http.HandlerFunc(s.handleCreateUser)))
	m.Handle("PUT /api/users/{id}", s.auth(http.HandlerFunc(s.handleUpdateUser)))
	m.Handle("DELETE /api/users/{id}", s.auth(http.HandlerFunc(s.handleDeleteUser)))
	m.Handle("GET /api/tokens", s.auth(http.HandlerFunc(s.handleListTokens)))
	m.Handle("POST /api/tokens", s.auth(http.HandlerFunc(s.handleCreateToken)))
	m.Handle("DELETE /api/tokens/{id}", s.auth(http.HandlerFunc(s.handleDeleteToken)))
	m.Handle("GET /api/sessions", s.auth(http.HandlerFunc(s.handleListSessions)))
	m.Handle("DELETE /api/sessions/{id}", s.auth(http.HandlerFunc(s.handleRevokeSession)))
	m.Handle("POST /api/sessions/revoke-others", s.auth(http.HandlerFunc(s.handleRevokeOtherSessions)))

	m.Handle("GET /api/dashboard", s.auth(http.HandlerFunc(s.handleDashboard)))
	m.Handle("GET /api/server", s.auth(http.HandlerFunc(s.handleServerPage)))
	m.Handle("POST /api/server/restart-panel", s.auth(http.HandlerFunc(s.handleRestartPanel)))
	m.Handle("POST /api/server/reboot", s.auth(http.HandlerFunc(s.handleServerReboot)))
	m.Handle("POST /api/server/services/{name}/{action}", s.auth(http.HandlerFunc(s.handleServiceAction)))
	m.Handle("GET /api/settings", s.auth(http.HandlerFunc(s.handleSettings)))
	m.Handle("GET /api/activity", s.auth(http.HandlerFunc(s.handleActivity)))

	m.Handle("GET /api/sites", s.auth(http.HandlerFunc(s.handleListSites)))
	m.Handle("POST /api/sites", s.auth(http.HandlerFunc(s.handleCreateSite)))
	m.Handle("PUT /api/sites/{id}", s.auth(http.HandlerFunc(s.handleUpdateSite)))
	m.Handle("DELETE /api/sites/{id}", s.auth(http.HandlerFunc(s.handleDeleteSite)))
	m.Handle("GET /api/sites/{id}/config", s.auth(http.HandlerFunc(s.handleSiteConfig)))
	m.Handle("GET /api/sites/{id}/dns-check", s.auth(http.HandlerFunc(s.handleSiteDNSCheck)))
	m.Handle("GET /api/sites/{id}/php-settings", s.auth(http.HandlerFunc(s.handleGetPHPSettings)))
	m.Handle("PUT /api/sites/{id}/php-settings", s.auth(http.HandlerFunc(s.handleUpdatePHPSettings)))
	m.Handle("GET /api/sites/{id}/edge", s.auth(http.HandlerFunc(s.handleGetSiteEdge)))
	m.Handle("PUT /api/sites/{id}/edge", s.auth(http.HandlerFunc(s.handleUpdateSiteEdge)))
	m.Handle("GET /api/cron", s.auth(http.HandlerFunc(s.handleListCron)))
	m.Handle("POST /api/cron", s.auth(http.HandlerFunc(s.handleCreateCron)))
	m.Handle("PUT /api/cron/{id}", s.auth(http.HandlerFunc(s.handleUpdateCron)))
	m.Handle("DELETE /api/cron/{id}", s.auth(http.HandlerFunc(s.handleDeleteCron)))
	m.Handle("GET /api/cloudflare", s.auth(http.HandlerFunc(s.handleGetCloudflare)))
	m.Handle("PUT /api/cloudflare", s.auth(http.HandlerFunc(s.handleUpdateCloudflare)))
	m.Handle("GET /api/cloudflare/zones/{zone}/records", s.auth(http.HandlerFunc(s.handleCloudflareRecords)))
	m.Handle("POST /api/cloudflare/zones/{zone}/records", s.auth(http.HandlerFunc(s.handleCloudflareCreateRecord)))
	m.Handle("PUT /api/cloudflare/zones/{zone}/records/{record}", s.auth(http.HandlerFunc(s.handleCloudflareUpdateRecord)))
	m.Handle("DELETE /api/cloudflare/zones/{zone}/records/{record}", s.auth(http.HandlerFunc(s.handleCloudflareDeleteRecord)))
	m.Handle("GET /api/cloudflare/zones/{zone}/tls", s.auth(http.HandlerFunc(s.handleCloudflareGetTLS)))
	m.Handle("PUT /api/cloudflare/zones/{zone}/tls", s.auth(http.HandlerFunc(s.handleCloudflareSetTLS)))
	m.Handle("POST /api/cloudflare/sync-sites", s.auth(http.HandlerFunc(s.handleCloudflareSyncSites)))
	m.Handle("GET /api/cloudflare/site-check", s.auth(http.HandlerFunc(s.handleCloudflareSiteCheck)))
	m.Handle("GET /api/sites/{id}/git", s.auth(http.HandlerFunc(s.handleGetGitDeploy)))
	m.Handle("PUT /api/sites/{id}/git", s.auth(http.HandlerFunc(s.handleUpdateGitDeploy)))
	m.Handle("POST /api/sites/{id}/git/deploy", s.auth(http.HandlerFunc(s.handleDeployGit)))
	m.Handle("GET /api/sites/{id}/git/releases", s.auth(http.HandlerFunc(s.handleListGitReleases)))
	m.Handle("POST /api/sites/{id}/git/rollback", s.auth(http.HandlerFunc(s.handleRollbackGit)))
	m.Handle("GET /api/remote-servers", s.auth(http.HandlerFunc(s.handleListRemoteServers)))
	m.Handle("POST /api/remote-servers", s.auth(http.HandlerFunc(s.handleCreateRemoteServer)))
	m.Handle("PUT /api/remote-servers/{id}", s.auth(http.HandlerFunc(s.handleUpdateRemoteServer)))
	m.Handle("DELETE /api/remote-servers/{id}", s.auth(http.HandlerFunc(s.handleDeleteRemoteServer)))
	m.Handle("POST /api/remote-servers/check-all", s.auth(http.HandlerFunc(s.handleCheckAllRemoteServers)))
	m.Handle("POST /api/remote-servers/{id}/check", s.auth(http.HandlerFunc(s.handleCheckRemoteServer)))
	m.Handle("GET /api/mail/deliverability", s.auth(http.HandlerFunc(s.handleDeliverability)))
	m.Handle("GET /api/cloud-providers", s.auth(http.HandlerFunc(s.handleListCloudProviders)))
	m.Handle("PUT /api/cloud-providers/{provider}", s.auth(http.HandlerFunc(s.handleUpdateCloudProvider)))
	m.Handle("POST /api/cloud-providers/{provider}/servers/{id}/action", s.auth(http.HandlerFunc(s.handleCloudServerAction)))
	m.Handle("GET /api/cloud-providers/{provider}/options", s.auth(http.HandlerFunc(s.handleCloudProviderOptions)))
	m.Handle("POST /api/cloud-providers/{provider}/servers", s.auth(http.HandlerFunc(s.handleCloudCreateServer)))
	m.Handle("POST /api/cloud-providers/{provider}/ssh-keys", s.auth(http.HandlerFunc(s.handleCloudAddSSHKey)))
	m.Handle("DELETE /api/cloud-providers/{provider}/servers/{id}", s.auth(http.HandlerFunc(s.handleCloudDeleteServer)))
	m.Handle("POST /api/sites/apply", s.auth(http.HandlerFunc(s.handleApplySites)))
	m.Handle("POST /api/sites/health/check", s.auth(http.HandlerFunc(s.handleCheckSitesHealth)))
	m.Handle("GET /api/php", s.auth(http.HandlerFunc(s.handlePHPInfo)))
	m.Handle("GET /api/certificates", s.auth(http.HandlerFunc(s.handleListCertificates)))
	m.Handle("POST /api/certificates/renew", s.auth(http.HandlerFunc(s.handleRenewCertificate)))
	m.Handle("POST /api/certificates/cleanup", s.auth(http.HandlerFunc(s.handleCleanupCertificates)))

	m.Handle("GET /api/apps", s.auth(http.HandlerFunc(s.handleApps)))
	m.Handle("POST /api/apps/install", s.auth(http.HandlerFunc(s.handleInstallApp)))
	m.Handle("POST /api/apps/installed/{id}/update", s.auth(http.HandlerFunc(s.handleAppUpdate)))
	m.Handle("POST /api/apps/installed/{id}/restart", s.auth(http.HandlerFunc(s.handleAppRestart)))
	m.Handle("GET /api/apps/installed/{id}/logs", s.auth(http.HandlerFunc(s.handleAppLogs)))

	m.Handle("GET /api/update/check", s.auth(http.HandlerFunc(s.handleUpdateCheck)))
	m.Handle("POST /api/update/apply", s.auth(http.HandlerFunc(s.handleUpdateApply)))

	m.Handle("GET /api/domains", s.auth(http.HandlerFunc(s.handleListDomains)))
	m.Handle("POST /api/domains", s.auth(http.HandlerFunc(s.handleCreateDomain)))
	m.Handle("PUT /api/domains/{id}", s.auth(http.HandlerFunc(s.handleUpdateDomain)))
	m.Handle("DELETE /api/domains/{id}", s.auth(http.HandlerFunc(s.handleDeleteDomain)))

	m.Handle("GET /api/dns", s.auth(http.HandlerFunc(s.handleListDNS)))
	m.Handle("POST /api/dns/{domain}/records", s.auth(http.HandlerFunc(s.handleCreateDNSRecord)))
	m.Handle("PUT /api/dns/records/{id}", s.auth(http.HandlerFunc(s.handleUpdateDNSRecord)))
	m.Handle("DELETE /api/dns/records/{id}", s.auth(http.HandlerFunc(s.handleDeleteDNSRecord)))
	m.Handle("POST /api/dns/apply", s.auth(http.HandlerFunc(s.handleApplyDNS)))
	m.Handle("GET /api/dns/lookup", s.auth(http.HandlerFunc(s.handleDNSLookup)))
	m.Handle("GET /api/dns/{domain}/export", s.auth(http.HandlerFunc(s.handleDNSExport)))

	m.Handle("GET /api/docker", s.auth(http.HandlerFunc(s.handleDockerOverview)))
	m.Handle("POST /api/docker/containers", s.auth(http.HandlerFunc(s.handleCreateContainer)))
	m.Handle("DELETE /api/docker/containers/{ref}", s.auth(http.HandlerFunc(s.handleRemoveContainer)))
	m.Handle("GET /api/docker/containers/{ref}", s.auth(http.HandlerFunc(s.handleInspectContainer)))
	m.Handle("GET /api/docker/containers/{ref}/logs", s.auth(http.HandlerFunc(s.handleContainerLogs)))
	m.Handle("POST /api/docker/containers/{ref}/action", s.auth(http.HandlerFunc(s.handleContainerAction)))
	m.Handle("POST /api/docker/images/pull", s.auth(http.HandlerFunc(s.handlePullImage)))
	m.Handle("DELETE /api/docker/images/{ref...}", s.auth(http.HandlerFunc(s.handleRemoveImage)))
	m.Handle("POST /api/docker/volumes", s.auth(http.HandlerFunc(s.handleCreateVolume)))
	m.Handle("DELETE /api/docker/volumes/{name}", s.auth(http.HandlerFunc(s.handleRemoveVolume)))
	m.Handle("POST /api/docker/networks", s.auth(http.HandlerFunc(s.handleCreateNetwork)))
	m.Handle("DELETE /api/docker/networks/{id}", s.auth(http.HandlerFunc(s.handleRemoveNetwork)))
	m.Handle("POST /api/docker/compose", s.auth(http.HandlerFunc(s.handleDeployCompose)))
	m.Handle("GET /api/docker/compose/{slug}", s.auth(http.HandlerFunc(s.handleGetCompose)))
	m.Handle("DELETE /api/docker/compose/{slug}", s.auth(http.HandlerFunc(s.handleDeleteCompose)))
	m.Handle("POST /api/docker/compose/{slug}/action", s.auth(http.HandlerFunc(s.handleComposeAction)))

	m.Handle("GET /api/databases", s.auth(http.HandlerFunc(s.handleDatabasesOverview)))
	m.Handle("POST /api/databases", s.auth(http.HandlerFunc(s.handleCreateDatabase)))
	m.Handle("POST /api/databases/query", s.auth(http.HandlerFunc(s.handleDatabaseQuery)))
	m.Handle("DELETE /api/databases/{engine}/{name}", s.auth(http.HandlerFunc(s.handleDropDatabase)))
	m.Handle("POST /api/databases/{engine}/users/{user}/password", s.auth(http.HandlerFunc(s.handleResetDBPassword)))
	m.Handle("DELETE /api/databases/{engine}/users/{user}", s.auth(http.HandlerFunc(s.handleDropDBUser)))
	m.Handle("POST /api/databases/{engine}/{name}/backup", s.auth(http.HandlerFunc(s.handleBackupDatabase)))

	m.Handle("GET /api/email", s.auth(http.HandlerFunc(s.handleEmailOverview)))
	m.Handle("POST /api/email/deploy", s.auth(http.HandlerFunc(s.handleDeployMail)))
	m.Handle("POST /api/email/domains", s.auth(http.HandlerFunc(s.handleAddMailDomain)))
	m.Handle("DELETE /api/email/domains/{domain}", s.auth(http.HandlerFunc(s.handleDeleteMailDomain)))
	m.Handle("POST /api/email/domains/{domain}/dkim", s.auth(http.HandlerFunc(s.handleGenerateDKIM)))
	m.Handle("POST /api/email/domains/{domain}/dns", s.auth(http.HandlerFunc(s.handleConfigureMailDNS)))
	m.Handle("POST /api/email/mailboxes", s.auth(http.HandlerFunc(s.handleAddMailbox)))
	m.Handle("DELETE /api/email/mailboxes/{id}", s.auth(http.HandlerFunc(s.handleDeleteMailbox)))
	m.Handle("POST /api/email/mailboxes/{id}/password", s.auth(http.HandlerFunc(s.handleMailboxPassword)))
	m.Handle("PUT /api/email/mailboxes/{id}/quota", s.auth(http.HandlerFunc(s.handleMailboxQuota)))
	m.Handle("POST /api/email/queue/flush", s.auth(http.HandlerFunc(s.handleFlushMailQueue)))
	m.Handle("POST /api/email/aliases", s.auth(http.HandlerFunc(s.handleAddAlias)))
	m.Handle("DELETE /api/email/aliases/{id}", s.auth(http.HandlerFunc(s.handleDeleteAlias)))

	m.Handle("GET /api/backups", s.auth(http.HandlerFunc(s.handleListBackups)))
	m.Handle("POST /api/backups", s.auth(http.HandlerFunc(s.handleCreateBackup)))
	m.Handle("GET /api/backups/{id}/download", s.auth(http.HandlerFunc(s.handleDownloadBackup)))
	m.Handle("DELETE /api/backups/{id}", s.auth(http.HandlerFunc(s.handleDeleteBackup)))

	m.Handle("GET /api/files/roots", s.auth(http.HandlerFunc(s.handleFileRoots)))
	m.Handle("GET /api/files", s.auth(http.HandlerFunc(s.handleFileList)))
	m.Handle("GET /api/files/read", s.auth(http.HandlerFunc(s.handleFileRead)))
	m.Handle("PUT /api/files/write", s.auth(http.HandlerFunc(s.handleFileWrite)))
	m.Handle("POST /api/files/mkdir", s.auth(http.HandlerFunc(s.handleFileMkdir)))
	m.Handle("POST /api/files/rename", s.auth(http.HandlerFunc(s.handleFileRename)))
	m.Handle("DELETE /api/files", s.auth(http.HandlerFunc(s.handleFileDelete)))
	m.Handle("POST /api/files/upload", s.auth(http.HandlerFunc(s.handleFileUpload)))
	m.Handle("POST /api/files/upload/init", s.auth(http.HandlerFunc(s.handleFileUploadInit)))
	m.Handle("PUT /api/files/upload/chunk", s.auth(http.HandlerFunc(s.handleFileUploadChunk)))
	m.Handle("POST /api/files/upload/complete", s.auth(http.HandlerFunc(s.handleFileUploadComplete)))
	m.Handle("DELETE /api/files/upload", s.auth(http.HandlerFunc(s.handleFileUploadAbort)))
	m.Handle("POST /api/files/upload-url", s.auth(http.HandlerFunc(s.handleFileUploadURL)))
	m.Handle("POST /api/files/extract", s.auth(http.HandlerFunc(s.handleFileExtract)))
	m.Handle("GET /api/files/download", s.auth(http.HandlerFunc(s.handleFileDownload)))

	m.Handle("GET /api/backups/schedule", s.auth(http.HandlerFunc(s.handleGetBackupSchedule)))
	m.Handle("PUT /api/backups/schedule", s.auth(http.HandlerFunc(s.handleUpdateBackupSchedule)))
	m.Handle("POST /api/backups/schedule/run", s.auth(http.HandlerFunc(s.handleRunBackupScheduleNow)))
	m.Handle("POST /api/backups/{id}/restore", s.auth(http.HandlerFunc(s.handleRestoreBackup)))
	m.Handle("GET /api/backups/offsite", s.auth(http.HandlerFunc(s.handleGetOffsiteBackups)))
	m.Handle("PUT /api/backups/offsite", s.auth(http.HandlerFunc(s.handleUpdateOffsiteBackups)))
	m.Handle("POST /api/backups/offsite/test", s.auth(http.HandlerFunc(s.handleTestOffsiteBackups)))
	m.Handle("POST /api/backups/offsite/run", s.auth(http.HandlerFunc(s.handleRunOffsiteBackups)))
	m.Handle("GET /api/backups/offsite/files", s.auth(http.HandlerFunc(s.handleOffsiteListFiles)))
	m.Handle("GET /api/backups/offsite/download", s.auth(http.HandlerFunc(s.handleOffsiteDownloadFile)))
	m.Handle("POST /api/backups/offsite/restore", s.auth(http.HandlerFunc(s.handleOffsiteRestoreFile)))

	m.Handle("GET /api/notifications", s.auth(http.HandlerFunc(s.handleGetNotifications)))
	m.Handle("PUT /api/notifications", s.auth(http.HandlerFunc(s.handleUpdateNotifications)))
	m.Handle("POST /api/notifications/test", s.auth(http.HandlerFunc(s.handleTestNotification)))
	m.Handle("POST /api/cache/clear", s.auth(http.HandlerFunc(s.handleClearCache)))
	m.Handle("GET /api/security", s.auth(http.HandlerFunc(s.handleSecurityStatus)))
	m.Handle("POST /api/security/firewall/allow", s.auth(http.HandlerFunc(s.handleFirewallAllow)))
	m.Handle("DELETE /api/security/firewall/rule", s.auth(http.HandlerFunc(s.handleFirewallDelete)))
	m.Handle("POST /api/security/firewall/enable", s.auth(http.HandlerFunc(s.handleFirewallEnable)))
	m.Handle("POST /api/security/firewall/disable", s.auth(http.HandlerFunc(s.handleFirewallDisable)))
	m.Handle("POST /api/security/fail2ban/unban", s.auth(http.HandlerFunc(s.handleFail2banUnban)))
	m.Handle("PUT /api/security/ssh", s.auth(http.HandlerFunc(s.handleSSHHardening)))
	m.Handle("GET /api/security/ssh-keys", s.auth(http.HandlerFunc(s.handleListSSHKeys)))
	m.Handle("POST /api/security/ssh-keys", s.auth(http.HandlerFunc(s.handleAddSSHKey)))
	m.Handle("DELETE /api/security/ssh-keys/{id}", s.auth(http.HandlerFunc(s.handleDeleteSSHKey)))
	m.Handle("GET /api/logs", s.auth(http.HandlerFunc(s.handleLogs)))

	// ---- Operations pack: monitors, incidents, status pages ----
	m.Handle("GET /api/monitors", s.auth(http.HandlerFunc(s.handleListMonitors)))
	m.Handle("POST /api/monitors", s.auth(http.HandlerFunc(s.handleCreateMonitor)))
	m.Handle("GET /api/monitors/{id}", s.auth(http.HandlerFunc(s.handleGetMonitor)))
	m.Handle("PUT /api/monitors/{id}", s.auth(http.HandlerFunc(s.handleUpdateMonitor)))
	m.Handle("DELETE /api/monitors/{id}", s.auth(http.HandlerFunc(s.handleDeleteMonitor)))
	m.Handle("POST /api/monitors/{id}/check", s.auth(http.HandlerFunc(s.handleCheckMonitorNow)))
	m.Handle("GET /api/incidents", s.auth(http.HandlerFunc(s.handleListIncidents)))
	m.Handle("POST /api/incidents", s.auth(http.HandlerFunc(s.handleCreateIncident)))
	m.Handle("PUT /api/incidents/{id}", s.auth(http.HandlerFunc(s.handleUpdateIncident)))
	m.Handle("DELETE /api/incidents/{id}", s.auth(http.HandlerFunc(s.handleDeleteIncident)))
	m.Handle("GET /api/status-pages", s.auth(http.HandlerFunc(s.handleListStatusPages)))
	m.Handle("POST /api/status-pages", s.auth(http.HandlerFunc(s.handleCreateStatusPage)))
	m.Handle("PUT /api/status-pages/{id}", s.auth(http.HandlerFunc(s.handleUpdateStatusPage)))
	m.Handle("DELETE /api/status-pages/{id}", s.auth(http.HandlerFunc(s.handleDeleteStatusPage)))
	m.Handle("PUT /api/status-pages/{id}/items", s.auth(http.HandlerFunc(s.handleSetStatusPageItems)))
	// Public status pages (no session required for public pages).
	m.HandleFunc("GET /status/{slug}", s.handlePublicStatus)
	m.HandleFunc("GET /status/{slug}/badge.svg", s.handlePublicStatusBadge)

	// ---- Operations pack: log archive ----
	m.Handle("GET /api/log-archive", s.auth(http.HandlerFunc(s.handleLogArchive)))
	m.Handle("POST /api/log-archive/collect", s.auth(http.HandlerFunc(s.handleLogArchiveCollect)))
	m.Handle("POST /api/log-archive/delete", s.auth(http.HandlerFunc(s.handleLogArchiveDelete)))
	m.Handle("GET /api/log-archive/settings", s.auth(http.HandlerFunc(s.handleLogArchiveSettings)))
	m.Handle("PUT /api/log-archive/settings", s.auth(http.HandlerFunc(s.handleLogArchiveSettings)))

	// ---- Operations pack: OS updates ----
	m.Handle("GET /api/os-updates", s.auth(http.HandlerFunc(s.handleGetOSUpdates)))
	m.Handle("POST /api/os-updates/check", s.auth(http.HandlerFunc(s.handleCheckOSUpdates)))
	m.Handle("POST /api/os-updates/install", s.auth(http.HandlerFunc(s.handleInstallOSUpdates)))
	m.Handle("POST /api/os-updates/hold", s.auth(http.HandlerFunc(s.handleHoldOSUpdates)))
	m.Handle("GET /api/os-updates/settings", s.auth(http.HandlerFunc(s.handleOSUpdateSettings)))
	m.Handle("PUT /api/os-updates/settings", s.auth(http.HandlerFunc(s.handleOSUpdateSettings)))

	// ---- Operations pack: workflows ----
	m.Handle("GET /api/workflows", s.auth(http.HandlerFunc(s.handleListWorkflows)))
	m.Handle("POST /api/workflows", s.auth(http.HandlerFunc(s.handleCreateWorkflow)))
	m.Handle("PUT /api/workflows/{id}", s.auth(http.HandlerFunc(s.handleUpdateWorkflow)))
	m.Handle("DELETE /api/workflows/{id}", s.auth(http.HandlerFunc(s.handleDeleteWorkflow)))
	m.Handle("POST /api/workflows/{id}/run", s.auth(http.HandlerFunc(s.handleRunWorkflow)))
	m.Handle("GET /api/workflows/{id}/runs", s.auth(http.HandlerFunc(s.handleListWorkflowRuns)))
	m.Handle("GET /api/workflow-runs/{id}", s.auth(http.HandlerFunc(s.handleGetWorkflowRun)))
	m.HandleFunc("POST /api/workflow-hooks/{token}", s.handleWorkflowWebhook)

	// ---- Operations pack: backup retention + destinations ----
	m.Handle("GET /api/backups/retention", s.auth(http.HandlerFunc(s.handleGetBackupRetention)))
	m.Handle("PUT /api/backups/retention", s.auth(http.HandlerFunc(s.handleUpdateBackupRetention)))
	m.Handle("GET /api/backups/destinations", s.auth(http.HandlerFunc(s.handleBackupDestinations)))

	m.HandleFunc("/", s.handleStatic)
}

// Handler wraps the router with recovery and response hardening.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("panic: %v (%s %s)", rec, r.Method, r.URL.Path)
				writeError(w, http.StatusInternalServerError, "Something went wrong while handling the request.")
			}
		}()
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		s.mux.ServeHTTP(w, r)
	})
}

// ---------- static files ----------

var staticJSImportRe = regexp.MustCompile(`(from\s+["'])(\.{1,2}/[^"']+\.js)(["'])`)

// versionStaticAsset rewrites index.html asset URLs and ES module imports with
// the current release version. This busts browser/Cloudflare caches on every
// update (important for mobile browsers such as iOS Chrome) without manual
// cache-busting edits in the source tree.
func versionStaticAsset(name string, data []byte, version string) []byte {
	if version == "" {
		version = "dev"
	}
	ext := path.Ext(name)
	switch {
	case ext == ".html":
		s := string(data)
		s = strings.ReplaceAll(s, `"/app.js"`, `"/app.js?v=`+version+`"`)
		s = strings.ReplaceAll(s, `"/app.css"`, `"/app.css?v=`+version+`"`)
		return []byte(s)
	case ext == ".js":
		return staticJSImportRe.ReplaceAll(data, []byte("${1}${2}?v="+version+"${3}"))
	}
	return data
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "API endpoint not found")
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" || name == "." {
		name = "index.html"
	}
	if strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(s.static, name)
	if err != nil {
		// Unknown paths without an extension fall back to the SPA shell.
		if path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		data, err = fs.ReadFile(s.static, "index.html")
		if err != nil {
			http.Error(w, "frontend not embedded", http.StatusInternalServerError)
			return
		}
		name = "index.html"
	}
	data = versionStaticAsset(name, data, config.Version)
	ext := path.Ext(name)
	ctype := mime.TypeByExtension(ext)
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	// Frontend assets always revalidate (with ETag); never cache them stale.
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("Cache-Control", "no-cache, must-revalidate")
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Type", ctype)
	if inm := r.Header.Get("If-None-Match"); inm != "" && (inm == etag || strings.Contains(inm, etag)) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

// ---------- response helpers ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func (s *Server) fail(w http.ResponseWriter, status int, msg string) {
	writeError(w, status, msg)
}

func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("request body is required")
	}
	ct := r.Header.Get("Content-Type")
	if ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		return errors.New("Content-Type must be application/json")
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("request body is required")
		}
		return fmt.Errorf("invalid JSON: %v", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

func (s *Server) jsonOK(w http.ResponseWriter, v any) { writeJSON(w, http.StatusOK, v) }

func (s *Server) jsonCreated(w http.ResponseWriter, v any) {
	writeJSON(w, http.StatusCreated, v)
}

// trustedLocalProxy reports whether the immediate peer is loopback. LibreCP's
// installer places Caddy on the same host and proxies to 127.0.0.1:8080. Forwarded
// headers from any other peer are untrusted and must never control rate limits,
// audit identity, or the Secure cookie attribute.
func trustedLocalProxy(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = strings.Trim(r.RemoteAddr, "[]")
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func clientIP(r *http.Request) string {
	if trustedLocalProxy(r) {
		// Use the right-most address: proxies append the address of their
		// immediate client, whereas the left-most value may be client-supplied.
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
				return ip.String()
			}
		}
		if xr := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); xr != nil {
			return xr.String()
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		if ip := net.ParseIP(host); ip != nil {
			return ip.String()
		}
		return host
	}
	if ip := net.ParseIP(strings.Trim(r.RemoteAddr, "[]")); ip != nil {
		return ip.String()
	}
	return r.RemoteAddr
}

func (s *Server) isHTTPS(r *http.Request) bool {
	if s.cfg.SecureCookies || r.TLS != nil {
		return true
	}
	return trustedLocalProxy(r) && strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func tokensEqual(a, b string) bool {
	if len(a) == 0 || len(b) == 0 || len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *Server) audit(r *http.Request, action, target, status, detail string) {
	sess := sessionFrom(r)
	a := store.Activity{Action: action, Target: target, Status: status, Detail: detail, IP: clientIP(r)}
	if sess != nil {
		a.UserID = sess.User.ID
		a.Username = sess.User.Username
	}
	if err := s.store.AddActivity(a); err != nil {
		log.Printf("audit log: %v", err)
	}
	switch action {
	case "auth.login", "auth.logout", "notifications.test", "notifications.update":
		return
	}
	actor := a.Username
	if actor == "" {
		actor = "system"
	}
	subject := fmt.Sprintf("[LibreCP] %s · %s", action, target)
	body := fmt.Sprintf("Panel event\n\nActor: %s\nAction: %s\nTarget: %s\nStatus: %s\nDetail: %s\nIP: %s\nTime: %s",
		actor, action, target, status, detail, a.IP, time.Now().Format("2006-01-02 15:04:05 MST")) + notificationTrailer()
	s.notifyEvent("panel.event", subject, body)
}

// ---------- rate limiter ----------

const maxRateLimitKeys = 10000

type rateLimiter struct {
	mu        sync.Mutex
	hits      map[string][]time.Time
	max       int
	window    time.Duration
	maxKeys   int
	lastSweep time.Time
}

func newRateLimiter(max int, window time.Duration) *rateLimiter {
	return &rateLimiter{hits: map[string][]time.Time{}, max: max, window: window, maxKeys: maxRateLimitKeys}
}

func (l *rateLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-l.window)

	// Login requests can arrive with many distinct source IPs. Bound the map
	// so spoofed/distributed traffic cannot grow it without limit. Sweep stale
	// keys at most once per minute when the cap is reached.
	if _, exists := l.hits[key]; !exists && len(l.hits) >= l.maxKeys {
		if l.lastSweep.IsZero() || now.Sub(l.lastSweep) >= time.Minute {
			for k, entries := range l.hits {
				kept := entries[:0]
				for _, at := range entries {
					if at.After(cutoff) {
						kept = append(kept, at)
					}
				}
				if len(kept) == 0 {
					delete(l.hits, k)
				} else {
					l.hits[k] = kept
				}
			}
			l.lastSweep = now
		}
		if len(l.hits) >= l.maxKeys {
			return false
		}
	}

	old := l.hits[key]
	kept := old[:0]
	for _, at := range old {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	if len(kept) >= l.max {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	return true
}

func (l *rateLimiter) reset(key string) {
	l.mu.Lock()
	delete(l.hits, key)
	l.mu.Unlock()
}

// context keys for authenticated requests
type ctxKey int

const sessionKey ctxKey = 1

func sessionFrom(r *http.Request) *store.Session {
	sess, _ := r.Context().Value(sessionKey).(*store.Session)
	return sess
}

func withSession(ctx context.Context, sess *store.Session) context.Context {
	return context.WithValue(ctx, sessionKey, sess)
}
