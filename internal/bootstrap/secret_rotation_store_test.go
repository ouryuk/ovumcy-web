package bootstrap

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ovumcy/ovumcy-web/internal/db"
	"github.com/ovumcy/ovumcy-web/internal/services"
)

// openSecretRotationStoreForTest opens a migrated SQLite database, builds the
// store, and returns a function that closes the pool underneath it so a case
// can put the handle into the one state its error branches are reachable from.
func openSecretRotationStoreForTest(t *testing.T) (store services.SecretRotationStore, closePool func()) {
	t.Helper()
	database, err := db.OpenDatabase(db.Config{Driver: db.DriverSQLite, SQLitePath: filepath.Join(t.TempDir(), "rotation-store.db")})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("open sql db: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return BuildSecretRotationStore(database), func() { _ = sqlDB.Close() }
}

func TestSecretRotationStoreListsOnlyRowsWithAStoredField(t *testing.T) {
	store, _ := openSecretRotationStoreForTest(t)

	// The query is what is under test: no rows at all on a fresh database,
	// and an empty/NULL pair is not a row to rotate.
	rows, err := store.LoadSecretRotationRows(context.Background())
	if err != nil {
		t.Fatalf("LoadSecretRotationRows(): %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("a fresh database lists %d rows, want 0", len(rows))
	}
	if !strings.Contains(nonEmptyEncryptedRowsFilter, "totp_secret <> ''") || !strings.Contains(nonEmptyEncryptedRowsFilter, "webhook_url <> ''") {
		t.Fatalf("the filter must skip empty values in both columns: %q", nonEmptyEncryptedRowsFilter)
	}
}

func TestSecretRotationStoreSurfacesAQueryFailure(t *testing.T) {
	store, closePool := openSecretRotationStoreForTest(t)
	closePool()

	if _, err := store.LoadSecretRotationRows(context.Background()); err == nil {
		t.Fatal("expected the query failure to surface once the pool is closed")
	}
	err := store.InTransaction(context.Background(), func(services.SecretRotationTransaction) error {
		t.Fatal("the callback must not run when the transaction cannot be opened")
		return nil
	})
	if err == nil {
		t.Fatal("expected the transaction failure to surface once the pool is closed")
	}
}
