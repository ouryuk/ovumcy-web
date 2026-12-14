package db

import (
	"context"
	"fmt"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
	"gorm.io/gorm"
)

// UpdateReminderLeadDays persists the owner's shared reminder lead window
// (users.reminder_lead_days, issue #123) scoped strictly to userID. The caller
// (SettingsService) is responsible for passing an already-clamped value
// (services.NormalizeReminderLeadDays); this method writes that column and the
// revocation epoch below, and no other setting. Like the webhook-settings save
// path it deliberately does NOT bump auth_session_version — a reminder
// preference is not a change to the account's security posture, so no active
// session should be revoked.
//
// It DOES advance webhook_config_version, for the same reason SaveWebhookSettings
// does. reminder_lead_days is SHARED: it is a dashboard-banner preference AND one
// of the columns ListAllForNotify projects, and decideDueReminders decides from
// it — narrowing the window from seven days to zero is the owner saying "not this
// early", and a pass holding the seven-day snapshot would otherwise still deliver
// against it. That is a smaller blast radius than a revoked endpoint and the same
// class, so this write joins the epoch rather than being excused from it: a rule
// applied at two of its three write sites is what leaves the third reachable.
//
// The cost of joining it is SaveWebhookSettings' cost, and this is the path that
// can set the lead window to zero, where that cost is worst: read it there before
// changing anything here. Regression:
// TestUpdateReminderLeadDaysAdvancesTheRevocationEpoch.
func (repo *UserRepository) UpdateReminderLeadDays(ctx context.Context, userID uint, leadDays int) error {
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{
		"reminder_lead_days":     leadDays,
		"webhook_config_version": gorm.Expr("webhook_config_version + 1"),
	}).Error
}

// SaveWebhookSettings persists an owner's webhook notification settings
// (issue #124), scoped strictly to userID. The webhook_url value MUST already
// be ciphertext — the caller (WebhookSettingsService) encrypts the plaintext
// endpoint before this method runs, so persistence never writes a plaintext
// URL. It touches only the notification-settings columns, deliberately NOT
// bumping auth_session_version: a notification-preference change is not a change
// to the account's security posture, so no active session should be revoked.
// It does not clear the *_last_sent_cycle_start watermarks — those are owned by
// the future notify pass, not by a settings edit.
//
// It DOES advance webhook_config_version, the revocation epoch, in the same
// statement. This is the one thing a settings save owes the notify pass, and it
// is owed precisely BECAUSE the watermarks are left alone: a save is also how an
// owner disables delivery, replaces the endpoint or removes it, and a pass that
// snapshotted the previous configuration would otherwise still satisfy the
// watermark compare-and-set and POST to the endpoint the owner was just told was
// gone. Riding the same UPDATE is what makes "the save landed" and "no older
// snapshot can still send" one event rather than two. Advancing (not stamping a
// value the caller chose) keeps it monotonic per row, so no epoch is ever handed
// back to a snapshot that already held it. Regression:
// TestSaveWebhookSettingsAdvancesTheRevocationEpoch,
// TestClaimWebhookWatermarkIsLostAfterTheOwnerDisabledDelivery.
//
// The advance is UNCONDITIONAL, including for a save that changes nothing — the
// settings form re-submitted untouched. The alternative is worse: comparing
// against the stored row to decide whether this save "counts" would put a
// revocation behind a value judgement made from a row read a moment earlier, and
// an egress gate errs toward refusing. (SettingsService.SaveReminderLeadDays
// skips its own no-op UPDATE before reaching persistence, so that saving is
// already taken where it can be taken safely.)
//
// The cost, stated at its worst rather than its typical: an in-flight pass loses
// its claim, and the reminder waits for a pass whose due-set still covers the
// anchor. At the default lead window that is the next day. At a lead window of
// ZERO — reachable, MinReminderLeadDays is 0 — the due test is
// "daysUntil >= 0 && daysUntil <= leadDays" (reminderWithinWindow), so the
// anchor is due on exactly one calendar day and there is no later pass to
// retry it: a save landing inside that one pass drops that cycle's reminder.
// Losing a reminder the owner was mid-way through reconfiguring is the
// fail-closed direction, but it is a dropped reminder and not a delay.
//
// It also decides the fate of webhook_last_delivered_at, in this same statement
// and never in a follow-up: a mark saying "a delivery to your endpoint was
// accepted" must not survive the endpoint it was about by even one read. The
// judgement is the caller's (settings.ClearLastDeliveredAt) because it needs the
// plaintext — persistence sees ciphertext, and a re-encryption of the same URL
// differs from it byte for byte. A save that leaves the destination alone leaves
// the mark alone, which is what a toggle-only save is. Regression:
// TestEveryWebhookURLWriterDecidesTheDeliveryMark.
func (repo *UserRepository) SaveWebhookSettings(ctx context.Context, userID uint, settings models.WebhookSettingsColumns) error {
	updates := map[string]any{
		"webhook_enabled":          settings.Enabled,
		"webhook_notify_period":    settings.NotifyPeriod,
		"webhook_notify_ovulation": settings.NotifyOvulation,
		"reminder_lead_days":       settings.ReminderLeadDays,
		"webhook_config_version":   gorm.Expr("webhook_config_version + 1"),
	}
	// A save that keeps the endpoint writes no endpoint. This is the one shape in
	// which this statement is not a webhook_url writer, so it is also the one
	// shape in which the delivery-mark judgement below has nothing to decide:
	// the mark still describes the column the row still holds.
	//
	// It also cannot arm. An endpoint kept because this instance could not read
	// it is one delivery must not run against, and forcing the flag here makes
	// that structural rather than a rule some caller has to remember: the service
	// refuses the combination too, and this is what holds if a second caller ever
	// arrives without it. The epoch still advances either way -- the per-kind
	// opt-ins and the enable flag ARE delivery configuration, so a pass holding
	// the previous snapshot has to lose its claim whether or not the endpoint
	// column moved.
	if settings.KeepEncryptedURL {
		updates["webhook_enabled"] = false
	} else {
		updates["webhook_url"] = settings.EncryptedURL
		if settings.ClearLastDeliveredAt {
			updates["webhook_last_delivered_at"] = nil
		}
	}
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Updates(updates).Error
}

