package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/ovumcy/ovumcy-web/internal/models"
	"github.com/ovumcy/ovumcy-web/internal/services"
)

// failingVisitSummaryDayReader fails every read, so the handler's error branch
// is the only path a request can take.
type failingVisitSummaryDayReader struct{}

func (failingVisitSummaryDayReader) FetchLogsForUser(context.Context, uint, time.Time, time.Time, *time.Location) ([]models.DailyLog, error) {
	return nil, errors.New("database is locked")
}

func (failingVisitSummaryDayReader) FetchAllLogsForUser(context.Context, uint) ([]models.DailyLog, error) {
	return nil, errors.New("database is locked")
}

func newBareVisitSummaryHandler() *Handler {
	return &Handler{
		location:     time.UTC,
		statsService: services.NewStatsService(failingVisitSummaryDayReader{}, nil),
	}
}

// The page is registered behind AuthRequired, which answers a session-less
// request before this handler runs; the handler keeps its own redirect so it
// stays safe if ever mounted elsewhere. Driven through a bare app because the
// full app's middleware makes that branch unreachable.
func TestVisitSummaryHandlerRedirectsToLoginWithoutASession(t *testing.T) {
	app := fiber.New()
	app.Get(visitSummaryPath, newBareVisitSummaryHandler().ShowVisitSummary)

	response, err := app.Test(httptest.NewRequest(http.MethodGet, visitSummaryPath, nil), testConfigNoTimeout)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/login" {
		t.Fatalf("expected a 303 to /login, got %d %q", response.StatusCode, response.Header.Get("Location"))
	}
}

func TestVisitSummaryHandlerAnswersTheStatsFetchError(t *testing.T) {
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals(contextUserKey, &models.User{ID: 1, Role: models.RoleOwner})
		return c.Next()
	})
	app.Get(visitSummaryPath, newBareVisitSummaryHandler().ShowVisitSummary)

	response, err := app.Test(httptest.NewRequest(http.MethodGet, visitSummaryPath, nil), testConfigNoTimeout)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected 500 when the stats read fails, got %d: %s", response.StatusCode, mustReadBodyString(t, response.Body))
	}
}

func visitSummaryFixture(cycles int, medianPeriod int) services.VisitSummary {
	return services.VisitSummary{
		Cycles:             make([]services.VisitSummaryCycle, cycles),
		CycleCount:         cycles,
		MedianCycleLength:  29,
		MinCycleLength:     26,
		MaxCycleLength:     31,
		MedianPeriodLength: medianPeriod,
		LutealPhase:        13,
	}
}

func TestBuildVisitSummaryTypicalLinesReportsNothingFromAnEmptySample(t *testing.T) {
	messages := map[string]string{}

	if got := buildVisitSummaryTypicalLines(messages, visitSummaryFixture(0, 0)); len(got) != 0 {
		t.Fatalf("a sample of zero reported %v", got)
	}
	// No in-range cycle recorded a period day: the cycle line stands alone
	// rather than beside a zero-day period.
	got := buildVisitSummaryTypicalLines(messages, visitSummaryFixture(2, 0))
	if len(got) != 1 || !strings.Contains(got[0], "Typical (median) cycle: 29 days, from 26 to 31.") {
		t.Fatalf("expected the cycle line only, got %v", got)
	}
	withPeriod := buildVisitSummaryTypicalLines(messages, visitSummaryFixture(2, 5))
	if len(withPeriod) != 2 || !strings.Contains(withPeriod[1], "Typical (median) period: 5 days.") {
		t.Fatalf("expected the cycle and period lines, got %v", withPeriod)
	}
}

func TestBuildVisitSummaryLutealLineNamesEachSource(t *testing.T) {
	messages := map[string]string{}
	measured := visitSummaryFixture(3, 5)
	measured.LutealPhaseSource, measured.LutealPhaseMeasuredCycles = services.LutealPhaseSourceMeasured, 3
	if got := buildVisitSummaryLutealLine(messages, measured); got != "Luteal phase: 13 days, measured across 3 completed cycles." {
		t.Fatalf("measured line = %q", got)
	}
	inferred := visitSummaryFixture(3, 5)
	inferred.LutealPhaseSource = services.LutealPhaseSourceInferred
	if got := buildVisitSummaryLutealLine(messages, inferred); got != "Luteal phase: 13 days, inferred from logged temperature or mucus." {
		t.Fatalf("inferred line = %q", got)
	}
	if got := buildVisitSummaryLutealLine(messages, visitSummaryFixture(3, 5)); got != "Luteal phase: 13 days, the model's standard value." {
		t.Fatalf("default line = %q", got)
	}
	// A translated catalogue wins over the fallback.
	localized := map[string]string{"visit.luteal_default": "Lutealphase: %d Tage (Standard)."}
	if got := buildVisitSummaryLutealLine(localized, visitSummaryFixture(3, 5)); got != "Lutealphase: 13 Tage (Standard)." {
		t.Fatalf("localized line = %q", got)
	}
}

func TestBuildVisitSummaryRangeLabelNamesEachBoundShape(t *testing.T) {
	// Unlike the pattern keys, the unbounded label is a plain catalogue
	// string with no fallback, so an untranslated catalogue renders the key.
	messages := map[string]string{"visit.range_all": "Whole recorded history"}
	day := func(offset int) time.Time { return time.Date(2026, time.March, 1+offset, 0, 0, 0, 0, time.UTC) }

	both := services.VisitSummary{From: day(0), HasFrom: true, To: day(10), HasTo: true}
	if got := buildVisitSummaryRangeLabel(messages, both); got != "2026-03-01 to 2026-03-11" {
		t.Fatalf("both bounds label = %q", got)
	}
	fromOnly := services.VisitSummary{From: day(0), HasFrom: true}
	if got := buildVisitSummaryRangeLabel(messages, fromOnly); got != "From 2026-03-01" {
		t.Fatalf("from-only label = %q", got)
	}
	toOnly := services.VisitSummary{To: day(10), HasTo: true}
	if got := buildVisitSummaryRangeLabel(messages, toOnly); got != "Until 2026-03-11" {
		t.Fatalf("to-only label = %q", got)
	}
	if got := buildVisitSummaryRangeLabel(messages, services.VisitSummary{}); got != "Whole recorded history" {
		t.Fatalf("unbounded label = %q", got)
	}
	if got := buildVisitSummaryRangeLabel(map[string]string{"visit.range_all": "Gesamte Historie"}, services.VisitSummary{}); got != "Gesamte Historie" {
		t.Fatalf("translated label = %q", got)
	}
}

func TestVisitSummaryDateInputsEchoOnlyPresentBounds(t *testing.T) {
	day := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	if got := visitSummaryDateInput(day, false); got != "" {
		t.Fatalf("an absent bound must leave the input empty, got %q", got)
	}
	if got := visitSummaryDateInput(day, true); got != "2026-03-01" {
		t.Fatalf("present bound = %q", got)
	}
}
