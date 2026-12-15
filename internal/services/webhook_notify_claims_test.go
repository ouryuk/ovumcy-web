package services

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// TestNotifyWatermarkAdvancesOnlyOnSuccess proves the write-on-success rule: a
// successful send advances the watermark; a failed send leaves it unwritten so a
// later pass retries.
func TestNotifyWatermarkAdvancesOnlyOnSuccess(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	recordOK := dueRecord(1, "https://ok.example/hook", now, 26)
	recordFail := dueRecord(2, "https://fail.example/hook", now, 26)

	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{recordOK, recordFail}}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{
		1: {periodStartLog(1, *recordOK.LastPeriodStart)},
		2: {periodStartLog(2, *recordFail.LastPeriodStart)},
	}}
	deliverer := &stubDeliverer{failURLs: map[string]bool{"https://fail.example/hook": true}}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if report.Sent != 1 || report.Failed != 1 {
		t.Fatalf("expected sent=1 failed=1, got sent=%d failed=%d", report.Sent, report.Failed)
	}

	writes := repo.writes()
	if len(writes) != 1 {
		t.Fatalf("expected exactly one watermark write (the successful owner), got %d", len(writes))
	}
	if writes[0].userID != 1 {
		t.Fatalf("watermark should have advanced only for owner 1, got owner %d", writes[0].userID)
	}
	if writes[0].reminderType != DueReminderTypePeriod {
		t.Fatalf("expected period watermark, got %q", writes[0].reminderType)
	}
	// The failed owner must be flagged for observability.
	if len(report.OwnerIDsFailed) != 1 || report.OwnerIDsFailed[0] != 2 {
		t.Fatalf("expected owner 2 flagged as failed, got %v", report.OwnerIDsFailed)
	}
}

// TestNotifyIdempotentSecondPassSkips proves idempotency forward: once a reminder
// is sent and its watermark set, a second pass with that watermark sends nothing.
func TestNotifyIdempotentSecondPassSkips(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	record := dueRecord(1, "https://a.example/hook", now, 26)
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{1: {periodStartLog(1, *record.LastPeriodStart)}}}

	// First pass: sends once, records the watermark it wrote.
	repo1 := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}}
	deliverer1 := &stubDeliverer{}
	service1 := newTestNotifyService(repo1, logs, stubDecryptor{}, deliverer1)
	report1, err := service1.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	if report1.Sent != 1 {
		t.Fatalf("first pass expected 1 sent, got %d", report1.Sent)
	}
	writes := repo1.writes()
	if len(writes) != 1 {
		t.Fatalf("first pass expected 1 watermark write, got %d", len(writes))
	}
	sentAnchor := writes[0].anchor

	// Second pass: feed the SAME record but with the period watermark now set to
	// the anchor the first pass wrote → the decision must skip it.
	record2 := record
	record2.WebhookPeriodLastSentCycleStart = &sentAnchor
	repo2 := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record2}}
	deliverer2 := &stubDeliverer{}
	service2 := newTestNotifyService(repo2, logs, stubDecryptor{}, deliverer2)
	report2, err := service2.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}
	if report2.Sent != 0 {
		t.Fatalf("second pass must send nothing (idempotent), sent=%d", report2.Sent)
	}
	if len(deliverer2.deliveries()) != 0 {
		t.Fatal("second pass made an outbound delivery despite the watermark")
	}
	if report2.SkippedIdempotent != 1 {
		t.Fatalf("second pass should report 1 skipped-idempotent, got %d", report2.SkippedIdempotent)
	}
}

// TestNotifyRetriesAfterFailure proves idempotency the other direction: a failed
// delivery does not advance the watermark, so a subsequent pass retries it.
func TestNotifyRetriesAfterFailure(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	record := dueRecord(1, "https://a.example/hook", now, 26)
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{1: {periodStartLog(1, *record.LastPeriodStart)}}}

	// First pass fails delivery → no watermark.
	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}}
	failing := &stubDeliverer{failEvery: true}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, failing)
	report1, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("first RunOnce: %v", err)
	}
	if report1.Failed != 1 || report1.Sent != 0 {
		t.Fatalf("first pass expected failed=1 sent=0, got failed=%d sent=%d", report1.Failed, report1.Sent)
	}
	if len(repo.writes()) != 0 {
		t.Fatal("failed delivery must NOT advance the watermark")
	}

	// Second pass with the SAME (unadvanced) record succeeds → retried & sent.
	repo2 := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}}
	ok := &stubDeliverer{}
	service2 := newTestNotifyService(repo2, logs, stubDecryptor{}, ok)
	report2, err := service2.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("second RunOnce: %v", err)
	}
	if report2.Sent != 1 {
		t.Fatalf("retry pass expected sent=1, got %d", report2.Sent)
	}
}

