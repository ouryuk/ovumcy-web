package services

import (
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

func TestBuildCalendarDayStatesUsesLatestLogPerDateDeterministically(t *testing.T) {
	monthStart := time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.February, 20, 0, 0, 0, 0, time.UTC)

	logs := []models.DailyLog{
		{
			ID:       20,
			Date:     time.Date(2026, time.February, 17, 20, 0, 0, 0, time.UTC),
			IsPeriod: false,
			Flow:     models.FlowNone,
		},
		{
			ID:       10,
			Date:     time.Date(2026, time.February, 17, 8, 0, 0, 0, time.UTC),
			IsPeriod: true,
			Flow:     models.FlowMedium,
		},
		{
			ID:       30,
			Date:     time.Date(2026, time.February, 18, 9, 0, 0, 0, time.UTC),
			IsPeriod: true,
			Flow:     models.FlowMedium,
		},
		{
			ID:       31,
			Date:     time.Date(2026, time.February, 18, 9, 0, 0, 0, time.UTC),
			IsPeriod: false,
			Flow:     models.FlowNone,
		},
	}

	days := BuildCalendarDayStates(nil, monthStart, logs, CycleStats{}, now, time.UTC)

	day17 := findCalendarDayStateByDateString(t, days, "2026-02-17")
	if day17.IsPeriod {
		t.Fatalf("expected 2026-02-17 period=false from latest log, got true")
	}

	day18 := findCalendarDayStateByDateString(t, days, "2026-02-18")
	if day18.IsPeriod {
		t.Fatalf("expected 2026-02-18 period=false from highest id tie-breaker, got true")
	}
}

func TestCalendarLogRange(t *testing.T) {
	monthStart := time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC)
	from, to := CalendarLogRange(monthStart)

	if from.Format("2006-01-02") != "2025-11-23" {
		t.Fatalf("expected range start 2025-11-23, got %s", from.Format("2006-01-02"))
	}
	if to.Format("2006-01-02") != "2026-05-09" {
		t.Fatalf("expected range end 2026-05-09, got %s", to.Format("2006-01-02"))
	}
}

// TestBuildCalendarDayStatesPaintsAProjectedCycleOnTheLastGridDay pins the
// projection loop's boundary against the shape mismatch a midnight-skipping
// DST zone creates. In America/Santiago no instant exists at 2026-09-06 00:00,
// so a cycle anchored on that date starts at 01:00-03 and every cycle chained
// after it carries the same 01:00 wall clock, while the grid bounds are plain
// AddDate arithmetic sitting at 00:00. Compared as instants, a projected cycle
// falling exactly on the last grid day looks like it is past the grid: the
// loop stops one iteration early and that cycle's predicted-period and
// fertile markers are never painted. The boundary is a calendar-day question,
// not an instant one.
//
// October 2026 with a Monday week start is the reproducing month: its grid
// ends on Sunday 2026-11-01, which is 2026-09-06 plus two 28-day cycles. The
// grid deliberately starts after the transition date — a rendered range that
// spans a skipped midnight loses a cell to the day loop's own AddDate
// arithmetic, which is a separate defect this test must not depend on.
func TestBuildCalendarDayStatesPaintsAProjectedCycleOnTheLastGridDay(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatalf("load America/Santiago: %v", err)
	}

	user := &models.User{WeekStartsOn: models.WeekStartMonday}
	monthStart := time.Date(2026, time.October, 1, 0, 0, 0, 0, santiago)
	now := time.Date(2026, time.October, 20, 15, 0, 0, 0, time.UTC)

	stats := CycleStats{
		MedianCycleLength:   28,
		AveragePeriodLength: 5,
		CurrentCycleDay:     12,
		LastPeriodStart:     time.Date(2026, time.August, 9, 0, 0, 0, 0, time.UTC),
		NextPeriodStart:     time.Date(2026, time.September, 6, 0, 0, 0, 0, time.UTC),
	}

	days := BuildCalendarDayStates(user, monthStart, nil, stats, now, santiago)

	last := days[len(days)-1]
	if last.DateString != "2026-11-01" {
		t.Fatalf("expected the grid to end on 2026-11-01, got %s", last.DateString)
	}
	if !last.IsPredicted {
		t.Fatalf("expected the projected cycle starting on the last grid day 2026-11-01 to be painted")
	}

	// The cycle before it, comfortably inside the grid, must stay painted too.
	if middle := findCalendarDayStateByDateString(t, days, "2026-10-04"); !middle.IsPredicted {
		t.Fatalf("expected the projected cycle starting on 2026-10-04 to be painted")
	}
}

