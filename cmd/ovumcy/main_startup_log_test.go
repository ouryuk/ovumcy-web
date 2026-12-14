package main

import (
	"bytes"
	"fmt"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/security"
	"github.com/ovumcy/ovumcy-web/internal/services"
)

func TestLogStartupDoesNotLogForgotPasswordRateLimitDetail(t *testing.T) {
	originalWriter := log.Writer()
	defer log.SetOutput(originalWriter)

	var output bytes.Buffer
	log.SetOutput(&output)

	logStartup(runtimeConfig{
		Location: time.FixedZone("UTC+3", 3*60*60),
		Port:     "9090",
		RateLimits: rateLimitSettings{
			LoginMax:             12,
			LoginWindow:          20 * time.Minute,
			ForgotPasswordMax:    9,
			ForgotPasswordWindow: 90 * time.Minute,
			APIMax:               700,
			APIWindow:            2 * time.Minute,
		},
		Proxy: proxySettings{
			Enabled: false,
		},
	})

	logLine := output.String()
	if strings.Contains(logLine, "forgot=") {
		t.Fatalf("did not expect forgot-password rate limit detail in startup log: %q", logLine)
	}
	if strings.Contains(logLine, "90m0s") {
		t.Fatalf("did not expect forgot-password window in startup log: %q", logLine)
	}
	if !strings.Contains(logLine, "login=12/20m0s") {
		t.Fatalf("expected login rate limit detail in startup log, got %q", logLine)
	}
	if !strings.Contains(logLine, "api=700/2m0s") {
		t.Fatalf("expected api rate limit detail in startup log, got %q", logLine)
	}
}

func TestLogStartupNotesHSTSPinOnlyWhenEnabled(t *testing.T) {
	tests := []struct {
		name        string
		hstsEnabled bool
		wantNote    bool
	}{
		{name: "enabled logs the one-year pin note", hstsEnabled: true, wantNote: true},
		{name: "disabled stays silent about HSTS", hstsEnabled: false, wantNote: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			originalWriter := log.Writer()
			defer log.SetOutput(originalWriter)

			var output bytes.Buffer
			log.SetOutput(&output)

			logStartup(runtimeConfig{
				Location:    time.UTC,
				Port:        "9090",
				HSTSEnabled: tt.hstsEnabled,
			})

			logLine := output.String()
			if got := strings.Contains(logLine, "NOTE: HSTS_ENABLED=true"); got != tt.wantNote {
				t.Fatalf("HSTS pin note present = %t, want %t in startup log: %q", got, tt.wantNote, logLine)
			}
			if !strings.Contains(logLine, fmt.Sprintf("hsts=%t", tt.hstsEnabled)) {
				t.Fatalf("expected hsts=%t flag in startup log, got %q", tt.hstsEnabled, logLine)
			}
		})
	}
}

func TestLogStartupNotesOIDCQueryResponseModeOnlyWhenActive(t *testing.T) {
	tests := []struct {
		name        string
		oidcEnabled bool
		mode        security.OIDCResponseMode
		wantNote    bool
	}{
		{name: "enabled query mode logs the log-exposure note", oidcEnabled: true, mode: security.OIDCResponseModeQuery, wantNote: true},
		{name: "enabled form_post stays silent", oidcEnabled: true, mode: security.OIDCResponseModeFormPost, wantNote: false},
		{name: "disabled query mode stays silent", oidcEnabled: false, mode: security.OIDCResponseModeQuery, wantNote: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			originalWriter := log.Writer()
			defer log.SetOutput(originalWriter)

			var output bytes.Buffer
			log.SetOutput(&output)

			logStartup(runtimeConfig{
				Location: time.UTC,
				Port:     "9090",
				OIDC:     security.OIDCConfig{Enabled: tt.oidcEnabled, ResponseMode: tt.mode},
			})

			logLine := output.String()
			if got := strings.Contains(logLine, "NOTE: OIDC_RESPONSE_MODE=query"); got != tt.wantNote {
				t.Fatalf("OIDC query-mode note present = %t, want %t in startup log: %q", got, tt.wantNote, logLine)
			}
		})
	}
}