// overdueResumeRecord is the owner of the resume timeline: a regular 28-day
// account with period reminders on and a 3-day lead, anchored at the given last
// period start and carrying the watermark a previous pass would have written.
func overdueResumeRecord(lastPeriodStart time.Time, periodWatermark *time.Time) models.WebhookNotifyRecord {
	anchor := lastPeriodStart
	return models.WebhookNotifyRecord{
		ID:                              1,
		CycleLength:                     28,
		PeriodLength:                    5,
		LutealPhase:                     14,
		LastPeriodStart:                 &anchor,
		WebhookEnabled:                  true,
		WebhookURL:                      "https://a.example/hook",
		WebhookNotifyPeriod:             true,
		WebhookNotifyOvulation:          false,
		ReminderLeadDays:                3,
		WebhookPeriodLastSentCycleStart: periodWatermark,
	}
}

// runOverdueResumePass runs one notify pass over a single owner and returns the
// report together with the stubs, so the caller can assert on deliveries and
// watermark writes.
func runOverdueResumePass(t *testing.T, record models.WebhookNotifyRecord, dayLogs []models.DailyLog, now time.Time) (NotifyReport, *stubNotifyRepo, *stubDeliverer) {
	t.Helper()
	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}}
	deliverer := &stubDeliverer{}
	service := newTestNotifyService(repo, stubLogReader{byUser: map[uint][]models.DailyLog{1: dayLogs}}, stubDecryptor{}, deliverer)
	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce at %s: %v", now.Format("2006-01-02"), err)
	}
	return report, repo, deliverer
}

