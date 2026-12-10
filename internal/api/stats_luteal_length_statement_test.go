package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/ovumcy/ovumcy-web/internal/models"
	"github.com/ovumcy/ovumcy-web/internal/services"
	"golang.org/x/net/html"
)

// TestStatsPageRendersTheLutealLengthStatement is the end of the
// luteal-length family's contract with the page: the service reads the
// luteal phase off the same cycle-history rows as the shift-timing sentence,
// and the rendered row carries the median, the count, the total and the band
// as attributes a test or a script can read back. When the account tracks no
// temperatures the row is absent altogether — there is no hedged sentence.
//
// The fixture records, in each of four completed 28-day cycles, six baseline
// temperatures and then three elevated ones, so the shared "3-over-6"
// detector confirms a shift on cycle day 15, 15, 16 and 16: the inferred
// ovulation lands on cycle day 14, 14, 15 and 15, and the luteal phase ran
// 14, 14, 13 and 13 days — a two-day spread, steady, with 13 the lower
// median in two of the four cycles.
func TestStatsPageRendersTheLutealLengthStatement(t *testing.T) {
	app, database := newOnboardingTestApp(t)
	user := createOnboardingTestUser(t, database, "stats-luteal-length@example.com", "StrongPass1", true)
	authCookie := loginAndExtractAuthCookie(t, app, user.Email, "StrongPass1")

	// Anchor relative to today so the completed-cycle count, which is measured
	// against the live clock, holds whenever CI runs this.
	today := services.DateAtLocation(time.Now().In(time.UTC), time.UTC)
	starts := []time.Time{
		today.AddDate(0, 0, -112),
		today.AddDate(0, 0, -84),
		today.AddDate(0, 0, -56),
		today.AddDate(0, 0, -28),
		today,
	}

	logs := make([]models.DailyLog, 0, len(starts)*10)
	for cycle, start := range starts {
		// One log per day: the table carries a unique index on (user, date),
		// so the cycle's first baseline reading rides on the period-start log
		// itself rather than on a second row for the same day.
		logs = append(logs, models.DailyLog{UserID: user.ID, Date: start, IsPeriod: true, CycleStart: true, Flow: models.FlowMedium, BBT: shiftTimingReading(36.20)})
		if cycle == len(starts)-1 {
			// The running cycle is not a completed cycle: the statement is
			// about the cycles that closed.
			continue
		}
		for day := 2; day <= 6; day++ {
			logs = append(logs, models.DailyLog{UserID: user.ID, Date: start.AddDate(0, 0, day-1), BBT: shiftTimingReading(36.20)})
		}
		shiftDay := 15
		if cycle >= 2 {
			shiftDay = 16
		}
		for offset := range 3 {
			logs = append(logs, models.DailyLog{UserID: user.ID, Date: start.AddDate(0, 0, shiftDay-1+offset), BBT: shiftTimingReading(36.50)})
		}
	}
	if err := database.Create(&logs).Error; err != nil {
		t.Fatalf("create luteal length logs: %v", err)
	}
	if err := database.Model(&models.User{}).Where("id = ?", user.ID).Updates(map[string]any{
		"track_bbt":         true,
		"last_period_start": starts[len(starts)-1],
	}).Error; err != nil {
		t.Fatalf("update user settings: %v", err)
	}

	row := statsStatementRow(t, app, authCookie, "luteal_length")
	if row == nil {
		t.Fatal("expected the luteal-length statement to render")
	}
	if key := htmlAttr(row, "data-statement-key"); key != "stats.statement_luteal_length_steady" {
		t.Errorf("expected the steady key on the luteal-length row, got %q", key)
	}
	if count := htmlAttr(row, "data-statement-count"); count != "2" {
		t.Errorf("expected two cycles at the median on the luteal-length row, got %q", count)
	}
	if total := htmlAttr(row, "data-statement-total"); total != "4" {
		t.Errorf("expected four measured cycles on the luteal-length row, got %q", total)
	}
	if band := htmlAttr(row, "data-statement-band"); band != "13-14" {
		t.Errorf("expected the band 13-14 on the luteal-length row, got %q", band)
	}
	if direction := htmlAttr(row, "data-statement-direction"); direction != "steady" {
		t.Errorf("expected the steady direction on the luteal-length row, got %q", direction)
	}

	// Turning temperature tracking off backs the whole family off: the rows
	// still date the ovulation, but the statement reads the owner's own
	// temperatures and a hidden field is nothing to say.
	if err := database.Model(&models.User{}).Where("id = ?", user.ID).Update("track_bbt", false).Error; err != nil {
		t.Fatalf("disable temperature tracking: %v", err)
	}
	if row := statsStatementRow(t, app, authCookie, "luteal_length"); row != nil {
		t.Fatal("expected no luteal-length statement once temperature tracking is off")
	}
	if row := statsStatementRow(t, app, authCookie, "bbt_shift_timing"); row != nil {
		t.Fatal("expected no shift-timing statement once temperature tracking is off")
	}
}

// statsStatementRow fetches /stats and returns the rendered statement row of
// the given kind, or nil when the page carries none.
func statsStatementRow(t *testing.T, app *fiber.App, authCookie string, kind string) *html.Node {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, "/stats", nil)
	request.Header.Set("Accept-Language", "en")
	request.Header.Set("Cookie", authCookie)

	response, err := app.Test(request, testConfigNoTimeout)
	if err != nil {
		t.Fatalf("stats request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", response.StatusCode)
	}

	document := mustParseHTMLDocument(t, mustReadBodyString(t, response.Body))
	section := htmlFindElement(document, func(node *html.Node) bool {
		return node.Type == html.ElementNode && htmlHasAttr(node, "data-stats-statements")
	})
	if section == nil {
		return nil
	}
	return htmlFindElement(section, func(node *html.Node) bool {
		return node.Type == html.ElementNode && htmlAttr(node, "data-stats-statement") == kind
	})
}
