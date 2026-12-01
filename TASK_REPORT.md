# Task report: cycle history on the Insights page

**Branch:** `agent/enhance-ovumcy-cycle-history-page-20261201-0433` (off `main`, clean tree)

## Feature improved

The **cycle-history capability shipped on 2026-11-08** (`GET /api/v1/stats/cycles` + `StatsService.BuildCycleHistory` + the `CycleHistoryEntryResponse` DTO: start date, end date, length in days, ovulation date, confirmed/estimated flag; oldest first; `200 []` when empty; running cycle excluded).

The endpoint published what each completed cycle was, but only to a client that knew the endpoint existed. **Next step 1 of the proposal (`docs/proposals/cycle-history-api.md`) is now closed: the Insights page (`/stats`) renders that same list**, so the page and the API print one shared per-cycle definition instead of two derivations that could drift.

## What changed

- **`internal/api/stats_cycle_history_page.go` (new)** — `statsCycleHistoryRow` and `statsCycleHistoryRows([]CycleHistoryEntryResponse)`, mapping the shipped DTO onto one row per completed cycle: start, end, length, ovulation day (the `*OvulationDate` string or ""), and one of `confirmed`/`estimated`/`none` paired with the catalogue key its wording comes from (`stats.cycle_history_ovulation_confirmed|estimated|unknown`).
- **`internal/api/stats_page_helpers.go`** — `buildStatsPageData` calls `handler.statsService.BuildCycleHistory(ctx, user, now, location)` (same service builder the endpoint uses) after `BuildStatsPageViewData`, maps `newCycleHistoryResponse(history)` into rows, and adds `CycleHistory` + `HasCycleHistory` to the page data map — one extra read of the two-year log window, no schema change, no new endpoint, unchanged API response.
- **`internal/templates/stats.html`** — a new `data-stats-cycle-history` section outside the insights block and immediately before the existing `data-stats-prediction-disclaimer`, gated `{{if and .IsOwner .HasCycleHistory}}`. Oldest first, each row printed with `data-stats-cycle-history-row/-start/-end/-length/-ovulation/-ovulation-state/-ovulation-label/-ovulation-flag` plus `data-stats-cycle-history-heading` and `data-stats-cycle-history-table`, using only committed bundle classes (`card p-4 sm:p-5 space-y-4 reveal chart-table-scroll chart-table chart-table-caption`). Zero completed cycles → no table; the existing empty state is untouched.
- **Locales** — 10 new keys (`stats.cycle_history_title`, `_subtitle`, `_caption`, `_start`, `_end`, `_length`, `_ovulation`, `_ovulation_confirmed`, `_ovulation_estimated`, `_ovulation_unknown`) added to `en`, `de`, `es`, `fr`, `it`, `ru` after `stats.cycle_stack_truncated`; all six files parse and carry exactly the 10 keys (locale parity spec stays green).
- **`internal/api/stats_cycle_history_page_test.go` (new)** — `TestStatsPageRendersTheShippedCycleHistory` (page rows match `fetchCycleHistory` field by field, oldest first, running cycle excluded), `TestStatsPageKeepsTheEmptyStateWithoutCompletedCycles` (empty state intact, no section/table), `TestStatsCycleHistoryRowsCarryTheShippedFlags` (all three mapper branches incl. the `default` branch for patch coverage). New hooks named as exact literals for `dom_attribute_consumers_test.go`.
- **`docs/proposals/cycle-history-api.md`** — item 1 of “Next steps” marked shipped (2026-12-01), additive only; items 2 (per-cycle CSV export) and 3 (cycle-comparison view) untouched.
- **`changelog.d/feat-stats-cycle-history.md`** — `### Added` fragment in the repo's voice.
- **Untouched:** `internal/cli/zz_idzero_test.go`, anything changed in the last 30 days, the endpoint itself, its DTO, its contract tests.

## What this unlocks next

Items 2 and 3 of the same proposal:
1. **Per-cycle CSV export** — reuse the DTO fields (start, end, length, ovulation day + flag) for a one-row-per-cycle CSV for journals and clinician hand-off.
2. **Cycle-comparison view** — side-by-side length, ovulation day, period length, logged symptoms across completed cycles, using the same entries as the single source of truth.

## Effort

One worktree session: recon + the five shipped pieces already existed; this task adds the page, the mapping, six locale updates, four tests, the changelog fragment, the proposal marker, and this report. All layers (service → DTO → handler → template → catalogue → test) are wired; no stubs.
