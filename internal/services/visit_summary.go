package services

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// The clinician visit summary is a dated, identity-free sheet an owner can
// print or paste before an appointment: the completed cycles that began inside
// a chosen date range, the typical cycle and period over them, and the basis
// the predictions rest on. It reuses the stats page's own derivations — the
// same log window, cycle detection, period-length count and luteal resolution —
// so it cannot describe a cycle, a length or a luteal phase /stats does not.

const (
	// visitSummaryDateLayout is the text export's date format. It is fixed ISO
	// regardless of the owner's language: the sheet is for a clinician's notes.
	visitSummaryDateLayout = "2006-01-02"

	// visitSummaryLookbackBounds bounds how much earlier history the summary
	// reads below the requested range, so a cycle that began before the window
	// still contributes to the luteal measurement exactly as it does on /stats.
	visitSummaryLookback = 370
)

// VisitSummaryCycle is one completed cycle that began inside the range.
//
// PeriodLength is the count of consecutive period days from the start, the
// figure buildCycles derives for the dashboard (capped at its own 11-day scan).
type VisitSummaryCycle struct {
	Start              time.Time
	End                time.Time
	Length             int
	PeriodLength       int
	OvulationDate      time.Time
	OvulationConfirmed bool
	OvulationEstimated bool
}

// VisitSummary is the owner's cycle record for one date range.
//
// From and To are the resolved bounds as calendar days. HasFrom/HasTo say
// whether the owner asked for that bound; an unbounded summary covers every
// completed cycle the overview window holds.
type VisitSummary struct {
	From    time.Time
	To      time.Time
	HasFrom bool
	HasTo   bool

	Cycles     []VisitSummaryCycle
	CycleCount int

	// Typical figures over the in-range cycles. Each is zero when no completed
	// cycle began in range — nothing is reported from a sample of zero.
	MedianCycleLength  int
	MinCycleLength     int
	MaxCycleLength     int
	MedianPeriodLength int

	// LutealPhase is the length the owner's predictions consume, and
	// LutealPhaseSource says whether their own cycles measured it, their logged
	// signals inferred it, or it is the model's 14-day constant.
	LutealPhase               int
	LutealPhaseSource         string
	LutealPhaseMeasuredCycles int
}

// BuildVisitSummary derives the visit summary for the owner's completed cycles
// that began inside [from, to]. Either bound may be nil, which leaves that side
// open; both nil is the whole history the stats overview reads.
//
// Logs are read from the lower bound less visitSummaryLookback days (or the
// overview window when there is none) up to today, never only up to `to`: a
// cycle that begins just before `to` has its length settled by the next start,
// whenever that falls, and a period-length count needs only the days after the
// start. Only the cycle START decides membership, so a cycle that began before
// `from` is out and one that began inside the range is in even if it ran past
// `to`.
//
// It never returns an error for an empty range result — that is a summary with
// no cycles. The repository read is the only fallible step.
func (service *StatsService) BuildVisitSummary(ctx context.Context, user *models.User, from *time.Time, to *time.Time, now time.Time, location *time.Location) (VisitSummary, error) {
	if location == nil {
		location = time.UTC
	}
	summary := VisitSummary{Cycles: []VisitSummaryCycle{}}
	if user == nil {
		return summary, nil
	}

	today := DateAtLocation(now, location)
	if from != nil {
		day := CalendarDay(*from, location)
		summary.From, summary.HasFrom = day, true
	}
	if to != nil {
		day := CalendarDay(*to, location)
		summary.To, summary.HasTo = day, true
	}

	readFrom := AddCalendarDays(today, -365*statsOverviewWindowYears, location)
	if summary.HasFrom {
		readFrom = AddCalendarDays(summary.From, -visitSummaryLookback, location)
	}
	logs, err := service.days.FetchLogsForUser(ctx, user.ID, readFrom, AddCalendarDays(today, 1, location), location)
	if err != nil {
		return VisitSummary{}, err
	}
	stats := BuildCycleStatsFromLogs(user, logs, now, location)
	summary.Cycles = visitSummaryCyclesInRange(buildCycleHistoryFromLogs(user, logs, stats, now, location), summary.From, summary.To, summary.HasFrom, summary.HasTo)
	summary.CycleCount = len(summary.Cycles)

	lengths := make([]int, 0, summary.CycleCount)
	periodLengths := make([]int, 0, summary.CycleCount)
	for _, cycle := range summary.Cycles {
		lengths = append(lengths, cycle.Length)
		if cycle.PeriodLength > 0 {
			periodLengths = append(periodLengths, cycle.PeriodLength)
		}
	}
	summary.MedianCycleLength = medianInt(lengths)
	summary.MinCycleLength, summary.MaxCycleLength = minMaxInts(lengths)
	summary.MedianPeriodLength = medianInt(periodLengths)

	luteal := resolveEffectiveLutealPhase(user, logs, stats, now, location)
	summary.LutealPhase = luteal.Days
	summary.LutealPhaseSource = luteal.Source
	summary.LutealPhaseMeasuredCycles = luteal.MeasuredCycles
	return summary, nil
}

