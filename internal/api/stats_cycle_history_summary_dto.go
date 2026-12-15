package api

import (
	"github.com/ovumcy/ovumcy-web/internal/services"
)

// CycleHistorySummaryResponse is the published shape of
// GET /api/v1/stats/cycles/summary: the aggregate reading of the same
// completed cycles the per-cycle endpoint lists.
//
// Dates are calendar days (YYYY-MM-DD) like every other stats date — a cycle is
// a day range, not a moment. Every aggregate is null when the history is empty
// (cycle_count 0) rather than dropped or sent as a sentinel: a client
// distinguishes "no completed cycles yet" from "a cycle of length 0" by the
// presence of the field, and the field SET never changes between an empty and a
// populated response (no null-vs-missing drift).
//
// mean_length_days is float64 because a mean of integer lengths is not
// generally an integer; median/min/max are whole days, since each names an
// observed (or interpolated, for the median) day count. length_std_dev_days is
// the variation band and regularity its label — see the services package for
// the divisor and threshold decisions.
//
// bbt_confirmed_cycles, ovulation_estimated_cycles and ovulation_unknown_cycles
// always add up to cycle_count, and confirmed_share is bbt_confirmed_cycles /
// cycle_count.
type CycleHistorySummaryResponse struct {
	CycleCount       int      `json:"cycle_count"`
	MeanLengthDays   *float64 `json:"mean_length_days"`
	MedianLengthDays *int     `json:"median_length_days"`
	MinLengthDays    *int     `json:"min_length_days"`
	MaxLengthDays    *int     `json:"max_length_days"`
	LengthStdDevDays *float64 `json:"length_std_dev_days"`
	Regularity       string   `json:"regularity"`

	BBTConfirmedCycles       int      `json:"bbt_confirmed_cycles"`
	OvulationEstimatedCycles int      `json:"ovulation_estimated_cycles"`
	OvulationUnknownCycles   int      `json:"ovulation_unknown_cycles"`
	ConfirmedShare           *float64 `json:"confirmed_share"`

	LastCycleStartDate  *string                          `json:"last_cycle_start_date"`
	LastCycleLengthDays *int                             `json:"last_cycle_length_days"`
	TrendCycles         []CycleHistoryTrendPointResponse `json:"trend_cycles"`
}

// CycleHistoryTrendPointResponse is one point of the summary's trend series:
// the completed cycle's start day and length, oldest first. No ovulation field
// appears here — the per-cycle endpoint owns that detail; the summary's trend is
// the length series a client draws.
type CycleHistoryTrendPointResponse struct {
	StartDate  string `json:"start_date"`
	LengthDays int    `json:"length_days"`
}

// newCycleHistorySummaryResponse maps the service summary onto the wire. Every
// nullable field is computed here so the empty-history response is exactly the
// populated one with null aggregates and an empty trend array — never a missing
// key and never a null array.
func newCycleHistorySummaryResponse(summary services.CycleHistorySummary) CycleHistorySummaryResponse {
	response := CycleHistorySummaryResponse{
		CycleCount:               summary.Count,
		Regularity:               summary.Regularity,
		BBTConfirmedCycles:       summary.BBTConfirmedCount,
		OvulationEstimatedCycles: summary.OvulationEstimatedCount,
		OvulationUnknownCycles:   summary.OvulationUnknownCount,
		TrendCycles:              make([]CycleHistoryTrendPointResponse, 0, len(summary.Trend)),
	}
	if summary.Count > 0 {
		mean := summary.MeanLength
		median := summary.MedianLength
		minimum := summary.MinLength
		maximum := summary.MaxLength
		stdDev := summary.StdDevLength
		share := summary.ConfirmedShare
		lastLength := summary.LastLength
		response.MeanLengthDays = &mean
		response.MedianLengthDays = &median
		response.MinLengthDays = &minimum
		response.MaxLengthDays = &maximum
		response.LengthStdDevDays = &stdDev
		response.ConfirmedShare = &share
		response.LastCycleLengthDays = &lastLength
		response.LastCycleStartDate = statsOverviewDate(summary.LastStart)
	}

	for _, point := range summary.Trend {
		response.TrendCycles = append(response.TrendCycles, CycleHistoryTrendPointResponse{
			StartDate:  point.Start.Format(statsOverviewDateLayout),
			LengthDays: point.Length,
		})
	}

	return response
}
