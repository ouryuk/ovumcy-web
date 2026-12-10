### Internal

- **A read-only upstream drift check and a fork-delta ledger.** `scripts/upstream-sync.sh --dry-run`
  fetches the `upstream` remote, reports ahead/behind commit counts and the `git merge-tree`
  conflict surface, and exits non-zero when total drift exceeds a configurable threshold
  (`UPSTREAM_SYNC_DRIFT_THRESHOLD`, default 25) or when a merge would conflict. It only fetches —
  it never merges or pushes. `docs/fork-delta.md` classifies every fork-only commit as
  contribute / keep-local / drop, names the files and covering tests of each keep-local entry, and
  states a monthly sync policy. A hermetic test in `scripts/upstreamsync` drives the dry run
  against throwaway local git repositories.
