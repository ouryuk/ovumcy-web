package templates

import (
	"fmt"
	"html/template"
	"strings"
	"testing"

	"github.com/ovumcy/ovumcy-web/internal/services"
)

// statsCycleHistorySection extracts the cycle-history section from stats.html:
// the two variable declarations in front of it and the <section
// data-stats-cycle-history> up to its closing tag. It holds the picker table
// and the comparison card's swap target, so it is the only part of the page
// this render needs.
func statsCycleHistorySection(t *testing.T) string {
	t.Helper()

	source, err := Files.ReadFile("stats.html")
	if err != nil {
		t.Fatalf("read stats.html: %v", err)
	}
	page := string(source)

	marker := `{{$history := .CycleHistory}}`
	start := strings.Index(page, marker)
	if start < 0 {
		t.Fatal("expected stats.html to declare the cycle-history rows")
	}
	// The card nested inside the swap target closes with its own </section>, so
	// the section's end is the one after the swap target's </div>.
	swapTarget := strings.Index(page[start:], `id="cycle-compare"`)
	if swapTarget < 0 {
		t.Fatal("expected stats.html to carry the comparison swap target")
	}
	closeDiv := strings.Index(page[start+swapTarget:], "</div>")
	if closeDiv < 0 {
		t.Fatal("expected the comparison swap target to close")
	}
	close := start + swapTarget + closeDiv
	end := strings.Index(page[close:], "</section>")
	if end < 0 {
		t.Fatal("expected the cycle-history section to close")
	}
	return page[start : close+end+len("</section>")]
}

func statsCycleHistoryTemplate(t *testing.T) *template.Template {
	t.Helper()

	return template.Must(template.New("history").Funcs(template.FuncMap{
		// The stub translators answer with the key they were handed, so the
		// rendered markup names the catalogue key it would look up.
		"t": func(messages map[string]string, key string) string {
			return key
		},
		"formatLocalizedDate": func(language string, value interface{}, style string) string {
			return fmt.Sprintf("date<%v>", value)
		},
		"symptomLabel": func(messages map[string]string, name string) string {
			return "label:" + name
		},
	}).Parse(statsCycleHistorySection(t)))
}

func cycleHistoryRenderRows() []services.CycleHistoryRowViewData {
	return []services.CycleHistoryRowViewData{
		{Key: "2026-01-01", Length: 28, PeriodLength: 5, OvulationCycleDay: 6, OvulationLabelKey: services.CycleHistoryOvulationConfirmedKey, ShiftConfirmed: true, FirstHighDay: 7, SelectedAsFirst: true},
		{Key: "2026-01-29", Length: 28, PeriodLength: 3, OvulationCycleDay: 15, OvulationLabelKey: services.CycleHistoryOvulationEstimatedKey, SelectedAsSecond: true},
		{Key: "2026-02-26", Length: 28},
	}
}

type cycleHistoryRenderData struct {
	Messages       map[string]string
	Lang           string
	NoDataLabel    string
	CycleHistory   []services.CycleHistoryRowViewData
	CycleComparison *services.CycleComparisonViewData
}

// TestStatsCycleHistoryRendersThePickerTable: every row carries the start key
// the radios send back, the figure columns read off the row, both pick
// columns exist once two cycles can be compared, and an unpicked page keeps
// an empty swap target rather than a card.
func TestStatsCycleHistoryRendersThePickerTable(t *testing.T) {
	rendered := cycleHistoryRender(t, cycleHistoryRenderData{
		Messages:     map[string]string{},
		Lang:         "en",
		NoDataLabel:  "-",
		CycleHistory: cycleHistoryRenderRows(),
	})

	for _, want := range []string{
		`data-cycle-history-table`,
		`name="compare" value="2026-01-01"`,
		`name="compare" value="2026-01-29" checked`,
		`name="with" value="2026-01-29" checked`,
		`data-cycle-history-row data-cycle-start="2026-02-26"`,
		`data-cycle-history-length>28 `,
		`data-cycle-history-period>5 `,
		`data-cycle-history-ovulation="stats.cycle_history_ovulation_confirmed"`,
		`data-cycle-history-ovulation="stats.cycle_history_ovulation_estimated"`,
		`data-cycle-history-ovulation=""`,
		`data-cycle-history-shift="true"`,
		`hx-get="/stats"`,
		`hx-select="#cycle-compare"`,
		`id="cycle-compare" data-cycle-compare>`,
		"stats.cycle_compare_pick_hint",
		"stats.cycle_history_shift_day",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("expected the rendered history to carry %q, got:\n%s", want, rendered)
		}
	}
	if strings.Contains(rendered, "data-cycle-compare-card") {
		t.Error("an unpicked page rendered a comparison card")
	}
	// Both radios of a group share a name so the browser keeps one pick per
	// column, and no row is checked twice.
	if got := strings.Count(rendered, ` checked`); got != 2 {
		t.Errorf("expected exactly the two picked radios checked, got %d", got)
	}
}

