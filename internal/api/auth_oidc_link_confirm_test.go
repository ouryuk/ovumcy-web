package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/ovumcy/ovumcy-web/internal/services"
)

// TestPublicOIDCLinkConfirmRouteNeverCompletesALinkWithoutAMintedCookie is the
// direct pin that the public route is closed: with no way left to obtain a
// genuine sealed link-pending cookie (startOIDCLinkConfirmation never mints
// one anymore), posting a password straight at /auth/oidc/link-confirm — the
// exact request the old self-service flow accepted — cannot complete a link,
// because the handler's very first check is for that cookie.
func TestPublicOIDCLinkConfirmRouteNeverCompletesALinkWithoutAMintedCookie(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})
	createOnboardingTestUser(t, database, "still-closed@example.com", "StrongPass1", true)

	postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password": {"StrongPass1"},
	}.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response := mustAppResponse(t, app, postRequest)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != "/login" {
		t.Fatalf("expected redirect to /login (no pending-link cookie), got %q", location)
	}
	if authCookie := responseCookie(response.Cookies(), authCookieName); authCookie != nil && strings.TrimSpace(authCookie.Value) != "" {
		t.Fatalf("expected no auth cookie from the closed public route, got %q", authCookie.Value)
	}
	if stub.lastConfirmLinkUserID != 0 {
		t.Fatalf("expected ConfirmAndLinkIdentity to never run, but it ran for user id %d", stub.lastConfirmLinkUserID)
	}
}

func TestShowOIDCLinkConfirmPageWithoutCookieRedirectsToLogin(t *testing.T) {
	t.Parallel()

	app, _ := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  newStubOIDCWorkflowService(true),
	})

	response := mustAppResponse(t, app, httptest.NewRequest(http.MethodGet, oidcLinkConfirmPath, nil))
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != "/login" {
		t.Fatalf("expected redirect to /login when no link-pending cookie, got %q", location)
	}
}

func TestShowOIDCLinkConfirmPageWithSealedCookieRendersForm(t *testing.T) {
	t.Parallel()

	app, _ := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  newStubOIDCWorkflowService(true),
	})

	payload, err := newOIDCLinkPendingPayload(time.Now().UTC(), 41, "https://idp.example", "subject-form", "owner-form@example.com")
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, payload)

	request := httptest.NewRequest(http.MethodGet, oidcLinkConfirmPath, nil)
	request.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)
	response := mustAppResponse(t, app, request)
	assertStatusCode(t, response, http.StatusOK)

	body := mustReadBodyString(t, response.Body)
	if !strings.Contains(body, "owner-form@example.com") {
		t.Fatalf("expected rendered confirm page to expose target email, got body without it")
	}
}

func TestCompleteOIDCLinkConfirmationWithoutCookieRedirectsToLoginWithExpiredKey(t *testing.T) {
	t.Parallel()

	app, _ := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  newStubOIDCWorkflowService(true),
	})

	postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password": {"anything"},
	}.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response := mustAppResponse(t, app, postRequest)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != "/login" {
		t.Fatalf("expected redirect to /login without link-pending cookie, got %q", location)
	}
	flashCookie := responseCookie(response.Cookies(), flashCookieName)
	if flashCookie == nil || strings.TrimSpace(flashCookie.Value) == "" {
		t.Fatal("expected flash cookie with expiration error")
	}
	payload := decodeFlashCookieForTest(t, flashCookie.Value)
	if payload.AuthError != authOIDCLinkConfirmExpiredErrorSpec().Key {
		t.Fatalf("expected flash auth_error %q, got %q", authOIDCLinkConfirmExpiredErrorSpec().Key, payload.AuthError)
	}
}