// TestNotifyOverdueCycleLeavesNoWatermarkAndResumesOnce walks the whole idempotency
// story an overdue cycle used to break, as four passes over one owner.
//
// The watermark is keyed on the PREDICTED next-period date, which is also the
// reminder's cycle anchor. While a cycle runs past its reference length the
// projection rolls forward one whole cycle at a time, so before the overdue gate
// every roll produced an anchor no watermark covered and re-armed a fresh "period
// soon" send — once per invented cycle, for as long as the cycle stayed open.
//
//   - 2026-03-23, cycle day 26: the honest reminder for 2026-03-26 is sent and its
//     watermark written.
//   - 2026-04-20, cycle day 54: the projection has rolled to 2026-04-23, three days
//     out and inside the lead window, but the account is overdue — nothing is sent,
//     AND nothing is written, so the watermark still points at 2026-03-26. That is
//     the resume path: suppression that wrote a watermark for the phantom would
//     have consumed the next real cycle's key.
//   - 2026-05-27, after the owner logs the real cycle start on 2026-05-02: the
//     reminder for 2026-05-30 fires exactly once past the stale 2026-03-26
//     watermark, and advances it.
//   - Same day, with the advanced watermark: nothing again.
func TestNotifyOverdueCycleLeavesNoWatermarkAndResumesOnce(t *testing.T) {
	anchor := notifyDay(2026, time.February, 26)
	history := []models.DailyLog{
		periodStartLog(1, notifyDay(2025, time.December, 4)),
		periodStartLog(1, notifyDay(2026, time.January, 1)),
		periodStartLog(1, notifyDay(2026, time.January, 29)),
		periodStartLog(1, anchor),
	}

	// Pass 1 — inside the reference length: the estimate is honest and is sent.
	report1, repo1, deliverer1 := runOverdueResumePass(t, overdueResumeRecord(anchor, nil), history, notifyDay(2026, time.March, 23))
	if report1.Sent != 1 {
		t.Fatalf("pass 1 expected one honest reminder sent, got sent=%d due=%d", report1.Sent, report1.Due)
	}
	writes1 := repo1.writes()
	if len(writes1) != 1 {
		t.Fatalf("pass 1 expected one watermark write, got %d", len(writes1))
	}
	firstWatermark := writes1[0].anchor
	if got := firstWatermark.Format("2006-01-02"); got != "2026-03-26" {
		t.Fatalf("pass 1 watermark = %s, want the predicted 2026-03-26", got)
	}
	if got := deliverer1.deliveries()[0].payload.EventDate; got != "2026-03-26" {
		t.Fatalf("pass 1 delivered event date = %s, want 2026-03-26", got)
	}

	// Pass 2 — the period never came and the cycle is overdue. The phantom
	// 2026-04-23 is in-window, so only the overdue gate keeps it out.
	report2, repo2, deliverer2 := runOverdueResumePass(t, overdueResumeRecord(anchor, &firstWatermark), history, notifyDay(2026, time.April, 20))
	if report2.Due != 0 || report2.Sent != 0 {
		t.Fatalf("pass 2 must compute nothing for an overdue cycle, got due=%d sent=%d", report2.Due, report2.Sent)
	}
	if len(deliverer2.deliveries()) != 0 {
		t.Fatalf("pass 2 delivered a phantom reminder: %#v", deliverer2.deliveries())
	}
	if len(repo2.writes()) != 0 {
		t.Fatalf("pass 2 wrote a watermark for a reminder it never sent: %#v", repo2.writes())
	}
	if report2.SkippedIdempotent != 0 {
		t.Fatalf("pass 2 should have no candidate at all, not one hidden by a watermark (skipped=%d)", report2.SkippedIdempotent)
	}

	// Pass 3 — the owner logs the real cycle start. The stale watermark still
	// names 2026-03-26, so the new cycle's reminder is free to fire once.
	resumed := notifyDay(2026, time.May, 2)
	resumedLogs := append(append([]models.DailyLog{}, history...), periodStartLog(1, resumed))
	report3, repo3, deliverer3 := runOverdueResumePass(t, overdueResumeRecord(resumed, &firstWatermark), resumedLogs, notifyDay(2026, time.May, 27))
	if report3.Sent != 1 {
		t.Fatalf("pass 3 expected exactly one reminder after the real cycle start, got sent=%d due=%d", report3.Sent, report3.Due)
	}
	writes3 := repo3.writes()
	if len(writes3) != 1 {
		t.Fatalf("pass 3 expected one watermark write, got %d", len(writes3))
	}
	resumedWatermark := writes3[0].anchor
	if got := resumedWatermark.Format("2006-01-02"); got != "2026-05-30" {
		t.Fatalf("pass 3 watermark = %s, want the new cycle's 2026-05-30", got)
	}
	if got := deliverer3.deliveries()[0].payload.EventDate; got != "2026-05-30" {
		t.Fatalf("pass 3 delivered event date = %s, want 2026-05-30", got)
	}

	// Pass 4 — the same day again: exactly once means once.
	report4, repo4, deliverer4 := runOverdueResumePass(t, overdueResumeRecord(resumed, &resumedWatermark), resumedLogs, notifyDay(2026, time.May, 27))
	if report4.Sent != 0 || len(deliverer4.deliveries()) != 0 {
		t.Fatalf("pass 4 must send nothing, got sent=%d deliveries=%d", report4.Sent, len(deliverer4.deliveries()))
	}
	if len(repo4.writes()) != 0 {
		t.Fatalf("pass 4 wrote a watermark despite sending nothing: %#v", repo4.writes())
	}
}

// TestNotifyDryRunMakesNoRequestOrWatermark proves --dry-run computes due
// reminders but performs no delivery and writes no watermark.
func TestNotifyDryRunMakesNoRequestOrWatermark(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	record := dueRecord(1, "https://a.example/hook", now, 26)
	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{1: {periodStartLog(1, *record.LastPeriodStart)}}}
	deliverer := &stubDeliverer{}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, true)
	if err != nil {
		t.Fatalf("RunOnce dry: %v", err)
	}
	if report.Due == 0 {
		t.Fatal("dry run should still compute that a reminder is due")
	}
	if report.Sent != 0 {
		t.Fatalf("dry run must not send, sent=%d", report.Sent)
	}
	if len(deliverer.deliveries()) != 0 {
		t.Fatal("dry run made an outbound delivery")
	}
	if len(repo.writes()) != 0 {
		t.Fatal("dry run wrote a watermark")
	}
	if !report.DryRun {
		t.Fatal("report should record DryRun=true")
	}
	// The dry-run preview must describe what would be sent with the destination
	// HOST only — never the full URL or its path/token.
	if len(report.DryRunPreview) != report.Due {
		t.Fatalf("expected one preview line per due reminder, got %d preview vs %d due", len(report.DryRunPreview), report.Due)
	}
	for _, line := range report.DryRunPreview {
		if line.Host != "a.example" {
			t.Fatalf("preview should carry host-only, got %q", line.Host)
		}
		if strings.Contains(line.Host, "/") || strings.Contains(line.Host, "hook") {
			t.Fatalf("preview host leaked path/URL: %q", line.Host)
		}
		if line.Type == "" || line.EventDate == "" {
			t.Fatalf("preview line missing type/date: %+v", line)
		}
	}
}

