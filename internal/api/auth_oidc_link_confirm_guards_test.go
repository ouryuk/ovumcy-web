package api

import (
	"bytes"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/services"
	"github.com/pquerna/otp/totp"
)

// TestCompleteOIDCLinkConfirmationRoutesAForcedResetTOTPTargetToResetWithoutASession
// is the mirror of the test above for a target carrying BOTH
// must_change_password and totp_enabled, and it pins a DECISION rather than
// merely the behaviour that happens to exist today: the forced reset outranks
// the TOTP challenge, so link-confirm must land on /reset-password with a
// reset-password cookie and must NOT issue an ovumcy_auth session.
//
// The ordering is deliberate, and it is the intentional recovery path for an
// owner whose second factor is unusable. TOTP secrets are encrypted under a key
// derived from the application secret, so after a SECRET_KEY rotation the
// stored ciphertext no longer opens and no code the authenticator produces can
// ever satisfy the challenge; the operator-forced reset
// (`ovumcy reset-password <email>`) is the way back in that
// docs/security/cryptography.md and docs/self-hosted.md instruct an operator to
// use. Making the second factor win would withdraw that escape hatch from
// precisely the accounts whose second factor is already broken. It is not a
// downgrade of session security: the reset still bumps AuthSessionVersion in
// the same atomic update that writes the new password hash
// (internal/db/user_repository_credentials.go).
//
// This handler is the sharp end of that decision, and the reason the case has
// to exist HERE and not only at the login route or in the service. It branches
// on the LoginService result's RequiresPasswordReset and has no RequiresTOTP
// branch at all — its own second-factor gate reads targetUser.TOTPEnabled and
// runs earlier. So were the service's precedence reversed, this target would
// come back with RequiresPasswordReset == false, the reset branch would be
// skipped, and control would fall through to setAuthCookie: a forced-rotation
// account handed a live session by the link-confirm route while the login route
// still refuses it. The sibling above cannot see that, because its fixture
// never enables TOTP. The submission below therefore carries a VALID totp_code
// — the handler's own gate must be satisfied for the fall-through to be
// reachable at all, and an assertion that stopped at the gate would prove
// nothing about the precedence.
//
// Read a failure here as "the decision was reversed", not as a stale assertion.
// The public declaration of this accepted risk is recorded separately from this
// test.
func TestCompleteOIDCLinkConfirmationRoutesAForcedResetTOTPTargetToResetWithoutASession(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})
	user := createOnboardingTestUser(t, database, "link-reset-totp@example.com", "StrongPass1", true)
	rawSecret := setupTOTPForUser(t, database, user.ID, []byte(testHandlerSecretKey))
	if err := database.Model(&user).Update("must_change_password", true).Error; err != nil {
		t.Fatalf("set must_change_password: %v", err)
	}

	pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-reset-totp", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, pendingPayload)

	code, err := totp.GenerateCode(rawSecret, time.Now())
	if err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}

	postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password":  {"StrongPass1"},
		"totp_code": {code},
	}.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRequest.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)

	response := mustAppResponse(t, app, postRequest)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != "/reset-password" {
		t.Fatalf("expected redirect to /reset-password for a forced-rotation target with TOTP enabled, got %q", location)
	}
	resetCookie := responseCookie(response.Cookies(), resetPasswordCookieName)
	if resetCookie == nil || strings.TrimSpace(resetCookie.Value) == "" {
		t.Fatal("expected reset-password cookie on the forced-reset recovery path")
	}
	if authCookie := responseCookie(response.Cookies(), authCookieName); authCookie != nil && strings.TrimSpace(authCookie.Value) != "" {
		t.Fatal("did not expect an auth cookie for a forced-rotation target with TOTP enabled")
	}
}

