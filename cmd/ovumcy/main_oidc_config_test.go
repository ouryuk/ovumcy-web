package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ovumcy/ovumcy-web/internal/security"
	"github.com/ovumcy/ovumcy-web/internal/services"
)

func TestResolveOIDCConfig(t *testing.T) {
	t.Run("disabled by default", testResolveOIDCConfigDisabled)
	t.Run("enabled requires secure cookies and valid URLs", testResolveOIDCConfigRequiresSecureCookies)
	t.Run("enabled accepts valid hybrid config", testResolveOIDCConfigAcceptsValidConfig)
	t.Run("enabled parses query response mode", testResolveOIDCConfigParsesQueryResponseMode)
	runOIDCConfigValidationCases(t)
}

func testResolveOIDCConfigDisabled(t *testing.T) {
	t.Setenv("OIDC_ENABLED", "")
	t.Setenv("OIDC_ISSUER_URL", "")
	t.Setenv("OIDC_CLIENT_ID", "")
	t.Setenv("OIDC_CLIENT_SECRET", "")
	t.Setenv("OIDC_REDIRECT_URL", "")
	t.Setenv("OIDC_AUTO_PROVISION", "")

	config, err := resolveOIDCConfig(false, services.RegistrationModeOpen)
	if err != nil {
		t.Fatalf("expected disabled OIDC config to validate, got %v", err)
	}
	if config.Enabled {
		t.Fatal("expected OIDC to be disabled by default")
	}
}

func testResolveOIDCConfigRequiresSecureCookies(t *testing.T) {
	setValidOIDCTestEnv(t)
	assertResolveOIDCConfigError(t, false, services.RegistrationModeOpen, "COOKIE_SECURE=true", nil)
}

func testResolveOIDCConfigAcceptsValidConfig(t *testing.T) {
	setValidOIDCTestEnv(t)
	t.Setenv("OIDC_LOGIN_MODE", "oidc_only")
	t.Setenv("OIDC_LOGOUT_MODE", "provider")
	t.Setenv("OIDC_POST_LOGOUT_REDIRECT_URL", "https://ovumcy.example.com/login")
	t.Setenv("OIDC_AUTO_PROVISION_ALLOWED_DOMAINS", "example.com, staff.example.com")
	t.Setenv("OIDC_CA_FILE", writeOIDCCATestFile(t))

	config, err := resolveOIDCConfig(true, services.RegistrationModeOpen)
	if err != nil {
		t.Fatalf("expected valid OIDC config, got %v", err)
	}
	if !config.Enabled {
		t.Fatal("expected OIDC to be enabled")
	}
	if config.IssuerURL != "https://id.example.com" {
		t.Fatalf("expected issuer URL to be preserved, got %q", config.IssuerURL)
	}
	if config.RedirectURL != "https://ovumcy.example.com"+security.OIDCCallbackPath {
		t.Fatalf("expected redirect URL to be preserved, got %q", config.RedirectURL)
	}
	if config.LoginMode != security.OIDCLoginModeOIDCOnly {
		t.Fatalf("expected oidc_only login mode, got %q", config.LoginMode)
	}
	if config.LogoutMode != security.OIDCLogoutModeProvider {
		t.Fatalf("expected provider logout mode, got %q", config.LogoutMode)
	}
	if config.ResponseMode != security.OIDCResponseModeFormPost {
		t.Fatalf("expected response mode to default to form_post when unset, got %q", config.ResponseMode)
	}
	if config.PostLogoutRedirectURL != "https://ovumcy.example.com/login" {
		t.Fatalf("expected post-logout redirect URL to be preserved, got %q", config.PostLogoutRedirectURL)
	}
	if config.CAFile == "" {
		t.Fatal("expected OIDC CA file to be preserved")
	}
	if len(config.AutoProvisionAllowedDomains) != 2 || config.AutoProvisionAllowedDomains[0] != "example.com" || config.AutoProvisionAllowedDomains[1] != "staff.example.com" {
		t.Fatalf("expected normalized domain allowlist, got %#v", config.AutoProvisionAllowedDomains)
	}
}

func testResolveOIDCConfigParsesQueryResponseMode(t *testing.T) {
	setValidOIDCTestEnv(t)
	t.Setenv("OIDC_RESPONSE_MODE", "query")

	config, err := resolveOIDCConfig(true, services.RegistrationModeOpen)
	if err != nil {
		t.Fatalf("expected valid OIDC config with query response mode, got %v", err)
	}
	if config.ResponseMode != security.OIDCResponseModeQuery {
		t.Fatalf("expected query response mode to be parsed, got %q", config.ResponseMode)
	}
}

