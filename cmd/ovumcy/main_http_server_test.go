package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
)

func TestFiberConfigAppliesTrustedProxySettings(t *testing.T) {
	config := fiberConfig(proxySettings{
		Enabled:        true,
		Header:         "X-Forwarded-For",
		TrustedProxies: []string{"127.0.0.1", "::1"},
	})

	if config.ProxyHeader != "X-Forwarded-For" {
		t.Fatalf("expected proxy header to be applied, got %q", config.ProxyHeader)
	}
	if !config.TrustProxy {
		t.Fatal("expected trusted proxy check to be enabled")
	}
	if !config.EnableIPValidation {
		t.Fatal("expected IP validation to be enabled")
	}
	if len(config.TrustProxyConfig.Proxies) != 2 {
		t.Fatalf("expected trusted proxies to be applied, got %#v", config.TrustProxyConfig.Proxies)
	}
}

// TestFiberConfigSetsImportSizedBodyLimit locks the transport body cap to the
// named import-sized constant. Without an explicit BodyLimit fiber falls back
// to its 4 MiB default, which is below a full services.MaxImportEntries JSON
// restore (~8-12 MiB) — the documented import capacity would be unreachable
// over HTTP.
func TestFiberConfigSetsImportSizedBodyLimit(t *testing.T) {
	config := fiberConfig(proxySettings{})

	if config.BodyLimit != maxRequestBodyBytes {
		t.Fatalf("expected BodyLimit=%d, got %d", maxRequestBodyBytes, config.BodyLimit)
	}
	if maxRequestBodyBytes <= fiber.DefaultBodyLimit {
		t.Fatalf("expected body limit above fiber default %d, got %d", fiber.DefaultBodyLimit, maxRequestBodyBytes)
	}
}

// TestWriteTimeoutBoundsTheResponseWriteNotTheHandler pins the framework seam
// the request-budget rationale rests on. fasthttp arms the write deadline only
// after the handler returns (v1.72.0 server.go: s.Handler(ctx) at 2618,
// SetWriteDeadline at 2637), so WriteTimeout caps writing a finished response to
// the socket and never how long the handler spent producing it. The comment on
// api.RequestBudget once said the opposite — that 60s "matches the server's
// WriteTimeout" because a handler outliving it could not deliver anyway — and
// the abandoned writes that motivated the budget answered with latencies past
// 14m40s under exactly that WriteTimeout.
//
// It needs a real listener: the in-memory app.Test connection no-ops every
// SetDeadline call, so nothing there can observe a write deadline at all. A
// handler that outlives the write timeout by a wide margin and still delivers
// its body is the observable; an upgrade that moved the deadline ahead of the
// handler would truncate this response instead, and fail here rather than
// silently changing what WriteTimeout means.
func TestWriteTimeoutBoundsTheResponseWriteNotTheHandler(t *testing.T) {
	const (
		writeTimeout   = 200 * time.Millisecond
		handlerRuntime = 3 * writeTimeout
		delivered      = "the handler outlived the write timeout and still answered"
	)

	app := fiber.New(fiber.Config{WriteTimeout: writeTimeout})
	app.Get("/slow", func(c fiber.Ctx) error {
		time.Sleep(handlerRuntime)
		return c.SendString(delivered)
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- app.Listener(listener, fiber.ListenConfig{DisableStartupMessage: true})
	}()
	t.Cleanup(func() {
		if shutdownErr := app.ShutdownWithTimeout(5 * time.Second); shutdownErr != nil {
			t.Errorf("shutdown: %v", shutdownErr)
		}
		if runErr := <-serveErr; runErr != nil {
			t.Errorf("serve: %v", runErr)
		}
	})

	client := &http.Client{Timeout: 10 * time.Second}
	started := time.Now()
	response, err := client.Get("http://" + listener.Addr().String() + "/slow")
	if err != nil {
		t.Fatalf("the response never arrived (%v) — a write deadline armed before the handler ran would look exactly like this", err)
	}
	defer func() { _ = response.Body.Close() }()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read body: %v — a response cut off mid-write means the deadline covered the handler", err)
	}
	if string(body) != delivered {
		t.Fatalf("body = %q, want %q", body, delivered)
	}
	if elapsed := time.Since(started); elapsed < handlerRuntime {
		t.Fatalf("the request took %s, less than the %s the handler was meant to spend; the handler never outlived the write timeout and the test proved nothing", elapsed, handlerRuntime)
	}
}

