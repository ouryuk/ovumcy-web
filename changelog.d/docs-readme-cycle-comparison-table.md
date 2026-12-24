none

Documentation-only change: README.md's feature list now names the **Compare recent
cycles** table on the Insights page and the `GET /api/v1/stats/cycles/compare`
endpoint that serves it — the last completed cycles side by side with cycle length,
ovulation day, period length and per-symptom logged-day counts, with medians and
deviations in bold.

No code changed, and no new user-visible behaviour ships with this branch: the
endpoint and the table are already released, so a release-notes entry here would
document the same line twice.
