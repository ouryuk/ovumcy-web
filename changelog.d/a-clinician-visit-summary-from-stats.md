### Added

- **A clinician visit summary, opened from the Insights page.** `Visit summary` on the cycle
  history card opens a dated sheet of the completed cycles that began inside a chosen date range:
  each cycle's start, length, period length and ovulation day (marked temperature-confirmed or
  estimated), the typical (median) cycle and period over them, the luteal phase the predictions
  rest on and where it came from, and the prediction disclaimer. It is server-rendered, has a
  print stylesheet that keeps only the sheet on paper, and a `Copy as text` button (with a
  selectable plain-text version beside it, so it works without JavaScript). The sheet, its markup
  and its text carry cycle dates and lengths only — never the account's name, email or reminder
  settings. Owner-gated like every other health surface.