// TestOvumcyErrorHandlerMapsBodyLimitTo413 pins the mapping the top-level
// ErrorHandler applies to fiber's body-limit rejection. Production reaches this
// via App.serverErrorHandler, which maps fasthttp's ErrBodyTooLarge to a
// *fiber.Error with code 413 and then calls ErrorHandler. Returning that same
// fiber.ErrRequestEntityTooLarge from a handler routes through ErrorHandler the
// same way (mirroring how the sibling 403 case is tested) and exercises our
// branch: a JSON client must receive the stable {"error":"request_too_large"}
// envelope, never fasthttp's bare "Request Entity Too Large" string. (The
// in-memory app.Test transport surfaces the body-limit read error to the caller
// rather than routing it through serverErrorHandler — enforcement of the cap
// itself is covered by TestFiberAppEnforcesBodyLimit.)
func TestOvumcyErrorHandlerMapsBodyLimitTo413(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: ovumcyErrorHandler})
	app.Post("/api/v1/imports/json", func(c fiber.Ctx) error {
		return fiber.ErrRequestEntityTooLarge
	})

	request := httptest.NewRequest(http.MethodPost, "/api/v1/imports/json", strings.NewReader("{}"))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")

	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d", response.StatusCode)
	}
	body := new(bytes.Buffer)
	_, _ = body.ReadFrom(response.Body)
	if strings.Contains(body.String(), "Request Entity Too Large") {
		t.Fatalf("expected mapped envelope, got bare fasthttp message: %q", body.String())
	}
	payload := map[string]any{}
	if err := json.Unmarshal(body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal JSON envelope %q: %v", body.String(), err)
	}
	if payload["error"] != "request_too_large" {
		t.Fatalf("error key: got %v want %q", payload["error"], "request_too_large")
	}
	detail, ok := payload["error_detail"].(map[string]any)
	if !ok {
		t.Fatalf("expected error_detail object, got %v", payload["error_detail"])
	}
	if detail["category"] != "too_large" {
		t.Fatalf("error_detail.category: got %v want %q", detail["category"], "too_large")
	}
}

// TestFiberAppEnforcesBodyLimit proves the configured cap actually refuses an
// oversized body. fiber enforces BodyLimit in fasthttp's request reader, so the
// in-memory app.Test transport returns the body-limit error to the caller
// rather than a routed response — asserting that error confirms the request is
// rejected before any handler runs. A tiny BodyLimit keeps the body small.
func TestFiberAppEnforcesBodyLimit(t *testing.T) {
	app := fiber.New(fiber.Config{
		ErrorHandler: ovumcyErrorHandler,
		BodyLimit:    16,
	})
	handlerReached := false
	app.Post("/api/v1/imports/json", func(c fiber.Ctx) error {
		handlerReached = true
		return c.SendStatus(fiber.StatusOK)
	})

	oversized := strings.Repeat("a", 64)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/imports/json", strings.NewReader(oversized))
	request.Header.Set("Content-Type", "application/json")

	_, err := app.Test(request, testConfigNoTimeout)
	if err == nil {
		t.Fatal("expected body-limit rejection error from oversized request")
	}
	if !strings.Contains(err.Error(), "body size exceeds") {
		t.Fatalf("expected body-size limit error, got %v", err)
	}
	if handlerReached {
		t.Fatal("handler must not run for a body exceeding the limit")
	}
}

func TestSecurityHeadersMiddlewareSetsHeadersOnHTMLResponses(t *testing.T) {
	app := fiber.New()
	app.Use(securityHeadersMiddleware(false))
	app.Get("/", func(c fiber.Ctx) error {
		return c.SendString("ok")
	})

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("html request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	assertDefaultSecurityHeaders(t, response, false)
}

func TestSecurityHeadersMiddlewareSetsHeadersOnAPIResponses(t *testing.T) {
	app := fiber.New()
	app.Use(securityHeadersMiddleware(false))
	app.Get("/api/ping", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{"ok": true})
	})

	request := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("api request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	assertDefaultSecurityHeaders(t, response, false)
}

