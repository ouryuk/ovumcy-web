### Dependencies

- **`cross-spawn` lifted to 7.1.2 in the lockfile**, clearing the two HIGH findings
  `trivy-fs` reported in `package-lock.json` (CVE-2026-137198 and CVE-2026-137199 against
  7.0.6). The new version is within the `^7.0.6` range its dependents declare; nothing is
  shipped from it.

### Internal

- **Three SECRET_KEY-rotation test fixtures are allowlisted by exact value in
  `.gitleaks.toml`.** They live on the `agent/adopt-ovumcy-rotate-secret-20261202-2019`
  branch (PR #25), which already carries the same three entries in its own copy of the
  file. The full-history scan reads the config at the checked-out HEAD while walking every
  fetched ref, so every other open PR failed gitleaks on them until that branch merges.
- **The sparkline unit suite needs a `document` for its two renderer cases.** jsdom
  supplies one for the duration of a callback; the geometry cases stay DOM-free. Two
  arithmetic expectations were wrong on the test side (a 25-day minimum and a `%%` escape).
- **`models.RoleViewer` does not exist**; the sparkline service test names a non-owner role
  by string.
