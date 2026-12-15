package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/ovumcy/ovumcy-web/internal/db"
	"github.com/ovumcy/ovumcy-web/internal/models"
	"github.com/ovumcy/ovumcy-web/internal/security"
	"gorm.io/gorm"
)

// countBackupRows counts one table in a database file opened standalone —
// no WAL pragma, no migrations — which is also how an operator's tooling
// would open a snapshot copied off-host.
func countBackupRows(t *testing.T, path string, table string) int64 {
	t.Helper()
	database, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatalf("open snapshot %s: %v", path, err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("snapshot pool: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()
	var count int64
	if err := database.Table(table).Count(&count).Error; err != nil {
		t.Fatalf("count %s in snapshot: %v", table, err)
	}
	return count
}

func backupPragma(t *testing.T, path string, pragma string) string {
	t.Helper()
	database, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatalf("open snapshot %s: %v", path, err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("snapshot pool: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()
	var result string
	if err := database.Raw("PRAGMA " + pragma).Scan(&result).Error; err != nil {
		t.Fatalf("pragma %s on snapshot: %v", pragma, err)
	}
	return result
}

func TestRunBackupCommandSnapshotsCommittedRowsWhileAnotherConnectionWrites(t *testing.T) {
	t.Parallel()

	databasePath := createCLIUsersDatabase(t)
	user := seedExportFixture(t, databasePath)
	out := filepath.Join(t.TempDir(), "ovumcy-snapshot.db")

	// A second connection standing in for the running app: one write COMMITTED
	// into the WAL and still un-checkpointed when the backup runs, and one
	// write held OPEN in a transaction the snapshot must not contain.
	writer, err := db.OpenDatabase(db.Config{Driver: db.DriverSQLite, SQLitePath: databasePath})
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	writerSQL, err := writer.DB()
	if err != nil {
		t.Fatalf("writer pool: %v", err)
	}
	defer func() { _ = writerSQL.Close() }()
	committed := models.DailyLog{UserID: user.ID, Date: time.Date(2026, time.March, 12, 0, 0, 0, 0, time.UTC), Notes: "committed before backup"}
	if err := writer.Create(&committed).Error; err != nil {
		t.Fatalf("committed write: %v", err)
	}
	tx := writer.Begin()
	if tx.Error != nil {
		t.Fatalf("begin open write: %v", tx.Error)
	}
	open := models.DailyLog{UserID: user.ID, Date: time.Date(2026, time.March, 13, 0, 0, 0, 0, time.UTC), Notes: "uncommitted during backup"}
	if err := tx.Create(&open).Error; err != nil {
		t.Fatalf("open write: %v", err)
	}
	defer func() { _ = tx.Rollback().Error }()

	var output bytes.Buffer
	if err := runBackupCommand(db.Config{Driver: db.DriverSQLite, SQLitePath: databasePath}, []string{"--out", out}, &output); err != nil {
		t.Fatalf("runBackupCommand returned error: %v", err)
	}
	if !strings.Contains(output.String(), "backup written to "+out) || !strings.Contains(output.String(), "daily_logs=2") {
		t.Fatalf("unexpected text report: %q", output.String())
	}
	if tx.Rollback().Error != nil {
		t.Fatalf("rollback open write: %v", tx.Error)
	}

	if got := countBackupRows(t, out, "daily_logs"); got != 2 {
		t.Fatalf("snapshot holds %d daily logs, want 2 (fixture + committed, open write excluded)", got)
	}
	var leaked int64
	if err := openSnapshotRaw(t, out).Raw("SELECT count(*) FROM daily_logs WHERE notes = ?", "uncommitted during backup").Scan(&leaked).Error; err != nil {
		t.Fatalf("query snapshot: %v", err)
	}
	if leaked != 0 {
		t.Fatalf("snapshot contains the uncommitted write (%d rows)", leaked)
	}
	if _, err := os.Stat(out + "-wal"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("snapshot should not need a -wal sidecar, stat err=%v", err)
	}
	if _, err := os.Stat(out + "-shm"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("snapshot should not need a -shm sidecar, stat err=%v", err)
	}
}

func openSnapshotRaw(t *testing.T, path string) *gorm.DB {
	t.Helper()
	database, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatalf("open snapshot %s: %v", path, err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("snapshot pool: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return database
}

func TestRunBackupCommandSnapshotOpensStandaloneAndReportsJSON(t *testing.T) {
	t.Parallel()

	databasePath := createCLIUsersDatabase(t)
	seedExportFixture(t, databasePath)
	out := filepath.Join(t.TempDir(), "snapshot", "ovumcy.db")

	var output bytes.Buffer
	if err := runBackupCommand(db.Config{Driver: db.DriverSQLite, SQLitePath: databasePath}, []string{"--out=" + out, "--json"}, &output); err != nil {
		t.Fatalf("runBackupCommand returned error: %v", err)
	}

	var report BackupReport
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatalf("output is not valid JSON: %v", err)
	}
	if report.Schema != "ovumcy-backup/v1" || report.Path != out {
		t.Fatalf("unexpected report header: %+v", report)
	}
	if report.Rows["users"] != 1 || report.Rows["daily_logs"] != 1 || report.Rows["symptom_types"] != 1 {
		t.Fatalf("unexpected row counts: %+v", report.Rows)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatalf("stat snapshot: %v", err)
	}
	if info.Size() == 0 || info.Size() != report.Bytes {
		t.Fatalf("report bytes %d, file is %d bytes", report.Bytes, info.Size())
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("snapshot mode is %o, want 600", mode)
	}

	if got := backupPragma(t, out, "integrity_check"); got != "ok" {
		t.Fatalf("integrity_check = %q, want ok", got)
	}
	if got := backupPragma(t, out, "journal_mode"); got != "delete" {
		t.Fatalf("journal_mode = %q, want delete (checkpointed, no WAL sidecars)", got)
	}
}

func TestRunBackupCommandRefusesToOverwriteExistingTarget(t *testing.T) {
	t.Parallel()

	databasePath := createCLIUsersDatabase(t)
	seedExportFixture(t, databasePath)
	existing := filepath.Join(t.TempDir(), "existing.db")
	if err := os.WriteFile(existing, []byte("previous backup"), 0o600); err != nil {
		t.Fatalf("write existing: %v", err)
	}

	var output bytes.Buffer
	err := runBackupCommand(db.Config{Driver: db.DriverSQLite, SQLitePath: databasePath}, []string{"--out", existing}, &output)
	if err == nil || !strings.Contains(err.Error(), "refusing to overwrite") || !strings.Contains(err.Error(), existing) {
		t.Fatalf("expected refusal naming %s, got %v", existing, err)
	}
	contents, err := os.ReadFile(existing)
	if err != nil {
		t.Fatalf("read existing: %v", err)
	}
	if string(contents) != "previous backup" {
		t.Fatalf("existing target was modified: %q", contents)
	}
}

func TestRunBackupCommandRefusesNonSQLiteDriver(t *testing.T) {
	t.Parallel()

	err := RunBackupCommand(db.Config{Driver: db.DriverPostgres, PostgresURL: "postgres://invalid"}, []string{"--out", filepath.Join(t.TempDir(), "x.db")})
	if err == nil || !strings.Contains(err.Error(), "pg_dump") || !strings.Contains(err.Error(), "docs/self-hosted.md") {
		t.Fatalf("expected pg_dump guidance, got %v", err)
	}
}

func TestRunBackupCommandArgumentErrorsUseStableUsage(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{},
		{"--out"},
		{"--out", "  "},
		{"--json"},
		{"--out=a", "--json=yes"},
		{"--out", "a", "--bogus"},
		{"extra", "--out", "a"},
	} {
		err := RunBackupCommand(db.Config{Driver: db.DriverSQLite}, args)
		if err == nil || err.Error() != backupUsage {
			t.Fatalf("expected %q for %v, got %v", backupUsage, args, err)
		}
	}
}

// Not parallel: it sets CALENDAR_FEED_FENCE_PATH through t.Setenv, which
// testing.T forbids in a parallel test.
func TestRunBackupCommandNeverTouchesTheFencePath(t *testing.T) {
	databasePath := createCLIUsersDatabase(t)
	seedExportFixture(t, databasePath)
	fencePath := filepath.Join(t.TempDir(), "fence", "ovumcy-fence")
	t.Setenv(security.CalendarFeedFencePathEnv, fencePath)

	var output bytes.Buffer
	if err := runBackupCommand(db.Config{Driver: db.DriverSQLite, SQLitePath: databasePath}, []string{"--out", filepath.Join(t.TempDir(), "s.db")}, &output); err != nil {
		t.Fatalf("runBackupCommand returned error: %v", err)
	}
	if _, err := os.Lstat(fencePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup touched the fence path %s (err=%v); a restore fence must never travel with a database backup", fencePath, err)
	}
}
