package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
	"github.com/ovumcy/ovumcy-web/internal/services"
	"golang.org/x/net/html"
)

// TestStatsPageRendersTheBBTShiftTimingStatement is the end of the
// shift-timing family's contract with the page: the band the service reports
// reaches the rendered row, and the row carries it as an attribute a test or a
// script can read back.
//
// The fixture records, in each of four completed cycles, six baseline
// temperatures and then three elevated ones, so the shared "3-over-6"
// detector confirms a shift on cycle day 14, 15, 16 and 16 — a band of 14 to
// 16, which is a steady window.
func TestStatsPageRendersTheBBTShiftTimingStatement(t *testing.T) {
	app, database := newOnboardingTestApp(t)
	user := createOnboardingTestUser(t, database, "stats-bbt-shift-timing@example.com", "StrongPass1", true)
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
			// The running cycle carries no shift: the statement is about the
			// cycles that closed, and its later days are still in the future.
			continue
		}
		for day := 2; day <= 6; day++ {
			logs = append(logs, models.DailyLog{UserID: user.ID, Date: start.AddDate(0, 0, day-1), BBT: shiftTimingReading(36.20)})
		}
		shiftDay := 14 + cycle
		if shiftDay > 16 {
			shiftDay = 16
		}
		for offset := range 3 {
			logs = append(logs, models.DailyLog{UserID: user.ID, Date: start.AddDate(0, 0, shiftDay-1+offset), BBT: shiftTimingReading(36.50)})
		}
	}
	if err := database.Create(&logs).Error; err != nil {
		t.Fatalf("create shift timing logs: %v", err)
	}
	if err := database.Model(&models.User{}).Where("id = ?", user.ID).Updates(map[string]any{
		"track_bbt":         true,
		"last_period_start": starts[len(starts)-1],
	}).Error; err != nil {
		t.Fatalf("update user settings: %v", err)
	}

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
		t.Fatal("expected the stats page to render the data-stats-statements section")
	}

	rows := htmlFindElements(section, func(node *html.Node) bool {
		return node.Type == html.ElementNode && htmlHasAttr(node, "data-stats-statement")
	})

	var bandRow *html.Node
	for _, row := range rows {
		if htmlAttr(row, "data-stats-statement") == "bbt_shift_timing" {
			bandRow = row
			break
		}
	}
	if bandRow == nil {
		t.Fatalf("expected the shift-timing statement to render, got %d statement rows", len(rows))
	}
	if band := htmlAttr(bandRow, "data-statement-band"); band != "14-16" {
		t.Errorf("expected the band 14-16 on the shift-timing row, got %q", band)
	}
	if count := htmlAttr(bandRow, "data-statement-count"); count != "4" {
		t.Errorf("expected four confirmed shifts on the shift-timing row, got %q", count)
	}
	if direction := htmlAttr(bandRow, "data-statement-direction"); direction != "steady" {
		t.Errorf("expected the steady direction on the shift-timing row, got %q", direction)
	}
	if key := htmlAttr(bandRow, "data-statement-key"); key != "stats.statement_bbt_shift_timing_steady" {
		t.Errorf("expected the steady key on the shift-timing row, got %q", key)
	}
}

// shiftTimingReading returns a pointer to the reading, the shape the daily log
// stores.
func shiftTimingReading(value float64) *float64 {
	return &value
}
