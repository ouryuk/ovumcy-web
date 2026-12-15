package services

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// --- stubs ------------------------------------------------------------------

// capturedDelivery records one (url, payload) pair the notify pass attempted.
type capturedDelivery struct {
	url     string
	payload WebhookPayload
}

// stubDeliverer captures every delivery and can be told to fail for specific
// URLs, so a test can prove which owner's body went to which owner's URL and
// that a failure leaves the watermark unadvanced.
type stubDeliverer struct {
	mu        sync.Mutex
	captured  []capturedDelivery
	failURLs  map[string]bool
	failEvery bool
}

func (stub *stubDeliverer) Deliver(_ context.Context, decryptedURL string, payload WebhookPayload) error {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	stub.captured = append(stub.captured, capturedDelivery{url: decryptedURL, payload: payload})
	if stub.failEvery || stub.failURLs[decryptedURL] {
		return errors.New("stub delivery failure")
	}
	return nil
}

func (stub *stubDeliverer) deliveries() []capturedDelivery {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	out := make([]capturedDelivery, len(stub.captured))
	copy(out, stub.captured)
	return out
}

// stubDecryptor maps a ciphertext token to a plaintext URL deterministically,
// so tests never need a real SECRET_KEY. The stored WebhookURL in each record is
// the plaintext-of-record token; here we simply echo it as the "decrypted" URL.
type stubDecryptor struct {
	failFor map[uint]bool
}

func (stub stubDecryptor) DecryptWebhookURL(userID uint, encryptedURL string) (string, error) {
	if stub.failFor[userID] {
		return "", errors.New("stub decrypt failure")
	}
	return encryptedURL, nil
}

// stubDisclaimer stands in for the i18n adapter: a fixed disclaimer plus the
// English reminder copy for the four catalogue keys the payload names. Language
// is ignored on purpose — that the pass resolves at the OWNER's language is
// guarded against the real catalogue in egress_owner_language_test.go, which
// keeps every other test of the pass free of the locale files.
type stubDisclaimer struct{ text string }

func (stub stubDisclaimer) Disclaimer(string) string { return stub.text }

func (stub stubDisclaimer) Message(_ string, key string) string {
	switch key {
	case reminderPeriodTitleKey:
		return "Period reminder"
	case reminderPeriodMessageKey:
		return "Estimated next period around %s."
	case reminderOvulationTitleKey:
		return "Ovulation reminder"
	case reminderOvulationMessageKey:
		return "Estimated ovulation around %s."
	default:
		return ""
	}
}

// watermarkWrite records one watermark advance.
type watermarkWrite struct {
	userID       uint
	reminderType string
	anchor       time.Time
}

// stubNotifyRepo serves a fixed record set and tracks the watermark column the
// pass leaves behind. A claim appends a write; a release removes the matching one
// again, because a released claim leaves the column exactly where the pass found
// it — so writes() reports the NET watermark writes of a pass and a test can
// still assert that a watermark stands only for a delivered reminder.
//
// claimErr makes the claim itself fail (a storage error before any request);
// claimLost makes it return false, standing in for a concurrent pass that won the
// same anchor.
// claimExpected and releaseRestored record the prior-value argument of each call,
// so a test can assert the claim is compared against — and the release restores —
// the watermark the pass's snapshot actually carried.
// claimEpochs records the revocation epoch each claim was handed, so a test can
// assert the pass pins the epoch its OWN snapshot carried — the value the
// repository compares a revocation against — rather than a constant or a fresher
// re-read that would agree with whatever the revocation just wrote.
//
// marked models the webhook_last_delivered_at COLUMN (migration 039) rather than
// just recording calls, so a test can read the row mid-pass and see NULL where
// the real column would be NULL. deliveryMarks records every call including the
// ones the modelled compare-and-set refuses, which is how a test tells "not
// called" apart from "called and correctly discarded". epochs, when set, is the
// stored revocation epoch per owner: a mark whose configVersion no longer
// matches it is discarded exactly as the repository would discard it. markErr
// makes the mark write fail after the delivery already succeeded.
type stubNotifyRepo struct {
	records         []models.WebhookNotifyRecord
	listErr         error
	claimErr        error
	claimLost       bool
	releaseErr      error
	markErr         error
	epochs          map[uint]int
	mu              sync.Mutex
	watermarks      []watermarkWrite
	releases        []watermarkWrite
	claimExpected   []*time.Time
	claimEpochs     []int
	releaseRestored []*time.Time
	deliveryMarks   []deliveryMark
	marked          map[uint]time.Time
}

