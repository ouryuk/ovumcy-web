### Internal

- **An enforced ledger of every fork-only commit.** `docs/UPSTREAM-PATCHES.md` carries one row per commit
  the fork has that canonical upstream does not — paths, why the fork keeps it, and an upstream link or
  `intentional` — seeded from `git rev-list upstream/main..HEAD`, merge commits included (104
  rows). The `upstream-patches-ledger` job (`.github/workflows/upstream-patches.yml`) runs
  `go run ./scripts/upstream-patches -upstream FETCH_HEAD` on pull requests, pushes to `main`, merge
  groups and weekly, and fails when a fork-only commit has no row, a row's paths do not match the
  commit, or a row breaks the schema; nothing is exempt. It fetches upstream's tip read-only and never
  merges a tag or pushes. Property tests in `scripts/upstream-patches` pin the gate's partition,
  key-length boundary and ledger parsing; one hermetic case builds a real repository with a root commit
  and a merge and drives the real `git rev-list` / `diff-tree` plumbing.
