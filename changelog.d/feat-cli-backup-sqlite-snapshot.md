### Added

- **`ovumcy backup --out <file>` takes a consistent SQLite snapshot with the app still running.**
  Until now the only supported SQLite backup was a whole-volume archive taken with the app
  stopped, because a WAL checkpoint racing a live `tar` or file copy yields an archive that is
  missing committed rows or holds an essentially empty `ovumcy.db`. The new subcommand runs
  `VACUUM INTO` against the live database, which reads one transaction's view of it and writes a
  single checkpointed file in rollback-journal mode — no `-wal`/`-shm` sidecars — that is safe to
  copy off-host as one unit. It refuses to overwrite an existing `--out` file, refuses non-SQLite
  drivers with a pointer at the `pg_dump` flow, tightens the snapshot to mode `0600`, fsyncs it
  before reporting, prints the file size and the `users`/`daily_logs`/`symptom_types` row counts
  (or a versioned `ovumcy-backup/v1` JSON document with `--json`), and never opens the restore
  fence, which must not travel with a database backup. The stopped-app tar flow remains the
  volume-level restore path; `backup` is the no-downtime alternative for the database itself.
