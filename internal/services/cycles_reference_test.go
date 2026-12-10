package services

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// Reference vectors for the cycle-prediction math. Every case here is also a row
// in docs/cycle-prediction.md — the worked examples and the code are asserted to
// agree, so the public documentation cannot silently drift from the behavior.
//
// These deterministic example-based tests complement the property tests
// (cycles_property_test.go, invariants) and the fuzz tests (policy_fuzz_test.go,
// robustness). Together: transparent and verifiable.
//
// The per-vector prediction cases (TestCyclePrediction_GoldenVectors) are driven
// by a shared golden-vector fixture,
// testdata/cycle-prediction-golden-vectors.json, that is kept byte-identical
// with ovumcy-app's src/services/__fixtures__/cycle-prediction-golden-vectors.json
// (ovumcy-app PR #75). The Go (cycles.go) and TypeScript
// (cycle-prediction-policy.ts) prediction implementations are hand-parallel
// ports; consuming one shared file makes any divergence between them fail CI on
// both sides instead of silently drifting. If the prediction math changes,
// update the fixture, docs/cycle-prediction.md, and BOTH reference tests
// (this file and ovumcy-app's cycle-prediction-reference.test.ts) in the same
// change.

// goldenVectorsFile is the shared golden-vector fixture, vendored byte-identical
// from ovumcy-app (see the package comment above).
const goldenVectorsFile = "cycle-prediction-golden-vectors.json"

// goldenVectorFixture is the parsed shape of the shared fixture. Field names
// mirror the JSON (which uses the TypeScript port's vocabulary); the mapping
// onto the Go CycleWindowPrediction struct happens in the test body. Nullable
// dates are pointers so a JSON null (the non-calculable case) decodes to nil
// rather than the zero date, and can be asserted as "absent".
type goldenVectorFixture struct {
	SchemaVersion int            `json:"schemaVersion"`
	Vectors       []goldenVector `json:"vectors"`
}

type goldenVector struct {
	Name  string `json:"name"`
	Input struct {
		CycleStartDate string `json:"cycleStartDate"`
		CycleLength    int    `json:"cycleLength"`
		LutealPhase    int    `json:"lutealPhase"`
	} `json:"input"`
	Expected struct {
		Calculable      bool    `json:"calculable"`
		FertilityStart  *string `json:"fertilityStart"`
		FertilityEnd    *string `json:"fertilityEnd"`
		OvulationDate   *string `json:"ovulationDate"`
		IsExact         bool    `json:"isExact"`
		NextPeriodStart string  `json:"nextPeriodStart"`
	} `json:"expected"`
}

// loadGoldenVectors reads and parses the shared fixture, failing the test on any
// read or decode error.
func loadGoldenVectors(t *testing.T) goldenVectorFixture {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", goldenVectorsFile))
	if err != nil {
		t.Fatalf("read golden vectors: %v", err)
	}
	var fixture goldenVectorFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parse golden vectors: %v", err)
	}
	if len(fixture.Vectors) == 0 {
		t.Fatal("golden vectors fixture has no vectors")
	}
	return fixture
}

// goldenDate parses a fixture "YYYY-MM-DD" calendar date into a UTC-midnight
// time.Time, matching the UTC-anchored dateOnly arithmetic in cycles.go.
func goldenDate(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.ParseInLocation("2006-01-02", s, time.UTC)
	if err != nil {
		t.Fatalf("parse golden date %q: %v", s, err)
	}
	return d
}

func TestResolveLutealPhase_ReferenceVectors(t *testing.T) {
	cases := []struct {
		name  string
		input int
		want  int
	}{
		{"zero defaults to 14", 0, 14},
		{"negative defaults to 14", -5, 14},
		{"below minimum clamps to 10", 5, 10},
		{"just below minimum clamps to 10", 9, 10},
		{"at minimum is unchanged", 10, 10},
		{"default value is unchanged", 14, 14},
		{"above minimum is unchanged", 20, 20},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveLutealPhase(tc.input); got != tc.want {
				t.Fatalf("ResolveLutealPhase(%d) = %d, want %d", tc.input, got, tc.want)
			}
		})
	}
}

func TestCalcOvulationDay_ReferenceVectors(t *testing.T) {
	// The second return is ovulationExact: false when the luteal phase had to be
	// clamped to the cycle reserve (or when the cycle is too short to predict).
	cases := []struct {
		name      string
		cycleLen  int
		luteal    int
		wantDay   int
		wantExact bool
	}{
		{"standard 28-day cycle", 28, 14, 14, true},
		{"30-day cycle, default luteal", 30, 0, 16, true},
		{"short 21-day cycle", 21, 14, 7, true},
		{"15-day cycle clamps luteal (non-exact)", 15, 14, 5, false},
		{"cycle too short for a prediction", 14, 14, 0, false},
		{"long luteal clamped to reserve (non-exact)", 28, 25, 5, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotDay, gotExact := CalcOvulationDay(tc.cycleLen, tc.luteal)
			if gotDay != tc.wantDay || gotExact != tc.wantExact {
				t.Fatalf("CalcOvulationDay(%d,%d) = (%d,%t), want (%d,%t)",
					tc.cycleLen, tc.luteal, gotDay, gotExact, tc.wantDay, tc.wantExact)
			}
		})
	}
}