// deliveryMark records one MarkWebhookDelivered call, refused or not.
type deliveryMark struct {
	userID        uint
	at            time.Time
	configVersion int
}

func (stub *stubNotifyRepo) ListAllForNotify(context.Context) ([]models.WebhookNotifyRecord, error) {
	if stub.listErr != nil {
		return nil, stub.listErr
	}
	return stub.records, nil
}

func (stub *stubNotifyRepo) ClaimWebhookWatermark(_ context.Context, userID uint, reminderType string, anchor time.Time, previous *time.Time, configVersion int) (bool, error) {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	stub.claimExpected = append(stub.claimExpected, previous)
	stub.claimEpochs = append(stub.claimEpochs, configVersion)
	if stub.claimErr != nil {
		return false, stub.claimErr
	}
	if stub.claimLost {
		return false, nil
	}
	stub.watermarks = append(stub.watermarks, watermarkWrite{userID: userID, reminderType: reminderType, anchor: anchor})
	return true, nil
}

func (stub *stubNotifyRepo) ReleaseWebhookWatermark(_ context.Context, userID uint, reminderType string, anchor time.Time, previous *time.Time) error {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	stub.releaseRestored = append(stub.releaseRestored, previous)
	stub.releases = append(stub.releases, watermarkWrite{userID: userID, reminderType: reminderType, anchor: anchor})
	for i := len(stub.watermarks) - 1; i >= 0; i-- {
		claim := stub.watermarks[i]
		if claim.userID == userID && claim.reminderType == reminderType && claim.anchor.Equal(anchor) {
			stub.watermarks = append(stub.watermarks[:i], stub.watermarks[i+1:]...)
			break
		}
	}
	return stub.releaseErr
}

func (stub *stubNotifyRepo) MarkWebhookDelivered(_ context.Context, userID uint, deliveredAt time.Time, configVersion int) error {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	stub.deliveryMarks = append(stub.deliveryMarks, deliveryMark{userID: userID, at: deliveredAt, configVersion: configVersion})
	if stub.markErr != nil {
		return stub.markErr
	}
	// The modelled column carries the repository's own compare-and-set: the
	// pinned epoch must still be the stored one, and the stamp must move forward.
	if stub.epochs != nil {
		if stored, known := stub.epochs[userID]; known && stored != configVersion {
			return nil
		}
	}
	if stub.marked == nil {
		stub.marked = map[uint]time.Time{}
	}
	if existing, ok := stub.marked[userID]; ok && !deliveredAt.After(existing) {
		return nil
	}
	stub.marked[userID] = deliveredAt
	return nil
}

// markedAt reports the modelled webhook_last_delivered_at of one owner; the
// second return is false while the column would still be NULL.
func (stub *stubNotifyRepo) markedAt(userID uint) (time.Time, bool) {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	at, ok := stub.marked[userID]
	return at, ok
}

func (stub *stubNotifyRepo) marks() []deliveryMark {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	out := make([]deliveryMark, len(stub.deliveryMarks))
	copy(out, stub.deliveryMarks)
	return out
}

func (stub *stubNotifyRepo) writes() []watermarkWrite {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	out := make([]watermarkWrite, len(stub.watermarks))
	copy(out, stub.watermarks)
	return out
}

