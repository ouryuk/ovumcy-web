package services

import (
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

func TestBuildCalendarDayStatesProjectsOvulationIntoFutureCycles(t *testing.T) {
	monthStart := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.February, 23, 0, 0, 0, 0, time.UTC)

	stats := CycleStats{
		// CompletedCycleCount lifts the fixture above the first-cycle floor
		// (FertilityProjectionSuppressed): these cases pin the window math, not
		// the tier that withholds a window with only the slider behind it.
		CompletedCycleCount:  1,
		MedianCycleLength:    28,
		AveragePeriodLength:  5,
		LastPeriodStart:      time.Date(2026, time.February, 10, 0, 0, 0, 0, time.UTC),
		NextPeriodStart:      time.Date(2026, time.March, 10, 0, 0, 0, 0, time.UTC),
		OvulationDate:        time.Date(2026, time.February, 23, 0, 0, 0, 0, time.UTC),
		FertilityWindowStart: time.Date(2026, time.February, 18, 0, 0, 0, 0, time.UTC),
		FertilityWindowEnd:   time.Date(2026, time.February, 24, 0, 0, 0, 0, time.UTC),
	}

	days := BuildCalendarDayStates(nil, monthStart, nil, stats, now, time.UTC)

	ovulationDay := findCalendarDayStateByDateString(t, days, "2026-03-23")
	if !ovulationDay.IsOvulation {
		t.Fatalf("expected projected ovulation marker on 2026-03-23")
	}
	if ovulationDay.IsFertility {
		t.Fatalf("expected ovulation day to not be marked as fertile state")
	}
	if ovulationDay.IsPredicted {
		t.Fatalf("did not expect ovulation day to be marked as predicted period")
	}

	preFertileDay := findCalendarDayStateByDateString(t, days, "2026-03-16")
	if !preFertileDay.IsPreFertile {
		t.Fatalf("expected projected pre-fertile marker on 2026-03-16")
	}
	if preFertileDay.IsPredicted || preFertileDay.IsFertility || preFertileDay.IsOvulation {
		t.Fatalf("expected pre-fertile day to be distinct from predicted period, fertile, and ovulation states")
	}
}

func TestBuildCalendarDayStatesIncludesCurrentBaselinePeriodWindow(t *testing.T) {
	monthStart := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.March, 12, 0, 0, 0, 0, time.UTC)

	stats := CycleStats{
		CompletedCycleCount: 1,
		AveragePeriodLength: 5,
		LastPeriodStart:     time.Date(2026, time.March, 8, 0, 0, 0, 0, time.UTC),
	}

	days := BuildCalendarDayStates(nil, monthStart, nil, stats, now, time.UTC)

	for _, dateString := range []string{"2026-03-08", "2026-03-09", "2026-03-10", "2026-03-11", "2026-03-12"} {
		day := findCalendarDayStateByDateString(t, days, dateString)
		if !day.IsPredicted {
			t.Fatalf("expected baseline period day %s to be marked as predicted period", dateString)
		}
	}

	for _, dateString := range []string{"2026-03-13", "2026-03-14", "2026-03-15"} {
		day := findCalendarDayStateByDateString(t, days, dateString)
		if !day.IsPreFertile {
			t.Fatalf("expected baseline pre-fertile day %s to be marked as low-risk gap", dateString)
		}
		if day.IsPredicted || day.IsFertility || day.IsOvulation {
			t.Fatalf("expected baseline pre-fertile day %s to stay distinct from other prediction states", dateString)
		}
	}
}

