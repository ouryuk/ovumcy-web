### Added

- **Compare recent cycles.** `GET /api/v1/stats/cycles/compare?limit=N` (6 by default, at most 12)
  returns the last completed cycles side by side: length, ovulation day, period length and the
  number of days each of the owner's symptoms was logged, with the medians of the compared cycles
  and a per-value flag when a cycle sits more than two days from its median. It is a pure fold over
  the same entries `/api/v1/stats/cycles` lists, in the user's timezone, owner-scoped by the existing
  middleware. The stats page shows the same reading as a **Compare recent cycles** table beneath the
  cycle history, with deviations set in bold. The flags are reading aids, not medical findings.
