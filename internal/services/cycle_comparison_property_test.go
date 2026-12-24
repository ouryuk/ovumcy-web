package services

import (
	"math/rand"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
	"pgregory.net/rapid"
)

// comparisonCatalogueFixture is the owner's symptom catalogue the generated
// logs draw from. 99 is deliberately absent: a log may tag it, and the
// comparison must ignore it.
var comparisonCatalogueFixture = map[uint]models.SymptomType{
	1: {ID: 1, Name: "cramps"},
	2: {ID: 2, Name: " headache "},
	3: {ID: 3, Name: "bloating"},
}

var comparisonLocations = []*time.Location{
	time.UTC,
	time.FixedZone("east", 13*3600),
	time.FixedZone("west", -9*3600-30*60),
	nil,
}

type comparisonFixture struct {
	entries  []CycleHistoryEntry
	logs     []models.DailyLog
	limit    int
	location *time.Location
}

// comparisonAnchor is the first day the generated history may start on. The
// offsets stay inside 1971..2100 so the civil-day arithmetic has no edge to
// lean on: the property is about the aggregation, not the calendar extremes.
var comparisonAnchor = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

func comparisonEntryGen() *rapid.Generator[CycleHistoryEntry] {
	return rapid.Custom(func(t *rapid.T) CycleHistoryEntry {
		length := rapid.IntRange(5, 60).Draw(t, "length")
		start := comparisonAnchor.AddDate(0, 0, rapid.IntRange(0, 400).Draw(t, "startOffset"))
		entry := CycleHistoryEntry{
			Start:        start,
			End:          start.AddDate(0, 0, length-1),
			Length:       length,
			PeriodLength: rapid.IntRange(0, 10).Draw(t, "periodLength"),
		}
		if rapid.Bool().Draw(t, "hasOvulation") {
			entry.OvulationDate = start.AddDate(0, 0, rapid.IntRange(0, length-1).Draw(t, "ovulationOffset"))
			entry.OvulationEstimated = true
		}
		return entry
	})
}

func comparisonLogGen(dayOffset int) *rapid.Generator[models.DailyLog] {
	return rapid.Custom(func(t *rapid.T) models.DailyLog {
		ids := make([]uint, 0, 3)
		for count := rapid.IntRange(0, 3).Draw(t, "tags"); count > 0; count-- {
			// 1..3 are catalogued; 99 is not and must be dropped.
			if rapid.Bool().Draw(t, "unknown") {
				ids = append(ids, 99)
			} else {
				ids = append(ids, uint(rapid.IntRange(1, 3).Draw(t, "id")))
			}
		}
		return models.DailyLog{
			Date:       comparisonAnchor.AddDate(0, 0, dayOffset),
			SymptomIDs: ids,
		}
	})
}

func comparisonFixtureGen() *rapid.Generator[comparisonFixture] {
	return rapid.Custom(func(t *rapid.T) comparisonFixture {
		entries := rapid.SliceOf(comparisonEntryGen()).Draw(t, "entries")
		// Oldest first, non-overlapping: the order BuildCycleHistory returns.
		sort.Slice(entries, func(i, j int) bool { return entries[i].Start.Before(entries[j].Start) })
		runs := make([]CycleHistoryEntry, 0, len(entries))
		cursor := comparisonAnchor.AddDate(0, 0, -1)
		for _, entry := range entries {
			if entry.End.After(cursor) {
				runs = append(runs, entry)
				cursor = entry.End
			}
		}

		logs := make([]models.DailyLog, 0, 64)
		for offset := -10; offset <= 480; offset++ {
			if rapid.Bool().Draw(t, "logged") {
				logs = append(logs, comparisonLogGen(offset).Draw(t, "log"))
			}
		}
		rand.Shuffle(len(logs), func(i, j int) { logs[i], logs[j] = logs[j], logs[i] })
		return comparisonFixture{
			entries:  runs,
			logs:     logs,
			limit:    rapid.IntRange(-3, CycleComparisonMaxLimit+4).Draw(t, "limit"),
			location: rapid.SampledFrom(comparisonLocations).Draw(t, "location"),
		}
	})
}

func comparisonDayKey(value time.Time) string {
	return value.Format("2006-01-02")
}

