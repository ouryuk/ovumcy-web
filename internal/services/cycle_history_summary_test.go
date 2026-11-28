package services

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// summaryEntries builds oldest-first entries from a list of (start, length)
// pairs using cumulative day offsets, so the fixtures read as the length series
// the summary publishes.
func summaryEntries(lengths []int, confirmed []bool, estimated []bool) []CycleHistoryEntry {
	anchor, err := time.ParseInLocation("2006-01-02", "2025-01-01", time.UTC)
	if err != nil {
		panic(err)
	}
	entries := make([]CycleHistoryEntry, 0, len(lengths))
	offset := 0
	for index, length := range lengths {
		start := anchor.AddDate(0, 0, offset)
		confirmedFlag := index < len(confirmed) && confirmed[index]
		estimatedFlag := index < len(estimated) && estimated[index]
		entries = append(entries, CycleHistoryEntry{
			Start:              start,
			End:                start.AddDate(0, 0, length-1),
			Length:             length,
			OvulationConfirmed: confirmedFlag,
			OvulationEstimated: estimatedFlag,
		})
		offset += length
	}
	return entries
}

func TestSummarizeCycleHistoryEmptyHistoryHasZeroCountAndZeroAggregates(t *testing.T) {
	for _, entries := range [][]CycleHistoryEntry{nil, {}} {
		summary := SummarizeCycleHistory(entries)
		if summary.Count != 0 {
			t.Fatalf("Count = %d, want 0 for an empty history", summary.Count)
		}
		if summary.MeanLength != 0 || summary.MedianLength != 0 || summary.MinLength != 0 || summary.MaxLength != 0 {
			t.Fatalf("length aggregates are not zero for an empty history: %+v", summary)
		}
		if summary.StdDevLength != 0 || summary.Regularity != CycleHistoryRegularityInsufficient {
			t.Fatalf("variation band = %v/%q, want zero/insufficient_data", summary.StdDevLength, summary.Regularity)
		}
		if summary.BBTConfirmedCount != 0 || summary.OvulationEstimatedCount != 0 || summary.OvulationUnknownCount != 0 || summary.ConfirmedShare != 0 {
			t.Fatalf("ovulation counters are not zero for an empty history: %+v", summary)
		}
		if summary.Trend == nil {
			t.Fatal("Trend is nil for an empty history; it must be an empty slice so the API publishes []")
		}
		if len(summary.Trend) != 0 {
			t.Fatalf("Trend has %d points for an empty history", len(summary.Trend))
		}
		if !summary.LastStart.IsZero() || summary.LastLength != 0 {
			t.Fatalf("LastStart/LastLength = %v/%d, want zero for an empty history", summary.LastStart, summary.LastLength)
		}
	}
}

