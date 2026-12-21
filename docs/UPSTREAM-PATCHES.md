# Upstream patches: every fork-only commit, ledgered

This is the ledger of the commits `ouryuk/ovumcy-web` carries that canonical
upstream (`ovumcy/ovumcy-web`, `main`) does not. It is the first step of the
adopted tag-tracking sync policy: before any upstream tag is merged into the
fork, every local delta must be accounted for here — one row per commit, with
the paths it touches, why the fork keeps it, and either an upstream link (a
PR/issue where it was proposed or landed) or the literal `intentional` when the
fork carries it on purpose and has not proposed it.

The ledger is enforced, not aspirational. `scripts/upstream-patches` is the
gate (`.github/workflows/upstream-patches.yml`, job `upstream-patches-ledger`,
on pull requests, pushes to `main`, merge groups and a weekly schedule): it
lists the fork-only commits with `git cherry <upstream> HEAD` and fails when a
commit marked `+` has no row. Merge commits are not listed by `git cherry` and
need no row; a commit marked `-` has a patch-equivalent upstream and drops out
of the ledger's scope by itself.

## How a commit is keyed

A row starts with a backticked hash prefix of at least 8 hexadecimal
characters (`git rev-parse --short=12 <sha>` gives a good one). The gate accepts
any prefix of the commit's full SHA, case-insensitively, and refuses a prefix
that matches two rows. A commit cannot contain its own hash, so a commit that
touches nothing but this ledger, `scripts/upstream-patches/`, its workflow or a
`changelog.d/` fragment is self-describing and needs no row; so is an empty
commit, which carries no delta. One path outside that set and the commit needs a row like any other —
with one extension for the documents that route readers here (`README.md`, `AGENTS.md`,
`docs/fork-delta.md`): a commit whose only other paths are ledger paths may touch them and still
need no row, provided its patch adds a line naming `docs/UPSTREAM-PATCHES.md`. That is what lets a
pull request land the ledger and its pointers together; the squash commit it leaves on `main` is
then exempt too.

## Adding a row

```sh
git fetch --no-tags https://github.com/ovumcy/ovumcy-web.git main
go run ./scripts/upstream-patches -upstream FETCH_HEAD     # lists the MISSING commits
git show --stat --format='%h %ad %s' --date=short <sha>    # paths for the row
go test ./scripts/upstream-patches/
```

Then add a row to the table below, newest last, and say why in the **Why**
column: what the commit is for and whether the fork means to keep it, propose
it, or drop it at the next tag merge. **Upstream** is a link when the commit
has been proposed to or landed in canonical upstream under another hash, and
`intentional` otherwise.

Seeded from `git log upstream/main..HEAD` and `git cherry` against canonical
`main` at `cc1f1033b5f926964917222dcdc5a15e2d947d5c` (2026-12-21): 78
fork-only commits, none with a patch-equivalent upstream. The classification of
the 42 oldest rows (contribute / keep-local / drop) is in
[`fork-delta.md`](fork-delta.md); this ledger supersedes that table as the
enforced record.

## Ledger

