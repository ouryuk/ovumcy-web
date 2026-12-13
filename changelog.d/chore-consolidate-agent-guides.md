none

No user-visible behaviour change. Two maintenance strands on one branch:

Documentation: the agent guide is now a single file. The pre-existing root
`CLAUDE.md` duplicated the commands, layout, deployment and docs sections of
`AGENTS.md` and contradicted its verify line — `CLAUDE.md` warned against
running the full `go test ./...` locally on the 4-core homelab host, while
`AGENTS.md` told agents to run exactly that. Its still-valuable content (the
local test-scope warning, the E2E commands, the layout map, the deployment and
`SECRET_KEY` note, the docs list) is folded into `AGENTS.md`, whose verify
invariant now says to run `gofmt`, a scoped `go vet`, `go build ./...` and
targeted `go test ./internal/<pkg>/...` locally and leave the full suite to
GitHub Actions. The stale "Go 1.26" line is corrected to match `go.mod`, and
the duplicate root file is deleted.

Security: the Go toolchain moves 1.27.4 → 1.27.5 (`go.mod`, the Docker
builder image, the README badge and requirements line), clearing six reachable
standard-library advisories (GO-2026-7037/7038/7039 among them) that failed
the govulncheck gate, and `golang.org/x/net` v0.63.0 → v0.64.0 (with
`x/crypto` v0.60.0) clears GO-2026-7051. `go run
./scripts/changelogd check` is green; the Dependencies section is assembled
from these bumps at release.