// TestMapOIDCLinkConfirmError locks the contract from
// ConfirmAndLinkIdentity-failure -> APIErrorSpec. The handler relies on this
// mapping to pick the correct flash key/status; if the mapping drifts an
// unrelated user-facing error message could surface and undermine the
// post-confirmation UX.
func TestMapOIDCLinkConfirmError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want APIErrorSpec
	}{
		{name: "link failed maps to unavailable", err: services.ErrOIDCLinkFailed, want: authOIDCUnavailableErrorSpec()},
		{name: "identity resolve failed maps to unavailable", err: services.ErrOIDCIdentityResolveFailed, want: authOIDCUnavailableErrorSpec()},
		{name: "oidc disabled maps to unavailable", err: services.ErrOIDCDisabled, want: authOIDCUnavailableErrorSpec()},
		{name: "oidc unavailable maps to unavailable", err: services.ErrOIDCUnavailable, want: authOIDCUnavailableErrorSpec()},
		{name: "unknown error falls back to authentication failed", err: errors.New("unmapped storage error"), want: authOIDCAuthenticationFailedErrorSpec()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := mapOIDCLinkConfirmError(tt.err)
			if got.Key != tt.want.Key {
				t.Fatalf("expected error key %q, got %q", tt.want.Key, got.Key)
			}
			if got.Status != tt.want.Status {
				t.Fatalf("expected status %d, got %d", tt.want.Status, got.Status)
			}
		})
	}
}

// TestMapAuthOIDCError locks the OIDCService-failure -> APIErrorSpec contract
// consumed by the sign-in/callback handlers: sentinel classes collapse onto a
// small set of enumeration-safe specs (unavailable vs authentication failed vs
// account unavailable) so provider/auth failures never leak account state
// through error granularity, and every unmapped error falls back to the
// generic authentication-failed response.
func TestMapAuthOIDCError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want APIErrorSpec
	}{
		{name: "disabled maps to unavailable", err: services.ErrOIDCDisabled, want: authOIDCUnavailableErrorSpec()},
		{name: "unavailable maps to unavailable", err: services.ErrOIDCUnavailable, want: authOIDCUnavailableErrorSpec()},
		{name: "callback invalid maps to authentication failed", err: services.ErrOIDCCallbackInvalid, want: authOIDCAuthenticationFailedErrorSpec()},
		{name: "authentication failed maps to authentication failed", err: services.ErrOIDCAuthenticationFailed, want: authOIDCAuthenticationFailedErrorSpec()},
		{name: "account unavailable maps to account unavailable", err: services.ErrOIDCAccountUnavailable, want: authOIDCAccountUnavailableErrorSpec()},
		{name: "identity resolve failed maps to unavailable", err: services.ErrOIDCIdentityResolveFailed, want: authOIDCUnavailableErrorSpec()},
		{name: "link failed maps to unavailable", err: services.ErrOIDCLinkFailed, want: authOIDCUnavailableErrorSpec()},
		{name: "provision failed maps to unavailable", err: services.ErrOIDCProvisionFailed, want: authOIDCUnavailableErrorSpec()},
		{name: "unknown falls back to authentication failed", err: errors.New("unmapped oidc error"), want: authOIDCAuthenticationFailedErrorSpec()},
	}

	for _, tt := range tests {

		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := mapAuthOIDCError(tt.err); got != tt.want {
				t.Fatalf("unexpected mapped error: got %#v want %#v", got, tt.want)
			}
		})
	}
}

// Step-up 2FA gate on /auth/oidc/link-confirm. Audit finding HIGH-1: handler
// was issuing an auth cookie after the password challenge without ever
// running the TOTP factor, while the canonical Login path (LoginService.
// Authenticate → setTOTPPendingCookie → /auth/2fa) gates session issuance
// behind TOTP for TOTPEnabled users. Attacker with the victim's password
// plus a malicious / sloppy upstream IdP could obtain a session and a
// persistent linked OIDC identity bypassing 2FA. These tests lock the
// closure of that bypass: TOTP-enabled targets MUST present a valid 6-digit
// code together with the password before the link is persisted and a
// session is issued.

