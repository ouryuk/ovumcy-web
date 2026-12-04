# Task report: `/stats` — a statement about how steady the recorded temperature shift is

## Why

The "What your history shows" list on `/stats` already carries two families of sentence: how the
account's own cycle length has moved, and which symptom keeps coming back in the same phase. Both
read the account's recorded history and neither reads a predicted date, so both survive an account
whose predictions are suppressed. The cycle history rows underneath them (#1394) already knew a
temperature shift — the inferred ovulation date on a row comes from the shared "3-over-6" detector —
but they did not carry the shift day itself, and nothing on the page ever said whether the shift
lands in the same place cycle after cycle. That was the one piece of recorded history the page
drew (the temperature chart) but never summarised: an owner with six cycles of temperatures could
see each shift on the chart and had no sentence to answer "does my shift keep landing on the same
day?".

## What

- A third statement family, `bbt_shift_timing`, in the same list, after the cycle-length trend and
  before the symptom recurrence.
- It reports the **band** the confirmed shift days fall into: the earliest and the latest cycle day
  a confirmed shift landed on, across the account's completed cycles. A band that fits inside three
  cycle days (inclusive) reads as *steady* — "cycle day 14 to 16 across 4 cycles" — and a wider one
  reads as *variable*, naming the same two numbers.
- The tier is the same one the phase insights use (`minimumPhaseInsightCycles`, three): fewer than
  three confirmed shifts is not a regularity, and the family has no hedged wording for a thin
  sample, so it says nothing at all rather than something soft.
- The copy describes recorded temperatures only — no fertility status, no conception window — in
  all six shipped locales, with the plural family the catalogue expects (ru carries one/few/many).

## How

- `internal/services/cycle_history.go` — the history rows now carry the shift itself:
  `ShiftConfirmed` and `FirstHighDay` (the cycle day the first elevated reading landed on). They
  come from `bbtShiftDayForCycle`, a reader of the shared detector in `cycle_signals.go` over the
  same series and the same exclusive bound the ovulation inference uses — one detector, one series,
  two readers. The detector itself is untouched, and the page still has exactly one algorithm
  deciding what a shift is.
- `internal/services/stats_history_statements.go` — the builder, the `BandMin`/`BandMax` fields on
  `StatsStatement` (zero for every other family, which has no band to report) and the documented
  three-day band width. The builder only counts rows whose temperatures confirmed a shift; a cycle
  without one says nothing about the shift's timing.
- `internal/services/stats_page_view_service.go` — the statement is built from
  `buildCycleHistoryFromLogs`, the same rows the history list and the JSON API serve, so the
  sentence cannot name a different shift day than the table beneath it. It is built before the
  symptom-catalogue check, so it survives an account with no symptom catalogue and an account whose
  predictions are suppressed.
- `internal/templates/stats.html` — the statements list gains the branch: a small heading row with
  the temperature icon, the sentence itself, and `data-statement-band="min-max"` alongside the
  attributes the other families already carry. The list's markup is otherwise untouched.
- Tests: unit cases for the band (steady, identical, variable, a spread of exactly three days,
  cycles without a confirmed shift ignored) and for the tier (two shifts, hidden temperature field);
  a page-view case that the statement survives suppressed predictions; a cycle-history case that the
  row records the confirmed shift day; a template render case that the band reaches the page; and an
  API-level render case that reads `data-statement-band`, `data-statement-count` and
  `data-statement-direction` back off the rendered `/stats` page.
- Changelog fragment `changelog.d/enhance-ovumcy-shift-timing-statement-20261203-1836.md`.
- This branch is based on the fork's own `main` line (`7196ad5ed`), which carries the cycle-history
  rows as `internal/services/cycle_history.go` rather than the upstream
  `internal/services/stats_cycle_history.go`; the row fields this feature needs were added to the
  fork's rows, and the detector, the chart and the calendar are untouched. Checks are CI-gated
  (GitHub Actions) — no build, test or lint was run locally, per the operator rule.

## Next steps

- The rows now carry the inferred ovulation date *and* the shift day, which is what a per-cycle
  luteal-length statement needs: "your luteal phase ran 12 days in 4 of your 5 cycles" is the next
  sentence the same rows could carry.
- The export family ships summaries only; a per-cycle shift-day column would let an owner chart the
  band outside the app, from the same rows the statement reads.
- The JSON API's cycle-history rows still publish only the ovulation fields. Carrying the confirmed
  shift day there is a public-contract change with its own pinned spec, so it belongs in its own
  slice rather than inside a page statement.
- The three-day band is a reading of the chart, not a clinical threshold. With more history behind an
  account it could earn a second, wider band (say ±5 days) before the "variable" wording starts
  to fire on ordinary movement.
