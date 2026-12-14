package main

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/csrf"
	"github.com/gofiber/fiber/v3/middleware/logger"
	"github.com/ovumcy/ovumcy-web/internal/security"
)

func TestDefaultRequestLoggerDoesNotLogQueryPII(t *testing.T) {
	var output bytes.Buffer
	app := fiber.New()
	app.Use(logger.New(logger.Config{
		Stream: &output,
	}))
	app.Get("/reset-password", func(c fiber.Ctx) error {
		return c.SendStatus(http.StatusNoContent)
	})

	request := httptest.NewRequest(
		http.MethodGet,
		"/reset-password?token=plain-reset-token&email=user@example.com",
		nil,
	)

	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("expected status 204, got %d", response.StatusCode)
	}

	logLine := output.String()
	if !strings.Contains(logLine, "/reset-password") {
		t.Fatalf("expected request path in logs, got %q", logLine)
	}
	if strings.Contains(logLine, "plain-reset-token") {
		t.Fatalf("did not expect reset token in request logs: %q", logLine)
	}
	if strings.Contains(logLine, "user@example.com") {
		t.Fatalf("did not expect email in request logs: %q", logLine)
	}
}

func TestDefaultRequestLoggerDoesNotLogFormSecrets(t *testing.T) {
	const plaintextPassword = "PlaintextPassword123!"
	const plaintextToken = "plain-reset-token"

	var output bytes.Buffer
	app := fiber.New()
	app.Use(logger.New(logger.Config{
		Stream: &output,
	}))
	app.Post("/api/v1/password-resets/redeem", func(c fiber.Ctx) error {
		return c.SendStatus(http.StatusNoContent)
	})

	form := "password=PlaintextPassword123%21&confirm_password=PlaintextPassword123%21&token=plain-reset-token"
	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/password-resets/redeem",
		strings.NewReader(form),
	)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("expected status 204, got %d", response.StatusCode)
	}

	logLine := output.String()
	if !strings.Contains(logLine, "/api/v1/password-resets/redeem") {
		t.Fatalf("expected request path in logs, got %q", logLine)
	}
	if strings.Contains(logLine, plaintextPassword) {
		t.Fatalf("did not expect plaintext password in request logs: %q", logLine)
	}
	if strings.Contains(logLine, plaintextToken) {
		t.Fatalf("did not expect reset token in request logs: %q", logLine)
	}
}

func TestRequestLoggerUsesSafeRouteTemplateWithoutIP(t *testing.T) {
	var output bytes.Buffer
	app := fiber.New()
	app.Use(newRequestLogger(&output))
	app.Put("/api/v1/days/:date", func(c fiber.Ctx) error {
		return c.SendStatus(http.StatusNoContent)
	})

	request := httptest.NewRequest(http.MethodPut, "/api/v1/days/2026-02-17", nil)
	request.RemoteAddr = "203.0.113.9:43123"

	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("expected status 204, got %d", response.StatusCode)
	}

	logLine := output.String()
	if !strings.Contains(logLine, "/api/v1/days/:date") {
		t.Fatalf("expected safe route template in request logs, got %q", logLine)
	}
	if strings.Contains(logLine, "2026-02-17") {
		t.Fatalf("did not expect concrete health date in request logs: %q", logLine)
	}
	if strings.Contains(logLine, "203.0.113.9") {
		t.Fatalf("did not expect raw client ip in request logs: %q", logLine)
	}
}

func TestRateLimitLogDoesNotLogQueryPII(t *testing.T) {
	originalWriter := log.Writer()
	defer log.SetOutput(originalWriter)

	var output bytes.Buffer
	log.SetOutput(&output)

	const plaintextPassword = "PlaintextPassword123!"

	app := fiber.New()
	app.Put("/api/v1/days/:date", func(c fiber.Ctx) error {
		c.Response().Header.Set(fiber.HeaderRetryAfter, "60")
		logRateLimitHit(c)
		return c.SendStatus(http.StatusTooManyRequests)
	})

	request := httptest.NewRequest(
		http.MethodPut,
		"/api/v1/days/2026-02-17?token=plain-reset-token&email=user@example.com",
		strings.NewReader("email=user@example.com&password=PlaintextPassword123%21&token=plain-reset-token"),
	)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.RemoteAddr = "203.0.113.9:43123"

	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("rate limit request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected status 429, got %d", response.StatusCode)
	}

	logLine := output.String()
	if !strings.Contains(logLine, "path=/api/v1/days/:date") {
		t.Fatalf("expected sanitized path without query string in rate-limit logs, got %q", logLine)
	}
	if strings.Contains(logLine, "plain-reset-token") {
		t.Fatalf("did not expect reset token in rate-limit logs: %q", logLine)
	}
	if strings.Contains(logLine, "user@example.com") {
		t.Fatalf("did not expect email in rate-limit logs: %q", logLine)
	}
	if strings.Contains(logLine, plaintextPassword) {
		t.Fatalf("did not expect plaintext password in rate-limit logs: %q", logLine)
	}
	if strings.Contains(logLine, "2026-02-17") {
		t.Fatalf("did not expect concrete health date in rate-limit logs: %q", logLine)
	}
	if strings.Contains(logLine, "203.0.113.9") {
		t.Fatalf("did not expect raw client ip in rate-limit logs: %q", logLine)
	}
}

