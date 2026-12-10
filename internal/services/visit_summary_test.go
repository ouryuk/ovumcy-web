package services

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// visitSummaryStarts are four cycle starts 28, 31 and 26 days apart, anchored
// so the open cycle begins the day before `now`.
var visitSummaryOrigin = time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC)

func visitSummaryLogs() []models.DailyLog {
	starts := []time.Time{
		visitSummaryOrigin,
		visitSummaryOrigin.AddDate(0, 0, 28),
		visitSummaryOrigin.AddDate(0, 0, 59),
		visitSummaryOrigin.AddDate(0, 0, 85),
	}
	logs := make([]models.DailyLog, 0, len(starts)*3)
	for index, start := range starts {
		logs = append(logs, models.DailyLog{Date: start, IsPeriod: true, CycleStart: true})
		periodDays := 4
		if index == 1 {
			periodDays = 6
		}
		for offset := 1; offset < periodDays; offset++ {
			logs = append(logs, models.DailyLog{Date: start.AddDate(0, 0, offset), IsPeriod: true})
		}
	}
	return logs
}

func visitSummaryUser() *models.User {
	user := &models.User{
		ID:              7,
		Role:            models.RoleOwner,
		CycleLength:     28,
		PeriodLength:    5,
		LastPeriodStart: visitSummaryDay(85),
		DisplayName:     "Visit Summary Owner",
		Email:           "visit-summary@example.com",
		WebhookEnabled:  true,
		WebhookURL:      "ciphertext:secret-endpoint",
	}
	return user
}

func newVisitSummaryService(logs []models.DailyLog, err error) (*StatsService, *stubStatsDayReader) {
	reader := &stubStatsDayReader{logsForRange: logs, rangeErr: err}
	return NewStatsService(reader, &stubStatsSymptomReader{}), reader
}

// visitSummaryRowPattern matches one cycle row of the text sheet: an ISO date
// in the first column.
var visitSummaryRowPattern = regexp.MustCompile(`(?m)^\d{4}-\d{2}-\d{2}  `)

func visitSummaryNow() time.Time {
	return visitSummaryOrigin.AddDate(0, 0, 86)
}

func visitSummaryDay(offset int) *time.Time {
	day := visitSummaryOrigin.AddDate(0, 0, offset)
	return &day
}

func TestVisitSummaryListsOnlyCyclesThatBeganInRange(t *testing.T) {
	service, _ := newVisitSummaryService(visitSummaryLogs(), nil)

	summary, err := service.BuildVisitSummary(context.Background(), visitSummaryUser(), visitSummaryDay(28), visitSummaryDay(59), visitSummaryNow(), time.UTC)
	if err != nil {
		t.Fatalf("build visit summary: %v", err)
	}

	if summary.CycleCount != 2 || len(summary.Cycles) != 2 {
		t.Fatalf("expected the two cycles that began on day 28 and day 59, got %d: %+v", summary.CycleCount, summary.Cycles)
	}
	first, second := summary.Cycles[0], summary.Cycles[1]
	if got := first.Start.Format("2006-01-02"); got != "2026-02-02" {
		t.Fatalf("first cycle start = %s, want 2026-02-02", got)
	}
	if first.Length != 31 || second.Length != 26 {
		t.Fatalf("lengths = %d, %d; want 31, 26", first.Length, second.Length)
	}
	// The period length is the dashboard's consecutive-days-from-start count.
	if first.PeriodLength != 6 || second.PeriodLength != 4 {
		t.Fatalf("period lengths = %d, %d; want 6, 4", first.PeriodLength, second.PeriodLength)
	}
	if summary.MedianCycleLength != 29 || summary.MinCycleLength != 26 || summary.MaxCycleLength != 31 {
		t.Fatalf("typical cycle = median %d, min %d, max %d; want 29, 26, 31", summary.MedianCycleLength, summary.MinCycleLength, summary.MaxCycleLength)
	}
	if summary.MedianPeriodLength != 5 {
		t.Fatalf("typical period = %d, want 5", summary.MedianPeriodLength)
	}
	if !summary.HasFrom || !summary.HasTo {
		t.Fatal("both bounds were requested and must be reported as present")
	}
}