func TestCompleteOIDCLinkConfirmationWithTOTPEnabledRequiresValidCode(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})
	user := createOnboardingTestUser(t, database, "link-totp-valid@example.com", "StrongPass1", true)
	rawSecret := setupTOTPForUser(t, database, user.ID, []byte(testHandlerSecretKey))

	pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-totp-valid", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, pendingPayload)

	code, err := totp.GenerateCode(rawSecret, time.Now())
	if err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}

	postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password":  {"StrongPass1"},
		"totp_code": {code},
	}.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRequest.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)

	response := mustAppResponse(t, app, postRequest)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != "/dashboard" {
		t.Fatalf("expected /dashboard after valid password+TOTP, got %q", location)
	}
	if stub.lastConfirmLinkUserID != user.ID {
		t.Fatalf("expected ConfirmAndLinkIdentity to receive user id %d, got %d", user.ID, stub.lastConfirmLinkUserID)
	}
	authCookie := responseCookie(response.Cookies(), authCookieName)
	if authCookie == nil || strings.TrimSpace(authCookie.Value) == "" {
		t.Fatal("expected auth cookie after valid password+TOTP")
	}
}

// TestCompleteOIDCLinkConfirmationWithTOTPEnabledRefusesMissingCode is the
// direct anti-regression for HIGH-1: same shape as before (sealed pending
// cookie + correct password) but no totp_code field. The handler MUST NOT
// invoke ConfirmAndLinkIdentity and MUST NOT issue an auth cookie.
func TestCompleteOIDCLinkConfirmationWithTOTPEnabledRefusesMissingCode(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})
	user := createOnboardingTestUser(t, database, "link-totp-missing@example.com", "StrongPass1", true)
	_ = setupTOTPForUser(t, database, user.ID, []byte(testHandlerSecretKey))

	pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-totp-missing", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, pendingPayload)

	postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password": {"StrongPass1"},
		// no totp_code field
	}.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRequest.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)

	response := mustAppResponse(t, app, postRequest)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != oidcLinkConfirmPath {
		t.Fatalf("expected redirect back to link-confirm on missing TOTP, got %q", location)
	}
	if stub.lastConfirmLinkUserID != 0 {
		t.Fatalf("did not expect ConfirmAndLinkIdentity to fire without TOTP, got user id %d", stub.lastConfirmLinkUserID)
	}
	if authCookie := responseCookie(response.Cookies(), authCookieName); authCookie != nil && strings.TrimSpace(authCookie.Value) != "" {
		t.Fatal("AUDIT-CRITICAL: link-confirm issued auth cookie without TOTP for TOTPEnabled user")
	}
	flashCookie := responseCookie(response.Cookies(), flashCookieName)
	if flashCookie == nil {
		t.Fatal("expected flash cookie with TOTP error")
	}
	payload := decodeFlashCookieForTest(t, flashCookie.Value)
	if payload.AuthError != totpInvalidCodeErrorSpec().Key {
		t.Fatalf("expected flash auth_error %q, got %q", totpInvalidCodeErrorSpec().Key, payload.AuthError)
	}
}

func TestCompleteOIDCLinkConfirmationWithTOTPEnabledRefusesWrongCode(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})
	user := createOnboardingTestUser(t, database, "link-totp-wrong@example.com", "StrongPass1", true)
	_ = setupTOTPForUser(t, database, user.ID, []byte(testHandlerSecretKey))

	pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-totp-wrong", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, pendingPayload)

	postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password":  {"StrongPass1"},
		"totp_code": {"000000"},
	}.Encode()))
	postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postRequest.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)

	response := mustAppResponse(t, app, postRequest)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != oidcLinkConfirmPath {
		t.Fatalf("expected redirect back to link-confirm on wrong TOTP, got %q", location)
	}
	if stub.lastConfirmLinkUserID != 0 {
		t.Fatalf("did not expect ConfirmAndLinkIdentity to fire with wrong TOTP, got user id %d", stub.lastConfirmLinkUserID)
	}
	if authCookie := responseCookie(response.Cookies(), authCookieName); authCookie != nil && strings.TrimSpace(authCookie.Value) != "" {
		t.Fatal("AUDIT-CRITICAL: link-confirm issued auth cookie with wrong TOTP")
	}
}

