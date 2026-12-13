package reminders

import (
	"bytes"
	"context"
	"log"
	"regexp"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/ovumcy/ovumcy-web/internal/services"
)

// journalShape is the whole grammar of a preflight journal line: a fixed
// prefix, the owner id, one reason key, the flag, end of record. A line that
// matches it cannot open a second record, and carries no field a host, URL,
// token, query string or path could hide in.
var journalShape = regexp.MustCompile(`^reminder scheduler: notify preflight owner_id=[0-9]+ reason=[a-z0-9_]+(?::[a-z0-9_]+)? actionable=(true|false)\n$`)

// journalReasonKeys are the only reason keys the notify pass can record: the
// published preflight contract plus the deliverer/claim details a REAL pass
// attaches to delivery_failed.
var journalReasonKeys = []string{
	services.PreflightReasonOK, services.PreflightReasonDeliveryDisabled,
	services.PreflightReasonNoEndpoint, services.PreflightReasonEndpointUnreadable,
	services.PreflightReasonEndpointInvalid, services.PreflightReasonPrivateAddressBlocked,
	services.PreflightReasonLogsUnreadable, services.PreflightReasonPredictionsSuppressed,
	services.PreflightReasonNoReminderKind, services.PreflightReasonAlreadySent,
	services.PreflightReasonNotDue, services.PreflightReasonDeliveryFailed,
	services.PreflightReasonClaimLost,
	"delivery_failed:transport_error", "delivery_failed:redirect_refused",
	"delivery_failed:non_2xx", "delivery_failed:scheme_not_allowed",
	"delivery_failed:private_address_blocked", "delivery_failed:claim_error",
}

// secretMaterial draws text shaped like the parts of an endpoint that must
// never reach the journal: scheme, userinfo, host, port, path, query and token.
// Drawn from arbitrary printable text (always with one character the journal
// grammar cannot contain, so "contains the host" cannot pass by accident) so a
// counterexample is shrunk to the shortest string that leaks.
func secretMaterial(t *rapid.T, label string) string {
	return rapid.StringMatching(`[\x21-\x7e]{0,20}[A-Z%+][\x21-\x7e]{0,20}`).Draw(t, label)
}

// TestPreflightJournalLineNeverCarriesSecretMaterial is the one invariant of the
// scheduled-pass preflight: whatever the pass decided about an owner, the
// journal line is a function of the owner id and the reason key alone. The
// outcome's host (and due count, and its own actionable bit) may hold any text
// at all — a URL, a token, a forged key — and the line stays inside the
// journal grammar with the flag derived from the reason.
func TestPreflightJournalLineNeverCarriesSecretMaterial(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		ownerID := rapid.Uint().Draw(t, "ownerID")
		reason := secretMaterial(t, "reason")
		detail := secretMaterial(t, "detail")
		outcome := services.PreflightOutcome{
			OwnerID:    ownerID,
			Host:       "https://user:" + secretMaterial(t, "token") + "@" + secretMaterial(t, "host") + ":8443/" + secretMaterial(t, "path") + "?" + secretMaterial(t, "query"),
			Due:        rapid.Int().Draw(t, "due"),
			Reason:     reason,
			Detail:     detail,
			Actionable: rapid.Bool().Draw(t, "actionable"),
		}

		line := preflightJournalLine(outcome) + "\n"
		if !journalShape.MatchString(line) {
			t.Fatalf("line escapes the journal grammar: %q", line)
		}
		// The same verdict with a different destination, due count and flag is the
		// same line: none of them is an input.
		twin := outcome
		twin.Host, twin.Due, twin.Actionable = "", outcome.Due+1, !outcome.Actionable
		if got := preflightJournalLine(twin) + "\n"; got != line {
			t.Fatalf("line depends on something other than owner id and reason: %q vs %q", line, got)
		}
		// A well-formed key is printed as-is and decides the flag; anything else
		// is replaced, never echoed.
		code := reason
		if detail != "" {
			code += ":" + detail
		}
		wantFlag := services.PreflightReasonActionable(reason)
		if reasonKeyShape.MatchString(code) {
			if !strings.Contains(line, " reason="+code+" actionable=") || !strings.HasSuffix(line, "actionable="+boolText(wantFlag)+"\n") {
				t.Fatalf("well-formed key %q not reported verbatim: %q", code, line)
			}
		} else if strings.Contains(line, code) && code != "" {
			t.Fatalf("malformed key %q echoed into the journal: %q", code, line)
		}
	})
}

