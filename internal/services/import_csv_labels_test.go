package services

import (
	"reflect"
	"strings"
	"testing"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// The CSV direction of the export/import pair is two halves of one vocabulary.
// The exporter writes human-readable labels — "Spotting", "Egg white", "Sleep
// disruption" — and the importer reads them back into the stored enums. The
// two halves live in different files (export_service.go writes them,
// import_csv.go reads them), and nothing in the tree asserted that they
// agree. A label renamed on one side therefore turned the field into its
// neutral value on the other, silently: a re-imported file came back with no
// flow, no cervical mucus and no cycle factors, and nothing said so.
//
// The existing coverage proves the pair works together for the values one
// database-backed round-trip happens to use. It says nothing about the rest of
// the vocabulary, and nothing at all about the import side's own rules — the
// translator that removes the exporter's CSV-injection apostrophe, the mood
// and temperature parsers, and the per-field leniency layer that decides what
// an out-of-vocabulary value becomes.
//
// This file pins the vocabulary in both directions: every label the exporter
// writes is read back as the value it came from, every value the importer
// accepts out of vocabulary collapses to the documented neutral one, and the
// CSV apostrophe is removed exactly where the exporter put it.

// TestCSVExportLabelsAreReadBackAsTheValuesTheyCameFrom walks the whole
// label vocabulary in the direction that matters: exporter first, importer
// second, and the stored value last. Each family names the importer function
// the CSV reader actually calls for that column, so a change to either half
// shows up here as a broken round trip rather than as a silently neutralized
// field.
func TestCSVExportLabelsAreReadBackAsTheValuesTheyCameFrom(t *testing.T) {
	t.Run("flow", func(t *testing.T) {
		cases := []struct {
			stored string
			label  string
		}{
			{models.FlowSpotting, "Spotting"},
			{models.FlowLight, "Light"},
			{models.FlowMedium, "Medium"},
			{models.FlowHeavy, "Heavy"},
			{models.FlowNone, "None"},
		}
		for _, testCase := range cases {
			label := csvFlowLabel(testCase.stored)
			if label != testCase.label {
				t.Fatalf("csvFlowLabel(%q) = %q, want %q", testCase.stored, label, testCase.label)
			}
			// importCSVEntry reads the Flow column through NormalizeDayFlow.
			if got := NormalizeDayFlow(label); got != testCase.stored {
				t.Fatalf("NormalizeDayFlow(%q) = %q, want %q", label, got, testCase.stored)
			}
		}
	})

	t.Run("sex activity", func(t *testing.T) {
		cases := []struct {
			stored string
			label  string
		}{
			{models.SexActivityProtected, "Protected"},
			{models.SexActivityUnprotected, "Unprotected"},
			{models.SexActivityNone, "None"},
		}
		for _, testCase := range cases {
			label := csvSexActivityLabel(testCase.stored)
			if label != testCase.label {
				t.Fatalf("csvSexActivityLabel(%q) = %q, want %q", testCase.stored, label, testCase.label)
			}
			// importCSVEntry reads the Sex activity column through
			// NormalizeDaySexActivity.
			if got := NormalizeDaySexActivity(label); got != testCase.stored {
				t.Fatalf("NormalizeDaySexActivity(%q) = %q, want %q", label, got, testCase.stored)
			}
		}
	})

	t.Run("cervical mucus", func(t *testing.T) {
		cases := []struct {
			stored string
			label  string
		}{
			{models.CervicalMucusDry, "Dry"},
			{models.CervicalMucusMoist, "Moist"},
			{models.CervicalMucusCreamy, "Creamy"},
			{models.CervicalMucusEggWhite, "Egg white"},
			{models.CervicalMucusNone, "None"},
		}
		for _, testCase := range cases {
			label := csvCervicalMucusLabel(testCase.stored)
			if label != testCase.label {
				t.Fatalf("csvCervicalMucusLabel(%q) = %q, want %q", testCase.stored, label, testCase.label)
			}
			// "Egg white" is the one label whose spelling is not the enum's
			// own, so this column has its own reader.
			if got := importCSVCervicalMucus(label); got != testCase.stored {
				t.Fatalf("importCSVCervicalMucus(%q) = %q, want %q", label, got, testCase.stored)
			}
		}
	})

	t.Run("pregnancy test", func(t *testing.T) {
		cases := []struct {
			stored string
			label  string
		}{
			{models.PregnancyTestNegative, "Negative"},
			{models.PregnancyTestPositive, "Positive"},
			{models.PregnancyTestNone, "None"},
		}
		for _, testCase := range cases {
			label := csvPregnancyTestLabel(testCase.stored)
			if label != testCase.label {
				t.Fatalf("csvPregnancyTestLabel(%q) = %q, want %q", testCase.stored, label, testCase.label)
			}
			// importCSVEntry reads the Pregnancy test column through
			// NormalizeDayPregnancyTest.
			if got := NormalizeDayPregnancyTest(label); got != testCase.stored {
				t.Fatalf("NormalizeDayPregnancyTest(%q) = %q, want %q", label, got, testCase.stored)
			}
		}
	})

	t.Run("cycle factors", func(t *testing.T) {
		cases := []struct {
			key   string
			label string
		}{
			{models.CycleFactorStress, "Stress"},
			{models.CycleFactorIllness, "Illness"},
			{models.CycleFactorTravel, "Travel"},
			{models.CycleFactorSleepDisruption, "Sleep disruption"},
			{models.CycleFactorMedicationChange, "Medication change"},
		}
		for _, testCase := range cases {
			label := csvCycleFactorLabel(testCase.key)
			if label != testCase.label {
				t.Fatalf("csvCycleFactorLabel(%q) = %q, want %q", testCase.key, label, testCase.label)
			}
			got := importCSVCycleFactorKeys(label)
			if len(got) != 1 || got[0] != testCase.key {
				t.Fatalf("importCSVCycleFactorKeys(%q) = %v, want [%q]", label, got, testCase.key)
			}
		}
	})

	// The exporter writes the whole catalog into one cell, joined with "; ",
	// and the importer splits that cell back apart. One cell carrying every
	// factor is the case the single-label check above cannot reach.
	t.Run("the whole cycle-factor catalog in one cell", func(t *testing.T) {
		want := SupportedDayCycleFactorKeys()
		cell := strings.Join(csvCycleFactorLabels(want), "; ")
		got := importCSVCycleFactorKeys(cell)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("cycle factors did not survive the round trip: got %v, want %v", got, want)
		}
	})
}

