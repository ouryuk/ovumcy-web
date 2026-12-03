### Fixed

- **Dependency bump: `cross-spawn` 7.0.6 → 7.1.2 (lockfile-only).** A newly published
  HIGH/CRITICAL advisory against `cross-spawn@<7.1.0` turned the `trivy-fs` security job red on
  every branch; the fixed release is within the existing `^7.0.6` range, so only `package-lock.json`
  changes.