// TestNotifyClaimFailureDeliversNothing proves the claim is a precondition of the
// request, not bookkeeping around it: when the claim cannot be taken (a storage
// error), NOTHING is delivered. Counting it as failed is what an operator needs —
// the reminder is still pending and the next pass retries it.
func TestNotifyClaimFailureDeliversNothing(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	record := dueRecord(1, "https://a.example/hook", now, 26)
	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}, claimErr: errors.New("watermark claim failed")}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{1: {periodStartLog(1, *record.LastPeriodStart)}}}
	deliverer := &stubDeliverer{}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if len(deliverer.deliveries()) != 0 {
		t.Fatalf("an unclaimed reminder must never be delivered, deliveries=%d", len(deliverer.deliveries()))
	}
	if report.Sent != 0 || report.Failed != 1 {
		t.Fatalf("expected sent=0 failed=1 for an unclaimable reminder, got sent=%d failed=%d", report.Sent, report.Failed)
	}
	if len(report.OwnerIDsFailed) != 1 || report.OwnerIDsFailed[0] != 1 {
		t.Fatalf("expected owner 1 flagged as failed, got %v", report.OwnerIDsFailed)
	}
}

// TestNotifyLostClaimSkipsWithoutDelivering proves the losing side of the race:
// when a concurrent pass already owns the (owner, kind, anchor), this pass makes
// NO outbound request and accounts the reminder as skipped-idempotent — the
// reminder is being delivered, just not by this pass, so it is not a failure.
func TestNotifyLostClaimSkipsWithoutDelivering(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	record := dueRecord(1, "https://a.example/hook", now, 26)
	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}, claimLost: true}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{1: {periodStartLog(1, *record.LastPeriodStart)}}}
	deliverer := &stubDeliverer{}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if report.Due != 1 {
		t.Fatalf("the decision still computes the reminder as due, due=%d", report.Due)
	}
	if len(deliverer.deliveries()) != 0 {
		t.Fatalf("a lost claim must not deliver, deliveries=%d", len(deliverer.deliveries()))
	}
	if report.Sent != 0 || report.Failed != 0 {
		t.Fatalf("a lost claim is neither a send nor a failure, sent=%d failed=%d", report.Sent, report.Failed)
	}
	if report.SkippedIdempotent != 1 {
		t.Fatalf("a lost claim must be accounted skipped-idempotent, skipped=%d", report.SkippedIdempotent)
	}
}

// TestNotifyFailedDeliveryReleasesTheClaim proves the retry semantics survive the
// claim: a failed POST hands the claim back, keyed on the same (owner, kind,
// anchor), so the watermark is left where the pass found it and the reminder
// stays retryable instead of turning into a permanent skip.
func TestNotifyFailedDeliveryReleasesTheClaim(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	record := dueRecord(1, "https://a.example/hook", now, 26)
	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{1: {periodStartLog(1, *record.LastPeriodStart)}}}
	deliverer := &stubDeliverer{failEvery: true}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if report.Failed != 1 || report.Sent != 0 {
		t.Fatalf("expected failed=1 sent=0, got failed=%d sent=%d", report.Failed, report.Sent)
	}
	releases := repo.released()
	if len(releases) != 1 {
		t.Fatalf("a failed delivery must release its claim exactly once, got %d releases", len(releases))
	}
	if releases[0].userID != 1 || releases[0].reminderType != DueReminderTypePeriod {
		t.Fatalf("release must name the claimed owner and kind, got %+v", releases[0])
	}
	if len(repo.writes()) != 0 {
		t.Fatal("after the release the watermark must stand exactly where the pass found it")
	}
}