// TestCSVExportLabelHelpersNormalizeWhatTheyAreGiven pins the exporter-side
// helpers on their own. The export suite drives them through finished CSV
// columns for a handful of values, so what they answer for the rest — a
// trimmed and upper-cased spelling, a value outside the vocabulary, a
// temperature outside the physiological range — was unspecified.
func TestCSVExportLabelHelpersNormalizeWhatTheyAreGiven(t *testing.T) {
	t.Run("flow labels fold case and padding", func(t *testing.T) {
		if got := csvFlowLabel("  HEAVY  "); got != "Heavy" {
			t.Fatalf("csvFlowLabel(%q) = %q, want %q", "  HEAVY  ", got, "Heavy")
		}
		if got := csvFlowLabel("bogus"); got != "None" {
			t.Fatalf("csvFlowLabel(%q) = %q, want %q", "bogus", got, "None")
		}
		if got := normalizeExportFlow("  HEAVY  "); got != models.FlowHeavy {
			t.Fatalf("normalizeExportFlow(%q) = %q, want %q", "  HEAVY  ", got, models.FlowHeavy)
		}
		if got := normalizeExportFlow("bogus"); got != models.FlowNone {
			t.Fatalf("normalizeExportFlow(%q) = %q, want %q", "bogus", got, models.FlowNone)
		}
	})

	t.Run("mood is kept only inside its scale", func(t *testing.T) {
		if got := normalizeExportMood(3); got != 3 {
			t.Fatalf("normalizeExportMood(3) = %d, want 3", got)
		}
		if got := normalizeExportMood(0); got != 0 {
			t.Fatalf("normalizeExportMood(0) = %d, want 0", got)
		}
		if got := normalizeExportMood(MaxDayMood + 1); got != 0 {
			t.Fatalf("normalizeExportMood(%d) = %d, want 0", MaxDayMood+1, got)
		}
		if got := normalizeExportMood(-1); got != 0 {
			t.Fatalf("normalizeExportMood(-1) = %d, want 0", got)
		}
	})

	t.Run("an unset mood renders as an empty cell", func(t *testing.T) {
		if got := csvMoodRating(0); got != "" {
			t.Fatalf("csvMoodRating(0) = %q, want the empty string", got)
		}
		if got := csvMoodRating(-2); got != "" {
			t.Fatalf("csvMoodRating(-2) = %q, want the empty string", got)
		}
		if got := csvMoodRating(3); got != "3" {
			t.Fatalf("csvMoodRating(3) = %q, want %q", got, "3")
		}
	})

	t.Run("a temperature outside the range is not measured", func(t *testing.T) {
		measured := 36.5
		got := normalizeExportBBT(&measured)
		if got == nil {
			t.Fatal("normalizeExportBBT(36.5) = nil, want 36.5")
		}
		if *got != 36.5 {
			t.Fatalf("normalizeExportBBT(36.5) = %v, want 36.5", *got)
		}
		if got := normalizeExportBBT(nil); got != nil {
			t.Fatalf("normalizeExportBBT(nil) = %v, want nil", got)
		}
		tooHot := MaxDayBBTCelsius + 0.1
		if got := normalizeExportBBT(&tooHot); got != nil {
			t.Fatalf("normalizeExportBBT kept the out-of-range reading %v, want nil", *got)
		}
		tooCold := MinDayBBTCelsius - 0.1
		if got := normalizeExportBBT(&tooCold); got != nil {
			t.Fatalf("normalizeExportBBT kept the out-of-range reading %v, want nil", *got)
		}
	})

	t.Run("an unmeasured temperature renders as an empty cell", func(t *testing.T) {
		measured := 36.5
		if got := csvBBTValue(&measured); got != "36.50" {
			t.Fatalf("csvBBTValue(36.5) = %q, want %q", got, "36.50")
		}
		if got := csvBBTValue(nil); got != "" {
			t.Fatalf("csvBBTValue(nil) = %q, want the empty string", got)
		}
	})

	t.Run("the boolean columns carry the exporter's own spelling", func(t *testing.T) {
		if got := csvYesNo(true); got != "Yes" {
			t.Fatalf("csvYesNo(true) = %q, want %q", got, "Yes")
		}
		if got := csvYesNo(false); got != "No" {
			t.Fatalf("csvYesNo(false) = %q, want %q", got, "No")
		}
		if !importCSVYesNo("Yes") {
			t.Fatal("expected the exporter's Yes cell to read back as true")
		}
		if !importCSVYesNo("yes") {
			t.Fatal("expected the Yes cell to be read case-insensitively")
		}
		if importCSVYesNo("No") {
			t.Fatal("expected the exporter's No cell to read back as false")
		}
		if importCSVYesNo("1") {
			t.Fatal("expected a cell that is not a spelling of yes to read as false")
		}
		if importCSVYesNo("") {
			t.Fatal("expected an empty cell to read as false")
		}
	})

	t.Run("cycle factors are ordered by the catalog, not by the input", func(t *testing.T) {
		labels := csvCycleFactorLabels([]string{"travel", "stress"})
		want := []string{"Stress", "Travel"}
		if !reflect.DeepEqual(labels, want) {
			t.Fatalf("csvCycleFactorLabels = %v, want %v", labels, want)
		}
		keys := normalizeExportCycleFactorKeys([]string{"travel", "stress"})
		wantKeys := []string{"stress", "travel"}
		if !reflect.DeepEqual(keys, wantKeys) {
			t.Fatalf("normalizeExportCycleFactorKeys = %v, want %v", keys, wantKeys)
		}
	})

	t.Run("an unknown cycle factor is dropped, not labelled", func(t *testing.T) {
		labels := csvCycleFactorLabels([]string{"stress", "not-a-factor"})
		want := []string{"Stress"}
		if !reflect.DeepEqual(labels, want) {
			t.Fatalf("csvCycleFactorLabels = %v, want %v", labels, want)
		}
		if got := csvCycleFactorLabel("not-a-factor"); got != "" {
			t.Fatalf("csvCycleFactorLabel(%q) = %q, want the empty string", "not-a-factor", got)
		}
	})
}

