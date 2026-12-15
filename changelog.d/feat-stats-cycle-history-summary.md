### Added

- **`GET /api/v1/stats/cycles/summary` summarises the completed cycles.** The
  per-cycle endpoint answers "what were my cycles, one by one"; it left a client
  to do the arithmetic for "how have my cycles been running". The new owner-only
  endpoint folds the same entries `/api/v1/stats/cycles` publishes — same
  overview log read, same observed starts, same BBT detector, no second cycle
  algorithm — into one summary: `cycle_count`; mean, median, minimum and maximum
  length in days; `length_std_dev_days` and the stable `regularity` label
  computed from it (`insufficient_data`, `regular`, `moderately_irregular`,
  `irregular`); the split between cycles with a confirmed BBT ovulation and an
  estimated one, with `confirmed_share`; the last six completed cycles oldest
  first; and the most recent completed cycle's start date. The standard
  deviation uses the sample (n-1) divisor over the whole history, matching the
  overview's `cycle_length_std_dev`, and the regularity floor of three completed
  cycles follows the Insights statements' own threshold. An owner with no
  completed cycles gets `cycle_count` 0, null aggregates and `trend_cycles` `[]`
  with 200 — an empty history is an answer, not an error.