// RemoveWebhookDestination withdraws this owner's delivery endpoint and nothing
// else, scoped strictly to userID. It exists because SaveWebhookSettings cannot
// express "remove the destination" without also writing reminder_lead_days,
// webhook_notify_period and webhook_notify_ovulation: a thin handler calling it
// with a zero-valued update would silently narrow the shared lead window to
// zero, which makes a cycle anchor due on exactly one calendar day with no later
// pass to retry it.
//
// It writes webhook_url and therefore decides the fate of webhook_last_delivered_at
// in the same statement: the mark says a delivery to THAT endpoint was accepted,
// so it cannot outlive it by a single read. It never decrypts the ciphertext it
// clears -- an endpoint the instance can no longer open is still an endpoint the
// owner may withdraw, and requiring a successful decrypt here would make the
// unreadable state unrevokable.
//
// It DOES advance webhook_config_version, the revocation epoch, for the reason
// migration 038 states: this is a write to the DELIVERY CONFIGURATION -- whether
// and where delivery happens -- so a pass already holding the previous snapshot
// loses its claim rather than posting to an endpoint the owner just withdrew.
// The per-kind opt-ins and the lead window are deliberately left where the owner
// set them: withdrawing an address is not a request to forget which reminders
// they wanted. Regression: TestRemoveWebhookDestinationLeavesTheKindsAndLeadWindowAlone,
// TestRemoveWebhookDestinationAdvancesTheRevocationEpoch.
func (repo *UserRepository) RemoveWebhookDestination(ctx context.Context, userID uint) error {
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{
		"webhook_enabled":           false,
		"webhook_url":               "",
		"webhook_last_delivered_at": nil,
		"webhook_config_version":    gorm.Expr("webhook_config_version + 1"),
	}).Error
}

