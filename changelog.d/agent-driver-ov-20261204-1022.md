### Security

- **The npm development lockfile lifts `cross-spawn` from 7.0.6 to 7.1.2**, clearing the
  two Trivy filesystem findings against `package-lock.json`: CVE-2026-137199 (CRITICAL) and
  CVE-2026-137198 (HIGH). The package is reached only through eslint's `^7.0.6` range, so the
  change is a lockfile-only update of that one entry; nothing else in the tree moves and the
  application bundle is unaffected.

### Internal

- **The gitleaks allowlist names the three rotate-secret test fixtures by exact value.**
  The `outgoing-secret-key-…`/`incoming-secret-key-…` SECRET_KEY pair in the rotation service
  and CLI tests, and the reversed-hex `OLD_SECRET_KEY` set in `cmd/ovumcy`'s main test, are
  self-describing literals that key nothing. They sit on an unmerged branch, but the full-history
  scan walks every fetched ref, so they failed the gitleaks job on every pull request opened
  while that branch exists. Per the configuration's standing policy they are exempted as
  values under `generic-api-key`, never by path, so a real secret in the same files is still
  caught.
- **The day cycle-factor catalogue and its label and icon resolvers are now pinned by tests.**
  Test-only, no user-visible effect: every supported factor key must resolve to a non-empty,
  pairwise-distinct translation key and icon, the catalogue handed to the page views must be a
  copy, and unknown values must fall back to an empty label and the neutral bullet.
