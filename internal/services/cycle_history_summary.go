package services

import (
	"context"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// CycleHistorySummary is the aggregate reading of an owner's COMPLETED cycles:
// how many there are, how long they run, how much they vary, and how much of
// the ovulation picture rests on a recorded BBT shift rather than a model
// estimate.
//
// It is derived from the same []CycleHistoryEntry BuildCycleHistory returns and
// adds no cycle detection of its own: every number here is a function of the
// lengths, starts and ovulation flags that the shipped per-cycle endpoint
// publishes. An empty history is a zero Count with every aggregate left at
// zero, never an error — the entry set is already the complete answer, and the
// summary only reads it.
//
// Zero means "not computed" rather than "zero days" for the length aggregates:
// a cycle is never zero days long (buildCycleHistoryFromLogs skips those), so
// LastStart.IsZero() is the one unambiguous empty-history marker and the rest
// follow it.
type CycleHistorySummary struct {
	// Count is the number of completed cycles summarised.
	Count int

	// MeanLength is the arithmetic mean of the completed cycle lengths.
	MeanLength float64
	// MedianLength is the median length; for an even count it is the mean of
	// the two middle lengths, rounded the way the overview's medianInt rounds
	// (half up), so the two surfaces never disagree by a day on the same data.
	MedianLength int
	// MinLength and MaxLength bound the observed lengths.
	MinLength int
	MaxLength int

	// StdDevLength is the VARIATION BAND: the standard deviation of the
	// completed cycle lengths. See cycleHistoryLengthStdDev for the divisor
	// decision — it is the sample (n-1) formula, matching stddevInts.
	StdDevLength float64
	// Regularity is the stable label computed from StdDevLength by
	// CycleHistoryRegularity. It is the only value a client should branch on;
	// it is a description of the recorded spread, never a medical finding.
	Regularity string

	// BBTConfirmedCount is the share's numerator: completed cycles whose
	// ovulation day came from the shared thermal detector over the owner's
	// recorded BBT readings.
	BBTConfirmedCount int
	// OvulationEstimatedCount is the number of completed cycles whose
	// ovulation day is the length-based model estimate.
	OvulationEstimatedCount int
	// OvulationUnknownCount is the number of completed cycles with neither a
	// confirmed nor an estimated day (too short for either source to place
	// one). The three counts always add up to Count.
	OvulationUnknownCount int
	// ConfirmedShare is BBTConfirmedCount / Count in [0, 1], the fraction of
	// completed cycles with a confirmed BBT ovulation. Zero when Count is 0.
	ConfirmedShare float64

	// Trend is the tail of the history: the last CycleHistoryTrendWindow
	// completed cycles, oldest first, so a client can draw the series without
	// re-deriving it. It is empty for an empty history.
	Trend []CycleHistoryTrendPoint
	// LastStart is the start of the most recent completed cycle, zero when the
	// history is empty.
	LastStart time.Time
	// LastLength is the length of the most recent completed cycle, zero when
	// the history is empty.
	LastLength int
}

// CycleHistoryTrendPoint is one completed cycle as the summary's trend series
// publishes it: the start day and nothing else changed from the entry.
type CycleHistoryTrendPoint struct {
	Start  time.Time
	Length int
}

// CycleHistoryRegularity values. They are a stable, closed set: a client may
// translate them, never parse them.
const (
	// CycleHistoryRegularityInsufficient is the label for a history too short
	// for a spread to mean anything (fewer than cycleHistoryRegularityMinimumCycles
	// completed cycles).
	CycleHistoryRegularityInsufficient = "insufficient_data"
	// CycleHistoryRegularityRegular is the label for a spread below
	// cycleHistoryRegularSpreadCeilingDays.
	CycleHistoryRegularityRegular = "regular"
	// CycleHistoryRegularityModerate is the label for a spread at or above
	// cycleHistoryRegularSpreadCeilingDays and below
	// cycleHistoryModerateSpreadCeilingDays.
	CycleHistoryRegularityModerate = "moderately_irregular"
	// CycleHistoryRegularityIrregular is the label for a spread at or above
	// cycleHistoryModerateSpreadCeilingDays.
	CycleHistoryRegularityIrregular = "irregular"
)

const (
	// CycleHistoryTrendWindow caps the published trend series. Six cycles is
	// the same window the overview's prediction statistics read
	// (cyclePredictionWindow), so the summary's trend and the overview's
	// averages describe the same slice of the owner's recently established
	// rhythm.
	CycleHistoryTrendWindow = 6

	// cycleHistoryRegularityMinimumCycles is the floor below which a standard
	// deviation describes the sample rather than the owner: with two cycles
	// the spread is half their difference and reads as noise. The overview
	// already refuses to "claim" a pattern below three completed cycles
	// (feat-stats-history-statements.md), and this summary follows it.
	cycleHistoryRegularityMinimumCycles = 3

	// cycleHistoryRegularSpreadCeilingDays and
	// cycleHistoryModerateSpreadCeilingDays are the regularity thresholds, in
	// days of standard deviation.
	//
	// The bands sit inside the app's existing range-based irregular flag:
	// irregularCycleSpreadDays is 7 days of max-min spread, and a standard
	// deviation is a much tighter statistic than that spread, so a standard
	// deviation under two days is the ordinary month-to-month wobble of a
	// regular cycle, two to three-and-a-half days is the "moderately
	// irregular" middle, and 3.5 days or more — roughly the 7-day range the
	// overview already calls irregular — is genuinely variable. The numbers
	// are a product decision, documented here so they can be overturned in
	// one place.
	cycleHistoryRegularSpreadCeilingDays  = 2.0
	cycleHistoryModerateSpreadCeilingDays = 3.5
)

// SummarizeCycleHistory folds the owner's completed cycles into one summary.
//
// It is pure and nil-safe: entries may be nil, and a nil or empty history
// yields a summary with Count 0 and every aggregate left at zero (the API maps
// those to null). It never errors — there is nothing to fail in a fold over
// already-derived values — and it never mutates entries.
//
// The ORDER of entries is the caller's contract: BuildCycleHistory returns
// oldest first, so the trend tail and LastStart read the end of the slice.
// SummarizeCycleHistory does not re-sort, because the lengths themselves are
// order-independent and re-sorting would hide a caller that published the list
// backwards.
func SummarizeCycleHistory(entries []CycleHistoryEntry) CycleHistorySummary {
	summary := CycleHistorySummary{
		Regularity: CycleHistoryRegularityInsufficient,
		Trend:      []CycleHistoryTrendPoint{},
	}
	if len(entries) == 0 {
		return summary
	}

	lengths := make([]int, 0, len(entries))
	for _, entry := range entries {
		lengths = append(lengths, entry.Length)
		switch {
		case entry.OvulationConfirmed:
			summary.BBTConfirmedCount++
		case entry.OvulationEstimated:
			summary.OvulationEstimatedCount++
		default:
			summary.OvulationUnknownCount++
		}
	}

	summary.Count = len(entries)
	summary.MeanLength = averageInts(lengths)
	summary.MedianLength = medianInt(lengths)
	summary.MinLength, summary.MaxLength = minMaxInts(lengths)
	summary.StdDevLength = cycleHistoryLengthStdDev(lengths)
	summary.Regularity = CycleHistoryRegularity(summary.Count, summary.StdDevLength)
	summary.ConfirmedShare = float64(summary.BBTConfirmedCount) / float64(summary.Count)

	tail := tailCyclesHistoryEntries(entries, CycleHistoryTrendWindow)
	summary.Trend = make([]CycleHistoryTrendPoint, 0, len(tail))
	for _, entry := range tail {
		summary.Trend = append(summary.Trend, CycleHistoryTrendPoint{Start: entry.Start, Length: entry.Length})
	}

	last := entries[len(entries)-1]
	summary.LastStart = last.Start
	summary.LastLength = last.Length

	return summary
}

// CycleHistoryRegularity maps a completed-cycle count and a length standard
// deviation onto the stable regularity label. It is exported and pure so the
// thresholds can be asserted and, if the human overturns them, changed in one
// place without touching the fold.
//
// Below the minimum cycle count the label is insufficient_data whatever the
// spread: a standard deviation over one or two cycles describes the sample,
// not the owner, and the overview already withholds pattern claims below three
// completed cycles.
func CycleHistoryRegularity(count int, stdDevDays float64) string {
	if count < cycleHistoryRegularityMinimumCycles {
		return CycleHistoryRegularityInsufficient
	}
	switch {
	case stdDevDays < cycleHistoryRegularSpreadCeilingDays:
		return CycleHistoryRegularityRegular
	case stdDevDays < cycleHistoryModerateSpreadCeilingDays:
		return CycleHistoryRegularityModerate
	default:
		return CycleHistoryRegularityIrregular
	}
}

// cycleHistoryLengthStdDev is the sample standard deviation (n-1 denominator)
// of the completed cycle lengths, 0 for fewer than two values.
//
// DESIGN CALL — sample, not population. The completed cycles are a small
// sample, in time, of the owner's ongoing cycle process: they are not the whole
// population of the cycles she will ever have, and at n=6 the population formula
// understates variability by about 9% (sqrt(6/5) - 1). This is exactly the
// reason stddevInts (internal/services/cycles.go) already chose n-1 for the
// overview's cycle_length_std_dev, and the summary must not publish a different
// spread than the overview for the same cycles. It delegates rather than
// duplicating the formula so the two can never drift; the named wrapper exists
// only to carry this decision beside the summary's own thresholds.
func cycleHistoryLengthStdDev(lengths []int) float64 {
	return stddevInts(lengths)
}

// tailCyclesHistoryEntries returns at most the last n entries. CycleHistoryEntry
// is not a detectedCycle, so this is the entry-typed twin of tailCycles.
func tailCyclesHistoryEntries(entries []CycleHistoryEntry, n int) []CycleHistoryEntry {
	if len(entries) <= n {
		return entries
	}
	return entries[len(entries)-n:]
}

// BuildCycleHistorySummary returns the owner's cycle-history summary.
//
// It is BuildCycleHistory followed by SummarizeCycleHistory — the same overview
// log read, the same observed starts, the same BBT detector — so the summary can
// never describe a different set of cycles than GET /api/v1/stats/cycles
// publishes. The only fallible step is the repository read, whose error is
// passed through unchanged; an owner with no completed cycles gets the zero
// summary, never an error.
func (service *StatsService) BuildCycleHistorySummary(ctx context.Context, user *models.User, now time.Time, location *time.Location) (CycleHistorySummary, error) {
	entries, err := service.BuildCycleHistory(ctx, user, now, location)
	if err != nil {
		return CycleHistorySummary{Trend: []CycleHistoryTrendPoint{}}, err
	}
	return SummarizeCycleHistory(entries), nil
}
