package cli

import (
	"strconv"
	"testing"
	"time"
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