// TestCompleteOIDCLinkConfirmationKeepsCookieOnWrongPassword locks the
// retry-within-TTL behavior: a single wrong-password attempt must keep the
// sealed cookie so the user can retry inside the 5-minute window. Clearing
// after the first wrong attempt would prevent the rate-limited retry the
// per-IP /auth/oidc/* limiter is sized for.
func TestCompleteOIDCLinkConfirmationKeepsCookieOnWrongPassword(t *testing.T) {
	t.Parallel()

	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  newStubOIDCWorkflowService(true),
	})
	user := createOnboardingTestUser(t, database, "link-wrong@example.com", "StrongPass1", true)

	pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-wrong", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, pendingPayload)

	postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password": {"WrongPass2"},
	}.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRequest.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)

	response := mustAppResponse(t, app, postRequest)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != oidcLinkConfirmPath {
		t.Fatalf("expected redirect back to link-confirm on wrong password, got %q", location)
	}
	if cleared := responseCookie(response.Cookies(), oidcLinkPendingCookieName); cleared != nil && cleared.Value == "" {
		t.Fatal("expected link-pending cookie to remain sealed after wrong password (retry-within-TTL)")
	}
	if authCookie := responseCookie(response.Cookies(), authCookieName); authCookie != nil && strings.TrimSpace(authCookie.Value) != "" {
		t.Fatal("did not expect auth cookie on wrong-password attempt")
	}
	flashCookie := responseCookie(response.Cookies(), flashCookieName)
	if flashCookie == nil || strings.TrimSpace(flashCookie.Value) == "" {
		t.Fatal("expected flash cookie with invalid-password error")
	}
	payload := decodeFlashCookieForTest(t, flashCookie.Value)
	if payload.AuthError != authOIDCLinkConfirmInvalidPasswordErrorSpec().Key {
		t.Fatalf("expected flash auth_error %q, got %q", authOIDCLinkConfirmInvalidPasswordErrorSpec().Key, payload.AuthError)
	}
}

// TestShowOIDCLinkConfirmPageRendersLocalizedFlashError closes the render half of
// the wrong-password path above: the existing tests stop at the flash payload,
// which carries the error SPEC key, and the page used to hand that key straight
// to the template. Since the template translates ErrorKey and an unknown key
// comes back unchanged, the page displayed the raw English "sso link confirmation
// invalid password" to every language while the localized entries sat unused.
func TestShowOIDCLinkConfirmPageRendersLocalizedFlashError(t *testing.T) {
	t.Parallel()

	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  newStubOIDCWorkflowService(true),
	})
	user := createOnboardingTestUser(t, database, "link-flash-render@example.com", "StrongPass1", true)

	pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-flash-render", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	pendingCookie := oidcLinkPendingCookieName + "=" + sealLinkPendingCookieForTest(t, pendingPayload)

	postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password": {"WrongPass2"},
	}.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRequest.Header.Set("Cookie", pendingCookie)

	postResponse := mustAppResponse(t, app, postRequest)
	assertStatusCode(t, postResponse, http.StatusSeeOther)
	flashCookie := responseCookie(postResponse.Cookies(), flashCookieName)
	if flashCookie == nil || strings.TrimSpace(flashCookie.Value) == "" {
		t.Fatal("expected flash cookie with invalid-password error")
	}

	getRequest := httptest.NewRequest(http.MethodGet, oidcLinkConfirmPath, nil)
	getRequest.Header.Set("Accept-Language", "en")
	getRequest.Header.Set("Cookie", joinCookieHeader(pendingCookie, cookiePair(flashCookie)))

	getResponse := mustAppResponse(t, app, getRequest)
	assertStatusCode(t, getResponse, http.StatusOK)
	body := mustReadBodyString(t, getResponse.Body)

	specKey := authOIDCLinkConfirmInvalidPasswordErrorSpec().Key
	localeKey := services.AuthErrorTranslationKey(specKey)
	if localeKey == "" {
		t.Fatalf("error spec %q has no locale mapping — the page cannot localize it", specKey)
	}
	errorBlock := htmlAuthErrorByKey(mustParseHTMLDocument(t, body), localeKey)
	if errorBlock == nil {
		t.Fatalf("expected the link-confirm page to report the error under the locale key %s after a wrong password", localeKey)
	}
	if message := normalizeHTMLText(htmlNodeText(errorBlock)); strings.Contains(message, specKey) {
		t.Fatalf("link-confirm page rendered the raw error spec key as its message: %q", message)
	}
}

func TestCompleteOIDCLinkConfirmationWithEmptyPasswordFlashesInvalidPassword(t *testing.T) {
	t.Parallel()

	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  newStubOIDCWorkflowService(true),
	})
	user := createOnboardingTestUser(t, database, "link-empty@example.com", "StrongPass1", true)

	pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-empty", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, pendingPayload)

	postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password": {"   "},
	}.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRequest.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)

	response := mustAppResponse(t, app, postRequest)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != oidcLinkConfirmPath {
		t.Fatalf("expected redirect back to link-confirm on empty password, got %q", location)
	}
	flashCookie := responseCookie(response.Cookies(), flashCookieName)
	if flashCookie == nil {
		t.Fatal("expected flash cookie on empty password")
	}
	payload := decodeFlashCookieForTest(t, flashCookie.Value)
	if payload.AuthError != authOIDCLinkConfirmInvalidPasswordErrorSpec().Key {
		t.Fatalf("expected flash auth_error %q, got %q", authOIDCLinkConfirmInvalidPasswordErrorSpec().Key, payload.AuthError)
	}
}

