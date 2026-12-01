### Added

- **The Insights page lists the owner's completed cycles, one by one.** The
  cycle-history API (`GET /api/v1/stats/cycles`) already published what each
  completed cycle was — when it started, when it ended, how long it lasted and
  the day ovulation fell, confirmed by a temperature shift or estimated from
  the cycle's length — but only to a client that knew the endpoint existed. The
  page now reads the same builder through the same published shape, so the two
  surfaces cannot drift on what a cycle is: every completed cycle appears as a
  row, oldest first, carrying its start date, its end date, its length in days
  and its ovulation day with the confirmed or estimated flag beside it. The
  running cycle is not listed, exactly as the endpoint leaves it out, and an
  owner with no completed cycle keeps the empty state the page has always
  shown. Read-only: no new endpoint, no schema change, and the endpoint's own
  answer is unchanged.
