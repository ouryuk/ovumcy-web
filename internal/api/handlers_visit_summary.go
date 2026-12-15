package api

import (
	"context"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/ovumcy/ovumcy-web/internal/models"
	"github.com/ovumcy/ovumcy-web/internal/services"
)

// visitSummaryDateInputLayout is the value the range form's native date inputs
// carry and read: the same YYYY-MM-DD the export range accepts.
const visitSummaryDateInputLayout = "2006-01-02"

// ShowVisitSummary renders the clinician visit summary: the owner's completed
// cycles that began inside the requested range, the typical figures over them,
// and the luteal basis and disclaimer the predictions carry.
//
// The route is owner-gated like every other health surface, and the page is
// built from cycle dates and lengths alone — the view data never receives the
// user's name, email or webhook settings, so none of them can reach the sheet,
// its printout or the copied text. The range is read exactly as the exports
// read theirs (same parser, same error mapping), so `?from=&to=` behave the
// same on every hand-off surface.
func (handler *Handler) ShowVisitSummary(c fiber.Ctx) error {
	user, handled, err := handler.currentUserOrRedirectToLogin(c)
	if err != nil {
		return err // codecov:ignore -- unreachable: redirecting writes into the in-memory response, which cannot fail
	}
	if handled {
		return nil
	}

	fromRaw, toRaw := exportRangeInputValues(c)
	from, to, rangeErr := services.ParseExportRange(fromRaw, toRaw, handler.requestLocation(c))
	if rangeErr != nil {
		return handler.respondMappedError(c, mapExportRangeError(rangeErr))
	}

	language, messages, now := handler.currentPageViewContext(c)
	data, err := handler.buildVisitSummaryPageData(c.Context(), user, language, messages, now, handler.requestLocation(c), fromRaw, toRaw, from, to)
	if err != nil {
		return handler.respondMappedError(c, mapStatsPageViewError(err))
	}

	return handler.render(c, "visit_summary", data)
}

func (handler *Handler) buildVisitSummaryPageData(ctx context.Context, user *models.User, language string, messages map[string]string, now time.Time, location *time.Location, fromRaw string, toRaw string, from *time.Time, to *time.Time) (fiber.Map, error) {
	summary, err := handler.statsService.BuildVisitSummary(ctx, user, from, to, now, location)
	if err != nil {
		return nil, err
	}
	typical := buildVisitSummaryTypicalLines(messages, summary)

	return fiber.Map{
		"Title":       localizedPageTitle(messages, "meta.title.visit_summary", "Ovumcy | Visit summary"),
		"CurrentUser": user,
		// No identity anywhere in the markup, the printout or the copied text:
		// the layout leaves the account chip off a page that sets this.
		"HideIdentity":       true,
		"Summary":            summary,
		"CyclesTitle":        formatVisitSummaryMessage(messages, "visit.cycles_title", "Completed cycles: %d", summary.CycleCount),
		"HasCycles":          summary.CycleCount > 0,
		"TypicalLines":       typical,
		"HasTypicalLines":    len(typical) > 0,
		"LutealLine":         buildVisitSummaryLutealLine(messages, summary),
		"RangeLabel":         buildVisitSummaryRangeLabel(messages, summary),
		"FromInput":          visitSummaryDateInput(summary.From, summary.HasFrom),
		"ToInput":            visitSummaryDateInput(summary.To, summary.HasTo),
		"GeneratedOn":        services.LocalizedDateDisplay(language, services.DateAtLocation(now, location)),
		"SummaryText":        services.FormatVisitSummaryText(summary, now),
		"CopySuccessMessage": translateMessage(messages, "visit.copied"),
		"CopyFailureMessage": translateMessage(messages, "visit.copy_failed"),
		"Disclaimer":         translateMessage(messages, "medical.disclaimer"),
	}, nil
}

// buildVisitSummaryTypicalLines is the "typical cycle" block: one line for
// the cycle length, one for the period length when any in-range cycle
// recorded period days. Nothing is reported from a sample of zero.
func buildVisitSummaryTypicalLines(messages map[string]string, summary services.VisitSummary) []string {
	typical := []string{}
	if summary.CycleCount == 0 {
		return typical
	}
	typical = append(typical, formatVisitSummaryMessage(messages, "visit.typical_cycle",
		"Typical (median) cycle: %d days, from %d to %d.", summary.MedianCycleLength, summary.MinCycleLength, summary.MaxCycleLength))
	if summary.MedianPeriodLength > 0 {
		typical = append(typical, formatVisitSummaryMessage(messages, "visit.typical_period",
			"Typical (median) period: %d days.", summary.MedianPeriodLength))
	}
	return typical
}

// buildVisitSummaryLutealLine names the luteal length the predictions consume
// and where it came from: one catalogue pattern per source.
func buildVisitSummaryLutealLine(messages map[string]string, summary services.VisitSummary) string {
	switch summary.LutealPhaseSource {
	case services.LutealPhaseSourceMeasured:
		return formatVisitSummaryMessage(messages, "visit.luteal_measured",
			"Luteal phase: %d days, measured across %d completed cycles.", summary.LutealPhase, summary.LutealPhaseMeasuredCycles)
	case services.LutealPhaseSourceInferred:
		return formatVisitSummaryMessage(messages, "visit.luteal_inferred",
			"Luteal phase: %d days, inferred from logged temperature or mucus.", summary.LutealPhase)
	default:
		return formatVisitSummaryMessage(messages, "visit.luteal_default",
			"Luteal phase: %d days, the model's standard value.", summary.LutealPhase)
	}
}

// formatVisitSummaryMessage renders one catalogue pattern with its English
// fallback, in the shape the stats summaries already use.
func formatVisitSummaryMessage(messages map[string]string, key string, fallback string, args ...any) string {
	pattern, translated := lookupMessage(messages, key)
	if !translated {
		pattern = fallback
	}
	return fmt.Sprintf(pattern, args...)
}

// buildVisitSummaryRangeLabel names the range the sheet covers in one phrase:
// both bounds, one, or the whole recorded history.
func buildVisitSummaryRangeLabel(messages map[string]string, summary services.VisitSummary) string {
	switch {
	case summary.HasFrom && summary.HasTo:
		return formatVisitSummaryMessage(messages, "visit.range_label_both", "%s to %s",
			summary.From.Format(visitSummaryDateInputLayout), summary.To.Format(visitSummaryDateInputLayout))
	case summary.HasFrom:
		return formatVisitSummaryMessage(messages, "visit.range_label_from", "From %s", summary.From.Format(visitSummaryDateInputLayout))
	case summary.HasTo:
		return formatVisitSummaryMessage(messages, "visit.range_label_to", "Until %s", summary.To.Format(visitSummaryDateInputLayout))
	default:
		return translateMessage(messages, "visit.range_all")
	}
}

func visitSummaryDateInput(day time.Time, present bool) string {
	if !present {
		return ""
	}
	return day.Format(visitSummaryDateInputLayout)
}
