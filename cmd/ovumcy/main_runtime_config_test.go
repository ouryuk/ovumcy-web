package main

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/db"
	"github.com/ovumcy/ovumcy-web/internal/security"
	"github.com/ovumcy/ovumcy-web/internal/services"
)

func TestLoadRuntimeConfigBuildsExpectedSettings(t *testing.T) {
	t.Setenv("SECRET_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("DB_DRIVER", "sqlite")
	t.Setenv("DB_PATH", "data\\custom.db")
	t.Setenv("DATABASE_URL", "")
	t.Setenv("PORT", "9090")
	t.Setenv("DEFAULT_LANGUAGE", "ru")
	t.Setenv("REGISTRATION_MODE", "closed")
	t.Setenv("COOKIE_SECURE", "true")
	t.Setenv("RATE_LIMIT_LOGIN_MAX", "12")
	t.Setenv("RATE_LIMIT_LOGIN_WINDOW", "20m")
	t.Setenv("RATE_LIMIT_FORGOT_PASSWORD_MAX", "9")
	t.Setenv("RATE_LIMIT_FORGOT_PASSWORD_WINDOW", "90m")
	t.Setenv("RATE_LIMIT_API_MAX", "700")
	t.Setenv("RATE_LIMIT_API_WINDOW", "2m")
	t.Setenv("TRUST_PROXY_ENABLED", "true")
	t.Setenv("PROXY_HEADER", "X-Forwarded-For")
	t.Setenv("TRUSTED_PROXIES", "127.0.0.1, ::1")
	t.Setenv(security.CalendarFeedFencePathEnv, "")

	location := time.FixedZone("UTC+3", 3*60*60)
	config, err := loadRuntimeConfig(location)
	if err != nil {
		t.Fatalf("expected valid runtime config, got error: %v", err)
	}

	assertBaseRuntimeConfig(t, config, location)
	assertRateLimitRuntimeConfig(t, config)
	assertProxyRuntimeConfig(t, config)
}

func assertBaseRuntimeConfig(t *testing.T, config runtimeConfig, location *time.Location) {
	t.Helper()

	if config.Location != location {
		t.Fatalf("expected runtime location to be preserved")
	}
	if config.SecretKey != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("expected secret key to be preserved, got %q", config.SecretKey)
	}
	if config.DatabaseConfig.Driver != db.DriverSQLite {
		t.Fatalf("expected sqlite driver, got %q", config.DatabaseConfig.Driver)
	}
	if config.DatabaseConfig.SQLitePath != "data\\custom.db" && config.DatabaseConfig.SQLitePath != "data/custom.db" {
		t.Fatalf("expected sqlite path to be preserved, got %q", config.DatabaseConfig.SQLitePath)
	}
	if config.Port != "9090" {
		t.Fatalf("expected port 9090, got %q", config.Port)
	}
	if config.DefaultLanguage != "ru" {
		t.Fatalf("expected default language ru, got %q", config.DefaultLanguage)
	}
	if config.RegistrationMode != services.RegistrationModeClosed {
		t.Fatalf("expected registration mode closed, got %q", config.RegistrationMode)
	}
	if !config.CookieSecure {
		t.Fatal("expected cookie secure=true")
	}
	if !config.HSTSEnabled {
		t.Fatal("expected HSTS to inherit COOKIE_SECURE=true when HSTS_ENABLED is unset")
	}
	if config.OIDC.Enabled {
		t.Fatal("expected OIDC to remain disabled when env is unset")
	}
}

func assertRateLimitRuntimeConfig(t *testing.T, config runtimeConfig) {
	t.Helper()

	if config.RateLimits.LoginMax != 12 || config.RateLimits.LoginWindow != 20*time.Minute {
		t.Fatalf("unexpected login rate limit settings: %+v", config.RateLimits)
	}
	if config.RateLimits.ForgotPasswordMax != 9 || config.RateLimits.ForgotPasswordWindow != 90*time.Minute {
		t.Fatalf("unexpected forgot-password rate limit settings: %+v", config.RateLimits)
	}
	if config.RateLimits.APIMax != 700 || config.RateLimits.APIWindow != 2*time.Minute {
		t.Fatalf("unexpected api rate limit settings: %+v", config.RateLimits)
	}
}