func TestVisitSummaryUnboundedRangeCoversEveryCompletedCycle(t *testing.T) {
	service, _ := newVisitSummaryService(visitSummaryLogs(), nil)

	summary, err := service.BuildVisitSummary(context.Background(), visitSummaryUser(), nil, nil, visitSummaryNow(), time.UTC)
	if err != nil {
		t.Fatalf("build visit summary: %v", err)
	}
	if summary.CycleCount != 3 {
		t.Fatalf("expected all three completed cycles, got %d", summary.CycleCount)
	}
	if summary.HasFrom || summary.HasTo {
		t.Fatal("an unrequested bound must not be reported as present")
	}

	onlyTo, err := service.BuildVisitSummary(context.Background(), visitSummaryUser(), nil, visitSummaryDay(28), visitSummaryNow(), time.UTC)
	if err != nil {
		t.Fatalf("build visit summary: %v", err)
	}
	// The upper bound is inclusive: the cycle beginning exactly on `to` is in.
	if onlyTo.CycleCount != 2 || onlyTo.HasFrom || !onlyTo.HasTo {
		t.Fatalf("expected the cycles beginning on day 0 and on day 28 for an up-to-day-28 range, got %d (hasFrom=%v hasTo=%v)", onlyTo.CycleCount, onlyTo.HasFrom, onlyTo.HasTo)
	}
	for _, cycle := range onlyTo.Cycles {
		if cycle.Start.After(*visitSummaryDay(28)) {
			t.Fatalf("cycle starting %s is past the requested `to`", cycle.Start.Format("2006-01-02"))
		}
	}
}

func TestVisitSummaryEmptyRangeHasNoTypicalFigures(t *testing.T) {
	service, _ := newVisitSummaryService(visitSummaryLogs(), nil)

	summary, err := service.BuildVisitSummary(context.Background(), visitSummaryUser(), visitSummaryDay(90), nil, visitSummaryNow(), time.UTC)
	if err != nil {
		t.Fatalf("build visit summary: %v", err)
	}
	if summary.CycleCount != 0 || summary.Cycles == nil {
		t.Fatalf("expected an empty, non-nil cycle list, got %+v", summary.Cycles)
	}
	if summary.MedianCycleLength != 0 || summary.MedianPeriodLength != 0 || summary.MaxCycleLength != 0 {
		t.Fatal("a sample of zero must report no typical figures")
	}
}

func TestVisitSummaryReportsTheLutealBasisThePredictionConsumes(t *testing.T) {
	service, _ := newVisitSummaryService(visitSummaryLogs(), nil)
	user := visitSummaryUser()

	summary, err := service.BuildVisitSummary(context.Background(), user, nil, nil, visitSummaryNow(), time.UTC)
	if err != nil {
		t.Fatalf("build visit summary: %v", err)
	}
	// No temperature or mucus signal and fewer than three measured cycles: the
	// model's constant, and the summary must say so rather than imply a
	// measurement.
	if summary.LutealPhase != defaultLutealPhaseDays || summary.LutealPhaseSource != LutealPhaseSourceDefault || summary.LutealPhaseMeasuredCycles != 0 {
		t.Fatalf("luteal basis = %d days from %q over %d cycles; want the default constant", summary.LutealPhase, summary.LutealPhaseSource, summary.LutealPhaseMeasuredCycles)
	}
	if !strings.Contains(FormatVisitSummaryText(summary, visitSummaryNow()), "the model's standard value") {
		t.Fatal("the text sheet must state that the luteal phase is the model's value, not a measurement")
	}

	user.TrackBBT = true
	signalled, err := service.BuildVisitSummary(context.Background(), user, nil, nil, visitSummaryNow(), time.UTC)
	if err != nil {
		t.Fatalf("build visit summary: %v", err)
	}
	if signalled.LutealPhase <= 0 || signalled.LutealPhaseSource != LutealPhaseSourceDefault {
		t.Fatalf("luteal basis = %d days from %q; with no shift to read it must stay the default", signalled.LutealPhase, signalled.LutealPhaseSource)
	}
}

func TestVisitSummaryTextCarriesCyclesAndDisclaimerButNoIdentity(t *testing.T) {
	service, _ := newVisitSummaryService(visitSummaryLogs(), nil)
	user := visitSummaryUser()

	summary, err := service.BuildVisitSummary(context.Background(), user, visitSummaryDay(28), nil, visitSummaryNow(), time.UTC)
	if err != nil {
		t.Fatalf("build visit summary: %v", err)
	}
	text := FormatVisitSummaryText(summary, visitSummaryNow())

	for _, want := range []string{"Ovumcy visit summary", "Generated: 2026-04-01", "Range: 2026-02-02 to today", "Completed cycles in range: 2", "Typical (median) cycle length: 29 days (shortest 26, longest 31)", "Typical (median) period length: 5 days", "2026-02-02", "2026-03-05", "not medical advice"} {
		if !strings.Contains(text, want) {
			t.Fatalf("visit summary text is missing %q:\n%s", want, text)
		}
	}
	for _, forbidden := range []string{user.Email, user.DisplayName, "secret-endpoint", "webhook"} {
		if strings.Contains(strings.ToLower(text), strings.ToLower(forbidden)) {
			t.Fatalf("visit summary text leaks %q:\n%s", forbidden, text)
		}
	}
	// One row per cycle: the table is the copyable counterpart of the page.
	if got := len(visitSummaryRowPattern.FindAllString(text, -1)); got != summary.CycleCount {
		t.Fatalf("text sheet has %d cycle rows, want %d:\n%s", got, summary.CycleCount, text)
	}
}

