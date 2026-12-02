package services

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// The CSV export and the CSV restore are two halves of ONE file format, and
// every cell between them crosses the gap through its own pair of helpers:
// ExportCSVRow.Columns writes the export's cells, importCSVEntry reads them
// back through a position map built from the export's header row, and each
// field's SPELLING crosses through a translator on each side.
//
// Nothing pins that gap on its own. The service-level round trip
// (TestImportServiceCSVRoundTripPreservesEntries) drives the whole path
// through a database, so it proves the two halves agree on the day it runs and
// says nothing about WHICH cell a value lands in, what a cell the exporter
// never writes is read as, or which header set the importer accepts. A
// reordered export column, a mistranslated label, or a header that quietly
// grew a column all pass that test as long as both halves move together — and
// the second of those loses an owner's data without a word.
//
// The tests below drive the two halves on their own terms. They are pure
// logic — no database, no clock — so each one names the half it pins: the
// cells the exporter writes, the cells the importer reads, the header
// resolution between them, and the file the two halves share.

// csvContractRow builds the row the contract tests read: every cell carries a
// value, and every built-in symptom flag but one is set. The single unset flag
// is what makes the sixteen flag columns tell each other apart — fifteen "Yes"
// cells and one "No" cell pin the order of the whole block, where sixteen
// identical cells would let a permutation hide.
func csvContractRow() ExportCSVRow {
	reading := 36.5
	return ExportCSVRow{
		Date:          "2026-03-01",
		Period:        true,
		CycleStart:    true,
		IsUncertain:   false,
		Flow:          models.FlowMedium,
		MoodRating:    4,
		SexActivity:   models.SexActivityUnprotected,
		BBT:           &reading,
		CervicalMucus: models.CervicalMucusCreamy,
		PregnancyTest: models.PregnancyTestNegative,
		CycleFactors:  []string{models.CycleFactorStress, models.CycleFactorSleepDisruption},
		Symptoms: ExportSymptomFlags{
			Cramps:           true,
			Headache:         true,
			Acne:             true,
			Mood:             false,
			Bloating:         true,
			Fatigue:          true,
			BreastTenderness: true,
			BackPain:         true,
			Nausea:           true,
			Spotting:         true,
			Irritability:     true,
			Insomnia:         true,
			FoodCravings:     true,
			Diarrhea:         true,
			Constipation:     true,
			Swelling:         true,
		},
		OtherSymptoms: []string{"My custom"},
		Notes:         "ordinary note",
	}
}

// TestExportCSVRowColumnsFollowTheExportedHeaderOrder pins the half of the
// format the exporter owns: which SPELLING each cell carries, in which
// column. The importer reads these spellings back, so a cell that moved or a
// label that changed here empties the field on every restore — and the
// importer would keep reading the file without a word, because the file
// itself is still well formed.
func TestExportCSVRowColumnsFollowTheExportedHeaderOrder(t *testing.T) {
	t.Parallel()

	got := csvContractRow().Columns()
	want := []string{
		"2026-03-01",              // Date
		"Yes",                     // Period
		"Medium",                  // Flow
		"4",                       // Mood rating
		"Unprotected",             // Sex activity
		"36.50",                   // BBT (C)
		"Creamy",                  // Cervical mucus
		"Yes",                     // Cramps
		"Yes",                     // Headache
		"Yes",                     // Acne
		"No",                      // Mood
		"Yes",                     // Bloating
		"Yes",                     // Fatigue
		"Yes",                     // Breast tenderness
		"Yes",                     // Back pain
		"Yes",                     // Nausea
		"Yes",                     // Spotting
		"Yes",                     // Irritability
		"Yes",                     // Insomnia
		"Yes",                     // Food cravings
		"Yes",                     // Diarrhea
		"Yes",                     // Constipation
		"Yes",                     // Swelling
		"Stress; Sleep disruption", // Cycle factors
		"My custom",               // Other
		"ordinary note",           // Notes
		"Negative",                // Pregnancy test
		"Yes",                     // Cycle start
		"No",                      // Uncertain
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("exported cells do not match the exported header order:\n got=%q\nwant=%q", got, want)
	}
}

