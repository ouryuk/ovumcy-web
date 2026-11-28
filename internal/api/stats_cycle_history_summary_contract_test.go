package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/ovumcy/ovumcy-web/internal/services"
)

// fetchCycleHistorySummary drives the real authenticated request path so the
// contract exercised here is the transport's, not a constructed DTO's. It
// returns the decoded payload AND the raw decoded map, because the no-drift
// assertions below need to know whether a key was present at all — a struct
// decode cannot tell a missing key from a null one.
func fetchCycleHistorySummary(t *testing.T, app *fiber.App, authCookie string) (CycleHistorySummaryResponse, map[string]json.RawMessage) {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, "/api/v1/stats/cycles/summary", nil)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Accept-Language", "en")
	request.Header.Set("Cookie", joinCookieHeader(authCookie, timezoneCookieName+"=UTC"))
	request.Header.Set(timezoneHeaderName, "UTC")

	response := mustAppResponse(t, app, request)
	assertStatusCode(t, response, http.StatusOK)
	body := mustReadBodyString(t, response.Body)

	payload := CycleHistorySummaryResponse{}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("decode cycle history summary: %v\n%s", err, body)
	}
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("decode cycle history summary as a field map: %v\n%s", err, body)
	}
	return payload, raw
}

// cycleHistorySummaryFields is the closed field set of the summary payload. Every
// key must be present in every response, empty history or not, so a client never
// has to tell "unknown" (null) from "this server does not know the field"
// (missing).
var cycleHistorySummaryFields = []string{
	"cycle_count",
	"mean_length_days",
	"median_length_days",
	"min_length_days",
	"max_length_days",
	"length_std_dev_days",
	"regularity",
	"bbt_confirmed_cycles",
	"ovulation_estimated_cycles",
	"ovulation_unknown_cycles",
	"confirmed_share",
	"last_cycle_start_date",
	"last_cycle_length_days",
	"trend_cycles",
}

func TestCycleHistorySummaryReturnsZeroCountAndNullAggregatesWithoutLogs(t *testing.T) {
	app, database := newOnboardingTestApp(t)
	user := createOnboardingTestUser(t, database, "cycle-summary-empty@example.com", "StrongPass1", true)
	authCookie := loginAndExtractAuthCookie(t, app, user.Email, "StrongPass1")

	payload, raw := fetchCycleHistorySummary(t, app, authCookie)

	if payload.CycleCount != 0 {
		t.Fatalf("cycle_count = %d, want 0", payload.CycleCount)
	}
	if payload.Regularity != services.CycleHistoryRegularityInsufficient {
		t.Fatalf("regularity = %q, want %q", payload.Regularity, services.CycleHistoryRegularityInsufficient)
	}

	// Null aggregates, not zeroes: an absent history has no mean, and publishing
	// 0 days would read as a zero-length cycle.
	for _, field := range []string{
		"mean_length_days", "median_length_days", "min_length_days", "max_length_days",
		"length_std_dev_days", "confirmed_share", "last_cycle_start_date", "last_cycle_length_days",
	} {
		if string(raw[field]) != "null" {
			t.Fatalf("%s = %s, want null for an empty history", field, raw[field])
		}
	}

	// The trend is an empty ARRAY, never null: an empty series is a series with no
	// points, not a missing answer.
	if string(raw["trend_cycles"]) != "[]" {
		t.Fatalf("trend_cycles = %s, want []", raw["trend_cycles"])
	}
	if payload.TrendCycles == nil {
		t.Fatal("trend_cycles decoded to nil; it must decode to an empty slice")
	}

	// The counter fields are always numbers, and an empty history zeroes them.
	for _, field := range []string{"bbt_confirmed_cycles", "ovulation_estimated_cycles", "ovulation_unknown_cycles"} {
		if string(raw[field]) != "0" {
			t.Fatalf("%s = %s, want 0 for an empty history", field, raw[field])
		}
	}

	assertCycleHistorySummaryFieldSet(t, raw)
}