// TestImportCSVTranslatorsCollapseGarbageToTheirNeutralValue pins the import
// side's own rules. The importer accepts a file that is not one of its own —
// a hand-edited export, a file from another product, a column an owner typed
// over — and every field it cannot place collapses to its neutral value
// instead of refusing the whole day. Which value is "neutral" was decided in
// the code and nowhere else.
func TestImportCSVTranslatorsCollapseGarbageToTheirNeutralValue(t *testing.T) {
	t.Run("mood", func(t *testing.T) {
		cases := []struct {
			name  string
			cell  string
			value int
		}{
			{name: "a rating inside the scale", cell: "3", value: 3},
			{name: "a padded rating", cell: " 4 ", value: 4},
			{name: "a rating above the scale", cell: "99", value: 0},
			{name: "a rating below the scale", cell: "-2", value: 0},
			{name: "an unset rating", cell: "0", value: 0},
			{name: "an empty cell", cell: "", value: 0},
			{name: "a cell that is not a number", cell: "abc", value: 0},
		}
		for _, testCase := range cases {
			if got := importCSVMood(testCase.cell); got != testCase.value {
				t.Fatalf("importCSVMood(%q) = %d, want %d", testCase.cell, got, testCase.value)
			}
		}
	})

	t.Run("temperature", func(t *testing.T) {
		if got := importCSVBBT(""); got != nil {
			t.Fatalf("importCSVBBT(\"\") = %v, want nil", *got)
		}
		if got := importCSVBBT("   "); got != nil {
			t.Fatalf("importCSVBBT(\"   \") = %v, want nil", *got)
		}
		if got := importCSVBBT("not-a-temperature"); got != nil {
			t.Fatalf("importCSVBBT(%q) = %v, want nil", "not-a-temperature", *got)
		}
		// A comma is not a decimal separator in the format the exporter
		// writes, so a cell carrying one is not a number.
		if got := importCSVBBT("36,45"); got != nil {
			t.Fatalf("importCSVBBT(%q) = %v, want nil", "36,45", *got)
		}
		got := importCSVBBT(" 36.45 ")
		if got == nil || *got != 36.45 {
			t.Fatalf("importCSVBBT(%q) = %v, want 36.45", " 36.45 ", got)
		}
	})

	t.Run("cervical mucus", func(t *testing.T) {
		cases := []struct {
			name  string
			cell  string
			value string
		}{
			{name: "the exporter's label", cell: "Egg white", value: models.CervicalMucusEggWhite},
			{name: "the exporter's label in another case", cell: "EGG WHITE", value: models.CervicalMucusEggWhite},
			{name: "the enum's own spelling", cell: "eggwhite", value: models.CervicalMucusEggWhite},
			{name: "a padded label", cell: "  Moist  ", value: models.CervicalMucusMoist},
			{name: "an unknown label", cell: "bogus", value: models.CervicalMucusNone},
			{name: "an empty cell", cell: "", value: models.CervicalMucusNone},
		}
		for _, testCase := range cases {
			if got := importCSVCervicalMucus(testCase.cell); got != testCase.value {
				t.Fatalf("importCSVCervicalMucus(%q) = %q, want %q", testCase.cell, got, testCase.value)
			}
		}
	})

	t.Run("cycle factors", func(t *testing.T) {
		got := importCSVCycleFactorKeys("Stress; Sleep disruption; Made up")
		want := []string{models.CycleFactorStress, models.CycleFactorSleepDisruption, "made up"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("importCSVCycleFactorKeys = %v, want %v", got, want)
		}
		if got := importCSVCycleFactorKeys(""); len(got) != 0 {
			t.Fatalf("importCSVCycleFactorKeys(\"\") = %v, want no factors", got)
		}
		if got := importCSVCycleFactorKeys(";;"); len(got) != 0 {
			t.Fatalf("importCSVCycleFactorKeys(\";;\") = %v, want no factors", got)
		}
	})

	t.Run("the free-text list", func(t *testing.T) {
		got := importCSVList("Custom one; ")
		want := []string{"Custom one"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("importCSVList = %v, want %v", got, want)
		}
		if got := importCSVList(""); len(got) != 0 {
			t.Fatalf("importCSVList(\"\") = %v, want no values", got)
		}
		trimmed := importCSVList("  a ;  b  ")
		wantTrimmed := []string{"a", "b"}
		if !reflect.DeepEqual(trimmed, wantTrimmed) {
			t.Fatalf("importCSVList = %v, want %v", trimmed, wantTrimmed)
		}
	})
}

