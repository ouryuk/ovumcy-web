package main

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/ovumcy/ovumcy-web/internal/db"
	"github.com/ovumcy/ovumcy-web/internal/services"
)

func TestResolveSecretKey(t *testing.T) {
	valid := "0123456789abcdef0123456789abcdef"
	t.Run("requires a secret source", func(t *testing.T) {
		t.Setenv("SECRET_KEY", "")
		t.Setenv("SECRET_KEY_FILE", "")
		assertResolveSecretKeyError(t, "SECRET_KEY is required")
	})

	t.Run("rejects insecure placeholder values from environment", func(t *testing.T) {
		t.Setenv("SECRET_KEY_FILE", "")
		t.Setenv("SECRET_KEY", "change_me_in_production")
		assertResolveSecretKeyError(t, "placeholder value")

		t.Setenv("SECRET_KEY", "replace_with_at_least_32_random_characters")
		assertResolveSecretKeyError(t, "placeholder value")
	})

	t.Run("rejects short environment secrets", func(t *testing.T) {
		t.Setenv("SECRET_KEY_FILE", "")
		t.Setenv("SECRET_KEY", "too-short-secret")
		assertResolveSecretKeyError(t, "at least 32 characters")
	})

	t.Run("accepts a valid environment secret", func(t *testing.T) {
		t.Setenv("SECRET_KEY_FILE", "")
		t.Setenv("SECRET_KEY", valid)

		secret, err := resolveSecretKey()
		if err != nil {
			t.Fatalf("expected valid secret, got error: %v", err)
		}
		if secret != valid {
			t.Fatalf("expected %q, got %q", valid, secret)
		}
	})

	t.Run("reads and trims SECRET_KEY_FILE", func(t *testing.T) {
		t.Setenv("SECRET_KEY", "")
		t.Setenv("SECRET_KEY_FILE", writeSecretKeyFile(t, valid+"\n"))

		secret, err := resolveSecretKey()
		if err != nil {
			t.Fatalf("expected valid secret from file, got error: %v", err)
		}
		if secret != valid {
			t.Fatalf("expected %q from file, got %q", valid, secret)
		}
	})

	t.Run("SECRET_KEY takes precedence over SECRET_KEY_FILE", func(t *testing.T) {
		t.Setenv("SECRET_KEY", valid)
		t.Setenv("SECRET_KEY_FILE", filepath.Join(t.TempDir(), "missing-secret.txt"))

		secret, err := resolveSecretKey()
		if err != nil {
			t.Fatalf("expected env secret to win, got error: %v", err)
		}
		if secret != valid {
			t.Fatalf("expected %q from env, got %q", valid, secret)
		}
	})

	t.Run("fails when SECRET_KEY_FILE cannot be read", func(t *testing.T) {
		t.Setenv("SECRET_KEY", "")
		missingPath := filepath.Join(t.TempDir(), "missing-secret.txt")
		t.Setenv("SECRET_KEY_FILE", missingPath)
		assertResolveSecretKeyError(t, "failed to read SECRET_KEY_FILE")
		assertResolveSecretKeyError(t, missingPath)
	})

	t.Run("rejects directory SECRET_KEY_FILE paths", func(t *testing.T) {
		t.Setenv("SECRET_KEY", "")
		t.Setenv("SECRET_KEY_FILE", t.TempDir())
		assertResolveSecretKeyError(t, "regular file")
	})

	t.Run("rejects oversized SECRET_KEY_FILE values", func(t *testing.T) {
		t.Setenv("SECRET_KEY", "")
		t.Setenv("SECRET_KEY_FILE", writeSecretKeyFile(t, strings.Repeat("a", int(maxSecretKeyFileBytes)+1)))
		assertResolveSecretKeyError(t, "at most")
	})

	t.Run("rejects whitespace-only SECRET_KEY_FILE values", func(t *testing.T) {
		t.Setenv("SECRET_KEY", "")
		t.Setenv("SECRET_KEY_FILE", writeSecretKeyFile(t, " \n\t "))
		assertResolveSecretKeyError(t, "SECRET_KEY is required")
	})

	t.Run("rejects insecure placeholder values from SECRET_KEY_FILE", func(t *testing.T) {
		t.Setenv("SECRET_KEY", "")
		t.Setenv("SECRET_KEY_FILE", writeSecretKeyFile(t, "change_me_in_production\n"))
		assertResolveSecretKeyError(t, "placeholder value")
	})

	t.Run("rejects short SECRET_KEY_FILE values", func(t *testing.T) {
		t.Setenv("SECRET_KEY", "")
		t.Setenv("SECRET_KEY_FILE", writeSecretKeyFile(t, "too-short-secret\n"))
		assertResolveSecretKeyError(t, "at least 32 characters")
	})
}