func assertProxyRuntimeConfig(t *testing.T, config runtimeConfig) {
	t.Helper()

	if !config.Proxy.Enabled {
		t.Fatal("expected proxy settings enabled")
	}
	if config.Proxy.Header != "X-Forwarded-For" {
		t.Fatalf("expected explicit proxy header, got %q", config.Proxy.Header)
	}
	if len(config.Proxy.TrustedProxies) != 2 {
		t.Fatalf("expected two trusted proxies, got %#v", config.Proxy.TrustedProxies)
	}
}

// TestLoadRuntimeConfigDefaultsAuditLogOff locks the privacy-first default:
// when AUDIT_LOG_ENABLED is unset the runtime must NOT emit per-action audit
// logs. This matches SECURITY.md and .env.example, both of which
// state audit logging is off by default. (The api-package audit-flag test
// covers the request path; this one exercises the startup default.)
func TestLoadRuntimeConfigDefaultsAuditLogOff(t *testing.T) {
	minimalRuntimeEnv(t)
	t.Setenv("AUDIT_LOG_ENABLED", "")

	config, err := loadRuntimeConfig(time.UTC)
	if err != nil {
		t.Fatalf("load runtime config: %v", err)
	}
	if config.AuditLogEnabled {
		t.Fatal("AUDIT_LOG_ENABLED must default to false (off by default per SECURITY.md / .env.example)")
	}
}

func TestLoadRuntimeConfigHonorsAuditLogEnabled(t *testing.T) {
	minimalRuntimeEnv(t)
	t.Setenv("AUDIT_LOG_ENABLED", "true")

	config, err := loadRuntimeConfig(time.UTC)
	if err != nil {
		t.Fatalf("load runtime config: %v", err)
	}
	if !config.AuditLogEnabled {
		t.Fatal("AUDIT_LOG_ENABLED=true must enable audit logging")
	}
}

// TestLoadRuntimeConfigDefaultsReminderSchedulerOff locks the HIGH-RISK default:
// the built-in reminder scheduler (an always-on outbound component) ships OFF
// and runs at local hour 9 when its env is unset. This is the instant-rollback
// contract (REMINDER_SCHEDULER_ENABLED=false).
func TestLoadRuntimeConfigDefaultsReminderSchedulerOff(t *testing.T) {
	minimalRuntimeEnv(t)
	t.Setenv("REMINDER_SCHEDULER_ENABLED", "")
	t.Setenv("REMINDER_SCHEDULER_HOUR", "")

	config, err := loadRuntimeConfig(time.UTC)
	if err != nil {
		t.Fatalf("load runtime config: %v", err)
	}
	if config.ReminderScheduler.Enabled {
		t.Fatal("REMINDER_SCHEDULER_ENABLED must default to false (always-on outbound component ships off)")
	}
	if config.ReminderScheduler.Hour != 9 {
		t.Fatalf("REMINDER_SCHEDULER_HOUR must default to 9, got %d", config.ReminderScheduler.Hour)
	}
}

// TestLoadRuntimeConfigHonorsReminderSchedulerSettings covers the enabled path
// and hour override, including hour 0 (midnight) which getEnvInt would have
// rejected — the dedicated range helper must accept it.
func TestLoadRuntimeConfigHonorsReminderSchedulerSettings(t *testing.T) {
	minimalRuntimeEnv(t)
	t.Setenv("REMINDER_SCHEDULER_ENABLED", "true")
	t.Setenv("REMINDER_SCHEDULER_HOUR", "0")

	config, err := loadRuntimeConfig(time.UTC)
	if err != nil {
		t.Fatalf("load runtime config: %v", err)
	}
	if !config.ReminderScheduler.Enabled {
		t.Fatal("REMINDER_SCHEDULER_ENABLED=true must enable the scheduler")
	}
	if config.ReminderScheduler.Hour != 0 {
		t.Fatalf("REMINDER_SCHEDULER_HOUR=0 (midnight) must be accepted, got %d", config.ReminderScheduler.Hour)
	}
}

