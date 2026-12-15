package services

import (
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// The sparkline's service half answers three questions: which completed
// cycles the lines cover, how long each was, and which of them carry an
// OBSERVED luteal length. The geometry that turns those into SVG coordinates
// is the browser's (web/src/js/stats-sparkline.js, unit-tested there); what
// is pinned here is the data contract that script reads, and the two
// decisions a wrong answer to would put a false line on the page.
//
//   * the luteal length comes from the ovulation day the owner's own logs
//     locate, never from the account's luteal setting — a projected one would
//     be the setting echoed back, a flat line of nothing the owner logged.
//   * fewer than two completed cycles draws nothing and says so, rather than
//     a single dot that reads as a trend.

// statsSparklineOwner is the account every sparkline case runs for.
func statsSparklineOwner() *models.User {
	return &models.User{Role: models.RoleOwner, CycleLength: 28, LutealPhase: 14}
}

// statsSparklineSpans builds the completed-cycle spans for a history of
// period starts, so each case states its cycle lengths as start dates.
func statsSparklineSpans(t *testing.T, starts ...string) []completedCycleSpan {
	t.Helper()
	logs := []models.DailyLog{}
	for _, start := range starts {
		logs = append(logs, statscycleribbonCycle(t, start, 4)...)
	}
	return buildCompletedCycleSpans(logs, time.UTC)
}

func TestBuildStatsSparklineIsEmptyForNoOwner(t *testing.T) {
	t.Parallel()

	spans := statsSparklineSpans(t, "2026-01-01", "2026-01-29", "2026-02-26")

	if got := BuildStatsSparkline(nil, nil, spans, "en"); got.Visible || len(got.Points) != 0 || got.PointCount != 0 {
		t.Fatalf("a nil user gets no sparkline, got %+v", got)
	}
	// Roles normalise to "owner" and nothing else is one, so an arbitrary
	// non-owner role stands for every reader the page may be shown to.
	viewer := &models.User{Role: "member"}
	if got := BuildStatsSparkline(viewer, nil, spans, "en"); got.Visible || len(got.Points) != 0 {
		t.Fatalf("a non-owner gets no sparkline: the luteal line is a reading of the owner's own body, got %+v", got)
	}
}

func TestBuildStatsSparklineWaitsForTwoCompletedCycles(t *testing.T) {
	t.Parallel()

	for name, spans := range map[string][]completedCycleSpan{
		"no cycles":  nil,
		"one cycle":  statsSparklineSpans(t, "2026-01-01", "2026-01-29"),
		"two starts": statsSparklineSpans(t, "2026-01-01"),
	} {
		got := BuildStatsSparkline(statsSparklineOwner(), nil, spans, "en")
		if got.Visible {
			t.Errorf("%s: expected the minimum-cycles state, got a visible sparkline", name)
		}
		if len(spans) < 2 && got.PointCount != len(spans) {
			t.Errorf("%s: expected PointCount to report the %d cycle(s) there are, got %d", name, len(spans), got.PointCount)
		}
		if got.HasLuteal || len(got.Points) != 0 {
			t.Errorf("%s: nothing is drawn below the minimum, got %+v", name, got)
		}
	}
}

func TestBuildStatsSparklineReportsTheCompletedCycleLengths(t *testing.T) {
	t.Parallel()

	// 30, 26, 33 and 28 days: the stack's own history, read oldest first.
	spans := statsSparklineSpans(t, "2026-01-01", "2026-01-31", "2026-02-26", "2026-03-31", "2026-04-28")
	got := BuildStatsSparkline(statsSparklineOwner(), nil, spans, "en")

	if !got.Visible {
		t.Fatal("expected a visible sparkline for four completed cycles")
	}
	wantLengths := []int{30, 26, 33, 28}
	if got.PointCount != len(wantLengths) || len(got.Points) != len(wantLengths) {
		t.Fatalf("expected %d points, got PointCount %d and %d points", len(wantLengths), got.PointCount, len(got.Points))
	}
	for index, want := range wantLengths {
		if got.Points[index].CycleLength != want {
			t.Errorf("point %d: expected cycle length %d, got %d", index, want, got.Points[index].CycleLength)
		}
		if got.Points[index].HasLuteal || got.Points[index].LutealLength != 0 {
			t.Errorf("point %d: no ovulation was observed, so no luteal length may be reported, got %+v", index, got.Points[index])
		}
		if got.Points[index].StartLabel == "" {
			t.Errorf("point %d: expected a localized start label for the x axis", index)
		}
	}
	if got.HasLuteal {
		t.Fatal("no cycle carries an observed luteal length, so HasLuteal must be false")
	}
	if got.CycleMin != 26 || got.CycleMax != 33 || got.CycleAverage != 29 {
		t.Fatalf("expected cycle min 26 / max 33 / average 29 (117 days over 4 cycles), got %d / %d / %d", got.CycleMin, got.CycleMax, got.CycleAverage)
	}
	if got.LutealMin != 0 || got.LutealMax != 0 || got.LutealAverage != 0 {
		t.Fatalf("the luteal summary stays at zero when no luteal length exists, got %d / %d / %d", got.LutealMin, got.LutealMax, got.LutealAverage)
	}
}

func TestBuildStatsSparklineKeepsTheLastTwelveCycles(t *testing.T) {
	t.Parallel()

	// Thirteen 28-day cycles: the first is the one that falls off the axis.
	starts := make([]string, 0, 14)
	day := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	for range 14 {
		starts = append(starts, day.Format("2006-01-02"))
		day = day.AddDate(0, 0, 28)
	}
	got := BuildStatsSparkline(statsSparklineOwner(), nil, statsSparklineSpans(t, starts...), "en")

	if !got.Visible || got.PointCount != 12 || len(got.Points) != 12 {
		t.Fatalf("expected the sparkline to cap at twelve points, got PointCount %d and %d points", got.PointCount, len(got.Points))
	}
	// The second start (28 days after the first) is the oldest cycle kept.
	if want := starts[1]; got.Points[0].Start.Format("2006-01-02") != want {
		t.Fatalf("expected the oldest point to be the cycle starting %s, got %s", want, got.Points[0].Start.Format("2006-01-02"))
	}
	if got.CycleMin != 28 || got.CycleMax != 28 || got.CycleAverage != 28 {
		t.Fatalf("a uniform history summarises as 28 / 28 / 28, got %d / %d / %d", got.CycleMin, got.CycleMax, got.CycleAverage)
	}
}

func TestBuildStatsSparklineMeasuresTheLutealPhaseFromAnObservedOvulation(t *testing.T) {
	t.Parallel()

	// Four completed cycles; egg-white discharge on 02-13 and 02-14 of the
	// second (2026-01-31 → 2026-02-26, 26 days) places its peak on 02-14 and
	// ovulation on 02-15, so that cycle's luteal phase is 11 days. The other
	// cycles observed nothing and stay gaps. The account's LutealPhase setting
	// is 14 throughout: none of the three numbers below may equal it.
	logs := statscycleribbonHistory(t)
	for _, day := range []string{"2026-02-13", "2026-02-14"} {
		logs = append(logs, models.DailyLog{Date: statscycleribbonDay(t, day), CervicalMucus: models.CervicalMucusEggWhite})
	}
	spans := buildCompletedCycleSpans(logs, time.UTC)
	got := BuildStatsSparkline(statsSparklineOwner(), logs, spans, "en")

	if !got.HasLuteal {
		t.Fatal("expected one observed luteal length")
	}
	if got.Points[1].LutealLength != 11 || !got.Points[1].HasLuteal {
		t.Fatalf("expected the second cycle to carry an 11-day luteal phase (ovulation 02-15, next start 02-26), got %+v", got.Points[1])
	}
	for _, index := range []int{0, 2, 3} {
		if got.Points[index].HasLuteal || got.Points[index].LutealLength != 0 {
			t.Errorf("point %d: no ovulation was observed in this cycle, got %+v", index, got.Points[index])
		}
	}
	if got.LutealMin != 11 || got.LutealMax != 11 || got.LutealAverage != 11 {
		t.Fatalf("expected the luteal summary 11 / 11 / 11, got %d / %d / %d", got.LutealMin, got.LutealMax, got.LutealAverage)
	}
}

func TestBuildStatsSparklineLeavesAPeakOnTheFinalDayAGap(t *testing.T) {
	t.Parallel()

	// The second cycle runs 01-31 → 02-26. A peak on its final day (02-25):
	// the resolver steps its estimate onto the next start and clamps it back
	// onto the peak, leaving a one-day "phase". A peak on 02-24: the estimate
	// lands on 02-25 and stands, still one day before the next start. Both
	// are the arithmetic of a peak that abuts the period, not a luteal phase,
	// and neither may be drawn as a one-day line at the bottom of the chart.
	for _, peakDay := range []string{"2026-02-25", "2026-02-24"} {
		logs := statscycleribbonHistory(t)
		logs = append(logs, models.DailyLog{Date: statscycleribbonDay(t, peakDay), CervicalMucus: models.CervicalMucusEggWhite})
		spans := buildCompletedCycleSpans(logs, time.UTC)
		got := BuildStatsSparkline(statsSparklineOwner(), logs, spans, "en")

		if got.HasLuteal {
			t.Errorf("peak %s: a peak abutting the next start yields no luteal length, got %+v", peakDay, got.Points[1])
		}
	}
}

func TestObservedLutealLengthAcceptsATwoDaySpan(t *testing.T) {
	t.Parallel()

	// Peak 02-23 → estimate 02-24 → two days before the 02-26 start: the
	// shortest span that still counts, so the floor is not one day too high.
	logs := statscycleribbonHistory(t)
	logs = append(logs, models.DailyLog{Date: statscycleribbonDay(t, "2026-02-23"), CervicalMucus: models.CervicalMucusEggWhite})
	spans := buildCompletedCycleSpans(logs, time.UTC)
	got := BuildStatsSparkline(statsSparklineOwner(), logs, spans, "en")

	if !got.Points[1].HasLuteal || got.Points[1].LutealLength != 2 {
		t.Fatalf("expected a two-day observed luteal phase, got %+v", got.Points[1])
	}
}

func TestSummarizeSparklineLengthsSkipsMissingLutealPoints(t *testing.T) {
	t.Parallel()

	points := []StatsSparklinePoint{
		{CycleLength: 30, HasLuteal: true, LutealLength: 14},
		{CycleLength: 26},
		{CycleLength: 33, HasLuteal: true, LutealLength: 12},
		{CycleLength: 28, HasLuteal: true, LutealLength: 15},
		{CycleLength: 0},
	}

	minimum, maximum, average := summarizeSparklineLengths(points, true)
	if minimum != 12 || maximum != 15 || average != 14 {
		t.Fatalf("expected luteal 12 / 15 / 14 (41 days over 3 cycles), got %d / %d / %d", minimum, maximum, average)
	}
	minimum, maximum, average = summarizeSparklineLengths(points, false)
	if minimum != 26 || maximum != 33 || average != 29 {
		t.Fatalf("expected cycle 26 / 33 / 29 (117 days over 4 cycles, the zero-length point skipped), got %d / %d / %d", minimum, maximum, average)
	}
	if minimum, maximum, average = summarizeSparklineLengths(nil, false); minimum != 0 || maximum != 0 || average != 0 {
		t.Fatal("an empty line summarises as zeros")
	}
}
