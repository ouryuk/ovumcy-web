none

Documentation-only: the agent guide is now a single file. The pre-existing root
`CLAUDE.md` duplicated the commands, layout, deployment and docs sections of
`AGENTS.md` and contradicted its verify line — `CLAUDE.md` warned against
running the full `go test ./...` locally on the 4-core homelab host, while
`AGENTS.md` told agents to run exactly that. Its still-valuable content (the
local test-scope warning, the E2E commands, the layout map, the deployment and
`SECRET_KEY` note, the docs list) is folded into `AGENTS.md`, whose verify
invariant now says to run `gofmt`, a scoped `go vet`, `go build ./...` and
targeted `go test ./internal/<pkg>/...` locally and leave the full suite to
GitHub Actions. The stale "Go 1.26" line is corrected to Go 1.27.4 to match
`go.mod` and `README.md`, and the duplicate root file is deleted. No behaviour
change.
