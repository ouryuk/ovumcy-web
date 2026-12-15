package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ovumcy/ovumcy-web/internal/db"
	"pgregory.net/rapid"
)

// For any --out nesting depth and either report format, a backup succeeds, lands
// owner-only, and the report names exactly the file that was written.
func TestRunBackupCommandReportMatchesTheSnapshotProperty(t *testing.T) {
	databasePath := createCLIUsersDatabase(t)
	seedExportFixture(t, databasePath)
	config := db.Config{Driver: db.DriverSQLite, SQLitePath: databasePath}
	root := t.TempDir()
	run := 0

	rapid.Check(t, func(rt *rapid.T) {
		run++
		depth := rapid.IntRange(0, 3).Draw(rt, "depth")
		asJSON := rapid.Bool().Draw(rt, "json")
		parts := []string{root, "run" + string(rune('a'+run%26)) + strings.Repeat("x", run/26)}
		for i := range depth {
			parts = append(parts, "d"+string(rune('a'+i)))
		}
		out := filepath.Join(append(parts, "ovumcy.db")...)

		args := []string{"--out", out}
		if asJSON {
			args = append(args, "--json")
		}
		var output bytes.Buffer
		if err := runBackupCommand(config, args, &output); err != nil {
			rt.Fatalf("backup failed: %v", err)
		}
		info, err := os.Stat(out)
		if err != nil {
			rt.Fatalf("snapshot missing: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			rt.Fatalf("snapshot mode %o, want 600", info.Mode().Perm())
		}
		if asJSON {
			var report BackupReport
			if err := json.Unmarshal(output.Bytes(), &report); err != nil {
				rt.Fatalf("not JSON: %v", err)
			}
			if report.Path != out || report.Bytes != info.Size() {
				rt.Fatalf("report %+v does not match the file (%d bytes)", report, info.Size())
			}
			return
		}
		text := output.String()
		if !strings.HasPrefix(text, "backup written to "+out+" (") || !strings.HasSuffix(text, "\n") {
			rt.Fatalf("unexpected text report %q", text)
		}
		// a second run onto the same target must be refused and leave the first intact
		if err := runBackupCommand(config, args, &output); err == nil {
			rt.Fatalf("overwriting an existing snapshot was allowed")
		}
		if after, err := os.Stat(out); err != nil || after.Size() != info.Size() {
			rt.Fatalf("existing snapshot was disturbed")
		}
	})
}

// finalizeBackupFile reports a missing file instead of pretending it synced.
func TestFinalizeBackupFileMissingPathProperty(t *testing.T) {
	root := t.TempDir()
	rapid.Check(t, func(rt *rapid.T) {
		name := rapid.StringMatching(`[a-z]{1,12}`).Draw(rt, "name")
		if err := finalizeBackupFile(filepath.Join(root, name+".missing")); err == nil {
			rt.Fatalf("a missing snapshot must be an error")
		}
	})
}

// Every way the target can be unusable is an error naming the failing step,
// and never leaves a snapshot behind.
func TestRunBackupCommandRejectsUnusableTargetsProperty(t *testing.T) {
	databasePath := createCLIUsersDatabase(t)
	config := db.Config{Driver: db.DriverSQLite, SQLitePath: databasePath}
	root := t.TempDir()
	blocker := filepath.Join(root, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}

	readOnly := filepath.Join(root, "readonly")
	if err := os.Mkdir(readOnly, 0o500); err != nil {
		t.Fatalf("mkdir readonly: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0o700) })
	kinds := []string{"exists", "nul", "parent-is-file", "empty-args", "postgres"}
	if os.Geteuid() != 0 {
		kinds = append(kinds, "readonly-parent", "readonly-target")
	}

	run := 0
	rapid.Check(t, func(rt *rapid.T) {
		run++
		name := rapid.StringMatching(`[a-z]{1,10}`).Draw(rt, "name") + strings.Repeat("x", run)
		kind := rapid.SampledFrom(kinds).Draw(rt, "kind")
		out := filepath.Join(root, name+".db")
		args := []string{"--out", out}
		cfg := config
		want := ""
		switch kind {
		case "exists":
			if err := os.WriteFile(out, []byte("x"), 0o600); err != nil {
				rt.Fatalf("seed: %v", err)
			}
			want = "refusing to overwrite"
		case "nul":
			out = filepath.Join(root, name+"\x00.db")
			args = []string{"--out", out}
			want = "check backup target"
		case "parent-is-file":
			out = filepath.Join(blocker, name, "x.db")
			args = []string{"--out", out}
			want = "check backup target"
		case "readonly-parent":
			out = filepath.Join(readOnly, name, "x.db")
			args = []string{"--out", out}
			want = "create backup directory"
		case "readonly-target":
			out = filepath.Join(readOnly, name+".db")
			args = []string{"--out", out}
			want = "backup snapshot failed"
		case "empty-args":
			args = []string{" ", "", "--out", out, ""}
			cfg = db.Config{Driver: db.DriverSQLite, SQLitePath: filepath.Join(blocker, "no.db")}
			want = "database init failed"
		case "postgres":
			cfg = db.Config{Driver: db.DriverPostgres}
			want = "SQLite driver only"
		}
		err := runBackupCommand(cfg, args, nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			rt.Fatalf("%s: err = %v, want it to contain %q", kind, err, want)
		}
	})
}

// A nil writer falls back to stdout instead of panicking, in both formats.
func TestRunBackupCommandNilWriterProperty(t *testing.T) {
	databasePath := createCLIUsersDatabase(t)
	config := db.Config{Driver: db.DriverSQLite, SQLitePath: databasePath}
	root := t.TempDir()
	run := 0
	rapid.Check(t, func(rt *rapid.T) {
		run++
		args := []string{"--out", filepath.Join(root, "n"+strings.Repeat("x", run)+".db")}
		if rapid.Bool().Draw(rt, "json") {
			args = append(args, "--json")
		}
		if err := runBackupCommand(config, args, nil); err != nil {
			rt.Fatalf("backup with nil writer: %v", err)
		}
	})
}