func comparisonMedian(values []int) int {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]int(nil), values...)
	sort.Ints(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid] + 1) / 2
}

// TestCompareRecentCyclesProperty pins the rules that must hold for every
// history, every log set, every limit and every timezone: the entries are the
// single source of cycle boundaries, each symptom count is the number of the
// cycle's own logged days carrying the symptom (a day once, unknown IDs
// dropped), the result is deterministic, and the medians and deviation flags
// are a function of the compared values only.
func TestCompareRecentCyclesProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		fixture := comparisonFixtureGen().Draw(t, "fixture")
		got := CompareRecentCycles(fixture.entries, fixture.logs, comparisonCatalogueFixture, fixture.location, fixture.limit)
		if again := CompareRecentCycles(fixture.entries, fixture.logs, comparisonCatalogueFixture, fixture.location, fixture.limit); !reflect.DeepEqual(got, again) {
			t.Fatalf("comparison is not deterministic:\n%+v\n%+v", got, again)
		}

		// An unset (or negative) limit is the default window; above the
		// maximum it is clamped — the published rule, spelled out here.
		wantLimit := fixture.limit
		if wantLimit <= 0 {
			wantLimit = CycleComparisonDefaultLimit
		}
		if wantLimit > CycleComparisonMaxLimit {
			wantLimit = CycleComparisonMaxLimit
		}
		wantCount := len(fixture.entries)
		if wantLimit < wantCount {
			wantCount = wantLimit
		}
		if got.Cycles == nil {
			t.Fatalf("Cycles is nil for %d entries; it must be an empty slice", len(fixture.entries))
		}
		if len(got.Cycles) != wantCount {
			t.Fatalf("compared %d cycles, want the last %d of %d", len(got.Cycles), wantCount, len(fixture.entries))
		}
		first := len(fixture.entries) - wantCount

		lengths := make([]int, 0, wantCount)
		ovulationDays := make([]int, 0, wantCount)
		periodLengths := make([]int, 0, wantCount)
		for index, item := range got.Cycles {
			entry := fixture.entries[first+index]
			if comparisonDayKey(item.Start) != comparisonDayKey(entry.Start) || comparisonDayKey(item.End) != comparisonDayKey(entry.End) || item.Length != entry.Length ||
				item.PeriodLength != entry.PeriodLength || item.OvulationConfirmed != entry.OvulationConfirmed || item.OvulationEstimated != entry.OvulationEstimated {
				t.Fatalf("cycle %d does not copy its history entry:\n got %+v\nwant %+v", index, item, entry)
			}
			if fixture.location != nil && item.Start.Location() != fixture.location {
				t.Fatalf("cycle %d start is in %v, want the owner's %v", index, item.Start.Location(), fixture.location)
			}

			wantOvulationDay := 0
			if !entry.OvulationDate.IsZero() {
				wantOvulationDay = CalendarDaysBetween(entry.Start, entry.OvulationDate) + 1
			}
			if item.OvulationDay != wantOvulationDay {
				t.Fatalf("cycle %d ovulation day = %d, want %d", index, item.OvulationDay, wantOvulationDay)
			}
			lengths = append(lengths, item.Length)
			periodLengths = append(periodLengths, item.PeriodLength)
			if wantOvulationDay > 0 {
				ovulationDays = append(ovulationDays, wantOvulationDay)
			}

			// An independent count off the civil date strings: a log belongs to
			// the cycle when its stored day is within the entry's day range.
			wantCounts := map[uint]int{}
			for _, logEntry := range fixture.logs {
				day := comparisonDayKey(logEntry.Date)
				if day < comparisonDayKey(entry.Start) || day > comparisonDayKey(entry.End) {
					continue
				}
				seen := map[uint]bool{}
				for _, symptomID := range logEntry.SymptomIDs {
					if _, known := comparisonCatalogueFixture[symptomID]; !known {
						continue
					}
					seen[symptomID] = true
				}
				for symptomID := range seen {
					wantCounts[symptomID]++
				}
			}
			if item.SymptomCounts == nil {
				t.Fatalf("cycle %d symptom counts are nil; they must be an empty slice", index)
			}
			if len(item.SymptomCounts) != len(wantCounts) {
				t.Fatalf("cycle %d reports %d symptoms, want %d", index, len(item.SymptomCounts), len(wantCounts))
			}
			for position, count := range item.SymptomCounts {
				if count.Days != wantCounts[count.SymptomID] || count.Days < 1 {
					t.Fatalf("cycle %d symptom %d counted %d days, want %d", index, count.SymptomID, count.Days, wantCounts[count.SymptomID])
				}
				if want, ok := comparisonCatalogueFixture[count.SymptomID]; !ok || count.Name != want.Name {
					t.Fatalf("cycle %d symptom %d is not named from the catalogue: %q", index, count.SymptomID, count.Name)
				}
				if position > 0 && item.SymptomCounts[position-1].SymptomID >= count.SymptomID {
					t.Fatalf("cycle %d symptom counts are not in strict symptom-ID order: %+v", index, item.SymptomCounts)
				}
			}
		}

		if got.MedianLength != comparisonMedian(lengths) || got.MedianOvulationDay != comparisonMedian(ovulationDays) || got.MedianPeriodLength != comparisonMedian(periodLengths) {
			t.Fatalf("medians = %d/%d/%d, want %d/%d/%d",
				got.MedianLength, got.MedianOvulationDay, got.MedianPeriodLength,
				comparisonMedian(lengths), comparisonMedian(ovulationDays), comparisonMedian(periodLengths))
		}
		for index, item := range got.Cycles {
			if item.LengthDeviates != (got.MedianLength > 0 && absInt(item.Length-got.MedianLength) > cycleComparisonDeviationDays) {
				t.Fatalf("cycle %d length deviation = %v", index, item.LengthDeviates)
			}
			if item.OvulationDayDeviates != (got.MedianOvulationDay > 0 && item.OvulationDay > 0 && absInt(item.OvulationDay-got.MedianOvulationDay) > cycleComparisonDeviationDays) {
				t.Fatalf("cycle %d ovulation deviation = %v", index, item.OvulationDayDeviates)
			}
			if item.PeriodLengthDeviates != (got.MedianPeriodLength > 0 && item.PeriodLength > 0 && absInt(item.PeriodLength-got.MedianPeriodLength) > cycleComparisonDeviationDays) {
				t.Fatalf("cycle %d period deviation = %v", index, item.PeriodLengthDeviates)
			}
		}

		// A cycle's own counts do not depend on how many cycles are compared.
		wide := CompareRecentCycles(fixture.entries, fixture.logs, comparisonCatalogueFixture, fixture.location, CycleComparisonMaxLimit)
		offset := len(wide.Cycles) - len(got.Cycles)
		for index := range got.Cycles {
			if !reflect.DeepEqual(wide.Cycles[index+offset].SymptomCounts, got.Cycles[index].SymptomCounts) {
				t.Fatalf("symptom counts of cycle %d change with the limit: %+v vs %+v", index, got.Cycles[index].SymptomCounts, wide.Cycles[index+offset].SymptomCounts)
			}
		}
	})
}

// TestCompareRecentCyclesWithoutCatalogueOrLogsProperty: no catalogue, or no
// logs, or no entries — every cycle then carries an empty, non-nil count list
// and the medians still describe the entries.
func TestCompareRecentCyclesWithoutCatalogueOrLogsProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		fixture := comparisonFixtureGen().Draw(t, "fixture")
		for _, catalogue := range []map[uint]models.SymptomType{nil, {}} {
			for _, logs := range [][]models.DailyLog{nil, fixture.logs} {
				got := CompareRecentCycles(fixture.entries, logs, catalogue, fixture.location, fixture.limit)
				for index, item := range got.Cycles {
					if item.SymptomCounts == nil || len(item.SymptomCounts) != 0 {
						t.Fatalf("cycle %d reports symptoms without a catalogue: %+v", index, item.SymptomCounts)
					}
				}
				if len(got.Cycles) == 0 && (got.MedianLength != 0 || got.MedianOvulationDay != 0 || got.MedianPeriodLength != 0) {
					t.Fatalf("an empty comparison has medians %d/%d/%d", got.MedianLength, got.MedianOvulationDay, got.MedianPeriodLength)
				}
			}
		}
	})
}