// TestNotifyClaimsAgainstTheWatermarkItsSnapshotCarried proves the pass hands the
// compare-and-set the value it actually read, not nil and not the anchor. That
// argument is what makes a stale pass lose instead of writing the watermark
// backwards, and it is what a release restores — so the release must be given the
// SAME value, which is exactly what the claim replaced.
func TestNotifyClaimsAgainstTheWatermarkItsSnapshotCarried(t *testing.T) {
	// An owner whose previous cycle's reminder was already sent: the snapshot
	// carries a watermark, and the reminder now due belongs to a later cycle.
	anchor := notifyDay(2026, time.February, 26)
	stale := notifyDay(2026, time.January, 29)
	history := []models.DailyLog{
		periodStartLog(1, notifyDay(2026, time.January, 1)),
		periodStartLog(1, stale),
		periodStartLog(1, anchor),
	}
	record := overdueResumeRecord(anchor, &stale)

	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}}
	deliverer := &stubDeliverer{failEvery: true}
	service := newTestNotifyService(repo, stubLogReader{byUser: map[uint][]models.DailyLog{1: history}}, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), notifyDay(2026, time.March, 23), time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if report.Due != 1 {
		t.Fatalf("expected one due reminder for this timeline, got due=%d", report.Due)
	}

	if len(repo.claimExpected) != 1 {
		t.Fatalf("expected exactly one claim, got %d", len(repo.claimExpected))
	}
	if repo.claimExpected[0] == nil || !repo.claimExpected[0].Equal(stale) {
		t.Fatalf("the claim must compare against the snapshot's watermark %s, got %v", stale, repo.claimExpected[0])
	}
	if len(repo.releaseRestored) != 1 {
		t.Fatalf("the failed delivery must release its claim exactly once, got %d", len(repo.releaseRestored))
	}
	if repo.releaseRestored[0] == nil || !repo.releaseRestored[0].Equal(stale) {
		t.Fatalf("the release must restore what the claim replaced (%s), got %v", stale, repo.releaseRestored[0])
	}
}

// TestNotifyClaimsAgainstTheRevocationEpochItsSnapshotCarried is the wiring half
// of the revocation guard (finding PRIV-1 / SEC-01). The repository refuses a
// claim whose epoch has been overtaken, but that refusal is only reachable if the
// pass hands it the epoch from the SAME snapshot everything else about this send
// came from — the enabled flag, the per-kind opt-in, and the URL it is about to
// POST to. A pass passing a constant, or re-reading a fresher value at claim
// time, would agree with whatever a revocation had just written: the check would
// still be present in the SQL and inert in practice.
func TestNotifyClaimsAgainstTheRevocationEpochItsSnapshotCarried(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	record := dueRecord(1, "https://a.example/hook", now, 26)
	// A value no zero-valued field and no counter starting at one could produce.
	record.WebhookConfigVersion = 7
	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{1: {periodStartLog(1, *record.LastPeriodStart)}}}
	deliverer := &stubDeliverer{}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if report.Sent != 1 {
		t.Fatalf("expected the reminder to be delivered, got sent=%d", report.Sent)
	}
	if len(repo.claimEpochs) != 1 {
		t.Fatalf("expected exactly one claim, got %d", len(repo.claimEpochs))
	}
	if repo.claimEpochs[0] != record.WebhookConfigVersion {
		t.Fatalf("the claim must pin the snapshot's revocation epoch %d, got %d", record.WebhookConfigVersion, repo.claimEpochs[0])
	}
}

// TestNotifyReleaseFailureStillReportsTheFailedDelivery proves a release that
// itself errors does not change the pass's accounting: the delivery failed and is
// reported as failed, nothing is delivered twice, and the pass continues.
func TestNotifyReleaseFailureStillReportsTheFailedDelivery(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	record := dueRecord(1, "https://a.example/hook", now, 26)
	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}, releaseErr: errors.New("release failed")}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{1: {periodStartLog(1, *record.LastPeriodStart)}}}
	deliverer := &stubDeliverer{failEvery: true}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("a release failure must not fail the pass: %v", err)
	}
	if report.Failed != 1 || report.Sent != 0 {
		t.Fatalf("expected failed=1 sent=0, got failed=%d sent=%d", report.Failed, report.Sent)
	}
	if len(deliverer.deliveries()) != 1 {
		t.Fatalf("expected exactly one attempted delivery, got %d", len(deliverer.deliveries()))
	}
}
