#!/usr/bin/env bash
#
# scripts/upstream-sync.sh — read-only upstream drift check for the ovumcy fork.
#
# It never merges and never pushes. In --dry-run (the only supported mode) it:
#   1. fetches the upstream remote (canonical ovumcy/ovumcy-web by default),
#   2. reports how many commits the fork is ahead of / behind upstream,
#   3. reports the conflict surface a merge would touch, computed with a
#      read-only `git merge-tree` dry check, and
#   4. exits non-zero when the total drift exceeds a configurable threshold or
#      when a merge would conflict.
#
# Exit codes:
#   0  within threshold and no conflicts (or no upstream remote configured)
#   1  drift exceeds the threshold, or a merge would conflict
#   2  usage / argument error
#
# Configuration (env vars, overridable by flags):
#   UPSTREAM_SYNC_DRIFT_THRESHOLD  max allowed ahead+behind commits (default 25)
#   UPSTREAM_SYNC_REMOTE           upstream remote name          (default upstream)
#   UPSTREAM_SYNC_BRANCH           branch to compare             (default main)
#
set -euo pipefail

THRESHOLD="${UPSTREAM_SYNC_DRIFT_THRESHOLD:-25}"
UPSTREAM="${UPSTREAM_SYNC_REMOTE:-upstream}"
BRANCH="${UPSTREAM_SYNC_BRANCH:-main}"
DRY_RUN=0

usage() {
  cat <<'EOF'
Usage: scripts/upstream-sync.sh --dry-run [options]

Read-only upstream drift check. Never merges, never pushes.

Options:
  --dry-run                Required. Confirm the read-only mode.
  --threshold N            Max allowed ahead+behind commits (default: env
                           UPSTREAM_SYNC_DRIFT_THRESHOLD, else 25).
  --upstream <remote>      Upstream remote name (default: upstream).
  --branch <name>          Branch to compare (default: main).
  -h, --help               Show this help and exit.

Exit: 0 within threshold / no conflict, 1 drift or conflict, 2 usage error.
EOF
}

die_usage() {
  echo "upstream-sync: $1" >&2
  usage >&2
  exit 2
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    --threshold)
      [[ $# -ge 2 ]] || die_usage "--threshold needs a value"
      THRESHOLD="$2"
      shift 2
      ;;
    --upstream)
      [[ $# -ge 2 ]] || die_usage "--upstream needs a value"
      UPSTREAM="$2"
      shift 2
      ;;
    --branch)
      [[ $# -ge 2 ]] || die_usage "--branch needs a value"
      BRANCH="$2"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      die_usage "unknown argument: $1"
      ;;
  esac
done

if [[ "$DRY_RUN" -ne 1 ]]; then
  die_usage "only --dry-run is supported (this tool never merges or pushes)"
fi

case "$THRESHOLD" in
  ''|*[!0-9]*)
    die_usage "--threshold must be a non-negative integer, got: $THRESHOLD"
    ;;
esac

# Refuse to run outside a git work tree.
if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  echo "upstream-sync: not inside a git work tree" >&2
  exit 2
fi

# Without an upstream remote there is nothing to compare against. Report it and
# succeed rather than failing: the fork is not obligated to configure one.
if ! git remote get-url "$UPSTREAM" >/dev/null 2>&1; then
  echo "upstream-sync: no '$UPSTREAM' remote configured; nothing to check" >&2
  exit 0
fi

if ! git rev-parse --verify --quiet "refs/heads/$BRANCH" >/dev/null 2>&1; then
  echo "upstream-sync: local branch '$BRANCH' does not exist" >&2
  exit 2
fi

# Fetch only (read-only): this updates the upstream tracking ref, nothing else.
if ! git fetch --no-tags --quiet "$UPSTREAM" "$BRANCH" >/dev/null 2>&1; then
  echo "upstream-sync: could not fetch '$UPSTREAM' '$BRANCH'" >&2
  exit 1
fi

LOCAL_REV="$(git rev-parse "refs/heads/$BRANCH")"
REMOTE_REV="$(git rev-parse "refs/remotes/$UPSTREAM/$BRANCH")"
BASE_REV="$(git merge-base "$LOCAL_REV" "$REMOTE_REV")"

# ahead  = commits the fork has that upstream does not
# behind = commits upstream has that the fork does not
AHEAD="$(git rev-list --count "$REMOTE_REV..$LOCAL_REV")"
BEHIND="$(git rev-list --count "$LOCAL_REV..$REMOTE_REV")"
DRIFT=$((AHEAD + BEHIND))

# Read-only merge dry check. The 3-argument form writes no objects and alters no
# refs. A genuine content/add conflict surfaces as a "changed in both" or
# "added in both" block (a file changed on both sides that git cannot line-merge);
# files that changed on both sides but merge cleanly are reported as "merged".
MERGE_TREE_OUT="$(git merge-tree "$BASE_REV" "$LOCAL_REV" "$REMOTE_REV" 2>/dev/null || true)"

CONFLICTS=0
CONFLICT_FILES=""
if printf '%s\n' "$MERGE_TREE_OUT" | grep -qE '^(changed in both|added in both)$'; then
  CONFLICTS=1
  CONFLICT_FILES="$(
    printf '%s\n' "$MERGE_TREE_OUT" | awk '
      /^(changed in both|added in both)$/ { blk = 1; next }
      /^merged$/                          { blk = 0; next }
      blk && /^  (base|our|their) / {
        line = $0
        sub(/^  (base|our|their) +[0-9]+ [0-9a-f]+ /, "", line)
        print line
      }
    ' | sort -u
  )"
fi

CONFLICT_COUNT=0
if [[ -n "$CONFLICT_FILES" ]]; then
  CONFLICT_COUNT="$(printf '%s\n' "$CONFLICT_FILES" | grep -c . || true)"
fi

echo "upstream-sync (dry-run): read-only, no merge, no push"
echo "  upstream remote : $UPSTREAM"
echo "  branch          : $BRANCH"
echo "  local           : $LOCAL_REV"
echo "  upstream        : $REMOTE_REV"
echo "  merge-base      : $BASE_REV"
echo "  ahead (fork)    : $AHEAD"
echo "  behind (upstrm) : $BEHIND"
echo "  drift (total)   : $DRIFT"
echo "  threshold       : $THRESHOLD"
echo "  conflict files  : $CONFLICT_COUNT"
if [[ -n "$CONFLICT_FILES" ]]; then
  while IFS= read -r conflict_file; do
    printf '    %s\n' "$conflict_file"
  done <<< "$CONFLICT_FILES"
fi

STATUS=0

if [[ "$DRIFT" -gt "$THRESHOLD" ]]; then
  echo "upstream-sync: drift $DRIFT exceeds threshold $THRESHOLD" >&2
  STATUS=1
fi

if [[ "$CONFLICTS" -eq 1 ]]; then
  echo "upstream-sync: a merge would conflict ($CONFLICT_COUNT file(s))" >&2
  STATUS=1
fi

if [[ "$STATUS" -eq 0 ]]; then
  echo "upstream-sync: OK (within threshold, no conflicts)"
fi

exit "$STATUS"
