package services

import (
	"context"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// cycleComparisonLogs builds one daily log per date for an owner with three
// completed 28-day cycles. The first cycle carries five period days, a
// confirmed temperature shift (six low readings, then three high) and a
// headache on one day; the second carries three period days, no temperatures
// and a headache on three days. Symptom id 99 is on no catalogue, and the day
// after the third start falls outside every completed cycle.
func cycleComparisonLogs(t *testing.T, ownerID uint) []models.DailyLog {
	t.Helper()

	logs := make([]models.DailyLog, 0, 70)
	appendLog := func(raw string, period bool, cycleStart bool, bbt *float64, symptomIDs []uint) {
		logs = append(logs, models.DailyLog{
			UserID:     ownerID,
			Date:       mustParseStatsServiceDay(t, raw),
			IsPeriod:   period,
			CycleStart: cycleStart,
			Flow:       models.FlowMedium,
			BBT:        bbt,
			SymptomIDs: symptomIDs,
		})
	}
	low := statsServiceBBTReading(36.0)
	high := statsServiceBBTReading(36.3)

	start := mustParseStatsServiceDay(t, "2026-01-01")
	for offset := 0; offset < 28; offset++ {
		raw := start.AddDate(0, 0, offset).Format("2006-01-02")
		switch {
		case offset == 0:
			appendLog(raw, true, true, low, []uint{2})
		case offset < 5:
			appendLog(raw, true, false, low, nil)
		case offset < 6:
			appendLog(raw, false, false, low, []uint{1})
		case offset < 9:
			appendLog(raw, false, false, high, []uint{99})
		default:
			appendLog(raw, false, false, nil, nil)
		}
	}
	second := mustParseStatsServiceDay(t, "2026-01-29")
	for offset := 0; offset < 28; offset++ {
		raw := second.AddDate(0, 0, offset).Format("2006-01-02")
		switch {
		case offset == 0:
			appendLog(raw, true, true, nil, []uint{1})
		case offset < 3:
			appendLog(raw, true, false, nil, nil)
		case offset == 10 || offset == 20:
			appendLog(raw, false, false, nil, []uint{1})
		default:
			appendLog(raw, false, false, nil, nil)
		}
	}
	appendLog("2026-02-26", true, true, nil, nil)
	appendLog("2026-03-26", true, true, nil, nil)
	appendLog("2026-03-27", false, false, nil, []uint{1, 2})
	return logs
}

func cycleComparisonRows(t *testing.T, service *StatsService, user *models.User, now time.Time, selection CycleComparisonSelection) []CycleHistoryRowViewData {
	t.Helper()

	entries, err := service.BuildCycleHistory(context.Background(), user, now, time.UTC)
	if err != nil {
		t.Fatalf("BuildCycleHistory() unexpected error: %v", err)
	}
	return buildCycleHistoryRows(entries, false, selection)
}

// TestBuildCycleComparisonReadsEveryFigureOffTheHistoryRows pins the card to
// the rows the table and the API serve: the two picked cycles come back as
// picked, the length, period and ovulation figures are the rows' own, a shift
// one cycle never recorded yields no shift difference, and each symptom row
// counts the days it was logged inside each cycle window.
func TestBuildCycleComparisonReadsEveryFigureOffTheHistoryRows(t *testing.T) {
	ownerID := uint(7)
	logs := cycleComparisonLogs(t, ownerID)
	symptomByID := map[uint]models.SymptomType{
		1: {ID: 1, Name: "Headache", Icon: "H"},
		2: {ID: 2, Name: "Cramps", Icon: "C"},
	}
	service := NewStatsService(&stubStatsDayReader{logsForRange: logs}, &stubStatsSymptomReader{})
	now := mustParseStatsServiceDay(t, "2026-04-01")

	selection := CycleComparisonSelection{First: "2026-01-01", Second: "2026-01-29"}
	rows := cycleComparisonRows(t, service, cycleHistoryOwner(ownerID, true), now, selection)
	if len(rows) != 3 {
		t.Fatalf("expected three history rows, got %d", len(rows))
	}
	if !rows[0].SelectedAsFirst || rows[0].SelectedAsSecond {
		t.Fatalf("expected the first row picked as first only, got %+v", rows[0])
	}
	if rows[1].SelectedAsFirst || !rows[1].SelectedAsSecond {
		t.Fatalf("expected the second row picked as second only, got %+v", rows[1])
	}
	if rows[2].SelectedAsFirst || rows[2].SelectedAsSecond {
		t.Fatalf("expected the third row unpicked, got %+v", rows[2])
	}
	if rows[0].PeriodLength != 5 || rows[1].PeriodLength != 3 {
		t.Fatalf("period lengths = %d / %d, want 5 / 3", rows[0].PeriodLength, rows[1].PeriodLength)
	}
	if !rows[0].HasShift() || rows[0].FirstHighDay != 7 {
		t.Fatalf("expected the first cycle to carry its shift on day 7, got %+v", rows[0])
	}

	comparison, ok := buildCycleComparison(rows, logs, symptomByID, time.UTC, selection)
	if !ok {
		t.Fatal("expected a comparison for two distinct picked rows")
	}
	if comparison.First.Key != "2026-01-01" || comparison.Second.Key != "2026-01-29" {
		t.Fatalf("comparison sides = %s / %s", comparison.First.Key, comparison.Second.Key)
	}
	if comparison.LengthDiffLabel != "0" {
		t.Fatalf("length difference = %q, want 0", comparison.LengthDiffLabel)
	}
	if comparison.PeriodDiffLabel != "-2" {
		t.Fatalf("period difference = %q, want -2", comparison.PeriodDiffLabel)
	}
	if !comparison.HasOvulationDiff || comparison.OvulationDiffLabel != cycleComparisonDiffLabel(rows[1].OvulationCycleDay-rows[0].OvulationCycleDay) {
		t.Fatalf("ovulation difference = %q (available %v), want the rows' cycle-day difference", comparison.OvulationDiffLabel, comparison.HasOvulationDiff)
	}
	if comparison.First.OvulationLabelKey != CycleHistoryOvulationConfirmedKey || comparison.Second.OvulationLabelKey != CycleHistoryOvulationEstimatedKey {
		t.Fatalf("ovulation qualifiers = %q / %q, want confirmed then estimated", comparison.First.OvulationLabelKey, comparison.Second.OvulationLabelKey)
	}
	// The second cycle recorded no temperatures, so there is no shift day on
	// that side to compare against.
	if comparison.HasShiftDiff || comparison.ShiftDiffLabel != "" {
		t.Fatalf("shift difference = %q (available %v), want none", comparison.ShiftDiffLabel, comparison.HasShiftDiff)
	}

	if len(comparison.Symptoms) != 2 {
		t.Fatalf("expected two symptom rows, got %+v", comparison.Symptoms)
	}
	// Largest movement first: headache +2, then cramps -1. The uncatalogued id
	// and the day outside every completed cycle are not counted anywhere.
	if got := comparison.Symptoms[0]; got.Name != "Headache" || got.FirstCount != 1 || got.SecondCount != 3 || got.DiffLabel != "+2" {
		t.Fatalf("headache row = %+v, want 1 / 3 / +2", got)
	}
	if got := comparison.Symptoms[1]; got.Name != "Cramps" || got.FirstCount != 1 || got.SecondCount != 0 || got.DiffLabel != "-1" {
		t.Fatalf("cramps row = %+v, want 1 / 0 / -1", got)
	}
}

// TestBuildCycleComparisonNeedsTwoDistinctKnownPicks covers the query string
// as it arrives: a half-filled pick, a row picked twice, a key that names no
// row and an empty history all answer "no comparison" instead of an error.
func TestBuildCycleComparisonNeedsTwoDistinctKnownPicks(t *testing.T) {
	ownerID := uint(7)
	logs := cycleComparisonLogs(t, ownerID)
	service := NewStatsService(&stubStatsDayReader{logsForRange: logs}, &stubStatsSymptomReader{})
	now := mustParseStatsServiceDay(t, "2026-04-01")
	owner := cycleHistoryOwner(ownerID, true)

	rows := cycleComparisonRows(t, service, owner, now, CycleComparisonSelection{})
	if len(rows) != 3 {
		t.Fatalf("expected three history rows, got %d", len(rows))
	}
	for _, row := range rows {
		if row.SelectedAsFirst || row.SelectedAsSecond {
			t.Fatalf("an empty pick selected row %s", row.Key)
		}
	}

	for _, selection := range []CycleComparisonSelection{
		{First: "2026-01-01"},
		{Second: "2026-01-29"},
		{First: "2026-01-01", Second: "2026-01-01"},
		{First: "1999-01-01", Second: "2026-01-29"},
		{First: "2026-01-01", Second: "not-a-day"},
	} {
		if _, ok := buildCycleComparison(rows, logs, nil, time.UTC, selection); ok {
			t.Errorf("pick %+v: expected no comparison", selection)
		}
	}
	if _, ok := buildCycleComparison(nil, logs, nil, time.UTC, CycleComparisonSelection{First: "2026-01-01", Second: "2026-01-29"}); ok {
		t.Error("expected no comparison without any history rows")
	}

	// An unknown first key still highlights the row the second key named, so
	// the owner sees which half of the pick the page understood.
	marked := buildCycleHistoryRows([]CycleHistoryEntry{{Start: mustParseStatsServiceDay(t, "2026-01-01")}}, false, CycleComparisonSelection{First: "1999-01-01", Second: "2026-01-01"})
	if !marked[0].SelectedAsSecond || marked[0].SelectedAsFirst {
		t.Fatalf("expected the matched second pick to mark its row, got %+v", marked[0])
	}
}

// TestBuildCycleRowsWithholdTheEstimatedOvulationUnderSuppression: a model
// estimate about a past cycle is a projection, so a suppressed account's
// table drops it, while the shift its temperatures recorded stays.
func TestBuildCycleRowsWithholdTheEstimatedOvulationUnderSuppression(t *testing.T) {
	ownerID := uint(7)
	logs := cycleComparisonLogs(t, ownerID)
	service := NewStatsService(&stubStatsDayReader{logsForRange: logs}, &stubStatsSymptomReader{})
	now := mustParseStatsServiceDay(t, "2026-04-01")

	entries, err := service.BuildCycleHistory(context.Background(), cycleHistoryOwner(ownerID, true), now, time.UTC)
	if err != nil {
		t.Fatalf("BuildCycleHistory() unexpected error: %v", err)
	}
	rows := buildCycleHistoryRows(entries, true, CycleComparisonSelection{})
	if !rows[0].HasOvulation() || rows[0].OvulationLabelKey != CycleHistoryOvulationConfirmedKey {
		t.Fatalf("the confirmed ovulation is recorded history and must stay, got %+v", rows[0])
	}
	if rows[1].HasOvulation() || rows[1].OvulationLabelKey != "" {
		t.Fatalf("the estimated ovulation is a projection and must go, got %+v", rows[1])
	}
}

// TestStatsPageComparisonReadsTheSameRowsAsTheHistoryAPI is the page-level
// half: the page lists the cycles BuildCycleHistory serves, picks reach the
// card through the page view, and the plain page view never carries a card.
func TestStatsPageComparisonReadsTheSameRowsAsTheHistoryAPI(t *testing.T) {
	ownerID := uint(7)
	logs := cycleComparisonLogs(t, ownerID)
	service := NewStatsService(
		&stubStatsDayReader{logsForRange: logs},
		&stubStatsSymptomReader{symptoms: []models.SymptomType{{ID: 1, Name: "Headache", Icon: "H"}, {ID: 2, Name: "Cramps", Icon: "C"}}},
	)
	now := mustParseStatsServiceDay(t, "2026-04-01")
	owner := cycleHistoryOwner(ownerID, true)

	entries, err := service.BuildCycleHistory(context.Background(), owner, now, time.UTC)
	if err != nil {
		t.Fatalf("BuildCycleHistory() unexpected error: %v", err)
	}

	plain, err := service.BuildStatsPageViewData(context.Background(), owner, "en", "Cycle %d", now, time.UTC, 12)
	if err != nil {
		t.Fatalf("BuildStatsPageViewData() unexpected error: %v", err)
	}
	if len(plain.CycleHistory) != len(entries) {
		t.Fatalf("page lists %d cycles, the API serves %d", len(plain.CycleHistory), len(entries))
	}
	for index, row := range plain.CycleHistory {
		if row.Key != CalendarDayKey(entries[index].Start) || row.Length != entries[index].Length || row.PeriodLength != entries[index].PeriodLength {
			t.Fatalf("page row %d = %+v, API entry = %+v", index, row, entries[index])
		}
	}
	if plain.CycleComparison != nil {
		t.Fatalf("an unpicked page carried a comparison: %+v", plain.CycleComparison)
	}

	selection := CycleComparisonSelection{First: CalendarDayKey(entries[0].Start), Second: CalendarDayKey(entries[1].Start)}
	picked, err := service.BuildStatsPageViewDataWithComparison(context.Background(), owner, "en", "Cycle %d", now, time.UTC, 12, selection)
	if err != nil {
		t.Fatalf("BuildStatsPageViewDataWithComparison() unexpected error: %v", err)
	}
	if picked.CycleComparison == nil {
		t.Fatal("expected the picked page to carry the comparison card")
	}
	if len(picked.CycleHistory) != len(entries) || picked.CycleHistory[2].SelectedAsFirst || picked.CycleHistory[2].SelectedAsSecond {
		t.Fatalf("the picks must not change which cycles the page lists: %+v", picked.CycleHistory)
	}
	if !picked.CycleHistory[0].SelectedAsFirst || !picked.CycleHistory[1].SelectedAsSecond {
		t.Fatalf("expected both picked rows marked, got %+v", picked.CycleHistory)
	}
	if got := picked.CycleComparison; got.PeriodDiffLabel != "-2" || len(got.Symptoms) != 2 {
		t.Fatalf("comparison card = %+v", got)
	}

	// A pick naming no row of this owner's history produces no card, while the
	// rest of the page is unchanged.
	unknown, err := service.BuildStatsPageViewDataWithComparison(context.Background(), owner, "en", "Cycle %d", now, time.UTC, 12, CycleComparisonSelection{First: "1999-01-01", Second: "2026-02-26"})
	if err != nil {
		t.Fatalf("BuildStatsPageViewDataWithComparison() unexpected error: %v", err)
	}
	if unknown.CycleComparison != nil {
		t.Fatalf("an unmatched pick produced a comparison: %+v", unknown.CycleComparison)
	}
}
