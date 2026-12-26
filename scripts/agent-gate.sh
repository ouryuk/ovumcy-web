#!/usr/bin/env bash
# Mandatory completion gate: Schema -> Static -> Behavioral, in order, fail fast.
# Prints only failing lines and file:line pointers; raw output goes to .agent-logs/.
# Usage: scripts/agent-gate.sh [--fast]   (--fast skips the Behavioral stage; used by the Stop hook)
# Repo wiring: fill SCHEMA_CMD / STATIC_CMDS / BEHAVIORAL_CMD below (empty = stage not applicable).
set -uo pipefail
cd "$(git rev-parse --show-toplevel)" || exit 2

# ovumcy-web wiring (keep in sync with AGENTS.md "Completion")
# Note: golangci-lint and staticcheck run in GitHub Actions ci.yml (local ~/go/bin
# binaries built on go1.27.1 cannot decode go1.27.5 export data v5).
# Behavioral avoids full `go test ./...` per AGENTS.md host RAM/CPU limit.
SCHEMA_CMD="[ -d node_modules ] || { echo 'ERROR: node_modules missing (run npm ci)'; exit 1; }; npm run build && { git diff --exit-code -- web/static/ && [ -z \"\$(git status --porcelain -- web/static/)\" ] || { echo 'ERROR: stale web/static/ bundles (run npm run build)'; exit 1; }; }"
STATIC_CMDS=(
  "out=\$(gofmt -l cmd internal migrations scripts web); [ -z \"\$out\" ] || { printf 'gofmt error: %s\n' \$out; exit 1; }"
  "go vet ./cmd/... ./internal/... ./migrations/... ./scripts/... ./web/..."
  "findings=\$(\"\$(go env GOPATH)/bin/deadcode\" -test ./cmd/... ./internal/... ./migrations/... ./scripts/... ./web/...); [ -z \"\$findings\" ] || { printf '%s\n' \"\$findings\"; exit 1; }"
  "go run ./scripts/archcheck"
  "go build ./..."
  "npm run lint"
)
BEHAVIORAL_CMD="npm run test:unit && go test ./internal/security/... ./internal/i18n/... ./internal/httpx/..."

fast=0; [ "${1:-}" = "--fast" ] && fast=1
LOG_DIR=".agent-logs"; mkdir -p "$LOG_DIR"
ERR_RE='(error|fail|panic|fatal|assert|✗|FAIL|[A-Za-z0-9_./-]+:[0-9]+(:[0-9]+)?)'

stage() { # name cmd
  local name=$1 cmd=$2 log="$LOG_DIR/gate-$1.log"
  [ -z "$cmd" ] && return 0
  if timeout "${GATE_TIMEOUT:-600}" bash -c "$cmd" >"$log" 2>&1; then return 0; fi
  echo "GATE FAIL [$name]: $cmd (full log: $log)" >&2
  rg -i -m 40 "$ERR_RE" "$log" >&2 || tail -n 20 "$log" >&2
  exit 1
}

stage schema "$SCHEMA_CMD"
for c in "${STATIC_CMDS[@]}"; do stage static "$c"; done
[ "$fast" -eq 0 ] && stage behavioral "$BEHAVIORAL_CMD"
[ -z "$SCHEMA_CMD$BEHAVIORAL_CMD" ] && [ "${#STATIC_CMDS[@]}" -eq 0 ] && { echo "GATE UNWIRED: fill commands in scripts/agent-gate.sh" >&2; exit 1; }
echo "gate ok"