// MarkWebhookDelivered records that a delivery to this owner's endpoint was
// ACCEPTED — a 2xx already returned — scoped strictly to userID. It is the only
// writer of webhook_last_delivered_at that sets a value, and the notify pass
// calls it in exactly one place: after Deliver returns nil, never at the claim.
//
// It is a second write, and the claim is emphatically not a substitute for it.
// The claim happens BEFORE the POST, stores a cycle anchor rather than a clock
// reading, and stands for a send that was never accepted until the failure path
// releases it. Reading a watermark as a delivery time is the exact misreading
// this column was added to make impossible.
//
// configVersion is the revocation epoch the delivering pass's snapshot carried —
// the same value it handed ClaimWebhookWatermark — and pinning it here means a
// configuration revoked while the request was on the wire is not credited with a
// delivery. The pass cannot recall that request, but it can decline to record it
// against a configuration the owner has withdrawn.
//
// It does NOT advance that epoch, and that is deliberate rather than an
// oversight of migration 038's "a later writer owes the same advance": the
// obligation is on writers of the DELIVERY CONFIGURATION — whether, where and
// how early delivery happens — and this write changes none of those. Advancing
// here would also break the pass making the call, because the epoch is pinned
// once per owner outside the reminder loop: a bump after a period delivery would
// lose the ovulation claim of that same pass. Regression:
// TestMarkWebhookDeliveredLeavesTheRevocationEpochAlone.
//
// The stamp is monotonic — the predicate refuses a value not later than the one
// stored — so a late-returning delivery cannot walk the mark backwards over a
// newer one. A refused write affects zero rows and is not an error: the mark is
// already at least as current as this call would make it, or the configuration
// moved on. It writes ONE column: not the epoch it pins, not a watermark, not
// auth_session_version.
func (repo *UserRepository) MarkWebhookDelivered(ctx context.Context, userID uint, deliveredAt time.Time, configVersion int) error {
	stamp := deliveredAt.UTC()
	return repo.database.WithContext(ctx).Model(&models.User{}).
		Where("id = ? AND webhook_config_version = ?", userID, configVersion).
		Where("webhook_last_delivered_at IS NULL OR webhook_last_delivered_at < ?", stamp).
		Update("webhook_last_delivered_at", stamp).Error
}

// ListAllForNotify returns the per-owner projection a future request-free batch
// pass needs to decide and send webhook reminders (issue #124). It selects a
// deliberately narrow column whitelist — cycle-prediction inputs, the webhook
// settings, the per-kind watermarks, the encrypted URL, the timezone, and the
// chosen interface language — and nothing else, so the batch query never
// over-reads sensitive per-account data. The last two are what a request-free
// pass has instead of a browser: they decide which calendar day the owner is on
// and which language the payload is written in.
// This is a dedicated method, NOT an overload of LoadSettingsByID (which stays
// the single settings whitelist). webhook_url is returned as CIPHERTEXT;
// decrypt via WebhookSettingsService.DecryptWebhookURL.
//
// webhook_config_version rides the projection because the snapshot is the whole
// problem: everything below is read once, at the start of the pass, and acted on
// minutes later. The epoch is what lets ClaimWebhookWatermark tell an act-on-it
// pass whose configuration is still current from one whose owner has since
// revoked delivery, so it is not an extra column so much as the timestamp of the
// rest of them.
func (repo *UserRepository) ListAllForNotify(ctx context.Context) ([]models.WebhookNotifyRecord, error) {
	records := make([]models.WebhookNotifyRecord, 0)
	if err := repo.database.WithContext(ctx).
		Model(&models.User{}).
		Select(
			"id",
			"cycle_length",
			"period_length",
			"luteal_phase",
			"irregular_cycle",
			"unpredictable_cycle",
			"last_period_start",
			"timezone",
			"interface_language",
			"webhook_enabled",
			"webhook_url",
			"webhook_notify_period",
			"webhook_notify_ovulation",
			"reminder_lead_days",
			"webhook_config_version",
			"webhook_period_last_sent_cycle_start",
			"webhook_ovulation_last_sent_cycle_start",
		).
		Order("id ASC").
		Find(&records).Error; err != nil {
		return nil, err
	}
	return records, nil
}

