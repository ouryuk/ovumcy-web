none

Test-only: `DayCycleFactorTranslationKey` and `DayCycleFactorIcon` in `internal/services` now
have direct unit tests (normalised input, unknown and empty fallbacks), plus a drift guard that
every supported cycle factor's translation key resolves to non-empty copy in every bundled
locale — a factor added without locale entries now fails here instead of rendering a raw key on
the dashboard. No production code, no behaviour change.
