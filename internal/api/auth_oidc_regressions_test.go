package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/db"
	"github.com/ovumcy/ovumcy-web/internal/models"
	"github.com/ovumcy/ovumcy-web/internal/security"
	"github.com/ovumcy/ovumcy-web/internal/services"
	"github.com/pquerna/otp/totp"
)

type stubOIDCWorkflowService struct {
	enabled                bool
	localPublicAuthEnabled bool
	responseMode           security.OIDCResponseMode
	authURL                string
	startErr               error
	result                 services.OIDCLoginResult
	authErr                error
	lastStartState         string
	lastStartNonce         string
	lastStartVerifier      string
	lastStartDeadline      time.Time
	lastAuthCode           string
	lastAuthVerifier       string
	lastAuthExpectedNonce  string
	lastAuthDeadline       time.Time
	reauthURL              string
	reauthStartErr         error
	reauthErr              error
	lastReauthState        string
	lastReauthNonce        string
	lastReauthVerifier     string
	lastReauthCode         string
	lastReauthCodeVerifier string
	lastReauthNonceCheck   string
	lastReauthUserID       uint
	lastReauthMaxAge       time.Duration
	confirmLinkErr         error
	lastConfirmLinkUserID  uint
	lastConfirmLinkClaims  security.OIDCClaims

	// Identity-link step-up (Settings). identityLinkReauthErr, when set, is
	// returned by CompleteIdentityLinkReauth directly (simulating an exchange
	// or freshness failure) without ever reaching ConfirmAndLinkIdentity.
	// Otherwise the stub records the call and falls through to confirmLinkErr,
	// mirroring the real method's "exchange, then ConfirmAndLinkIdentity" shape.
	identityLinkReauthErr        error
	identityLinkClaims           security.OIDCClaims
	lastIdentityLinkCode         string
	lastIdentityLinkCodeVerifier string
	lastIdentityLinkNonce        string
	lastIdentityLinkUserID       uint
	lastIdentityLinkMaxAge       time.Duration
}

func (stub *stubOIDCWorkflowService) Enabled() bool {
	return stub.enabled
}

func (stub *stubOIDCWorkflowService) LocalPublicAuthEnabled() bool {
	if !stub.enabled {
		return true
	}
	if !stub.localPublicAuthEnabled {
		return false
	}
	return true
}

func (stub *stubOIDCWorkflowService) ResponseMode() security.OIDCResponseMode {
	if stub.responseMode == "" {
		return security.OIDCResponseModeFormPost
	}
	return stub.responseMode
}

func (stub *stubOIDCWorkflowService) StartAuth(ctx context.Context, state string, nonce string, codeVerifier string) (string, error) {
	stub.lastStartState = state
	stub.lastStartNonce = nonce
	stub.lastStartVerifier = codeVerifier
	if deadline, ok := ctx.Deadline(); ok {
		stub.lastStartDeadline = deadline
	}
	if stub.startErr != nil {
		return "", stub.startErr
	}
	return stub.authURL, nil
}

func (stub *stubOIDCWorkflowService) Authenticate(ctx context.Context, code string, codeVerifier string, expectedNonce string, _ time.Time) (services.OIDCLoginResult, error) {
	stub.lastAuthCode = code
	stub.lastAuthVerifier = codeVerifier
	stub.lastAuthExpectedNonce = expectedNonce
	if deadline, ok := ctx.Deadline(); ok {
		stub.lastAuthDeadline = deadline
	}
	if stub.authErr != nil {
		// The real OIDC service returns both the populated result and the
		// ErrOIDCLinkRequiresConfirmation error so the handler can hand off
		// to the password-confirmation step with the pending-link payload.
		// Mirror that contract here; for every other error the result stays
		// zero.
		if errors.Is(stub.authErr, services.ErrOIDCLinkRequiresConfirmation) {
			return stub.result, stub.authErr
		}
		return services.OIDCLoginResult{}, stub.authErr
	}
	return stub.result, nil
}

func (stub *stubOIDCWorkflowService) StartReauth(_ context.Context, state string, nonce string, codeVerifier string) (string, error) {
	stub.lastReauthState = state
	stub.lastReauthNonce = nonce
	stub.lastReauthVerifier = codeVerifier
	if stub.reauthStartErr != nil {
		return "", stub.reauthStartErr
	}
	if stub.reauthURL != "" {
		return stub.reauthURL, nil
	}
	return stub.authURL, nil
}

func (stub *stubOIDCWorkflowService) ValidateReauthExchange(_ context.Context, code string, codeVerifier string, expectedNonce string, expectedUserID uint, maxAuthAge time.Duration, _ time.Time) error {
	stub.lastReauthCode = code
	stub.lastReauthCodeVerifier = codeVerifier
	stub.lastReauthNonceCheck = expectedNonce
	stub.lastReauthUserID = expectedUserID
	stub.lastReauthMaxAge = maxAuthAge
	return stub.reauthErr
}

