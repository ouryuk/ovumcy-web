# Fork delta: ovumcy fork (ouryuk/ovumcy-web) vs canonical upstream (ovumcy/ovumcy-web)

## Scope and method

This document classifies the fork-only commits carried by our fork (`ouryuk/ovumcy-web`) that are not part of canonical upstream (`ovumcy/ovumcy-web`), i.e. the delta a `git log --oneline origin/main..fork/main` sync would surface.

### Remote layout

Two remotes carry the two sides of the comparison. In this checkout `origin` is the canonical upstream and `fork` is ouryuk's fork:

| Remote | URL | Tracking ref | Role |
|--------|-----|--------------|------|
| `origin` | https://github.com/ovumcy/ovumcy-web | `origin/main` | canonical upstream |
| `fork` | git@github.com:ouryuk/ovumcy-web.git | `fork/main` → `c48dd68c` | this fork |

`fork/main` exists and resolves to `c48dd68c` ("fix(deps): Go 1.27.4, golang.org/x/net v0.63.0 (#5)"), the tip of the fork's `main`. The fork-only delta is therefore resolvable literally, with no authorship workaround:

```sh
git log --oneline origin/main..fork/main
```

That range is exactly the **42 fork-only commits** in the table below, spanning 2026-11-03 through 2026-11-25. Authorship agrees with it: every one of the 42 is authored by the fork operator (`ouryuk`, `Randy Frutos` / `rlcisum@gmail.com`, or `pi-agent`), as distinct from canonical upstream's author `terraincognita07`/`terraincognita` — the range and the author filter select the same set.

Remote *names* are per-clone git configuration, not repository content: run `git remote -v` before using any range or drift check below, and substitute the local names for the ones in the table. In a clone created from the fork first, the two URLs sit under the opposite names (`origin` = the fork, `upstream` = canonical upstream) and the same range is spelled `upstream/main..origin/main`; the URLs, not the names, define the roles.

No commit listed here is reverted or rewritten; nothing changed in the last 30 days is touched by this document. It classifies only.

> This is the 2026-11-30 snapshot. The enforced, current record of fork-only commits is
> [`UPSTREAM-PATCHES.md`](UPSTREAM-PATCHES.md), checked by CI; this document keeps the
> contribute / keep-local / drop reasoning for the 42 commits it classified.

## Classification

Each commit is classed as:

* **contribute** — generally useful to the shared product; propose to upstream `ovumcy/ovumcy-web`.
* **keep-local** — fork-specific (operator tooling, fork CI pins, fork-only docs/changelog, tests of fork-only code, internal reports); stays on the fork.
* **drop** — ephemeral automation artifacts with no unique content beyond what the classified branch commits already carry (auto merge commits), or redundant with an upstream change already in place.