func TestCycleHistorySummarySummarisesTheCompletedCycles(t *testing.T) {
	app, database, _ := newOnboardingTestAppWithLocation(t, time.UTC)
	user, authCookie, today := newStatsOverviewOwner(t, app, database, "cycle-summary@example.com")
	// Three explicit starts: 62 days back -> 34 days back is 28 days,
	// 34 days back -> 6 days back is 28 days. The start six days ago opens
	// the running cycle, which is not summarised.
	seedStatsOverviewCycleHistory(t, database, user, today, 62, 34, 6)

	entries := fetchCycleHistory(t, app, authCookie)
	payload, raw := fetchCycleHistorySummary(t, app, authCookie)

	if payload.CycleCount != len(entries) {
		t.Fatalf("cycle_count = %d, want %d (the summary must describe the same cycles /stats/cycles lists)", payload.CycleCount, len(entries))
	}
	if payload.CycleCount != 2 {
		t.Fatalf("cycle_count = %d, want 2 completed cycles", payload.CycleCount)
	}

	if payload.MeanLengthDays == nil || *payload.MeanLengthDays != 28 {
		t.Fatalf("mean_length_days = %v, want 28", payload.MeanLengthDays)
	}
	if payload.MedianLengthDays == nil || *payload.MedianLengthDays != 28 {
		t.Fatalf("median_length_days = %v, want 28", payload.MedianLengthDays)
	}
	if payload.MinLengthDays == nil || *payload.MinLengthDays != 28 {
		t.Fatalf("min_length_days = %v, want 28", payload.MinLengthDays)
	}
	if payload.MaxLengthDays == nil || *payload.MaxLengthDays != 28 {
		t.Fatalf("max_length_days = %v, want 28", payload.MaxLengthDays)
	}
	if payload.LengthStdDevDays == nil || *payload.LengthStdDevDays != 0 {
		t.Fatalf("length_std_dev_days = %v, want 0 for two equal cycles", payload.LengthStdDevDays)
	}
	// Two completed cycles is below the regularity floor, so the label names
	// that rather than calling two cycles regular.
	if payload.Regularity != services.CycleHistoryRegularityInsufficient {
		t.Fatalf("regularity = %q, want %q (two cycles is below the floor)", payload.Regularity, services.CycleHistoryRegularityInsufficient)
	}

	// BBT tracking is off for this owner, so both cycles carry a model estimate.
	if payload.OvulationEstimatedCycles != 2 || payload.BBTConfirmedCycles != 0 || payload.OvulationUnknownCycles != 0 {
		t.Fatalf("ovulation counters = confirmed:%d estimated:%d unknown:%d, want 0/2/0",
			payload.BBTConfirmedCycles, payload.OvulationEstimatedCycles, payload.OvulationUnknownCycles)
	}
	if payload.ConfirmedShare == nil || *payload.ConfirmedShare != 0 {
		t.Fatalf("confirmed_share = %v, want 0", payload.ConfirmedShare)
	}

	wantLast := services.AddCalendarDays(today, -34, time.UTC).Format(statsOverviewDateLayout)
	if payload.LastCycleStartDate == nil || *payload.LastCycleStartDate != wantLast {
		t.Fatalf("last_cycle_start_date = %v, want %q", payload.LastCycleStartDate, wantLast)
	}
	if payload.LastCycleLengthDays == nil || *payload.LastCycleLengthDays != 28 {
		t.Fatalf("last_cycle_length_days = %v, want 28", payload.LastCycleLengthDays)
	}

	if len(payload.TrendCycles) != 2 {
		t.Fatalf("trend_cycles has %d points, want 2", len(payload.TrendCycles))
	}
	wantStarts := []string{
		services.AddCalendarDays(today, -62, time.UTC).Format(statsOverviewDateLayout),
		services.AddCalendarDays(today, -34, time.UTC).Format(statsOverviewDateLayout),
	}
	for index, point := range payload.TrendCycles {
		if point.StartDate != wantStarts[index] {
			t.Fatalf("trend_cycles[%d].start_date = %q, want %q (oldest first)", index, point.StartDate, wantStarts[index])
		}
		if point.LengthDays != 28 {
			t.Fatalf("trend_cycles[%d].length_days = %d, want 28", index, point.LengthDays)
		}
	}

	assertCycleHistorySummaryFieldSet(t, raw)
}

func TestCycleHistorySummaryDoesNotLeakAnotherOwnersCycles(t *testing.T) {
	app, database, _ := newOnboardingTestAppWithLocation(t, time.UTC)
	first, firstCookie, today := newStatsOverviewOwner(t, app, database, "cycle-summary-first@example.com")
	seedStatsOverviewCycleHistory(t, database, first, today, 62, 34, 6)

	second := createOnboardingTestUser(t, database, "cycle-summary-second@example.com", "StrongPass1", true)
	secondCookie := loginAndExtractAuthCookie(t, app, second.Email, "StrongPass1")

	if payload, _ := fetchCycleHistorySummary(t, app, firstCookie); payload.CycleCount != 2 {
		t.Fatalf("first owner's summary has cycle_count %d, wanted 2 — the fixture did not build the state it claims", payload.CycleCount)
	}
	payload, raw := fetchCycleHistorySummary(t, app, secondCookie)
	if payload.CycleCount != 0 {
		t.Fatalf("second owner saw cycle_count %d — another owner's cycle history leaked", payload.CycleCount)
	}
	if string(raw["last_cycle_start_date"]) != "null" {
		t.Fatalf("second owner's last_cycle_start_date = %s, want null", raw["last_cycle_start_date"])
	}
}

// assertCycleHistorySummaryFieldSet pins the no-null-vs-missing rule: the
// published key set is exactly cycleHistorySummaryFields, whatever the history
// holds. A key that disappeared would be indistinguishable to a client from a
// field the server never had.
func assertCycleHistorySummaryFieldSet(t *testing.T, raw map[string]json.RawMessage) {
	t.Helper()

	for _, field := range cycleHistorySummaryFields {
		if _, ok := raw[field]; !ok {
			t.Fatalf("field %q is missing from the summary payload; the field set must not drift with the history", field)
		}
	}
	for field := range raw {
		found := false
		for _, known := range cycleHistorySummaryFields {
			if field == known {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("field %q was published but is not in cycleHistorySummaryFields; update the closed field set", field)
		}
	}
}