func (stub *stubOIDCWorkflowService) ConfirmAndLinkIdentity(ctx context.Context, targetUserID uint, claims security.OIDCClaims, _ time.Time) error {
	stub.lastConfirmLinkUserID = targetUserID
	stub.lastConfirmLinkClaims = claims
	return stub.confirmLinkErr
}

func (stub *stubOIDCWorkflowService) CompleteIdentityLinkReauth(_ context.Context, code string, codeVerifier string, expectedNonce string, targetUserID uint, maxAuthAge time.Duration, _ time.Time) error {
	stub.lastIdentityLinkCode = code
	stub.lastIdentityLinkCodeVerifier = codeVerifier
	stub.lastIdentityLinkNonce = expectedNonce
	stub.lastIdentityLinkUserID = targetUserID
	stub.lastIdentityLinkMaxAge = maxAuthAge
	if stub.identityLinkReauthErr != nil {
		return stub.identityLinkReauthErr
	}
	stub.lastConfirmLinkUserID = targetUserID
	stub.lastConfirmLinkClaims = stub.identityLinkClaims
	return stub.confirmLinkErr
}

func TestLoginPageWithOIDCEnabledShowsSSOButton(t *testing.T) {
	t.Parallel()

	app, _ := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  newStubOIDCWorkflowService(true),
	})

	request := httptest.NewRequest(http.MethodGet, "/login", nil)
	request.Header.Set("Accept-Language", "en")
	response := mustAppResponse(t, app, request)
	assertStatusCode(t, response, http.StatusOK)

	rendered := mustReadBodyString(t, response.Body)
	assertBodyContainsAll(t, rendered,
		// Structural hook only — the rendered SSO caption is Playwright's
		// subject (e2e/auth-oidc.spec.ts), sourced from the catalogue.
		bodyStringMatch{fragment: "data-auth-sso-cta", message: "expected SSO CTA marker in login page"},
	)
}

func TestOIDCStartRedirectSetsSealedStateCookie(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	stub.authURL = "https://id.example.com/authorize"
	app, _ := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})

	response := mustAppResponse(t, app, httptest.NewRequest(http.MethodGet, "/auth/oidc/start", nil))
	assertStatusCode(t, response, http.StatusTemporaryRedirect)
	if location := response.Header.Get("Location"); location != stub.authURL {
		t.Fatalf("expected provider redirect %q, got %q", stub.authURL, location)
	}
	if stub.lastStartState == "" || stub.lastStartNonce == "" || stub.lastStartVerifier == "" {
		t.Fatal("expected OIDC start flow to generate state, nonce, and PKCE verifier")
	}
	assertOIDCDeadline(t, stub.lastStartDeadline)

	stateCookie := responseCookie(response.Cookies(), oidcStateCookieName)
	if stateCookie == nil {
		t.Fatal("expected sealed OIDC state cookie")
	}
	if !stateCookie.HttpOnly {
		t.Fatal("expected OIDC state cookie HttpOnly=true")
	}
	if !stateCookie.Secure {
		t.Fatal("expected OIDC state cookie Secure=true")
	}
	if stateCookie.SameSite != http.SameSiteNoneMode {
		t.Fatalf("expected OIDC state cookie SameSite=None, got %v", stateCookie.SameSite)
	}
	if stateCookie.Path != security.OIDCCallbackPath {
		t.Fatalf("expected OIDC state cookie path %q, got %q", security.OIDCCallbackPath, stateCookie.Path)
	}
	if strings.Contains(stateCookie.Value, stub.lastStartState) || strings.Contains(stateCookie.Value, stub.lastStartNonce) {
		t.Fatalf("did not expect sealed OIDC state cookie to expose state or nonce in plaintext: %q", stateCookie.Value)
	}
}

func TestOIDCStartFailureClearsStateCookieAndFlashesLoginError(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	stub.startErr = services.ErrOIDCUnavailable
	app, _ := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})

	response := mustAppResponse(t, app, httptest.NewRequest(http.MethodGet, "/auth/oidc/start", nil))
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != "/login" {
		t.Fatalf("expected redirect to /login, got %q", location)
	}
	assertOIDCDeadline(t, stub.lastStartDeadline)

	stateCookie := responseCookie(response.Cookies(), oidcStateCookieName)
	if stateCookie == nil {
		t.Fatal("expected OIDC state cookie to be cleared on start failure")
	}
	if stateCookie.Value != "" {
		t.Fatalf("expected cleared OIDC state cookie, got %q", stateCookie.Value)
	}
	flashCookie := responseCookie(response.Cookies(), flashCookieName)
	if flashCookie == nil || strings.TrimSpace(flashCookie.Value) == "" {
		t.Fatal("expected flash cookie on OIDC start failure")
	}
}

