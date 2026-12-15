package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/db"
)

// backupUsage is the single usage string returned for every argument error so
// the contract is stable and testable, mirroring exportUsage.
const backupUsage = "usage: ovumcy backup --out <path> [--json]"

// backupTables are the tables whose row counts the command reports. The counts
// are the operator's at-a-glance check that the snapshot is the database they
// meant to copy (a near-zero count is the "essentially empty ovumcy.db"
// symptom the stopped-app tar flow produces), nothing more. Cycles are not
// listed: they are derived from daily logs, never stored.
var backupTables = []string{"users", "daily_logs", "symptom_types"}

// backupOptions holds the parsed `backup` arguments.
type backupOptions struct {
	out  string
	json bool
}

// BackupReport is the payload `ovumcy backup --json` prints.
type BackupReport struct {
	Schema      string           `json:"schema"`
	GeneratedAt string           `json:"generated_at"`
	Path        string           `json:"path"`
	Bytes       int64            `json:"bytes"`
	Rows        map[string]int64 `json:"rows"`
}

// RunBackupCommand is the operator entry point for `ovumcy backup --out
// <path>`: it writes a consistent single-file snapshot of the SQLite database
// with `VACUUM INTO` while the app keeps running. Under WAL, `VACUUM INTO`
// reads one transaction's view of the database, so a checkpoint racing the
// copy cannot yield a file missing committed rows — the failure mode of a
// live `tar` or file copy (docs/self-hosted.md, Backup and Restore Contract).
// The result is a checkpointed, rollback-journal database with no `-wal`/`-shm`
// sidecars, safe to copy off-host as one file.
//
// It reads the database only: no secret is needed, the fence volume is never
// opened (a restore fence must not travel with a database backup), and an
// existing --out file is never overwritten.
func RunBackupCommand(databaseConfig db.Config, args []string) error {
	return runBackupCommand(databaseConfig, args, os.Stdout)
}

func runBackupCommand(databaseConfig db.Config, args []string, output io.Writer) error {
	opts, err := parseBackupArgs(args)
	if err != nil {
		return err
	}
	if !isSQLiteBackupDriver(databaseConfig.Driver) {
		return errors.New("backup supports the SQLite driver only; for Postgres take a pg_dump as described in docs/self-hosted.md (Backup and Restore Contract)")
	}
	// Refused before the database is even opened: VACUUM INTO fails on an
	// existing target anyway, and the operator must never lose a prior
	// snapshot to a typo in --out. A dangling symlink counts as existing.
	if _, err := os.Lstat(opts.out); err == nil {
		return fmt.Errorf("refusing to overwrite existing backup target %s", opts.out)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("check backup target: %w", err)
	}

	database, err := db.OpenDatabase(databaseConfig)
	if err != nil {
		return fmt.Errorf("database init failed: %w", err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		return fmt.Errorf("database init failed: %w", err) // codecov:ignore -- unreachable: gorm.DB.DB() only fails for a dialector without a *sql.DB, and OpenDatabase just built one
	}
	defer func() {
		_ = sqlDB.Close()
	}()

	// SQLite refuses to create the snapshot when its directory is missing
	// (SQLITE_CANTOPEN), and an operator's first `backups/2026-12-03.db`
	// almost always names a directory that does not exist yet; create it
	// with the same mode openSQLiteConnection gives the data directory.
	if err := os.MkdirAll(filepath.Dir(opts.out), 0o750); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}
	// The destination is bound as a parameter, never interpolated, and
	// VACUUM cannot run inside a transaction, so this is a plain Exec on the
	// pool rather than a GORM transaction.
	if err := database.Exec("VACUUM INTO ?", opts.out).Error; err != nil {
		return fmt.Errorf("backup snapshot failed: %w", err)
	}
	if err := finalizeBackupFile(opts.out); err != nil {
		return err // codecov:ignore -- unreachable without racing the filesystem: finalizeBackupFile is covered directly
	}

	info, err := os.Stat(opts.out)
	if err != nil {
		return fmt.Errorf("stat backup: %w", err) // codecov:ignore -- unreachable: the snapshot VACUUM INTO just created exists
	}
	rows := make(map[string]int64, len(backupTables))
	for _, table := range backupTables {
		var count int64
		if err := database.Table(table).Count(&count).Error; err != nil {
			return fmt.Errorf("count %s: %w", table, err) // codecov:ignore -- unreachable: every counted table was just copied into the snapshot, so it exists
		}
		rows[table] = count
	}

	report := BackupReport{
		Schema:      "ovumcy-backup/v1",
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Path:        opts.out,
		Bytes:       info.Size(),
		Rows:        rows,
	}
	if opts.json {
		payload, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return fmt.Errorf("render backup report: %w", err) // codecov:ignore -- unreachable: BackupReport holds only strings, ints and a map of ints, which always marshal
		}
		payload = append(payload, '\n')
		if output == nil {
			output = os.Stdout
		}
		_, _ = output.Write(payload)
		return nil
	}
	if output == nil {
		output = os.Stdout
	}
	_, _ = fmt.Fprintf(output, "backup written to %s (%d bytes)", report.Path, report.Bytes)
	for _, table := range backupTables {
		_, _ = fmt.Fprintf(output, ", %s=%d", table, rows[table])
	}
	_, _ = io.WriteString(output, "\n")
	return nil
}

