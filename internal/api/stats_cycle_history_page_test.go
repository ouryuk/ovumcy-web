package api

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/ovumcy/ovumcy-web/internal/services"
	"golang.org/x/net/html"
)

// The stats page publishes the owner's completed cycles from the SAME result
// GET /api/v1/stats/cycles publishes. These tests pin that claim in both
// directions: the page's rows carry the endpoint's fields, and an owner with
// no completed cycle keeps the empty state the page has always shown.
//
// The comparison is made against the endpoint's own response rather than
// against a second derivation in the test: a fixture that re-derived the
// cycles would agree with a page that disagreed with the API, which is the
// drift this section exists to prevent.

// renderStatsCycleHistoryPage drives the real /stats render for an owner and
// returns the parsed document.
//
// The timezone is pinned the way the endpoint's request pins it, because the
// page and the endpoint resolve the request's calendar day the same way: a
// page rendered in one zone beside an endpoint read in another would compare
// two different days and blame the page for it.
func renderStatsCycleHistoryPage(t *testing.T, app *fiber.App, authCookie string) *html.Node {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, "/stats", nil)
	request.Header.Set("Accept-Language", "en")
	request.Header.Set("Cookie", joinCookieHeader(authCookie, timezoneCookieName+"=UTC"))
	request.Header.Set(timezoneHeaderName, "UTC")

	response := mustAppResponse(t, app, request)
	assertStatusCode(t, response, http.StatusOK)
	return mustParseHTMLDocument(t, mustReadBodyString(t, response.Body))
}

// statsCycleHistorySection returns the cycle history section, failing when the
// page does not render one.
func statsCycleHistorySection(t *testing.T, document *html.Node) *html.Node {
	t.Helper()

	section := htmlFindElement(document, func(node *html.Node) bool {
		return node.Type == html.ElementNode && htmlHasAttr(node, "data-stats-cycle-history")
	})
	if section == nil {
		t.Fatal("expected the stats page to render the cycle history section")
	}
	return section
}