// alignToFreshTOTPStep sleeps into the next RFC 6238 step when the current one is
// nearly over. The replay test below must land BOTH submissions in the same
// 30-second step: each pays a bcrypt password check, so a run starting near a
// boundary would cross it and the "replayed" code would legitimately belong to the
// next step — a flake, not a finding. The margin only ever costs the tail of an
// expiring step, and this is step arithmetic, not a wall-clock assertion.
func alignToFreshTOTPStep() {
	const stepSeconds = int64(30)
	const marginSeconds = int64(3)

	if remaining := stepSeconds - time.Now().Unix()%stepSeconds; remaining <= marginSeconds {
		time.Sleep(time.Duration(remaining) * time.Second)
	}
}

// TestCompleteOIDCLinkConfirmationWithTOTPEnabledRefusesReplayedCode closes the
// last unproven clause of this flow's matrix row, which claimed that "missing /
// wrong / replayed codes refuse the link" while only missing and wrong had tests.
//
// Replay held by construction rather than by coverage: the handler calls
// TOTPService.ValidateCode, which claims the step through an atomic
// `UPDATE … WHERE totp_last_used_step < ?`. Nothing pinned that choice, so a
// refactor to a validate-only helper would keep every other test in this file
// green while turning one captured code into a reusable one for the rest of its
// 30-second window — on the surface that hands out a session for a linked account.
//
// The second attempt carries a FRESH pending cookie deliberately: the step floor
// lives on the user row, not in the link state, so the refusal must hold even when
// everything around it is new.
func TestCompleteOIDCLinkConfirmationWithTOTPEnabledRefusesReplayedCode(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})
	user := createOnboardingTestUser(t, database, "link-totp-replay@example.com", "StrongPass1", true)
	rawSecret := setupTOTPForUser(t, database, user.ID, []byte(testHandlerSecretKey))

	alignToFreshTOTPStep()
	code, err := totp.GenerateCode(rawSecret, time.Now())
	if err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}

	confirmWithCode := func(subject string) *http.Response {
		t.Helper()

		pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", subject, user.Email)
		if err != nil {
			t.Fatalf("newOIDCLinkPendingPayload: %v", err)
		}
		postRequest := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
			"password":  {"StrongPass1"},
			"totp_code": {code},
		}.Encode()))
		postRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		postRequest.Header.Set("Cookie", oidcLinkPendingCookieName+"="+sealLinkPendingCookieForTest(t, pendingPayload))
		return mustAppResponse(t, app, postRequest)
	}

	first := confirmWithCode("subject-totp-replay-first")
	assertStatusCode(t, first, http.StatusSeeOther)
	if location := first.Header.Get("Location"); location != "/dashboard" {
		t.Fatalf("test setup: the first use of a valid code must link, got %q", location)
	}

	// Forget the first link so the assertion below cannot pass on a stale value.
	stub.lastConfirmLinkUserID = 0

	second := confirmWithCode("subject-totp-replay-second")
	assertStatusCode(t, second, http.StatusSeeOther)
	if location := second.Header.Get("Location"); location != oidcLinkConfirmPath {
		t.Fatalf("expected a replayed TOTP code to bounce back to link-confirm, got %q", location)
	}
	if stub.lastConfirmLinkUserID != 0 {
		t.Fatalf("ConfirmAndLinkIdentity fired on a replayed TOTP code (user id %d)", stub.lastConfirmLinkUserID)
	}
	if authCookie := responseCookie(second.Cookies(), authCookieName); authCookie != nil && strings.TrimSpace(authCookie.Value) != "" {
		t.Fatal("AUDIT-CRITICAL: link-confirm issued an auth cookie for a replayed TOTP code")
	}
}

