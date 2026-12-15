package services

import (
	"testing"
	"time"

	"pgregory.net/rapid"
)

func drawCycleHistoryEntries(t *rapid.T) []CycleHistoryEntry {
	base := time.Date(2025, time.January, 1, 0, 0, 0, 0, time.UTC)
	n := rapid.IntRange(0, 14).Draw(t, "count")
	entries := make([]CycleHistoryEntry, 0, n)
	cursor := base
	for i := 0; i < n; i++ {
		length := rapid.IntRange(15, 60).Draw(t, "length")
		confirmed := rapid.Bool().Draw(t, "confirmed")
		estimated := rapid.Bool().Draw(t, "estimated")
		entries = append(entries, CycleHistoryEntry{
			Start:              cursor,
			Length:             length,
			OvulationConfirmed: confirmed,
			OvulationEstimated: estimated,
		})
		cursor = cursor.AddDate(0, 0, length)
	}
	return entries
}

// The ovulation counters partition the history, the aggregates stay inside the
// observed range, and the trend is exactly the capped tail in the caller's order.
func TestSummarizeCycleHistoryInvariantsProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		entries := drawCycleHistoryEntries(t)
		summary := SummarizeCycleHistory(entries)

		if summary.Count != len(entries) {
			t.Fatalf("count %d != %d", summary.Count, len(entries))
		}
		if got := summary.BBTConfirmedCount + summary.OvulationEstimatedCount + summary.OvulationUnknownCount; got != summary.Count {
			t.Fatalf("ovulation counters sum to %d, want %d", got, summary.Count)
		}
		wantTrend := len(entries)
		if wantTrend > CycleHistoryTrendWindow {
			wantTrend = CycleHistoryTrendWindow
		}
		if len(summary.Trend) != wantTrend {
			t.Fatalf("trend has %d points, want %d", len(summary.Trend), wantTrend)
		}
		if len(entries) == 0 {
			if summary.Regularity != CycleHistoryRegularityInsufficient || summary.MeanLength != 0 {
				t.Fatalf("empty history must be the zero summary, got %+v", summary)
			}
			return
		}
		for i, point := range summary.Trend {
			src := entries[len(entries)-wantTrend+i]
			if point.Start != src.Start || point.Length != src.Length {
				t.Fatalf("trend point %d is not the tail entry", i)
			}
		}
		if float64(summary.MinLength) > summary.MeanLength || summary.MeanLength > float64(summary.MaxLength) {
			t.Fatalf("mean %v outside [%d, %d]", summary.MeanLength, summary.MinLength, summary.MaxLength)
		}
		last := entries[len(entries)-1]
		if summary.LastStart != last.Start || summary.LastLength != last.Length {
			t.Fatalf("last cycle mismatch")
		}
		if summary.ConfirmedShare < 0 || summary.ConfirmedShare > 1 {
			t.Fatalf("confirmed share %v out of range", summary.ConfirmedShare)
		}
	})
}

// Below the minimum cycle count the label is insufficient whatever the spread;
// at or above it the label only gets worse as the spread grows.
func TestCycleHistoryRegularityProperty(t *testing.T) {
	rank := map[string]int{
		CycleHistoryRegularityRegular:   0,
		CycleHistoryRegularityModerate:  1,
		CycleHistoryRegularityIrregular: 2,
	}
	rapid.Check(t, func(t *rapid.T) {
		count := rapid.IntRange(0, 30).Draw(t, "count")
		low := rapid.Float64Range(0, 10).Draw(t, "low")
		high := low + rapid.Float64Range(0, 10).Draw(t, "delta")
		lowLabel := CycleHistoryRegularity(count, low)
		highLabel := CycleHistoryRegularity(count, high)
		if count < cycleHistoryRegularityMinimumCycles {
			if lowLabel != CycleHistoryRegularityInsufficient || highLabel != CycleHistoryRegularityInsufficient {
				t.Fatalf("count %d must be insufficient, got %q/%q", count, lowLabel, highLabel)
			}
			return
		}
		lowRank, okLow := rank[lowLabel]
		highRank, okHigh := rank[highLabel]
		if !okLow || !okHigh {
			t.Fatalf("unknown label %q/%q", lowLabel, highLabel)
		}
		if highRank < lowRank {
			t.Fatalf("spread %v->%v improved the label %q->%q", low, high, lowLabel, highLabel)
		}
	})
}