func assertResolveSecretKeyError(t *testing.T, expectedSubstring string) {
	t.Helper()

	_, err := resolveSecretKey()
	if err == nil {
		t.Fatalf("expected error containing %q", expectedSubstring)
	}
	if !strings.Contains(err.Error(), expectedSubstring) {
		t.Fatalf("expected error containing %q, got %v", expectedSubstring, err)
	}
}

func writeSecretKeyFile(t *testing.T, contents string) string {
	t.Helper()

	filePath := filepath.Join(t.TempDir(), "secret_key.txt")
	if err := os.WriteFile(filePath, []byte(contents), 0o600); err != nil {
		t.Fatalf("failed to write secret key file: %v", err)
	}
	return filePath
}

func TestResolveDatabaseConfigDefaultsToSQLite(t *testing.T) {
	t.Setenv("DB_DRIVER", "")
	t.Setenv("DB_PATH", "")
	t.Setenv("DATABASE_URL", "")

	config, err := resolveDatabaseConfig()
	if err != nil {
		t.Fatalf("expected default sqlite config, got error: %v", err)
	}
	if config.Driver != "sqlite" {
		t.Fatalf("expected sqlite driver, got %q", config.Driver)
	}
	if config.SQLitePath != "data\\ovumcy.db" && config.SQLitePath != "data/ovumcy.db" {
		t.Fatalf("expected default sqlite path, got %q", config.SQLitePath)
	}
}

func TestResolveDatabaseConfigRequiresDatabaseURLForPostgres(t *testing.T) {
	t.Setenv("DB_DRIVER", "postgres")
	t.Setenv("DATABASE_URL", "")

	if _, err := resolveDatabaseConfig(); err == nil {
		t.Fatal("expected postgres config without DATABASE_URL to fail")
	}
}

func TestResolveDatabaseConfigAcceptsPostgres(t *testing.T) {
	t.Setenv("DB_DRIVER", "postgres")
	t.Setenv("DATABASE_URL", "host=127.0.0.1 port=5432 user=ovumcy password=ovumcy dbname=ovumcy sslmode=disable")

	config, err := resolveDatabaseConfig()
	if err != nil {
		t.Fatalf("expected postgres config, got error: %v", err)
	}
	if config.Driver != "postgres" {
		t.Fatalf("expected postgres driver, got %q", config.Driver)
	}
	if config.PostgresURL == "" {
		t.Fatal("expected postgres url to be preserved")
	}
}