func TestSummarizeCycleHistoryCases(t *testing.T) {
	// Expected sample stddev values are asserted through the same stddevInts
	// the overview uses, so the test pins the DIVISOR (n-1) by comparing against
	// the population value it must not equal.
	cases := []struct {
		name string
		// lengths is the completed-cycle series, oldest first; confirmed and
		// estimated are per-index flag lists, shorter than lengths when the
		// trailing cycles carry no ovulation flag.
		lengths   []int
		confirmed []bool
		estimated []bool

		wantCount  int
		wantMean   float64
		wantMedian int
		wantMin    int
		wantMax    int
		wantStdDev float64
		wantLabel  string

		wantConfirmed int
		wantEstimated int
		wantUnknown   int
		wantLast      int
		wantTrendLen  int
	}{
		{
			name:       "one cycle",
			lengths:    []int{28},
			estimated:  []bool{true},
			wantCount:  1,
			wantMean:   28,
			wantMedian: 28,
			wantMin:    28,
			wantMax:    28,
			wantStdDev: 0,
			// One cycle is below the regularity floor.
			wantLabel:     CycleHistoryRegularityInsufficient,
			wantEstimated: 1,
			wantLast:      28,
			wantTrendLen:  1,
		},
		{
			name:      "even count takes the mean of the two middle lengths",
			lengths:   []int{27, 28, 29, 30},
			wantCount: 4,
			wantMean:  averageInts([]int{27, 28, 29, 30}),
			// (28+29)/2 rounds half up to 29, the same rounding medianInt uses.
			wantMedian:   29,
			wantMin:      27,
			wantMax:      30,
			wantStdDev:   stddevInts([]int{27, 28, 29, 30}),
			wantLabel:    CycleHistoryRegularityModerate,
			wantUnknown:  4,
			wantLast:     30,
			wantTrendLen: 4,
		},
		{
			name:         "steady regular history",
			lengths:      []int{28, 29, 28, 28, 29},
			wantCount:    5,
			wantMean:     averageInts([]int{28, 29, 28, 28, 29}),
			wantMedian:   28,
			wantMin:      28,
			wantMax:      29,
			wantStdDev:   stddevInts([]int{28, 29, 28, 28, 29}),
			wantLabel:    CycleHistoryRegularityRegular,
			wantUnknown:  5,
			wantLast:     29,
			wantTrendLen: 5,
		},
		{
			name: "one long outlier widens the band past the regular ceiling",
			// The same history with the last cycle at 28 would be regular; the
			// 45-day cycle is the only thing that moves the label, which the
			// assertion below checks against the baseline.
			lengths:    []int{28, 28, 28, 28, 45},
			wantCount:  5,
			wantMean:   averageInts([]int{28, 28, 28, 28, 45}),
			wantMedian: 28,
			wantMin:    28,
			wantMax:    45,
			wantStdDev: stddevInts([]int{28, 28, 28, 28, 45}),
			// The outlier must move the label out of "regular" — and it lands
			// in "irregular", not merely "moderately".
			wantLabel:    CycleHistoryRegularityIrregular,
			wantUnknown:  5,
			wantLast:     45,
			wantTrendLen: 5,
		},
		{
			name:          "mixed confirmed and estimated ovulation",
			lengths:       []int{28, 28, 28},
			confirmed:     []bool{true, false, true},
			estimated:     []bool{false, true, false},
			wantCount:     3,
			wantMean:      averageInts([]int{28, 28, 28}),
			wantMedian:    28,
			wantMin:       28,
			wantMax:       28,
			wantStdDev:    0,
			wantLabel:     CycleHistoryRegularityRegular,
			wantConfirmed: 2,
			wantEstimated: 1,
			wantLast:      28,
			wantTrendLen:  3,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entries := summaryEntries(tc.lengths, tc.confirmed, tc.estimated)
			summary := SummarizeCycleHistory(entries)

			if summary.Count != tc.wantCount {
				t.Fatalf("Count = %d, want %d", summary.Count, tc.wantCount)
			}
			if math.Abs(summary.MeanLength-tc.wantMean) > 1e-9 {
				t.Fatalf("MeanLength = %v, want %v", summary.MeanLength, tc.wantMean)
			}
			if summary.MedianLength != tc.wantMedian {
				t.Fatalf("MedianLength = %d, want %d", summary.MedianLength, tc.wantMedian)
			}
			if summary.MinLength != tc.wantMin || summary.MaxLength != tc.wantMax {
				t.Fatalf("length range = [%d, %d], want [%d, %d]", summary.MinLength, summary.MaxLength, tc.wantMin, tc.wantMax)
			}
			if math.Abs(summary.StdDevLength-tc.wantStdDev) > 1e-9 {
				t.Fatalf("StdDevLength = %v, want %v", summary.StdDevLength, tc.wantStdDev)
			}
			if summary.Regularity != tc.wantLabel {
				t.Fatalf("Regularity = %q, want %q (stddev %v)", summary.Regularity, tc.wantLabel, summary.StdDevLength)
			}
			if tc.wantLabel == CycleHistoryRegularityIrregular {
				baseline := make([]int, len(tc.lengths))
				copy(baseline, tc.lengths)
				baseline[len(baseline)-1] = tc.lengths[0]
				if got := CycleHistoryRegularity(tc.wantCount, cycleHistoryLengthStdDev(baseline)); got != CycleHistoryRegularityRegular {
					t.Fatalf("the fixture does not isolate the outlier: without it the label is %q, not regular", got)
				}
			}
			if summary.BBTConfirmedCount != tc.wantConfirmed {
				t.Fatalf("BBTConfirmedCount = %d, want %d", summary.BBTConfirmedCount, tc.wantConfirmed)
			}
			if summary.OvulationEstimatedCount != tc.wantEstimated {
				t.Fatalf("OvulationEstimatedCount = %d, want %d", summary.OvulationEstimatedCount, tc.wantEstimated)
			}
			if summary.OvulationUnknownCount != tc.wantUnknown {
				t.Fatalf("OvulationUnknownCount = %d, want %d", summary.OvulationUnknownCount, tc.wantUnknown)
			}
			if sum := summary.BBTConfirmedCount + summary.OvulationEstimatedCount + summary.OvulationUnknownCount; sum != summary.Count {
				t.Fatalf("ovulation counters sum to %d, want Count %d", sum, summary.Count)
			}
			wantShare := float64(tc.wantConfirmed) / float64(tc.wantCount)
			if math.Abs(summary.ConfirmedShare-wantShare) > 1e-9 {
				t.Fatalf("ConfirmedShare = %v, want %v", summary.ConfirmedShare, wantShare)
			}
			if summary.LastLength != tc.wantLast {
				t.Fatalf("LastLength = %d, want %d", summary.LastLength, tc.wantLast)
			}
			if !summary.LastStart.Equal(entries[len(entries)-1].Start) {
				t.Fatalf("LastStart = %v, want the final entry's start %v", summary.LastStart, entries[len(entries)-1].Start)
			}
			if len(summary.Trend) != tc.wantTrendLen {
				t.Fatalf("Trend has %d points, want %d", len(summary.Trend), tc.wantTrendLen)
			}
			for index, point := range summary.Trend {
				if point.Length != tc.lengths[index] {
					t.Fatalf("Trend[%d].Length = %d, want %d (oldest first)", index, point.Length, tc.lengths[index])
				}
				if !point.Start.Equal(entries[index].Start) {
					t.Fatalf("Trend[%d].Start = %v, want %v", index, point.Start, entries[index].Start)
				}
			}
		})
	}
}