func runOIDCConfigValidationCases(t *testing.T) {
	t.Helper()

	invalidCAPath := func(t *testing.T) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "invalid-ca.pem")
		if err := os.WriteFile(path, []byte("not a pem bundle"), 0o600); err != nil {
			t.Fatalf("write invalid oidc ca file: %v", err)
		}
		return path
	}

	cases := []struct {
		name             string
		cookieSecure     bool
		registrationMode services.RegistrationMode
		wantContains     string
		setup            func(t *testing.T)
	}{
		{
			name:             "rejects auto provision",
			cookieSecure:     true,
			registrationMode: services.RegistrationModeClosed,
			wantContains:     "REGISTRATION_MODE=open",
			setup: func(t *testing.T) {
				t.Setenv("OIDC_AUTO_PROVISION", "true")
			},
		},
		{
			name:             "rejects insecure issuer url",
			cookieSecure:     true,
			registrationMode: services.RegistrationModeOpen,
			wantContains:     "OIDC_ISSUER_URL must use https",
			setup: func(t *testing.T) {
				t.Setenv("OIDC_ISSUER_URL", "http://id.example.com")
			},
		},
		{
			name:             "rejects issuer query",
			cookieSecure:     true,
			registrationMode: services.RegistrationModeOpen,
			wantContains:     "OIDC_ISSUER_URL must not include query or fragment",
			setup: func(t *testing.T) {
				t.Setenv("OIDC_ISSUER_URL", "https://id.example.com?tenant=main")
			},
		},
		{
			name:             "rejects redirect fragment",
			cookieSecure:     true,
			registrationMode: services.RegistrationModeOpen,
			wantContains:     "OIDC_REDIRECT_URL must not include query or fragment",
			setup: func(t *testing.T) {
				t.Setenv("OIDC_REDIRECT_URL", "https://ovumcy.example.com"+security.OIDCCallbackPath+"#done")
			},
		},
		{
			name:             "rejects redirect path outside callback",
			cookieSecure:     true,
			registrationMode: services.RegistrationModeOpen,
			wantContains:     security.OIDCCallbackPath,
			setup: func(t *testing.T) {
				t.Setenv("OIDC_REDIRECT_URL", "https://ovumcy.example.com/auth/callback")
			},
		},
		{
			name:             "rejects invalid login mode",
			cookieSecure:     true,
			registrationMode: services.RegistrationModeOpen,
			wantContains:     "OIDC_LOGIN_MODE",
			setup: func(t *testing.T) {
				t.Setenv("OIDC_LOGIN_MODE", "sso_only")
			},
		},
		{
			name:             "rejects invalid logout mode",
			cookieSecure:     true,
			registrationMode: services.RegistrationModeOpen,
			wantContains:     "OIDC_LOGOUT_MODE",
			setup: func(t *testing.T) {
				t.Setenv("OIDC_LOGOUT_MODE", "idp")
			},
		},
		{
			name:             "rejects invalid response mode",
			cookieSecure:     true,
			registrationMode: services.RegistrationModeOpen,
			wantContains:     "OIDC_RESPONSE_MODE",
			setup: func(t *testing.T) {
				t.Setenv("OIDC_RESPONSE_MODE", "fragment")
			},
		},
		{
			name:             "rejects post logout redirect on another origin",
			cookieSecure:     true,
			registrationMode: services.RegistrationModeOpen,
			wantContains:     "match the OIDC redirect origin",
			setup: func(t *testing.T) {
				t.Setenv("OIDC_POST_LOGOUT_REDIRECT_URL", "https://elsewhere.example.com/login")
			},
		},
		{
			name:             "rejects invalid auto provision allowlist",
			cookieSecure:     true,
			registrationMode: services.RegistrationModeOpen,
			wantContains:     "OIDC_AUTO_PROVISION_ALLOWED_DOMAINS",
			setup: func(t *testing.T) {
				t.Setenv("OIDC_AUTO_PROVISION_ALLOWED_DOMAINS", "example.com, bad domain")
			},
		},
		{
			name:             "rejects unreadable oidc ca file",
			cookieSecure:     true,
			registrationMode: services.RegistrationModeOpen,
			wantContains:     "OIDC_CA_FILE",
			setup: func(t *testing.T) {
				t.Setenv("OIDC_CA_FILE", filepath.Join(t.TempDir(), "missing-ca.pem"))
			},
		},
		{
			name:             "rejects invalid oidc ca file contents",
			cookieSecure:     true,
			registrationMode: services.RegistrationModeOpen,
			wantContains:     "OIDC_CA_FILE",
			setup: func(t *testing.T) {
				t.Setenv("OIDC_CA_FILE", invalidCAPath(t))
			},
		},
		{
			name:             "rejects directory oidc ca path",
			cookieSecure:     true,
			registrationMode: services.RegistrationModeOpen,
			wantContains:     "OIDC_CA_FILE",
			setup: func(t *testing.T) {
				t.Setenv("OIDC_CA_FILE", t.TempDir())
			},
		},
	}

	for _, tc := range cases {

		t.Run(tc.name, func(t *testing.T) {
			setValidOIDCTestEnv(t)
			assertResolveOIDCConfigError(t, tc.cookieSecure, tc.registrationMode, tc.wantContains, tc.setup)
		})
	}
}