// expectedCalendarDayKeys lists the ISO keys of the inclusive calendar range
// [first, last], computed in UTC — a zone with no transitions — so the
// expectation never inherits the arithmetic it is meant to check.
func expectedCalendarDayKeys(first time.Time, last time.Time) []string {
	keys := make([]string, 0, 16)
	end := dateOnly(last)
	for day := dateOnly(first); !day.After(end); day = day.AddDate(0, 0, 1) {
		keys = append(keys, day.Format("2006-01-02"))
	}
	return keys
}

// assertCalendarDayKeySet compares the marked keys as one ordered list, so a
// dropped day, a repeated one collapsing into its neighbour and a day painted
// past the range all surface in a single message. It reports rather than
// aborts: each builder is an independent subject of the same case.
func assertCalendarDayKeySet(t *testing.T, subject string, actual map[string]bool, expected []string) {
	t.Helper()

	got := strings.Join(sortedCalendarDayKeys(actual), " ")
	want := strings.Join(expected, " ")
	if got != want {
		t.Errorf("%s: expected calendar days [%s], got [%s]", subject, want, got)
	}
}

func sortedCalendarDayKeys(source map[string]bool) []string {
	keys := make([]string, 0, len(source))
	for key, marked := range source {
		if marked {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

// TestCalendarRangeBuildersCoverEveryCalendarDayOfTheirRange pins the three
// builders that write the prediction maps — appendCalendarDateRange,
// appendPredictedPeriod and appendFertilityWindow — against the shape mismatch
// a midnight-skipping DST zone creates. Adding 24h-ish increments to an instant
// and testing that instant against a bound is not calendar-day arithmetic: in
// America/Santiago (2026-09-06) and America/Havana (2026-03-08) local midnight
// does not exist, and AddDate resolves the missing wall clock BACKWARD into the
// previous calendar day. The step then writes that day's key a second time and
// the range loses a day — the transition day itself for an offset-indexed
// builder, its own last day for one that walks to a bound.
//
// The maps are sets, so a repeat write collapses and the observable damage is
// the missing day plus the day-count mismatch; the visit ORDER is pinned
// separately on the shared iterator below.
func TestCalendarRangeBuildersCoverEveryCalendarDayOfTheirRange(t *testing.T) {
	testCases := []struct {
		name  string
		zone  string
		first time.Time
		last  time.Time
	}{
		{
			name:  "santiago range spanning the skipped midnight",
			zone:  "America/Santiago",
			first: time.Date(2026, time.September, 3, 0, 0, 0, 0, time.UTC),
			last:  time.Date(2026, time.September, 9, 0, 0, 0, 0, time.UTC),
		},
		{
			name:  "havana range spanning the skipped midnight",
			zone:  "America/Havana",
			first: time.Date(2026, time.March, 5, 0, 0, 0, 0, time.UTC),
			last:  time.Date(2026, time.March, 11, 0, 0, 0, 0, time.UTC),
		},
		{
			name:  "santiago control month without a transition",
			zone:  "America/Santiago",
			first: time.Date(2026, time.November, 3, 0, 0, 0, 0, time.UTC),
			last:  time.Date(2026, time.November, 9, 0, 0, 0, 0, time.UTC),
		},
		{
			name:  "utc control",
			zone:  "UTC",
			first: time.Date(2026, time.September, 3, 0, 0, 0, 0, time.UTC),
			last:  time.Date(2026, time.September, 9, 0, 0, 0, 0, time.UTC),
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			location, err := time.LoadLocation(testCase.zone)
			if err != nil {
				t.Fatalf("load %s: %v", testCase.zone, err)
			}

			start := CalendarDay(testCase.first, location)
			end := CalendarDay(testCase.last, location)
			expected := expectedCalendarDayKeys(testCase.first, testCase.last)

			dateRange := make(map[string]bool)
			appendCalendarDateRange(dateRange, start, end)
			assertCalendarDayKeySet(t, "appendCalendarDateRange", dateRange, expected)

			predictedPeriod := make(map[string]bool)
			appendPredictedPeriod(predictedPeriod, start, len(expected))
			assertCalendarDayKeySet(t, "appendPredictedPeriod", predictedPeriod, expected)

			// The ovulation date sits on the last day of the window, so the
			// closing three days are the peak and everything before them the edge.
			fertilityEdge := make(map[string]bool)
			fertilityPeak := make(map[string]bool)
			appendFertilityWindow(fertilityEdge, fertilityPeak, start, end, end)

			window := make(map[string]bool, len(fertilityEdge)+len(fertilityPeak))
			for key := range fertilityEdge {
				window[key] = true
			}
			for key := range fertilityPeak {
				if window[key] {
					t.Fatalf("appendFertilityWindow: %s marked as both edge and peak", key)
				}
				window[key] = true
			}
			assertCalendarDayKeySet(t, "appendFertilityWindow", window, expected)
			assertCalendarDayKeySet(t, "appendFertilityWindow peak", fertilityPeak, expected[len(expected)-3:])
		})
	}
}

// TestCalendarDateRangeEndsOnItsLastDayWithMixedMidnightShapes covers the same
// bound with operands built from different midnights: the projected and
// historical pre-fertile bands start on a request-location midnight and end on
// the UTC midnight PredictCycleWindow produces. Compared as instants in any
// UTC-minus zone, the location-midnight step passes the UTC-midnight bound a
// few hours early and the band loses its closing day in every month, not only
// across a transition.
func TestCalendarDateRangeEndsOnItsLastDayWithMixedMidnightShapes(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatalf("load America/Santiago: %v", err)
	}

	first := time.Date(2026, time.November, 17, 0, 0, 0, 0, time.UTC)
	last := time.Date(2026, time.November, 19, 0, 0, 0, 0, time.UTC)

	dateRange := make(map[string]bool)
	appendCalendarDateRange(dateRange, CalendarDay(first, santiago), dateOnly(last))

	assertCalendarDayKeySet(t, "appendCalendarDateRange", dateRange, expectedCalendarDayKeys(first, last))
}

// TestForEachCalendarDayVisitsEveryDayOnceInOrder pins the property the three
// range builders share through their one stepping point: ascending, one visit
// per calendar day, ending on the range's last day whatever the zone does to
// the clock inside it. The span deliberately spans both hemispheres' 2026
// transitions.
func TestForEachCalendarDayVisitsEveryDayOnceInOrder(t *testing.T) {
	for _, zone := range []string{"America/Santiago", "America/Havana", "UTC"} {
		t.Run(zone, func(t *testing.T) {
			location, err := time.LoadLocation(zone)
			if err != nil {
				t.Fatalf("load %s: %v", zone, err)
			}

			first := time.Date(2026, time.March, 4, 0, 0, 0, 0, time.UTC)
			expected := expectedCalendarDayKeys(first, time.Date(2026, time.September, 10, 0, 0, 0, 0, time.UTC))

			visited := make([]string, 0, len(expected))
			forEachCalendarDay(CalendarDay(first, location), len(expected), func(day time.Time) {
				visited = append(visited, CalendarDayKey(day))
			})

			if strings.Join(visited, " ") != strings.Join(expected, " ") {
				t.Fatalf("expected visits [%s], got [%s]", strings.Join(expected, " "), strings.Join(visited, " "))
			}
		})
	}
}

// TestBuildCalendarDayStatesShadesThePredictedPeriodDayThatSkipsMidnight is the
// owner-visible half of the same defect: a predicted period running across
// 2026-09-06 in America/Santiago left that day unshaded on the grid.
func TestBuildCalendarDayStatesShadesThePredictedPeriodDayThatSkipsMidnight(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatalf("load America/Santiago: %v", err)
	}

	user := &models.User{WeekStartsOn: models.WeekStartMonday}
	monthStart := time.Date(2026, time.September, 1, 0, 0, 0, 0, santiago)
	now := time.Date(2026, time.September, 12, 15, 0, 0, 0, time.UTC)

	stats := CycleStats{
		MedianCycleLength:   28,
		AveragePeriodLength: 5,
		CurrentCycleDay:     10,
		LastPeriodStart:     CalendarDay(time.Date(2026, time.September, 3, 0, 0, 0, 0, time.UTC), santiago),
	}

	days := BuildCalendarDayStates(user, monthStart, nil, stats, now, santiago)

	for _, dateString := range []string{"2026-09-03", "2026-09-04", "2026-09-05", "2026-09-06", "2026-09-07"} {
		if day := findCalendarDayStateByDateString(t, days, dateString); !day.IsPredicted {
			t.Fatalf("expected predicted period day %s to be shaded, got %#v", dateString, day)
		}
	}
	if day := findCalendarDayStateByDateString(t, days, "2026-09-08"); day.IsPredicted {
		t.Fatalf("expected 2026-09-08 to sit past the predicted period, got %#v", day)
	}
}