// TestLutealPhaseRoundTrip_ReferenceVectors pins the inverse direction of the
// same arithmetic: given the cycle day an ovulation was OBSERVED on,
// calcLutealPhase must return the parameter CalcOvulationDay maps back to that
// very day. Every row is also a row of the "Step 2a" table in
// docs/cycle-prediction.md.
//
// This crossing is the whole point. Each direction is self-consistent on its
// own, so only a test that runs one into the other can catch them disagreeing
// about whether the ovulation day itself belongs to the luteal phase — the
// disagreement that put every personalized prediction one day early.
func TestLutealPhaseRoundTrip_ReferenceVectors(t *testing.T) {
	// wantDay is the cycle day the round trip lands on and wantExact says whether
	// it got there without Step 2's reserve clamp. They are separate fields
	// because the last row is the exception the invariant carries: an observation
	// can imply a luteal phase the cycle cannot hold, and there the clamp is the
	// designed answer rather than a broken round trip.
	cases := []struct {
		name              string
		cycleLen          int
		observedOvulation int
		wantLuteal        int
		wantDay           int
		wantExact         bool
	}{
		{name: "28-day cycle, ovulation on day 14 is the 14-day model default", cycleLen: 28, observedOvulation: 14, wantLuteal: 14, wantDay: 14, wantExact: true},
		{name: "28-day cycle, ovulation on day 15", cycleLen: 28, observedOvulation: 15, wantLuteal: 13, wantDay: 15, wantExact: true},
		{name: "short 21-day cycle, ovulation on day 8", cycleLen: 21, observedOvulation: 8, wantLuteal: 13, wantDay: 8, wantExact: true},
		{name: "long 35-day cycle, ovulation on day 21", cycleLen: 35, observedOvulation: 21, wantLuteal: 14, wantDay: 21, wantExact: true},
		{name: "long 40-day cycle, ovulation on day 26", cycleLen: 40, observedOvulation: 26, wantLuteal: 14, wantDay: 26, wantExact: true},
		{name: "30-day cycle, ovulation on day 20 lands on the 10-day floor", cycleLen: 30, observedOvulation: 20, wantLuteal: 10, wantDay: 20, wantExact: true},
		// The exception the invariant carries. An ovulation observed on day 4 of a
		// 15-day cycle implies an 11-day luteal phase: physiologically ordinary,
		// admitted by the plausibility window, and still more than the cycle can
		// hold, since the reserve caps the parameter at cycleLength-5 = 10. The
		// round trip does NOT return day 4 here, and must not pretend to.
		{name: "15-day cycle, an observation the cycle cannot hold", cycleLen: 15, observedOvulation: 4, wantLuteal: 11, wantDay: 5, wantExact: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotLuteal := calcLutealPhase(tc.cycleLen, tc.observedOvulation)
			if gotLuteal != tc.wantLuteal {
				t.Fatalf("calcLutealPhase(%d,%d) = %d, want %d",
					tc.cycleLen, tc.observedOvulation, gotLuteal, tc.wantLuteal)
			}
			gotDay, gotExact := CalcOvulationDay(tc.cycleLen, gotLuteal)
			if gotExact != tc.wantExact {
				t.Errorf("CalcOvulationDay(%d,%d) exact = %t, want %t",
					tc.cycleLen, gotLuteal, gotExact, tc.wantExact)
			}
			if gotDay != tc.wantDay {
				t.Fatalf("round trip: ovulation observed on cycle day %d inferred luteal %d, which predicts cycle day %d, want %d",
					tc.observedOvulation, gotLuteal, gotDay, tc.wantDay)
			}
			if tc.wantExact && gotDay != tc.observedOvulation {
				t.Fatalf("round trip broken: an exact fit must land back on the observed cycle day %d, got %d",
					tc.observedOvulation, gotDay)
			}
		})
	}
}

