# Cycle history summary — `GET /api/v1/stats/cycles/summary`

Branch: `agent/feature-ovumcy-cyclesummary-20261128-1517` · Commit: `fb30d06c`

## Why

The shipped endpoint (`GET /api/v1/stats/cycles`, scout-ovumcy-cycle-history, 2026-11-08) answers
*"what were my cycles, one by one"*. It is the right primitive and it is untouched here. But the
questions an owner (or a client) actually asks — *"am I regular?", "how many of my ovulation days
are actually backed by my thermometer rather than a formula?", "what is my cycle running at lately?"*
— all require arithmetic over that list. Today every client (and every future surface) would do
that arithmetic itself, and would do it slightly differently: a different median rounding rule, a
population instead of a sample divisor, a different "irregular" threshold. The overview endpoint
answers the averages but not against the *completed-cycle* set the list publishes, nor the
confirmed-vs-estimated ovulation split.

A single derived summary, computed once, server-side, from the very entry set the list endpoint
publishes, keeps those numbers honest and identical everywhere.

## What

One vertical slice, four layers, no second cycle-detection algorithm.

**Service (pure, nil-safe).** `internal/services/cycle_history_summary.go`

```go
func SummarizeCycleHistory(entries []CycleHistoryEntry) CycleHistorySummary
func CycleHistoryRegularity(count int, stdDevDays float64) string
func (s *StatsService) BuildCycleHistorySummary(ctx, user, now, location) (CycleHistorySummary, error)
```

`SummarizeCycleHistory` folds the `[]CycleHistoryEntry` that `BuildCycleHistory` already returns:
count; mean / median / min / max length; the standard deviation (`StdDevLength`) and the stable
`Regularity` label computed from it; the confirmed-BBT vs estimated-ovulation counts plus the
`ConfirmedShare`; a `Trend` of the last `CycleHistoryTrendWindow` (= 6) cycles, oldest first; and
`LastStart` / `LastLength` for the most recent completed cycle.

- **Pure**: a fold over derived values; no I/O, no clock, no location. It never mutates its input.
- **Nil-safe**: `nil` and `[]` both yield `Count == 0`, zero aggregates, `Trend` as an **empty
  non-nil slice**, and `Regularity == "insufficient_data"` — never an error.
- **No new detection**: `BuildCycleHistorySummary` is literally `BuildCycleHistory` followed by
  `SummarizeCycleHistory`. The overview log read, `ObservedCycleStarts`/`buildCycles` and
  `inferBBTOvulationDate` are reused unchanged; the only fallible step is the repository read whose
  error is passed through.

**API.** `internal/api/stats_cycle_history_summary_dto.go`, `handlers_stats.go`, `routes.go`

- `CycleHistorySummaryResponse` — dates as `YYYY-MM-DD` via `statsOverviewDateLayout`/`statsOverviewDate`
  exactly like `CycleHistoryEntryResponse`; every unknown aggregate is **null**; `trend_cycles` is
  `[]` (never null) when empty, so the **field set never drifts** between an empty and a populated
  response.
- `GetCycleHistorySummary` mirrors `GetCycleHistory`: `currentUser` → 401, `requestLocation`,
  service error → `statsFetchErrorSpec`, else `c.JSON`. Empty history is `200`.
- Registered at `stats.Get("/cycles/summary", handler.OwnerOnly, handler.GetCycleHistorySummary)` —
  the same `AuthRequired` + `OwnerOnly` group as `stats/cycles`. It inherits the HEAD twin, the
  owner-only route-table guard, the unsupported-role cookie matrix and the 429 limiter sweep
  automatically.

**Docs.** `docs/openapi.yaml`: the new path (200/401/403/429, 500 documented centrally as
cross-cutting) plus `CycleHistorySummary` and `CycleHistoryTrendPoint` schemas. Empty aggregates are
declared as `type: [T, "null"]` — the OpenAPI 3.1 form the repo uses, not the forbidden `nullable`.
`changelog.d/feat-stats-cycle-history-summary.md` added.

**Wire shape**

```json
{
  "cycle_count": 6,
  "mean_length_days": 29.1,
  "median_length_days": 29,
  "min_length_days": 27,
  "max_length_days": 32,
  "length_std_dev_days": 1.94,
  "regularity": "regular",
  "bbt_confirmed_cycles": 2,
  "ovulation_estimated_cycles": 4,
  "ovulation_unknown_cycles": 0,
  "confirmed_share": 0.333,
  "last_cycle_start_date": "2026-11-02",
  "last_cycle_length_days": 29,
  "trend_cycles": [{"start_date": "2026-06-01", "length_days": 28}, "…"]
}
```

Empty history: `cycle_count: 0`, `regularity: "insufficient_data"`, `trend_cycles: []`, every other
aggregate `null`.

## How (tests)

- `internal/services/cycle_history_summary_test.go` — table-driven over the pure function:
  empty (nil **and** `[]`), one cycle, an even count (median = mean of the two middle lengths,
  rounded half-up like `medianInt`), a steady regular history, one long outlier that must push the
  label from `regular` to `irregular` (asserted *against* the same fixture with the outlier
  removed, so the fixture provably isolates it), and mixed confirmed/estimated ovulation. Also:
  the trend window keeps only the last six, oldest first; the **divisor** is pinned as sample
  (n-1) and provably ≠ population; `CycleHistoryRegularity` threshold table; non-mutation of
  inputs; `BuildCycleHistorySummary` agrees with `BuildCycleHistory` on the same logs; the
  repository error is passed through and the error path still returns a non-nil `Trend`.
