package services

import (
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// The measured luteal phase: the owner's own completed cycles measured the
// length, and the projection now consumes that number.
//
// The derivation this file pins is the one the stats page's luteal-length
// statement already reports (buildLutealLengthStatement over CycleHistoryEntry):
// the median of the lengths the owner's completed cycles ran, for at least
// minimumPhaseInsightCycles cycles. The prediction takes it over the older
// signal-based inference (InferUserLutealPhase), because the two disagree —
// one is a median over the cycles the temperatures dated, the other an average
// over a sample set that also admits cervical-mucus estimates — and the owner
// can only be shown one luteal phase.

// measuredLutealFixture builds an owner whose logs carry a thermal shift in
// every cycle but the last, so each completed cycle measures a luteal length.
// The user's TrackBBT flag is set: the measurement counts a cycle only when the
// owner's recorded temperatures dated its ovulation, which is the same gate the
// shipped statement applies.
func measuredLutealFixture(t *testing.T, cycleLength int, ovulationCycleDays []int) (*models.User, []models.DailyLog, time.Time) {
	t.Helper()

	origin := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	logs := lutealRoundTripLogs(t, origin, cycleLength, ovulationCycleDays, lutealSignalBBT)
	now := origin.AddDate(0, 0, len(ovulationCycleDays)*cycleLength+5).Add(9 * time.Hour)
	user := &models.User{
		ID:           1,
		Role:         models.RoleOwner,
		CycleLength:  cycleLength,
		PeriodLength: 5,
		LutealPhase:  14,
		TrackBBT:     true,
	}
	return user, logs, now
}

// TestEffectiveLutealPhaseUsesTheOwnersMeasuredLength pins the precedence
// this slice exists for: where the owner's own completed cycles measured a
// phase, the projection consumes that measurement — not the average the
// signal-based inference computes over a partly different sample set.
//
// The fixture is built so the two disagree. Three completed cycles ovulated on
// cycle days 15, 15 and 18 of a 28-day cycle, so the measured lengths are 13,
// 13 and 10 days: the median is 13, the average 12. The median is also the
// better answer here — it names the day two of the three observed cycles
// ovulated on, where the average names a day none of them did.
func TestEffectiveLutealPhaseUsesTheOwnersMeasuredLength(t *testing.T) {
	t.Parallel()

	user, logs, now := measuredLutealFixture(t, 28, []int{15, 15, 18})

	inferred, refined := InferUserLutealPhase(logs, time.UTC)
	if !refined {
		t.Fatal("fixture: InferUserLutealPhase declined to refine")
	}
	if inferred != 12 {
		t.Fatalf("fixture: the signal inference = %d, want 12 (the average of 13, 13 and 10)", inferred)
	}

	stats := ApplyUserCycleBaseline(user, logs, BuildCycleStats(logs, now), now, time.UTC)

	if stats.LutealPhase != 13 {
		t.Errorf("stats.LutealPhase = %d, want 13 (the median of the owner's own measured lengths)", stats.LutealPhase)
	}
	if stats.LutealPhaseSource != LutealPhaseSourceMeasured {
		t.Errorf("stats.LutealPhaseSource = %q, want %q", stats.LutealPhaseSource, LutealPhaseSourceMeasured)
	}
	if stats.LutealPhaseMeasuredCycles != 3 {
		t.Errorf("stats.LutealPhaseMeasuredCycles = %d, want 3", stats.LutealPhaseMeasuredCycles)
	}
	if !stats.LutealPhasePersonalised {
		t.Error("stats.LutealPhasePersonalised = false, want true: the value came from the owner's own cycles")
	}

	// The prediction itself moved with it. The running cycle starts on
	// 2026-03-26, so cycle day 15 is 2026-04-09 — and the fertile window
	// brackets it.
	wantOvulation := time.Date(2026, time.April, 9, 0, 0, 0, 0, time.UTC)
	if !stats.OvulationDate.Equal(wantOvulation) {
		t.Errorf("stats.OvulationDate = %s, want %s", stats.OvulationDate.Format("2006-01-02"), wantOvulation.Format("2006-01-02"))
	}
	if !stats.FertilityWindowEnd.Equal(wantOvulation) {
		t.Errorf("stats.FertilityWindowEnd = %s, want %s", stats.FertilityWindowEnd.Format("2006-01-02"), wantOvulation.Format("2006-01-02"))
	}
	wantFertilityStart := time.Date(2026, time.April, 4, 0, 0, 0, 0, time.UTC)
	if !stats.FertilityWindowStart.Equal(wantFertilityStart) {
		t.Errorf("stats.FertilityWindowStart = %s, want %s", stats.FertilityWindowStart.Format("2006-01-02"), wantFertilityStart.Format("2006-01-02"))
	}
	if !stats.OvulationExact {
		t.Error("stats.OvulationExact = false; a measured 13-day luteal phase fits a 28-day cycle without a clamp")
	}
}

// TestEffectiveLutealPhaseFallsBackToTheSignalInference pins the guard the
// measurement shares with the shipped statement: below three measured cycles
// the owner has not measured a phase, and the older inference answers instead.
// Two completed cycles are exactly that case — and the inference's own gate
// (two surviving samples) is met, so the value is still the owner's own.
func TestEffectiveLutealPhaseFallsBackToTheSignalInference(t *testing.T) {
	t.Parallel()

	user, logs, now := measuredLutealFixture(t, 28, []int{15, 15})

	stats := ApplyUserCycleBaseline(user, logs, BuildCycleStats(logs, now), now, time.UTC)

	if stats.LutealPhase != 13 {
		t.Errorf("stats.LutealPhase = %d, want 13 (the signal inference over two measured cycles)", stats.LutealPhase)
	}
	if stats.LutealPhaseSource != LutealPhaseSourceInferred {
		t.Errorf("stats.LutealPhaseSource = %q, want %q", stats.LutealPhaseSource, LutealPhaseSourceInferred)
	}
	if stats.LutealPhaseMeasuredCycles != 0 {
		t.Errorf("stats.LutealPhaseMeasuredCycles = %d, want 0: the measurement did not stand", stats.LutealPhaseMeasuredCycles)
	}
	if !stats.LutealPhasePersonalised {
		t.Error("stats.LutealPhasePersonalised = false, want true: the inference refined a value from the owner's own logs")
	}
}

// TestEffectiveLutealPhaseFallsBackToTheModelDefault pins the last tier: an
// owner whose logs carry no signal at all keeps the 14-day model constant,
// and the source says so — the constant is the model's, never a value
// observed from this owner.
func TestEffectiveLutealPhaseFallsBackToTheModelDefault(t *testing.T) {
	t.Parallel()

	origin := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	logs := []models.DailyLog{
		{Date: origin, IsPeriod: true, CycleStart: true, Flow: models.FlowMedium},
	}
	now := origin.AddDate(0, 0, 10).Add(9 * time.Hour)
	user := &models.User{
		ID:          1,
		Role:        models.RoleOwner,
		CycleLength: 28,
		LutealPhase: 14,
	}

	stats := ApplyUserCycleBaseline(user, logs, BuildCycleStats(logs, now), now, time.UTC)

	if stats.LutealPhase != defaultLutealPhaseDays {
		t.Errorf("stats.LutealPhase = %d, want %d (the model default)", stats.LutealPhase, defaultLutealPhaseDays)
	}
	if stats.LutealPhaseSource != LutealPhaseSourceDefault {
		t.Errorf("stats.LutealPhaseSource = %q, want %q", stats.LutealPhaseSource, LutealPhaseSourceDefault)
	}
	if stats.LutealPhasePersonalised {
		t.Error("stats.LutealPhasePersonalised = true, want false: the model constant is not the owner's own value")
	}
}

// TestEffectiveLutealPhaseClampsAMeasuredLengthToTheModelFloor pins the
// documented clamp: a measured length below the 10-day floor is raised to it,
// because that floor is where the model supports an ovulation day. The signal
// inference would have DISCARDED such a sample outright (it filters the
// plausible window before averaging), so without the measurement the owner
// would fall back to the 14-day constant; with it, the clamped floor stands.
func TestEffectiveLutealPhaseClampsAMeasuredLengthToTheModelFloor(t *testing.T) {
	t.Parallel()

	// Ovulation on cycle day 20 of a 28-day cycle measures an 8-day luteal
	// phase — below the floor.
	user, logs, now := measuredLutealFixture(t, 28, []int{20, 20, 20})

	inferred, refined := InferUserLutealPhase(logs, time.UTC)
	if refined {
		t.Fatalf("fixture: the signal inference refined %d; the fixture needs the sample discarded as implausible", inferred)
	}

	stats := ApplyUserCycleBaseline(user, logs, BuildCycleStats(logs, now), now, time.UTC)

	if stats.LutealPhase != minLutealPhaseDays {
		t.Errorf("stats.LutealPhase = %d, want %d (the measured 8-day length clamped up to the floor)", stats.LutealPhase, minLutealPhaseDays)
	}
	if stats.LutealPhaseSource != LutealPhaseSourceMeasured {
		t.Errorf("stats.LutealPhaseSource = %q, want %q", stats.LutealPhaseSource, LutealPhaseSourceMeasured)
	}
}

// TestMeasuredLutealPhaseMatchesTheShippedLutealLengthStatement is the
// barrier between the two surfaces that must not drift apart: the statement
// on the stats page and the projection both read the same rows and the same
// measurement, so the number the owner reads and the number the prediction
// consumes are one number.
//
// It fails if either side moves alone — a different median rule, a different
// set of cycles, a different measurement of a cycle's length.
func TestMeasuredLutealPhaseMatchesTheShippedLutealLengthStatement(t *testing.T) {
	t.Parallel()

	user, logs, now := measuredLutealFixture(t, 28, []int{15, 15, 18})
	stats := BuildCycleStats(logs, now)

	rows := buildCycleHistoryFromLogs(user, logs, stats, now, time.UTC)
	statement, ok := buildLutealLengthStatement(rows, TrackingVisibilityForUser(user))
	if !ok {
		t.Fatal("fixture: the shipped luteal-length statement declined to render")
	}
	if statement.Median != 13 {
		t.Fatalf("fixture: the shipped statement's median = %d, want 13", statement.Median)
	}

	effective := resolveEffectiveLutealPhase(user, logs, stats, now, time.UTC)
	if effective.Source != LutealPhaseSourceMeasured {
		t.Fatalf("effective source = %q, want %q", effective.Source, LutealPhaseSourceMeasured)
	}
	if effective.Days != ResolveLutealPhase(statement.Median) {
		t.Errorf("the projection's luteal phase = %d, want %d (the shipped statement's median, clamped by the model's own rule)",
			effective.Days, ResolveLutealPhase(statement.Median))
	}
	if effective.MeasuredCycles != statement.Total {
		t.Errorf("the projection counts %d measured cycles, the shipped statement counts %d: they read one set of cycles",
			effective.MeasuredCycles, statement.Total)
	}
}

// TestLowerMiddleMedian pins the median rule the statement and the
// projection share: for an even sample it names a value the sample actually
// carries, not the half-day between two — and never the rounded midpoint
// medianInt computes, which would name a day no cycle ran.
func TestLowerMiddleMedian(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		values []int
		want   int
	}{
		{name: "empty sample has no median", values: nil, want: 0},
		{name: "single value", values: []int{13}, want: 13},
		{name: "odd sample takes the middle", values: []int{13, 13, 10}, want: 13},
		{name: "even sample takes the lower middle", values: []int{13, 13, 10, 10}, want: 10},
		{name: "unsorted input is sorted first", values: []int{10, 13, 13}, want: 13},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			if got := lowerMiddleMedian(testCase.values); got != testCase.want {
				t.Errorf("lowerMiddleMedian(%v) = %d, want %d", testCase.values, got, testCase.want)
			}
		})
	}
}

// TestEffectiveLutealPhaseFallsBackToUTCWithoutALocation pins the nil-location
// guard: a caller that passes no location gets the same resolution as one
// that names UTC explicitly, rather than a nil dereference.
func TestEffectiveLutealPhaseFallsBackToUTCWithoutALocation(t *testing.T) {
	t.Parallel()

	user, logs, now := measuredLutealFixture(t, 28, []int{15, 15, 18})
	stats := BuildCycleStats(logs, now)

	withoutLocation := resolveEffectiveLutealPhase(user, logs, stats, now, nil)
	withUTC := resolveEffectiveLutealPhase(user, logs, stats, now, time.UTC)
	if withoutLocation != withUTC {
		t.Fatalf("resolution without a location = %+v, want the UTC resolution %+v", withoutLocation, withUTC)
	}
	if withoutLocation.Source != LutealPhaseSourceMeasured {
		t.Fatalf("effective source = %q, want %q", withoutLocation.Source, LutealPhaseSourceMeasured)
	}
}
