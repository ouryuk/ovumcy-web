package db

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// The read-only open never changes what is on disk: it creates no database,
// applies no migration to a stale one, and refuses writes on a current one.
func TestOpenDatabaseReadOnlyNeverWrites(t *testing.T) {
	if _, err := OpenDatabaseReadOnly(Config{Driver: DriverSQLite}); err == nil {
		t.Fatal("accepted a config with no database path")
	}

	// A space and a '#' prove the path survives the file: URI form.
	directory := filepath.Join(t.TempDir(), "data #1")
	config := Config{Driver: DriverSQLite, SQLitePath: filepath.Join(directory, "ovumcy.db")}

	if _, err := OpenDatabaseReadOnly(config); err == nil {
		t.Fatal("opened a database that does not exist")
	}
	if _, err := os.Stat(directory); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read-only open created %s: %v", directory, err)
	}

	writable, err := OpenDatabase(config)
	if err != nil {
		t.Fatalf("OpenDatabase: %v", err)
	}
	t.Cleanup(func() { closeOpenedPool(writable) })

	readOnly, err := OpenDatabaseReadOnly(config)
	if err != nil {
		t.Fatalf("OpenDatabaseReadOnly: %v", err)
	}
	if err := readOnly.Exec("DELETE FROM schema_migrations").Error; err == nil {
		t.Fatal("a write succeeded on the read-only handle")
	}
	closeOpenedPool(readOnly)

	if err := writable.Exec("DELETE FROM schema_migrations").Error; err != nil {
		t.Fatalf("mark the schema stale: %v", err)
	}
	if _, err := OpenDatabaseReadOnly(config); err == nil {
		t.Fatal("opened a database with pending migrations")
	}
	versions, err := loadAppliedMigrationVersions(writable)
	if err != nil || len(versions) != 0 {
		t.Fatalf("read-only open applied migrations: %v %v", versions, err)
	}

	for _, breakage := range []string{
		"INSERT INTO schema_migrations(version, name) VALUES ('9999', 'from_the_future')",
		"DROP TABLE schema_migrations",
	} {
		if err := writable.Exec(breakage).Error; err != nil {
			t.Fatalf("%s: %v", breakage, err)
		}
		if _, err := OpenDatabaseReadOnly(config); err == nil {
			t.Fatalf("opened the database after %q", breakage)
		}
	}
}