func TestOIDCCallbackSkipsCSRFAndFallsBackToStateValidation(t *testing.T) {
	t.Parallel()

	app, _ := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		enableCSRF:   true,
		oidcService:  newStubOIDCWorkflowService(true),
	})

	request := httptest.NewRequest(http.MethodPost, security.OIDCCallbackPath, strings.NewReader(url.Values{
		"state": {"missing"},
		"code":  {"provider-code"},
	}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response := mustAppResponse(t, app, request)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != "/login" {
		t.Fatalf("expected redirect to /login, got %q", location)
	}
	if flashValue := responseCookieValue(response.Cookies(), flashCookieName); flashValue == "" {
		t.Fatal("expected flash cookie for invalid OIDC callback")
	}
}

func TestOIDCCallbackSuccessIssuesLocalAuthCookie(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	stub.authURL = "https://id.example.com/authorize"
	stub.result = services.OIDCLoginResult{
		User: models.User{
			ID:                  11,
			Role:                models.RoleOwner,
			AuthSessionVersion:  1,
			OnboardingCompleted: true,
		},
		NewlyLinked: true,
	}
	app, _ := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})

	startResponse := mustAppResponse(t, app, httptest.NewRequest(http.MethodGet, "/auth/oidc/start", nil))
	assertStatusCode(t, startResponse, http.StatusTemporaryRedirect)
	stateCookie := responseCookie(startResponse.Cookies(), oidcStateCookieName)
	if stateCookie == nil {
		t.Fatal("expected OIDC state cookie from start flow")
	}

	callbackRequest := httptest.NewRequest(http.MethodPost, security.OIDCCallbackPath, strings.NewReader(url.Values{
		"state": {stub.lastStartState},
		"code":  {"provider-code"},
	}.Encode()))
	callbackRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	callbackRequest.Header.Set("Cookie", stateCookie.String())

	callbackResponse := mustAppResponse(t, app, callbackRequest)
	assertStatusCode(t, callbackResponse, http.StatusSeeOther)
	if location := callbackResponse.Header.Get("Location"); location != "/dashboard" {
		t.Fatalf("expected owner redirect to /dashboard, got %q", location)
	}
	if stub.lastAuthCode != "provider-code" {
		t.Fatalf("expected callback code to reach OIDC service, got %q", stub.lastAuthCode)
	}
	if stub.lastAuthVerifier != stub.lastStartVerifier {
		t.Fatalf("expected callback to reuse PKCE verifier from state cookie, got %q", stub.lastAuthVerifier)
	}
	if stub.lastAuthExpectedNonce != stub.lastStartNonce {
		t.Fatalf("expected callback to reuse nonce from state cookie, got %q", stub.lastAuthExpectedNonce)
	}
	assertOIDCDeadline(t, stub.lastAuthDeadline)

	authCookie := responseCookie(callbackResponse.Cookies(), authCookieName)
	if authCookie == nil || strings.TrimSpace(authCookie.Value) == "" {
		t.Fatal("expected local auth cookie after successful OIDC callback")
	}
	if strings.Contains(authCookie.Value, "provider-code") {
		t.Fatalf("did not expect auth cookie to expose provider code: %q", authCookie.Value)
	}
	clearedStateCookie := responseCookie(callbackResponse.Cookies(), oidcStateCookieName)
	if clearedStateCookie == nil {
		t.Fatal("expected OIDC state cookie to be cleared after callback")
	}
	if clearedStateCookie.Value != "" {
		t.Fatalf("expected cleared OIDC state cookie, got %q", clearedStateCookie.Value)
	}
}

func TestOIDCCallbackProviderErrorRedirectsToLoginWithoutLeakingProviderError(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	stub.authURL = "https://id.example.com/authorize"
	app, _ := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})

	startResponse := mustAppResponse(t, app, httptest.NewRequest(http.MethodGet, "/auth/oidc/start", nil))
	stateCookie := responseCookie(startResponse.Cookies(), oidcStateCookieName)
	if stateCookie == nil {
		t.Fatal("expected OIDC state cookie from start flow")
	}

	callbackRequest := httptest.NewRequest(http.MethodPost, security.OIDCCallbackPath, strings.NewReader(url.Values{
		"state":             {stub.lastStartState},
		"error":             {"access_denied"},
		"error_description": {"operator rejected sign-in"},
	}.Encode()))
	callbackRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	callbackRequest.Header.Set("Cookie", stateCookie.String())

	callbackResponse := mustAppResponse(t, app, callbackRequest)
	assertStatusCode(t, callbackResponse, http.StatusSeeOther)
	if location := callbackResponse.Header.Get("Location"); location != "/login" {
		t.Fatalf("expected redirect to /login, got %q", location)
	}
	if strings.Contains(callbackResponse.Header.Get("Location"), "access_denied") {
		t.Fatal("did not expect provider error in callback redirect")
	}
	if stub.lastAuthCode != "" {
		t.Fatalf("did not expect OIDC authenticate call on provider error, got %q", stub.lastAuthCode)
	}

	flashCookie := responseCookie(callbackResponse.Cookies(), flashCookieName)
	if flashCookie == nil || strings.TrimSpace(flashCookie.Value) == "" {
		t.Fatal("expected flash cookie on OIDC provider error")
	}
	if strings.Contains(flashCookie.Value, "access_denied") || strings.Contains(flashCookie.Value, "operator rejected sign-in") {
		t.Fatalf("did not expect provider error details in flash cookie: %q", flashCookie.Value)
	}
}