// TestCyclePrediction_GoldenVectors asserts every vector in the shared fixture
// against PredictCycleWindow (and the next-period formula), so the Go source of
// truth and ovumcy-app's TypeScript port cannot drift apart without failing CI
// on both sides. The fixture uses the TypeScript port's field vocabulary
// (calculable / fertilityStart / fertilityEnd / ovulationDate / isExact /
// nextPeriodStart); the mapping onto CycleWindowPrediction is spelled out below.
func TestCyclePrediction_GoldenVectors(t *testing.T) {
	fixture := loadGoldenVectors(t)

	for _, vector := range fixture.Vectors {
		t.Run(vector.Name, func(t *testing.T) {
			periodStart := goldenDate(t, vector.Input.CycleStartDate)
			window := PredictCycleWindow(periodStart, vector.Input.CycleLength, vector.Input.LutealPhase)

			if window.Calculable != vector.Expected.Calculable {
				t.Fatalf("calculable = %t, want %t", window.Calculable, vector.Expected.Calculable)
			}

			if vector.Expected.Calculable {
				// fertilityStart -> FertilityWindowStart
				wantFertFrom := goldenDate(t, *vector.Expected.FertilityStart)
				if !window.FertilityWindowStart.Equal(wantFertFrom) {
					t.Errorf("fertility start = %s, want %s",
						window.FertilityWindowStart.Format("2006-01-02"), wantFertFrom.Format("2006-01-02"))
				}
				// fertilityEnd -> FertilityWindowEnd
				wantFertTo := goldenDate(t, *vector.Expected.FertilityEnd)
				if !window.FertilityWindowEnd.Equal(wantFertTo) {
					t.Errorf("fertility end = %s, want %s",
						window.FertilityWindowEnd.Format("2006-01-02"), wantFertTo.Format("2006-01-02"))
				}
				// ovulationDate -> OvulationDate
				wantOvul := goldenDate(t, *vector.Expected.OvulationDate)
				if !window.OvulationDate.Equal(wantOvul) {
					t.Errorf("ovulation = %s, want %s",
						window.OvulationDate.Format("2006-01-02"), wantOvul.Format("2006-01-02"))
				}
				// isExact -> OvulationExact
				if window.OvulationExact != vector.Expected.IsExact {
					t.Errorf("exact = %t, want %t", window.OvulationExact, vector.Expected.IsExact)
				}
			} else {
				// A non-calculable prediction returns the zero struct: the
				// fixture pins these to null, so assert the dates are absent
				// rather than skipping the negative case.
				if vector.Expected.OvulationDate != nil || vector.Expected.FertilityStart != nil || vector.Expected.FertilityEnd != nil {
					t.Fatalf("fixture bug: non-calculable vector %q must have null date fields", vector.Name)
				}
				if !window.OvulationDate.IsZero() || !window.FertilityWindowStart.IsZero() || !window.FertilityWindowEnd.IsZero() {
					t.Errorf("non-calculable window should have zero dates, got ovul=%v fertFrom=%v fertTo=%v",
						window.OvulationDate, window.FertilityWindowStart, window.FertilityWindowEnd)
				}
			}

			// nextPeriodStart = cycleStartDate + cycleLength days. This is not
			// part of PredictCycleWindow's output, so assert it against the same
			// UTC-anchored formula the production pipeline uses
			// (applyPredictedCycleStats / PredictCycleWindow, via dateOnly +
			// AddDate). This mirrors ovumcy-app's cycle-prediction-reference.test.ts,
			// which recomputes cycleStartDate + cycleLength the same way to lock
			// the doc's "next period" column to the code on both sides.
			wantNext := goldenDate(t, vector.Expected.NextPeriodStart)
			if gotNext := dateOnly(periodStart.AddDate(0, 0, vector.Input.CycleLength)); !gotNext.Equal(wantNext) {
				t.Errorf("next period = %s, want %s", gotNext.Format("2006-01-02"), wantNext.Format("2006-01-02"))
			}
		})
	}
}

