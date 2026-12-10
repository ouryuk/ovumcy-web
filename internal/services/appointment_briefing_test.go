package services

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
	"pgregory.net/rapid"
)

// briefingDay parses a calendar day for the briefing tests.
func briefingDay(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.ParseInLocation("2006-01-02", value, time.UTC)
	if err != nil {
		t.Fatalf("parse %q: %v", value, err)
	}
	return parsed
}

func TestBuildBriefingSummaryCountsDistinctLoggedDaysPerSymptom(t *testing.T) {
	days := &stubExportDayReader{logs: []models.DailyLog{
		// Cramps on two days, custom on one, an unknown id ignored, and a
		// built-in repeated inside one day's entry list counted once.
		{Date: briefingDay(t, "2026-05-01"), SymptomIDs: []uint{1, 2}},
		{Date: briefingDay(t, "2026-05-02"), SymptomIDs: []uint{1, 1, 99}},
		{Date: briefingDay(t, "2026-05-03"), SymptomIDs: []uint{}},
	}}
	symptoms := &stubExportSymptomReader{symptoms: []models.SymptomType{
		{ID: 1, Name: "Cramps"},
		{ID: 2, Name: "Custom Symptom"},
	}}
	service := NewExportService(days, symptoms)

	summary, frequency, err := service.BuildBriefingSummary(context.Background(), 1, nil, nil, time.UTC)
	if err != nil {
		t.Fatalf("BuildBriefingSummary() unexpected error: %v", err)
	}
	if !summary.HasData || summary.TotalEntries != 3 || summary.DateFrom != "2026-05-01" || summary.DateTo != "2026-05-03" {
		t.Fatalf("summary = %+v, want 3 entries over 2026-05-01..2026-05-03", summary)
	}

	want := []BriefingSymptomCount{{Name: "cramps", Count: 2}, {Name: "Custom Symptom", Count: 1}}
	if len(frequency) != len(want) {
		t.Fatalf("frequency = %+v, want %+v", frequency, want)
	}
	for index, entry := range want {
		if frequency[index] != entry {
			t.Fatalf("frequency[%d] = %+v, want %+v", index, frequency[index], entry)
		}
	}
}

func TestBuildBriefingSummaryOrdersByCountThenName(t *testing.T) {
	days := &stubExportDayReader{logs: []models.DailyLog{
		{Date: briefingDay(t, "2026-05-01"), SymptomIDs: []uint{1, 2, 3}},
		{Date: briefingDay(t, "2026-05-02"), SymptomIDs: []uint{2, 3}},
		{Date: briefingDay(t, "2026-05-03"), SymptomIDs: []uint{3}},
	}}
	symptoms := &stubExportSymptomReader{symptoms: []models.SymptomType{
		{ID: 1, Name: "Acne"},
		{ID: 2, Name: "Zeta Custom"},
		{ID: 3, Name: "Cramps"},
	}}
	service := NewExportService(days, symptoms)

	_, frequency, err := service.BuildBriefingSummary(context.Background(), 1, nil, nil, time.UTC)
	if err != nil {
		t.Fatalf("BuildBriefingSummary() unexpected error: %v", err)
	}

	want := []BriefingSymptomCount{
		{Name: "cramps", Count: 3},
		{Name: "Zeta Custom", Count: 2},
		{Name: "acne", Count: 1},
	}
	for index, entry := range want {
		if frequency[index] != entry {
			t.Fatalf("frequency[%d] = %+v, want %+v", index, frequency[index], entry)
		}
	}
}

func TestBuildBriefingSummaryPropagatesTheReadFailure(t *testing.T) {
	readFailed := errors.New("read failed")
	days := &stubExportDayReader{err: readFailed}
	symptoms := &stubExportSymptomReader{}
	service := NewExportService(days, symptoms)

	if _, _, err := service.BuildBriefingSummary(context.Background(), 1, nil, nil, time.UTC); !errors.Is(err, readFailed) {
		t.Fatalf("BuildBriefingSummary() error = %v, want the read failure", err)
	}
}

// A cycle is kept exactly when at least one of its calendar days falls inside
// the inclusive range, and kept cycles stay in their original order.
func TestFilterBriefingCyclesKeepsExactlyTheOverlappingCycles(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	rapid.Check(t, func(t *rapid.T) {
		first := rapid.IntRange(0, 200).Draw(t, "from")
		last := first + rapid.IntRange(0, 90).Draw(t, "span")
		from, to := base.AddDate(0, 0, first), base.AddDate(0, 0, last)

		var entries, want []CycleHistoryEntry
		for _, offset := range rapid.SliceOfN(rapid.IntRange(0, 300), 0, 8).Draw(t, "starts") {
			length := rapid.IntRange(1, 60).Draw(t, "length")
			entry := CycleHistoryEntry{Start: base.AddDate(0, 0, offset), End: base.AddDate(0, 0, offset+length-1), Length: length}
			entries = append(entries, entry)
			for day := offset; day < offset+length; day++ {
				if day >= first && day <= last {
					want = append(want, entry)
					break
				}
			}
		}

		got := FilterBriefingCycles(entries, &from, &to, time.UTC)
		if !slices.Equal(got, want) {
			t.Fatalf("filtered %v..%v = %+v, want %+v", from, to, got, want)
		}
	})
}

func TestFilterBriefingCyclesWithNoBoundsKeepsEverything(t *testing.T) {
	entries := []CycleHistoryEntry{
		{Start: briefingDay(t, "2026-01-01"), End: briefingDay(t, "2026-01-28")},
		{Start: briefingDay(t, "2026-01-29"), End: briefingDay(t, "2026-02-25")},
	}
	got := FilterBriefingCycles(entries, nil, nil, time.UTC)
	if len(got) != 2 {
		t.Fatalf("unbounded filter = %d entries, want all of them", len(got))
	}

	if empty := FilterBriefingCycles(nil, nil, nil, time.UTC); len(empty) != 0 || empty == nil {
		t.Fatalf("filter over no entries = %+v, want an empty non-nil slice", empty)
	}
}