func TestOIDCCallbackAccountUnavailableRedirectsToLogin(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	stub.authURL = "https://id.example.com/authorize"
	stub.authErr = services.ErrOIDCAccountUnavailable
	app, _ := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})

	startResponse := mustAppResponse(t, app, httptest.NewRequest(http.MethodGet, "/auth/oidc/start", nil))
	stateCookie := responseCookie(startResponse.Cookies(), oidcStateCookieName)
	if stateCookie == nil {
		t.Fatal("expected OIDC state cookie from start flow")
	}

	callbackRequest := httptest.NewRequest(http.MethodPost, security.OIDCCallbackPath, strings.NewReader(url.Values{
		"state": {stub.lastStartState},
		"code":  {"provider-code"},
	}.Encode()))
	callbackRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	callbackRequest.Header.Set("Cookie", stateCookie.String())

	callbackResponse := mustAppResponse(t, app, callbackRequest)
	assertStatusCode(t, callbackResponse, http.StatusSeeOther)
	if location := callbackResponse.Header.Get("Location"); location != "/login" {
		t.Fatalf("expected redirect to /login, got %q", location)
	}
	assertOIDCDeadline(t, stub.lastAuthDeadline)

	if authCookie := responseCookie(callbackResponse.Cookies(), authCookieName); authCookie != nil && strings.TrimSpace(authCookie.Value) != "" {
		t.Fatal("did not expect auth cookie on unavailable OIDC account")
	}
	flashCookie := responseCookie(callbackResponse.Cookies(), flashCookieName)
	if flashCookie == nil || strings.TrimSpace(flashCookie.Value) == "" {
		t.Fatal("expected flash cookie on unavailable OIDC account")
	}
}

func TestOIDCCallbackResetRequiredRedirectsToResetPassword(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	stub.authURL = "https://id.example.com/authorize"
	stub.result = services.OIDCLoginResult{
		User: models.User{
			ID:                 13,
			Role:               models.RoleOwner,
			AuthSessionVersion: 1,
			PasswordHash:       "$2a$10$0123456789abcdef01234uVwxyzABCD0123456789abcdef01234",
			MustChangePassword: true,
		},
		// The stub bypasses OIDCLoginService.Authenticate's own computation,
		// so RequiresPasswordReset is set here exactly as the real service
		// would derive it for a MustChangePassword account — the handler
		// branch under test consumes this field, not the raw
		// User.MustChangePassword.
		RequiresPasswordReset: true,
	}
	app, _ := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})

	startResponse := mustAppResponse(t, app, httptest.NewRequest(http.MethodGet, "/auth/oidc/start", nil))
	stateCookie := responseCookie(startResponse.Cookies(), oidcStateCookieName)
	if stateCookie == nil {
		t.Fatal("expected OIDC state cookie from start flow")
	}

	callbackRequest := httptest.NewRequest(http.MethodPost, security.OIDCCallbackPath, strings.NewReader(url.Values{
		"state": {stub.lastStartState},
		"code":  {"provider-code"},
	}.Encode()))
	callbackRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	callbackRequest.Header.Set("Cookie", stateCookie.String())

	callbackResponse := mustAppResponse(t, app, callbackRequest)
	assertStatusCode(t, callbackResponse, http.StatusSeeOther)
	if location := callbackResponse.Header.Get("Location"); location != "/reset-password" {
		t.Fatalf("expected redirect to /reset-password, got %q", location)
	}
	assertOIDCDeadline(t, stub.lastAuthDeadline)

	resetCookie := responseCookie(callbackResponse.Cookies(), resetPasswordCookieName)
	if resetCookie == nil || strings.TrimSpace(resetCookie.Value) == "" {
		t.Fatal("expected reset-password cookie for forced OIDC reset")
	}
	if authCookie := responseCookie(callbackResponse.Cookies(), authCookieName); authCookie != nil && strings.TrimSpace(authCookie.Value) != "" {
		t.Fatal("did not expect auth cookie on forced OIDC reset")
	}
}