func assertResolveOIDCConfigError(t *testing.T, cookieSecure bool, registrationMode services.RegistrationMode, wantContains string, setup func(t *testing.T)) {
	t.Helper()

	if setup != nil {
		setup(t)
	}
	if _, err := resolveOIDCConfig(cookieSecure, registrationMode); err == nil || !strings.Contains(err.Error(), wantContains) {
		t.Fatalf("expected OIDC config validation error containing %q, got %v", wantContains, err)
	}
}

// TestResolveOIDCConfigClientSecretFile pins OIDC_CLIENT_SECRET_FILE, the
// Docker Swarm/Compose secrets route for the OIDC client secret on the
// shell-free runtime image — the same ReadBoundedRegularFile contract and the
// same OIDC_CLIENT_SECRET-wins-silently precedence as
// SECRET_KEY/SECRET_KEY_FILE.
func TestResolveOIDCConfigClientSecretFile(t *testing.T) {
	const clientSecret = "s3cret-oidc-client-value"

	t.Run("reads and trims OIDC_CLIENT_SECRET_FILE", func(t *testing.T) {
		setValidOIDCTestEnv(t)
		t.Setenv("OIDC_CLIENT_SECRET", "")
		t.Setenv("OIDC_CLIENT_SECRET_FILE", writeTempSecretFile(t, clientSecret+"\n"))

		config, err := resolveOIDCConfig(true, services.RegistrationModeOpen)
		if err != nil {
			t.Fatalf("expected valid OIDC config from file, got error: %v", err)
		}
		if config.ClientSecret != clientSecret {
			t.Fatalf("expected %q, got %q", clientSecret, config.ClientSecret)
		}
	})

	t.Run("trims leading and trailing whitespace from OIDC_CLIENT_SECRET_FILE", func(t *testing.T) {
		setValidOIDCTestEnv(t)
		t.Setenv("OIDC_CLIENT_SECRET", "")
		t.Setenv("OIDC_CLIENT_SECRET_FILE", writeTempSecretFile(t, "  "+clientSecret+"  \n\t"))

		config, err := resolveOIDCConfig(true, services.RegistrationModeOpen)
		if err != nil {
			t.Fatalf("expected valid OIDC config from file, got error: %v", err)
		}
		if config.ClientSecret != clientSecret {
			t.Fatalf("expected %q, got %q", clientSecret, config.ClientSecret)
		}
	})

	t.Run("OIDC_CLIENT_SECRET takes precedence over OIDC_CLIENT_SECRET_FILE", func(t *testing.T) {
		setValidOIDCTestEnv(t)
		t.Setenv("OIDC_CLIENT_SECRET", clientSecret)
		t.Setenv("OIDC_CLIENT_SECRET_FILE", filepath.Join(t.TempDir(), "missing-client-secret.txt"))

		config, err := resolveOIDCConfig(true, services.RegistrationModeOpen)
		if err != nil {
			t.Fatalf("expected env client secret to win, got error: %v", err)
		}
		if config.ClientSecret != clientSecret {
			t.Fatalf("expected %q from env, got %q", clientSecret, config.ClientSecret)
		}
	})

	t.Run("fails when OIDC_CLIENT_SECRET_FILE cannot be read", func(t *testing.T) {
		setValidOIDCTestEnv(t)
		t.Setenv("OIDC_CLIENT_SECRET", "")
		missingPath := filepath.Join(t.TempDir(), "missing-client-secret.txt")
		t.Setenv("OIDC_CLIENT_SECRET_FILE", missingPath)

		_, err := resolveOIDCConfig(true, services.RegistrationModeOpen)
		if err == nil || !strings.Contains(err.Error(), "failed to read OIDC_CLIENT_SECRET_FILE") {
			t.Fatalf("expected error naming OIDC_CLIENT_SECRET_FILE, got %v", err)
		}
	})

	t.Run("rejects a directory OIDC_CLIENT_SECRET_FILE path", func(t *testing.T) {
		setValidOIDCTestEnv(t)
		t.Setenv("OIDC_CLIENT_SECRET", "")
		t.Setenv("OIDC_CLIENT_SECRET_FILE", t.TempDir())

		_, err := resolveOIDCConfig(true, services.RegistrationModeOpen)
		if err == nil || !strings.Contains(err.Error(), "regular file") {
			t.Fatalf("expected a directory OIDC_CLIENT_SECRET_FILE to be rejected, got %v", err)
		}
	})

	t.Run("an empty OIDC_CLIENT_SECRET_FILE still fails required-field validation", func(t *testing.T) {
		setValidOIDCTestEnv(t)
		t.Setenv("OIDC_CLIENT_SECRET", "")
		t.Setenv("OIDC_CLIENT_SECRET_FILE", writeTempSecretFile(t, " \n\t "))

		_, err := resolveOIDCConfig(true, services.RegistrationModeOpen)
		if err == nil || !strings.Contains(err.Error(), "OIDC_CLIENT_SECRET is required") {
			t.Fatalf("expected an empty OIDC_CLIENT_SECRET_FILE to fail required-field validation, got %v", err)
		}
	})
}