// TestStatsPageRendersTheShippedCycleHistory pins the page against the
// endpoint's own answer for the same owner: one row per published cycle, in
// the published order, each row carrying the published start, end, length and
// ovulation day with the published flag.
func TestStatsPageRendersTheShippedCycleHistory(t *testing.T) {
	app, database, _ := newOnboardingTestAppWithLocation(t, time.UTC)
	user, authCookie, today := newStatsOverviewOwner(t, app, database, "stats-cycle-history@example.com")
	// Three observed starts: two completed cycles and the running one.
	seedStatsOverviewCycleHistory(t, database, user, today, 62, 34, 6)

	entries := fetchCycleHistory(t, app, authCookie)
	if len(entries) != 2 {
		t.Fatalf("expected the endpoint to publish two completed cycles, got %d — the fixture is not the state it claims", len(entries))
	}

	document := renderStatsCycleHistoryPage(t, app, authCookie)
	section := statsCycleHistorySection(t, document)

	heading := htmlFindElement(section, func(node *html.Node) bool {
		return node.Type == html.ElementNode && htmlHasAttr(node, "data-stats-cycle-history-heading")
	})
	if heading == nil {
		t.Fatal("expected the cycle history section to carry its heading hook")
	}
	if key := htmlAttr(heading, "data-heading-key"); key != "stats.cycle_history_title" {
		t.Errorf("expected the heading to name its catalogue key, got %q", key)
	}

	table := htmlFindElement(section, func(node *html.Node) bool {
		return node.Type == html.ElementNode && htmlHasAttr(node, "data-stats-cycle-history-table")
	})
	if table == nil {
		t.Fatal("expected the cycle history section to render its table")
	}
	if htmlFindElement(table, func(node *html.Node) bool {
		return node.Type == html.ElementNode && node.Data == "caption"
	}) == nil {
		t.Error("expected the cycle history table to carry a caption")
	}

	rows := htmlFindElements(section, func(node *html.Node) bool {
		return node.Type == html.ElementNode && htmlHasAttr(node, "data-stats-cycle-history-row")
	})
	if len(rows) != len(entries) {
		t.Fatalf("expected one row per published cycle (%d), got %d", len(entries), len(rows))
	}

	for index, row := range rows {
		entry := entries[index]

		if got := htmlAttr(row, "data-stats-cycle-history-start"); got != entry.StartDate {
			t.Errorf("row %d start = %q, want the published %q", index, got, entry.StartDate)
		}
		if got := htmlAttr(row, "data-stats-cycle-history-end"); got != entry.EndDate {
			t.Errorf("row %d end = %q, want the published %q", index, got, entry.EndDate)
		}
		if got := htmlAttr(row, "data-stats-cycle-history-length"); got != strconv.Itoa(entry.Length) {
			t.Errorf("row %d length = %q, want the published %d", index, got, entry.Length)
		}

		wantOvulation := ""
		if entry.OvulationDate != nil {
			wantOvulation = *entry.OvulationDate
		}
		if got := htmlAttr(row, "data-stats-cycle-history-ovulation"); got != wantOvulation {
			t.Errorf("row %d ovulation day = %q, want the published %q", index, got, wantOvulation)
		}

		wantState := "none"
		switch {
		case entry.OvulationConfirmed:
			wantState = "confirmed"
		case entry.OvulationEstimated:
			wantState = "estimated"
		}
		if got := htmlAttr(row, "data-stats-cycle-history-ovulation-state"); got != wantState {
			t.Errorf("row %d ovulation state = %q, want %q", index, got, wantState)
		}

		// The wording behind the flag is the catalogue's, so the row names the
		// key it came from and the rendered text is checked for being resolved
		// copy rather than for a sentence re-typed here.
		wantLabelKey := "stats.cycle_history_ovulation_unknown"
		switch wantState {
		case "confirmed":
			wantLabelKey = "stats.cycle_history_ovulation_confirmed"
		case "estimated":
			wantLabelKey = "stats.cycle_history_ovulation_estimated"
		}
		if got := htmlAttr(row, "data-stats-cycle-history-ovulation-label"); got != wantLabelKey {
			t.Errorf("row %d names the catalogue key %q, want %q", index, got, wantLabelKey)
		}

		flag := htmlFindElement(row, func(node *html.Node) bool {
			return node.Type == html.ElementNode && htmlHasAttr(node, "data-stats-cycle-history-ovulation-flag")
		})
		if flag == nil {
			t.Fatalf("row %d carries no ovulation flag element", index)
		}
		flagText := htmlDocumentText(flag)
		if flagText == "" {
			t.Errorf("row %d rendered an empty ovulation flag", index)
		}
		if strings.Contains(flagText, "stats.cycle_history_ovulation") {
			t.Errorf("row %d rendered the raw catalogue key %q as its flag; the wording did not resolve", index, flagText)
		}

		// The row prints the published values, not only carries them: a reader
		// has no attributes to read.
		rowText := htmlDocumentText(row)
		for _, want := range []string{entry.StartDate, entry.EndDate, strconv.Itoa(entry.Length)} {
			if !strings.Contains(rowText, want) {
				t.Errorf("row %d text %q does not show %q", index, rowText, want)
			}
		}
	}

	// The running cycle is open: it has no end and no length yet, so the
	// endpoint does not publish it and the page must not list it either.
	runningStart := services.AddCalendarDays(today, -6, time.UTC).Format("2006-01-02")
	for index, row := range rows {
		if htmlAttr(row, "data-stats-cycle-history-start") == runningStart {
			t.Errorf("row %d lists the running cycle (%s); only completed cycles belong in the history", index, runningStart)
		}
	}
}