// TestExportCSVRowColumnsQuoteAFormulaCell pins that the exporter's guard
// reaches the cells it writes: a note that opens with a formula character is
// written with the protective apostrophe in front of it, so the owner's own
// export cannot execute anything in the spreadsheet they open it with. The
// apostrophe is the exporter's, not the owner's — it is not part of the note.
func TestExportCSVRowColumnsQuoteAFormulaCell(t *testing.T) {
	t.Parallel()

	row := csvContractRow()
	row.Notes = "=cmd|' /C calc'!A0"

	columns, err := importCSVColumns(ExportCSVHeaders())
	if err != nil {
		t.Fatalf("resolve the exported header: %v", err)
	}
	cells := row.Columns()

	notes := cells[columns["Notes"]]
	if notes != "'=cmd|' /C calc'!A0" {
		t.Fatalf("expected the notes cell to carry the guard's apostrophe, got %q", notes)
	}
}

// TestImportCSVColumnsResolvesTheExportedHeaderSet pins the header half: the
// importer accepts the exported header set in any order, and reads a column
// name case- and spacing-insensitively. Both are promised by the CSV restore
// contract, and both are what lets a file written by an older export — or by
// a spreadsheet that re-spaced the header — still restore.
func TestImportCSVColumnsResolvesTheExportedHeaderSet(t *testing.T) {
	t.Parallel()

	headers := ExportCSVHeaders()

	t.Run("the exported header resolves to its own position", func(t *testing.T) {
		columns, err := importCSVColumns(headers)
		if err != nil {
			t.Fatalf("resolve the exported header: %v", err)
		}
		if len(columns) != len(headers) {
			t.Fatalf("expected %d resolved columns, got %d", len(headers), len(columns))
		}
		for position, name := range headers {
			if columns[name] != position {
				t.Fatalf("expected %q at position %d, got %d", name, position, columns[name])
			}
		}
	})

	t.Run("a reordered header keeps its own positions", func(t *testing.T) {
		reversed := make([]string, 0, len(headers))
		for index := len(headers) - 1; index >= 0; index-- {
			reversed = append(reversed, headers[index])
		}

		columns, err := importCSVColumns(reversed)
		if err != nil {
			t.Fatalf("resolve the reordered header: %v", err)
		}
		if columns["Date"] != len(headers)-1 {
			t.Fatalf("expected the reordered Date column at position %d, got %d", len(headers)-1, columns["Date"])
		}
		if columns["Notes"] != len(headers)-2 {
			t.Fatalf("expected the reordered Notes column at position %d, got %d", len(headers)-2, columns["Notes"])
		}
	})

	t.Run("a header spelled in another case or spacing resolves", func(t *testing.T) {
		spelled := make([]string, len(headers))
		for index, name := range headers {
			if name == "Cycle start" {
				spelled[index] = "  CYCLE   START  "
				continue
			}
			spelled[index] = strings.ToLower(name)
		}

		columns, err := importCSVColumns(spelled)
		if err != nil {
			t.Fatalf("resolve the respelled header: %v", err)
		}
		for position, name := range headers {
			if columns[name] != position {
				t.Fatalf("expected %q at position %d, got %d", name, position, columns[name])
			}
		}
	})
}

// TestImportCSVColumnsRefusesAHeaderThatIsNotTheExportedSet pins the refusal
// the importer owes a file that is not this product's export: a header that is
// short, long, foreign, or carries the same column twice is refused before a
// single row is trusted. Accepting one would read a cell as a field it was
// never written as — a weight column read as a mood, a duplicated column read
// twice — and the day would restore wrong instead of not at all.
func TestImportCSVColumnsRefusesAHeaderThatIsNotTheExportedSet(t *testing.T) {
	t.Parallel()

	headers := ExportCSVHeaders()

	shortened := headers[:len(headers)-1]
	longer := append(append([]string{}, headers...), "Weight")
	duplicated := append([]string{}, headers...)
	duplicated[1] = duplicated[2]
	foreign := append([]string{}, headers...)
	foreign[1] = "Weight"

	cases := []struct {
		name   string
		header []string
	}{
		{name: "a missing column", header: shortened},
		{name: "an extra column", header: longer},
		{name: "a duplicated column", header: duplicated},
		{name: "a foreign column", header: foreign},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := importCSVColumns(testCase.header); !errors.Is(err, ErrImportMalformed) {
				t.Fatalf("expected ErrImportMalformed, got %v", err)
			}
		})
	}
}