// TestBuildCalendarDayStatesMarksThePredictedStartWindow pins the two facts the
// grid used to render with one shading: the days the next period may START on
// (the dashboard's "Next period: X — Y") and the projected bleeding days that
// follow the first of them. The window is the dashboard's own range, so the two
// surfaces cannot disagree, and it stops at the next cycle.
func TestBuildCalendarDayStatesMarksThePredictedStartWindow(t *testing.T) {
	monthStart := time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.March, 20, 0, 0, 0, 0, time.UTC)

	stats := CycleStats{
		MedianCycleLength:   28,
		AveragePeriodLength: 5,
		CompletedCycleCount: 4,
		CycleLengthStdDev:   2,
		LastPeriodStart:     time.Date(2026, time.March, 8, 0, 0, 0, 0, time.UTC),
		NextPeriodStart:     time.Date(2026, time.April, 5, 0, 0, 0, 0, time.UTC),
	}

	rangeStart, rangeEnd, hasRange := DashboardPredictionRange(nil, stats, stats.NextPeriodStart, time.UTC)
	if !hasRange || CalendarDayKey(rangeStart) != "2026-04-03" || CalendarDayKey(rangeEnd) != "2026-04-07" {
		t.Fatalf("test setup expects the dashboard range 2026-04-03..2026-04-07, got %s..%s (hasRange=%t)",
			CalendarDayKey(rangeStart), CalendarDayKey(rangeEnd), hasRange)
	}

	days := BuildCalendarDayStates(nil, monthStart, nil, stats, now, time.UTC)

	for _, dateString := range []string{"2026-04-03", "2026-04-04", "2026-04-05", "2026-04-06", "2026-04-07"} {
		if !findCalendarDayStateByDateString(t, days, dateString).IsPredictedStartWindow {
			t.Fatalf("expected %s to be marked as a predicted start-window day", dateString)
		}
	}

	// Ahead of the window the period has not been projected to start yet, and
	// past its end the remaining projected bleeding days are a different fact.
	beforeWindow := findCalendarDayStateByDateString(t, days, "2026-04-02")
	if beforeWindow.IsPredictedStartWindow || beforeWindow.IsPredicted {
		t.Fatalf("expected 2026-04-02 to carry no period projection, got %#v", beforeWindow)
	}

	afterWindow := findCalendarDayStateByDateString(t, days, "2026-04-08")
	if afterWindow.IsPredictedStartWindow {
		t.Fatalf("expected 2026-04-08 to sit outside the start window, got %#v", afterWindow)
	}
	if !afterWindow.IsPredicted {
		t.Fatalf("expected 2026-04-08 to stay a projected period day, got %#v", afterWindow)
	}

	// The cycle chained after the next one is a projection of a projection: it
	// keeps the plain projected shading and gets no window of its own.
	mayDays := BuildCalendarDayStates(nil, time.Date(2026, time.May, 1, 0, 0, 0, 0, time.UTC), nil, stats, now, time.UTC)
	chained := findCalendarDayStateByDateString(t, mayDays, "2026-05-03")
	if !chained.IsPredicted || chained.IsPredictedStartWindow {
		t.Fatalf("expected the chained cycle on 2026-05-03 to stay a plain projected period day, got %#v", chained)
	}
}

// A start window is a projection, so it follows every suppression the other
// projected states follow — including the one that empties the grid entirely.
func TestBuildCalendarDayStatesWithholdsTheStartWindowWhenPredictionsAreOff(t *testing.T) {
	monthStart := time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.March, 20, 0, 0, 0, 0, time.UTC)
	user := &models.User{Role: models.RoleOwner, UnpredictableCycle: true}

	stats := CycleStats{
		MedianCycleLength:   28,
		AveragePeriodLength: 5,
		CompletedCycleCount: 4,
		CycleLengthStdDev:   2,
		LastPeriodStart:     time.Date(2026, time.March, 8, 0, 0, 0, 0, time.UTC),
		NextPeriodStart:     time.Date(2026, time.April, 5, 0, 0, 0, 0, time.UTC),
	}

	days := BuildCalendarDayStates(user, monthStart, nil, stats, now, time.UTC)

	for _, dateString := range []string{"2026-04-03", "2026-04-05", "2026-04-07"} {
		day := findCalendarDayStateByDateString(t, days, dateString)
		if day.IsPredictedStartWindow || day.IsPredicted {
			t.Fatalf("unpredictable-cycle mode must paint no period projection on %s, got %#v", dateString, day)
		}
	}
}

