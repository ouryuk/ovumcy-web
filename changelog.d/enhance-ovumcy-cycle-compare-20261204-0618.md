### Added

- **Compare two completed cycles side by side on the Insights page.** Two radio columns on the cycle
  history table let the owner pick a first and a second completed cycle. The page then shows a
  comparison card underneath with the cycle length, period length, ovulation day with its
  confirmed-or-estimated flag and recorded temperature-shift day of both cycles, the difference
  between them, and every symptom logged inside either cycle with the number of days it was logged
  in each.

  The comparison reads the same cycle rows the history table and `GET /api/v1/stats/cycles` serve,
  and the symptom counts cover each cycle's own window. The picks travel in the page's query string,
  so the comparison is a plain page reload without JavaScript and an in-place swap of the card with
  it. A half-filled or repeated pick shows no card and no error. While predictions are suppressed
  the card withholds the length-based ovulation estimate; a shift the temperatures recorded stays.