func (stub *stubNotifyRepo) released() []watermarkWrite {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	out := make([]watermarkWrite, len(stub.releases))
	copy(out, stub.releases)
	return out
}

// stubLogReader serves per-user logs from a map, or errors when err is set.
type stubLogReader struct {
	byUser map[uint][]models.DailyLog
	err    error
}

func (stub stubLogReader) ListByUser(_ context.Context, userID uint) ([]models.DailyLog, error) {
	if stub.err != nil {
		return nil, stub.err
	}
	return stub.byUser[userID], nil
}

// --- helpers ----------------------------------------------------------------

// periodStartLog builds a single cycle-start period day for an owner, which the
// prediction path needs to project the next period.
func periodStartLog(userID uint, day time.Time) models.DailyLog {
	return models.DailyLog{
		UserID:     userID,
		Date:       day,
		IsPeriod:   true,
		CycleStart: true,
	}
}

// completedCycleStartLogs returns the owner's current cycle start plus the
// previous start exactly one 28-day cycle earlier. The ovulation reminder is
// withheld until one cycle has been observed (FertilityProjectionSuppressed),
// and a previous start one full cycle back observes the same 28 days the record
// carries, so every projected date stays where the case pins it.
func completedCycleStartLogs(userID uint, day time.Time) []models.DailyLog {
	return []models.DailyLog{
		periodStartLog(userID, day.AddDate(0, 0, -28)),
		periodStartLog(userID, day),
	}
}

// dueRecord returns a notify record for a regular 28-day owner whose last period
// started lastPeriodDaysAgo before now, with webhook delivery on and the given
// ciphertext-of-record URL token. With a 28-day cycle and lastPeriodDaysAgo=26,
// the next period is ~2 days out — inside a lead window of 3.
func dueRecord(id uint, urlToken string, now time.Time, lastPeriodDaysAgo int) models.WebhookNotifyRecord {
	last := now.AddDate(0, 0, -lastPeriodDaysAgo)
	last = time.Date(last.Year(), last.Month(), last.Day(), 0, 0, 0, 0, time.UTC)
	return models.WebhookNotifyRecord{
		ID:                     id,
		CycleLength:            28,
		PeriodLength:           5,
		LutealPhase:            14,
		LastPeriodStart:        &last,
		WebhookEnabled:         true,
		WebhookURL:             urlToken,
		WebhookNotifyPeriod:    true,
		WebhookNotifyOvulation: false, // keep to a single, deterministic period reminder
		ReminderLeadDays:       3,
	}
}

func newTestNotifyService(repo *stubNotifyRepo, logs stubLogReader, decryptor stubDecryptor, deliverer WebhookDeliverer) *WebhookNotifyService {
	return NewWebhookNotifyService(repo, logs, decryptor, deliverer, stubDisclaimer{text: "Predictions are estimates, not medical advice or a method of contraception."})
}

// --- tests ------------------------------------------------------------------

