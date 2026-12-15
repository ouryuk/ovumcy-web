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
		for i := 0; i < depth; i++ {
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