// TestOIDCCallbackForLinkedTOTPAccountGatesOnTheSecondFactor pins session
// issuance parity (docs/security/oidc-and-sessions.md) between the OIDC login
// path and the local login path: an OIDC callback that resolves to an
// already-linked identity whose account has TOTP enabled must NOT mint an
// ovumcy_auth cookie directly off the exchange. It has to set the same
// pending-TOTP cookie the local login path sets (RequiresTOTP, mirroring
// LoginResult) and land on /auth/2fa; only completing that challenge may
// issue the session. Before this fix CompleteOIDCLogin fell straight through
// to setAuthCookie with no TOTP check anywhere on the path.
func TestOIDCCallbackForLinkedTOTPAccountGatesOnTheSecondFactor(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	stub.authURL = "https://id.example.com/authorize"

	secretKey := []byte(testHandlerSecretKey)
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})
	user := createOnboardingTestUser(t, database, "oidc-totp@example.com", "StrongPass1", true)
	rawSecret := setupTOTPForUser(t, database, user.ID, secretKey)

	var linked models.User
	if err := database.First(&linked, user.ID).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if !linked.TOTPEnabled {
		t.Fatal("expected TOTP enabled on the account after setup")
	}

	// The stub bypasses OIDCLoginService.Authenticate's own computation, so the
	// result carries RequiresTOTP exactly as the real service would derive it
	// for this account (TOTP enabled, MustChangePassword false) — the handler
	// gate under test is what consumes this field, not what computes it. Logout
	// is also populated, as buildLogoutState would for a provider with
	// end-session support, so the callback has to stage it under an opaque id
	// rather than discard it — the parity this test exists to pin.
	stub.result = services.OIDCLoginResult{
		User:         linked,
		RequiresTOTP: true,
		Logout: &services.OIDCLogoutState{
			UserID:                linked.ID,
			EndSessionEndpoint:    "https://idp.example.com/logout",
			IDTokenHint:           "eyJhbGciOiJSUzI1NiJ9.header.signature",
			PostLogoutRedirectURL: "https://app.example.com/",
		},
	}

	startResponse := mustAppResponse(t, app, httptest.NewRequest(http.MethodGet, "/auth/oidc/start", nil))
	stateCookie := responseCookie(startResponse.Cookies(), oidcStateCookieName)
	if stateCookie == nil {
		t.Fatal("expected OIDC state cookie from start flow")
	}

	callbackRequest := httptest.NewRequest(http.MethodPost, security.OIDCCallbackPath, strings.NewReader(url.Values{
		"state": {stub.lastStartState},
		"code":  {"provider-code"},
	}.Encode()))
	callbackRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	callbackRequest.Header.Set("Cookie", stateCookie.String())

	callbackResponse := mustAppResponse(t, app, callbackRequest)
	assertStatusCode(t, callbackResponse, http.StatusSeeOther)
	if location := callbackResponse.Header.Get("Location"); location != "/auth/2fa" {
		t.Fatalf("expected redirect to /auth/2fa, got %q", location)
	}
	if authCookie := responseCookie(callbackResponse.Cookies(), authCookieName); authCookie != nil && strings.TrimSpace(authCookie.Value) != "" {
		t.Fatal("did not expect an auth cookie before the TOTP challenge is completed")
	}
	pendingCookie := responseCookie(callbackResponse.Cookies(), totpPendingCookieName)
	if pendingCookie == nil || strings.TrimSpace(pendingCookie.Value) == "" {
		t.Fatal("expected a TOTP pending cookie from the OIDC callback")
	}

	codec, err := newSecureCookieCodec(secretKey)
	if err != nil {
		t.Fatalf("newSecureCookieCodec: %v", err)
	}
	decoded, err := codec.open(totpPendingCookieName, pendingCookie.Value)
	if err != nil {
		t.Fatalf("open pending cookie: %v", err)
	}
	var pendingPayload totpPendingCookiePayload
	if err := json.Unmarshal(decoded, &pendingPayload); err != nil {
		t.Fatalf("unmarshal pending payload: %v", err)
	}
	if pendingPayload.UserID != linked.ID {
		t.Fatalf("pending cookie user_id = %d, want %d", pendingPayload.UserID, linked.ID)
	}
	pendingLogoutStateID := strings.TrimSpace(pendingPayload.OIDCLogoutStateID)
	if pendingLogoutStateID == "" {
		t.Fatal("expected the pending cookie to carry an opaque OIDC logout-state id, since the stubbed result carries provider-logout material")
	}

	logoutStateSvc := services.NewOIDCLogoutStateService(db.NewRepositories(database).OIDCLogout)
	stagedState, stagedFound, err := logoutStateSvc.Load(context.Background(), pendingLogoutStateID, linked.ID, time.Now().UTC())
	if err != nil {
		t.Fatalf("load staged logout state: %v", err)
	}
	if !stagedFound || stagedState.EndSessionEndpoint != stub.result.Logout.EndSessionEndpoint {
		t.Fatalf("expected the callback to stage the provider-logout material under the opaque id, got found=%v state=%#v", stagedFound, stagedState)
	}

	// Completing the challenge with a valid code is what may issue the
	// session — never the callback itself.
	code, err := totp.GenerateCode(rawSecret, time.Now())
	if err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}
	challengeRequest := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/2fa-challenge", strings.NewReader(url.Values{
		"code": {code},
	}.Encode()))
	challengeRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	challengeRequest.Header.Set("Cookie", totpPendingCookieName+"="+pendingCookie.Value)

	challengeResponse := mustAppResponse(t, app, challengeRequest)
	assertStatusCode(t, challengeResponse, http.StatusSeeOther)
	sessionCookie := responseCookie(challengeResponse.Cookies(), authCookieName)
	if sessionCookie == nil || strings.TrimSpace(sessionCookie.Value) == "" {
		t.Fatal("expected an auth cookie after completing the TOTP challenge")
	}

	// The provider-logout material must have followed the session onto its
	// real id — the whole point of staging it under the opaque id above — and
	// the staging row itself must be gone rather than left behind as a second,
	// orphaned copy.
	newSessionID := mustExtractAuthSessionIDFromCookieHeader(t, sessionCookie.Name+"="+sessionCookie.Value)
	movedState, movedFound, err := logoutStateSvc.Load(context.Background(), newSessionID, linked.ID, time.Now().UTC())
	if err != nil {
		t.Fatalf("load relocated logout state: %v", err)
	}
	if !movedFound || movedState.EndSessionEndpoint != stub.result.Logout.EndSessionEndpoint {
		t.Fatalf("expected the TOTP challenge to relocate the logout state onto the new session id, got found=%v state=%#v", movedFound, movedState)
	}
	_, stillStaged, err := logoutStateSvc.Load(context.Background(), pendingLogoutStateID, linked.ID, time.Now().UTC())
	if err != nil {
		t.Fatalf("load staging row after relocation: %v", err)
	}
	if stillStaged {
		t.Fatal("expected the opaque staging row to be deleted once its state moved to the real session id")
	}
}