// TestStatsCycleHistoryRendersTheComparisonCard is the render half of the
// comparison's contract with the page: the card names the two picked starts,
// prints every difference column, and lists each symptom with its counts.
func TestStatsCycleHistoryRendersTheComparisonCard(t *testing.T) {
	rows := cycleHistoryRenderRows()
	comparison := services.CycleComparisonViewData{
		First:              rows[0],
		Second:             rows[1],
		LengthDiffLabel:    "0",
		PeriodDiffLabel:    "-2",
		OvulationDiffLabel: "+9",
		HasOvulationDiff:   true,
		Symptoms: []services.CycleComparisonSymptomViewData{
			{Name: "Headache", Icon: "H", FirstCount: 2, SecondCount: 3, DiffLabel: "+1"},
		},
	}

	rendered := cycleHistoryRender(t, cycleHistoryRenderData{
		Messages:        map[string]string{},
		Lang:            "en",
		NoDataLabel:     "-",
		CycleHistory:    rows,
		CycleComparison: &comparison,
	})

	for _, want := range []string{
		`data-cycle-compare-card data-compare-first="2026-01-01" data-compare-second="2026-01-29"`,
		`data-cycle-compare-side="first">date<`,
		`data-cycle-compare-side="second">date<`,
		`data-cycle-compare-row="length"`,
		`data-cycle-compare-diff="0">0</td>`,
		`data-cycle-compare-row="period"`,
		`data-cycle-compare-diff="-2">-2</td>`,
		`data-cycle-compare-row="ovulation"`,
		`data-cycle-compare-diff="+9">+9</td>`,
		// The second cycle recorded no shift, so that difference reads as
		// unavailable rather than as zero.
		`data-cycle-compare-row="shift"`,
		`data-cycle-compare-diff="">-</td>`,
		`data-cycle-compare-symptom="Headache"`,
		`data-cycle-compare-count="2">2</td>`,
		`data-cycle-compare-count="3">3</td>`,
		`data-cycle-compare-diff="+1">+1</td>`,
		`label:Headache`,
		`href="/stats" class="text-sm" data-cycle-compare-clear`,
		"stats.cycle_compare_title",
		"stats.cycle_compare_symptom_hint",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("expected the rendered comparison to carry %q, got:\n%s", want, rendered)
		}
	}
}

// TestStatsCycleHistoryWithoutTwoCyclesHasNoPicker: one completed cycle can
// be listed but not compared, so the page sends no htmx request and prints
// no radio columns.
func TestStatsCycleHistoryWithoutTwoCyclesHasNoPicker(t *testing.T) {
	rows := cycleHistoryRenderRows()[:1]
	rendered := cycleHistoryRender(t, cycleHistoryRenderData{
		Messages:     map[string]string{},
		Lang:         "en",
		NoDataLabel:  "-",
		CycleHistory: rows,
	})

	if strings.Contains(rendered, "hx-get") || strings.Contains(rendered, `type="radio"`) || strings.Contains(rendered, "stats.cycle_compare_pick_hint") {
		t.Errorf("a single-cycle history must not offer a comparison:\n%s", rendered)
	}
	for _, want := range []string{`data-cycle-history-table`, `data-cycle-start="2026-01-01"`, `id="cycle-compare"`} {
		if !strings.Contains(rendered, want) {
			t.Errorf("expected the single-row history to carry %q, got:\n%s", want, rendered)
		}
	}
}

func cycleHistoryRender(t *testing.T, data cycleHistoryRenderData) string {
	t.Helper()

	var rendered strings.Builder
	if err := statsCycleHistoryTemplate(t).Execute(&rendered, data); err != nil {
		t.Fatalf("render the cycle-history section: %v", err)
	}
	return rendered.String()
}
