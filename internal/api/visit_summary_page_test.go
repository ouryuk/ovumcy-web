package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/ovumcy/ovumcy-web/internal/models"
	"github.com/ovumcy/ovumcy-web/internal/services"
	"golang.org/x/net/html"
	"gorm.io/gorm"
)

const visitSummaryPath = "/stats/visit-summary"

// visitSummaryText is the visible text of the rendered page, with the
// skipped-icon sprite and script/style bodies left out of the walk.
func visitSummaryText(root *html.Node) string {
	var builder strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode && (node.Data == "script" || node.Data == "style" || node.Data == "svg") {
			return
		}
		if node.Type == html.TextNode {
			builder.WriteString(node.Data)
			builder.WriteByte('\n')
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
	return builder.String()
}

func visitSummaryRows(root *html.Node) []*html.Node {
	return htmlFindElements(root, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.Data == "tr" && htmlHasAttr(node, "data-visit-summary-start")
	})
}

func getVisitSummary(t *testing.T, app *fiber.App, authCookie string, target string) (*http.Response, *html.Node, string) {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, target, nil)
	request.Header.Set("Accept-Language", "en")
	request.Header.Set("Cookie", joinCookieHeader(authCookie, timezoneCookieName+"=UTC"))
	request.Header.Set(timezoneHeaderName, "UTC")

	response := mustAppResponse(t, app, request)
	defer func() { _ = response.Body.Close() }()
	body := mustReadBodyString(t, response.Body)
	return response, mustParseHTMLDocument(t, body), body
}

// seedVisitSummaryOwner creates an owner with a display name and a stored
// webhook endpoint — the two things the page must never render — and records
// four period bleeds whose cycle starts fall 90, 62, 34 and 6 days back: three
// completed 28-day cycles of four period days each, plus the open one.
func seedVisitSummaryOwner(t *testing.T, app *fiber.App, database *gorm.DB, email string) (models.User, string, time.Time) {
	t.Helper()

	user, authCookie, today := newStatsOverviewOwner(t, app, database, email)
	updateStatsOverviewUser(t, database, user, map[string]any{
		"display_name": "Visit Summary Owner",
		"webhook_url":  "ciphertext:secret-endpoint",
	})
	user.DisplayName = "Visit Summary Owner"
	for _, daysBack := range []int{90, 62, 34, 6} {
		start := services.AddCalendarDays(today, -daysBack, time.UTC)
		for offset := 0; offset < 4; offset++ {
			seedStatsOverviewLog(t, database, models.DailyLog{
				UserID:     user.ID,
				Date:       services.AddCalendarDays(start, offset, time.UTC),
				IsPeriod:   true,
				Flow:       models.FlowMedium,
				CycleStart: offset == 0,
			})
		}
	}
	return user, authCookie, today
}

func TestVisitSummaryPageListsCyclesTypicalFiguresLutealBasisAndDisclaimer(t *testing.T) {
	app, database, _ := newOnboardingTestAppWithLocation(t, time.UTC)
	_, authCookie, today := seedVisitSummaryOwner(t, app, database, "visit-summary@example.com")

	response, document, body := getVisitSummary(t, app, authCookie, visitSummaryPath)
	assertStatusCode(t, response, http.StatusOK)

	rows := visitSummaryRows(document)
	if len(rows) != 3 {
		t.Fatalf("expected three completed-cycle rows, got %d", len(rows))
	}
	wantStarts := []string{
		services.AddCalendarDays(today, -90, time.UTC).Format("2006-01-02"),
		services.AddCalendarDays(today, -62, time.UTC).Format("2006-01-02"),
		services.AddCalendarDays(today, -34, time.UTC).Format("2006-01-02"),
	}
	for index, row := range rows {
		if got := htmlAttr(row, "data-visit-summary-start"); got != wantStarts[index] {
			t.Fatalf("row %d start = %q, want %q", index, got, wantStarts[index])
		}
		if got := htmlAttr(row, "data-visit-summary-length"); got != "28" {
			t.Fatalf("row %d length = %q, want 28", index, got)
		}
		if got := htmlAttr(row, "data-visit-summary-period"); got != "4" {
			t.Fatalf("row %d period = %q, want 4", index, got)
		}
	}

	text := visitSummaryText(document)
	for _, want := range []string{
		"Visit summary",
		"Typical (median) cycle: 28 days, from 28 to 28.",
		"Typical (median) period: 4 days.",
		"Whole recorded history",
		"Predictions are estimates, not medical advice or a method of contraception.",
		"Ovumcy visit summary",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("visit summary page is missing %q", want)
		}
	}
	// The luteal line is one of the three catalogued bases, whichever the
	// owner's signals settle on; it always names the length in days.
	luteal := htmlFindElement(document, func(node *html.Node) bool {
		return node.Type == html.ElementNode && htmlHasAttr(node, "data-visit-summary-luteal")
	})
	if luteal == nil || !strings.Contains(visitSummaryText(luteal), "Luteal phase: ") {
		t.Fatal("expected a luteal basis line naming the length in days")
	}

	for _, hook := range []string{"data-visit-summary", "data-visit-summary-sheet", "data-visit-summary-typical", "data-visit-summary-table", "data-visit-summary-text", "data-visit-summary-copy", "data-visit-summary-print", "data-visit-summary-copy-status", "data-visit-summary-range", "data-visit-summary-back", "data-visit-summary-range-label", "data-visit-summary-generated", "data-visit-summary-disclaimer", "data-visit-summary-ovulation", "data-visit-summary-row", "data-visit-summary-text-section"} {
		if htmlFindElement(document, func(node *html.Node) bool { return htmlHasAttr(node, hook) }) == nil {
			t.Fatalf("page is missing the %s hook", hook)
		}
	}
	if !strings.Contains(body, `action="/stats/visit-summary"`) || !strings.Contains(body, `name="from"`) || !strings.Contains(body, `name="to"`) {
		t.Fatal("expected the range form on the page")
	}
}

