package api

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Whatever format is asked for, a failed read never produces a download, and
// the failure is audited as data.export egress exactly when the CSV was asked
// for.
func TestCycleHistoryReadFailureProperty(t *testing.T) {
	app, database := newOnboardingTestAppWithOptions(t, onboardingTestAppOptions{auditLogEnabled: true})
	user := createOnboardingTestUser(t, database, "cycle-history-failure@example.com", "StrongPass1", true)
	authCookie := loginAndExtractAuthCookie(t, app, user.Email, "StrongPass1")
	if err := database.Exec("DROP TABLE daily_logs").Error; err != nil {
		t.Fatalf("drop daily_logs: %v", err)
	}

	originalWriter := log.Writer()
	t.Cleanup(func() { log.SetOutput(originalWriter) })

	rapid.Check(t, func(rt *rapid.T) {
		format := rapid.OneOf(rapid.Just(cycleHistoryCSVFormat), rapid.String()).Draw(rt, "format")
		request := httptest.NewRequest(http.MethodGet, "/api/v1/stats/cycles?format="+url.QueryEscape(format), nil)
		request.Header.Set("Cookie", authCookie)

		var output bytes.Buffer
		log.SetOutput(&output)
		response, err := app.Test(request, testConfigNoTimeout)
		if err != nil {
			rt.Fatalf("request: %v", err)
		}
		defer func() { _ = response.Body.Close() }()

		if response.StatusCode != http.StatusInternalServerError {
			rt.Fatalf("status = %d, want 500", response.StatusCode)
		}
		if got := response.Header.Get("Content-Disposition"); got != "" {
			rt.Fatalf("a failed read answered with an attachment: %q", got)
		}
		audited := strings.Contains(output.String(), `export_format="stats_cycles"`)
		if audited != (format == cycleHistoryCSVFormat) {
			rt.Fatalf("format %q: audited = %t, log %q", format, audited, output.String())
		}
	})
}