// TestOIDCCallbackForLinkedTOTPAccountWithNoLogoutStateCompletesChallengeCleanly
// covers the other half of the same parity: when the OIDC result carries no
// provider-logout material at all (Logout == nil — no end_session_endpoint,
// or provider logout disabled), the pending cookie carries no logout-state id,
// completing the challenge mints the session with no OIDC logout row attached
// to it, and the bridge cookie is cleared exactly as the direct, non-gated
// OIDC success path clears it.
func TestOIDCCallbackForLinkedTOTPAccountWithNoLogoutStateCompletesChallengeCleanly(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	stub.authURL = "https://id.example.com/authorize"

	secretKey := []byte(testHandlerSecretKey)
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})
	user := createOnboardingTestUser(t, database, "oidc-totp-no-logout@example.com", "StrongPass1", true)
	rawSecret := setupTOTPForUser(t, database, user.ID, secretKey)

	var linked models.User
	if err := database.First(&linked, user.ID).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}

	stub.result = services.OIDCLoginResult{
		User:         linked,
		RequiresTOTP: true,
		Logout:       nil,
	}

	startResponse := mustAppResponse(t, app, httptest.NewRequest(http.MethodGet, "/auth/oidc/start", nil))
	stateCookie := responseCookie(startResponse.Cookies(), oidcStateCookieName)
	if stateCookie == nil {
		t.Fatal("expected OIDC state cookie from start flow")
	}
	callbackRequest := httptest.NewRequest(http.MethodPost, security.OIDCCallbackPath, strings.NewReader(url.Values{
		"state": {stub.lastStartState},
		"code":  {"provider-code"},
	}.Encode()))
	callbackRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	callbackRequest.Header.Set("Cookie", stateCookie.String())
	callbackResponse := mustAppResponse(t, app, callbackRequest)
	assertStatusCode(t, callbackResponse, http.StatusSeeOther)

	pendingCookie := responseCookie(callbackResponse.Cookies(), totpPendingCookieName)
	if pendingCookie == nil || strings.TrimSpace(pendingCookie.Value) == "" {
		t.Fatal("expected a TOTP pending cookie from the OIDC callback")
	}
	codec, err := newSecureCookieCodec(secretKey)
	if err != nil {
		t.Fatalf("newSecureCookieCodec: %v", err)
	}
	decoded, err := codec.open(totpPendingCookieName, pendingCookie.Value)
	if err != nil {
		t.Fatalf("open pending cookie: %v", err)
	}
	var pendingPayload totpPendingCookiePayload
	if err := json.Unmarshal(decoded, &pendingPayload); err != nil {
		t.Fatalf("unmarshal pending payload: %v", err)
	}
	if strings.TrimSpace(pendingPayload.OIDCLogoutStateID) != "" {
		t.Fatalf("expected no OIDC logout-state id when the result carries no logout material, got %q", pendingPayload.OIDCLogoutStateID)
	}

	code, err := totp.GenerateCode(rawSecret, time.Now())
	if err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}
	challengeRequest := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/2fa-challenge", strings.NewReader(url.Values{
		"code": {code},
	}.Encode()))
	challengeRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	challengeRequest.Header.Set("Cookie", totpPendingCookieName+"="+pendingCookie.Value)
	challengeResponse := mustAppResponse(t, app, challengeRequest)
	assertStatusCode(t, challengeResponse, http.StatusSeeOther)

	sessionCookie := responseCookie(challengeResponse.Cookies(), authCookieName)
	if sessionCookie == nil || strings.TrimSpace(sessionCookie.Value) == "" {
		t.Fatal("expected an auth cookie after completing the TOTP challenge")
	}
	newSessionID := mustExtractAuthSessionIDFromCookieHeader(t, sessionCookie.Name+"="+sessionCookie.Value)

	logoutStateSvc := services.NewOIDCLogoutStateService(db.NewRepositories(database).OIDCLogout)
	_, found, err := logoutStateSvc.Load(context.Background(), newSessionID, linked.ID, time.Now().UTC())
	if err != nil {
		t.Fatalf("load logout state for new session: %v", err)
	}
	if found {
		t.Fatal("expected no OIDC logout state attached to a session minted with no logout material to carry")
	}

	bridgeCookie := responseCookie(challengeResponse.Cookies(), oidcLogoutBridgeCookieName)
	if bridgeCookie == nil || strings.TrimSpace(bridgeCookie.Value) != "" {
		t.Fatal("expected the TOTP challenge to clear the OIDC logout bridge cookie, same as every other session-mint path")
	}
}

