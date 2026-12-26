# AGENTS.md — ovumcy-web

Keep project instructions in `AGENTS.md` only. Never create `CLAUDE.md`, `GEMINI.md`, or separate agent-specific rules.

Self-hosted cycle-tracking web app: Go 1.27.5 backend (Fiber v3, GORM with Postgres via pgx / SQLite via glebarez) + server-rendered templates and vanilla-JS frontend bundle (no framework; bundled by `scripts/build-js.mjs` / `build-css.mjs`). Auth: OIDC (`go-oidc`) + TOTP (`pquerna/otp`), JWT. Tests: Go stdlib + `pgregory.net/rapid` (property-based), Playwright for e2e.

## Pinned Invariants
- **Verify Go (local):** never run the full `go test ./...` locally — the whole-suite binary saturates a core + ~3 GB on the 4-core homelab host (2026-11-19); the full suite runs on GitHub Actions (`ci.yml`). Locally run, via `./scripts/agent-run.sh`:
  - `gofmt -l .` (must print nothing)
  - scoped vet past `node_modules/`, where a vendored JS dep ships a `.go` file: `go vet ./cmd/... ./internal/... ./migrations/... ./scripts/... ./web/...`
  - `go build ./...`
  - targeted tests only while iterating: `go test ./internal/<pkg>/...` (narrow further with `-run TestName`)
- **Fork ledger:** this repo is a fork; every commit not on canonical upstream (`ovumcy/ovumcy-web` `main`) needs a row in `docs/UPSTREAM-PATCHES.md` (path, why, upstream link or `intentional`). Check with `git fetch --no-tags https://github.com/ovumcy/ovumcy-web.git main && go run ./scripts/upstream-patches -upstream FETCH_HEAD`; the `upstream-patches-ledger` CI job fails on a missing row. Never merge an upstream tag as a side effect of other work.
- **Verify JS/CSS/Types:** `./scripts/agent-run.sh npm run lint && ./scripts/agent-run.sh npm run test:unit` (build assets with `./scripts/agent-run.sh npm run build` when touching `web/src/`).
- **E2E (Playwright, via `scripts/run-e2e.mjs`):** `npm run e2e` (stable, chromium), `npm run e2e:fast`, `npm run e2e:postgres`, `npm run e2e:cross-browser`; run locally with `./scripts/agent-run.sh npm run <script>`.
- **Explore in 1 turn:** `./scripts/agent-explore.sh [pattern] [path]` or LSP tools (`gopls` / `tsserver`).
- **Strict types & linters:** Go code must be `gofmt`-clean and pass `golangci-lint` (`.golangci.yml`); JS/TS must pass `eslint --max-warnings=0` and `tsc --noEmit`. Never add `//nolint`, `any`, `as`, `!`, or eslint-disable comments.
- **Security & privacy:** never bypass CSRF guards (`csrf_exemption_guard_test.go`), never log health/PII data or secrets, never connect to a live production DB.
- **Verification policy:** no new example-based unit tests or new e2e tests; universal invariants get Go native fuzz tests (`func FuzzX`) or property tests; keep existing Playwright e2e & boundary suites intact.
- **Discipline:** minimal scoped diffs; conventional commits; terse factual replies.

## Completion
1. Run `scripts/agent-gate.sh` (`--fast` skips behavioral): bundle sync (`npm run build` + `web/static/` clean), `gofmt`, `go vet`, `deadcode`, `scripts/archcheck`, `go build ./...`, `npm run lint`, then `npm run test:unit` + targeted Go guard suites (`internal/{security,i18n,httpx}`). Baseline: `golangci-lint`/`staticcheck` and full `go test ./...` run in GitHub Actions `ci.yml` (host `~/go/bin` analyzers lag `go 1.27.5` export data).
2. Run the `diff-review` skill (`~/.agents/skills/diff-review/SKILL.md`) in a fresh session, diff-only.

## Layout
- `cmd/ovumcy/` — entry point (`go run ./cmd/ovumcy` to run locally)
- `internal/` — `api`, `bootstrap`, `cli`, `db`, `httpx`, `i18n`, `models`, `reminders`, `security`, `services`, `templates`, `testdb`
- `migrations/` — schema migrations
- `web/` — templates, `src/js`, `static/`
- `e2e/` — Playwright specs

## Deployment
Ships as a signed container `ghcr.io/ovumcy/ovumcy-web`: Cosign-signed (keyless via GH Actions OIDC) with SLSA provenance and an SBOM; local `docker-compose.yml` included. Runs on the homelab and sends reminders via the ntfy topic `ovumcy`. The reminder webhook URL (and each account's TOTP secret) is stored encrypted in the DB; `ovumcy rotate-secret` carries both across a `SECRET_KEY` rotation — without it they are lost.

## Compaction Guidance
Preserve across `/compact`:
1. Modified Go handlers/models/migrations, template routes, and `web/src/js` bundle interfaces.
2. Exact failing `go vet`/`go test`/`golangci-lint`/`eslint`/`tsc` file:line errors and `.agent-logs/` path.
3. Active invariants (`gofmt`, no `//nolint`/disable comments, CSRF guards, no prod DB access, no full local `go test ./...`).
4. Modified files and remaining checks.

## Pointers (Read On Demand)
- **Docs:** `README.md`, `TESTING.md`, `CONTRIBUTING.md`, `SECURITY.md`, `docs/`
- **Workflows & config:** `.github/workflows/`, `.golangci.yml`