// TestUnsanitizeImportCSVTextCellRemovesTheExportersApostrophe pins the
// importer's half of the CSV-injection guard. The exporter prefixes a cell
// whose first non-space character a spreadsheet would read as a formula with
// an apostrophe; the importer has to take that apostrophe back off, or a
// re-imported note keeps a character the owner never typed.
//
// The removal is deliberately narrow: the apostrophe comes off only when what
// follows it is a formula-like prefix, so a note that genuinely begins with an
// apostrophe is left alone.
func TestUnsanitizeImportCSVTextCellRemovesTheExportersApostrophe(t *testing.T) {
	t.Run("every value the exporter neutralizes comes back unchanged", func(t *testing.T) {
		values := []string{
			"=cmd|' /C calc'!A0",
			"+1+1",
			"-1+1",
			"@SUM(A1:A9)",
			"\tcmd",
			"\rcmd",
			"\ncmd",
			" =cmd",
			" @SUM(A1)",
		}
		for _, value := range values {
			cell := sanitizeCSVTextCell(value)
			if cell != "'"+value {
				t.Fatalf("sanitizeCSVTextCell(%q) = %q, want %q", value, cell, "'"+value)
			}
			if got := unsanitizeImportCSVTextCell(cell); got != value {
				t.Fatalf("unsanitizeImportCSVTextCell(%q) = %q, want %q", cell, got, value)
			}
		}
	})

	t.Run("a note that begins with an apostrophe is left alone", func(t *testing.T) {
		if got := unsanitizeImportCSVTextCell("'hello"); got != "'hello" {
			t.Fatalf("unsanitizeImportCSVTextCell(%q) = %q, want it unchanged", "'hello", got)
		}
		if got := unsanitizeImportCSVTextCell("'"); got != "'" {
			t.Fatalf("unsanitizeImportCSVTextCell(%q) = %q, want it unchanged", "'", got)
		}
	})

	t.Run("a cell without the exporter's apostrophe is left alone", func(t *testing.T) {
		if got := unsanitizeImportCSVTextCell("=cmd"); got != "=cmd" {
			t.Fatalf("unsanitizeImportCSVTextCell(%q) = %q, want it unchanged", "=cmd", got)
		}
		if got := unsanitizeImportCSVTextCell(""); got != "" {
			t.Fatalf("unsanitizeImportCSVTextCell(\"\") = %q, want the empty string", got)
		}
	})

	// A note the owner typed that itself begins with an apostrophe followed by
	// a formula-like prefix is indistinguishable in the file from one the
	// exporter neutralized, because the exporter does not touch a cell whose
	// first character is the apostrophe. The importer reads the cell as the
	// exporter's form, so the apostrophe goes. Pinned here so that a change to
	// this tie-break is a decision rather than an accident.
	t.Run("an apostrophe followed by a formula-like prefix reads as the exporter's form", func(t *testing.T) {
		if got := unsanitizeImportCSVTextCell("'=cmd"); got != "=cmd" {
			t.Fatalf("unsanitizeImportCSVTextCell(%q) = %q, want %q", "'=cmd", got, "=cmd")
		}
	})
}