// parseBackupArgs parses `backup --out <path> [--json]`. Flags accept both
// `--flag value` and `--flag=value`; --out is required, --json takes no value,
// and anything else returns backupUsage.
func parseBackupArgs(args []string) (backupOptions, error) {
	opts := backupOptions{}
	for index := 0; index < len(args); index++ {
		arg := strings.TrimSpace(args[index])
		if arg == "" {
			continue
		}
		if !strings.HasPrefix(arg, "--") {
			return backupOptions{}, errors.New(backupUsage)
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		switch name {
		case "out":
			if !hasValue {
				if index+1 >= len(args) {
					return backupOptions{}, errors.New(backupUsage)
				}
				index++
				value = strings.TrimSpace(args[index])
			}
			if value == "" {
				return backupOptions{}, errors.New(backupUsage)
			}
			opts.out = value
		case "json":
			if hasValue {
				return backupOptions{}, errors.New(backupUsage)
			}
			opts.json = true
		default:
			return backupOptions{}, errors.New(backupUsage)
		}
	}
	if opts.out == "" {
		return backupOptions{}, errors.New(backupUsage)
	}
	return opts, nil
}

// isSQLiteBackupDriver mirrors db.Config normalization: an unset driver is
// SQLite.
func isSQLiteBackupDriver(driver db.Driver) bool {
	normalized := strings.ToLower(strings.TrimSpace(string(driver)))
	return normalized == "" || normalized == string(db.DriverSQLite)
}

// finalizeBackupFile narrows the snapshot to owner-only (it is the whole
// database: password hashes, sealed webhook URLs, every owner's health data)
// and flushes it to stable storage before the command reports success, so a
// crash right after cannot leave a truncated file where the operator believes
// a backup is. The parent directory is synced too, so the new directory entry
// survives the same crash.
func finalizeBackupFile(path string) error {
	// #nosec G304 -- the path is the operator's own --out argument to a local CLI command; the file was created by this command.
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open backup: %w", err)
	}
	defer func() { _ = file.Close() }()
	if err := file.Chmod(0o600); err != nil {
		return fmt.Errorf("chmod backup: %w", err) // codecov:ignore -- unreachable on a regular file we just opened; only a failing disk gets here
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("fsync backup: %w", err) // codecov:ignore -- unreachable on a regular file we just opened; only a failing disk gets here
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close backup: %w", err) // codecov:ignore -- unreachable on a regular file we just opened; only a failing disk gets here
	}
	// #nosec G304 -- the directory containing the operator's own --out path.
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("open backup directory: %w", err) // codecov:ignore -- unreachable on a regular file we just opened; only a failing disk gets here
	}
	defer func() { _ = directory.Close() }()
	if err := directory.Sync(); err != nil {
		return fmt.Errorf("fsync backup directory: %w", err) // codecov:ignore -- unreachable on a regular file we just opened; only a failing disk gets here
	}
	return nil
}
