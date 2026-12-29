package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Version is set at build time with -ldflags "-X .../internal/config.Version=x.y.z".
var Version = "0.47.0"

// Config holds runtime configuration for LibreCP. Every value can be overridden
// with an environment variable so the panel stays easy to deploy and test.
type Config struct {
	Addr             string
	DataDir          string
	WebRoot          string
	Caddyfile        string
	CaddySitesDir    string
	CaddyDataDir     string
	LetsEncryptDir   string
	CertbotBin       string
	CaddyBin         string
	AuthorizedKeys   string
	ZoneDir          string
	DNSConfDir       string
	NamedCheckZone   string
	NamedCheckConf   string
	DockerBin        string
	MailContainer    string
	PHPSocketDir     string
	UpdateAPIURL     string
	MySQLUser        string
	MySQLPassword    string
	MySQLHost        string
	PGOSUser         string
	PGPassword       string
	DryRun           bool
	SecureCookies    bool
	AllowExternalDir bool
}

// Load reads configuration from the environment and applies Debian/Ubuntu defaults.
func Load() Config {
	dataDir := env("LIBRECP_DATA_DIR", "/var/lib/librecp")
	dryRun := envBool("LIBRECP_DRY_RUN", false)
	caddyfile := env("LIBRECP_CADDYFILE", "/etc/caddy/Caddyfile")
	caddySites := env("LIBRECP_CADDY_SITES_DIR", "/etc/caddy/librecp")
	caddyData := env("LIBRECP_CADDY_DATA_DIR", "/var/lib/caddy/.local/share/caddy")
	letsEncrypt := env("LIBRECP_LETSENCRYPT_DIR", "/etc/letsencrypt")
	authorizedKeys := env("LIBRECP_AUTHORIZED_KEYS", "/root/.ssh/authorized_keys")
	zoneDir := env("LIBRECP_DNS_ZONES_DIR", "/var/lib/bind/librecp")
	dnsConfDir := env("LIBRECP_DNS_CONF_DIR", "/etc/bind/librecp")
	if dryRun {
		caddyfile = filepath.Join(dataDir, "generated", "caddy", "Caddyfile")
		caddySites = filepath.Join(dataDir, "generated", "caddy", "sites")
		caddyData = filepath.Join(dataDir, "generated", "caddy", "data")
		letsEncrypt = filepath.Join(dataDir, "generated", "letsencrypt")
		authorizedKeys = filepath.Join(dataDir, "generated", "ssh", "authorized_keys")
		zoneDir = filepath.Join(dataDir, "generated", "bind", "zones")
		dnsConfDir = filepath.Join(dataDir, "generated", "bind", "conf")
	}
	return Config{
		Addr:             env("LIBRECP_ADDR", ":8080"),
		DataDir:          dataDir,
		WebRoot:          filepath.Clean(env("LIBRECP_WEB_ROOT", "/var/www/librecp")),
		Caddyfile:        caddyfile,
		CaddySitesDir:    caddySites,
		CaddyDataDir:     caddyData,
		LetsEncryptDir:   letsEncrypt,
		CertbotBin:       env("LIBRECP_CERTBOT_BIN", "certbot"),
		CaddyBin:         env("LIBRECP_CADDY_BIN", "caddy"),
		AuthorizedKeys:   authorizedKeys,
		ZoneDir:          zoneDir,
		DNSConfDir:       dnsConfDir,
		NamedCheckZone:   env("LIBRECP_NAMED_CHECKZONE", "named-checkzone"),
		NamedCheckConf:   env("LIBRECP_NAMED_CHECKCONF", "named-checkconf"),
		DockerBin:        env("LIBRECP_DOCKER_BIN", "docker"),
		MailContainer:    env("LIBRECP_MAIL_CONTAINER", "librecp-mail"),
		PHPSocketDir:     env("LIBRECP_PHP_SOCKET_DIR", "/run/php"),
		UpdateAPIURL:     env("LIBRECP_UPDATE_API_URL", "https://api.github.com/repos/shafiqnoorzai/librecp/releases/latest"),
		MySQLUser:        env("LIBRECP_MYSQL_USER", "root"),
		MySQLPassword:    os.Getenv("LIBRECP_MYSQL_PASSWORD"),
		MySQLHost:        os.Getenv("LIBRECP_MYSQL_HOST"),
		PGOSUser:         env("LIBRECP_PSQL_OS_USER", "postgres"),
		PGPassword:       os.Getenv("LIBRECP_PG_PASSWORD"),
		DryRun:           dryRun,
		SecureCookies:    envBool("LIBRECP_SECURE_COOKIES", false),
		AllowExternalDir: envBool("LIBRECP_ALLOW_EXTERNAL_ROOTS", false),
	}
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}