func TestBuildCalendarDayStatesMarksTentativeOvulationWhenBBTHasNoShift(t *testing.T) {
	monthStart := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.March, 14, 0, 0, 0, 0, time.UTC)

	logs := []models.DailyLog{
		{Date: time.Date(2026, time.March, 1, 7, 0, 0, 0, time.UTC), BBT: new(36.40)},
		{Date: time.Date(2026, time.March, 2, 7, 0, 0, 0, time.UTC), BBT: new(36.42)},
		{Date: time.Date(2026, time.March, 3, 7, 0, 0, 0, time.UTC), BBT: new(36.41)},
		{Date: time.Date(2026, time.March, 4, 7, 0, 0, 0, time.UTC), BBT: new(36.39)},
		{Date: time.Date(2026, time.March, 5, 7, 0, 0, 0, time.UTC), BBT: new(36.43)},
		{Date: time.Date(2026, time.March, 6, 7, 0, 0, 0, time.UTC), BBT: new(36.44)},
		{Date: time.Date(2026, time.March, 7, 7, 0, 0, 0, time.UTC), BBT: new(36.45)},
		{Date: time.Date(2026, time.March, 8, 7, 0, 0, 0, time.UTC), BBT: new(36.43)},
	}

	stats := CycleStats{
		CompletedCycleCount:  1,
		LastPeriodStart:      time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC),
		NextPeriodStart:      time.Date(2026, time.March, 29, 0, 0, 0, 0, time.UTC),
		OvulationDate:        time.Date(2026, time.March, 15, 0, 0, 0, 0, time.UTC),
		FertilityWindowStart: time.Date(2026, time.March, 10, 0, 0, 0, 0, time.UTC),
		FertilityWindowEnd:   time.Date(2026, time.March, 15, 0, 0, 0, 0, time.UTC),
	}

	days := BuildCalendarDayStates(&models.User{TrackBBT: true}, monthStart, logs, stats, now, time.UTC)

	ovulationDay := findCalendarDayStateByDateString(t, days, "2026-03-15")
	if !ovulationDay.IsTentativeOvulation {
		t.Fatalf("expected tentative ovulation marker on 2026-03-15, got %#v", ovulationDay)
	}
	if ovulationDay.IsOvulation {
		t.Fatalf("expected confirmed ovulation marker to be removed when no BBT shift is present")
	}
}

// TestBuildCalendarDayStatesKeepsBBTDemotedDashInGridOnEveryRunDate is the
// service-layer regression guard behind the BBT tentative-dash calendar e2e.
// The demotion paints a single tentative-ovulation dash on the predicted
// OvulationDate, but the calendar renders only the current month, whose
// Sunday-aligned 6-week grid extends at most 6 days before the 1st and after
// the last day. A past or future ovulation anchor can therefore slip past the
// grid's leading/trailing edge in the first/last days of a month (which is how
// the e2e flaked). Anchoring ovulation on today — last_period_start = today-13,
// ovulation = cycleStart + 13 — keeps the dash in-grid on every run date.
// Sweep a full year of run dates to lock that invariant in without a browser.
func TestBuildCalendarDayStatesKeepsBBTDemotedDashInGridOnEveryRunDate(t *testing.T) {
	location := time.UTC
	firstRunDate := time.Date(2026, time.January, 1, 0, 0, 0, 0, location)
	user := &models.User{TrackBBT: true}

	for offset := range 366 {
		today := firstRunDate.AddDate(0, 0, offset)
		todayKey := today.Format("2006-01-02")
		cycleStart := today.AddDate(0, 0, -13)
		stats := CycleStats{
			CompletedCycleCount: 1,
			LastPeriodStart:     cycleStart,
			OvulationDate:       today,
			NextPeriodStart:     cycleStart.AddDate(0, 0, 28),
		}
		monthStart := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, location)

		days := BuildCalendarDayStates(user, monthStart, nil, stats, today, location)

		dashDays := make([]string, 0, 1)
		var todayState *CalendarDayState
		for index := range days {
			if days[index].IsTentativeOvulation {
				dashDays = append(dashDays, days[index].DateString)
			}
			if days[index].DateString == todayKey {
				todayState = &days[index]
			}
		}

		if todayState == nil {
			t.Fatalf("run date %s: today is not present in the rendered grid", todayKey)
		}
		if !todayState.IsTentativeOvulation {
			t.Fatalf("run date %s: expected tentative dash on today, got %#v", todayKey, *todayState)
		}
		if todayState.IsOvulation {
			t.Fatalf("run date %s: expected the demoted day to carry no confirmed dot", todayKey)
		}
		// Exactly one dash, on today. A confirmed dot may still appear elsewhere
		// (the next predicted cycle), but it is asserted off the demoted day above.
		if len(dashDays) != 1 || dashDays[0] != todayKey {
			t.Fatalf("run date %s: expected exactly one tentative dash on today, got %v", todayKey, dashDays)
		}
	}
}

