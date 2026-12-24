package services

import (
	"context"
	"sort"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// Cycle-comparison window. The default is the six most recent completed cycles
// (the same span the summary's trend shows); the ceiling keeps the response a
// comparison table rather than a second history export.
const (
	CycleComparisonDefaultLimit = 6
	CycleComparisonMaxLimit     = 12

	// cycleComparisonDeviationDays is how far a value must sit from the median
	// of the compared cycles to be flagged. It marks "this one differs from
	// your others" for the eye; it is not a clinical threshold.
	cycleComparisonDeviationDays = 2
)

// CycleSymptomCount is the number of days in one compared cycle on which a
// known symptom from the owner's catalogue was logged. A day counts once for a
// symptom however many times it was tagged on that day.
type CycleSymptomCount struct {
	SymptomID uint
	Name      string
	Days      int
}

// CycleComparisonEntry is one completed cycle as the comparison reads it. It
// adds nothing to the cycle's definition: Start, End, Length, the ovulation
// day and PeriodLength are copied from the CycleHistoryEntry, and only the
// per-cycle day number and the symptom counts are derived here.
type CycleComparisonEntry struct {
	Start time.Time
	End   time.Time
	// Length is the cycle's calendar-day span, as the history publishes it.
	Length int
	// OvulationDay is the ovulation's cycle day (1 = the cycle's first day).
	// Zero when the cycle has no placed ovulation.
	OvulationDay       int
	OvulationConfirmed bool
	OvulationEstimated bool
	// PeriodLength is the count of consecutive period days from the start, as
	// the history derives it.
	PeriodLength  int
	SymptomCounts []CycleSymptomCount

	// LengthDeviates, OvulationDayDeviates and PeriodLengthDeviates are true
	// when the value sits more than cycleComparisonDeviationDays from the
	// median of the compared cycles. A missing median (no cycle placed an
	// ovulation) or a missing value (no ovulation day) is never a deviation.
	LengthDeviates       bool
	OvulationDayDeviates bool
	PeriodLengthDeviates bool
}

// CycleComparison is the last N completed cycles side by side, oldest first,
// with the medians the deviations are measured against. A median is zero when
// no compared cycle has that value.
type CycleComparison struct {
	Cycles             []CycleComparisonEntry
	MedianLength       int
	MedianOvulationDay int
	MedianPeriodLength int
	// Limit is the window the comparison applied: the requested limit, or the
	// default or maximum the request was normalised onto.
	Limit int
}

// CompareRecentCycles builds the side-by-side reading of the last `limit`
// completed cycles of `entries` (which are oldest first, as
// BuildCycleHistory returns them). It is pure and nil-safe.
//
// The entries are the single source of truth for cycle boundaries: logs are
// only counted inside [Start, End] of an entry, so the comparison can never
// describe a cycle the history does not list. Symptom IDs the owner's
// catalogue does not know are ignored, and a nil catalogue yields no counts.
// `location` only sets the timezone of the returned calendar days, which
// keeps each entry's civil day; the counts themselves are civil-day
// comparisons, so the result is the same in every timezone.
func CompareRecentCycles(entries []CycleHistoryEntry, logs []models.DailyLog, symptomByID map[uint]models.SymptomType, location *time.Location, limit int) CycleComparison {
	if location == nil {
		location = time.UTC
	}
	limit = normalizeCycleComparisonLimit(limit)
	recent := tailCyclesHistoryEntries(entries, limit)
	comparison := CycleComparison{Cycles: make([]CycleComparisonEntry, 0, len(recent)), Limit: limit}

	lengths := make([]int, 0, len(recent))
	ovulationDays := make([]int, 0, len(recent))
	periodLengths := make([]int, 0, len(recent))
	for _, entry := range recent {
		item := CycleComparisonEntry{
			Start:              CalendarDay(entry.Start, location),
			End:                CalendarDay(entry.End, location),
			Length:             entry.Length,
			OvulationConfirmed: entry.OvulationConfirmed,
			OvulationEstimated: entry.OvulationEstimated,
			PeriodLength:       entry.PeriodLength,
			SymptomCounts:      []CycleSymptomCount{},
		}
		if !entry.OvulationDate.IsZero() {
			item.OvulationDay = CalendarDaysBetween(entry.Start, entry.OvulationDate) + 1
		}
		item.SymptomCounts = countCycleSymptoms(logs, entry, symptomByID)
		comparison.Cycles = append(comparison.Cycles, item)

		lengths = append(lengths, entry.Length)
		periodLengths = append(periodLengths, entry.PeriodLength)
		if item.OvulationDay > 0 {
			ovulationDays = append(ovulationDays, item.OvulationDay)
		}
	}

	comparison.MedianLength = medianInt(lengths)
	comparison.MedianOvulationDay = medianInt(ovulationDays)
	comparison.MedianPeriodLength = medianInt(periodLengths)
	for index := range comparison.Cycles {
		item := &comparison.Cycles[index]
		item.LengthDeviates = deviatesFromMedian(item.Length, comparison.MedianLength)
		item.OvulationDayDeviates = item.OvulationDay > 0 && deviatesFromMedian(item.OvulationDay, comparison.MedianOvulationDay)
		item.PeriodLengthDeviates = item.PeriodLength > 0 && deviatesFromMedian(item.PeriodLength, comparison.MedianPeriodLength)
	}
	return comparison
}

// normalizeCycleComparisonLimit maps a requested limit onto the published
// window: unset (zero) or negative values take the default, and anything
// above the maximum is clamped to it.
func normalizeCycleComparisonLimit(limit int) int {
	if limit <= 0 {
		return CycleComparisonDefaultLimit
	}
	if limit > CycleComparisonMaxLimit {
		return CycleComparisonMaxLimit
	}
	return limit
}

func deviatesFromMedian(value int, median int) bool {
	return median > 0 && absInt(value-median) > cycleComparisonDeviationDays
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

// countCycleSymptoms counts, per known symptom, the logged days of one
// completed cycle ([Start, End] inclusive) that carry it.
func countCycleSymptoms(logs []models.DailyLog, entry CycleHistoryEntry, symptomByID map[uint]models.SymptomType) []CycleSymptomCount {
	if len(symptomByID) == 0 || entry.Start.IsZero() || entry.End.IsZero() {
		return []CycleSymptomCount{}
	}

	// Days are keyed first so a symptom counts a DAY once, however many log
	// rows carry it (the schema's user+date unique index allows only one, and
	// this keeps the rule the function's own rather than the index's).
	// Day keys, not instants: both operands are calendar days, and comparing
	// their YYYY-MM-DD keys keeps a cycle's own day inside the cycle in every
	// timezone, whatever midnight shape each side was stored with.
	startKey := entry.Start.Format("2006-01-02")
	endKey := entry.End.Format("2006-01-02")
	days := make(map[string]map[uint]struct{})
	for _, logEntry := range logs {
		key := logEntry.Date.Format("2006-01-02")
		if key < startKey || key > endKey {
			continue
		}
		known := uniqueKnownSymptomIDs(logEntry.SymptomIDs, symptomByID)
		if len(known) == 0 {
			continue
		}
		seen, ok := days[key]
		if !ok {
			seen = make(map[uint]struct{}, len(known))
			days[key] = seen
		}
		for _, symptomID := range known {
			seen[symptomID] = struct{}{}
		}
	}

	counts := make(map[uint]int, len(symptomByID))
	for _, seen := range days {
		for symptomID := range seen {
			counts[symptomID]++
		}
	}
	if len(counts) == 0 {
		return []CycleSymptomCount{}
	}

	result := make([]CycleSymptomCount, 0, len(counts))
	for symptomID, days := range counts {
		result = append(result, CycleSymptomCount{SymptomID: symptomID, Name: symptomByID[symptomID].Name, Days: days})
	}
	// Symptom ID order: stable across runs and independent of map iteration,
	// so two requests for the same history serialise identically.
	sort.Slice(result, func(i, j int) bool { return result[i].SymptomID < result[j].SymptomID })
	return result
}

// BuildCycleComparison returns the owner's cycle comparison: the last `limit`
// completed cycles with their symptom counts and medians, in the owner's
// timezone.
//
// It reads the same two-year window and the same BuildCycleHistory result as
// GET /api/v1/stats/cycles, so the comparison and the history cannot disagree
// about which cycles exist. The repository reads are the only fallible steps
// and their errors are passed through; an owner with no completed cycle gets
// an empty comparison, never an error.
func (service *StatsService) BuildCycleComparison(ctx context.Context, user *models.User, now time.Time, location *time.Location, limit int) (CycleComparison, error) {
	if user == nil || !IsOwnerUser(user) {
		return CycleComparison{Cycles: []CycleComparisonEntry{}, Limit: normalizeCycleComparisonLimit(limit)}, nil
	}
	if location == nil {
		location = time.UTC
	}

	stats, logs, err := service.BuildOverviewStats(ctx, user, now, location)
	if err != nil {
		return CycleComparison{}, err
	}
	symptomByID := map[uint]models.SymptomType{}
	if service.symptoms != nil {
		symptoms, err := service.symptoms.FetchSymptoms(ctx, user.ID)
		if err != nil {
			return CycleComparison{}, err
		}
		symptomByID = make(map[uint]models.SymptomType, len(symptoms))
		for _, symptom := range symptoms {
			symptomByID[symptom.ID] = symptom
		}
	}

	entries := buildCycleHistoryFromLogs(user, logs, stats, now, location)
	return CompareRecentCycles(entries, logs, symptomByID, location, limit), nil
}