| Commit | Date | Class | Subject | Files | Covering tests (keep-local only) |
|--------|------|-------|---------|-------|----------------------------------|
| _(this branch)_ | 2026-12-24 | contribute | feat: cycle-comparison view | `docs/openapi.yaml`, `docs/proposals/cycle-history-api.md`, `changelog.d/feat-cycle-comparison-view.md`, `internal/api/handlers_stats.go`, `internal/api/routes.go`, `internal/api/stats_cycle_comparison_dto.go`, `internal/api/stats_page_helpers.go`, `internal/i18n/locales/*.json`, `internal/services/cycle_comparison.go`, `internal/services/cycle_comparison_property_test.go`, `internal/services/stats_page_view_service.go`, `internal/templates/stats.html` | `internal/services/cycle_comparison_property_test.go`; `go test ./internal/services/... ./internal/api/... ./internal/templates/... ./internal/i18n/...`. Proposal next step 1. |
| `c48dd68c` | 2026-11-25 | keep-local | fix(deps): Go 1.27.4, golang.org/x/net v0.63.0 (#5) | `.github/actions/go-install-on-xtools/action.yml`, `.github/workflows/ci.yml`, `.github/workflows/security.yml`, `Dockerfile`, `README.md`, `THIRD_PARTY_LICENSES.md`, `changelog.d/fix-go-1-27-4-and-x-net-0-63-0.md`, `go.mod`, `go.sum`, `internal/cli/export.go`, `package-lock.json` | `go test ./...` (test-go-analysis shard) plus the publish gate's Trivy scan; the bump mirrors upstream fixes `b14a44923`/`dc4584717` and is redundant upstream, so it stays local so the fork keeps building. |
| `b7b22a45` | 2026-11-25 | keep-local | test(models): satisfy staticcheck SA4006 in symptom_test (#3) | `THIRD_PARTY_LICENSES.md`, `changelog.d/feat-cli-predict-next-cycle-window.md`, `changelog.d/feat-cli-trends-phase-analytics.md`, `internal/cli/predict_test.go`, `internal/cli/trends_test.go`, `internal/models/symptom_test.go`, `internal/services/import_csv_test.go`, `internal/services/user_role_policy_test.go` | `go test ./internal/models/... ./internal/cli/... ./internal/services/...` — fork CI lint fix; upstream maintains its own lint. |
| `71585fb2` | 2026-11-25 | drop | merge: agent branch agent/driver-ovumcy-web-20261123-1027-mergefix (auto) | merge commit only | n/a — ephemeral automation merge; content carried by classified branch commits. |
| `fd4ce631` | 2026-11-25 | drop | merge: agent branch agent/driver-ov-20261121-1021 (auto) | merge commit only | n/a |
| `88c8839e` | 2026-11-25 | drop | merge: agent/driver-ov-20261123-1027 — reconcile the trends both-halves fix | merge commit only | n/a |
| `ec5fbc2d` | 2026-11-25 | drop | merge: agent branch agent/followup-ovumcy-readonly-cli-docs-20261124-2203 (auto) | merge commit only | n/a |
| `0c6f3b81` | 2026-11-24 | drop | merge: agent branch agent/driver-ov-20261122-1023 (auto) | merge commit only | n/a |
| `35ab52db` | 2026-11-24 | drop | merge: agent branch agent/tests-ovumcy-testdb-critical-20261117-0858 (auto) | merge commit only | n/a |
| `bc98a420` | 2026-11-24 | keep-local | docs: document read-only export/summary/trends/predict operator CLI commands | `README.md`, `docs/cycle-prediction.md`, `docs/self-hosted.md` | Documentation-only; reviewed in PR, no executable test (no doc test in CI). |
| `ba770bd8` | 2026-11-24 | keep-local | docs(changelog.d): fragment for the reminder-path branch tests | `changelog.d/test-reminder-path-notify-delivery-branches.md` | Changelog fragment for the fork's own backlog; assembled/validated by `scripts/changelogd` in CI (test-go-rest lane). |
| `219b6b5d` | 2026-11-24 | keep-local | test(services): cover the reminder path's untested notify, test-delivery and dial branches | `internal/services/webhook_delivery_address_fallthrough_test.go`, `internal/services/webhook_notify_watermark_accounting_test.go`, `internal/services/webhook_test_delivery_branches_test.go` | `go test ./internal/services/...` — these files are the tests. |
| `e6a0e84e` | 2026-11-24 | keep-local | docs: task report for the ovumcy predict prototype | `TASK_REPORT.md` | Internal task report; no executable test. |
| `955296aa` | 2026-11-24 | contribute | agent: scout-ovumcy-predict — add read-only 'ovumcy predict' next-cycle-window CLI | `changelog.d/feat-cli-predict-next-cycle-window.md`, `cmd/ovumcy/commands.go`, `internal/cli/predict.go`, `internal/cli/predict_test.go` | `internal/cli/predict_test.go`; `go test ./internal/cli/...`. |
| `02bfaa6a` | 2026-11-24 | contribute | fix(services): the trends breakdown reports both of its halves | `changelog.d/fix-trends-reports-both-halves.md`, `internal/cli/trends_test.go`, `internal/services/cycle_phase_trends.go`, `internal/services/cycle_phase_trends_test.go`, `internal/services/stats_phase_insights.go` | `internal/services/cycle_phase_trends_test.go`, `internal/cli/trends_test.go`; `go test ./internal/services/... ./internal/cli/...`. |
| `ab204f56` | 2026-11-23 | contribute | fix(services): the trends document counts symptoms below the pattern minimum | `changelog.d/fix-trends-symptoms-below-the-pattern-minimum.md`, `internal/cli/trends_test.go`, `internal/services/cycle_phase_trends.go`, `internal/services/cycle_phase_trends_test.go`, `internal/services/stats_phase_insights.go` | `internal/services/cycle_phase_trends_test.go`; `go test ./internal/services/... ./internal/cli/...`. |
| `d6aefbce` | 2026-11-22 | keep-local | test(services): cover the egress ledger state resolvers | `changelog.d/test-egress-ledger-state-machine.md`, `internal/services/egress_ledger_state_machine_test.go` | `internal/services/egress_ledger_state_machine_test.go`; `go test ./internal/services/...`. |
| `28f0af1a` | 2026-11-21 | contribute | test(services): cover the email-ambiguity resolver directly | `internal/services/email_ambiguity_test.go` | `internal/services/email_ambiguity_test.go`; `go test ./internal/services/...`. |
| `a4fffaa4` | 2026-11-21 | contribute | agent: scout-ovumcy-cycletrends — add read-only 'ovumcy trends' cycle-phase analytics CLI | `changelog.d/feat-cli-trends-phase-analytics.md`, `cmd/ovumcy/commands.go`, `internal/cli/trends.go`, `internal/cli/trends_test.go`, `internal/services/cycle_phase_trends.go`, `internal/services/stats_phase_insights.go` | `internal/cli/trends_test.go`; `go test ./internal/cli/... ./internal/services/...`. |
| `7c05bfb1` | 2026-11-20 | contribute | test(services): cover the explicit cycle-start detector and its anchor selection | `internal/services/cycles_explicit_cycle_starts_test.go` | `internal/services/cycles_explicit_cycle_starts_test.go`; `go test ./internal/services/...`. |
| `b712e1f6` | 2026-11-20 | keep-local | agent: tests-ovumcy-cli-20261120-0630 | `internal/cli/export_test.go`, `internal/cli/summary_test.go` | `internal/cli/export_test.go`, `internal/cli/summary_test.go`; `go test ./internal/cli/...`. |
| `aef45018` | 2026-11-20 | contribute | agent: scout-ovumcy-summary-20261120-0059 — add read-only ovumcy summary CLI command | `cmd/ovumcy/commands.go`, `internal/cli/summary.go`, `internal/cli/summary_test.go` | `internal/cli/summary_test.go`; `go test ./internal/cli/...`. |
| `e883fd1d` | 2026-11-19 | keep-local | build(deps): bump the patch-level Go modules | `changelog.d/patch-go-modules-20261119.md`, `go.mod`, `go.sum` | `go test ./...` (test-go-analysis shard); fork's own dependency pin. |
| `ccb751bb` | 2026-11-19 | keep-local | docs: run full Go suite on CI only — local go test saturates the 4-core host (2026-11-19) | `CLAUDE.md` | Documentation-only; no executable test. |
| `bab6fb69` | 2026-11-18 | keep-local | agent: scout-ovumcy-export-20261118-0700 — add read-only operator data-export CLI | `cmd/ovumcy/commands.go`, `internal/cli/export.go`, `internal/cli/export_test.go` | `internal/cli/export_test.go`; `go test ./internal/cli/...`. Operator CLI for the fork's self-hosted ops. |
| `ead7f4d7` | 2026-11-17 | keep-local | agent: tests-ovumcy-testdb-critical-20261117-0858 | `changelog.d/test-postgres-owner-reclaim-edge-cases.md`, `internal/testdb/postgres_owner_test.go` | `internal/testdb/postgres_owner_test.go`; `go test ./internal/testdb/...`. Fork test-infra. |
| `3690c512` | 2026-11-13 | keep-local | test(testdb): reclaim orphaned postgres test containers | `changelog.d/test-postgres-container-orphan-cleanup.md`, `internal/testdb/postgres.go`, `internal/testdb/postgres_owner.go`, `internal/testdb/postgres_owner_test.go` | `internal/testdb/postgres_owner_test.go`; `go test ./internal/testdb/...`. Fork test-infra. |
| `5d29f341` | 2026-11-13 | keep-local | agent: tests-ovumcy-20261113-0325 | `changelog.d/tests-ovumcy-20261113-0325.md` | Changelog fragment for the fork's backlog; `scripts/changelogd` in CI. |
| `d8c3ee3a` | 2026-11-13 | contribute | test(services): cover the owner-role policy | `internal/services/user_role_policy_test.go` | `internal/services/user_role_policy_test.go`; `go test ./internal/services/...`. |
| `0974f0bd` | 2026-11-11 | contribute | test(models): dedupe redeclared tests and port the scout branch's unique coverage | `changelog.d/test-models-dedup.md`, `internal/models/daily_log_test.go`, `internal/models/errors_test.go`, `internal/models/models_test.go` (deleted), `internal/models/symptom_test.go`, `internal/models/table_name_test.go` | `go test ./internal/models/...` — fixes a broken package compile and ports unique coverage. |
| `8bf91538` | 2026-11-11 | drop | merge: agent branch agent/tests-ovumcy-text-sanitization-policy-20261103-2049 (auto) | merge commit only | n/a |
| `a939fa10` | 2026-11-11 | drop | merge: agent branch agent/scout-webhook-test-20261107-1248 (auto) | merge commit only | n/a |
| `5bef98de` | 2026-11-11 | drop | merge: agent branch agent/scout-ovumcy-cycle-history-20261108-1647 (auto) | merge commit only | n/a |
| `2fcf617b` | 2026-11-11 | drop | merge: agent branch agent/scout-ovumcy-csv-import-20261107-0048 (auto) | merge commit only | n/a |
| `2d5f2123` | 2026-11-11 | drop | merge: agent branch agent/tests-models-20261106-0852 (auto) | merge commit only | n/a |
| `59310e7e` | 2026-11-11 | drop | merge: agent branch agent/tests-models-coverage-20261106-1700 (auto) | merge commit only | n/a |
| `a0ac9ed8` | 2026-11-08 | contribute | agent: scout-ovumcy-cycle-history-20261108-1647 — add read-only cycle history API | `docs/openapi.yaml`, `docs/proposals/cycle-history-api.md`, `internal/api/handlers_stats.go`, `internal/api/routes.go`, `internal/api/stats_cycle_history_contract_test.go`, `internal/api/stats_cycle_history_dto.go`, `internal/api/stats_cycle_history_spec_pin_test.go`, `internal/services/cycle_history.go`, `internal/services/cycle_history_test.go`, `internal/services/tracking_visibility_test.go` | `internal/api/stats_cycle_history_*_test.go`, `internal/services/cycle_history_test.go`; `go test ./internal/api/... ./internal/services/...`. |
| `95eee65e` | 2026-11-07 | contribute | agent: scout-webhook-test-20261107-1248 | `cmd/ovumcy/main.go`, `docs/notifications.md`, `docs/openapi.yaml`, `docs/webhook-test-action-proposal.md`, `internal/api/error_mapping_settings.go`, `internal/api/handler_dependencies.go`, `internal/api/handler_types.go`, `internal/api/handlers_settings_webhook.go`, `internal/api/routes.go`, `internal/api/settings_webhook_test_action_test.go`, `internal/apideps/dependencies.go`, `internal/bootstrap/bootstrap.go`, `internal/i18n/locale_format_verb_parity_test.go`, `internal/i18n/locales/{de,en,es,fr,it,ru}.json`, `internal/services/egress_owner_language_test.go`, `internal/services/i18n_policy.go`, `internal/services/settings_webhook_policy.go`, `internal/services/webhook_notify_service.go`, `internal/services/webhook_test_delivery_test.go`, `internal/templates/components/settings_egress.html` | `internal/api/settings_webhook_test_action_test.go`, `internal/services/webhook_test_delivery_test.go`, `internal/i18n/locale_format_verb_parity_test.go`; `go test ./internal/api/... ./internal/i18n/... ./internal/services/...`. |
| `9688abb9` | 2026-11-07 | contribute | feat(api/imports): restore a CSV export alongside the JSON one | `TASK_REPORT.md`, `changelog.d/csv-import-restore.md`, `docs/SECURITY_INVARIANTS.md`, `docs/export.md`, `docs/openapi.yaml`, `internal/api/handlers_import_csv.go`, `internal/api/imports_csv_regressions_test.go`, `internal/api/routes.go`, `internal/services/import_csv.go`, `internal/services/import_csv_test.go`, `internal/services/import_service.go` | `internal/api/imports_csv_regressions_test.go`, `internal/services/import_csv_test.go`; `go test ./internal/api/... ./internal/services/...`. |
| `c2eda240` | 2026-11-06 | keep-local | agent: tests-models-coverage-20261106-1700 | `internal/models/models_test.go` | Covered by `0974f0bd` (dedupe); `go test ./internal/models/...`. |
| `624b3ceb` | 2026-11-06 | contribute | test(models): cover daily log, builtin symptoms and table names | `internal/models/daily_log_test.go`, `internal/models/symptom_test.go`, `internal/models/table_name_test.go` | These files are the tests; `go test ./internal/models/...`. |
| `fee9c2ae` | 2026-11-05 | keep-local | build(deps): bump the patch-level Go modules | `changelog.d/ovumcy-web-patch-dependency-bumps.md`, `go.mod`, `go.sum` | `go test ./...` (test-go-analysis shard); fork's own dependency pin. |
| `27590118` | 2026-11-03 | contribute | test(services): cover the CSV and plain-text sanitization policies | `changelog.d/test-text-sanitization-policy.md`, `internal/services/text_sanitization_policy_test.go` | `internal/services/text_sanitization_policy_test.go`; `go test ./internal/services/...`. |

## Class summary

* **contribute** (14): `02bfaa6a`, `ab204f56`, `955296aa`, `a4fffaa4`, `7c05bfb1`, `aef45018`, `a0ac9ed8`, `95eee65e`, `9688abb9`, `27590118`, `28f0af1a`, `d8c3ee3a`, `0974f0bd`, `624b3ceb` — bug fixes and generic features/test coverage worth proposing to upstream.
* **keep-local** (16): `c48dd68c`, `b7b22a45`, `bc98a420`, `ba770bd8`, `219b6b5d`, `e6a0e84e`, `d6aefbce`, `b712e1f6`, `e883fd1d`, `ccb751bb`, `bab6fb69`, `ead7f4d7`, `3690c512`, `5d29f341`, `c2eda240`, `fee9c2ae` — fork-specific CI pins, operator docs/CLI, fork backlog changelog fragments, test coverage of fork-only code, internal reports, dependency pins.
* **drop** (12): the auto `merge: agent branch ...` commits — `71585fb2`, `fd4ce631`, `88c8839e`, `ec5fbc2d`, `0c6f3b81`, `35ab52db`, `8bf91538`, `a939fa10`, `5bef98de`, `2fcf617b`, `2d5f2123`, `59310e7e` — ephemeral; their content is already represented by the classified branch commits above.

## Monthly sync policy

Once a month, run the read-only drift check against the fork checkout: it fetches the remote that carries canonical upstream, reports ahead/behind commit counts and the `git merge-tree` conflict surface, and exits non-zero when drift exceeds the configured threshold (`UPSTREAM_SYNC_DRIFT_THRESHOLD`, default 25 commits) or when merges would conflict. Because it only fetches and reports—never merging or pushing—a failed run is a signal, not a state change.

**Name the upstream remote explicitly.** The script defaults to the remote `upstream`, which is *not* configured in this checkout; with no such remote it prints `no 'upstream' remote configured; nothing to check` and exits **0** — a green run that checked nothing. Point it at canonical upstream explicitly:

```sh
scripts/upstream-sync.sh --dry-run --upstream origin            # origin = canonical upstream
UPSTREAM_SYNC_REMOTE=origin scripts/upstream-sync.sh --dry-run   # same, via the env var
```

Or configure the default remote once, so the bare `--dry-run` form does the right thing:

```sh
git remote add upstream https://github.com/ovumcy/ovumcy-web
```

Either way, read the `upstream remote : <name>` line in the script's own output before trusting the drift numbers, and run the check on the fork's `main`: it compares the local branch (`--branch`, default `main`) against `refs/remotes/<remote>/main`.

Review the `contribute` commits for upstreaming, re-verify `keep-local` items still apply against the new upstream base, then land a small sync PR (never a force-push) so the fork stays rebased on upstream without losing its local deltas.
