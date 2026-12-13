package services

import (
	"context"
	"reflect"
	"regexp"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// reasonKey is the shape of every published reason key and of the
// `reason:detail` form a delivery failure carries.
var reasonKey = regexp.MustCompile(`^[a-z0-9_]+(?::[a-z0-9_]+)?$`)

// ownerShape is one way an owner can present to the pass. The palette covers
// each class of branch: delivered, delivery failed, delivery off, no endpoint,
// endpoint unreadable, nothing due.
const ownerShapes = 6

// drawOwner builds the index-th owner of a random shape. Shapes vary by
// configuration and endpoint, so the same owner id never stands for one outcome.
func drawOwner(index uint, shape int) (models.WebhookNotifyRecord, map[uint]bool, map[string]bool) {
	record := dueRecord(index, "https://hook.example/"+string(rune('a'+index%26))+"/x", preflightNow, 26)
	unreadable := map[uint]bool{}
	failing := map[string]bool{}
	switch shape {
	case 1:
		failing[record.WebhookURL] = true
	case 2:
		record.WebhookEnabled = false
	case 3:
		record.WebhookURL = "   "
	case 4:
		unreadable[index] = true
	case 5:
		record.LastPeriodStart = nil
		record.WebhookNotifyPeriod, record.WebhookNotifyOvulation = false, false
	}
	return record, unreadable, failing
}

// TestRunOnceObservedMirrorsTheUnobservedPassProperty states the scheduler's
// contract with the observed pass: for any mix of owners, attaching the
// recorder changes nothing about what the pass DOES — the aggregate report is
// the one the plain delivery pass produces — and the sink receives exactly one
// outcome per owner, in listing order, each the verdict the pass's own recorder
// holds, with the actionable flag derived from the reason.
func TestRunOnceObservedMirrorsTheUnobservedPassProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		count := rapid.IntRange(0, 8).Draw(t, "owners")
		var records []models.WebhookNotifyRecord
		unreadable := map[uint]bool{}
		failing := map[string]bool{}
		for index := range count {
			shape := rapid.IntRange(0, ownerShapes-1).Draw(t, "shape")
			record, ownerUnreadable, ownerFailing := drawOwner(uint(index)+1, shape)
			records = append(records, record)
			for id := range ownerUnreadable {
				unreadable[id] = true
			}
			for url := range ownerFailing {
				failing[url] = true
			}
		}

		build := func() (*WebhookNotifyService, *stubNotifyRepo) {
			repo := &stubNotifyRepo{records: records}
			logs := stubLogReader{byUser: map[uint][]models.DailyLog{}}
			for _, record := range records {
				if record.LastPeriodStart != nil {
					logs.byUser[record.ID] = []models.DailyLog{periodStartLog(record.ID, *record.LastPeriodStart)}
				}
			}
			service := newTestNotifyService(repo, logs, stubDecryptor{failFor: unreadable}, &stubDeliverer{failURLs: failing})
			return service, repo
		}

		plainService, _ := build()
		plain, plainErr := plainService.RunOnce(context.Background(), preflightNow, time.UTC, false)

		observedService, _ := build()
		var sink []PreflightOutcome
		observed, observedErr := observedService.RunOnceObserved(context.Background(), preflightNow, time.UTC, func(outcome PreflightOutcome) {
			sink = append(sink, outcome)
		})

		if (plainErr != nil) != (observedErr != nil) || plainErr != nil {
			t.Fatalf("errors diverge: plain=%v observed=%v", plainErr, observedErr)
		}
		if !reflect.DeepEqual(plain, observed) {
			t.Fatalf("observed pass did something different\nplain:    %+v\nobserved: %+v", plain, observed)
		}
		if len(sink) != len(records) {
			t.Fatalf("sink got %d outcomes for %d owners", len(sink), len(records))
		}
		for position, outcome := range sink {
			if outcome.OwnerID != records[position].ID {
				t.Fatalf("outcome %d is owner %d, want %d (listing order)", position, outcome.OwnerID, records[position].ID)
			}
			if outcome.Actionable != PreflightReasonActionable(outcome.Reason) {
				t.Fatalf("owner %d: actionable=%v disagrees with reason %q", outcome.OwnerID, outcome.Actionable, outcome.Reason)
			}
			if !reasonKey.MatchString(outcome.Code()) {
				t.Fatalf("owner %d: reason %q is not a key", outcome.OwnerID, outcome.Code())
			}
		}
	})
}