func newStubOIDCWorkflowService(enabled bool) *stubOIDCWorkflowService {
	return &stubOIDCWorkflowService{
		enabled:                enabled,
		localPublicAuthEnabled: true,
	}
}

func assertOIDCDeadline(t *testing.T, deadline time.Time) {
	t.Helper()

	if deadline.IsZero() {
		t.Fatal("expected bounded OIDC context deadline")
	}
	remaining := time.Until(deadline)
	if remaining < 5*time.Second || remaining > 15*time.Second {
		t.Fatalf("expected OIDC deadline near %s, got remaining %s", oidcExternalRequestTimeout, remaining)
	}
}

// TestOIDCCallbackPersistsProviderLogoutStateOnSuccessfulLogin drives a full
// form_post OIDC login whose Authenticate result carries a provider logout state
// (result.Logout != nil), so CompleteOIDCLogin takes the L122 Save arm:
//
//	if err := handler.oidcLogoutStateSvc.Save(...); err != nil { redirect /login }
//
// The Save runs against the real test store and SUCCEEDS (err == nil), so on the
// original code the handler proceeds to issue the session and redirect to the
// owner's post-login path. The CONDITIONALS_NEGATION mutant flips the guard to
// `err == nil`, which treats a SUCCESSFUL save as a failure: it logs an error,
// clears the auth cookies, and redirects to /login — breaking every OIDC login
// that also sets up a provider-logout bridge. That branch is otherwise only
// exercised by the e2e OIDC lanes (skipped in default CI), so absent this test
// the mutant survives the unit suite.
//
// Asserting the authenticated redirect + a live auth cookie + the persisted
// logout state pins the success semantics and fails red under the mutation.
func TestOIDCCallbackPersistsProviderLogoutStateOnSuccessfulLogin(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	stub.authURL = "https://id.example.com/authorize"
	result := newOwnerOIDCLoginResult()
	result.Logout = &services.OIDCLogoutState{
		UserID:                result.User.ID,
		EndSessionEndpoint:    "https://id.example.com/logout",
		IDTokenHint:           "eyJhbGciOiJSUzI1NiJ9.header.signature",
		PostLogoutRedirectURL: "https://app.example.com/login",
	}
	stub.result = result

	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})

	startResponse := mustAppResponse(t, app, httptest.NewRequest(http.MethodGet, "/auth/oidc/start", nil))
	stateCookie := responseCookie(startResponse.Cookies(), oidcStateCookieName)
	if stateCookie == nil {
		t.Fatal("expected OIDC state cookie from start flow")
	}

	callbackRequest := httptest.NewRequest(http.MethodPost, security.OIDCCallbackPath, strings.NewReader(url.Values{
		"state": {stub.lastStartState},
		"code":  {"provider-code"},
	}.Encode()))
	callbackRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	callbackRequest.Header.Set("Cookie", stateCookie.String())

	callbackResponse := mustAppResponse(t, app, callbackRequest)
	assertStatusCode(t, callbackResponse, http.StatusSeeOther)

	wantLocation := services.PostLoginRedirectPath(&result.User)
	if location := callbackResponse.Header.Get("Location"); location != wantLocation {
		t.Fatalf("successful OIDC login with a provider logout state must land authenticated at %q, got %q", wantLocation, location)
	}

	authCookie := responseCookie(callbackResponse.Cookies(), authCookieName)
	if authCookie == nil || strings.TrimSpace(authCookie.Value) == "" {
		t.Fatal("expected a live auth cookie after a successful OIDC login; the logout-state save must not clear the session")
	}

	// The Save arm ran and succeeded: the provider logout state is now keyed on
	// the freshly issued session id. Loading it back proves we were on the
	// err == nil path the mutant inverts.
	newSessionID := mustExtractAuthSessionIDFromCookieHeader(t, authCookie.Name+"="+authCookie.Value)
	stateService := services.NewOIDCLogoutStateService(db.NewRepositories(database).OIDCLogout)
	saved, found, err := stateService.Load(context.Background(), newSessionID, result.User.ID, time.Now().UTC())
	if err != nil {
		t.Fatalf("load persisted logout state: %v", err)
	}
	if !found {
		t.Fatal("expected the provider logout state to be persisted on the new session id after a successful login")
	}
	if saved.EndSessionEndpoint != result.Logout.EndSessionEndpoint {
		t.Fatalf("persisted end_session_endpoint = %q, want %q", saved.EndSessionEndpoint, result.Logout.EndSessionEndpoint)
	}
}