func setValidOIDCTestEnv(t *testing.T) {
	t.Helper()

	t.Setenv("OIDC_ENABLED", "true")
	t.Setenv("OIDC_ISSUER_URL", "https://id.example.com")
	t.Setenv("OIDC_CLIENT_ID", "ovumcy")
	t.Setenv("OIDC_CLIENT_SECRET", "secret")
	t.Setenv("OIDC_REDIRECT_URL", "https://ovumcy.example.com"+security.OIDCCallbackPath)
	t.Setenv("OIDC_AUTO_PROVISION", "false")
	t.Setenv("OIDC_LOGIN_MODE", "hybrid")
	t.Setenv("OIDC_LOGOUT_MODE", "local")
	t.Setenv("OIDC_POST_LOGOUT_REDIRECT_URL", "")
	t.Setenv("OIDC_AUTO_PROVISION_ALLOWED_DOMAINS", "")
	t.Setenv("OIDC_CA_FILE", "")
}

func writeOIDCCATestFile(t *testing.T) string {
	t.Helper()

	const certPEM = `-----BEGIN CERTIFICATE-----
MIIC9DCCAdygAwIBAgIBATANBgkqhkiG9w0BAQsFADAUMRIwEAYDVQQDEwkxMjcu
MC4wLjEwHhcNMjYwMzI4MTczMDIzWhcNMzYwMzI4MTgzMDIzWjAUMRIwEAYDVQQD
EwkxMjcuMC4wLjEwggEiMA0GCSqGSIb3DQEBAQUAA4IBDwAwggEKAoIBAQCfTEzc
4zujGs9PmM6PHzFQIphEOjPAQmcaoUmCBRWjSWiVA1hIzbe0AM2wKGVE7pz8xDeY
qGAgrXP0aUF98U+gFcNLihw8xMVkAW6R+FkV+PXAuMW7ZQAmrvq6fOkHfMWEA3/3
4pA73uNPQDtWPOIjTz77jNRNOvymCvaUhy/bt3PqvnEzWNa9PdVSOTcLTaydGkx+
9eq8b/Do/Tlca8pncZ7Luy+SEQAQlTPVMe4h8WWKSlyW1YVloZm5XX5Wvj4xzMmh
oHwDwLU+wojt9hl2I6nEF8LJi3YMfYcuaUXrxC9DxToI13gzWXJqAnH40fJC7QC2
wMZPD73wTU/nb36TAgMBAAGjUTBPMA4GA1UdDwEB/wQEAwIFoDATBgNVHSUEDDAK
BggrBgEFBQcDATAMBgNVHRMBAf8EAjAAMBoGA1UdEQQTMBGCCWxvY2FsaG9zdIcE
fwAAATANBgkqhkiG9w0BAQsFAAOCAQEANg0b76OBe8BtSG4JcCeQhT2IiIeIWmVs
KLD4o/u7EzQ5d9PRodCFkkBVkP2B6fg7z1GAl/H1tKKBFidovJAbXQ/yJHqhT7IC
QrCubmlgRkIl9YUJvaOsW0rPBLlWqz2emJH0xftH3QNPWHBVnP3R3BjrIqUG/1xU
ADS7/yMYzyqEmi2+/nnyVMcDvPQfA9K+D32fHHteAsX8HhF2W4YAg1TlsUjpIsYc
lILxHyF4qIl18bap1H7cTSH4ABA2fmMkIl7uqGapSzeJaMkxgSq8RxUy6k43dWOm
Al6FYKyHksUwdVrLUsSoFtlfM7w8UhjdXDF/fvAvqvwWm9bPVCahEg==
-----END CERTIFICATE-----`

	path := filepath.Join(t.TempDir(), "oidc-ca.pem")
	if err := os.WriteFile(path, []byte(certPEM), 0o600); err != nil {
		t.Fatalf("write oidc ca test file: %v", err)
	}
	return path
}