// TestImportCSVEntryReadsTheExportedCellsBack pins the reader half of the
// contract: a row the exporter wrote comes back as the same entry. It is the
// same guarantee the database-backed round trip gives, with the database left
// out — and it names the cell each field travels in, which the round trip
// does not.
func TestImportCSVEntryReadsTheExportedCellsBack(t *testing.T) {
	t.Parallel()

	columns, err := importCSVColumns(ExportCSVHeaders())
	if err != nil {
		t.Fatalf("resolve the exported header: %v", err)
	}

	row := csvContractRow()
	got := importCSVEntry(row.Columns(), columns)

	reading := 36.5
	want := ExportJSONEntry{
		Date:          "2026-03-01",
		Period:        true,
		CycleStart:    true,
		IsUncertain:   false,
		Flow:          models.FlowMedium,
		MoodRating:    4,
		SexActivity:   models.SexActivityUnprotected,
		BBT:           &reading,
		CervicalMucus: models.CervicalMucusCreamy,
		PregnancyTest: models.PregnancyTestNegative,
		CycleFactors:  []string{models.CycleFactorStress, models.CycleFactorSleepDisruption},
		Symptoms: ExportSymptomFlags{
			Cramps:           true,
			Headache:         true,
			Acne:             true,
			Mood:             false,
			Bloating:         true,
			Fatigue:          true,
			BreastTenderness: true,
			BackPain:         true,
			Nausea:           true,
			Spotting:         true,
			Irritability:     true,
			Insomnia:         true,
			FoodCravings:     true,
			Diarrhea:         true,
			Constipation:     true,
			Swelling:         true,
		},
		OtherSymptoms: []string{"My custom"},
		Notes:         "ordinary note",
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the imported entry does not match the exported row:\n got=%+v\nwant=%+v", got, want)
	}
}

// TestImportCSVEntryDropsAnUnmeasuredReading pins the one field the CSV
// cannot carry as it stands: an absent temperature. The exporter writes an
// empty cell for a day that was never measured, and the importer has to read
// that empty cell back as "not measured" rather than as a reading of zero —
// a zero is a temperature no thermometer produces.
func TestImportCSVEntryDropsAnUnmeasuredReading(t *testing.T) {
	t.Parallel()

	columns, err := importCSVColumns(ExportCSVHeaders())
	if err != nil {
		t.Fatalf("resolve the exported header: %v", err)
	}

	row := csvContractRow()
	row.BBT = nil

	entry := importCSVEntry(row.Columns(), columns)
	if entry.BBT != nil {
		t.Fatalf("expected an unmeasured reading to stay unmeasured, got %v", *entry.BBT)
	}
}

// TestImportCSVYesNoReadsOnlyTheAffirmativeSpelling pins the reader for the
// flag cells: the exporter writes "Yes" and "No", and nothing else counts as
// an affirmative. A cell holding "1", "true" or "y" is read as the negative —
// a file from another product must not turn every day's period flag on.
func TestImportCSVYesNoReadsOnlyTheAffirmativeSpelling(t *testing.T) {
	t.Parallel()

	affirmative := []string{"Yes", "yes", "YES", "  Yes  "}
	for _, cell := range affirmative {
		if !importCSVYesNo(cell) {
			t.Fatalf("expected %q to read as affirmative", cell)
		}
	}

	negative := []string{"No", "no", "", "   ", "1", "true", "y", "YES PLEASE"}
	for _, cell := range negative {
		if importCSVYesNo(cell) {
			t.Fatalf("expected %q to read as negative", cell)
		}
	}
}

// TestImportCSVMoodKeepsOnlyAScaleReading pins the reader for the mood cell:
// a reading on the scale survives, and everything else — an unmeasured day, a
// number off the scale, a non-number — reads as "not measured" rather than
// aborting the day.
func TestImportCSVMoodKeepsOnlyAScaleReading(t *testing.T) {
	t.Parallel()

	for _, cell := range []string{"1", "3", "5", " 4 "} {
		value := importCSVMood(cell)
		if value < MinDayMood || value > MaxDayMood {
			t.Fatalf("expected %q to read as a scale reading, got %d", cell, value)
		}
	}

	for _, cell := range []string{"", "0", "6", "-1", "abc", "3.5"} {
		if value := importCSVMood(cell); value != 0 {
			t.Fatalf("expected %q to read as no mood, got %d", cell, value)
		}
	}
}