func findCalendarDayStateByDateString(t *testing.T, days []CalendarDayState, date string) CalendarDayState {
	t.Helper()
	for _, day := range days {
		if day.DateString == date {
			return day
		}
	}
	t.Fatalf("calendar day %s not found", date)
	return CalendarDayState{}
}

func TestBuildCalendarDayStatesDisablesPredictionsForUnpredictableCycle(t *testing.T) {
	monthStart := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.March, 12, 0, 0, 0, 0, time.UTC)

	stats := CycleStats{
		AveragePeriodLength:  5,
		LastPeriodStart:      time.Date(2026, time.March, 8, 0, 0, 0, 0, time.UTC),
		NextPeriodStart:      time.Date(2026, time.April, 5, 0, 0, 0, 0, time.UTC),
		FertilityWindowStart: time.Date(2026, time.March, 18, 0, 0, 0, 0, time.UTC),
		FertilityWindowEnd:   time.Date(2026, time.March, 23, 0, 0, 0, 0, time.UTC),
		OvulationDate:        time.Date(2026, time.March, 23, 0, 0, 0, 0, time.UTC),
	}

	days := BuildCalendarDayStates(&models.User{UnpredictableCycle: true}, monthStart, nil, stats, now, time.UTC)

	for _, dateString := range []string{"2026-03-08", "2026-03-18", "2026-03-23", "2026-04-04"} {
		day := findCalendarDayStateByDateString(t, days, dateString)
		if day.IsPredicted || day.IsPreFertile || day.IsFertility || day.IsOvulation || day.IsTentativeOvulation {
			t.Fatalf("expected unpredictable cycle mode to suppress predictions on %s, got %#v", dateString, day)
		}
	}
}