func TestSummarizeCycleHistoryTrendKeepsOnlyTheLastWindowOldestFirst(t *testing.T) {
	lengths := []int{28, 28, 28, 28, 28, 28, 28, 28, 28, 28}
	entries := summaryEntries(lengths, nil, nil)
	summary := SummarizeCycleHistory(entries)

	if len(summary.Trend) != CycleHistoryTrendWindow {
		t.Fatalf("Trend has %d points, want the %d-cycle window", len(summary.Trend), CycleHistoryTrendWindow)
	}
	wantFirst := entries[len(entries)-CycleHistoryTrendWindow]
	if !summary.Trend[0].Start.Equal(wantFirst.Start) {
		t.Fatalf("Trend[0].Start = %v, want the oldest cycle of the window %v", summary.Trend[0].Start, wantFirst.Start)
	}
	if !summary.Trend[len(summary.Trend)-1].Start.Equal(entries[len(entries)-1].Start) {
		t.Fatal("the trend's last point must be the most recent completed cycle")
	}
}

// TestCycleHistoryLengthStdDevUsesTheSampleDivisor pins the divisor DESIGN CALL:
// the n-1 formula, agreeing with the overview's stddevInts and disagreeing with
// the population formula on the same data.
func TestCycleHistoryLengthStdDevUsesTheSampleDivisor(t *testing.T) {
	lengths := []int{28, 28, 28, 28, 45}
	mean := averageInts(lengths)
	var squared float64
	for _, length := range lengths {
		diff := float64(length) - mean
		squared += diff * diff
	}
	sample := math.Sqrt(squared / float64(len(lengths)-1))
	population := math.Sqrt(squared / float64(len(lengths)))

	got := cycleHistoryLengthStdDev(lengths)
	if math.Abs(got-sample) > 1e-9 {
		t.Fatalf("cycleHistoryLengthStdDev = %v, want the sample (n-1) value %v", got, sample)
	}
	if math.Abs(got-population) <= 1e-9 {
		t.Fatalf("cycleHistoryLengthStdDev = %v equals the population (n) value; the design call is the sample divisor", got)
	}

	// Fewer than two values has undefined spread: 0, and the label says why.
	if got := cycleHistoryLengthStdDev([]int{28}); got != 0 {
		t.Fatalf("stddev of one value = %v, want 0", got)
	}
	if got := cycleHistoryLengthStdDev(nil); got != 0 {
		t.Fatalf("stddev of no values = %v, want 0", got)
	}
}

