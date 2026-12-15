package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/db"
	"github.com/ovumcy/ovumcy-web/internal/models"
)

// No --id value may parse to the zero id: zero means "--id was not given" and
// would fall through to the email lookup.
func FuzzReportIDNeverZero(f *testing.F) {
	for _, seed := range []string{"0", "00", "7", "-1", "", "18446744073709551616"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		id, ok := parseReportID(value)
		if ok != (id != 0) {
			t.Fatalf("parseReportID(%q) = %d, %v", value, id, ok)
		}
		if parsed, err := strconv.ParseUint(value, 10, 64); err == nil && parsed == 0 {
			for name, parse := range map[string]func([]string) error{
				"export":  func(a []string) error { _, err := parseExportArgs(a); return err },
				"summary": func(a []string) error { _, err := parseSummaryArgs(a); return err },
				"trends":  func(a []string) error { _, err := parseTrendsArgs(a); return err },
				"predict": func(a []string) error { _, err := parsePredictArgs(a); return err },
			} {
				if parse([]string{"owner@example.com", "--id", value}) == nil {
					t.Fatalf("%s accepted --id %q", name, value)
				}
			}
		}
	})
}

// The chosen zone is always loadable, matches the returned name, and never
// comes from a stored "Local" (the server's own zone).
func FuzzReportTimezone(f *testing.F) {
	f.Add("", "America/Mexico_City")
	f.Add("Europe/Madrid", "Asia/Tokyo")
	f.Add("", "Local")
	f.Add("", "not/a-zone")
	f.Fuzz(func(t *testing.T, flag, stored string) {
		if _, err := time.LoadLocation(flag); err != nil {
			flag = "" // the parsers refuse an unloadable --tz
		}
		name, location := reportTimezone(flag, stored)
		loaded, err := time.LoadLocation(name)
		if err != nil || loaded.String() != location.String() {
			t.Fatalf("reportTimezone(%q, %q) = %q, %v", flag, stored, name, location)
		}
		if flag != "" && name != flag {
			t.Fatalf("--tz %q was overridden by %q", flag, name)
		}
		if flag == "" && name == "Local" {
			t.Fatalf("stored %q selected the server zone", stored)
		}
	})
}

// Whatever was at --out before, the file ends holding exactly the payload,
// readable by its owner only.
func FuzzWriteExportFile(f *testing.F) {
	f.Add([]byte("a much longer previous export"), []byte("{}"), uint32(0o644))
	f.Add([]byte{}, []byte("new"), uint32(0o666))
	f.Fuzz(func(t *testing.T, previous, payload []byte, mode uint32) {
		path := filepath.Join(t.TempDir(), "export.json")
		if err := os.WriteFile(path, previous, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, os.FileMode(mode)&0o777|0o200); err != nil {
			t.Fatal(err)
		}
		if err := writeExportFile(path, payload); err != nil {
			t.Fatal(err)
		}
		written, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(written, payload) {
			t.Fatalf("file holds %q (%v), want %q", written, err, payload)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
		}
	})
}

type failingWriter struct{ err error }

func (writer failingWriter) Write([]byte) (int, error) { return 0, writer.err }

// No report command reports success when its output could not be written.
func TestReportCommandsFailWhenOutputFails(t *testing.T) {
	databasePath := createCLIUsersDatabase(t)
	const email = "owner@example.com"
	createCLIUsersUser(t, databasePath, email, "Owner", models.RoleOwner, true, time.Now().UTC())
	config := db.Config{Driver: db.DriverSQLite, SQLitePath: databasePath}
	broken := errors.New("broken pipe")

	commands := map[string]func(db.Config, []string, io.Writer) error{
		"export":  runExportCommand,
		"summary": runSummaryCommand,
		"trends":  runTrendsCommand,
		"predict": runPredictCommand,
	}
	for name, run := range commands {
		variants := [][]string{{email}}
		if name != "export" {
			variants = append(variants, []string{email, "--json"})
		}
		for _, args := range variants {
			if err := run(config, args, failingWriter{broken}); !errors.Is(err, broken) {
				t.Errorf("%s %v = %v, want the write failure", name, args, err)
			}
		}
	}
}

// A device named as --out is written to, not chmodded or truncated.
func TestWriteExportFileLeavesDevicesAlone(t *testing.T) {
	if err := writeExportFile(os.DevNull, []byte("{}")); err != nil {
		t.Fatalf("writeExportFile(%s): %v", os.DevNull, err)
	}
}
