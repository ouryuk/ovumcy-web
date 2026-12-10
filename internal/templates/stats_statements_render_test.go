package templates

import (
	"fmt"
	"html/template"
	"strings"
	"testing"

	"github.com/ovumcy/ovumcy-web/internal/services"
)

// The statements list is the one place on /stats where a sentence is built
// from the account's own recorded history, and the shift-timing family adds a
// band to it: the earliest and the latest cycle day a confirmed temperature
// shift landed on. A band that never reaches the page is a sentence that
// reads as a claim without its numbers, so the list is rendered here and the
// attributes it carries are read back.
//
// The rendering is deliberately narrow: the statements list is extracted from
// stats.html and rendered on its own, with stub translators, because the list
// is a self-contained fragment — it needs no page shell, no session and no
// database. The rows are the shipped statement type, so the template sees
// exactly the fields it sees in production.

// statsStatementsList extracts the statements list from stats.html: the <ul>
// that holds the statement rows, up to its closing tag. The list is where
// the shift-timing branch lives, so it is the only part of the page this
// render needs.
func statsStatementsList(t *testing.T) string {
	t.Helper()

	source, err := Files.ReadFile("stats.html")
	if err != nil {
		t.Fatalf("read stats.html: %v", err)
	}
	page := string(source)

	anchor := strings.Index(page, "{{range .Statements}}")
	if anchor < 0 {
		t.Fatal("expected stats.html to render the statements list")
	}
	start := strings.LastIndex(page[:anchor], "<ul")
	end := strings.Index(page[anchor:], "</ul>")
	if start < 0 || end < 0 {
		t.Fatal("expected the statements list to be a <ul> block")
	}
	return page[start : anchor+end+len("</ul>")]
}

// TestStatsStatementsRenderTheShiftTimingBand is the render half of the
// shift-timing family's contract with the page: the row carries the band, the
// count and the direction, and the sentence itself prints the band it names.
func TestStatsStatementsRenderTheShiftTimingBand(t *testing.T) {
	icons, err := Files.ReadFile("components/icons.html")
	if err != nil {
		t.Fatalf("read components/icons.html: %v", err)
	}

	list, err := template.New("statements").Funcs(template.FuncMap{
		// The stub translators answer with the key they were handed, so the
		// rendered markup names the catalogue key it would look up.
		"t": func(messages map[string]string, key string) string {
			return key
		},
		"tn": func(messages map[string]string, language string, key string, n int) string {
			return fmt.Sprintf("%s: %%d-%%d-%%d", key)
		},
		"phaseIcon":    func(phase string) string { return phase },
		"phaseLabel":   func(messages map[string]string, phase string) string { return phase },
		"symptomLabel": func(messages map[string]string, name string) string { return name },
	}).Parse(string(icons) + statsStatementsList(t))
	if err != nil {
		t.Fatalf("parse the statements list: %v", err)
	}

	data := struct {
		Messages   map[string]string
		Lang       string
		Statements []services.StatsStatement
	}{
		Messages: map[string]string{},
		Lang:     "en",
		Statements: []services.StatsStatement{
			{
				Kind:      services.StatsStatementKindBBTShiftTiming,
				Key:       "stats.statement_bbt_shift_timing_steady",
				Count:     3,
				Direction: services.StatsStatementDirectionSteady,
				BandMin:   14,
				BandMax:   16,
			},
		},
	}

	var rendered strings.Builder
	if err := list.Execute(&rendered, data); err != nil {
		t.Fatalf("render the statements list: %v", err)
	}
	markup := rendered.String()

	for _, want := range []string{
		`data-stats-statement="bbt_shift_timing"`,
		`data-statement-key="stats.statement_bbt_shift_timing_steady"`,
		`data-statement-count="3"`,
		`data-statement-direction="steady"`,
		`data-statement-band="14-16"`,
		`data-icon="thermometer"`,
		"stats.statement_bbt_shift_timing_title",
		"stats.statement_bbt_shift_timing_steady: 14-16-3",
	} {
		if !strings.Contains(markup, want) {
			t.Errorf("expected the rendered statement to carry %q, got:\n%s", want, markup)
		}
	}
}

// TestStatsStatementsRenderTheLutealLength is the render half of the
// luteal-length family's contract with the page: the row carries the median,
// the count, the total and the band, and the sentence prints the median in a
// steady window and the shortest-to-longest spread in a variable one.
func TestStatsStatementsRenderTheLutealLength(t *testing.T) {
	icons, err := Files.ReadFile("components/icons.html")
	if err != nil {
		t.Fatalf("read components/icons.html: %v", err)
	}

	list, err := template.New("statements").Funcs(template.FuncMap{
		"t": func(messages map[string]string, key string) string {
			return key
		},
		"tn": func(messages map[string]string, language string, key string, n int) string {
			return fmt.Sprintf("%s: %%d-%%d-%%d", key)
		},
		"phaseIcon":    func(phase string) string { return phase },
		"phaseLabel":   func(messages map[string]string, phase string) string { return phase },
		"symptomLabel": func(messages map[string]string, name string) string { return name },
	}).Parse(string(icons) + statsStatementsList(t))
	if err != nil {
		t.Fatalf("parse the statements list: %v", err)
	}

	cases := []struct {
		name      string
		statement services.StatsStatement
		want      []string
	}{
		{
			name: "steady prints the median in count of total",
			statement: services.StatsStatement{
				Kind:      services.StatsStatementKindLutealLength,
				Key:       "stats.statement_luteal_length_steady",
				Count:     3,
				Total:     5,
				Direction: services.StatsStatementDirectionSteady,
				BandMin:   13,
				BandMax:   15,
				Median:    14,
			},
			want: []string{
				`data-stats-statement="luteal_length"`,
				`data-statement-key="stats.statement_luteal_length_steady"`,
				`data-statement-count="3"`,
				`data-statement-total="5"`,
				`data-statement-direction="steady"`,
				`data-statement-band="13-15"`,
				`data-icon="thermometer"`,
				"stats.statement_luteal_length_title",
				"stats.statement_luteal_length_steady: 14-3-5",
			},
		},
		{
			name: "variable prints the shortest-to-longest spread",
			statement: services.StatsStatement{
				Kind:      services.StatsStatementKindLutealLength,
				Key:       "stats.statement_luteal_length_variable",
				Count:     1,
				Total:     3,
				Direction: services.StatsStatementDirectionVariable,
				BandMin:   10,
				BandMax:   16,
				Median:    12,
			},
			want: []string{
				`data-statement-key="stats.statement_luteal_length_variable"`,
				`data-statement-direction="variable"`,
				`data-statement-band="10-16"`,
				"stats.statement_luteal_length_variable: 10-16-3",
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			data := struct {
				Messages   map[string]string
				Lang       string
				Statements []services.StatsStatement
			}{
				Messages:   map[string]string{},
				Lang:       "en",
				Statements: []services.StatsStatement{testCase.statement},
			}

			var rendered strings.Builder
			if err := list.Execute(&rendered, data); err != nil {
				t.Fatalf("render the statements list: %v", err)
			}
			markup := rendered.String()

			for _, want := range testCase.want {
				if !strings.Contains(markup, want) {
					t.Errorf("expected the rendered statement to carry %q, got:\n%s", want, markup)
				}
			}
		})
	}
}