// TestImportCSVBBTReadsOnlyAMeasuredNumber pins the reader for the
// temperature cell: a number is a reading, and an empty or unparsable cell is
// "not measured" rather than a reading of zero.
func TestImportCSVBBTReadsOnlyAMeasuredNumber(t *testing.T) {
	t.Parallel()

	for _, cell := range []string{"", "   ", "abc", "36,5"} {
		if reading := importCSVBBT(cell); reading != nil {
			t.Fatalf("expected %q to read as no reading, got %v", cell, *reading)
		}
	}

	reading := importCSVBBT(" 36.50 ")
	if reading == nil {
		t.Fatal("expected a numeric cell to read as a reading")
	}
	if *reading != 36.5 {
		t.Fatalf("expected 36.5, got %v", *reading)
	}
}

// TestImportCSVCervicalMucusReadsTheExportedLabel pins the reader for the
// cervical-mucus cell: the exporter writes the human-readable label, and the
// one label that is not already the stored spelling ("Egg white") is
// translated. An unknown label reads as the neutral value rather than
// failing the day.
func TestImportCSVCervicalMucusReadsTheExportedLabel(t *testing.T) {
	t.Parallel()

	cases := []struct {
		cell string
		want string
	}{
		{cell: "Egg white", want: models.CervicalMucusEggWhite},
		{cell: "egg white", want: models.CervicalMucusEggWhite},
		{cell: "eggwhite", want: models.CervicalMucusEggWhite},
		{cell: "Creamy", want: models.CervicalMucusCreamy},
		{cell: "Moist", want: models.CervicalMucusMoist},
		{cell: "Dry", want: models.CervicalMucusDry},
		{cell: "None", want: models.CervicalMucusNone},
		{cell: "watery", want: models.CervicalMucusNone},
	}

	for _, testCase := range cases {
		if got := importCSVCervicalMucus(testCase.cell); got != testCase.want {
			t.Fatalf("expected %q to read as %q, got %q", testCase.cell, testCase.want, got)
		}
	}
}

// TestImportCSVCycleFactorKeysReadsTheExportedLabels pins the reader for the
// cycle-factor cell: the exporter writes the human-readable label, and the
// importer turns it back into the stored key. An unknown label is passed
// through rather than dropped here — the shared day normalizer is what drops
// it, and the JSON restore behaves the same way.
func TestImportCSVCycleFactorKeysReadsTheExportedLabels(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		cell string
		want []string
	}{
		{name: "an empty cell", cell: "", want: []string{}},
		{name: "one label", cell: "Stress", want: []string{models.CycleFactorStress}},
		{name: "two labels", cell: "Stress; Illness", want: []string{models.CycleFactorStress, models.CycleFactorIllness}},
		{name: "a multi-word label", cell: "Sleep disruption", want: []string{models.CycleFactorSleepDisruption}},
		{name: "an empty segment is dropped", cell: "Stress; ; Travel", want: []string{models.CycleFactorStress, models.CycleFactorTravel}},
		{name: "an unknown label is passed through", cell: "Bogus", want: []string{"bogus"}},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := importCSVCycleFactorKeys(testCase.cell)
			if !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("expected %q to read as %q, got %q", testCase.cell, testCase.want, got)
			}
		})
	}
}

// TestImportCSVListSplitsTheExportedCell pins the reader for the free-text
// cell the exporter fills with the owner's own symptom names: a "; "-joined
// cell comes back as the list it was written as, and an empty segment is
// dropped rather than restored as an empty name.
func TestImportCSVListSplitsTheExportedCell(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		cell string
		want []string
	}{
		{name: "an empty cell", cell: "", want: []string{}},
		{name: "one name", cell: "My custom", want: []string{"My custom"}},
		{name: "two names", cell: "My custom; Another", want: []string{"My custom", "Another"}},
		{name: "an empty segment is dropped", cell: "My custom;;Another", want: []string{"My custom", "Another"}},
		{name: "a blank cell", cell: "  ;  ", want: []string{}},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := importCSVList(testCase.cell)
			if !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("expected %q to read as %q, got %q", testCase.cell, testCase.want, got)
			}
		})
	}
}