func TestBuildCalendarDayStatesSuppressesPredictionsWhenPregnancyPaused(t *testing.T) {
	monthStart := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.March, 12, 0, 0, 0, 0, time.UTC)

	stats := CycleStats{
		AveragePeriodLength:  5,
		LastPeriodStart:      time.Date(2026, time.March, 8, 0, 0, 0, 0, time.UTC),
		NextPeriodStart:      time.Date(2026, time.April, 5, 0, 0, 0, 0, time.UTC),
		FertilityWindowStart: time.Date(2026, time.March, 18, 0, 0, 0, 0, time.UTC),
		FertilityWindowEnd:   time.Date(2026, time.March, 23, 0, 0, 0, 0, time.UTC),
		OvulationDate:        time.Date(2026, time.March, 23, 0, 0, 0, 0, time.UTC),
		PregnancyPaused:      true,
	}

	days := BuildCalendarDayStates(&models.User{}, monthStart, nil, stats, now, time.UTC)

	for _, dateString := range []string{"2026-03-08", "2026-03-18", "2026-03-23", "2026-04-04"} {
		day := findCalendarDayStateByDateString(t, days, dateString)
		if day.IsPredicted || day.IsPreFertile || day.IsFertility || day.IsOvulation || day.IsTentativeOvulation {
			t.Fatalf("expected pregnancy pause to suppress calendar predictions on %s, got %#v", dateString, day)
		}
	}
}

