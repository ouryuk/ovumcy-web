# AGENTS.md — ovumcy-web

Keep project instructions in `AGENTS.md` only. Never create `CLAUDE.md`, `GEMINI.md`, or separate agent-specific rules.

Self-hosted cycle-tracking web app: Go 1.26 backend (Fiber v3, GORM with Postgres/SQLite) + server-rendered templates and vanilla-JS frontend bundle.

## Pinned Invariants
- **Verify Go:** `./scripts/agent-run.sh go vet ./... && ./scripts/agent-run.sh go test ./...` (targeted: `./scripts/agent-run.sh go test ./internal/<pkg>/...`).
- **Verify JS/CSS/Types:** `./scripts/agent-run.sh npm run lint && ./scripts/agent-run.sh npm run test:unit` (build assets with `./scripts/agent-run.sh npm run build` when touching `web/src/`).
- **Explore in 1 turn:** `./scripts/agent-explore.sh [pattern] [path]` or LSP tools (`gopls` / `tsserver`).
- **Strict types & linters:** Go code must be `gofmt`-clean and pass `golangci-lint` (`.golangci.yml`); JS/TS must pass `eslint --max-warnings=0` and `tsc --noEmit`. Never add `//nolint`, `any`, `as`, `!`, or eslint-disable comments.
- **Security & privacy:** never bypass CSRF guards (`csrf_exemption_guard_test.go`), never log health/PII data or secrets, never connect to a live production DB.
- **Verification policy:** no new example-based unit tests or new e2e tests; universal invariants get Go native fuzz tests (`func FuzzX`) or property tests; keep existing Playwright e2e & boundary suites intact.
- **Discipline:** minimal scoped diffs; conventional commits; terse factual replies.

## Compaction Guidance
Preserve across `/compact`:
1. Modified Go handlers/models/migrations, template routes, and `web/src/js` bundle interfaces.
2. Exact failing `go vet`/`go test`/`golangci-lint`/`eslint`/`tsc` file:line errors and `.agent-logs/` path.
3. Active invariants (`gofmt`, no `//nolint`/disable comments, CSRF guards, no prod DB access).
4. Modified files and remaining checks.

## Pointers (Read On Demand)
- **Docs & workflows:** `README.md`, `.golangci.yml`, `.github/workflows/`
