### Internal

- **`docs/fork-delta.md` described a remote layout the checkout does not have.** Its scope section
  claimed "`origin` points at the fork itself" and that "no `fork/main` ref exists", so the fork-only
  range had to be reconstructed from authorship alone. The layout is `origin` = canonical upstream
  (`https://github.com/ovumcy/ovumcy-web`) and `fork` = the fork
  (`git@github.com:ouryuk/ovumcy-web.git`), whose `fork/main` resolves to `c48dd68c` — so the range
  `origin/main..fork/main` resolves literally, and it selects exactly the 42 commits the document
  already lists.
- **The monthly sync policy now names the remote the drift check needs.** `scripts/upstream-sync.sh`
  defaults to the remote `upstream`, which is not configured here: it printed "no 'upstream' remote
  configured; nothing to check" and exited 0 — a green run that checked nothing. The policy now
  spells out `--upstream origin` (equivalently `UPSTREAM_SYNC_REMOTE=origin`), and the alternative
  of adding an `upstream` remote pointing at canonical `ovumcy/ovumcy-web`.
