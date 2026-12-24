package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"pgregory.net/rapid"
)

// Whatever timezone header and whatever `limit` a client sends, the comparison
// never answers 200 when it cannot be computed: no session is a 401, a failed
// cycle read is a 500. The limit parameter never turns the read into an error
// of its own, so the only 500 is the repository failure.
func TestCycleComparisonFailureProperty(t *testing.T) {
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{})
	user := createOnboardingTestUser(t, database, "cycle-comparison-failure@example.com", "StrongPass1", true)
	authCookie := loginAndExtractAuthCookie(t, app, user.Email, "StrongPass1")
	if err := database.Exec("DROP TABLE daily_logs").Error; err != nil {
		t.Fatalf("drop daily_logs: %v", err)
	}

	rapid.Check(t, func(rt *rapid.T) {
		timezone := rapid.OneOf(rapid.Just("UTC"), rapid.StringMatching(`[A-Za-z0-9/_+-]{0,24}`)).Draw(rt, "timezone")
		limit := cycleComparisonLimitGen().Draw(rt, "limit")
		authenticated := rapid.Bool().Draw(rt, "authenticated")

		path := "/api/v1/stats/cycles/compare"
		if limit != "" {
			path += "?limit=" + limit
		}
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("Accept", "application/json")
		request.Header.Set(timezoneHeaderName, timezone)
		if authenticated {
			request.Header.Set("Cookie", authCookie)
		}

		response, err := app.Test(request, testConfigNoTimeout)
		if err != nil {
			rt.Fatalf("request: %v", err)
		}
		defer func() { _ = response.Body.Close() }()

		want := http.StatusUnauthorized
		if authenticated {
			want = http.StatusInternalServerError
		}
		if response.StatusCode != want {
			rt.Fatalf("authenticated=%t timezone=%q limit=%q: status = %d, want %d", authenticated, timezone, limit, response.StatusCode, want)
		}
	})
}