// TestUnsanitizeImportCSVTextCellReversesTheExportGuard pins the reader for
// the guard's own apostrophe: the exporter writes a formula-shaped cell with
// an apostrophe in front of it, and the importer has to take that apostrophe
// back off — otherwise the owner's own note grows a character on every
// export-and-restore cycle.
//
// An apostrophe the exporter never added is left alone: the guard only quotes
// a cell whose first character a spreadsheet would read as a formula, so a
// quote in front of ordinary text is the owner's own and stays theirs.
func TestUnsanitizeImportCSVTextCellReversesTheExportGuard(t *testing.T) {
	t.Parallel()

	quoted := []string{"'=cmd", "'+1+1", "'-1+1", "'@SUM(A1)", "' =cmd"}
	for _, cell := range quoted {
		if got := unsanitizeImportCSVTextCell(cell); got != cell[1:] {
			t.Fatalf("expected %q to read back as %q, got %q", cell, cell[1:], got)
		}
	}

	leftAlone := []string{"", "ordinary note", "'ordinary note", "'", "a=b"}
	for _, cell := range leftAlone {
		if got := unsanitizeImportCSVTextCell(cell); got != cell {
			t.Fatalf("expected %q to be left alone, got %q", cell, got)
		}
	}
}

// TestParseImportCSVReadsTheExportedShape pins the file half: a file the
// exporter wrote is read back into the entries it carries, and a byte-order
// mark in front of the header does not hide the header. The mark is what a
// spreadsheet writes, and a restore that refused the file it had just produced
// would be a worse answer than any of the field-level leniency.
func TestParseImportCSVReadsTheExportedShape(t *testing.T) {
	t.Parallel()

	row := csvContractRow()
	file := writeImportCSVTestFile(t, ExportCSVHeaders(), [][]string{row.Columns()})

	t.Run("the exported file reads back", func(t *testing.T) {
		entries, err := parseImportCSV(file)
		if err != nil {
			t.Fatalf("parse the exported file: %v", err)
		}
		if len(entries) != 1 {
			t.Fatalf("expected one entry, got %d", len(entries))
		}
		if entries[0].Date != "2026-03-01" {
			t.Fatalf("expected the exported date, got %q", entries[0].Date)
		}
		if !entries[0].Period || !entries[0].CycleStart {
			t.Fatalf("expected the exported flags to survive, got %+v", entries[0])
		}
	})

	t.Run("a byte-order mark does not hide the header", func(t *testing.T) {
		entries, err := parseImportCSV(append([]byte{0xEF, 0xBB, 0xBF}, file...))
		if err != nil {
			t.Fatalf("parse the marked file: %v", err)
		}
		if len(entries) != 1 {
			t.Fatalf("expected one entry, got %d", len(entries))
		}
	})
}

// TestParseImportCSVRefusesAFileThatIsNotTheExportedShape pins the file
// half's refusals: a file with no header, a header that is not the exported
// set, and a row that does not carry the header's cell count are all refused
// as malformed, before a single day is planned. A short row is the dangerous
// one — read positionally, its cells would land in the wrong fields.
func TestParseImportCSVRefusesAFileThatIsNotTheExportedShape(t *testing.T) {
	t.Parallel()

	headers := ExportCSVHeaders()
	row := csvContractRow().Columns()

	t.Run("an empty file", func(t *testing.T) {
		if _, err := parseImportCSV(nil); !errors.Is(err, ErrImportMalformed) {
			t.Fatalf("expected ErrImportMalformed, got %v", err)
		}
	})

	t.Run("a foreign header", func(t *testing.T) {
		foreign := append([]string{}, headers...)
		foreign[0] = "Timestamp"

		file := writeImportCSVTestFile(t, foreign, [][]string{row})
		if _, err := parseImportCSV(file); !errors.Is(err, ErrImportMalformed) {
			t.Fatalf("expected ErrImportMalformed, got %v", err)
		}
	})

	t.Run("a short row", func(t *testing.T) {
		file := writeImportCSVTestFile(t, headers, [][]string{row[:len(row)-1]})
		if _, err := parseImportCSV(file); !errors.Is(err, ErrImportMalformed) {
			t.Fatalf("expected ErrImportMalformed, got %v", err)
		}
	})

	t.Run("a long row", func(t *testing.T) {
		file := writeImportCSVTestFile(t, headers, [][]string{append(append([]string{}, row...), "extra")})
		if _, err := parseImportCSV(file); !errors.Is(err, ErrImportMalformed) {
			t.Fatalf("expected ErrImportMalformed, got %v", err)
		}
	})
}