func TestCSRFMiddlewareErrorHandlerLogsSecurityEventWithoutPII(t *testing.T) {
	originalWriter := log.Writer()
	defer log.SetOutput(originalWriter)

	var output bytes.Buffer
	log.SetOutput(&output)

	handler := newRateLimitTestHandler(t)
	app := fiber.New()
	app.Use(csrf.New(csrfMiddlewareConfig(false, handler)))
	app.Post("/settings/change-password", func(c fiber.Ctx) error {
		return c.SendStatus(http.StatusOK)
	})

	request := httptest.NewRequest(
		http.MethodPost,
		"/settings/change-password?email=user@example.com",
		strings.NewReader("password=PlaintextPassword123%21"),
	)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("csrf request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("expected status 403, got %d", response.StatusCode)
	}

	logLine := output.String()
	if !strings.Contains(logLine, `security event: action="csrf" outcome="denied"`) {
		t.Fatalf("expected csrf security event in logs, got %q", logLine)
	}
	if strings.Contains(logLine, "user@example.com") {
		t.Fatalf("did not expect email in csrf security logs: %q", logLine)
	}
	if strings.Contains(logLine, "PlaintextPassword123!") {
		t.Fatalf("did not expect password in csrf security logs: %q", logLine)
	}
}

func TestAuthRateLimitHandlerLogsSecurityEventWithoutPII(t *testing.T) {
	originalWriter := log.Writer()
	defer log.SetOutput(originalWriter)

	var output bytes.Buffer
	log.SetOutput(&output)

	handler := newRateLimitTestHandler(t)
	app := fiber.New()
	app.Post("/api/v1/sessions", newAuthRateLimitHandler(handler, authRateLimitConfig{
		ErrorCode: "too_many_login_attempts",
	}))

	request := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/sessions?email=user@example.com",
		strings.NewReader("email=user@example.com&password=PlaintextPassword123%21"),
	)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("rate-limit handler request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected status 429, got %d", response.StatusCode)
	}

	logLine := output.String()
	if !strings.Contains(logLine, `security event: action="rate_limit" outcome="blocked"`) {
		t.Fatalf("expected rate-limit security event in logs, got %q", logLine)
	}
	if !strings.Contains(logLine, `scope="auth"`) {
		t.Fatalf("expected auth scope in rate-limit security logs, got %q", logLine)
	}
	if strings.Contains(logLine, "user@example.com") {
		t.Fatalf("did not expect email in rate-limit security logs: %q", logLine)
	}
	if strings.Contains(logLine, "PlaintextPassword123!") {
		t.Fatalf("did not expect password in rate-limit security logs: %q", logLine)
	}
}

func TestConfigureFiberMiddlewareRateLimitsOIDCStart(t *testing.T) {
	handler := newRateLimitTestHandler(t)
	app := fiber.New()
	configureFiberMiddleware(app, runtimeConfig{
		CookieSecure: false,
		RateLimits: rateLimitSettings{
			LoginMax:             1,
			LoginWindow:          time.Minute,
			ForgotPasswordMax:    8,
			ForgotPasswordWindow: time.Hour,
			APIMax:               300,
			APIWindow:            time.Minute,
		},
	}, handler)
	app.Get("/auth/oidc/start", func(c fiber.Ctx) error {
		return c.SendStatus(http.StatusNoContent)
	})

	request := httptest.NewRequest(http.MethodGet, "/auth/oidc/start", nil)
	request.RemoteAddr = "203.0.113.10:43123"
	first := mustRateLimitedResponse(t, app, request)
	if first.StatusCode != http.StatusNoContent {
		t.Fatalf("expected first OIDC start request to pass, got %d", first.StatusCode)
	}

	secondRequest := httptest.NewRequest(http.MethodGet, "/auth/oidc/start", nil)
	secondRequest.RemoteAddr = "203.0.113.10:43123"
	second := mustRateLimitedResponse(t, app, secondRequest)
	if second.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected second OIDC start request to be rate limited, got %d", second.StatusCode)
	}
	if location := second.Header.Get("Location"); location != "/login" {
		t.Fatalf("expected OIDC start rate limit redirect to /login, got %q", location)
	}
}

func TestConfigureFiberMiddlewareRateLimitsOIDCCallback(t *testing.T) {
	handler := newRateLimitTestHandler(t)
	app := fiber.New()
	configureFiberMiddleware(app, runtimeConfig{
		CookieSecure: false,
		RateLimits: rateLimitSettings{
			LoginMax:             1,
			LoginWindow:          time.Minute,
			ForgotPasswordMax:    8,
			ForgotPasswordWindow: time.Hour,
			APIMax:               300,
			APIWindow:            time.Minute,
		},
	}, handler)
	app.Post(security.OIDCCallbackPath, func(c fiber.Ctx) error {
		return c.SendStatus(http.StatusNoContent)
	})

	request := httptest.NewRequest(http.MethodPost, security.OIDCCallbackPath, strings.NewReader("state=one&code=provider-code"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.RemoteAddr = "203.0.113.11:43123"
	first := mustRateLimitedResponse(t, app, request)
	if first.StatusCode != http.StatusNoContent {
		t.Fatalf("expected first OIDC callback request to pass, got %d", first.StatusCode)
	}

	secondRequest := httptest.NewRequest(http.MethodPost, security.OIDCCallbackPath, strings.NewReader("state=two&code=provider-code"))
	secondRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	secondRequest.RemoteAddr = "203.0.113.11:43123"
	second := mustRateLimitedResponse(t, app, secondRequest)
	if second.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected second OIDC callback request to be rate limited, got %d", second.StatusCode)
	}
	if location := second.Header.Get("Location"); location != "/login" {
		t.Fatalf("expected OIDC callback rate limit redirect to /login, got %q", location)
	}
}

func mustRateLimitedResponse(t *testing.T, app *fiber.App, request *http.Request) *http.Response {
	t.Helper()

	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("rate-limit request failed: %v", err)
	}
	t.Cleanup(func() {
		_ = response.Body.Close()
	})
	return response
}