// TestStatsPageKeepsTheEmptyStateWithoutCompletedCycles pins the negative
// half: an owner with no completed cycle sees the page's existing empty state
// and no table at all. A table with no rows would be the broken shape this
// guards against.
func TestStatsPageKeepsTheEmptyStateWithoutCompletedCycles(t *testing.T) {
	app, database := newOnboardingTestApp(t)
	user := createOnboardingTestUser(t, database, "stats-cycle-history-empty@example.com", "StrongPass1", true)
	authCookie := loginAndExtractAuthCookie(t, app, user.Email, "StrongPass1")

	document := renderStatsCycleHistoryPage(t, app, authCookie)

	emptyState := htmlFindElement(document, func(node *html.Node) bool {
		return node.Type == html.ElementNode && htmlHasAttr(node, "data-stats-empty-state")
	})
	if emptyState == nil {
		t.Fatal("expected the existing stats empty state to render for an owner with no completed cycle")
	}
	if got := htmlAttr(emptyState, "data-stats-completed-cycles"); got != "0" {
		t.Errorf("expected the empty state to report zero completed cycles, got %q", got)
	}

	if htmlFindElement(document, func(node *html.Node) bool {
		return node.Type == html.ElementNode && htmlHasAttr(node, "data-stats-cycle-history")
	}) != nil {
		t.Error("expected no cycle history section for an owner with no completed cycle")
	}
	if htmlFindElement(document, func(node *html.Node) bool {
		return node.Type == html.ElementNode && htmlHasAttr(node, "data-stats-cycle-history-table")
	}) != nil {
		t.Error("expected no cycle history table for an owner with no completed cycle")
	}
}

// TestStatsCycleHistoryRowsCarryTheShippedFlags pins the page's own mapping of
// the DTO's three ovulation states onto the state and the catalogue key the
// row prints.
//
// The endpoint's states are the ones that matter: a day confirmed by the
// owner's own temperature shift, a day estimated from the cycle's length and
// the owner's luteal phase, and no day at all — the date is null and both
// flags are false, which the page has to render as "no day" rather than as an
// unlabelled date.
func TestStatsCycleHistoryRowsCarryTheShippedFlags(t *testing.T) {
	confirmedDay := "2026-01-14"
	estimatedDay := "2026-02-11"

	rows := statsCycleHistoryRows([]CycleHistoryEntryResponse{
		{StartDate: "2026-01-01", EndDate: "2026-01-28", Length: 28, OvulationDate: &confirmedDay, OvulationConfirmed: true},
		{StartDate: "2026-01-29", EndDate: "2026-02-25", Length: 28, OvulationDate: &estimatedDay, OvulationEstimated: true},
		{StartDate: "2026-02-26", EndDate: "2026-03-10", Length: 13},
	})

	if len(rows) != 3 {
		t.Fatalf("expected one row per published entry, got %d", len(rows))
	}

	if rows[0].OvulationState != "confirmed" {
		t.Errorf("expected the confirmed entry to carry the confirmed state, got %q", rows[0].OvulationState)
	}
	if rows[0].OvulationLabelKey != "stats.cycle_history_ovulation_confirmed" {
		t.Errorf("expected the confirmed entry to name its catalogue key, got %q", rows[0].OvulationLabelKey)
	}
	if rows[0].OvulationDate != confirmedDay {
		t.Errorf("expected the confirmed entry to carry its day %q, got %q", confirmedDay, rows[0].OvulationDate)
	}

	if rows[1].OvulationState != "estimated" {
		t.Errorf("expected the estimated entry to carry the estimated state, got %q", rows[1].OvulationState)
	}
	if rows[1].OvulationLabelKey != "stats.cycle_history_ovulation_estimated" {
		t.Errorf("expected the estimated entry to name its catalogue key, got %q", rows[1].OvulationLabelKey)
	}
	if rows[1].OvulationDate != estimatedDay {
		t.Errorf("expected the estimated entry to carry its day %q, got %q", estimatedDay, rows[1].OvulationDate)
	}

	if rows[2].OvulationState != "none" {
		t.Errorf("expected the entry without a day to carry no state, got %q", rows[2].OvulationState)
	}
	if rows[2].OvulationLabelKey != "stats.cycle_history_ovulation_unknown" {
		t.Errorf("expected the entry without a day to name its catalogue key, got %q", rows[2].OvulationLabelKey)
	}
	if rows[2].OvulationDate != "" {
		t.Errorf("expected the entry without a day to carry no date, got %q", rows[2].OvulationDate)
	}

	// The published fields ride through untouched.
	if rows[0].StartDate != "2026-01-01" || rows[0].EndDate != "2026-01-28" || rows[0].Length != 28 {
		t.Errorf("expected the published dates and length to ride through, got %+v", rows[0])
	}
}