func TestVisitSummaryReadsHistoryBeforeTheRangeAndUpToToday(t *testing.T) {
	service, reader := newVisitSummaryService(visitSummaryLogs(), nil)

	if _, err := service.BuildVisitSummary(context.Background(), visitSummaryUser(), visitSummaryDay(28), visitSummaryDay(59), visitSummaryNow(), time.UTC); err != nil {
		t.Fatalf("build visit summary: %v", err)
	}
	// A cycle beginning before the range still feeds the luteal measurement,
	// and a cycle beginning just before `to` needs the next start to have a
	// length at all — so the read is never bounded by the requested `to`.
	if !reader.gotFrom.Before(*visitSummaryDay(28)) || !reader.gotTo.After(visitSummaryNow()) {
		t.Fatalf("logs read from %s to %s; want from before the range and up to today", reader.gotFrom.Format("2006-01-02"), reader.gotTo.Format("2006-01-02"))
	}
}

func TestVisitSummaryPassesTheReadErrorThrough(t *testing.T) {
	service, _ := newVisitSummaryService(nil, errors.New("database is locked"))

	if _, err := service.BuildVisitSummary(context.Background(), visitSummaryUser(), nil, nil, visitSummaryNow(), time.UTC); err == nil {
		t.Fatal("expected the repository error to be returned")
	}
}

func TestVisitSummaryNilLocationAndNilUserAreSafe(t *testing.T) {
	service, _ := newVisitSummaryService(visitSummaryLogs(), nil)

	if _, err := service.BuildVisitSummary(context.Background(), visitSummaryUser(), nil, nil, visitSummaryNow(), nil); err != nil {
		t.Fatalf("a nil location falls back to UTC: %v", err)
	}
	summary, err := service.BuildVisitSummary(context.Background(), nil, nil, nil, visitSummaryNow(), time.UTC)
	if err != nil || summary.CycleCount != 0 || summary.Cycles == nil {
		t.Fatalf("a nil user yields an empty summary, got %+v, %v", summary, err)
	}
}

func TestVisitSummaryTextNamesEachOvulationSourceAndLutealBasis(t *testing.T) {
	day := time.Date(2026, time.February, 2, 0, 0, 0, 0, time.UTC)
	summary := VisitSummary{
		CycleCount: 3,
		Cycles: []VisitSummaryCycle{
			{Start: day, Length: 28, PeriodLength: 4, OvulationDate: day.AddDate(0, 0, 14), OvulationConfirmed: true},
			{Start: day.AddDate(0, 0, 28), Length: 30, OvulationDate: day.AddDate(0, 0, 44), OvulationEstimated: true},
			{Start: day.AddDate(0, 0, 58), Length: 26, PeriodLength: 3},
		},
		LutealPhase: 13, LutealPhaseSource: LutealPhaseSourceMeasured, LutealPhaseMeasuredCycles: 3,
	}
	text := FormatVisitSummaryText(summary, visitSummaryNow())
	for _, want := range []string{"2026-02-16 (confirmed by temperature)", "2026-03-18 (estimated)", "not identified", "Luteal phase basis: 13 days, measured across 3 completed cycles"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text sheet is missing %q:\n%s", want, text)
		}
	}

	inferred := VisitSummary{LutealPhase: 12, LutealPhaseSource: LutealPhaseSourceInferred}
	if text := FormatVisitSummaryText(inferred, visitSummaryNow()); !strings.Contains(text, "12 days, inferred from logged temperature or mucus") {
		t.Fatalf("inferred luteal basis not named:\n%s", text)
	}
	bounded := VisitSummary{To: day, HasTo: true}
	if text := FormatVisitSummaryText(bounded, visitSummaryNow()); !strings.Contains(text, "Range: first recorded cycle to 2026-02-02") || !strings.Contains(text, "No completed cycle began in this range.") {
		t.Fatalf("an up-to range with no cycle did not read as the empty case:\n%s", text)
	}
}