func TestBuildCalendarDayStatesSeparatesFertilityEdgeAndPeak(t *testing.T) {
	monthStart := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.March, 12, 0, 0, 0, 0, time.UTC)

	stats := CycleStats{
		CompletedCycleCount:  1,
		LastPeriodStart:      time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC),
		NextPeriodStart:      time.Date(2026, time.March, 29, 0, 0, 0, 0, time.UTC),
		OvulationDate:        time.Date(2026, time.March, 15, 0, 0, 0, 0, time.UTC),
		FertilityWindowStart: time.Date(2026, time.March, 10, 0, 0, 0, 0, time.UTC),
		FertilityWindowEnd:   time.Date(2026, time.March, 15, 0, 0, 0, 0, time.UTC),
	}

	days := BuildCalendarDayStates(nil, monthStart, nil, stats, now, time.UTC)

	edgeDay := findCalendarDayStateByDateString(t, days, "2026-03-10")
	if !edgeDay.IsFertilityEdge || edgeDay.IsFertilityPeak || !edgeDay.IsFertility {
		t.Fatalf("expected 2026-03-10 to render as fertile edge, got %#v", edgeDay)
	}

	peakDay := findCalendarDayStateByDateString(t, days, "2026-03-14")
	if peakDay.IsFertilityEdge || !peakDay.IsFertilityPeak || !peakDay.IsFertility {
		t.Fatalf("expected 2026-03-14 to render as fertile peak, got %#v", peakDay)
	}

	ovulationDay := findCalendarDayStateByDateString(t, days, "2026-03-15")
	if !ovulationDay.IsOvulation || !ovulationDay.IsFertilityPeak || ovulationDay.IsFertility {
		t.Fatalf("expected ovulation day to keep the peak marker without fertile fill, got %#v", ovulationDay)
	}
}

// This fixture's projected ovulation day and the detector's confirmed day are
// the SAME date (Mar 15), so it says only that a shift leaves a solid marker
// standing somewhere — it cannot see which of the two days carries it. The day
// the marker lands on is pinned by
// TestBuildCalendarDayStatesMovesConfirmedOvulationToTheDetectorsDay below,
// whose two dates differ on purpose.
func TestBuildCalendarDayStatesKeepsConfirmedOvulationWhenBBTHasShift(t *testing.T) {
	monthStart := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.March, 18, 0, 0, 0, 0, time.UTC)

	logs := []models.DailyLog{
		// 6-day coverline window (max 36.43), then a 3-day rise Mar16-18.
		{Date: time.Date(2026, time.March, 10, 7, 0, 0, 0, time.UTC), BBT: new(36.40)},
		{Date: time.Date(2026, time.March, 11, 7, 0, 0, 0, time.UTC), BBT: new(36.42)},
		{Date: time.Date(2026, time.March, 12, 7, 0, 0, 0, time.UTC), BBT: new(36.41)},
		{Date: time.Date(2026, time.March, 13, 7, 0, 0, 0, time.UTC), BBT: new(36.39)},
		{Date: time.Date(2026, time.March, 14, 7, 0, 0, 0, time.UTC), BBT: new(36.43)},
		{Date: time.Date(2026, time.March, 15, 7, 0, 0, 0, time.UTC), BBT: new(36.42)},
		{Date: time.Date(2026, time.March, 16, 7, 0, 0, 0, time.UTC), BBT: new(36.66)},
		{Date: time.Date(2026, time.March, 17, 7, 0, 0, 0, time.UTC), BBT: new(36.67)},
		{Date: time.Date(2026, time.March, 18, 7, 0, 0, 0, time.UTC), BBT: new(36.69)},
	}

	stats := CycleStats{
		CompletedCycleCount:  1,
		LastPeriodStart:      time.Date(2026, time.March, 10, 0, 0, 0, 0, time.UTC),
		NextPeriodStart:      time.Date(2026, time.April, 7, 0, 0, 0, 0, time.UTC),
		OvulationDate:        time.Date(2026, time.March, 15, 0, 0, 0, 0, time.UTC),
		FertilityWindowStart: time.Date(2026, time.March, 10, 0, 0, 0, 0, time.UTC),
		FertilityWindowEnd:   time.Date(2026, time.March, 15, 0, 0, 0, 0, time.UTC),
	}

	days := BuildCalendarDayStates(&models.User{TrackBBT: true}, monthStart, logs, stats, now, time.UTC)

	ovulationDay := findCalendarDayStateByDateString(t, days, "2026-03-15")
	if !ovulationDay.IsOvulation {
		t.Fatalf("expected confirmed ovulation marker to remain when BBT shift exists, got %#v", ovulationDay)
	}
	if ovulationDay.IsTentativeOvulation {
		t.Fatalf("expected tentative ovulation marker to stay off when BBT shift exists")
	}
}