// TestNotifyCrossOwnerIsolation is THE headline security test: in a two-owner
// batch, owner A's reminder body is POSTed ONLY to A's URL and B's only to B's;
// neither owner's payload ever reaches the other's URL.
func TestNotifyCrossOwnerIsolation(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)

	recordA := dueRecord(1, "https://ntfy.a.example/topicA", now, 26)
	recordB := dueRecord(2, "https://gotify.b.example/topicB", now, 26)

	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{recordA, recordB}}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{
		1: {periodStartLog(1, *recordA.LastPeriodStart)},
		2: {periodStartLog(2, *recordB.LastPeriodStart)},
	}}
	deliverer := &stubDeliverer{}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if report.Sent != 2 {
		t.Fatalf("expected 2 reminders sent (one per owner), got %d (due=%d failed=%d)", report.Sent, report.Due, report.Failed)
	}

	byURL := map[string][]capturedDelivery{}
	for _, delivery := range deliverer.deliveries() {
		byURL[delivery.url] = append(byURL[delivery.url], delivery)
	}

	// Each owner's URL received exactly one delivery, and no owner's URL received
	// the other's. We tag isolation by the event date embedded in the payload —
	// both owners share a date here, so instead assert the URL→count mapping and
	// that A's URL never appears alongside B's topic and vice versa.
	if len(byURL["https://ntfy.a.example/topicA"]) != 1 {
		t.Fatalf("owner A URL should receive exactly one delivery, got %d", len(byURL["https://ntfy.a.example/topicA"]))
	}
	if len(byURL["https://gotify.b.example/topicB"]) != 1 {
		t.Fatalf("owner B URL should receive exactly one delivery, got %d", len(byURL["https://gotify.b.example/topicB"]))
	}
	// No delivery went to any URL other than the two owner URLs.
	for target := range byURL {
		if target != "https://ntfy.a.example/topicA" && target != "https://gotify.b.example/topicB" {
			t.Fatalf("delivery went to an unexpected URL: %q", target)
		}
	}
}

// TestNotifyCrossOwnerHealthDataStaysScoped strengthens isolation: owner A and B
// have DIFFERENT predicted dates, and we assert A's date only ever appears in a
// request to A's URL (never in a request to B's URL).
func TestNotifyCrossOwnerHealthDataStaysScoped(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)

	// A: last period 26 days ago → next period ~2 days out (2026-03-14-ish).
	recordA := dueRecord(1, "https://a.example/hook", now, 26)
	// B: last period 27 days ago → next period ~1 day out (a different date).
	recordB := dueRecord(2, "https://b.example/hook", now, 27)

	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{recordA, recordB}}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{
		1: {periodStartLog(1, *recordA.LastPeriodStart)},
		2: {periodStartLog(2, *recordB.LastPeriodStart)},
	}}
	deliverer := &stubDeliverer{}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	if _, err := service.RunOnce(context.Background(), now, time.UTC, false); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	var dateA, dateB string
	for _, delivery := range deliverer.deliveries() {
		switch delivery.url {
		case "https://a.example/hook":
			dateA = delivery.payload.EventDate
		case "https://b.example/hook":
			dateB = delivery.payload.EventDate
		default:
			t.Fatalf("unexpected delivery URL %q", delivery.url)
		}
	}
	if dateA == "" || dateB == "" {
		t.Fatalf("both owners should have been delivered (A=%q B=%q)", dateA, dateB)
	}
	if dateA == dateB {
		t.Fatalf("test setup expected distinct predicted dates, both were %q", dateA)
	}
	// A's date must never have appeared in B's request and vice versa.
	for _, delivery := range deliverer.deliveries() {
		if delivery.url == "https://b.example/hook" && delivery.payload.EventDate == dateA {
			t.Fatal("cross-owner leak: owner A's predicted date reached owner B's URL")
		}
		if delivery.url == "https://a.example/hook" && delivery.payload.EventDate == dateB {
			t.Fatal("cross-owner leak: owner B's predicted date reached owner A's URL")
		}
	}
}