// overdueCalendarLogs is a stable 28-day history ending 2026-02-26: four logged
// cycle starts a cycle apart, so the observed average and median are both 28 and
// stats.NextPeriodStart lands on 2026-03-26.
func overdueCalendarLogs() []models.DailyLog {
	logs := make([]models.DailyLog, 0, 4)
	for _, day := range []time.Time{
		time.Date(2025, time.December, 4, 0, 0, 0, 0, time.UTC),
		time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, time.January, 29, 0, 0, 0, 0, time.UTC),
		time.Date(2026, time.February, 26, 0, 0, 0, 0, time.UTC),
	} {
		logs = append(logs, models.DailyLog{Date: day, IsPeriod: true, CycleStart: true})
	}
	return logs
}

// TestBuildCalendarDayStatesSuppressesPredictionsForOverdueCycle covers the third
// medical-safety gate on the grid, and the shading it withheld is the strangest
// of the three surfaces.
//
// appendPredictedCycles chains from stats.NextPeriodStart, which is NOT rolled
// forward: with the last logged cycle start on 2026-02-26 it stays 2026-03-26
// even once "today" is 2026-04-20. So an overdue account saw a predicted period
// painted in the PAST — on days that came and went with no period logged — and
// then a phantom window every cycle length after it, indefinitely. Both are
// asserted here, in the month each falls in, against a same-account control on a
// date inside the reference length.
func TestBuildCalendarDayStatesSuppressesPredictionsForOverdueCycle(t *testing.T) {
	user := &models.User{Role: models.RoleOwner, CycleLength: 28, PeriodLength: 5, LutealPhase: 14}
	logs := overdueCalendarLogs()
	march := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	april := time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC)

	statsAt := func(now time.Time) CycleStats {
		return NewStatsService(nil, nil).BuildCycleStatsFromLogs(user, logs, now, time.UTC)
	}

	t.Run("a cycle inside its reference length still paints its prediction", func(t *testing.T) {
		now := time.Date(2026, time.March, 23, 0, 0, 0, 0, time.UTC)
		stats := statsAt(now)
		if DashboardCycleOverdue(user, stats) {
			t.Fatalf("control must not be overdue: cycle day %d against reference %d",
				stats.CurrentCycleDay, DashboardCycleReferenceLength(user, stats))
		}

		days := BuildCalendarDayStates(user, march, logs, stats, now, time.UTC)
		if !findCalendarDayStateByDateString(t, days, "2026-03-26").IsPredicted {
			t.Fatalf("expected the predicted period on 2026-03-26 for a cycle inside its reference length")
		}
	})

	t.Run("an overdue cycle paints no prediction, past or future", func(t *testing.T) {
		now := time.Date(2026, time.April, 20, 0, 0, 0, 0, time.UTC)
		stats := statsAt(now)
		if !DashboardCycleOverdue(user, stats) {
			t.Fatalf("test setup expects an overdue cycle: cycle day %d against reference %d",
				stats.CurrentCycleDay, DashboardCycleReferenceLength(user, stats))
		}
		if got := CalendarDayKey(stats.NextPeriodStart); got != "2026-03-26" {
			t.Fatalf("test setup expects the un-rolled next period start 2026-03-26, got %s", got)
		}

		// The past-painted period: 2026-03-26 is behind "today" and no period was
		// ever logged there.
		marchDays := BuildCalendarDayStates(user, march, logs, stats, now, time.UTC)
		pastPainted := findCalendarDayStateByDateString(t, marchDays, "2026-03-26")
		if pastPainted.IsPredicted {
			t.Fatalf("an overdue cycle must not paint a predicted period in the past, got %#v", pastPainted)
		}
		if pastPainted.IsPredictedStartWindow || pastPainted.IsPreFertile || pastPainted.IsFertility || pastPainted.IsOvulation || pastPainted.IsTentativeOvulation {
			t.Fatalf("an overdue cycle must not paint any prediction state on 2026-03-26, got %#v", pastPainted)
		}

		// The phantom future window, one projected cycle further on.
		aprilDays := BuildCalendarDayStates(user, april, logs, stats, now, time.UTC)
		for _, dateString := range []string{"2026-04-09", "2026-04-23"} {
			day := findCalendarDayStateByDateString(t, aprilDays, dateString)
			if day.IsPredicted || day.IsPredictedStartWindow || day.IsPreFertile || day.IsFertility || day.IsOvulation || day.IsTentativeOvulation {
				t.Fatalf("an overdue cycle must not paint a projected window on %s, got %#v", dateString, day)
			}
		}

		// Recorded facts are untouched: the logged cycle start still reads as a
		// period day with data.
		februaryDays := BuildCalendarDayStates(user, time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC), logs, stats, now, time.UTC)
		logged := findCalendarDayStateByDateString(t, februaryDays, "2026-02-26")
		if !logged.IsPeriod || !logged.HasData {
			t.Fatalf("suppression must leave recorded facts alone, got %#v", logged)
		}
	})
}