// TestResolveDatabaseConfigDatabaseURLFile pins DATABASE_URL_FILE, the
// Docker Swarm/Compose secrets route for the Postgres DSN on the shell-free
// runtime image — the same ReadBoundedRegularFile contract and the same
// DATABASE_URL-wins-silently precedence as SECRET_KEY/SECRET_KEY_FILE.
func TestResolveDatabaseConfigDatabaseURLFile(t *testing.T) {
	const dsn = "postgres://ovumcy:s3cret@127.0.0.1:5432/ovumcy?sslmode=disable"

	t.Run("reads and trims DATABASE_URL_FILE", func(t *testing.T) {
		t.Setenv("DB_DRIVER", "postgres")
		t.Setenv("DATABASE_URL", "")
		t.Setenv("DATABASE_URL_FILE", writeTempSecretFile(t, dsn+"\n"))

		config, err := resolveDatabaseConfig()
		if err != nil {
			t.Fatalf("expected postgres config from file, got error: %v", err)
		}
		if config.PostgresURL != dsn {
			t.Fatalf("expected %q, got %q", dsn, config.PostgresURL)
		}
	})

	t.Run("trims leading and trailing whitespace from DATABASE_URL_FILE", func(t *testing.T) {
		t.Setenv("DB_DRIVER", "postgres")
		t.Setenv("DATABASE_URL", "")
		t.Setenv("DATABASE_URL_FILE", writeTempSecretFile(t, "  "+dsn+"  \n\t"))

		config, err := resolveDatabaseConfig()
		if err != nil {
			t.Fatalf("expected postgres config from file, got error: %v", err)
		}
		if config.PostgresURL != dsn {
			t.Fatalf("expected %q, got %q", dsn, config.PostgresURL)
		}
	})

	t.Run("DATABASE_URL takes precedence over DATABASE_URL_FILE", func(t *testing.T) {
		t.Setenv("DB_DRIVER", "postgres")
		t.Setenv("DATABASE_URL", dsn)
		t.Setenv("DATABASE_URL_FILE", filepath.Join(t.TempDir(), "missing-database-url.txt"))

		config, err := resolveDatabaseConfig()
		if err != nil {
			t.Fatalf("expected env DSN to win, got error: %v", err)
		}
		if config.PostgresURL != dsn {
			t.Fatalf("expected %q from env, got %q", dsn, config.PostgresURL)
		}
	})

	t.Run("fails when DATABASE_URL_FILE cannot be read", func(t *testing.T) {
		t.Setenv("DB_DRIVER", "postgres")
		t.Setenv("DATABASE_URL", "")
		missingPath := filepath.Join(t.TempDir(), "missing-database-url.txt")
		t.Setenv("DATABASE_URL_FILE", missingPath)

		_, err := resolveDatabaseConfig()
		if err == nil || !strings.Contains(err.Error(), "failed to read DATABASE_URL_FILE") {
			t.Fatalf("expected error naming DATABASE_URL_FILE, got %v", err)
		}
	})

	t.Run("rejects a directory DATABASE_URL_FILE path", func(t *testing.T) {
		t.Setenv("DB_DRIVER", "postgres")
		t.Setenv("DATABASE_URL", "")
		t.Setenv("DATABASE_URL_FILE", t.TempDir())

		_, err := resolveDatabaseConfig()
		if err == nil || !strings.Contains(err.Error(), "regular file") {
			t.Fatalf("expected a directory DATABASE_URL_FILE to be rejected, got %v", err)
		}
	})

	t.Run("an empty DATABASE_URL_FILE still fails postgres validation", func(t *testing.T) {
		t.Setenv("DB_DRIVER", "postgres")
		t.Setenv("DATABASE_URL", "")
		t.Setenv("DATABASE_URL_FILE", writeTempSecretFile(t, " \n\t "))

		_, err := resolveDatabaseConfig()
		if err == nil || !strings.Contains(err.Error(), "postgres requires DATABASE_URL") {
			t.Fatalf("expected an empty DATABASE_URL_FILE to fail postgres validation, got %v", err)
		}
	})

	// A sqlite instance never consumes DATABASE_URL/DATABASE_URL_FILE, so a
	// stale or dangling DATABASE_URL_FILE (an old value left in .env, or a
	// Swarm secret mount that vanished on redeploy) must not block boot. The
	// old plain os.Getenv read could never fail; resolving through the file
	// helper must not turn that into a new way to fail closed on a value the
	// driver never reads.
	t.Run("sqlite driver boots despite an unreadable DATABASE_URL_FILE it never consumes", func(t *testing.T) {
		t.Setenv("DB_DRIVER", "sqlite")
		t.Setenv("DATABASE_URL", "")
		t.Setenv("DATABASE_URL_FILE", filepath.Join(t.TempDir(), "missing-database-url.txt"))

		config, err := resolveDatabaseConfig()
		if err != nil {
			t.Fatalf("expected sqlite driver to boot despite an unreadable DATABASE_URL_FILE it never reads, got error: %v", err)
		}
		if config.Driver != db.DriverSQLite {
			t.Fatalf("expected sqlite driver, got %q", config.Driver)
		}
	})

	// DATABASE_URL winning over DATABASE_URL_FILE is silent by design (see
	// resolveSecretFromEnvOrFile), but silent is only safe once the operator can
	// find out some other way. A wrong DSN does not fail at all — unlike a wrong
	// SECRET_KEY, which fails loudly at first use — so the boot log must name
	// which variable supplied the value and which _FILE variable it ignored,
	// without ever printing the value itself.
	t.Run("both-set logs which variable supplied the value and names the ignored file, without the value", func(t *testing.T) {
		var buffer bytes.Buffer
		originalWriter := log.Writer()
		log.SetOutput(&buffer)
		t.Cleanup(func() { log.SetOutput(originalWriter) })

		t.Setenv("DB_DRIVER", "postgres")
		t.Setenv("DATABASE_URL", dsn)
		t.Setenv("DATABASE_URL_FILE", writeTempSecretFile(t, dsn))

		if _, err := resolveDatabaseConfig(); err != nil {
			t.Fatalf("expected env DSN to win, got error: %v", err)
		}

		logged := buffer.String()
		if !strings.Contains(logged, "DATABASE_URL") || !strings.Contains(logged, "DATABASE_URL_FILE") {
			t.Fatalf("expected the boot log to name both DATABASE_URL and the ignored DATABASE_URL_FILE, got %q", logged)
		}
		if strings.Contains(logged, dsn) || strings.Contains(logged, "s3cret") {
			t.Fatalf("expected the boot log to never contain the resolved DSN or its password, got %q", logged)
		}
	})
}

