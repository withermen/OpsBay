// Package config loads OpsBay runtime configuration from the environment.
package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime settings for the OpsBay server.
type Config struct {
	// Addr is the listen address, e.g. "0.0.0.0:2082".
	Addr string
	// Port is the TCP port the server listens on.
	Port int
	// DatabaseURL is a PostgreSQL DSN. When empty the server runs with the
	// in-memory repository (ideal for previews, tests and local development).
	DatabaseURL string
	// JWTSecret signs session tokens.
	JWTSecret string
	// TokenTTL is how long an issued session token stays valid.
	TokenTTL time.Duration
	// AdminUsername / AdminPassword seed the initial administrator account.
	AdminUsername string
	AdminPassword string
	// WebDir is the directory containing the built frontend (web/dist).
	WebDir string
	// Version is the application version reported by /health.
	Version string
	// MetricsInterval controls how often host metrics are sampled.
	MetricsInterval time.Duration
	// WebServer holds the guarded web server reload configuration.
	WebServer WebServerConfig
	// FilesRoot is the directory the file manager is jailed to.
	FilesRoot string
	// FilesMaxUploadBytes caps a single uploaded file.
	FilesMaxUploadBytes int64
	// Renewal holds the certificate auto-renewal scheduler configuration.
	Renewal RenewalConfig
	// Cron holds the scheduled-task runner configuration.
	Cron CronConfig
}

// CronConfig configures the in-process cron scheduler.
type CronConfig struct {
	// ExecEnabled gates actually running job commands. Reads always work.
	ExecEnabled bool
	// Tick is how often the scheduler checks for due jobs.
	Tick time.Duration
	// OutputBytes caps each captured stdout/stderr stream.
	OutputBytes int
}

// RenewalConfig configures the certificate auto-renewal scheduler and ACME.
type RenewalConfig struct {
	// Interval is how often the scheduler sweeps certificates. 0 disables it.
	Interval time.Duration
	// WindowDays is how many days before not_after a certificate becomes due.
	WindowDays int
	// ACMEDirectoryURL is the ACME directory (empty disables ACME entirely).
	ACMEDirectoryURL string
	// ACMEContactEmail is the account contact address (optional).
	ACMEContactEmail string
}

// WebServerConfig configures the nginx/caddy config generator and reload hook.
type WebServerConfig struct {
	// ReloadEnabled gates every filesystem write and reload call. Default false.
	ReloadEnabled bool
	// NginxBin / CaddyBin are binary names or absolute paths.
	NginxBin string
	CaddyBin string
	// NginxSitesDir / CaddySitesDir are where generated vhosts are installed.
	NginxSitesDir string
	CaddySitesDir string
}

// Version is the current OpsBay release version.
const Version = "0.1.0"

// Load reads configuration from environment variables, applying safe defaults.
func Load() Config {
	port := envInt("PORT", 2082)
	host := envStr("HOST", "0.0.0.0")

	cfg := Config{
		Port:            port,
		Addr:            host + ":" + strconv.Itoa(port),
		DatabaseURL:     strings.TrimSpace(os.Getenv("DATABASE_URL")),
		JWTSecret:       envStr("OPSBAY_JWT_SECRET", "opsbay-dev-insecure-secret-change-me"),
		TokenTTL:        time.Duration(envInt("OPSBAY_TOKEN_TTL_HOURS", 24)) * time.Hour,
		AdminUsername:   envStr("OPSBAY_ADMIN_USERNAME", "admin"),
		AdminPassword:   envStr("OPSBAY_ADMIN_PASSWORD", "opsbay"),
		WebDir:          envStr("OPSBAY_WEB_DIR", "web/dist"),
		Version:         Version,
		MetricsInterval: time.Duration(envInt("OPSBAY_METRICS_INTERVAL_SECONDS", 5)) * time.Second,
		WebServer: WebServerConfig{
			ReloadEnabled: envBool("OPSBAY_WEBSERVER_RELOAD_ENABLED", false),
			NginxBin:      envStr("OPSBAY_NGINX_BIN", "nginx"),
			CaddyBin:      envStr("OPSBAY_CADDY_BIN", "caddy"),
			NginxSitesDir: envStr("OPSBAY_NGINX_SITES_DIR", "/etc/nginx/conf.d"),
			CaddySitesDir: envStr("OPSBAY_CADDY_SITES_DIR", "/etc/caddy/sites"),
		},
		FilesRoot:           envStr("OPSBAY_FILES_ROOT", "/tmp/opsbay-data/files"),
		FilesMaxUploadBytes: int64(envInt("OPSBAY_FILES_MAX_UPLOAD_MB", 64)) << 20,
		Renewal: RenewalConfig{
			Interval:         time.Duration(envInt("OPSBAY_RENEWAL_INTERVAL_MINUTES", 60)) * time.Minute,
			WindowDays:       envInt("OPSBAY_RENEWAL_WINDOW_DAYS", 30),
			ACMEDirectoryURL: envStr("OPSBAY_ACME_DIRECTORY_URL", ""),
			ACMEContactEmail: envStr("OPSBAY_ACME_CONTACT_EMAIL", ""),
		},
		Cron: CronConfig{
			ExecEnabled: envBool("OPSBAY_CRON_EXEC_ENABLED", true),
			Tick:        time.Duration(envInt("OPSBAY_CRON_TICK_SECONDS", 30)) * time.Second,
			OutputBytes: envInt("OPSBAY_CRON_MAX_OUTPUT_KB", 64) << 10,
		},
	}
	if cfg.MetricsInterval < time.Second {
		cfg.MetricsInterval = time.Second
	}
	return cfg
}

func envStr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// envBool parses a boolean environment variable. Anything other than a
// recognised truthy value leaves the default in place.
func envBool(key string, def bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	switch v {
	case "":
		return def
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}
