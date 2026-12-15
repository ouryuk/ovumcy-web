### Added

- **The Insights page draws a Cycle Length & Luteal Phase Trend sparkline.** Below the cycle
  stack, a new card plots the last twelve completed cycles' lengths as one line and the
  observed luteal phase lengths as a dashed line over it. It is pure SVG — no canvas, no
  charting library — sized by a `viewBox`, coloured through the theme's `--chart-*` and
  `--phase-luteal` variables so it follows light and dark, and summarised in an
  `aria-label` and a text line that carry the same min / max / average the lines draw.
- **The luteal line is observed only, and breaks where nothing was observed.** A luteal
  length here is the distance from an ovulation day the owner's own logs located (a BBT
  shift or egg-white discharge — the dashboard's confirmed-ovulation resolver) to the next
  period start. It is never the account's luteal setting echoed back as a flat line. A
  cycle with no observed ovulation is a gap, published as a JSON `null` (a zero would be a
  value the line draws), and the card's summary names the absence rather than leaving a
  silent gap.
- **Under two completed cycles the card says what is needed instead of drawing.** One
  completed cycle has no trend, and a single dot reads as a line going nowhere; the card
  renders its minimum-cycles sentence, and the geometry reports a `minimum` state rather
  than coordinates. A flat series is drawn on the midline rather than divided by its zero
  range.
- **Tests.** `web/src/js/__tests__/stats-sparkline.test.mjs` covers 0, 1, 2 and 12 cycles,
  a flat series (the division-by-zero guard), missing and invalid luteal lengths, the
  renderer in jsdom (re-render in place, a missing or malformed payload, no `role="img"`
  on an empty container). `internal/services/stats_sparkline_test.go` pins the data
  contract (owner only, the two-cycle floor, the twelve-cycle cap, an observed 11-day
  luteal phase from egg-white logs, a peak on the final day staying a gap) and
  `internal/api/stats_sparkline_regression_test.go` reads the rendered `/stats` payload
  back the way the script does. Nine `stats.sparkline_*` catalogue keys ship in all six
  languages.

### Internal

- **`web/src/js/stats-sparkline.js` is the first ES module under `web/src/js`.** The
  build script copies it verbatim to `web/static/js/stats-sparkline.js` and `base.html`
  loads it with `type="module"`, so the unit tests import the very source the browser
  runs. Its JSDoc types are checked by `tsc` (`allowJs` / `checkJs` in `tsconfig.json`)
  and it is linted as a module by a dedicated `eslint.config.mjs` block, since the rest
  of that directory is classic scripts and IIFE fragments.
- **An observed luteal span under two days is a gap, not a point.** The egg-white
  ovulation resolver clamps an estimate that abuts the next period start back onto its
  peak day, which leaves a one-day "phase" that is the clamp talking. Such a cycle is
  published as a `null` like any cycle without an observed ovulation.