func TestProxyHeaderRateLimitWarning(t *testing.T) {
	tests := []struct {
		name     string
		proxy    proxySettings
		wantWarn bool
	}{
		{name: "trust proxy with X-Forwarded-For warns", proxy: proxySettings{Enabled: true, Header: "X-Forwarded-For"}, wantWarn: true},
		{name: "case/space insensitive header warns", proxy: proxySettings{Enabled: true, Header: " x-forwarded-for "}, wantWarn: true},
		{name: "trust proxy with X-Real-IP is safe", proxy: proxySettings{Enabled: true, Header: "X-Real-IP"}, wantWarn: false},
		{name: "disabled trust proxy never warns", proxy: proxySettings{Enabled: false, Header: "X-Forwarded-For"}, wantWarn: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := proxyHeaderRateLimitWarning(tc.proxy)
			if !tc.wantWarn {
				if got != "" {
					t.Fatalf("expected no note, got %q", got)
				}
				return
			}
			if got == "" {
				t.Fatal("expected a spoofable-header note, got none")
			}
			// The note must reflect the post-keygen reality: the limiters are
			// hardened (rightmost untrusted) and the actionable fix is X-Real-IP.
			// It must NOT claim the rate limiter itself is spoofable.
			if !strings.Contains(got, "rightmost untrusted") {
				t.Fatalf("note should state the limiter keys on the rightmost untrusted hop, got %q", got)
			}
			if !strings.Contains(got, "X-Real-IP") {
				t.Fatalf("note should recommend X-Real-IP, got %q", got)
			}
			if strings.Contains(got, "rate limiter keys on the leftmost") {
				t.Fatalf("note must not claim the rate limiter keys on the spoofable leftmost entry, got %q", got)
			}
		})
	}
}

func TestLogStartupWarnsOnSpoofableProxyHeader(t *testing.T) {
	originalWriter := log.Writer()
	defer log.SetOutput(originalWriter)

	var output bytes.Buffer
	log.SetOutput(&output)

	logStartup(runtimeConfig{
		Location: time.UTC,
		Port:     "8080",
		Proxy: proxySettings{
			Enabled: true,
			Header:  "X-Forwarded-For",
		},
	})

	logged := output.String()
	if !strings.Contains(logged, "PROXY_HEADER=X-Forwarded-For") {
		t.Fatalf("expected spoofable-proxy-header note in startup log, got %q", logged)
	}
	// The note must describe the hardened keying, not the obsolete claim that
	// the limiter trusts the leftmost (spoofable) X-Forwarded-For entry.
	if !strings.Contains(logged, "rightmost untrusted") {
		t.Fatalf("expected startup note to mention the rightmost-untrusted keying, got %q", logged)
	}
}

func TestLogStartupAdvisesWhenTrustProxyDisabled(t *testing.T) {
	originalWriter := log.Writer()
	defer log.SetOutput(originalWriter)

	var output bytes.Buffer
	log.SetOutput(&output)

	logStartup(runtimeConfig{
		Location: time.UTC,
		Port:     "8080",
		Proxy: proxySettings{
			Enabled: false,
		},
	})

	logged := output.String()
	if !strings.Contains(logged, "TRUST_PROXY_ENABLED=false") {
		t.Fatalf("expected proxy-disabled advisory in startup log, got %q", logged)
	}
	if !strings.Contains(logged, "reverse proxy") {
		t.Fatalf("expected advisory to mention reverse proxy, got %q", logged)
	}
}

func TestLogStartupWarnsOnOpenRegistrationWithPrivateWebhookEgress(t *testing.T) {
	cases := []struct {
		name         string
		mode         services.RegistrationMode
		blockPrivate bool
		wantWarning  bool
	}{
		{"open registration, private egress allowed", services.RegistrationModeOpen, false, true},
		{"open registration, private egress blocked", services.RegistrationModeOpen, true, false},
		{"closed registration, private egress allowed", services.RegistrationModeClosed, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			originalWriter := log.Writer()
			defer log.SetOutput(originalWriter)

			var output bytes.Buffer
			log.SetOutput(&output)

			logStartup(runtimeConfig{
				Location:            time.UTC,
				Port:                "8080",
				RegistrationMode:    tc.mode,
				WebhookBlockPrivate: tc.blockPrivate,
				// Proxy enabled so the unrelated trust-proxy advisory stays out of the log.
				Proxy: proxySettings{Enabled: true, Header: "X-Real-IP", TrustedProxies: []string{"127.0.0.1"}},
			})

			logged := output.String()
			got := strings.Contains(logged, "WEBHOOK_BLOCK_PRIVATE_ADDRESSES=false")
			if got != tc.wantWarning {
				t.Fatalf("webhook SSRF warning present=%t, want %t; log=%q", got, tc.wantWarning, logged)
			}
		})
	}
}

func TestLogStartupDoesNotAdviseTrustProxyWhenEnabled(t *testing.T) {
	originalWriter := log.Writer()
	defer log.SetOutput(originalWriter)

	var output bytes.Buffer
	log.SetOutput(&output)

	logStartup(runtimeConfig{
		Location: time.UTC,
		Port:     "8080",
		Proxy: proxySettings{
			Enabled:        true,
			Header:         "X-Real-IP",
			TrustedProxies: []string{"127.0.0.1"},
		},
	})

	logged := output.String()
	if strings.Contains(logged, "TRUST_PROXY_ENABLED=false") {
		t.Fatalf("did not expect proxy-disabled advisory when proxy is enabled, got %q", logged)
	}
}