// TestNormalizeImportEntryInputCollapsesAnOutOfVocabularyEntry pins the layer
// that decides what a restored record becomes. It is the one place where the
// importer's leniency is applied field by field, and it is pure: no clock, no
// database, no request. Nothing asserted what it does with a value outside
// the vocabulary, so an out-of-range reading or a stray enum spelling could
// have reached the database in whatever shape the caller happened to pass.
func TestNormalizeImportEntryInputCollapsesAnOutOfVocabularyEntry(t *testing.T) {
	t.Run("a record outside the vocabulary collapses to its neutral value", func(t *testing.T) {
		tooHot := MaxDayBBTCelsius + 1
		input := normalizeImportEntryInput(ExportJSONEntry{
			Date:          "2026-08-04",
			Period:        true,
			Flow:          "Bogus",
			MoodRating:    99,
			SexActivity:   "Bogus",
			BBT:           &tooHot,
			CervicalMucus: "Bogus",
			PregnancyTest: "Bogus",
			CycleFactors:  []string{"stress", "not-a-factor", "  "},
			Notes:         strings.Repeat("a", MaxDayNotesLength+25),
		})

		if input.Flow != models.FlowNone {
			t.Fatalf("Flow = %q, want %q", input.Flow, models.FlowNone)
		}
		if input.Mood != 0 {
			t.Fatalf("Mood = %d, want 0", input.Mood)
		}
		if input.SexActivity != models.SexActivityNone {
			t.Fatalf("SexActivity = %q, want %q", input.SexActivity, models.SexActivityNone)
		}
		if input.BBT != nil {
			t.Fatalf("BBT = %v, want nil", *input.BBT)
		}
		if input.CervicalMucus != models.CervicalMucusNone {
			t.Fatalf("CervicalMucus = %q, want %q", input.CervicalMucus, models.CervicalMucusNone)
		}
		if input.PregnancyTest != models.PregnancyTestNone {
			t.Fatalf("PregnancyTest = %q, want %q", input.PregnancyTest, models.PregnancyTestNone)
		}
		wantFactors := []string{models.CycleFactorStress}
		if !reflect.DeepEqual(input.CycleFactorKeys, wantFactors) {
			t.Fatalf("CycleFactorKeys = %v, want %v", input.CycleFactorKeys, wantFactors)
		}
		if len(input.Notes) != MaxDayNotesLength {
			t.Fatalf("len(Notes) = %d, want %d", len(input.Notes), MaxDayNotesLength)
		}
	})

	t.Run("a record inside the vocabulary is kept", func(t *testing.T) {
		measured := 36.5
		input := normalizeImportEntryInput(ExportJSONEntry{
			Date:          "2026-08-04",
			Period:        true,
			Flow:          models.FlowHeavy,
			MoodRating:    3,
			SexActivity:   models.SexActivityProtected,
			BBT:           &measured,
			CervicalMucus: models.CervicalMucusEggWhite,
			PregnancyTest: models.PregnancyTestNegative,
			CycleFactors:  []string{"travel", "stress"},
			Notes:         "a note",
		})

		if input.Flow != models.FlowHeavy {
			t.Fatalf("Flow = %q, want %q", input.Flow, models.FlowHeavy)
		}
		if input.Mood != 3 {
			t.Fatalf("Mood = %d, want 3", input.Mood)
		}
		if input.SexActivity != models.SexActivityProtected {
			t.Fatalf("SexActivity = %q, want %q", input.SexActivity, models.SexActivityProtected)
		}
		if input.BBT == nil {
			t.Fatal("BBT = nil, want 36.5")
		}
		if *input.BBT != 36.5 {
			t.Fatalf("BBT = %v, want 36.5", *input.BBT)
		}
		if input.CervicalMucus != models.CervicalMucusEggWhite {
			t.Fatalf("CervicalMucus = %q, want %q", input.CervicalMucus, models.CervicalMucusEggWhite)
		}
		if input.PregnancyTest != models.PregnancyTestNegative {
			t.Fatalf("PregnancyTest = %q, want %q", input.PregnancyTest, models.PregnancyTestNegative)
		}
		wantFactors := []string{models.CycleFactorStress, models.CycleFactorTravel}
		if !reflect.DeepEqual(input.CycleFactorKeys, wantFactors) {
			t.Fatalf("CycleFactorKeys = %v, want %v", input.CycleFactorKeys, wantFactors)
		}
		if input.Notes != "a note" {
			t.Fatalf("Notes = %q, want %q", input.Notes, "a note")
		}
	})

	// Flow describes bleeding, so a day that is not a period day carries none
	// of it, whatever the file said.
	t.Run("a day that is not a period day carries no flow", func(t *testing.T) {
		input := normalizeImportEntryInput(ExportJSONEntry{
			Date:   "2026-08-04",
			Period: false,
			Flow:   models.FlowHeavy,
		})
		if input.Flow != models.FlowNone {
			t.Fatalf("Flow = %q, want %q", input.Flow, models.FlowNone)
		}
	})
}