// A detected BBT shift confirms an ovulation that already happened, so the grid
// must mark the day the shared 3-over-6 detector named — not the day the model
// projected before the temperatures arrived. The two surfaces that read one
// detector are checked against each other here: the calendar's solid marker and
// the stats chart's marker index.
func TestBuildCalendarDayStatesMovesConfirmedOvulationToTheDetectorsDay(t *testing.T) {
	monthStart := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	cycleStart := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.March, 20, 0, 0, 0, 0, time.UTC)

	// Cycle day 1 is Mar 1, so a 28-day cycle with a 14-day luteal phase projects
	// ovulation onto cycle day 14 (Mar 14). The recorded temperatures put the
	// 3-over-6 shift on cycle days 18-20 (Mar 18-20), which confirms cycle day 17
	// (Mar 17) — three days off the projection, on purpose.
	logs := []models.DailyLog{
		// 6-day coverline window (max 36.43) on cycle days 12-17.
		{Date: time.Date(2026, time.March, 12, 7, 0, 0, 0, time.UTC), BBT: new(36.40)},
		{Date: time.Date(2026, time.March, 13, 7, 0, 0, 0, time.UTC), BBT: new(36.42)},
		{Date: time.Date(2026, time.March, 14, 7, 0, 0, 0, time.UTC), BBT: new(36.41)},
		{Date: time.Date(2026, time.March, 15, 7, 0, 0, 0, time.UTC), BBT: new(36.39)},
		{Date: time.Date(2026, time.March, 16, 7, 0, 0, 0, time.UTC), BBT: new(36.43)},
		{Date: time.Date(2026, time.March, 17, 7, 0, 0, 0, time.UTC), BBT: new(36.42)},
		// Three-day rise, the third at least 0.2 °C over the coverline.
		{Date: time.Date(2026, time.March, 18, 7, 0, 0, 0, time.UTC), BBT: new(36.66)},
		{Date: time.Date(2026, time.March, 19, 7, 0, 0, 0, time.UTC), BBT: new(36.67)},
		{Date: time.Date(2026, time.March, 20, 7, 0, 0, 0, time.UTC), BBT: new(36.69)},
	}

	stats := CycleStats{
		CompletedCycleCount:  1,
		LastPeriodStart:      cycleStart,
		NextPeriodStart:      time.Date(2026, time.March, 29, 0, 0, 0, 0, time.UTC),
		OvulationDate:        time.Date(2026, time.March, 14, 0, 0, 0, 0, time.UTC),
		FertilityWindowStart: time.Date(2026, time.March, 9, 0, 0, 0, 0, time.UTC),
		FertilityWindowEnd:   time.Date(2026, time.March, 14, 0, 0, 0, 0, time.UTC),
	}

	days := BuildCalendarDayStates(&models.User{TrackBBT: true}, monthStart, logs, stats, now, time.UTC)

	confirmedDay := findCalendarDayStateByDateString(t, days, "2026-03-17")
	if !confirmedDay.IsOvulation {
		t.Fatalf("expected the detector's day to carry the solid ovulation marker, got %#v", confirmedDay)
	}
	if confirmedDay.IsTentativeOvulation {
		t.Fatalf("expected the confirmed day to be solid, not tentative, got %#v", confirmedDay)
	}

	projectedDay := findCalendarDayStateByDateString(t, days, "2026-03-14")
	if projectedDay.IsOvulation {
		t.Fatalf("expected the superseded projection to lose the ovulation marker, got %#v", projectedDay)
	}
	if projectedDay.IsTentativeOvulation {
		t.Fatalf("expected the superseded projection to carry no ovulation marker at all, got %#v", projectedDay)
	}

	// Same logs, same detector: the stats chart marker must name the same day.
	chart := buildCurrentCycleBBTChart("en", stats, logs, now, time.UTC)
	if !chart.HasMarker {
		t.Fatalf("expected the stats chart to carry a marker for the same logs")
	}
	chartMarkerDate := CalendarDayKey(cycleStart.AddDate(0, 0, chart.MarkerIndex))
	if chartMarkerDate != "2026-03-17" {
		t.Fatalf("stats chart marker is on %s, calendar marker on 2026-03-17", chartMarkerDate)
	}
}