// TestNotifyDisclaimerPresentInEveryPayload proves the mandatory medical-safety
// disclaimer rides in every delivered payload. It is the invariant's only
// carrier — buildPayload sets Disclaimer unconditionally, and there is no
// per-reminder flag a producer could forget — so it drives BOTH reminder kinds:
// one owner whose next period is inside the lead window and one whose ovulation
// is, with the kinds asserted present so the sweep cannot go quiet by delivering
// only one of them.
func TestNotifyDisclaimerPresentInEveryPayload(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	periodOwner := dueRecord(1, "https://a.example/hook", now, 26)
	periodOwner.WebhookNotifyOvulation = true
	ovulationOwner := dueRecord(2, "https://b.example/hook", now, 12)
	ovulationOwner.WebhookNotifyOvulation = true

	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{periodOwner, ovulationOwner}}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{
		1: {periodStartLog(1, *periodOwner.LastPeriodStart)},
		// The ovulation reminder is withheld until one cycle has been observed
		// (FertilityProjectionSuppressed), so this owner carries a completed one.
		2: completedCycleStartLogs(2, *ovulationOwner.LastPeriodStart),
	}}
	deliverer := &stubDeliverer{}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	if _, err := service.RunOnce(context.Background(), now, time.UTC, false); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	deliveries := deliverer.deliveries()
	seenKinds := map[string]bool{}
	for _, delivery := range deliveries {
		seenKinds[delivery.payload.Type] = true
		if !strings.Contains(delivery.payload.Disclaimer, "not medical advice or a method of contraception") {
			t.Fatalf("payload of type %q missing disclaimer: %q", delivery.payload.Type, delivery.payload.Disclaimer)
		}
	}
	for _, kind := range []string{DueReminderTypePeriod, DueReminderTypeOvulation} {
		if !seenKinds[kind] {
			t.Fatalf("anchor: expected a %q delivery, got kinds %v", kind, seenKinds)
		}
	}
}

// notifyDay builds a UTC calendar day for the resume timeline below.
func notifyDay(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// TestNotifyDecryptFailureSkipsOwner proves a decrypt failure (e.g. after a
// SECRET_KEY rotation) fails safe: that owner is skipped, others still deliver,
// and the pass does not error.
func TestNotifyDecryptFailureSkipsOwner(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	badOwner := dueRecord(1, "ciphertext-1", now, 26)
	goodOwner := dueRecord(2, "https://good.example/hook", now, 26)
	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{badOwner, goodOwner}}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{
		1: {periodStartLog(1, *badOwner.LastPeriodStart)},
		2: {periodStartLog(2, *goodOwner.LastPeriodStart)},
	}}
	deliverer := &stubDeliverer{}
	decryptor := stubDecryptor{failFor: map[uint]bool{1: true}}
	service := newTestNotifyService(repo, logs, decryptor, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce should not error on a per-owner decrypt failure: %v", err)
	}
	if report.OwnersScanned != 2 {
		t.Fatalf("expected 2 owners scanned, got %d", report.OwnersScanned)
	}
	if report.Sent != 1 {
		t.Fatalf("expected the good owner to still receive its reminder, sent=%d", report.Sent)
	}
	for _, delivery := range deliverer.deliveries() {
		if strings.HasPrefix(delivery.url, "ciphertext") {
			t.Fatalf("delivered to a still-encrypted URL: %q", delivery.url)
		}
	}
}

// TestNotifyListErrorIsPassLevelFailure proves a failure to list owners is a
// pass-level error (the CLI exits non-zero), unlike a per-owner failure.
func TestNotifyListErrorIsPassLevelFailure(t *testing.T) {
	repo := &stubNotifyRepo{listErr: errors.New("db down")}
	service := newTestNotifyService(repo, stubLogReader{}, stubDecryptor{}, &stubDeliverer{})
	_, err := service.RunOnce(context.Background(), time.Now(), time.UTC, false)
	if err == nil {
		t.Fatal("expected a pass-level error when listing owners fails")
	}
}

// TestNotifySkipsDisabledOwner proves an owner with webhook delivery off is never
// contacted.
func TestNotifySkipsDisabledOwner(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	record := dueRecord(1, "https://a.example/hook", now, 26)
	record.WebhookEnabled = false
	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{1: {periodStartLog(1, *record.LastPeriodStart)}}}
	deliverer := &stubDeliverer{}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if len(deliverer.deliveries()) != 0 || report.Sent != 0 {
		t.Fatalf("disabled owner must not be contacted, deliveries=%d sent=%d", len(deliverer.deliveries()), report.Sent)
	}
}