// TestGetEnvIntInRange pins the helper the scheduler hour needs: it accepts the
// full inclusive range (crucially 0, unlike getEnvInt), and falls back on unset,
// non-numeric, or out-of-range input.
func TestGetEnvIntInRange(t *testing.T) {
	const key = "TEST_ENV_INT_IN_RANGE"
	cases := []struct {
		name  string
		value string
		set   bool
		want  int
	}{
		{name: "unset -> fallback", set: false, want: 9},
		{name: "zero accepted at lower bound", value: "0", set: true, want: 0},
		{name: "max accepted at upper bound", value: "23", set: true, want: 23},
		{name: "mid-range accepted", value: "14", set: true, want: 14},
		{name: "below range -> fallback", value: "-1", set: true, want: 9},
		{name: "above range -> fallback", value: "24", set: true, want: 9},
		{name: "non-numeric -> fallback", value: "noon", set: true, want: 9},
		{name: "blank -> fallback", value: "   ", set: true, want: 9},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.set {
				t.Setenv(key, tc.value)
			} else if err := os.Unsetenv(key); err != nil {
				t.Fatalf("unset %s: %v", key, err)
			}
			if got := getEnvIntInRange(key, 9, 0, 23); got != tc.want {
				t.Fatalf("getEnvIntInRange(%q) = %d, want %d", tc.value, got, tc.want)
			}
		})
	}
}

// TestLogStartupNotesReminderSchedulerOnlyWhenEnabled pins the operator NOTE: the
// always-on outbound scheduler must announce itself (with its local run hour and
// the instant-rollback env) when enabled, and stay silent when off.
func TestLogStartupNotesReminderSchedulerOnlyWhenEnabled(t *testing.T) {
	tests := []struct {
		name     string
		enabled  bool
		hour     int
		wantNote bool
	}{
		{name: "enabled announces the daily outbound pass", enabled: true, hour: 9, wantNote: true},
		{name: "disabled stays silent", enabled: false, hour: 9, wantNote: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			originalWriter := log.Writer()
			defer log.SetOutput(originalWriter)

			var output bytes.Buffer
			log.SetOutput(&output)

			logStartup(runtimeConfig{
				Location:          time.UTC,
				Port:              "9090",
				ReminderScheduler: reminderSchedulerSettings{Enabled: tt.enabled, Hour: tt.hour},
			})

			logLine := output.String()
			if got := strings.Contains(logLine, "NOTE: REMINDER_SCHEDULER_ENABLED=true"); got != tt.wantNote {
				t.Fatalf("scheduler note present = %t, want %t in startup log: %q", got, tt.wantNote, logLine)
			}
			if tt.wantNote && !strings.Contains(logLine, "REMINDER_SCHEDULER_ENABLED=false") {
				t.Fatalf("enabled note must cite the instant-rollback env, got %q", logLine)
			}
		})
	}
}