// TestEffectiveLutealPhase_ReferenceVectors pins the three-tier precedence
// the projection resolves the luteal phase with, exactly as documented in
// Step 1 of docs/cycle-prediction.md. Each case builds a minimal fixture
// that triggers one tier and asserts the resulting EffectiveLutealPhase.
//
// These are reference vectors because they mirror the prose: a test that
// passes but whose fixture does not match the documented conditions would
// not be a reference test — the fixture IS the documentation here.
func TestEffectiveLutealPhase_ReferenceVectors(t *testing.T) {
	// A helper that builds a user with exactly three completed BBT-confirmed
	// cycles whose measured lengths are 13, 13, 10 -> median 13.
	buildMeasuredFixture := func(t *testing.T) (*models.User, []models.DailyLog, time.Time) {
		t.Helper()
		origin := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
		logs := lutealRoundTripLogs(t, origin, 28, []int{15, 15, 18}, lutealSignalBBT)
		now := origin.AddDate(0, 0, 3*28+5).Add(9 * time.Hour)
		user := &models.User{
			ID:           1,
			Role:         models.RoleOwner,
			CycleLength:  28,
			PeriodLength: 5,
			LutealPhase:  14,
			TrackBBT:     true,
		}
		return user, logs, now
	}

	// 1. MEASURED tier: three completed cycles with confirmed BBT ovulations.
	// The measured median (13) wins over the inference average (12) and the
	// model default (14).
	t.Run("MEASURED: three BBT-confirmed cycles take precedence", func(t *testing.T) {
		user, logs, now := buildMeasuredFixture(t)
		stats := BuildCycleStats(logs, now)
		effective := resolveEffectiveLutealPhase(user, logs, stats, now, time.UTC)

		if effective.Days != 13 {
			t.Errorf("MEASURED: Days = %d, want 13 (lower-middle median of 13,13,10)", effective.Days)
		}
		if effective.Source != LutealPhaseSourceMeasured {
			t.Errorf("MEASURED: Source = %q, want %q", effective.Source, LutealPhaseSourceMeasured)
		}
		if effective.MeasuredCycles != 3 {
			t.Errorf("MEASURED: MeasuredCycles = %d, want 3", effective.MeasuredCycles)
		}
	})

	// 2. INFERRED tier: two completed BBT-confirmed cycles (< 3 measured) so
	// the measurement declines; the inference refines 13 from the two 13s.
	t.Run("INFERRED: two BBT-confirmed cycles fall back to signal inference", func(t *testing.T) {
		origin := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
		logs := lutealRoundTripLogs(t, origin, 28, []int{15, 15}, lutealSignalBBT)
		now := origin.AddDate(0, 0, 2*28+5).Add(9 * time.Hour)
		user := &models.User{
			ID:           1,
			Role:         models.RoleOwner,
			CycleLength:  28,
			PeriodLength: 5,
			LutealPhase:  14,
			TrackBBT:     true,
		}
		stats := BuildCycleStats(logs, now)
		effective := resolveEffectiveLutealPhase(user, logs, stats, now, time.UTC)

		if effective.Days != 13 {
			t.Errorf("INFERRED: Days = %d, want 13 (inference average of 13,13)", effective.Days)
		}
		if effective.Source != LutealPhaseSourceInferred {
			t.Errorf("INFERRED: Source = %q, want %q", effective.Source, LutealPhaseSourceInferred)
		}
		if effective.MeasuredCycles != 0 {
			t.Errorf("INFERRED: MeasuredCycles = %d, want 0", effective.MeasuredCycles)
		}
	})

	// 3. DEFAULT tier: no signals at all -> the model constant.
	t.Run("DEFAULT: no signals fall back to the 14-day model constant", func(t *testing.T) {
		origin := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
		logs := []models.DailyLog{
			{Date: origin, IsPeriod: true, CycleStart: true, Flow: models.FlowMedium},
		}
		now := origin.AddDate(0, 0, 10).Add(9 * time.Hour)
		user := &models.User{
			ID:          1,
			Role:        models.RoleOwner,
			CycleLength: 28,
			LutealPhase: 0,
		}
		stats := BuildCycleStats(logs, now)
		effective := resolveEffectiveLutealPhase(user, logs, stats, now, time.UTC)

		if effective.Days != defaultLutealPhaseDays {
			t.Errorf("DEFAULT: Days = %d, want %d", effective.Days, defaultLutealPhaseDays)
		}
		if effective.Source != LutealPhaseSourceDefault {
			t.Errorf("DEFAULT: Source = %q, want %q", effective.Source, LutealPhaseSourceDefault)
		}
	})

	// 4. CLAMP: a measured length below the floor is clamped up to 10,
	// while the inference would have discarded it and the default is 14.
	t.Run("CLAMP: measured 8 is clamped to 10, wins over default 14", func(t *testing.T) {
		origin := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
		logs := lutealRoundTripLogs(t, origin, 28, []int{20, 20, 20}, lutealSignalBBT)
		now := origin.AddDate(0, 0, 3*28+5).Add(9 * time.Hour)
		user := &models.User{
			ID:           1,
			Role:         models.RoleOwner,
			CycleLength:  28,
			PeriodLength: 5,
			LutealPhase:  14,
			TrackBBT:     true,
		}
		stats := BuildCycleStats(logs, now)
		effective := resolveEffectiveLutealPhase(user, logs, stats, now, time.UTC)

		if effective.Days != minLutealPhaseDays {
			t.Errorf("CLAMP: Days = %d, want %d (measured 8 clamped to floor)", effective.Days, minLutealPhaseDays)
		}
		if effective.Source != LutealPhaseSourceMeasured {
			t.Errorf("CLAMP: Source = %q, want %q", effective.Source, LutealPhaseSourceMeasured)
		}
	})
}