| Commit | Date | Subject | Paths | Why | Upstream |
|--------|------|---------|-------|-----|----------|
| `27590118` | 2026-11-03 | test(services): cover the CSV and plain-text sanitization policies | internal/services (2) | Test coverage for the text-sanitization policies; fork backlog item, no upstream PR. | intentional |
| `fee9c2ae` | 2026-11-05 | build(deps): bump the patch-level Go modules | go.mod go.sum (3) | Patch-level Go module bump for the fork build; upstream pins its own versions. | intentional |
| `624b3ceb` | 2026-11-06 | test(models): cover daily log, builtin symptoms and table names | internal/models (3) | Test coverage of models; fork backlog item. | intentional |
| `c2eda240` | 2026-11-06 | agent: tests-models-coverage-20261106-1700 | internal/models (1) | Superseded agent test pass over models_test.go; content folded into 0974f0bd. | intentional |
| `9688abb9` | 2026-11-07 | feat(api/imports): restore a CSV export alongside the JSON one | TASK_REPORT.md docs/SECURITY_INVARIANTS.md docs/export.md docs/openapi.yaml internal/api (11) | CSV restore next to the JSON import; fork feature, not proposed upstream. | intentional |
| `95eee65e` | 2026-11-07 | agent: scout-webhook-test-20261107-1248 | cmd/ovumcy docs/notifications.md docs/openapi.yaml docs/webhook-test-action-proposal.md internal/api internal/apideps (25) | Webhook test-delivery action (API, service, i18n, template); fork feature. | intentional |
| `a0ac9ed8` | 2026-11-08 | agent: scout-ovumcy-cycle-history-20261108-1647 — add read-only cycle history API | docs/openapi.yaml docs/proposals internal/api internal/services (10) | Read-only cycle-history API plus proposal doc; fork feature. | intentional |
| `0974f0bd` | 2026-11-11 | test(models): dedupe redeclared tests and port the scout branch's unique coverage | internal/models (6) | Dedupes redeclared model tests and ports the scout branch's unique coverage; fork lint repair. | intentional |
| `d8c3ee3a` | 2026-11-13 | test(services): cover the owner-role policy | internal/services (1) | Owner-role policy test; fork backlog item. | intentional |
| `5d29f341` | 2026-11-13 | agent: tests-ovumcy-20261113-0325 | internal/api (3) | 2FA failure-path and onboarding-setup helper tests; fork backlog item. | intentional |
| `3690c512` | 2026-11-13 | test(testdb): reclaim orphaned postgres test containers | internal/testdb (4) | Reclaims orphaned Postgres test containers; fork test-infra. | intentional |
| `ead7f4d7` | 2026-11-17 | agent: tests-ovumcy-testdb-critical-20261117-0858 | internal/testdb (2) | Changelog fragment for Postgres owner-reclaim edge-case tests; fork test-infra. | intentional |
| `bab6fb69` | 2026-11-18 | agent: scout-ovumcy-export-20261118-0700 — add read-only operator data-export CLI | cmd/ovumcy internal/cli (3) | Read-only operator data-export CLI; fork operator tooling. | intentional |
| `ccb751bb` | 2026-11-19 | docs: run full Go suite on CI only — local go test saturates the 4-core host (2026-11-19) | CLAUDE.md (1) | Fork agent guide rule: full Go suite on CI only (host saturation); folded into AGENTS.md by db308457. | intentional |
| `e883fd1d` | 2026-11-19 | build(deps): bump the patch-level Go modules | go.mod go.sum (3) | Patch-level Go module bump for the fork build; upstream pins its own versions. | intentional |
| `aef45018` | 2026-11-20 | agent: scout-ovumcy-summary-20261120-0059 — add read-only ovumcy summary CLI command | cmd/ovumcy internal/cli (3) | Read-only 'ovumcy summary' CLI; fork operator tooling. | intentional |
| `b712e1f6` | 2026-11-20 | agent: tests-ovumcy-cli-20261120-0630 | internal/cli (2) | CLI test pass for the fork-only export/summary commands. | intentional |
| `7c05bfb1` | 2026-11-20 | test(services): cover the explicit cycle-start detector and its anchor selection | internal/services (1) | Cycle-start detector coverage; fork backlog item. | intentional |
| `a4fffaa4` | 2026-11-21 | agent: scout-ovumcy-cycletrends — add read-only 'ovumcy trends' cycle-phase analytics CLI | cmd/ovumcy internal/cli internal/services (6) | Read-only 'ovumcy trends' cycle-phase analytics CLI; fork operator tooling. | intentional |
| `28f0af1a` | 2026-11-21 | test(services): cover the email-ambiguity resolver directly | internal/services (1) | Email-ambiguity resolver coverage; fork backlog item. | intentional |
| `d6aefbce` | 2026-11-22 | test(services): cover the egress ledger state resolvers | internal/services (2) | Egress ledger state-resolver coverage; fork backlog item. | intentional |
| `ab204f56` | 2026-11-23 | fix(services): the trends document counts symptoms below the pattern minimum | internal/cli internal/services (5) | Fix to the fork-only trends document (symptoms below the pattern minimum). | intentional |
| `02bfaa6a` | 2026-11-24 | fix(services): the trends breakdown reports both of its halves | internal/cli internal/services (5) | Fix to the fork-only trends breakdown (reports both halves). | intentional |
| `955296aa` | 2026-11-24 | agent: scout-ovumcy-predict — add read-only 'ovumcy predict' next-cycle-window CLI | cmd/ovumcy internal/cli (4) | Read-only 'ovumcy predict' next-cycle-window CLI; fork operator tooling. | intentional |
| `e6a0e84e` | 2026-11-24 | docs: task report for the ovumcy predict prototype | TASK_REPORT.md (1) | Internal task report for the predict prototype; fork-only artifact. | intentional |
| `219b6b5d` | 2026-11-24 | test(services): cover the reminder path's untested notify, test-delivery and dial branches | internal/services (3) | Reminder-path notify/dial branch coverage; fork backlog item. | intentional |
| `ba770bd8` | 2026-11-24 | docs(changelog.d): fragment for the reminder-path branch tests | (1) | Changelog fragment for the reminder-path tests. | intentional |
| `bc98a420` | 2026-11-24 | docs: document read-only export/summary/trends/predict operator CLI commands | README.md docs/cycle-prediction.md docs/self-hosted.md (3) | README/docs for the fork-only export/summary/trends/predict CLI commands. | intentional |
| `71312a3f` | 2026-11-25 | agent: agent/followup-trends-zero-days-20261125-1129 docs: trends counts both halves over completed cycles with no minimum, so a zero-day phase is empty, not withheld | README.md docs/self-hosted.md (2) | Docs wording for the fork-only trends zero-day phase. | intentional |
| `01655d86` | 2026-11-25 | test(services,i18n): cover the day cycle-factor chip surfaces and their copy | internal/i18n internal/services (3) | Day cycle-factor chip coverage and copy; fork backlog item. | intentional |
| `b7b22a45` | 2026-11-25 | test(models): satisfy staticcheck SA4006 in symptom_test (#3) | THIRD_PARTY_LICENSES.md internal/cli internal/models internal/services (8) | staticcheck SA4006 repair so fork CI lint passes; upstream lints its own tree. | intentional |
| `c48dd68c` | 2026-11-25 | fix(deps): Go 1.27.4, golang.org/x/net v0.63.0 (#5) | .github/actions .github/workflows Dockerfile README.md THIRD_PARTY_LICENSES.md (11) | Go 1.27.4 / x/net v0.63.0 bump for the fork build; mirrors upstream fixes, kept so the fork builds. | intentional |
| `424d9edf` | 2026-11-25 | fix: carry the trends docs fragment and rebase onto main's CI fixes | (1) | Carries the trends docs fragment across a fork rebase. | intentional |
| `883cb22c` | 2026-11-26 | test(services): cover the day enum IsValid/Normalize pairs for every accepted spelling | internal/services (2) | Day enum IsValid/Normalize coverage; fork backlog item. | intentional |
| `2364bca7` | 2026-11-27 | test(i18n): pin Accept-Language negotiation order, q-stripping and fallback | internal/i18n (2) | Pins Accept-Language negotiation; fork backlog item. | intentional |
| `c0e83750` | 2026-11-29 | test(services): pin the CSV import/export label vocabulary | internal/services (2) | Pins the CSV import/export label vocabulary; fork backlog item. | intentional |
| `a33e23fc` | 2026-11-30 | feat: add a read-only upstream-sync drift check with a hermetic test | scripts/upstream-sync.sh scripts/upstreamsync (3) | Fork-only drift check script and its hermetic test. | intentional |
| `be714517` | 2026-11-30 | docs: classify the fork's delta from canonical upstream | docs/fork-delta.md (1) | Fork-only docs/fork-delta.md classification of the fork delta. | intentional |
| `2a2348df` | 2026-11-30 | docs: correct the fork-delta doc's remote layout and drift-check invocation | docs/fork-delta.md (2) | Corrects the fork-delta doc's remote layout; fork-only doc. | intentional |
| `a5aeef90` | 2026-12-03 | test(services): cover the day cycle factor presentation helpers | internal/services (2) | Day cycle-factor presentation helper coverage; fork backlog item. | intentional |
| `121fc759` | 2026-12-03 | fix(changelog.d): use the 'none' header for the test-only cycle-factor fragment | (1) | Fixes a fork changelog fragment header. | intentional |
| `ec32eeca` | 2026-12-03 | fix(deps): cross-spawn 7.0.6 -> 7.1.2 for CVE-2026-137199 (trivy-fs) | package-lock.json (1) | cross-spawn CVE bump in package-lock.json for the fork's Trivy gate. | intentional |
| `6cbcdc4f` | 2026-12-03 | fix(security): allowlist the rotate-secret test fixture keys by exact value (gitleaks) | .gitleaks.toml (1) | Gitleaks allowlist for the fork's rotate-secret test fixtures. | intentional |
| `aec71a4b` | 2026-12-03 | feat(stats): report the recorded temperature-shift timing band | internal/api internal/i18n internal/services internal/templates (15) | Temperature-shift timing band on /stats; fork feature (fork-only stats work). | intentional |
| `17fb7b43` | 2026-12-03 | docs: report the shift-timing statement work | TASK_REPORT.md (1) | Internal task report for the shift-timing work; fork-only artifact. | intentional |
| `efce459c` | 2026-12-03 | fix: keep the shift-timing fixture to one daily log per date | internal/api internal/services (2) | Test-fixture fix for the fork-only shift-timing band. | intentional |
| `c5844fbd` | 2026-12-03 | fix: cover the shift-timing band's shrinking minimum | internal/services (1) | Covers the fork-only shift-timing band's shrinking minimum. | intentional |
| `676a56fb` | 2026-12-05 | feat(stats): report the luteal phase length across completed cycles | internal/i18n internal/services internal/templates (9) | Luteal phase length statement on /stats; fork feature. | intentional |
| `b0956aba` | 2026-12-05 | test(services): pin the luteal-length statement and its gates | internal/services (2) | Pins the fork-only luteal-length statement. | intentional |
| `ce0fc0e8` | 2026-12-05 | test: render the luteal-length statement and read it back off /stats | internal/api internal/templates (2) | Renders the fork-only luteal-length statement on /stats. | intentional |
| `94a45cb7` | 2026-12-05 | docs: changelog fragment and report for the luteal-length statement | TASK_REPORT.md (2) | Changelog fragment and report for the fork-only luteal-length work. | intentional |
| `d6dc0dab` | 2026-12-05 | style: align the Median field with its block | internal/services (1) | gofmt alignment of the fork-only Median field. | intentional |
| `435d9b36` | 2026-12-05 | fix(stats): close the statement list item tag after the band attribute | internal/templates (1) | Template tag fix for the fork-only statement list item. | intentional |
| `820f03a3` | 2026-12-09 | fix(services): a query-only back link no longer points at the current page (#18) | internal/services (3) | Query-only back-link fix (#18); fork fix, no upstream PR. | intentional |
| `6727aa85` | 2026-12-10 | fix(services): reserve the continuation space when folding .ics lines (#35) | internal/cli internal/services (5) | .ics line-folding continuation-space fix (#35); fork fix, no upstream PR. | intentional |
| `1a5dfc05` | 2026-12-10 | agent: enhance-ovumcy-cyclehistory — cycle history on /stats and CSV export (#9) | docs/openapi.yaml docs/proposals docs/security internal/api internal/i18n (18) | Cycle history on /stats and CSV export (#9); fork feature. | intentional |
| `a10044f8` | 2026-12-10 | agent/feature ovumcy notify preflight 20261127 0815 (#17) | TASK_REPORT.md docs/SECURITY_INVARIANTS.md docs/notifications.md docs/self-hosted.md internal/bootstrap (12) | 'ovumcy notify preflight' CLI (#17); fork operator tooling. | intentional |
| `d21509f6` | 2026-12-10 | feat(stats): pure-SVG cycle length & luteal phase trend sparkline card (#33) | eslint.config.mjs internal/api internal/i18n internal/services (22) | Pure-SVG cycle length & luteal trend sparkline card (#33); fork feature. | intentional |
| `33e014b4` | 2026-12-13 | chore(agents): add token-reduction guardrails and lean AGENTS.md (#42) | .gitignore AGENTS.md scripts/agent-explore.sh scripts/agent-run.sh (4) | Token-reduction guardrails and lean AGENTS.md (#42); fork agent guide. | intentional |
| `bc8cc5bb` | 2026-12-14 | [claude-roadmap] fix(cli): read-only, timezone-aware report commands; reject --id 0 (#46) | .github/workflows AGENTS.md Dockerfile README.md THIRD_PARTY_LICENSES.md (20) | Read-only, timezone-aware CLI report commands; reject --id 0 (#46); fork operator tooling fix. | intentional |
| `6a686014` | 2026-12-14 | refactor(web): split oversized JS sources into smaller modules (#47) | .gitattributes eslint.config.mjs scripts/build-js.mjs web/src (18) | Splits oversized JS sources into modules (#47); fork refactor. | intentional |
| `77e67d1f` | 2026-12-14 | refactor(web): split input.css into ordered partials (#48) | web/src (18) | Splits input.css into ordered partials (#48); fork refactor. | intentional |
| `0b1d7521` | 2026-12-14 | test(cmd): split main_test.go by topic (#49) | SECURITY.md cmd/ovumcy docs/gdpr.md (12) | Splits cmd main_test.go by topic (#49); fork test refactor. | intentional |
| `9f0d50fa` | 2026-12-14 | refactor(db): split migrations.go (#50) | internal/db (4) | Splits migrations.go (#50); fork refactor. | intentional |
| `0d0cee03` | 2026-12-14 | refactor(db): split the user repository by concern (#51) | internal/api internal/db internal/services (14) | Splits the user repository by concern (#51); fork refactor. | intentional |
| `377a3654` | 2026-12-14 | test(services): split the restore-fence tests by path (#53) | SECURITY.md internal/services (5) | Splits the restore-fence tests by path (#53); fork test refactor. | intentional |
| `364d542e` | 2026-12-14 | test(services): split the calendar-day tests by subject (#54) | internal/services (3) | Splits the calendar-day tests by subject (#54); fork test refactor. | intentional |
| `0c49ec61` | 2026-12-14 | test(db): move the embedded-migration checks out of the bootstrap tests (#55) | internal/db (3) | Moves the embedded-migration checks out of the bootstrap tests (#55); fork test refactor. | intentional |
| `04e317d3` | 2026-12-14 | test(services): split the notify-pass tests by concern (#56) | SECURITY.md internal/services (5) | Splits the notify-pass tests by concern (#56); fork test refactor. | intentional |
| `b07eab50` | 2026-12-14 | test(api): split the OIDC regression tests by flow (#52) | SECURITY.md internal/api (5) | Splits the OIDC regression tests by flow (#52); fork test refactor. | intentional |
| `ecbe67b4` | 2026-12-15 | agent/feature ovumcy doctor summary 20261210 1426 (#41) | README.md docs/cycle-prediction.md docs/openapi.yaml (43) | 'ovumcy doctor' clinician-visit summary and luteal prediction (#41); fork operator tooling. | intentional |
| `a9fa34ba` | 2026-12-15 | agent/adopt ovumcy rotate secret 20261202 2019 (#25) | CLAUDE.md README.md cmd/ovumcy docs/security (18) | 'ovumcy rotate-secret' to carry encrypted webhook URLs and TOTP secrets across a SECRET_KEY rotation (#25); fork operator tooling. | intentional |
| `84e8b394` | 2026-12-15 | ci: add timeout-minutes to every job and tighten loose ones (#40) | .github/workflows (11) | timeout-minutes on every fork CI job (#40); fork CI. | intentional |
| `db308457` | 2026-12-15 | docs(agents): fold CLAUDE.md into AGENTS.md and remove the duplicate guide (#43) | AGENTS.md CLAUDE.md (3) | Folds CLAUDE.md into AGENTS.md (#43); fork agent guide. | intentional |
| `976eba4a` | 2026-12-15 | agent/feature ovumcy cyclesummary 20261128 1517 (#19) | docs/openapi.yaml internal/api internal/services (10) | Cycle history summary on /stats (#19); fork feature. | intentional |
| `cd5d4616` | 2026-12-15 | feat: add ovumcy backup --out for a consistent live SQLite snapshot (VACUUM INTO) (#27) | README.md cmd/ovumcy docs/self-hosted.md internal/cli (8) | 'ovumcy backup --out' live SQLite snapshot via VACUUM INTO (#27); fork operator tooling. | intentional |
| `c3945989` | 2026-12-20 | [agy-opus-roadmap] fix(security): rate-limit the webhook test probe on its own budget (#59) | README.md cmd/ovumcy docker-compose.yml docs/security internal/api (17) | Rate-limits the fork-only webhook test probe on its own budget (#59). | intentional |
| `587f6d07` | 2026-12-20 | agent/planner scout ovumcy ics V5Obgp cifix (#58) | README.md docs/notifications.md docs/proposals internal/api internal/i18n (20) | ICS cycle-history scout fix-ups (#58); fork feature. | intentional |