// TestLoadRuntimeConfigResolvesHSTSSwitch locks the HSTS_ENABLED contract: it
// defaults to COOKIE_SECURE (the historical coupling, zero breaking change) but
// an explicit true/false overrides in either direction, so an operator can run
// secure cookies without pinning HTTPS (or opt into the pin over plain HTTP).
func TestLoadRuntimeConfigResolvesHSTSSwitch(t *testing.T) {
	tests := []struct {
		name         string
		cookieSecure string
		hstsEnabled  string
		want         bool
	}{
		{name: "inherits cookie secure true", cookieSecure: "true", hstsEnabled: "", want: true},
		{name: "inherits cookie secure false", cookieSecure: "false", hstsEnabled: "", want: false},
		{name: "explicit false overrides secure cookies", cookieSecure: "true", hstsEnabled: "false", want: false},
		{name: "explicit true overrides insecure cookies", cookieSecure: "false", hstsEnabled: "true", want: true},
	}

	for _, tt := range tests {

		t.Run(tt.name, func(t *testing.T) {
			minimalRuntimeEnv(t)
			t.Setenv("COOKIE_SECURE", tt.cookieSecure)
			t.Setenv("HSTS_ENABLED", tt.hstsEnabled)

			config, err := loadRuntimeConfig(time.UTC)
			if err != nil {
				t.Fatalf("load runtime config: %v", err)
			}
			if config.HSTSEnabled != tt.want {
				t.Fatalf("HSTSEnabled = %t, want %t (COOKIE_SECURE=%q, HSTS_ENABLED=%q)", config.HSTSEnabled, tt.want, tt.cookieSecure, tt.hstsEnabled)
			}
		})
	}
}

// TestLoadRuntimeConfigGivesCalendarFeedItsOwnBudget pins the split between the
// calendar-feed budget and the /api catch-all. The feed is a cookieless
// unauthenticated polling surface this budget is the only cap on, and reusing
// the API budget — sized for cheap authorized reads — would hand one IP APIMax
// unauthenticated polls per window (plus, on a row minted before migration 032,
// that many residual bcrypts). The assertion is deliberately
// "strictly below APIMax" rather than an exact number, so retuning either budget
// stays free while a silent revert to the shared budget fails.
func TestLoadRuntimeConfigGivesCalendarFeedItsOwnBudget(t *testing.T) {
	t.Run("defaults are independent and the feed is the tighter one", func(t *testing.T) {
		minimalRuntimeEnv(t)

		config, err := loadRuntimeConfig(time.UTC)
		if err != nil {
			t.Fatalf("load runtime config: %v", err)
		}
		if config.RateLimits.CalendarFeedMax >= config.RateLimits.APIMax {
			t.Fatalf("calendar feed budget (%d) must stay strictly below the API budget (%d); a cookieless unauthenticated endpoint cannot inherit the cheap-read budget",
				config.RateLimits.CalendarFeedMax, config.RateLimits.APIMax)
		}
		if config.RateLimits.CalendarFeedMax <= 0 || config.RateLimits.CalendarFeedWindow <= 0 {
			t.Fatalf("calendar feed budget must be positive, got %d / %s",
				config.RateLimits.CalendarFeedMax, config.RateLimits.CalendarFeedWindow)
		}
	})

	t.Run("operator overrides are honored independently of the API budget", func(t *testing.T) {
		minimalRuntimeEnv(t)
		t.Setenv("RATE_LIMIT_API_MAX", "250")
		t.Setenv("RATE_LIMIT_CALENDAR_FEED_MAX", "7")
		t.Setenv("RATE_LIMIT_CALENDAR_FEED_WINDOW", "30s")

		config, err := loadRuntimeConfig(time.UTC)
		if err != nil {
			t.Fatalf("load runtime config: %v", err)
		}
		if config.RateLimits.CalendarFeedMax != 7 {
			t.Fatalf("CalendarFeedMax = %d, want 7", config.RateLimits.CalendarFeedMax)
		}
		if config.RateLimits.CalendarFeedWindow != 30*time.Second {
			t.Fatalf("CalendarFeedWindow = %s, want 30s", config.RateLimits.CalendarFeedWindow)
		}
		if config.RateLimits.APIMax != 250 {
			t.Fatalf("APIMax = %d, want 250 (the feed override must not bleed into the API budget)", config.RateLimits.APIMax)
		}
	})
}
