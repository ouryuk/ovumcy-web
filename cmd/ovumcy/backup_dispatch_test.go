package main

import (
	"strings"
	"testing"

	"github.com/ovumcy/ovumcy-web/internal/db"
)

// `backup` dispatches exactly like `export`: the database config resolved the
// way boot resolves it, the flags passed through untouched, no secret read.
func TestBackupCommandDispatchesDatabaseConfigAndFlags(t *testing.T) {
	setValidBootEnv(t)
	t.Setenv("DB_PATH", "data/backup-dispatch.db")

	var gotConfig db.Config
	var gotArgs []string
	handled, err := tryRunCLICommandWithHandlers([]string{"backup", "--out", "snap.db", "--json"}, cliCommandHandlers{
		runBackup: func(config db.Config, args []string) error {
			gotConfig, gotArgs = config, args
			return nil
		},
	})
	if !handled || err != nil {
		t.Fatalf("expected backup to run, got (%t, %v)", handled, err)
	}
	if gotConfig.Driver != db.DriverSQLite || gotConfig.SQLitePath != "data/backup-dispatch.db" {
		t.Fatalf("unexpected database config: %+v", gotConfig)
	}
	if strings.Join(gotArgs, " ") != "--out snap.db --json" {
		t.Fatalf("unexpected args: %v", gotArgs)
	}
}

func TestBackupCommandRequiresItsHandler(t *testing.T) {
	setValidBootEnv(t)
	handled, err := tryRunCLICommandWithHandlers([]string{"backup", "--out", "snap.db"}, cliCommandHandlers{})
	if !handled || err == nil || !strings.Contains(err.Error(), "backup handler is required") {
		t.Fatalf("expected a missing-handler error, got (%t, %v)", handled, err)
	}
}
