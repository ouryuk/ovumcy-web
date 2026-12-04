### Added

- **Compare two completed cycles side by side on the Insights page.** The `/stats` page now lists the
  account's completed cycles in a table — start date, length, period length, ovulation day with its
  confirmed-or-estimated flag, and the recorded temperature-shift day — read from the same cycle
  rows the `GET /api/v1/stats/cycles` API serves. Two radio columns on the table let the owner pick
  a first and a second cycle; the page then shows a comparison card underneath with each figure for
  both cycles, the difference between them, and every symptom logged inside either cycle with the
  number of days it was logged in each.

  Nothing is re-derived for the comparison: the dates, lengths, ovulation and shift figures are the
  table rows' own, and the symptom counts cover each cycle's own window. The picks travel in the
  page's query string, so the comparison is a plain page reload without JavaScript and an in-place
  swap of the card with it. A half-filled or repeated pick shows no card and no error. While
  predictions are suppressed the length-based ovulation estimate is withheld from the table and the
  card, and a shift the temperatures recorded stays.