func TestBuildCalendarDayStatesPaintsHistoricalFertileWindowsWhenEnabled(t *testing.T) {
	// Two consecutive cycle starts 28 days apart with luteal phase 14 imply
	// ovulation on cycle day 14 (= cycle_start + 13 days). For a cycle starting
	// 2026-01-04 the historical ovulation falls on 2026-01-17, with a fertile
	// window of [2026-01-12, 2026-01-17] and a pre-fertile gap of
	// [2026-01-09, 2026-01-11] (period of 5 days ending 2026-01-08).
	monthStart := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.February, 15, 0, 0, 0, 0, time.UTC)

	logs := []models.DailyLog{
		{Date: time.Date(2026, time.January, 4, 0, 0, 0, 0, time.UTC), IsPeriod: true, CycleStart: true, Flow: models.FlowMedium},
		{Date: time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC), IsPeriod: true, CycleStart: true, Flow: models.FlowMedium},
	}
	stats := CycleStats{
		AverageCycleLength:  28,
		MedianCycleLength:   28,
		AveragePeriodLength: 5,
		LutealPhase:         14,
		LastPeriodStart:     time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC),
	}
	user := &models.User{ShowHistoricalPhases: true}

	days := BuildCalendarDayStates(user, monthStart, logs, stats, now, time.UTC)

	ovulation := findCalendarDayStateByDateString(t, days, "2026-01-17")
	if !ovulation.IsOvulation {
		t.Fatalf("expected historical ovulation marker on 2026-01-17, got %#v", ovulation)
	}

	for _, dateString := range []string{"2026-01-12", "2026-01-13", "2026-01-14", "2026-01-15", "2026-01-16", "2026-01-17"} {
		day := findCalendarDayStateByDateString(t, days, dateString)
		if !day.IsFertility && !day.IsOvulation {
			t.Fatalf("expected historical fertility marker on %s, got %#v", dateString, day)
		}
	}

	for _, dateString := range []string{"2026-01-09", "2026-01-10", "2026-01-11"} {
		day := findCalendarDayStateByDateString(t, days, dateString)
		if !day.IsPreFertile {
			t.Fatalf("expected historical pre-fertile gap on %s, got %#v", dateString, day)
		}
	}
}

func TestBuildCalendarDayStatesHidesHistoricalFertileWindowsByDefault(t *testing.T) {
	monthStart := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.February, 15, 0, 0, 0, 0, time.UTC)

	logs := []models.DailyLog{
		{Date: time.Date(2026, time.January, 4, 0, 0, 0, 0, time.UTC), IsPeriod: true, CycleStart: true, Flow: models.FlowMedium},
		{Date: time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC), IsPeriod: true, CycleStart: true, Flow: models.FlowMedium},
	}
	stats := CycleStats{
		AverageCycleLength:  28,
		MedianCycleLength:   28,
		AveragePeriodLength: 5,
		LutealPhase:         14,
		LastPeriodStart:     time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC),
	}
	// Default ShowHistoricalPhases is false; explicit zero-value User confirms
	// the upstream behavior is preserved when the toggle is not opted in.
	user := &models.User{}

	days := BuildCalendarDayStates(user, monthStart, logs, stats, now, time.UTC)

	for _, dateString := range []string{"2026-01-12", "2026-01-13", "2026-01-14", "2026-01-15", "2026-01-16", "2026-01-17"} {
		day := findCalendarDayStateByDateString(t, days, dateString)
		if day.IsFertility || day.IsOvulation {
			t.Fatalf("expected no historical fertility paint on %s when toggle is off, got %#v", dateString, day)
		}
	}
}

// TestBuildCalendarDayStatesStopsThePeriodBandAtTheOvulationDay pins the grid's
// half of "the published day wins": the projected period band is drawn from the
// owner's AVERAGE period length, and an owner with a long average period and a
// short cycle has that band reach over the very day the same grid marks as the
// ovulation and shades as fertile. One cell then carried the expected-bleeding
// shading, the fertile shading and the ovulation marker at once. The band now
// ends the day before the published ovulation day; the days before it are
// unaffected, and a day the owner logged bleeding on is drawn from the log.
func TestBuildCalendarDayStatesStopsThePeriodBandAtTheOvulationDay(t *testing.T) {
	monthStart := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.March, 6, 0, 0, 0, 0, time.UTC)

	stats := CycleStats{
		CompletedCycleCount:  3,
		MedianCycleLength:    21,
		AverageCycleLength:   21,
		AveragePeriodLength:  10,
		LastPeriodStart:      time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC),
		NextPeriodStart:      time.Date(2026, time.March, 22, 0, 0, 0, 0, time.UTC),
		OvulationDate:        time.Date(2026, time.March, 6, 0, 0, 0, 0, time.UTC),
		FertilityWindowStart: time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC),
		FertilityWindowEnd:   time.Date(2026, time.March, 6, 0, 0, 0, 0, time.UTC),
	}

	days := BuildCalendarDayStates(nil, monthStart, nil, stats, now, time.UTC)

	ovulationDay := findCalendarDayStateByDateString(t, days, "2026-03-06")
	if !ovulationDay.IsOvulation {
		t.Fatalf("fixture: the grid must mark 2026-03-06 as the ovulation day")
	}
	if ovulationDay.IsPredicted {
		t.Fatalf("the ovulation day must not also be shaded as an expected period day")
	}
	for _, dateString := range []string{"2026-03-07", "2026-03-08", "2026-03-09", "2026-03-10"} {
		if day := findCalendarDayStateByDateString(t, days, dateString); day.IsPredicted {
			t.Fatalf("%s: the projected period band must end before the published ovulation day, not run past it", dateString)
		}
	}
	if day := findCalendarDayStateByDateString(t, days, "2026-03-03"); !day.IsPredicted {
		t.Fatalf("2026-03-03: the clamp shortens the projected period band, it does not remove it")
	}
}