func writeTempSecretFile(t *testing.T, contents string) string {
	t.Helper()

	filePath := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(filePath, []byte(contents), 0o600); err != nil {
		t.Fatalf("failed to write temp secret file: %v", err)
	}
	return filePath
}

func TestCSRFMiddlewareConfigUsesCookieSecureFlag(t *testing.T) {
	handler := newRateLimitTestHandler(t)
	secureConfig := csrfMiddlewareConfig(true, handler)
	if !secureConfig.CookieSecure {
		t.Fatal("expected csrf cookie secure flag to be enabled")
	}
	if !secureConfig.CookieHTTPOnly {
		t.Fatal("expected csrf cookie to be httpOnly")
	}
	if secureConfig.CookieName != "ovumcy_csrf" {
		t.Fatalf("expected csrf cookie name ovumcy_csrf, got %q", secureConfig.CookieName)
	}
	if secureConfig.Extractor.Extract == nil {
		t.Fatal("expected csrf extractor to be wired")
	}
	if secureConfig.Extractor.Key != "csrf_token" {
		t.Fatalf("expected csrf extractor key csrf_token, got %q", secureConfig.Extractor.Key)
	}

	insecureConfig := csrfMiddlewareConfig(false, handler)
	if insecureConfig.CookieSecure {
		t.Fatal("expected csrf cookie secure flag to be disabled")
	}
}

func TestResolvePort(t *testing.T) {
	t.Setenv("PORT", "")
	port, err := resolvePort()
	if err != nil {
		t.Fatalf("expected default port, got error: %v", err)
	}
	if port != "8080" {
		t.Fatalf("expected default port 8080, got %q", port)
	}

	t.Setenv("PORT", "9090")
	port, err = resolvePort()
	if err != nil {
		t.Fatalf("expected valid port, got error: %v", err)
	}
	if port != "9090" {
		t.Fatalf("expected port 9090, got %q", port)
	}

	t.Setenv("PORT", "0")
	if _, err := resolvePort(); err == nil {
		t.Fatal("expected invalid port 0 to fail")
	}

	t.Setenv("PORT", "70000")
	if _, err := resolvePort(); err == nil {
		t.Fatal("expected invalid high port to fail")
	}

	t.Setenv("PORT", "not-a-number")
	if _, err := resolvePort(); err == nil {
		t.Fatal("expected invalid non-numeric port to fail")
	}
}

func TestResolveProxySettingsDefaultsWhenDisabled(t *testing.T) {
	t.Setenv("TRUST_PROXY_ENABLED", "")
	t.Setenv("PROXY_HEADER", "")
	t.Setenv("TRUSTED_PROXIES", "")

	settings, err := resolveProxySettings()
	if err != nil {
		t.Fatalf("expected disabled proxy settings, got error: %v", err)
	}
	if settings.Enabled {
		t.Fatal("expected proxy settings to be disabled by default")
	}
	if settings.Header != fiber.HeaderXForwardedFor {
		t.Fatalf("expected default proxy header %q, got %q", fiber.HeaderXForwardedFor, settings.Header)
	}
	if len(settings.TrustedProxies) != 2 {
		t.Fatalf("expected default trusted proxies when env is empty and proxy is disabled, got %#v", settings.TrustedProxies)
	}
}

func TestResolveProxySettingsRequiresTrustedProxiesWhenEnabled(t *testing.T) {
	t.Setenv("TRUST_PROXY_ENABLED", "true")
	t.Setenv("PROXY_HEADER", "")
	t.Setenv("TRUSTED_PROXIES", " , ")

	if _, err := resolveProxySettings(); err == nil {
		t.Fatal("expected enabled proxy settings without trusted proxies to fail")
	}
}

func TestResolveRegistrationMode(t *testing.T) {
	t.Setenv("REGISTRATION_MODE", "")
	mode, err := resolveRegistrationMode()
	if err != nil {
		t.Fatalf("expected default registration mode, got error: %v", err)
	}
	if mode != services.RegistrationModeOpen {
		t.Fatalf("expected default registration mode open, got %q", mode)
	}

	t.Setenv("REGISTRATION_MODE", "closed")
	mode, err = resolveRegistrationMode()
	if err != nil {
		t.Fatalf("expected closed registration mode, got error: %v", err)
	}
	if mode != services.RegistrationModeClosed {
		t.Fatalf("expected registration mode closed, got %q", mode)
	}

	t.Setenv("REGISTRATION_MODE", "invite_only")
	if _, err := resolveRegistrationMode(); err == nil {
		t.Fatal("expected invalid registration mode to fail")
	}
}