func TestSecurityHeadersMiddlewareAddsHSTSWhenSecureCookiesEnabled(t *testing.T) {
	app := fiber.New()
	app.Use(securityHeadersMiddleware(true))
	app.Get("/", func(c fiber.Ctx) error {
		return c.SendString("ok")
	})

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("secure html request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	assertDefaultSecurityHeaders(t, response, true)
}

// TestOvumcyErrorHandlerMasksRawErrorsAndEnvelopesFiberErrors pins the two ends
// of the top-level handler: an explicit *fiber.Error keeps its status and is
// answered through the shared mapped-error envelope, and a raw error is
// answered as a generic 500 through the same envelope with none of its text.
//
// It previously asserted the OPPOSITE for the *fiber.Error arm — that the body
// was fiber's bare "Forbidden" — which is what let every status other than
// 413/431 answer in the framework's format while the envelope was documented as
// app-wide. The message a *fiber.Error carries is now never echoed: the client
// gets the stable key mapped from the status instead.
func TestOvumcyErrorHandlerMasksRawErrorsAndEnvelopesFiberErrors(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: ovumcyErrorHandler})
	app.Get("/fiber-error", func(c fiber.Ctx) error {
		return fiber.ErrForbidden
	})
	app.Get("/raw-error", func(c fiber.Ctx) error {
		return errors.New("internal users table secret column leaked")
	})
	// A *fiber.Error whose message was supplied by the app rather than by the
	// framework: whatever a caller puts in it must not reach the response either.
	app.Get("/annotated-fiber-error", func(c fiber.Ctx) error {
		return fiber.NewError(fiber.StatusBadRequest, "users.totp_secret column is null")
	})

	fiberErrResp, err := app.Test(httptest.NewRequest(http.MethodGet, "/fiber-error", nil), testConfigNoTimeout)
	if err != nil {
		t.Fatalf("fiber-error request failed: %v", err)
	}
	defer func() { _ = fiberErrResp.Body.Close() }()
	if fiberErrResp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("fiber.Error status = %d, want 403", fiberErrResp.StatusCode)
	}
	fiberBody := new(bytes.Buffer)
	_, _ = fiberBody.ReadFrom(fiberErrResp.Body)
	if fiberBody.String() == "Forbidden" {
		t.Fatalf("fiber.Error body = %q: the framework's bare text must not reach the client; the envelope is app-wide", fiberBody.String())
	}
	assertTransportErrorEnvelope(t, fiberBody.Bytes(), "forbidden", "forbidden")

	rawErrResp, err := app.Test(httptest.NewRequest(http.MethodGet, "/raw-error", nil), testConfigNoTimeout)
	if err != nil {
		t.Fatalf("raw-error request failed: %v", err)
	}
	defer func() { _ = rawErrResp.Body.Close() }()
	if rawErrResp.StatusCode != fiber.StatusInternalServerError {
		t.Fatalf("raw error status = %d, want 500", rawErrResp.StatusCode)
	}
	rawBody := new(bytes.Buffer)
	_, _ = rawBody.ReadFrom(rawErrResp.Body)
	if strings.Contains(rawBody.String(), "secret column leaked") {
		t.Fatalf("raw error body leaked internal detail: %q", rawBody.String())
	}
	assertTransportErrorEnvelope(t, rawBody.Bytes(), "internal_error", "internal")

	annotatedResp, err := app.Test(httptest.NewRequest(http.MethodGet, "/annotated-fiber-error", nil), testConfigNoTimeout)
	if err != nil {
		t.Fatalf("annotated-fiber-error request failed: %v", err)
	}
	defer func() { _ = annotatedResp.Body.Close() }()
	if annotatedResp.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("annotated fiber.Error status = %d, want 400", annotatedResp.StatusCode)
	}
	annotatedBody := new(bytes.Buffer)
	_, _ = annotatedBody.ReadFrom(annotatedResp.Body)
	if strings.Contains(annotatedBody.String(), "totp_secret") {
		t.Fatalf("fiber.Error message reached the response body: %q", annotatedBody.String())
	}
	assertTransportErrorEnvelope(t, annotatedBody.Bytes(), "bad_request", "validation")
}

// assertTransportErrorEnvelope reads the shared JSON error envelope and pins the
// stable key plus its category. Both halves matter: the key is what a client
// branches on, and error_detail proves the response came from the mapped spec
// rather than from an ad-hoc JSON body that happens to carry an "error" field.
func assertTransportErrorEnvelope(t *testing.T, body []byte, wantKey string, wantCategory string) {
	t.Helper()

	payload := map[string]any{}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("expected the shared JSON error envelope, got %q: %v", body, err)
	}
	if payload["error"] != wantKey {
		t.Fatalf("error key = %v, want %q (body %q)", payload["error"], wantKey, body)
	}
	detail, ok := payload["error_detail"].(map[string]any)
	if !ok {
		t.Fatalf("expected error_detail object, got %v (body %q)", payload["error_detail"], body)
	}
	if detail["key"] != wantKey || detail["category"] != wantCategory || detail["target"] != "global" {
		t.Fatalf("error_detail = %v, want key=%q category=%q target=global", detail, wantKey, wantCategory)
	}
}

func TestStaticManifestUsesWebManifestContentType(t *testing.T) {
	registerStaticContentTypes()

	app := fiber.New()
	app.Use("/static", newStaticAssetHandler())

	request := httptest.NewRequest(http.MethodGet, "/static/manifest.webmanifest", nil)
	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("manifest request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", response.StatusCode)
	}
	if contentType := response.Header.Get("Content-Type"); !strings.Contains(contentType, "application/manifest+json") {
		t.Fatalf("expected web manifest content type, got %q", contentType)
	}
}