// TestBuildCalendarDayStatesMarksTheOverlapOfTheBandAndTheWindow is the other
// half of the case the clamp above only narrowed. Clamping the band at the
// ovulation day leaves the days BEFORE it carrying both statements at once: the
// projected period band and the fertile window are true on the same cell, which
// is what a short cycle with a long average period produces and what a
// bleeding-inside-the-fertile-window cycle really looks like. The grid paints
// one fill per cell, so before the overlap state existed the band's fill simply
// outranked the window's and the window lost days it actually has.
//
// The fixture is the reported one: a 10-day average period against a 21-day
// cycle whose ovulation falls on cycle day 6, so the band runs 03-01..03-05 and
// the window 03-01..03-06. Every overlap day is asserted to keep BOTH source
// flags — the derived reading must not be a way of clearing one of them, which
// is exactly the alternative this fix rejected.
func TestBuildCalendarDayStatesMarksTheOverlapOfTheBandAndTheWindow(t *testing.T) {
	monthStart := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.March, 6, 0, 0, 0, 0, time.UTC)

	stats := CycleStats{
		CompletedCycleCount:  3,
		MedianCycleLength:    21,
		AverageCycleLength:   21,
		AveragePeriodLength:  10,
		LastPeriodStart:      time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC),
		NextPeriodStart:      time.Date(2026, time.March, 22, 0, 0, 0, 0, time.UTC),
		OvulationDate:        time.Date(2026, time.March, 6, 0, 0, 0, 0, time.UTC),
		FertilityWindowStart: time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC),
		FertilityWindowEnd:   time.Date(2026, time.March, 6, 0, 0, 0, 0, time.UTC),
	}

	days := BuildCalendarDayStates(nil, monthStart, nil, stats, now, time.UTC)

	for _, dateString := range []string{"2026-03-01", "2026-03-02", "2026-03-03", "2026-03-04", "2026-03-05"} {
		day := findCalendarDayStateByDateString(t, days, dateString)
		if !day.IsPredictedFertileOverlap {
			t.Errorf("%s: the band and the window are both true here, expected the overlap state", dateString)
		}
		if !day.IsPredicted {
			t.Errorf("%s: the overlap must not clear the projected period band", dateString)
		}
		if !day.IsFertilityEdge && !day.IsFertilityPeak {
			t.Errorf("%s: the overlap must not clear the fertile window", dateString)
		}
		if !day.IsFertility {
			t.Errorf("%s: the overlap must not clear the narrowed fertile reading either", dateString)
		}
	}

	// The ovulation day itself: the band already stops before it, so it is a
	// window day and nothing else. It must not be swept into the overlap by a
	// predicate that reads the window alone.
	ovulationDay := findCalendarDayStateByDateString(t, days, "2026-03-06")
	if !ovulationDay.IsFertilityPeak || !ovulationDay.IsOvulation {
		t.Fatalf("fixture: 2026-03-06 must be the ovulation day inside the window")
	}
	if ovulationDay.IsPredicted || ovulationDay.IsPredictedFertileOverlap {
		t.Errorf("2026-03-06: the clamped band ends before the ovulation day, so there is no overlap on it")
	}

	// The band-only control, from the chained cycle: its band runs 03-22..03-31
	// while its window is 03-23..03-28, so 03-30 is a projected period day with
	// no window over it. A predicate that read the band alone would paint the
	// new fill here. (03-06 above is the window-only control — a window day the
	// clamp left outside the band.)
	bandOnly := findCalendarDayStateByDateString(t, days, "2026-03-30")
	if !bandOnly.IsPredicted {
		t.Fatalf("fixture: 2026-03-30 must be a projected period day of the chained cycle")
	}
	if bandOnly.IsFertilityEdge || bandOnly.IsFertilityPeak || bandOnly.IsPredictedFertileOverlap {
		t.Errorf("2026-03-30: a band day outside every window must keep the plain projected-period state")
	}
}

