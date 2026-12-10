package services

import (
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// The Insights sparkline: the last few completed cycles as two lines on one
// x axis — the observed cycle length, and the luteal phase length where the
// owner's own logs located ovulation in that cycle.
//
// The second line is OBSERVED, never projected. A luteal length is the distance
// from an ovulation day to the next period start, and the only ovulation day a
// completed cycle actually has is the one a temperature shift or egg-white
// discharge placed there (inferObservedOvulationDate — the same resolver the
// dashboard's confirmed-ovulation path reads). PredictCycleWindow would
// supply a day for every cycle from the account's luteal setting, but that
// number is the setting echoed back, so a line of it would be a flat constant
// telling the owner nothing about their own cycles. Where no ovulation was
// observed the point is a gap, and the gap is reported (HasLuteal false, or
// fewer luteal points than cycle points) so the page can say so.
//
// The geometry — normalising these points into SVG coordinates — is the
// browser's job (web/src/js/stats-sparkline.js); this file only answers which
// cycles, which lengths, and which of them carry a luteal length.
const (
	// statsSparklineMinCycles is the smallest number of completed cycles a
	// line can show a trend across. Below it the card explains what is needed
	// rather than drawing a single dot.
	statsSparklineMinCycles = 2
	// statsSparklineMaxCycles bounds the x axis so twelve cycles is the most
	// the card draws, matching the cycle-length chart's own window
	// (maxStatsTrendPoints).
	statsSparklineMaxCycles = 12
	// observedLutealPhaseMinimumDays is the shortest span the resolvers can
	// leave between an ovulation day and the next start that still reads as a
	// phase. The egg-white resolver, finding its peak on one of a cycle's last
	// two days, steps its estimate onto the final day or the next start and
	// clamps it back onto the peak itself; either way the "luteal phase" it
	// leaves is one day long, which is the clamp talking, not a corpus luteum.
	// A real luteal phase is ten to sixteen days; one under two is not a
	// measurement.
	observedLutealPhaseMinimumDays = 2
)

// StatsSparkline is the view model of the sparkline card.
type StatsSparkline struct {
	// Visible reports that enough completed cycles exist to draw the card's
	// lines. False means the card renders its minimum-cycles state instead.
	Visible bool
	// PointCount is the number of completed cycles the lines cover.
	PointCount int
	// Points are the completed cycles, oldest first.
	Points []StatsSparklinePoint
	// HasLuteal reports that at least one point carries an observed luteal
	// length. False means the luteal line is absent entirely and the card
	// explains why rather than drawing nothing unexplained.
	HasLuteal bool
	// CycleMin / CycleMax / CycleAverage summarise the cycle-length line in
	// whole days; the average is rounded to the nearest day.
	CycleMin     int
	CycleMax     int
	CycleAverage int
	// LutealMin / LutealMax / LutealAverage summarise the observed luteal
	// lengths; zero when HasLuteal is false.
	LutealMin     int
	LutealMax     int
	LutealAverage int
}

// StatsSparklinePoint is one completed cycle on the sparkline.
type StatsSparklinePoint struct {
	// Start is the calendar day the cycle began, in the account's location.
	Start time.Time
	// StartLabel is the localized compact date of Start for the x axis.
	StartLabel string
	// CycleLength is the observed length in days (start to next start).
	CycleLength int
	// HasLuteal reports that an ovulation day was observed in this cycle and
	// LutealLength is its distance to the next start.
	HasLuteal bool
	// LutealLength is the observed luteal phase in days; zero when HasLuteal
	// is false.
	LutealLength int
}

// BuildStatsSparkline assembles the sparkline for an owner's completed
// cycles. language selects the x-axis label format. A nil user, or one who is
// not the owner, gets the empty value: the luteal line is a reading of the
// owner's own body and no other role's page carries it, exactly as the BBT
// chart beside it does not.
func BuildStatsSparkline(user *models.User, logs []models.DailyLog, completedCycles []completedCycleSpan, language string) StatsSparkline {
	if !IsOwnerUser(user) {
		return StatsSparkline{}
	}

	shown := completedCycles
	if len(shown) > statsSparklineMaxCycles {
		shown = shown[len(shown)-statsSparklineMaxCycles:]
	}
	if len(shown) < statsSparklineMinCycles {
		return StatsSparkline{PointCount: len(shown)}
	}

	points := make([]StatsSparklinePoint, 0, len(shown))
	hasLuteal := false
	for _, cycle := range shown {
		point := StatsSparklinePoint{
			Start:       cycle.Start,
			StartLabel:  LocalizedDateShort(language, cycle.Start),
			CycleLength: cycle.CycleLength,
		}
		if lutealLength, ok := observedLutealLength(logs, cycle); ok {
			point.HasLuteal = true
			point.LutealLength = lutealLength
			hasLuteal = true
		}
		points = append(points, point)
	}

	sparkline := StatsSparkline{
		Visible:    true,
		PointCount: len(points),
		Points:     points,
		HasLuteal:  hasLuteal,
	}
	sparkline.CycleMin, sparkline.CycleMax, sparkline.CycleAverage = summarizeSparklineLengths(points, false)
	if hasLuteal {
		sparkline.LutealMin, sparkline.LutealMax, sparkline.LutealAverage = summarizeSparklineLengths(points, true)
	}
	return sparkline
}

// observedLutealLength measures the luteal phase of one completed cycle from
// the ovulation day its own logs locate, and reports whether there was one
// inside the cycle at all. A day the resolver clamps onto the cycle's last
// one or two days (a peak right before the next start) leaves a span too
// short to be a phase — it is the absence of a measurable one, so it stays a
// gap rather than a one-day line at the bottom of the chart.
func observedLutealLength(logs []models.DailyLog, cycle completedCycleSpan) (int, bool) {
	ovulation := inferObservedOvulationDate(logs, cycle.Start, cycle.NextStart, cycle.Start.Location())
	if ovulation.IsZero() {
		return 0, false
	}
	lutealLength := CalendarDaysBetween(ovulation, cycle.NextStart)
	if lutealLength < observedLutealPhaseMinimumDays || lutealLength >= cycle.CycleLength {
		return 0, false
	}
	return lutealLength, true
}

// summarizeSparklineLengths returns the min, max and rounded average of one
// line's lengths. luteal selects the luteal line; a point without an observed
// luteal length contributes nothing to it rather than a zero that would drag
// the minimum down.
func summarizeSparklineLengths(points []StatsSparklinePoint, luteal bool) (int, int, int) {
	minimum, maximum, total, count := 0, 0, 0, 0
	for _, point := range points {
		length := point.CycleLength
		if luteal {
			if !point.HasLuteal {
				continue
			}
			length = point.LutealLength
		}
		if length <= 0 {
			continue
		}
		if count == 0 || length < minimum {
			minimum = length
		}
		if length > maximum {
			maximum = length
		}
		total += length
		count++
	}
	if count == 0 {
		return 0, 0, 0
	}
	// Round to nearest, half away from zero, so 28.5 reads as 29 and not as
	// the 28 a truncating integer division would print.
	return minimum, maximum, (total + count/2) / count
}