// TestShowOIDCLinkConfirmPageRendersTOTPFieldForTOTPEnabledTarget locks the
// page-render contract: the TOTP input must appear only when the target
// account actually has TOTP enabled. Otherwise the handler-level enforcement
// is unreachable from the UI for legitimate users.
func TestShowOIDCLinkConfirmPageRendersTOTPFieldForTOTPEnabledTarget(t *testing.T) {
	t.Parallel()

	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  newStubOIDCWorkflowService(true),
	})
	user := createOnboardingTestUser(t, database, "link-totp-render@example.com", "StrongPass1", true)
	_ = setupTOTPForUser(t, database, user.ID, []byte(testHandlerSecretKey))

	payload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-render", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, payload)

	request := httptest.NewRequest(http.MethodGet, oidcLinkConfirmPath, nil)
	request.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)
	response := mustAppResponse(t, app, request)
	assertStatusCode(t, response, http.StatusOK)

	body := mustReadBodyString(t, response.Body)
	if !strings.Contains(body, `data-link-confirm-totp`) {
		t.Fatalf("expected TOTP input wrapper for TOTPEnabled target, got body without data-link-confirm-totp")
	}
	if !strings.Contains(body, `name="totp_code"`) {
		t.Fatalf("expected totp_code field on link-confirm form for TOTPEnabled target")
	}
}

// TestShowOIDCLinkConfirmPageHidesTOTPFieldForNonTOTPTarget guards against
// the inverse mistake: the TOTP input must not appear for accounts that did
// not enable TOTP, otherwise the form would block legitimate confirmations.
func TestShowOIDCLinkConfirmPageHidesTOTPFieldForNonTOTPTarget(t *testing.T) {
	t.Parallel()

	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  newStubOIDCWorkflowService(true),
	})
	user := createOnboardingTestUser(t, database, "link-no-totp-render@example.com", "StrongPass1", true)

	payload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-render-no-totp", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, payload)

	request := httptest.NewRequest(http.MethodGet, oidcLinkConfirmPath, nil)
	request.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)
	response := mustAppResponse(t, app, request)
	assertStatusCode(t, response, http.StatusOK)

	body := mustReadBodyString(t, response.Body)
	if strings.Contains(body, `data-link-confirm-totp`) {
		t.Fatalf("did not expect TOTP input wrapper for non-TOTPEnabled target, got %q", body)
	}
}

// TestCompleteOIDCLinkConfirmationEmitsAuditLogOnSuccess locks the audit
// emission contract from SECURITY.md "Logging Constraints": every
// auth-link-confirm success/failure transitions through
// handler.logSecurityEvent / logSecurityError. Without this regression a
// future refactor that swallows the "linked" event would leave the
// post-incident audit trail silently incomplete.
func TestCompleteOIDCLinkConfirmationEmitsAuditLogOnSuccess(t *testing.T) {
	originalWriter := log.Writer()
	defer log.SetOutput(originalWriter)

	var output bytes.Buffer
	log.SetOutput(&output)

	stub := newStubOIDCWorkflowService(true)
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure:    true,
		oidcService:     stub,
		auditLogEnabled: true,
	})
	user := createOnboardingTestUser(t, database, "link-audit@example.com", "StrongPass1", true)

	pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-audit", user.Email)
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

	logged := output.String()
	if !strings.Contains(logged, `action="auth.oidc_link_confirm"`) {
		t.Fatalf("expected auth.oidc_link_confirm action in audit log, got %q", logged)
	}
	if !strings.Contains(logged, `outcome="linked"`) {
		t.Fatalf("expected outcome=linked in audit log after successful link, got %q", logged)
	}
}

// TestCompleteOIDCLinkConfirmationRejectsRequestWithoutCSRFToken closes the
// security.md "every state-mutating endpoint MUST be CSRF-protected at the
// middleware layer and have a regression confirming 403 when the csrf_token
// form field is missing" invariant for /auth/oidc/link-confirm. The other
// link-confirm handler regressions run on a no-CSRF app and only cover
// handler-level behavior; this test is the route-level lock.
func TestCompleteOIDCLinkConfirmationRejectsRequestWithoutCSRFToken(t *testing.T) {
	app, _ := newOnboardingTestAppWithCSRF(t)

	request := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
		"password": {"StrongPass1"},
	}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response := mustAppResponse(t, app, request)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("expected csrf middleware to reject link-confirm POST without csrf_token (403), got %d", response.StatusCode)
	}
}