// The same overlap where the predicted START window also covers it. The grid
// ranks the start window above the projected band, so without a rung of its own
// those days paint as start-window only and cut a hole through the middle of a
// window whose remaining days now carry the overlap fill. The flag itself stays
// anchored to the band — a start-window day the band does not cover is not an
// overlap, because the start window projects no bleeding on the day.
//
// The fixture is the one above plus a cycle-length spread, which is what turns
// the start window on: three completed cycles and StdDev 2.4 give a span of two
// days either side of the projected start, so the window is 03-20..03-24 while
// the chained cycle's band and fertile window both reach 03-23.
func TestBuildCalendarDayStatesMarksTheStartWindowInsideTheFertileWindow(t *testing.T) {
	monthStart := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.March, 6, 0, 0, 0, 0, time.UTC)

	stats := CycleStats{
		CompletedCycleCount:  3,
		MedianCycleLength:    21,
		AverageCycleLength:   21,
		AveragePeriodLength:  10,
		CycleLengthStdDev:    2.4,
		LastPeriodStart:      time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC),
		NextPeriodStart:      time.Date(2026, time.March, 22, 0, 0, 0, 0, time.UTC),
		OvulationDate:        time.Date(2026, time.March, 6, 0, 0, 0, 0, time.UTC),
		FertilityWindowStart: time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC),
		FertilityWindowEnd:   time.Date(2026, time.March, 6, 0, 0, 0, 0, time.UTC),
	}

	days := BuildCalendarDayStates(nil, monthStart, nil, stats, now, time.UTC)

	for _, dateString := range []string{"2026-03-23", "2026-03-24"} {
		day := findCalendarDayStateByDateString(t, days, dateString)
		if !day.IsPredictedStartWindow {
			t.Fatalf("fixture: %s must be a predicted start-window day", dateString)
		}
		if !day.IsPredicted || (!day.IsFertilityEdge && !day.IsFertilityPeak) {
			t.Fatalf("fixture: %s must be a projected bleeding day inside the fertile window", dateString)
		}
		if !day.IsPredictedFertileOverlap {
			t.Errorf("%s: the start window ranking above the band does not stop the day being an overlap", dateString)
		}
	}

	// The control on the same rung: a start-window day with no window over it
	// keeps the plain start-window state, so the new rung cannot swallow the
	// range whole.
	startWindowOnly := findCalendarDayStateByDateString(t, days, "2026-03-21")
	if !startWindowOnly.IsPredictedStartWindow {
		t.Fatalf("fixture: 2026-03-21 must be a predicted start-window day")
	}
	if startWindowOnly.IsFertilityEdge || startWindowOnly.IsFertilityPeak || startWindowOnly.IsPredictedFertileOverlap {
		t.Errorf("2026-03-21: a start-window day outside every fertile window is not an overlap")
	}
}

// TestAppendCurrentBaselinePeriodDrawsNothingWhenTheOvulationIsTheCycleStart
// covers the band's own floor. The clamp shortens the projected period so it
// stops before the published ovulation day; when that day IS the cycle start
// there is no period left to shade, and a zero-length band must be no band
// rather than a call into appendPredictedPeriod with a length of zero.
func TestAppendCurrentBaselinePeriodDrawsNothingWhenTheOvulationIsTheCycleStart(t *testing.T) {
	cycleStart := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	stats := CycleStats{LastPeriodStart: cycleStart, AveragePeriodLength: 5}

	empty := map[string]bool{}
	appendCurrentBaselinePeriod(empty, stats, cycleStart, time.UTC)
	if len(empty) != 0 {
		t.Errorf("expected no period band when the ovulation lands on the cycle start, got %v", empty)
	}

	// Control: a day inside the projected period shortens the band instead of
	// removing it, so the emptiness above is the floor and not the clamp
	// swallowing every case.
	shortened := map[string]bool{}
	appendCurrentBaselinePeriod(shortened, stats, cycleStart.AddDate(0, 0, 3), time.UTC)
	if len(shortened) != 3 {
		t.Errorf("expected a three-day band up to the ovulation day, got %v", shortened)
	}
}
