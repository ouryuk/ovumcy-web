### Fixed

- `export`, `summary`, `trends` and `predict` no longer apply database migrations:
  they open the database read-only and refuse a schema that is behind the binary.
- `summary`, `trends` and `predict` use the owner's stored timezone instead of UTC
  when no `--tz` is given.
- `--id 0` is now a usage error instead of falling back to the email address.
- `export --out` narrows an existing file to `0600`, and a failed write to
  standard output now fails the command.

### Security

- Build with Go 1.27.5 and `golang.org/x/net` v0.64.0 to clear `govulncheck` findings.