func TestBuildCalendarDayStatesOpensEditDirectlyForFutureEmptyDays(t *testing.T) {
	monthStart := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, time.March, 12, 0, 0, 0, 0, time.UTC)

	days := BuildCalendarDayStates(nil, monthStart, nil, CycleStats{}, now, time.UTC)

	futureEmptyDay := findCalendarDayStateByDateString(t, days, "2026-03-15")
	if !futureEmptyDay.OpenEditDirectly {
		t.Fatalf("expected future empty day to open edit directly, got %#v", futureEmptyDay)
	}
}

// TestBuildCalendarDayStatesEmitsEveryCalendarDayOnce pins the grid's own
// shape invariant, independent of anything painted on it: one cell per
// calendar day of the grid range, in ascending order, no day repeated, and
// both the first and the last day of the range present.
//
// The zones that break it are the UTC-minus ones whose DST jump lands on
// midnight — America/Santiago on 2026-09-06, America/Havana on 2026-03-08.
// No instant exists at 00:00 local on those dates, and stepping the grid with
// plain AddDate resolved the missing midnight BACKWARD into the previous
// calendar day: that day was emitted twice, every later step carried its 23:00
// wall clock, and the instant-valued loop bound then stopped one step early so
// the last day of the range never rendered. The two controls — the same zone
// in a month nowhere near a transition, and UTC — hold the ordinary path.
func TestBuildCalendarDayStatesEmitsEveryCalendarDayOnce(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatalf("load America/Santiago: %v", err)
	}
	havana, err := time.LoadLocation("America/Havana")
	if err != nil {
		t.Fatalf("load America/Havana: %v", err)
	}

	testCases := []struct {
		name       string
		location   *time.Location
		weekStart  string
		year       int
		month      time.Month
		firstDay   string
		lastDay    string
		crossesDST string
	}{
		{
			name:       "santiago september crosses a skipped midnight",
			location:   santiago,
			weekStart:  models.WeekStartSunday,
			year:       2026,
			month:      time.September,
			firstDay:   "2026-08-30",
			lastDay:    "2026-10-03",
			crossesDST: "2026-09-06",
		},
		{
			name:       "santiago september with a monday week start",
			location:   santiago,
			weekStart:  models.WeekStartMonday,
			year:       2026,
			month:      time.September,
			firstDay:   "2026-08-31",
			lastDay:    "2026-10-04",
			crossesDST: "2026-09-06",
		},
		{
			name:       "havana march crosses a skipped midnight",
			location:   havana,
			weekStart:  models.WeekStartSunday,
			year:       2026,
			month:      time.March,
			firstDay:   "2026-03-01",
			lastDay:    "2026-04-04",
			crossesDST: "2026-03-08",
		},
		{
			name:      "control: santiago november, no transition in range",
			location:  santiago,
			weekStart: models.WeekStartSunday,
			year:      2026,
			month:     time.November,
			firstDay:  "2026-11-01",
			lastDay:   "2026-12-05",
		},
		{
			name:      "control: utc september",
			location:  time.UTC,
			weekStart: models.WeekStartSunday,
			year:      2026,
			month:     time.September,
			firstDay:  "2026-08-30",
			lastDay:   "2026-10-03",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			user := &models.User{WeekStartsOn: testCase.weekStart}
			monthStart := time.Date(testCase.year, testCase.month, 1, 0, 0, 0, 0, testCase.location)
			now := time.Date(testCase.year, testCase.month, 15, 12, 0, 0, 0, time.UTC)

			days := BuildCalendarDayStates(user, monthStart, nil, CycleStats{}, now, testCase.location)

			assertCalendarGridCoversEachDayOnce(t, days, testCase.firstDay, testCase.lastDay)

			if testCase.crossesDST != "" {
				// The transition date itself must be one of the cells: it is the
				// day the broken step resolved backward and never emitted.
				findCalendarDayStateByDateString(t, days, testCase.crossesDST)
			}
		})
	}
}