// ListOwnerLutealPhaseRows returns the per-owner projection the one-shot boot
// recompute of the derived luteal-phase cache walks
// (services.LutealPhaseRecomputer): the id it may update, the stored timezone it
// resolves the owner's calendar day at without a browser request, and the stored
// estimate it compares the recomputed value against. Three columns and nothing
// else — the pass reads day logs through DailyLogRepository, so it never needs a
// sensitive users column.
//
// Scoped to owner rows: luteal_phase is meaningless for any other role, and the
// column CHECK still admits 'partner' even though both account-creating methods
// refuse it. Narrowing the population to one value is safe here for a reason
// worth stating, since a filter that silently drops a row leaves that account on
// its stale estimate forever: the column is NOT NULL and its CHECK admits only
// 'owner' and 'partner', so 'owner' is the whole of the population this pass is
// meant to walk. There is no NULL row, no empty-string row and no third spelling
// for the predicate to exclude by accident.
//
// Ordered by id for a stable listing the projection test can assert against.
// The pass itself does not depend on the order: it derives and writes each row
// independently, with no batching and no resume point, so a retry re-derives
// every row whatever sequence it sees.
func (repo *UserRepository) ListOwnerLutealPhaseRows(ctx context.Context) ([]models.LutealPhaseRecomputeRow, error) {
	rows := make([]models.LutealPhaseRecomputeRow, 0)
	if err := repo.database.WithContext(ctx).
		Model(&models.User{}).
		Select("id", "timezone", "luteal_phase").
		Where("role = ?", models.RoleOwner).
		Order("id ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// webhookKindColumns names the two per-kind columns a claim needs: the
// watermark it compares and sets, and the per-kind opt-in it pins so a kind the
// owner has switched off cannot be claimed.
type webhookKindColumns struct {
	watermark string
	optIn     string
}

// webhookWatermarkColumns maps a reminder kind to its columns. Only these two
// kinds have a watermark; any other value is rejected so a typo can never write
// an unexpected column. Both columns of a kind live in ONE entry rather than in
// two maps keyed alike: a kind present in one map and missing from the other
// would silently drop half of the predicate below, which is the failure this
// pairing cannot have.
var webhookWatermarkColumns = map[string]webhookKindColumns{
	models.WebhookReminderTypePeriod: {
		watermark: "webhook_period_last_sent_cycle_start",
		optIn:     "webhook_notify_period",
	},
	models.WebhookReminderTypeOvulation: {
		watermark: "webhook_ovulation_last_sent_cycle_start",
		optIn:     "webhook_notify_ovulation",
	},
}

// canonicalWatermarkAnchor reduces a cycle anchor to UTC midnight, the single
// stored form of every watermark value. It is done HERE rather than by the
// model's BeforeSave hook because these writes go through Update/Updates, which
// bypass the hook — a raw location-bearing time would otherwise be stored
// verbatim and compare unequal to a UTC-midnight anchor on the next pass,
// breaking idempotency and, with it, the claim predicate below.
func canonicalWatermarkAnchor(cycleAnchor time.Time) time.Time {
	year, month, day := cycleAnchor.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// ClaimWebhookWatermark takes an exclusive claim on one (owner, reminder kind,
// cycle anchor) send BEFORE it is delivered, scoped strictly to userID, and
// reports whether this caller won it. reminderType selects the column
// (period/ovulation); cycleAnchor is the cycle-start the reminder covers.
//
// The claim IS the watermark write — there is no second, separate advance after
// delivery. Writing it first is what makes the notify pass safe against overlap:
// the scheduler goroutine and an operator `ovumcy notify` process both compute
// their due-set from a record snapshot, so both can see the same uncovered
// anchor. An unconditional write let both deliver; a conditional one cannot.
//
// The UPDATE is a compare-and-set on the value the caller EXPECTS TO REPLACE —
// previous, the watermark this pass's own record snapshot carried — not on the
// value it is about to write:
//
//   - id = ? scopes the write to one owner, never another row.
//   - "column IS NULL" (previous nil) or "column = previous" is "the column has
//     not moved since I read it". Anything else means another writer got there
//     first, so this pass's due-set was computed against a watermark that no
//     longer exists and its conclusion cannot be trusted.
//
// Keying on the ANCHOR instead ("column <> anchor") is the tempting shorter form
// and it is wrong in one direction that matters: a pass holding a stale snapshot
// would win the claim over a NEWER watermark and move the column BACKWARDS. Its
// own delivery would announce a superseded cycle, and — because the column then
// no longer covers the newer anchor — the newer reminder would ship a second time
// on the next pass. The stale pass must lose. Regression:
// TestClaimWebhookWatermarkIsLostWhenTheColumnMovedSinceTheSnapshot.
//
// The next cycle stays claimable, which is the whole point of comparing against
// previous rather than against a fixed value: a pass that read watermark W and
// decided anchor X is due passes previous=W and wins, moving W to X.
//
// A nil or zero previous expects SQL NULL. A stored zero timestamp is a value
// nothing in this code path writes; were one to exist, every claim against it
// would be lost and the reminder suppressed — the fail-closed direction for an
// egress path, and never a duplicate send.
//
// Exactly one concurrent caller can see one row affected, because the conditional
// UPDATE is evaluated under the row lock: whichever statement runs second reads
// the column the first one already set. Zero rows is a normal outcome, not an
// error — the caller skips the send instead of duplicating it. Same shape as the
// TOTP replay guard's "totp_last_used_step < ?" below.
//
// The watermark alone is NOT the whole predicate, because it cannot see a
// revocation. configVersion is the webhook_config_version the same snapshot
// carried, and it is pinned too: every write to an owner's webhook configuration
// — a settings save, a disable, an endpoint replacement or removal, a change to
// the shared reminder lead window, a clear-data wipe — advances that column in
// the statement that performs it, so a claim presenting the previous epoch
// matches no row. That list is the complete set of writers, not an
// illustration: SaveWebhookSettings, UpdateReminderLeadDays and
// ClearAllDataAndResetSettings are the three, and a later writer owes the same
// advance whenever it CHANGES that configuration — never merely because it
// touched the users row. MarkWebhookDelivered is the counter-example and must
// stay one: it records a delivery that already happened, and advancing there
// would lose this same pass's next claim. It covers WHETHER, WHERE and HOW
// EARLY delivery happens and deliberately not what the reminder would say — a
// cycle-data edit or a timezone capture moves the prediction, which is the
// watermark compare-and-set's own subject, not this column's.
//
// Without the epoch the two revocation
// shapes both survive the watermark check: a settings save deliberately leaves
// the watermarks untouched, so the stale snapshot's compare-and-set still holds,
// and a clear-data wipe NULLs them, which re-opens the first-ever-claim branch
// outright. Either way the pass would POST health data to an endpoint the owner
// had already been told was revoked. The epoch is what makes the constitution's
// "containment survives state transitions" true across this one.
//
// webhook_enabled and the kind's own opt-in are pinned as well, and the honest
// reason is narrower than it first reads: today no reachable path needs them.
// The notify pass returns before the claim for an owner whose snapshot says
// delivery is off, and every write that turns delivery off also advances the
// epoch, so both shapes are already refused a step earlier. They are here as
// this layer's own floor, against the two things that would bypass that step —
// a future caller of this method that does not make the pass's early return,
// and a path that writes those columns without advancing the epoch. An egress
// claim already reading the row is cheap to make state its whole condition and
// expensive to retrofit once something depends on it not doing so. Regression:
// TestClaimWebhookWatermarkIsRefusedWhileDeliveryIsDisabled,
// TestClaimWebhookWatermarkIsRefusedForAKindTheOwnerOptedOutOf.
//
// What this does NOT cover, stated plainly because it cannot be fixed here: a
// request already in flight. The claim precedes the POST, so a revocation that
// lands after the claim won and before the response returns cannot recall a
// request already on the wire. The guarantee is that no NEW request begins under
// a configuration the owner has revoked. Stated for operators in
// docs/notifications.md.
//
// It touches only the one watermark column: NOT auth_session_version (taking a
// send claim is not a security-posture change), NOT the epoch it reads, and NOT
// any other setting.
func (repo *UserRepository) ClaimWebhookWatermark(ctx context.Context, userID uint, reminderType string, cycleAnchor time.Time, previous *time.Time, configVersion int) (bool, error) {
	columns, ok := webhookWatermarkColumns[reminderType]
	if !ok {
		return false, fmt.Errorf("unknown webhook reminder type %q", reminderType)
	}
	anchorUTC := canonicalWatermarkAnchor(cycleAnchor)

	// The opt-in and enabled flags are bound as parameters rather than written as
	// TRUE/1 literals: the two dialects spell a boolean differently, and the
	// driver already knows which.
	claim := repo.database.WithContext(ctx).Model(&models.User{}).
		Where("id = ? AND webhook_config_version = ? AND webhook_enabled = ? AND "+columns.optIn+" = ?",
			userID, configVersion, true, true)

	// Two spellings rather than one expression with a NULL-valued parameter: SQL
	// equality against NULL is never true in any dialect, so "column = ?" with a
	// NULL bind would silently match no row and lose every first-ever claim.
	if previous == nil || previous.IsZero() {
		claim = claim.Where(columns.watermark + " IS NULL")
	} else {
		claim = claim.Where(columns.watermark+" = ?", *previous)
	}

	result := claim.Update(columns.watermark, anchorUTC)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// ReleaseWebhookWatermark gives a claim back after the delivery it covered
// failed, restoring the watermark to the value the claiming pass found, scoped
// strictly to userID. It is what keeps a retryable failure retryable: without it
// a claim taken before a failed POST would read exactly like a successful send
// and permanently suppress the reminder.
//
// The restore is itself a compare-and-set — "column = anchor" — so it can only
// undo THIS pass's own claim. If the column has moved on (a later pass re-claimed
// the anchor, or the owner's row was written by another path), zero rows are
// affected and the newer value stands; rolling back blindly would resurrect a
// reminder somebody else has already sent.
//
// previous must be the SAME value the caller handed ClaimWebhookWatermark, and
// that is exactly what the claim replaced: the claim only succeeds when the
// column still holds previous, so "restore previous" cannot overwrite a value
// this pass never saw. It is written verbatim, not canonicalized — "unchanged"
// means the exact value that was there. A nil previous restores SQL NULL (never
// sent yet). A zero-row outcome is normal and not an error.
//
// It deliberately does NOT pin webhook_config_version the way the claim does,
// and the asymmetry is the point: the claim gates EGRESS, the release only puts
// a column back. A revocation that lands between claim and release must not
// leave the watermark standing on a send that never happened — that would
// suppress the reminder for good on a configuration the owner may re-arm. Where
// the revocation was a clear-data wipe the watermark is already NULL, so the
// "column = anchor" predicate matches nothing and the wipe stands untouched.
func (repo *UserRepository) ReleaseWebhookWatermark(ctx context.Context, userID uint, reminderType string, cycleAnchor time.Time, previous *time.Time) error {
	columns, ok := webhookWatermarkColumns[reminderType]
	if !ok {
		return fmt.Errorf("unknown webhook reminder type %q", reminderType)
	}
	anchorUTC := canonicalWatermarkAnchor(cycleAnchor)
	var restored any
	if previous != nil && !previous.IsZero() {
		restored = *previous
	}
	return repo.database.WithContext(ctx).Model(&models.User{}).
		Where("id = ? AND "+columns.watermark+" = ?", userID, anchorUTC).
		Updates(map[string]any{columns.watermark: restored}).Error
}