func TestCompleteOIDCLinkConfirmationWithCorrectPasswordLinksAndIssuesAuthCookie(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})
	user := createOnboardingTestUser(t, database, "link-ok@example.com", "StrongPass1", true)

	pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-ok", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, pendingPayload)

	postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password": {"StrongPass1"},
	}.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRequest.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)

	response := mustAppResponse(t, app, postRequest)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != "/dashboard" {
		t.Fatalf("expected owner redirect to /dashboard after successful link, got %q", location)
	}
	if stub.lastConfirmLinkUserID != user.ID {
		t.Fatalf("expected ConfirmAndLinkIdentity to receive user id %d, got %d", user.ID, stub.lastConfirmLinkUserID)
	}
	if stub.lastConfirmLinkClaims.Issuer != "https://idp.example" || stub.lastConfirmLinkClaims.Subject != "subject-ok" {
		t.Fatalf("expected ConfirmAndLinkIdentity to receive sealed claims, got %+v", stub.lastConfirmLinkClaims)
	}
	authCookie := responseCookie(response.Cookies(), authCookieName)
	if authCookie == nil || strings.TrimSpace(authCookie.Value) == "" {
		t.Fatal("expected auth cookie after successful password challenge")
	}
	clearedLinkCookie := responseCookie(response.Cookies(), oidcLinkPendingCookieName)
	if clearedLinkCookie == nil {
		t.Fatal("expected link-pending cookie to be cleared on success")
	}
	if clearedLinkCookie.Value != "" {
		t.Fatalf("expected link-pending cookie to be cleared, got %q", clearedLinkCookie.Value)
	}
}

// TestCompleteOIDCLinkConfirmationRoutesMustChangePasswordToReset locks that
// when the target user has MustChangePassword set, the link-confirm path
// must hand off to /reset-password with a reset-password cookie and must
// NOT issue a regular auth cookie. Otherwise a forced-rotation user could
// skip the rotation by linking an OIDC identity.
func TestCompleteOIDCLinkConfirmationRoutesMustChangePasswordToReset(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})
	user := createOnboardingTestUser(t, database, "link-reset@example.com", "StrongPass1", true)
	if err := database.Model(&user).Update("must_change_password", true).Error; err != nil {
		t.Fatalf("set must_change_password: %v", err)
	}

	pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-reset", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, pendingPayload)

	postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password": {"StrongPass1"},
	}.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRequest.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)

	response := mustAppResponse(t, app, postRequest)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != "/reset-password" {
		t.Fatalf("expected redirect to /reset-password for forced rotation, got %q", location)
	}
	resetCookie := responseCookie(response.Cookies(), resetPasswordCookieName)
	if resetCookie == nil || strings.TrimSpace(resetCookie.Value) == "" {
		t.Fatal("expected reset-password cookie for forced rotation path")
	}
	if authCookie := responseCookie(response.Cookies(), authCookieName); authCookie != nil && strings.TrimSpace(authCookie.Value) != "" {
		t.Fatal("did not expect auth cookie on forced-rotation link path")
	}
}

func TestCompleteOIDCLinkConfirmationWithLocalAuthDisabledRefusesUnavailable(t *testing.T) {
	t.Parallel()

	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  newStubOIDCWorkflowService(true),
	})
	user := createOnboardingTestUser(t, database, "link-disabled@example.com", "StrongPass1", true)
	if err := database.Model(&user).Update("local_auth_enabled", false).Error; err != nil {
		t.Fatalf("disable local auth: %v", err)
	}

	pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-disabled", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, pendingPayload)

	postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password": {"StrongPass1"},
	}.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRequest.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)

	response := mustAppResponse(t, app, postRequest)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != "/login" {
		t.Fatalf("expected redirect to /login when local auth disabled mid-flow, got %q", location)
	}
	if authCookie := responseCookie(response.Cookies(), authCookieName); authCookie != nil && strings.TrimSpace(authCookie.Value) != "" {
		t.Fatal("did not expect auth cookie when local auth disabled mid-flow")
	}
	flashCookie := responseCookie(response.Cookies(), flashCookieName)
	if flashCookie == nil {
		t.Fatal("expected flash cookie explaining the refusal")
	}
	payload := decodeFlashCookieForTest(t, flashCookie.Value)
	if payload.AuthError != authOIDCLinkConfirmUnavailableErrorSpec().Key {
		t.Fatalf("expected flash auth_error %q, got %q", authOIDCLinkConfirmUnavailableErrorSpec().Key, payload.AuthError)
	}
}

