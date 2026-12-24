package api

import (
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/ovumcy/ovumcy-web/internal/services"
)

// CycleComparisonResponse is the published shape of
// GET /api/v1/stats/cycles/compare: the last few completed cycles side by
// side, with the medians a client measures them against.
//
// Dates are calendar days (YYYY-MM-DD) in the owner's timezone, like every
// other stats date. ovulation_day is the cycle day (1 = the cycle's first
// day) and null when the cycle has no placed ovulation; the confirmed and
// estimated flags keep the meaning they have on /api/v1/stats/cycles. The
// *_deviates flags say the value sits more than a fixed margin from the
// median of the compared cycles — a reading aid, never a finding.
//
// Every nullable field is present in every response: an empty history is the
// populated shape with empty arrays and null medians, so a client never tells
// "no cycles" from "unknown field".
type CycleComparisonResponse struct {
	Cycles             []CycleComparisonEntryResponse `json:"cycles"`
	MedianLengthDays   *int                           `json:"median_length_days"`
	MedianOvulationDay *int                           `json:"median_ovulation_day"`
	MedianPeriodLength *int                           `json:"median_period_length_days"`
	Limit              int                            `json:"limit"`
}

type CycleComparisonEntryResponse struct {
	StartDate            string                      `json:"start_date"`
	EndDate              string                      `json:"end_date"`
	LengthDays           int                         `json:"length_days"`
	OvulationDay         *int                        `json:"ovulation_day"`
	OvulationConfirmed   bool                        `json:"ovulation_confirmed"`
	OvulationEstimated   bool                        `json:"ovulation_estimated"`
	PeriodLengthDays     int                         `json:"period_length_days"`
	SymptomCounts        []CycleSymptomCountResponse `json:"symptom_counts"`
	LengthDeviates       bool                        `json:"length_deviates"`
	OvulationDayDeviates bool                        `json:"ovulation_day_deviates"`
	PeriodLengthDeviates bool                        `json:"period_length_deviates"`
}

// CycleSymptomCountResponse is the number of days of one compared cycle on
// which the owner's symptom was logged.
type CycleSymptomCountResponse struct {
	SymptomID uint   `json:"symptom_id"`
	Name      string `json:"name"`
	Days      int    `json:"days"`
}

// cycleComparisonLimitQuery is the only parameter the endpoint reads.
const cycleComparisonLimitQuery = "limit"

// parseCycleComparisonLimit reads ?limit. An absent, unparseable, zero or
// negative value is the default window and anything above the maximum is
// clamped, so the endpoint never fails on the parameter.
func parseCycleComparisonLimit(c fiber.Ctx) int {
	raw := c.Query(cycleComparisonLimitQuery)
	if raw == "" {
		return services.CycleComparisonDefaultLimit
	}
	limit, err := strconv.Atoi(raw)
	if err != nil {
		return services.CycleComparisonDefaultLimit
	}
	if limit <= 0 {
		return services.CycleComparisonDefaultLimit
	}
	if limit > services.CycleComparisonMaxLimit {
		return services.CycleComparisonMaxLimit
	}
	return limit
}

// newCycleComparisonResponse maps the service comparison onto the wire. The
// arrays are never nil and the limit reported is the one the service applied.
func newCycleComparisonResponse(comparison services.CycleComparison) CycleComparisonResponse {
	response := CycleComparisonResponse{
		Cycles: make([]CycleComparisonEntryResponse, 0, len(comparison.Cycles)),
		Limit:  comparison.Limit,
	}
	if comparison.MedianLength > 0 {
		median := comparison.MedianLength
		response.MedianLengthDays = &median
	}
	if comparison.MedianOvulationDay > 0 {
		median := comparison.MedianOvulationDay
		response.MedianOvulationDay = &median
	}
	if comparison.MedianPeriodLength > 0 {
		median := comparison.MedianPeriodLength
		response.MedianPeriodLength = &median
	}

	for _, cycle := range comparison.Cycles {
		response.Cycles = append(response.Cycles, newCycleComparisonEntryResponse(cycle))
	}
	return response
}

func newCycleComparisonEntryResponse(cycle services.CycleComparisonEntry) CycleComparisonEntryResponse {
	entry := CycleComparisonEntryResponse{
		StartDate:            cycle.Start.Format(statsOverviewDateLayout),
		EndDate:              cycle.End.Format(statsOverviewDateLayout),
		LengthDays:           cycle.Length,
		OvulationConfirmed:   cycle.OvulationConfirmed,
		OvulationEstimated:   cycle.OvulationEstimated,
		PeriodLengthDays:     cycle.PeriodLength,
		SymptomCounts:        make([]CycleSymptomCountResponse, 0, len(cycle.SymptomCounts)),
		LengthDeviates:       cycle.LengthDeviates,
		OvulationDayDeviates: cycle.OvulationDayDeviates,
		PeriodLengthDeviates: cycle.PeriodLengthDeviates,
	}
	if cycle.OvulationDay > 0 {
		day := cycle.OvulationDay
		entry.OvulationDay = &day
	}
	for _, count := range cycle.SymptomCounts {
		entry.SymptomCounts = append(entry.SymptomCounts, CycleSymptomCountResponse{
			SymptomID: count.SymptomID,
			Name:      count.Name,
			Days:      count.Days,
		})
	}
	return entry
}