func TestVisitSummaryPageCarriesNoIdentityAnywhereInItsMarkup(t *testing.T) {
	app, database, _ := newOnboardingTestAppWithLocation(t, time.UTC)
	user, authCookie, _ := seedVisitSummaryOwner(t, app, database, "visit-summary-identity@example.com")

	response, document, body := getVisitSummary(t, app, authCookie, visitSummaryPath)
	assertStatusCode(t, response, http.StatusOK)

	// The fixture must actually hold the values the page is forbidden to carry.
	if user.Email == "" || user.DisplayName == "" {
		t.Fatal("fixture owner has no email or display name; the leak check would be vacuous")
	}
	for _, forbidden := range []string{user.Email, user.DisplayName, "secret-endpoint", "webhook", "nav-user-chip"} {
		if strings.Contains(strings.ToLower(body), strings.ToLower(forbidden)) {
			t.Fatalf("visit summary markup carries %q", forbidden)
		}
	}
	// The navigation itself stays: the owner can still leave the page.
	if htmlFindElement(document, func(node *html.Node) bool { return htmlHasAttr(node, "data-nav-account-actions") }) == nil {
		t.Fatal("expected the account navigation to remain on the page")
	}
	if !htmlHasBackLink(document, "/stats") {
		t.Fatal("expected a back link to /stats")
	}
}

func htmlHasBackLink(root *html.Node, target string) bool {
	return htmlFindElement(root, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.Data == "a" && htmlHasAttr(node, "data-visit-summary-back") && htmlAttr(node, "href") == target
	}) != nil
}

func TestVisitSummaryPageHonoursTheRequestedRange(t *testing.T) {
	app, database, _ := newOnboardingTestAppWithLocation(t, time.UTC)
	_, authCookie, today := seedVisitSummaryOwner(t, app, database, "visit-summary-range@example.com")

	from := services.AddCalendarDays(today, -62, time.UTC).Format("2006-01-02")
	target := visitSummaryPath + "?from=" + from
	response, document, body := getVisitSummary(t, app, authCookie, target)
	assertStatusCode(t, response, http.StatusOK)

	// The cycles beginning 62 and 34 days back are in; the one 90 days back
	// began before the range and is out.
	if rows := visitSummaryRows(document); len(rows) != 2 {
		t.Fatalf("expected two rows for a range starting %s, got %d", from, len(rows))
	}
	if !strings.Contains(body, "From "+from) {
		t.Fatalf("expected the range label to name %s", from)
	}
	if !strings.Contains(body, `value="`+from+`"`) {
		t.Fatal("expected the range form to echo the requested from date")
	}
	// The language switch and the privacy link must carry the range along.
	// The privacy back link carries the page address, so the range must
	// survive the current-path query filter rather than being stripped.
	if !strings.Contains(body, "/privacy?back="+url.QueryEscape(target)) {
		t.Fatal("expected the page address carried into the privacy link to keep the range")
	}
}