// TestCompleteOIDCLinkConfirmationRefusesEntirelyWhenLocalSignInDisabled locks
// F2: on an oidc-only instance (the operator turned the instance-level local
// sign-in toggle off), a correct password must not be accepted at all — the
// same refusal Login gives in that state (authLocalSignInDisabledErrorSpec,
// /login redirect, no auth cookie), checked at the same point in the handler
// Login checks it (first, before anything else runs).
//
// Critically, ConfirmAndLinkIdentity must NOT run either. Gating only the
// session mint and leaving the identity link itself open would not close F2:
// the link is a PERMANENT (issuer, subject) -> account binding, and the
// password that authorizes it is exactly the credential the operator
// disabled — the realistic reason to disable it being that it leaked. An
// attacker holding that leaked password could drive the OIDC callback with an
// IdP identity carrying the victim's email, hit
// ErrOIDCLinkRequiresConfirmation, post the password here, and — if the link
// were allowed through — sign in through the newly linked identity on the
// very next OIDC round-trip with no password prompt at all. That second leg is
// pinned by the last assertion in this test — ConfirmAndLinkIdentity never ran,
// read off the stub's lastConfirmLinkUserID.
func TestCompleteOIDCLinkConfirmationRefusesEntirelyWhenLocalSignInDisabled(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	stub.localPublicAuthEnabled = false
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})
	user := createOnboardingTestUser(t, database, "link-oidc-only@example.com", "StrongPass1", true)

	pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-oidc-only", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, pendingPayload)

	postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password": {"StrongPass1"},
	}.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRequest.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)

	response := mustAppResponse(t, app, postRequest)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != "/login" {
		t.Fatalf("expected redirect to /login when local sign-in is disabled, got %q", location)
	}
	if authCookie := responseCookie(response.Cookies(), authCookieName); authCookie != nil && strings.TrimSpace(authCookie.Value) != "" {
		t.Fatal("did not expect an auth cookie when local sign-in is disabled instance-wide")
	}
	flashCookie := responseCookie(response.Cookies(), flashCookieName)
	if flashCookie == nil {
		t.Fatal("expected flash cookie explaining the refusal")
	}
	payload := decodeFlashCookieForTest(t, flashCookie.Value)
	// Exactly Login's refusal spec, not a bespoke one: same helper, same key.
	wantSpec := authLocalSignInDisabledErrorSpec()
	if wantSpec.Status != fiber.StatusForbidden {
		t.Fatalf("test fixture assumption broken: authLocalSignInDisabledErrorSpec status changed to %d", wantSpec.Status)
	}
	if payload.AuthError != wantSpec.Key {
		t.Fatalf("expected flash auth_error %q (Login's own local-sign-in-disabled key), got %q", wantSpec.Key, payload.AuthError)
	}

	// The identity link must NOT have gone through: authorizing a permanent
	// binding with the disabled password is the actual defect, not merely
	// issuing a session with it.
	if stub.lastConfirmLinkUserID != 0 {
		t.Fatalf("expected ConfirmAndLinkIdentity NOT to run while local sign-in is disabled, but it ran for user id %d", stub.lastConfirmLinkUserID)
	}
}

// TestCompleteOIDCLinkConfirmationConfirmLinkErrorMappingClearsCookie locks
// that when ConfirmAndLinkIdentity fails (provider/storage errors), the
// pending cookie is cleared and the user lands back on /login. Keeping the
// cookie alive would let another submission re-trigger the failing link.
func TestCompleteOIDCLinkConfirmationConfirmLinkErrorMappingClearsCookie(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	stub.confirmLinkErr = services.ErrOIDCUnavailable
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})
	user := createOnboardingTestUser(t, database, "link-fail@example.com", "StrongPass1", true)

	pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-fail", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, pendingPayload)

	postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password": {"StrongPass1"},
	}.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRequest.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)

	response := mustAppResponse(t, app, postRequest)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != "/login" {
		t.Fatalf("expected redirect to /login on confirm-link failure, got %q", location)
	}
	clearedLinkCookie := responseCookie(response.Cookies(), oidcLinkPendingCookieName)
	if clearedLinkCookie == nil {
		t.Fatal("expected link-pending cookie to be cleared on confirm-link failure")
	}
	if clearedLinkCookie.Value != "" {
		t.Fatalf("expected link-pending cookie to be cleared, got %q", clearedLinkCookie.Value)
	}
}