func boolText(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

// TestPreflightJournalCoversEveryReasonKey pins that each key the pass can
// emit passes the journal grammar, so the substitution branch never fires for
// a real verdict and the flag matches the published classification.
func TestPreflightJournalCoversEveryReasonKey(t *testing.T) {
	for _, code := range journalReasonKeys {
		reason, detail, _ := strings.Cut(code, ":")
		outcome := services.PreflightOutcome{OwnerID: 1, Reason: reason, Detail: detail}
		outcome.Actionable = services.PreflightReasonActionable(reason)
		line := preflightJournalLine(outcome) + "\n"
		if !journalShape.MatchString(line) || !strings.Contains(line, "reason="+code+" ") {
			t.Fatalf("key %q does not render as itself: %q", code, line)
		}
	}
}

// observedRunner is a PassRunner that also satisfies observedPassRunner and
// hands the sink whatever outcomes it was built with, as a real pass's
// recorder would after its walk.
type observedRunner struct {
	outcomes []services.PreflightOutcome
	report   services.NotifyReport
	err      error
}

func (r *observedRunner) RunOnce(context.Context, time.Time, *time.Location, bool) (services.NotifyReport, error) {
	return r.report, r.err
}

func (r *observedRunner) RunOnceObserved(_ context.Context, _ time.Time, _ *time.Location, sink services.PreflightOutcomeSink) (services.NotifyReport, error) {
	for _, outcome := range r.outcomes {
		sink(outcome)
	}
	return r.report, r.err
}

// TestScheduledPassJournalsActionableOwnersProperty drives the scheduler's own
// entry point: whatever outcomes a pass records, the process log gains exactly
// one grammatical line per actionable record — and nothing at all for the rest
// — with no host or due count from the outcome, and a flag derived from the
// reason rather than copied from the record.
func TestScheduledPassJournalsActionableOwnersProperty(t *testing.T) {
	var journal bytes.Buffer
	previous, previousFlags := log.Writer(), log.Flags()
	log.SetOutput(&journal)
	// No date/time prefix: the comparison is against the record itself.
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(previous)
		log.SetFlags(previousFlags)
	})

	rapid.Check(t, func(t *rapid.T) {
		journal.Reset()
		count := rapid.IntRange(0, 12).Draw(t, "owners")
		runner := &observedRunner{}
		var want []string
		for i := 0; i < count; i++ {
			outcome := services.PreflightOutcome{
				OwnerID:    rapid.UintRange(1, 6).Draw(t, "ownerID"),
				Host:       secretMaterial(t, "host"),
				Due:        rapid.Int().Draw(t, "due"),
				Reason:     secretMaterial(t, "reason"),
				Detail:     secretMaterial(t, "detail"),
				Actionable: rapid.Bool().Draw(t, "actionable"),
			}
			runner.outcomes = append(runner.outcomes, outcome)
		}
		// The sink is handed each record the pass stored; the real recorder
		// stores one per owner, so the journal is exactly the actionable records.
		for _, outcome := range runner.outcomes {
			if outcome.Actionable {
				want = append(want, preflightJournalLine(outcome))
			}
		}

		scheduler := New(runner, nil, Config{Hour: 9, Location: time.UTC})
		if err := scheduler.runObservedPass(context.Background(), time.Unix(0, 0)); err != nil {
			t.Fatalf("runObservedPass: %v", err)
		}

		got := strings.Split(strings.TrimSuffix(journal.String(), "\n"), "\n")
		if journal.Len() == 0 {
			got = nil
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("journal mismatch\n got: %q\nwant: %q", got, want)
		}
		for _, line := range got {
			if !journalShape.MatchString(line + "\n") {
				t.Fatalf("journal line escapes the grammar: %q", line)
			}
			for _, outcome := range runner.outcomes {
				if outcome.Host != "" && strings.Contains(line, outcome.Host) {
					t.Fatalf("journal line carries host material %q: %q", outcome.Host, line)
				}
			}
		}
	})
}