// TestCycleHistoryRegularityThresholds pins the documented bands and the floor
// that turns the label into insufficient_data below three completed cycles.
func TestCycleHistoryRegularityThresholds(t *testing.T) {
	cases := []struct {
		count  int
		stdDev float64
		want   string
	}{
		{count: 0, stdDev: 0, want: CycleHistoryRegularityInsufficient},
		{count: 1, stdDev: 0, want: CycleHistoryRegularityInsufficient},
		{count: 2, stdDev: 9.5, want: CycleHistoryRegularityInsufficient},
		{count: 3, stdDev: 0, want: CycleHistoryRegularityRegular},
		{count: 3, stdDev: 1.99, want: CycleHistoryRegularityRegular},
		{count: 3, stdDev: 2.0, want: CycleHistoryRegularityModerate},
		{count: 3, stdDev: 3.49, want: CycleHistoryRegularityModerate},
		{count: 3, stdDev: 3.5, want: CycleHistoryRegularityIrregular},
		{count: 8, stdDev: 6.2, want: CycleHistoryRegularityIrregular},
	}
	for _, tc := range cases {
		if got := CycleHistoryRegularity(tc.count, tc.stdDev); got != tc.want {
			t.Fatalf("CycleHistoryRegularity(%d, %v) = %q, want %q", tc.count, tc.stdDev, got, tc.want)
		}
	}
}

func TestSummarizeCycleHistoryDoesNotMutateTheEntries(t *testing.T) {
	entries := summaryEntries([]int{30, 25, 31}, []bool{true}, []bool{false, true})
	before := make([]CycleHistoryEntry, len(entries))
	copy(before, entries)

	_ = SummarizeCycleHistory(entries)

	for index := range entries {
		if entries[index] != before[index] {
			t.Fatalf("entry %d changed from %+v to %+v", index, before[index], entries[index])
		}
	}
}

// TestBuildCycleHistorySummaryMatchesBuildCycleHistory guards the layer
// boundary: the summary is a fold over the per-cycle endpoint's own entries, so
// for identical logs the two must describe the same cycles and the summary's
// count must equal the published list length.
func TestBuildCycleHistorySummaryMatchesBuildCycleHistory(t *testing.T) {
	ownerID := uint(17)
	logs := []models.DailyLog{
		cycleHistoryLog(t, "2025-11-03", ownerID, true, true),
		cycleHistoryLog(t, "2025-12-02", ownerID, true, true), // 29 days
		cycleHistoryLog(t, "2026-01-01", ownerID, true, true), // 30 days
		cycleHistoryLog(t, "2026-01-29", ownerID, true, true), // 28 days
	}
	service := NewStatsService(&stubStatsDayReader{logsForRange: logs}, &stubStatsSymptomReader{})
	now := mustParseStatsServiceDay(t, "2026-02-10")

	entries, err := service.BuildCycleHistory(context.Background(), cycleHistoryOwner(ownerID, false), now, time.UTC)
	if err != nil {
		t.Fatalf("BuildCycleHistory: %v", err)
	}
	summary, err := service.BuildCycleHistorySummary(context.Background(), cycleHistoryOwner(ownerID, false), now, time.UTC)
	if err != nil {
		t.Fatalf("BuildCycleHistorySummary: %v", err)
	}

	if summary.Count != len(entries) {
		t.Fatalf("summary count %d disagrees with the %d published entries", summary.Count, len(entries))
	}
	if !summary.LastStart.Equal(entries[len(entries)-1].Start) {
		t.Fatalf("summary last start %v disagrees with the last entry %v", summary.LastStart, entries[len(entries)-1].Start)
	}
	if summary.MinLength != 28 || summary.MaxLength != 30 {
		t.Fatalf("summary range [%d, %d], want [28, 30]", summary.MinLength, summary.MaxLength)
	}
	// The last completed cycle is the 2026-01-29 one, still running at now.
	if summary.LastLength != 28 {
		t.Fatalf("last completed length = %d, want 28", summary.LastLength)
	}
}

func TestBuildCycleHistorySummaryPassesThroughRepositoryErrors(t *testing.T) {
	service := NewStatsService(&stubStatsDayReader{rangeErr: errors.New("database down")}, &stubStatsSymptomReader{})
	now := mustParseStatsServiceDay(t, "2026-04-01")

	summary, err := service.BuildCycleHistorySummary(context.Background(), cycleHistoryOwner(3, false), now, time.UTC)
	if err == nil {
		t.Fatal("expected the repository error to be returned")
	}
	if summary.Trend == nil {
		t.Fatal("the error path left Trend nil; the API would publish null")
	}
	if summary.Count != 0 {
		t.Fatalf("error path returned count %d, want 0", summary.Count)
	}
}