- `internal/api/stats_cycle_history_summary_contract_test.go` — in the style of the per-cycle
  contract test, driven through the real authenticated request path: 200 with `cycle_count 0` and
  null aggregates and `trend_cycles: []` for an owner with no logs; the populated case asserts
  `cycle_count` equals the length of `GET /stats/cycles` (the two endpoints cannot diverge), the
  length statistics, the label, the ovulation split, the last-cycle date and the oldest-first trend;
  a cross-owner no-leak case; and `assertCycleHistorySummaryFieldSet` pins the exact published key
  set in **both** directions (nothing missing, nothing extra) so a null-vs-missing drift fails.

Per the operator rule, no local toolchain ran (no `gofmt`, `go vet`, `go build`, `go test`); CI
(`ci.yml`) verifies the branch.

## Design calls (overturnable at merge)

### 1. Sample (n−1) vs population (n) divisor — **sample**

`cycleHistoryLengthStdDev` delegates to the existing `stddevInts`, which uses `n-1`.

Rationale: the completed cycles are a small sample, in time, of the owner's *ongoing* cycle
process — not the population of every cycle she will ever have. At n = 6 the population formula
understates the spread by ≈9 % (√(6/5) − 1). More decisively: the overview already publishes
`cycle_length_std_dev` from `stddevInts`, and two endpoints describing the *same* cycle lengths with
two different divisors would be a bug an owner could see. Delegating (rather than re-implementing)
makes that impossible.

**To overturn**: change `cycleHistoryLengthStdDev` to divide by `n`. The threshold table in
`TestCycleHistoryRegularityThresholds` and the divisor test both need updating; nothing else moves.

### 2. Regularity thresholds — floor 3 cycles, then 2.0 / 3.5 days

```
count < 3                      -> "insufficient_data"
std dev <  2.0 days            -> "regular"
2.0 <= std dev < 3.5 days      -> "moderately_irregular"
std dev >= 3.5 days            -> "irregular"
```

- **Floor of 3**: with two cycles the standard deviation is just half their difference — noise. The
  Insights statements already refuse to claim a pattern below three completed cycles
  (`feat-stats-history-statements.md`); the summary follows that precedent rather than inventing a
  second floor.
- **Bands**: the app's existing range-based irregular flag is `irregularCycleSpreadDays = 7`
  (max − min). A standard deviation is a much tighter statistic than a range, so 3.5 days of
  standard deviation sits inside roughly that 7-day range — i.e. "already irregular by the
  overview's own definition" — and 2.0 days is the ordinary month-to-month wobble below it. The
  three-band split (`regular` / `moderately_irregular` / `irregular`) avoids a single hard cliff.

The labels are a **closed, stable set** (`insufficient_data`, `regular`, `moderately_irregular`,
`irregular`): clients translate them, never parse them. They describe the recorded spread and name
no cause — this is not a medical finding. Both numbers live in one named const block beside
`CycleHistoryRegularity`, documented in Go and in the OpenAPI description.

**To overturn**: edit the two consts; the Go threshold table is the only test that moves.

### 3. Trend window = 6

`CycleHistoryTrendWindow = 6` reuses the overview's `cyclePredictionWindow` value so the summary's
trend and the overview's recent averages describe the same slice of recently established rhythm.
Whole-history statistics (min/max/median/mean/std dev) deliberately use **all** completed cycles —
an outlier is exactly what the owner wants to see — while the trend is the recent window.

### 4. Other explicit choices

- **The summary never re-sorts.** Entry order is the caller's contract (`BuildCycleHistory` is
  oldest-first); re-sorting would hide a caller that published the list backwards.
- **Zero means "not computed"**, not "zero days": a cycle is never zero days long
  (`buildCycleHistoryFromLogs` skips `length <= 0`), so `LastStart.IsZero()` is an unambiguous
  empty-history marker. The API layer — not the service — decides null vs. zero.
- **`ovulation_unknown_cycles` is published** alongside confirmed/estimated so the three always sum
  to `cycle_count`; a client never has to infer the remainder.
- **`mean_length_days` is a float** (a mean of integers rarely is one); median/min/max are integers
  because each names a day count.
- **The trend point carries no ovulation field**: `/stats/cycles` owns that detail; the summary's
  trend is the length series.

## Tradeoffs

- **Three length statistics against two different windows** (whole-history for min/max/median/mean
  and std dev; the last six for the trend) is a possible source of confusion: `max_length_days` can
  name a cycle that does not appear in `trend_cycles`. Documented in the schema; the alternative —
  restricting every statistic to the window, as the overview does — would make the "one outlier"
  the summary is meant to surface invisible after it ages out.
- **The summary recomputes `BuildCycleHistory` on every request**, i.e. the overview log read runs
  for both endpoints when a client fetches both. That is the price of never caching a derived number
  that could disagree with the list; the read is already the one `/stats/overview` performs.
- **The regularity label is categorical**, so two histories with standard deviations 1.99 and 2.01
  read differently. `length_std_dev_days` is published beside it precisely so a client can draw a
  continuous measure and use the label only for copy.
- **Thresholds are product judgement, not clinical guidance.** They are documented as such in both
  the Go source and the OpenAPI description, and named as overturnable.

## Next steps

1. **Render it in Insights.** The page already has the cycle stack and the statements section; the
   summary maps onto a "regularity" line and a confirmed-vs-estimated ovulation note. The label keys
   would need locale entries (the closed enum makes translation mechanical).
2. **Surface `confirmed_share` where BBT tracking is off.** For an owner who does not track BBT the
   value is `0` and the summary reads "everything estimated", which is true but easy to
   misread — a client should phrase it with the trend, not as a deficiency.
3. **Let `regularity` travel to `ovumcy summary`.** The operator CLI prints completed-cycle counts;
   the summary would give it the same label the app shows, from the same fold.
4. **Consider a window parameter** (`?cycles=N`) if clients ask for a different trend length; the
   service already takes the window as a const, so this is a small, isolated change.