// assertCalendarGridCoversEachDayOnce checks the grid emits exactly the
// calendar days of [firstDay, lastDay], one cell each, in ascending order. The
// per-cell comparison is what names the culprit: it reports the first cell
// whose date is not the one the calendar demands, which is the repeated day.
func assertCalendarGridCoversEachDayOnce(t *testing.T, days []CalendarDayState, firstDay string, lastDay string) {
	t.Helper()

	first, err := time.Parse("2006-01-02", firstDay)
	if err != nil {
		t.Fatalf("parse first grid day %s: %v", firstDay, err)
	}
	last, err := time.Parse("2006-01-02", lastDay)
	if err != nil {
		t.Fatalf("parse last grid day %s: %v", lastDay, err)
	}

	wantCount := CalendarDaysBetween(first, last) + 1
	if len(days) != wantCount {
		t.Fatalf("grid cell count: want %d (%s..%s), got %d", wantCount, firstDay, lastDay, len(days))
	}

	seen := make(map[string]int, len(days))
	for index, day := range days {
		want := first.AddDate(0, 0, index).Format("2006-01-02")
		if day.DateString != want {
			t.Fatalf("grid cell %d: want %s, got %s — the grid must run in ascending calendar-day order with no day repeated", index, want, day.DateString)
		}
		if got := day.Date.Format("2006-01-02"); got != day.DateString {
			t.Fatalf("grid cell %d: Date %s disagrees with DateString %s", index, got, day.DateString)
		}
		if day.Day != day.Date.Day() {
			t.Fatalf("grid cell %d (%s): Day %d disagrees with its own date", index, day.DateString, day.Day)
		}
		seen[day.DateString]++
	}

	for _, day := range days {
		if seen[day.DateString] > 1 {
			t.Fatalf("grid repeats %s %d times", day.DateString, seen[day.DateString])
		}
	}

	if days[len(days)-1].DateString != lastDay {
		t.Fatalf("last grid day: want %s, got %s", lastDay, days[len(days)-1].DateString)
	}
}