// visitSummaryCyclesInRange keeps the completed cycles whose start falls inside
// the requested range. An absent bound is open; a present one is inclusive.
func visitSummaryCyclesInRange(entries []CycleHistoryEntry, from time.Time, to time.Time, hasFrom bool, hasTo bool) []VisitSummaryCycle {
	cycles := make([]VisitSummaryCycle, 0, len(entries))
	for _, entry := range entries {
		if hasFrom && entry.Start.Before(from) {
			continue
		}
		if hasTo && entry.Start.After(to) {
			continue
		}
		cycles = append(cycles, VisitSummaryCycle{
			Start:              entry.Start,
			End:                entry.End,
			Length:             entry.Length,
			PeriodLength:       entry.PeriodLength,
			OvulationDate:      entry.OvulationDate,
			OvulationConfirmed: entry.OvulationConfirmed,
			OvulationEstimated: entry.OvulationEstimated,
		})
	}
	return cycles
}

// FormatVisitSummaryText renders the summary as plain text for a clinician's
// notes. Like the CSV exports it is fixed English whatever the session
// language, and like every page it carries no identity: no name, no email, no
// webhook — only cycle dates and lengths. Generated is the moment the sheet
// was produced, printed as a calendar day.
func FormatVisitSummaryText(summary VisitSummary, generated time.Time) string {
	var output strings.Builder
	output.WriteString("Ovumcy visit summary\n")
	output.WriteString("Generated: " + generated.Format(visitSummaryDateLayout) + "\n")
	output.WriteString("Range: " + visitSummaryRangeText(summary) + "\n\n")

	fmt.Fprintf(&output, "Completed cycles in range: %d\n", summary.CycleCount)
	if summary.CycleCount > 0 {
		fmt.Fprintf(&output, "Typical (median) cycle length: %d days (shortest %d, longest %d)\n", summary.MedianCycleLength, summary.MinCycleLength, summary.MaxCycleLength)
		if summary.MedianPeriodLength > 0 {
			fmt.Fprintf(&output, "Typical (median) period length: %d days\n", summary.MedianPeriodLength)
		}
	}
	fmt.Fprintf(&output, "Luteal phase basis: %s\n\n", visitSummaryLutealText(summary))

	if summary.CycleCount == 0 {
		output.WriteString("No completed cycle began in this range.\n")
	} else {
		output.WriteString("Start       Length  Period  Ovulation\n")
		for _, cycle := range summary.Cycles {
			ovulation := "not identified"
			switch {
			case cycle.OvulationConfirmed:
				ovulation = cycle.OvulationDate.Format(visitSummaryDateLayout) + " (confirmed by temperature)"
			case cycle.OvulationEstimated:
				ovulation = cycle.OvulationDate.Format(visitSummaryDateLayout) + " (estimated)"
			}
			fmt.Fprintf(&output, "%s  %3d d   %2d d    %s\n", cycle.Start.Format(visitSummaryDateLayout), cycle.Length, cycle.PeriodLength, ovulation)
		}
	}
	output.WriteString("\nPredictions are estimates from past cycles, not guarantees, and this sheet is not medical advice.\n")
	return output.String()
}

func visitSummaryRangeText(summary VisitSummary) string {
	from := "first recorded cycle"
	if summary.HasFrom {
		from = summary.From.Format(visitSummaryDateLayout)
	}
	to := "today"
	if summary.HasTo {
		to = summary.To.Format(visitSummaryDateLayout)
	}
	return from + " to " + to
}

func visitSummaryLutealText(summary VisitSummary) string {
	switch summary.LutealPhaseSource {
	case LutealPhaseSourceMeasured:
		return fmt.Sprintf("%d days, measured across %d completed cycles", summary.LutealPhase, summary.LutealPhaseMeasuredCycles)
	case LutealPhaseSourceInferred:
		return fmt.Sprintf("%d days, inferred from logged temperature or mucus", summary.LutealPhase)
	default:
		return fmt.Sprintf("%d days, the model's standard value (not measured for this account)", summary.LutealPhase)
	}
}
