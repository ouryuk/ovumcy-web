package services

import (
	"sort"
	"strconv"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// Catalogue keys for the ovulation qualifier a history row and a comparison
// column carry. They are named here as literals so the locale reachability
// sweep sees the keys the template reads off a struct field.
const (
	CycleHistoryOvulationConfirmedKey = "stats.cycle_history_ovulation_confirmed"
	CycleHistoryOvulationEstimatedKey = "stats.cycle_history_ovulation_estimated"
)

// CycleComparisonSelection names the two completed cycles an owner picked
// off the history table, by the ISO calendar-day key of each cycle's start
// (the radio value the row carries). Either side may be empty, and an empty
// or unmatched side simply produces no comparison: the selection is a page
// query parameter, never a reason to refuse the page.
type CycleComparisonSelection struct {
	First  string
	Second string
}

// IsSet reports whether both sides were picked and differ. A row picked into
// both slots compares with itself, which is no comparison.
func (selection CycleComparisonSelection) IsSet() bool {
	return selection.First != "" && selection.Second != "" && selection.First != selection.Second
}

// CycleHistoryRowViewData is one completed cycle as the history table prints
// it. Every field is read off the CycleHistoryEntry the table and the JSON
// API serve; nothing here is derived a second time.
type CycleHistoryRowViewData struct {
	// Key is the ISO calendar-day key of Start — the radio value the owner's
	// pick sends back and the attribute the tests address a row by. Start,
	// Length and PeriodLength are the entry's own figures.
	Key           string
	Start         time.Time
	Length        int
	PeriodLength  int
	// OvulationCycleDay is the 1-based cycle day OvulationDate falls on; zero
	// when the row carries no ovulation.
	OvulationCycleDay int
	// OvulationLabelKey is the confirmed/estimated qualifier, empty when the
	// row carries no ovulation.
	OvulationLabelKey string
	ShiftConfirmed    bool
	FirstHighDay      int
	SelectedAsFirst   bool
	SelectedAsSecond  bool
}

// HasOvulation reports whether the row shows an ovulation day at all.
func (row CycleHistoryRowViewData) HasOvulation() bool {
	return row.OvulationCycleDay > 0
}

// HasShift reports whether a recorded temperature shift was found.
func (row CycleHistoryRowViewData) HasShift() bool {
	return row.ShiftConfirmed && row.FirstHighDay > 0
}

// CycleComparisonSymptomViewData is one symptom's logged-day count in each of
// the two compared cycles, with the signed difference between them.
type CycleComparisonSymptomViewData struct {
	Name       string
	Icon       string
	FirstCount  int
	SecondCount int
	DiffLabel   string
}

// CycleComparisonViewData is the side-by-side card. First and Second are the
// rows as picked (not re-ordered), and every difference is Second minus
// First, printed as a signed number so the sign says which cycle ran larger.
type CycleComparisonViewData struct {
	First              CycleHistoryRowViewData
	Second             CycleHistoryRowViewData
	LengthDiffLabel    string
	PeriodDiffLabel    string
	OvulationDiffLabel string
	HasOvulationDiff   bool
	ShiftDiffLabel     string
	HasShiftDiff       bool
	Symptoms           []CycleComparisonSymptomViewData
}

// buildCycleHistoryRows maps the history entries onto the table rows. An
// owner whose predictions are suppressed sees the recorded shift but not the
// length-based ovulation estimate: a model estimate about a cycle is a
// projection, and a confirmed day stays because it was measured.
func buildCycleHistoryRows(entries []CycleHistoryEntry, suppressEstimates bool, selection CycleComparisonSelection) []CycleHistoryRowViewData {
	rows := make([]CycleHistoryRowViewData, 0, len(entries))
	for _, entry := range entries {
		row := CycleHistoryRowViewData{
			Key:            CalendarDayKey(entry.Start),
			Start:          entry.Start,
			Length:         entry.Length,
			PeriodLength:   entry.PeriodLength,
			ShiftConfirmed: entry.ShiftConfirmed,
			FirstHighDay:   entry.FirstHighDay,
		}
		if !entry.OvulationDate.IsZero() && (!entry.OvulationEstimated || !suppressEstimates) {
			row.OvulationCycleDay = CalendarDaysBetween(entry.Start, entry.OvulationDate) + 1
			if entry.OvulationConfirmed {
				row.OvulationLabelKey = CycleHistoryOvulationConfirmedKey
			} else {
				row.OvulationLabelKey = CycleHistoryOvulationEstimatedKey
			}
		}
		row.SelectedAsFirst = selection.First != "" && selection.First == row.Key
		row.SelectedAsSecond = selection.Second != "" && selection.Second == row.Key
		rows = append(rows, row)
	}
	return rows
}

// buildCycleComparison builds the side-by-side card for two picked cycles.
//
// It answers (zero, false) unless both picks name distinct rows of the given
// history: the picks arrive as a query string, and an unknown or repeated
// key is "no comparison", never an error. The dates, lengths, ovulation and
// shift figures come straight off the two rows; only the symptom counts are
// tallied here, and they are tallied over the logs inside each cycle's own
// [Start, Start+Length) window — the same window the history row describes.
func buildCycleComparison(rows []CycleHistoryRowViewData, logs []models.DailyLog, symptomByID map[uint]models.SymptomType, location *time.Location, selection CycleComparisonSelection) (CycleComparisonViewData, bool) {
	if !selection.IsSet() || len(rows) < 2 {
		return CycleComparisonViewData{}, false
	}

	var first, second *CycleHistoryRowViewData
	for index := range rows {
		switch rows[index].Key {
		case selection.First:
			first = &rows[index]
		case selection.Second:
			second = &rows[index]
		}
	}
	if first == nil || second == nil {
		return CycleComparisonViewData{}, false
	}

	comparison := CycleComparisonViewData{
		First:  *first,
		Second: *second,
	}
	comparison.LengthDiffLabel = cycleComparisonDiffLabel(second.Length - first.Length)
	comparison.PeriodDiffLabel = cycleComparisonDiffLabel(second.PeriodLength - first.PeriodLength)
	if first.HasOvulation() && second.HasOvulation() {
		comparison.HasOvulationDiff = true
		comparison.OvulationDiffLabel = cycleComparisonDiffLabel(second.OvulationCycleDay - first.OvulationCycleDay)
	}
	if first.HasShift() && second.HasShift() {
		comparison.HasShiftDiff = true
		comparison.ShiftDiffLabel = cycleComparisonDiffLabel(second.FirstHighDay - first.FirstHighDay)
	}
	comparison.Symptoms = buildCycleComparisonSymptoms(first, second, logs, symptomByID, location)
	return comparison, true
}

// buildCycleComparisonSymptoms counts, per symptom, the logged days carrying
// it inside each cycle window, for every symptom either cycle logged. Days
// are narrowed to the owner's symptom catalogue exactly as the last-cycle
// panel narrows them, so a deleted symptom never appears as a bare id.
func buildCycleComparisonSymptoms(first, second *CycleHistoryRowViewData, logs []models.DailyLog, symptomByID map[uint]models.SymptomType, location *time.Location) []CycleComparisonSymptomViewData {
	if len(symptomByID) == 0 {
		return nil
	}
	if location == nil {
		location = time.UTC
	}

	firstEnd := AddCalendarDays(first.Start, first.Length, location)
	secondEnd := AddCalendarDays(second.Start, second.Length, location)
	counts := make(map[uint][2]int)
	for _, logEntry := range logs {
		localDay := CalendarDay(logEntry.Date, location)
		var side int
		switch {
		case !localDay.Before(first.Start) && localDay.Before(firstEnd):
			side = 0
		case !localDay.Before(second.Start) && localDay.Before(secondEnd):
			side = 1
		default:
			continue
		}
		for _, symptomID := range uniqueKnownSymptomIDs(logEntry.SymptomIDs, symptomByID) {
			pair := counts[symptomID]
			pair[side]++
			counts[symptomID] = pair
		}
	}

	items := make([]CycleComparisonSymptomViewData, 0, len(counts))
	for symptomID, pair := range counts {
		symptom := symptomByID[symptomID]
		items = append(items, CycleComparisonSymptomViewData{
			Name:        symptom.Name,
			Icon:        symptom.Icon,
			FirstCount:  pair[0],
			SecondCount: pair[1],
			DiffLabel:   cycleComparisonDiffLabel(pair[1] - pair[0]),
		})
	}
	// Largest movement first, then alphabetically, so the symptom that
	// changed most between the two cycles is the first one read.
	sort.Slice(items, func(i, j int) bool {
		left, right := items[i].SecondCount-items[i].FirstCount, items[j].SecondCount-items[j].FirstCount
		if absInt(left) != absInt(right) {
			return absInt(left) > absInt(right)
		}
		return items[i].Name < items[j].Name
	})
	return items
}

// cycleComparisonDiffLabel prints a difference as a signed number ("+3",
// "-2", "0"). It is a number, not copy, so it is identical in every locale.
func cycleComparisonDiffLabel(diff int) string {
	if diff > 0 {
		return "+" + strconv.Itoa(diff)
	}
	return strconv.Itoa(diff)
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}