// TestNotifySkipsOwnerWithEmptyDecryptedURL proves an enabled owner whose stored
// URL decrypts to empty (webhook armed but no endpoint) is skipped with no
// delivery — the "nothing deliverable" branch.
func TestNotifySkipsOwnerWithEmptyDecryptedURL(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	record := dueRecord(1, "", now, 26) // empty ciphertext token -> decryptor echoes ""
	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{1: {periodStartLog(1, *record.LastPeriodStart)}}}
	deliverer := &stubDeliverer{}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if report.OwnersScanned != 1 {
		t.Fatalf("expected 1 owner scanned, got %d", report.OwnersScanned)
	}
	if len(deliverer.deliveries()) != 0 || report.Sent != 0 || report.Due != 0 {
		t.Fatalf("owner with empty endpoint must not be contacted, deliveries=%d sent=%d due=%d", len(deliverer.deliveries()), report.Sent, report.Due)
	}
}

// TestNotifySkipsOwnerWhenLogReadFails proves a per-owner log-read failure is
// contained: that owner is skipped and the pass does not error.
func TestNotifySkipsOwnerWhenLogReadFails(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	record := dueRecord(1, "https://a.example/hook", now, 26)
	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}}
	logs := stubLogReader{err: errors.New("logs table gone")}
	deliverer := &stubDeliverer{}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("a per-owner log-read failure must not fail the pass: %v", err)
	}
	if report.OwnersScanned != 1 {
		t.Fatalf("expected 1 owner scanned, got %d", report.OwnersScanned)
	}
	if len(deliverer.deliveries()) != 0 || report.Sent != 0 {
		t.Fatalf("owner with unreadable logs must be skipped, deliveries=%d sent=%d", len(deliverer.deliveries()), report.Sent)
	}
}

// ovulationDueRecord returns a record whose predicted ovulation is inside the
// lead window: with a 28-day cycle and a 14-day luteal phase, ovulation is ~day
// 14 of the cycle, so a last period ~12 days ago puts it ~2 days out. Both kinds
// are on so the ovulation branch (and its copy) is exercised.
func ovulationDueRecord(id uint, urlToken string, now time.Time) models.WebhookNotifyRecord {
	last := now.AddDate(0, 0, -12)
	last = time.Date(last.Year(), last.Month(), last.Day(), 0, 0, 0, 0, time.UTC)
	return models.WebhookNotifyRecord{
		ID:                     id,
		CycleLength:            28,
		PeriodLength:           5,
		LutealPhase:            14,
		LastPeriodStart:        &last,
		WebhookEnabled:         true,
		WebhookURL:             urlToken,
		WebhookNotifyPeriod:    true,
		WebhookNotifyOvulation: true,
		ReminderLeadDays:       3,
	}
}

// TestNotifyDeliversOvulationReminderCopy proves the ovulation reminder path:
// an ovulation-due owner gets a payload whose title/message use the ovulation
// copy (not the period copy), covering the ovulation branch of reminderCopy.
func TestNotifyDeliversOvulationReminderCopy(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	record := ovulationDueRecord(1, "https://a.example/hook", now)
	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{1: completedCycleStartLogs(1, *record.LastPeriodStart)}}
	deliverer := &stubDeliverer{}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	var ovulation *capturedDelivery
	for i := range deliverer.deliveries() {
		d := deliverer.deliveries()[i]
		if d.payload.Type == DueReminderTypeOvulation {
			ovulation = &d
			break
		}
	}
	if ovulation == nil {
		t.Fatalf("expected an ovulation reminder to be delivered (sent=%d, due=%d)", report.Sent, report.Due)
	}
	if !strings.Contains(ovulation.payload.Title, "Ovulation") {
		t.Fatalf("ovulation payload should use the ovulation title, got %q", ovulation.payload.Title)
	}
	if !strings.Contains(ovulation.payload.Message, "ovulation") {
		t.Fatalf("ovulation payload should use the ovulation message, got %q", ovulation.payload.Message)
	}
}