func TestVisitSummaryPageReportsAnEmptyRangeWithoutTypicalFigures(t *testing.T) {
	app, database, _ := newOnboardingTestAppWithLocation(t, time.UTC)
	_, authCookie, today := seedVisitSummaryOwner(t, app, database, "visit-summary-empty@example.com")

	// A range entirely before the first recorded cycle.
	target := visitSummaryPath + "?from=" + services.AddCalendarDays(today, -400, time.UTC).Format("2006-01-02") + "&to=" + services.AddCalendarDays(today, -300, time.UTC).Format("2006-01-02")
	response, document, _ := getVisitSummary(t, app, authCookie, target)
	assertStatusCode(t, response, http.StatusOK)

	if rows := visitSummaryRows(document); len(rows) != 0 {
		t.Fatalf("expected no rows, got %d", len(rows))
	}
	if htmlFindElement(document, func(node *html.Node) bool { return htmlHasAttr(node, "data-visit-summary-empty") }) == nil {
		t.Fatal("expected the empty state")
	}
	if htmlFindElement(document, func(node *html.Node) bool { return htmlHasAttr(node, "data-visit-summary-typical-line") }) != nil {
		t.Fatal("a range with no completed cycle must not report typical figures")
	}
}

func TestVisitSummaryPageRejectsAnInvalidRange(t *testing.T) {
	app, database := newOnboardingTestApp(t)
	user := createOnboardingTestUser(t, database, "visit-summary-invalid@example.com", "StrongPass1", true)
	authCookie := loginAndExtractAuthCookie(t, app, user.Email, "StrongPass1")

	for name, query := range map[string]string{
		"an unparseable from":  "?from=not-a-date",
		"an unparseable to":    "?to=yesterday",
		"a to before the from": "?from=2026-06-01&to=2026-01-01",
		"an impossible date":   "?from=2026-13-40",
	} {
		request := httptest.NewRequest(http.MethodGet, visitSummaryPath+query, nil)
		request.Header.Set("Accept-Language", "en")
		request.Header.Set("Cookie", joinCookieHeader(authCookie, timezoneCookieName+"=UTC"))
		request.Header.Set(timezoneHeaderName, "UTC")
		response := mustAppResponse(t, app, request)
		defer func() { _ = response.Body.Close() }()
		if response.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d", name, response.StatusCode)
		}
	}
}

func TestVisitSummaryPageIsOwnerScopedAndRequiresASession(t *testing.T) {
	app, database, _ := newOnboardingTestAppWithLocation(t, time.UTC)
	first, firstCookie, _ := seedVisitSummaryOwner(t, app, database, "visit-summary-first@example.com")
	second := createOnboardingTestUser(t, database, "visit-summary-second@example.com", "StrongPass1", true)
	secondCookie := loginAndExtractAuthCookie(t, app, second.Email, "StrongPass1")

	_, firstDocument, _ := getVisitSummary(t, app, firstCookie, visitSummaryPath)
	_, secondDocument, secondBody := getVisitSummary(t, app, secondCookie, visitSummaryPath)
	if rows := visitSummaryRows(firstDocument); len(rows) != 3 {
		t.Fatalf("first owner's summary has %d rows, wanted 3 — the fixture did not build the state it claims", len(rows))
	}
	if rows := visitSummaryRows(secondDocument); len(rows) != 0 {
		t.Fatalf("second owner saw %d cycle rows — another owner's cycles leaked", len(rows))
	}
	if strings.Contains(secondBody, first.DisplayName) {
		t.Fatal("second owner's page carries the first owner's name")
	}

	anonymous := httptest.NewRequest(http.MethodGet, visitSummaryPath, nil)
	anonymous.Header.Set("Accept-Language", "en")
	response := mustAppResponse(t, app, anonymous)
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/login" {
		t.Fatalf("anonymous request: expected a 303 to /login, got %d %q", response.StatusCode, response.Header.Get("Location"))
	}
}

func TestStatsPageLinksToTheVisitSummary(t *testing.T) {
	app, database, _ := newOnboardingTestAppWithLocation(t, time.UTC)
	_, authCookie, _ := seedVisitSummaryOwner(t, app, database, "visit-summary-link@example.com")

	response, document, _ := getVisitSummary(t, app, authCookie, "/stats")
	assertStatusCode(t, response, http.StatusOK)

	link := htmlFindElement(document, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.Data == "a" && htmlHasAttr(node, "data-stats-visit-summary-link")
	})
	if link == nil || htmlAttr(link, "href") != visitSummaryPath {
		t.Fatalf("expected the cycle history card to link to %s", visitSummaryPath)
	}
}
