package api

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/ovumcy/ovumcy-web/internal/services"
)

func (handler *Handler) GetStatsOverview(c fiber.Ctx) error {
	user, ok := currentUser(c)
	if !ok {
		return handler.respondMappedError(c, unauthorizedErrorSpec())
	}

	location := handler.requestLocation(c)
	now := time.Now().In(location)
	stats, logs, err := handler.statsService.BuildOverviewStats(c.Context(), user, now, location)
	if err != nil {
		return handler.respondMappedError(c, statsFetchErrorSpec())
	}

	// The same adapter /stats and the dashboard publish through: this endpoint
	// used to serialize the domain struct, so every date those pages withhold
	// left the instance as JSON (medical safety — suppression is the floor).
	// PublishedOverviewStats additionally resolves a confirmed ovulation day the
	// way the calendar's solid marker and the dashboard's line already do, so a
	// BBT shift that has superseded the model's projection is not the one thing
	// this endpoint still names the old day for.
	today := services.DateAtLocation(now, location)
	published, suppression, confirmed := services.PublishedOverviewStats(user, logs, stats, today, location)

	return c.JSON(newStatsOverviewResponse(published, suppression, confirmed, handler.medicalDisclaimer(c)))
}

// GetCycleHistory publishes the owner's individual completed cycles, oldest
// first. It is the per-cycle counterpart to GetStatsOverview: the aggregate
// endpoint answers the averages, this one answers "what were my last cycles,
// one by one".
//
// The builder reuses the overview's log read and cycle detection, so an empty
// history is an empty array with 200 — not a 404 and not a 500. The only
// fallible step is the repository read, which keeps the existing stats fetch
// error mapping. `?format=csv` returns the same entries as a CSV attachment
// for journals and clinician hand-off (stats_cycle_history_csv.go).
func (handler *Handler) GetCycleHistory(c fiber.Ctx) error {
	user, ok := currentUser(c)
	if !ok {
		return handler.respondMappedError(c, unauthorizedErrorSpec())
	}

	location := handler.requestLocation(c)
	now := time.Now().In(location)
	wantsCSV := c.Query("format") == cycleHistoryCSVFormat
	entries, err := handler.statsService.BuildCycleHistory(c.Context(), user, now, location)
	if err != nil {
		if wantsCSV {
			return handler.failEgress(c, cycleHistoryCSVEgress, statsFetchErrorSpec())
		}
		return handler.respondMappedError(c, statsFetchErrorSpec())
	}

	// Both formats are rendered from the one DTO, so the spreadsheet a
	// clinician receives and the array a client reads cannot disagree.
	if wantsCSV {
		return handler.sendCycleHistoryCSV(c, newCycleHistoryResponse(entries), now)
	}

	return c.JSON(newCycleHistoryResponse(entries))
}

// GetCycleHistorySummary publishes the aggregate reading of the owner's
// completed cycles: count, typical and extreme lengths, the variation band and
// its regularity label, the share of cycles with a confirmed BBT ovulation, the
// trend of the last few cycles and the most recent completed cycle's date.
//
// It is derived from GetCycleHistory's own entry set through the pure
// services.SummarizeCycleHistory fold, so the summary can never describe a
// different set of cycles than /api/v1/stats/cycles lists. An empty history is
// cycle_count 0 with null aggregates and an empty trend array, with 200 — the
// same "empty is an answer, not an error" posture as the per-cycle endpoint.
func (handler *Handler) GetCycleHistorySummary(c fiber.Ctx) error {
	user, ok := currentUser(c)
	if !ok {
		return handler.respondMappedError(c, unauthorizedErrorSpec()) // codecov:ignore -- unreachable: the auth middleware rejects an anonymous request before this handler runs
	}

	location := handler.requestLocation(c)
	now := time.Now().In(location)
	summary, err := handler.statsService.BuildCycleHistorySummary(c.Context(), user, now, location)
	if err != nil {
		return handler.respondMappedError(c, statsFetchErrorSpec())
	}

	return c.JSON(newCycleHistorySummaryResponse(summary))
}

// GetCycleComparison publishes the owner's last completed cycles side by side
// — length, ovulation day, period length and logged symptom counts per cycle,
// each measured against the median of the compared cycles.
//
// It is the same BuildCycleHistory result /api/v1/stats/cycles lists, read
// through services.CompareRecentCycles, so the comparison can never describe a
// cycle the history does not. `?limit=N` selects how many of the most recent
// cycles are compared; an unset or invalid limit is the default and a large
// one is clamped, so the parameter never turns the read into an error.
func (handler *Handler) GetCycleComparison(c fiber.Ctx) error {
	user, ok := currentUser(c)
	if !ok {
		return handler.respondMappedError(c, unauthorizedErrorSpec()) // codecov:ignore -- unreachable: the auth middleware rejects an anonymous request before this handler runs
	}

	location := handler.requestLocation(c)
	now := time.Now().In(location)
	comparison, err := handler.statsService.BuildCycleComparison(c.Context(), user, now, location, parseCycleComparisonLimit(c))
	if err != nil {
		return handler.respondMappedError(c, statsFetchErrorSpec())
	}

	return c.JSON(newCycleComparisonResponse(comparison))
}