// OIDC link-confirm handler regressions. These exercise the password-gated
// first-time-link flow added in commit d1def85 (security(auth/oidc): gate
// first-time link to existing email behind password confirmation). The
// link-pending cookie itself is covered for AAD/tamper/rotation in
// oidc_link_pending_cookie_test.go; these tests assert the routes that
// consume it: startOIDCLinkConfirmation (dispatched from CompleteOIDCLogin),
// ShowOIDCLinkConfirmPage (GET), CompleteOIDCLinkConfirmation (POST), and
// the error mapper that translates ConfirmAndLinkIdentity failures.

const testHandlerSecretKey = "test-secret-key"

func sealLinkPendingCookieForTest(t *testing.T, payload oidcLinkPendingPayload) string {
	t.Helper()
	codec, err := newSecureCookieCodec([]byte(testHandlerSecretKey))
	if err != nil {
		t.Fatalf("newSecureCookieCodec: %v", err)
	}
	serialized, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal link-pending payload: %v", err)
	}
	sealed, err := codec.seal(oidcLinkPendingCookieName, serialized)
	if err != nil {
		t.Fatalf("seal link-pending cookie: %v", err)
	}
	return sealed
}

func decodeFlashCookieForTest(t *testing.T, sealed string) FlashPayload {
	t.Helper()
	codec, err := newSecureCookieCodec([]byte(testHandlerSecretKey))
	if err != nil {
		t.Fatalf("newSecureCookieCodec: %v", err)
	}
	decoded, err := codec.open(flashCookieName, sealed)
	if err != nil {
		t.Fatalf("open flash cookie: %v", err)
	}
	payload := FlashPayload{}
	if err := json.Unmarshal(decoded, &payload); err != nil {
		t.Fatalf("unmarshal flash payload: %v", err)
	}
	return payload
}

// TestOIDCCallbackPendingLinkNeverMintsPendingCookieAndRedirectsToLogin pins
// issue #701's closure of the public link-confirm route: when
// service.Authenticate returns ErrOIDCLinkRequiresConfirmation for a target
// local user (including one with a usable local password — the case the old
// password-confirmation page used to handle), the callback must NOT seal a
// link-pending cookie and must NOT hand off to /auth/oidc/link-confirm. It
// redirects straight to /login; the only ways to complete this link now are
// the authenticated Settings step-up and the operator CLI.
func TestOIDCCallbackPendingLinkNeverMintsPendingCookieAndRedirectsToLogin(t *testing.T) {
	t.Parallel()

	stub := newStubOIDCWorkflowService(true)
	stub.authURL = "https://id.example.com/authorize"
	stub.result = services.OIDCLoginResult{
		User: models.User{
			ID:                 21,
			Role:               models.RoleOwner,
			AuthSessionVersion: 1,
			LocalAuthEnabled:   true,
			Email:              "owner@example.com",
		},
		PendingLinkClaims: &security.OIDCClaims{
			Issuer:  "https://idp.example",
			Subject: "subject-42",
			Email:   "owner@example.com",
		},
	}
	stub.authErr = services.ErrOIDCLinkRequiresConfirmation
	app, _ := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{
		cookieSecure: true,
		oidcService:  stub,
	})

	startResponse := mustAppResponse(t, app, httptest.NewRequest(http.MethodGet, "/auth/oidc/start", nil))
	stateCookie := responseCookie(startResponse.Cookies(), oidcStateCookieName)
	if stateCookie == nil {
		t.Fatal("expected OIDC state cookie from start flow")
	}

	callbackRequest := httptest.NewRequest(http.MethodPost, security.OIDCCallbackPath, strings.NewReader(url.Values{
		"state": {stub.lastStartState},
		"code":  {"provider-code"},
	}.Encode()))
	callbackRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	callbackRequest.Header.Set("Cookie", stateCookie.String())

	response := mustAppResponse(t, app, callbackRequest)
	assertStatusCode(t, response, http.StatusSeeOther)
	if location := response.Header.Get("Location"); location != "/login" {
		t.Fatalf("expected redirect to /login (public link-confirm stays closed), got %q", location)
	}
	if linkCookie := responseCookie(response.Cookies(), oidcLinkPendingCookieName); linkCookie != nil && strings.TrimSpace(linkCookie.Value) != "" {
		t.Fatalf("did not expect a link-pending cookie to ever be minted, got %q", linkCookie.Value)
	}
	if authCookie := responseCookie(response.Cookies(), authCookieName); authCookie != nil && strings.TrimSpace(authCookie.Value) != "" {
		t.Fatalf("did not expect auth cookie to be issued, got %q", authCookie.Value)
	}
	flashCookie := responseCookie(response.Cookies(), flashCookieName)
	if flashCookie == nil || strings.TrimSpace(flashCookie.Value) == "" {
		t.Fatal("expected flash cookie explaining the refusal")
	}
	payload := decodeFlashCookieForTest(t, flashCookie.Value)
	if payload.AuthError != authOIDCLinkConfirmUnavailableErrorSpec().Key {
		t.Fatalf("expected flash auth_error %q, got %q", authOIDCLinkConfirmUnavailableErrorSpec().Key, payload.AuthError)
	}
}
