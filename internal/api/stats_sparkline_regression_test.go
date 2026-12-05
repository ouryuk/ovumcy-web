package api

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/ovumcy/ovumcy-web/internal/services"
)

// The Insights sparkline is drawn in the browser from a data attribute the
// service fills, so its service tests (stats_sparkline_test.go) cannot see
// whether the render path carries what they compute: a luteal length
// published as a zero instead of a null would draw a line dropping to the
// axis, and a card that rendered its drawing hook below two cycles would plot
// a dot that reads as a trend. These tests seed real period starts, GET
// /stats, and read the payload back the way the script does.
//
// The assertions name the hooks, never the sentence.

var statsSparklinePayloadPattern = regexp.MustCompile(`data-sparkline='([^']*)'`)

// statsSparklinePayload is the shape of the card's data-sparkline attribute.
type statsSparklinePayload struct {
	Visible      bool `json:"visible"`
	PointCount   int  `json:"pointCount"`
	HasLuteal    bool `json:"hasLuteal"`
	CycleMin     int  `json:"cycleMin"`
	CycleMax     int  `json:"cycleMax"`
	CycleAverage int  `json:"cycleAverage"`
	Points       []struct {
		Label        string `json:"label"`
		CycleLength  int    `json:"cycleLength"`
		LutealLength *int   `json:"lutealLength"`
	} `json:"points"`
}

// extractStatsSparklinePayload entity-decodes and JSON-parses the card's
// data-sparkline attribute, which is what getAttribute + JSON.parse do in
// stats-sparkline.js.
func extractStatsSparklinePayload(rendered string) (statsSparklinePayload, error) {
	matches := statsSparklinePayloadPattern.FindStringSubmatch(rendered)
	if len(matches) != 2 {
		return statsSparklinePayload{}, nil
	}

	payload := statsSparklinePayload{}
	if err := json.Unmarshal([]byte(html.UnescapeString(matches[1])), &payload); err != nil {
		return statsSparklinePayload{}, err
	}
	return payload, nil
}

func TestStatsSparklineCarriesTheCompletedCyclesAndNullLutealGaps(t *testing.T) {
	body := statsBodyForCycleGaps(t, "stats-sparkline-three@example.com", []int{30, 26, 33})

	if !strings.Contains(body, "data-stats-sparkline-card") {
		t.Fatal("expected the sparkline card to render for three completed cycles")
	}
	if !strings.Contains(body, `id="stats-sparkline"`) {
		t.Fatal("expected the card to carry the container the sparkline script draws into")
	}
	if strings.Contains(body, "data-stats-sparkline-minimum") {
		t.Fatal("the minimum-cycles state must not render when the lines are drawable")
	}

	payload, err := extractStatsSparklinePayload(body)
	if err != nil {
		t.Fatalf("read the sparkline payload: %v", err)
	}
	if !payload.Visible || payload.PointCount != 3 || len(payload.Points) != 3 {
		t.Fatalf("expected a visible sparkline of three points, got %+v", payload)
	}
	wantLengths := []int{30, 26, 33}
	for index, want := range wantLengths {
		if payload.Points[index].CycleLength != want {
			t.Errorf("point %d: expected cycle length %d, got %d", index, want, payload.Points[index].CycleLength)
		}
		if payload.Points[index].Label == "" {
			t.Errorf("point %d: expected a start label for the x axis", index)
		}
		// A missing luteal length is a JSON null, never a zero: zero is a
		// value the line would draw at the bottom of the axis.
		if payload.Points[index].LutealLength != nil {
			t.Errorf("point %d: no ovulation was observed, expected a null luteal length, got %d", index, *payload.Points[index].LutealLength)
		}
	}
	if payload.HasLuteal {
		t.Error("no cycle observed ovulation, so the payload must not claim a luteal line")
	}
	if payload.CycleMin != 26 || payload.CycleMax != 33 || payload.CycleAverage != 30 {
		t.Errorf("expected cycle 26 / 33 / 30 (89 days over 3 cycles), got %d / %d / %d", payload.CycleMin, payload.CycleMax, payload.CycleAverage)
	}

	// The text twin under the drawing: without scripting it is the whole card.
	summaryAt := strings.Index(body, `id="stats-sparkline-summary"`)
	if summaryAt < 0 {
		t.Fatal("expected the card to carry its text summary")
	}
}

func TestStatsSparklineStaysOffThePageBelowTwoCompletedCycles(t *testing.T) {
	body := statsBodyForCycleGaps(t, "stats-sparkline-one@example.com", []int{30})

	if !strings.Contains(body, "data-stats-empty-state") {
		t.Fatal("expected the page's empty state for one completed cycle")
	}
	if strings.Contains(body, "data-stats-sparkline-card") {
		t.Fatal("the sparkline card must not render before there is a trend to draw")
	}
	if strings.Contains(body, "data-sparkline=") {
		t.Fatal("no sparkline payload may ship on a page that draws no sparkline")
	}
}

func TestBuildStatsSparklineSummaryNamesAMissingLutealLine(t *testing.T) {
	t.Parallel()

	messages := map[string]string{
		"common.days_short":             "d",
		"stats.sparkline_minimum":       "need two",
		"stats.sparkline_cycle_summary":  "C %d %d %s %d %s.",
		"stats.sparkline_luteal_summary": "L %d %d %s %d %s.",
		"stats.sparkline_luteal_missing":  "no luteal",
	}

	if got := buildStatsSparklineSummary(messages, sparklineForSummary(false)); got != "C 26 33 d 30 d. no luteal" {
		t.Fatalf("a sparkline without an observed luteal length names the gap, got %q", got)
	}
	if got := buildStatsSparklineSummary(messages, sparklineForSummary(true)); got != "C 26 33 d 30 d. L 12 15 d 14 d." {
		t.Fatalf("a sparkline with observed luteal lengths summarises both lines, got %q", got)
	}
	if got := buildStatsSparklineSummary(messages, zeroStatsSparklineForSummary()); got != "need two" {
		t.Fatalf("below the minimum the summary is the minimum-cycles sentence, got %q", got)
	}
	if got := buildStatsSparklineSummary(nil, sparklineForSummary(false)); !strings.HasPrefix(got, "Cycle length: 26 to 33 d, average 30 d.") {
		t.Fatalf("a missing catalogue falls back to the English pattern, got %q", got)
	}
}

// sparklineForSummary is a visible sparkline of the 26 / 33 / 30 summary;
// withLuteal adds the observed 12 / 15 / 14 luteal summary beside it.
func sparklineForSummary(withLuteal bool) services.StatsSparkline {
	sparkline := services.StatsSparkline{
		Visible:      true,
		PointCount:   3,
		CycleMin:     26,
		CycleMax:     33,
		CycleAverage: 30,
	}
	if withLuteal {
		sparkline.HasLuteal = true
		sparkline.LutealMin = 12
		sparkline.LutealMax = 15
		sparkline.LutealAverage = 14
	}
	return sparkline
}

// zeroStatsSparklineForSummary is what the service returns below the
// minimum-cycles threshold: nothing visible, nothing to summarise.
func zeroStatsSparklineForSummary() services.StatsSparkline {
	return services.StatsSparkline{PointCount: 1}
}