// TestStaticAssetsSendCacheControlMaxAge locks the cache policy for /static:
// fiber must emit a Cache-Control max-age (built from staticAssetMaxAgeSeconds)
// so versioned assets are cached instead of heuristically revalidated. Paired
// with the ?v=<build revision> cache-buster asserted in the api render tests, a
// release still invalidates stale bundles.
func TestStaticAssetsSendCacheControlMaxAge(t *testing.T) {
	app := fiber.New()
	app.Use("/static", newStaticAssetHandler())

	request := httptest.NewRequest(http.MethodGet, "/static/manifest.webmanifest", nil)
	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("static asset request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", response.StatusCode)
	}
	want := "public, max-age=" + strconv.Itoa(staticAssetMaxAgeSeconds)
	if got := response.Header.Get("Cache-Control"); got != want {
		t.Fatalf("expected Cache-Control=%q on static asset, got %q", want, got)
	}
}

func assertDefaultSecurityHeaders(t *testing.T, response *http.Response, expectStrictTransportSecurity bool) {
	t.Helper()

	if value := response.Header.Get(headerXContentTypeOptions); value != xContentTypeOptionsNoSniff {
		t.Fatalf("expected %s=%q, got %q", headerXContentTypeOptions, xContentTypeOptionsNoSniff, value)
	}
	if value := response.Header.Get(headerReferrerPolicy); value != referrerPolicyStrictOrigin {
		t.Fatalf("expected %s=%q, got %q", headerReferrerPolicy, referrerPolicyStrictOrigin, value)
	}
	if value := response.Header.Get(headerPermissionsPolicy); value != permissionsPolicyDefault {
		t.Fatalf("expected %s=%q, got %q", headerPermissionsPolicy, permissionsPolicyDefault, value)
	}
	if value := response.Header.Get(headerCrossOriginOpenerPolicy); value != crossOriginOpenerPolicyDefault {
		t.Fatalf("expected %s=%q, got %q", headerCrossOriginOpenerPolicy, crossOriginOpenerPolicyDefault, value)
	}
	if value := response.Header.Get(headerXFrameOptions); value != xFrameOptionsDeny {
		t.Fatalf("expected %s=%q, got %q", headerXFrameOptions, xFrameOptionsDeny, value)
	}
	if value := response.Header.Get(headerContentSecurityPolicy); value != contentSecurityPolicyDefault {
		t.Fatalf("expected %s=%q, got %q", headerContentSecurityPolicy, contentSecurityPolicyDefault, value)
	}
	if value := response.Header.Get(headerStrictTransportSecurity); expectStrictTransportSecurity {
		if value != strictTransportSecurityDefault {
			t.Fatalf("expected %s=%q, got %q", headerStrictTransportSecurity, strictTransportSecurityDefault, value)
		}
	} else if value != "" {
		t.Fatalf("did not expect %s by default, got %q", headerStrictTransportSecurity, value)
	}
	if value := response.Header.Get("Cache-Control"); value != "no-store" {
		t.Fatalf("expected Cache-Control=no-store on dynamic response, got %q", value)
	}
	if value := response.Header.Get("Access-Control-Allow-Origin"); value != "" {
		t.Fatalf("did not expect Access-Control-Allow-Origin by default, got %q", value)
	}
}

// TestSecurityHeadersMiddlewareSetsNoCacheOnDynamicRoutes verifies that
// authenticated / dynamic responses carry Cache-Control: no-store so that
// bfcache cannot restore health data after logout.
func TestSecurityHeadersMiddlewareSetsNoCacheOnDynamicRoutes(t *testing.T) {
	app := fiber.New()
	app.Use(securityHeadersMiddleware(false))
	app.Get("/dashboard", func(c fiber.Ctx) error {
		return c.SendString("ok")
	})

	request := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("dynamic route request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	if value := response.Header.Get("Cache-Control"); value != "no-store" {
		t.Fatalf("expected Cache-Control=no-store on dynamic route, got %q", value)
	}
}

// TestSecurityHeadersMiddlewareDoesNotSetNoCacheOnStaticAssets verifies that
// the /static prefix is exempt from the no-store guard so static assets can
// use normal browser caching.
func TestSecurityHeadersMiddlewareDoesNotSetNoCacheOnStaticAssets(t *testing.T) {
	app := fiber.New()
	app.Use(securityHeadersMiddleware(false))
	app.Get("/static/app.js", func(c fiber.Ctx) error {
		return c.SendString("// js")
	})

	request := httptest.NewRequest(http.MethodGet, "/static/app.js", nil)
	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("static asset request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	if value := response.Header.Get("Cache-Control"); value == "no-store" {
		t.Fatalf("did not expect Cache-Control=no-store on /static asset, got %q", value)
	}
}