// TestMapOIDCLinkConfirmPasswordError pins the password-verification error
// contract of the link-confirm step: rate-limited maps to 429 with the
// shared too-many-attempts key, reset-token issuance failures map to the
// reset-token spec, and every other failure (wrong password, unknown error)
// collapses into the generic invalid-password response.
func TestMapOIDCLinkConfirmPasswordError(t *testing.T) {
	t.Parallel()

	if got := mapOIDCLinkConfirmPasswordError(services.ErrAuthLoginRateLimited); got != authOIDCLinkConfirmRateLimitedErrorSpec() {
		t.Fatalf("rate-limited error mapped to %+v", got)
	}
	if got := mapOIDCLinkConfirmPasswordError(services.ErrLoginResetTokenIssue); got != authResetTokenCreateErrorSpec() {
		t.Fatalf("reset-token issue mapped to %+v", got)
	}
	if got := mapOIDCLinkConfirmPasswordError(services.ErrAuthInvalidCreds); got != authOIDCLinkConfirmInvalidPasswordErrorSpec() {
		t.Fatalf("invalid password mapped to %+v", got)
	}
	if got := mapOIDCLinkConfirmPasswordError(errors.New("boom")); got != authOIDCLinkConfirmInvalidPasswordErrorSpec() {
		t.Fatalf("unknown error mapped to %+v", got)
	}
}

// TestCompleteOIDCLinkConfirmationRateLimitsPasswordAttempts pins the
// link-confirm password throttle: the endpoint verifies credentials through
// the same LoginService attempt policy as the login form, so once the
// per-(client, identity) failure budget is exhausted even the CORRECT
// password is refused with the rate-limited error and no session is issued.
// Without this, link-confirm was a faster password oracle than login,
// bounded only by the per-IP HTTP limiter.
func TestCompleteOIDCLinkConfirmationRateLimitsPasswordAttempts(t *testing.T) {
	t.Parallel()

	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  newStubOIDCWorkflowService(true),
	})
	user := createOnboardingTestUser(t, database, "link-throttle@example.com", "StrongPass1", true)

	pendingPayload, err := newOIDCLinkPendingPayload(time.Now().UTC(), user.ID, "https://idp.example", "subject-throttle", user.Email)
	if err != nil {
		t.Fatalf("newOIDCLinkPendingPayload: %v", err)
	}
	cookie := sealLinkPendingCookieForTest(t, pendingPayload)

	postWithPassword := func(password string) *http.Response {
		request := httptest.NewRequest(http.MethodPost, oidcLinkConfirmPath, strings.NewReader(url.Values{
			"password": {password},
		}.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.Header.Set("Cookie", oidcLinkPendingCookieName+"="+cookie)
		return mustAppResponse(t, app, request)
	}

	// Exhaust the shared login failure budget with wrong passwords.
	for range services.DefaultLoginAttemptsLimit {
		response := postWithPassword("WrongPass2")
		assertStatusCode(t, response, http.StatusSeeOther)
	}

	// The correct password must now be refused with the rate-limited error.
	response := postWithPassword("StrongPass1")
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != oidcLinkConfirmPath {
		t.Fatalf("expected redirect back to link-confirm when rate limited, got %q", location)
	}
	if authCookie := responseCookie(response.Cookies(), authCookieName); authCookie != nil && strings.TrimSpace(authCookie.Value) != "" {
		t.Fatal("did not expect auth cookie while rate limited")
	}
	flashCookie := responseCookie(response.Cookies(), flashCookieName)
	if flashCookie == nil || strings.TrimSpace(flashCookie.Value) == "" {
		t.Fatal("expected flash cookie with rate-limited error")
	}
	payload := decodeFlashCookieForTest(t, flashCookie.Value)
	if payload.AuthError != authOIDCLinkConfirmRateLimitedErrorSpec().Key {
		t.Fatalf("expected flash auth_error %q, got %q", authOIDCLinkConfirmRateLimitedErrorSpec().Key, payload.AuthError)
	}
}
