package reminders

import (
	"context"
	"log"
	"regexp"
	"strconv"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/services"
)

// Scheduled-pass preflight (journal side of `ovumcy notify --preflight`). The
// CLI diagnostic needs a shell; the built-in scheduler does not, so the pass it
// already drives attaches the SAME recorder and writes the same verdict to the
// process log — one line per owner something can be done about. No second walk,
// no second taxonomy: the reason keys are services.PreflightReason*, a real
// pass can additionally end on delivery_failed/claim_lost, and "worth a line"
// is services.PreflightReasonActionable.
//
// What the line carries, on purpose: owner id, reason key, actionable flag.
// NOT the destination host. The CLI table prints it because an operator asked
// for that table; the journal is written unasked on every scheduled pass, to
// whatever the container runtime collects, and owner id + reason already names
// the fix (re-save the URL, turn delivery on). Fewer facts, same verdict.

// observedPassRunner is the optional seam a PassRunner may satisfy on top of
// RunOnce. *services.WebhookNotifyService satisfies it; a stub that does not
// simply runs unobserved, exactly as before.
type observedPassRunner interface {
	RunOnceObserved(ctx context.Context, now time.Time, location *time.Location, sink services.PreflightOutcomeSink) (services.NotifyReport, error)
}

// journalLinePrefix keeps every preflight line greppable apart from the
// scheduler's own lifecycle lines ("reminder scheduler: …").
const journalLinePrefix = "reminder scheduler: notify preflight"

// reasonKeyShape is the only text that may follow reason=. It is the shape of
// every services.PreflightReason* key and of the `reason:detail` form
// PreflightOutcome.Code builds, so a key can never add a space, a quote or a
// newline that forges a second journal record.
var reasonKeyShape = regexp.MustCompile(`^[a-z0-9_]+(?::[a-z0-9_]+)?$`)

// unknownReasonKey replaces a reason that is not a well-formed key. No current
// branch can produce one; the substitution is what keeps that a tested
// property of the formatter rather than an assumption.
const unknownReasonKey = "invalid_reason"

// preflightJournalLine renders one owner's verdict. It reads ONLY the owner id,
// the reason key and the derived actionable flag of its argument: the host,
// the due count and everything else about the outcome are unreachable from
// here, so no endpoint material can reach the journal through this function.
func preflightJournalLine(outcome services.PreflightOutcome) string {
	reason := outcome.Code()
	if !reasonKeyShape.MatchString(reason) {
		reason = unknownReasonKey
	}
	actionable := outcome.Actionable && services.PreflightReasonActionable(outcome.Reason)
	return journalLinePrefix + " owner_id=" + strconv.FormatUint(uint64(outcome.OwnerID), 10) +
		" reason=" + reason + " actionable=" + strconv.FormatBool(actionable)
}

// logActionableOutcome writes one journal line for an actionable outcome. One
// line per owner is the recorder's guarantee (a later record for an owner
// replaces the earlier one); an owner with nothing to act on writes nothing, so
// a healthy deployment's daily pass stays silent.
func logActionableOutcome(outcome services.PreflightOutcome) {
	if outcome.Actionable {
		log.Print(preflightJournalLine(outcome))
	}
}

// runObservedPass runs one scheduled delivery pass. When the runner supports
// observation, the pass's own recorder feeds the journal; otherwise this is
// the plain RunOnce call it always was.
func (s *Scheduler) runObservedPass(ctx context.Context, now time.Time) error {
	observed, ok := s.runner.(observedPassRunner)
	if !ok {
		_, err := s.runner.RunOnce(ctx, now, s.config.Location, false)
		return err
	}
	_, err := observed.RunOnceObserved(ctx, now, s.config.Location, logActionableOutcome)
	return err
}
