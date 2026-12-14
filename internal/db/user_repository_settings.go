package db

import (
	"context"
	"errors"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
	"gorm.io/gorm"
)

func (repo *UserRepository) LoadSettingsByID(ctx context.Context, userID uint) (models.User, error) {
	var user models.User
	if err := repo.database.WithContext(ctx).
		Select(
			"cycle_length",
			"period_length",
			"luteal_phase",
			"auto_period_fill",
			"local_auth_enabled",
			"irregular_cycle",
			"track_bbt",
			"temperature_unit",
			"track_cervical_mucus",
			"hide_sex_chip",
			"hide_cycle_factors",
			"hide_notes_field",
			"show_historical_phases",
			"week_starts_on",
			"interface_language",
			"shown_period_tip",
			"age_group",
			"usage_goal",
			"unpredictable_cycle",
			"long_period_warning_cycle_start",
			"last_period_start",
			"reminder_lead_days",
			// Webhook notification settings (issue #124) load here so the
			// settings page can render the write-only URL field's status
			// (configured + host) and the enable/notify toggles. webhook_url is
			// CIPHERTEXT — the settings view decrypts only to extract the host.
			"webhook_enabled",
			"webhook_url",
			"webhook_notify_period",
			"webhook_notify_ovulation",
			// The two marks migration 039 added. They are here and the two
			// *_last_sent_cycle_start watermarks are deliberately NOT: a watermark
			// is a claim taken before a POST and would be read as a delivery time
			// by anything that rendered it, which is the misreading these two
			// columns exist to replace.
			"webhook_last_delivered_at",
			"calendar_feed_key_epoch",
			// The feed columns the egress ledger reads. The selector says a
			// token exists; calendar_feed_revealed_at marks the one-time reveal
			// as CONSUMED and is not a record that anyone fetched the feed --
			// polls are deliberately unaudited. No verifier lands here: the
			// plaintext is never stored and the hash and MAC are not renderable.
			"calendar_feed_selector",
			"calendar_feed_revealed_at",
		).
		First(&user, userID).Error; err != nil {
		return models.User{}, err
	}
	return user, nil
}

func (repo *UserRepository) SaveOnboardingStep1(ctx context.Context, userID uint, start time.Time) error {
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{
		"last_period_start": start,
	}).Error
}

// SaveOnboardingStep2 writes the columns the second onboarding step owns.
// age_group is not among them — onboarding no longer collects it, and the
// column is written by the settings cycle form only.
func (repo *UserRepository) SaveOnboardingStep2(ctx context.Context, userID uint, cycleLength int, periodLength int, autoPeriodFill bool, irregularCycle bool, usageGoal string) error {
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{
		"cycle_length":     cycleLength,
		"period_length":    periodLength,
		"luteal_phase":     14,
		"auto_period_fill": autoPeriodFill,
		"irregular_cycle":  irregularCycle,
		"usage_goal":       usageGoal,
	}).Error
}

func (repo *UserRepository) ClearAllDataAndResetSettings(ctx context.Context, userID uint) error {
	if err := repo.database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&models.DailyLog{}).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id = ? AND is_builtin = ?", userID, false).Delete(&models.SymptomType{}).Error; err != nil {
			return err
		}
		return tx.Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{
			"cycle_length":  models.DefaultCycleLength,
			"period_length": models.DefaultPeriodLength,
			"luteal_phase":  14,
			// auto_period_fill resets to models.DefaultAutoPeriodFill (off), not
			// to the value the account carried. Auto-fill MANUFACTURES period
			// days the owner never logged, so leaving it armed would answer an
			// erasure gesture by restarting the generator that produced part of
			// what was just erased — containment has to survive the transition,
			// and the wiped account is a fresh account for this setting.
			"auto_period_fill":                models.DefaultAutoPeriodFill,
			"irregular_cycle":                 false,
			"track_bbt":                       false,
			"temperature_unit":                "c",
			"track_cervical_mucus":            false,
			"hide_sex_chip":                   false,
			"hide_cycle_factors":              false,
			"hide_notes_field":                false,
			"show_historical_phases":          false,
			"week_starts_on":                  models.DefaultWeekStart,
			"shown_period_tip":                false,
			"age_group":                       models.AgeGroupUnknown,
			"usage_goal":                      models.UsageGoalHealth,
			"unpredictable_cycle":             false,
			"long_period_warning_cycle_start": nil,
			"last_period_start":               nil,
			// users.timezone is the owner's last observed IANA zone, written from
			// the request (api.UpdateTimezone) and read by the request-free
			// reminder pass. It is a coarse location signal inferred from the
			// owner's browser, so a clear-data wipe must not leave it standing
			// when every other preference resets. Empty string is the value a
			// fresh account carries: migration 026 adds the column with no
			// DEFAULT and models.User.Timezone is a plain string with no gorm
			// default, so the zero value is what both the schema and a new row
			// agree on. The next request re-detects the zone and persists it
			// again, so the reset costs nothing but the stale value.
			"timezone": "",
			// users.interface_language is deliberately ABSENT from this map. It
			// is not health data and not a location signal: it is the language
			// the owner reads the interface in, and resetting it would answer a
			// "wipe my records" gesture by switching the UI back to English
			// mid-session. It survives the wipe exactly as email, password hash
			// and display name do; account deletion removes the row anyway.
			// Regression: TestClearAllDataPreservesInterfaceLanguage.
			//
			// Webhook notification settings (issue #124) are owner data: a
			// clear-data wipe disarms delivery, clears the encrypted endpoint,
			// resets the shared lead window to its default, and clears the
			// per-kind watermarks so no stale reminder fires against the freshly
			// emptied account. The per-kind opt-ins return to their column
			// defaults (both true) to match a fresh account.
			//
			// webhook_config_version is the one webhook column that ADVANCES
			// instead of resetting, and it has to: NULLing the watermarks is
			// precisely what re-opens the claim predicate's first-ever-send
			// branch, so a notify pass that snapshotted this owner before the
			// wipe would find its claim satisfied again and POST to the endpoint
			// this statement just erased. Advancing the epoch in the same
			// UPDATE is what makes the erasure hold against a pass already in
			// flight; resetting it to zero would hand that snapshot its own
			// value back and reopen the window from the other side. Regression:
			// TestClaimWebhookWatermarkIsLostAfterClearData,
			// TestClearAllDataAdvancesTheWebhookRevocationEpoch.
			"webhook_enabled":                         false,
			"webhook_url":                             "",
			"webhook_notify_period":                   true,
			"webhook_notify_ovulation":                true,
			"webhook_period_last_sent_cycle_start":    nil,
			"webhook_ovulation_last_sent_cycle_start": nil,
			// The delivery mark (migration 039) goes with them, and
			// unconditionally: this statement erases the endpoint, so a mark
			// saying a delivery there was accepted would outlive the only thing
			// that gave it meaning. Unlike the reveal marks below, NULL here is
			// not an armed state — it is "no delivery recorded", which is exactly
			// true of an account whose endpoint this write just cleared.
			"webhook_last_delivered_at": nil,
			"reminder_lead_days":        models.DefaultReminderLeadDays,
			"webhook_config_version":    gorm.Expr("webhook_config_version + 1"),
			// Calendar (.ics) feed token: a clear-data wipe revokes the feed by
			// NULLing all three columns (selector plus both verifier columns —
			// the MAC arrived with migration 032, after this comment was
			// written), so any previously-issued feed URL 404s against
			// the freshly emptied account (its selector no longer resolves). This
			// is the data-reset arm of the approved force-rotate-on-recovery rule;
			// the password-reset / operator-reset / recovery-regen force-rotate
			// hooks are a later slice.
			"calendar_feed_selector":      nil,
			"calendar_feed_verifier_hash": nil,
			"calendar_feed_verifier_mac":  nil,
			// The two shown-once reveal marks (migration 036) are deliberately
			// ABSENT from this map. They are not preferences and hold no health
			// data — each records that a secret was already displayed — and NULL
			// is the ARMED value, so resetting them here would answer a wipe by
			// re-arming a reveal for a sealed cookie the client may still hold.
			// Only a mint clears a mark, and the mints this wipe leaves possible
			// (generate a feed, regenerate the code) each clear their own in the
			// same write. Account deletion removes the row and the marks with it.
			// Bump auth_session_version inside the same transaction so a
			// successful clear-data wipe also revokes every auth cookie that
			// existed before the wipe. Without this bump a stolen session that
			// was used to trigger the wipe would retain authenticated access
			// to the freshly-empty account, and a legitimate "panic clear"
			// gesture would not actually sign other devices out.
			"auth_session_version": gorm.Expr("auth_session_version + 1"),
		}).Error
	}); err != nil {
		return err
	}
	// The wipe committed above, and it took the owner's feed with it: recording
	// that outside the database is best-effort for the reason the helper gives.
	repo.advanceCalendarFeedFenceBestEffort(ctx)
	return nil
}

func (repo *UserRepository) DeleteAccountAndRelatedData(ctx context.Context, userID uint) error {
	err := repo.database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&models.DailyLog{}).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id = ?", userID).Delete(&models.SymptomType{}).Error; err != nil {
			return err
		}
		// register_pickup_tokens carries no foreign key, and oidc_identities
		// relies on ON DELETE CASCADE. Delete both explicitly so account
		// erasure stays complete (no orphaned auth-linkage rows) and does not
		// depend on foreign_keys being enforced — GDPR erasure must hold even
		// if the FK pragma is ever disabled.
		if err := tx.Where("user_id = ?", userID).Delete(&models.RegisterPickupToken{}).Error; err != nil {
			return err
		}
		if err := tx.Where("user_id = ?", userID).Delete(&models.OIDCIdentity{}).Error; err != nil {
			return err
		}
		// oidc_logout_states rows carry the owner's user_id (migration 031), so
		// erase them explicitly here alongside the other user-scoped tables. The
		// rows written before 031 had a NULL user_id that this predicate could
		// never match, leaving an id_token_hint behind for up to the state TTL
		// after erasure — migration 033 deleted them, so every row in the table is
		// now attributable and this delete covers all of them.
		if err := tx.Where("user_id = ?", userID).Delete(&models.OIDCLogoutState{}).Error; err != nil {
			return err
		}
		return tx.Delete(&models.User{}, userID).Error
	})
	if err != nil {
		return err
	}
	// Best-effort housekeeping after the erasure has committed: purge all
	// globally expired logout-state rows so the table does not accumulate
	// stale data. This must NOT run inside the erasure transaction — on
	// Postgres any errored statement poisons the transaction (SQLSTATE
	// 25P02), so an "ignored" purge failure would abort the erasure itself.
	// The error is intentionally dropped here: a purge failure must not turn
	// a completed erasure into a reported failure.
	_ = repo.database.WithContext(ctx).Where("expires_at <= ?", time.Now().UTC()).Delete(&models.OIDCLogoutState{}).Error
	// The erased account's feed left with its row, which is a removal like any
	// other: a restore that brings the account back brings its subscribe URL
	// back with it.
	repo.advanceCalendarFeedFenceBestEffort(ctx)
	return nil
}

func (repo *UserRepository) CompleteOnboarding(ctx context.Context, userID uint, startDay time.Time, periodLength int, autoPeriodFill bool) error {
	if periodLength <= 0 {
		return errors.New("invalid period length")
	}
	endDay := startDay.AddDate(0, 0, periodLength-1)
	if endDay.Before(startDay) {
		return errors.New("invalid onboarding range")
	}

	return repo.database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if autoPeriodFill {
			for cursor := startDay; !cursor.After(endDay); cursor = cursor.AddDate(0, 0, 1) {
				dayStart := cursor
				dayEnd := dayStart.AddDate(0, 0, 1)

				var entry models.DailyLog
				result := tx.
					Where("user_id = ? AND date >= ? AND date < ?", userID, dayStart, dayEnd).
					Order("date DESC, id DESC").
					First(&entry)
				if errors.Is(result.Error, gorm.ErrRecordNotFound) {
					entry = models.DailyLog{
						UserID:        userID,
						Date:          dayStart,
						IsPeriod:      true,
						Flow:          models.FlowNone,
						SexActivity:   models.SexActivityNone,
						CervicalMucus: models.CervicalMucusNone,
						PregnancyTest: models.PregnancyTestNone,
						SymptomIDs:    []uint{},
					}
					if err := tx.Create(&entry).Error; err != nil {
						return err
					}
					continue
				}
				if result.Error != nil {
					return result.Error
				}

				if err := tx.Model(&entry).Updates(map[string]any{
					"is_period": true,
					"flow":      models.FlowNone,
				}).Error; err != nil {
					return err
				}
			}
		}

		return tx.Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{
			"last_period_start":    startDay,
			"onboarding_completed": true,
		}).Error
	})
}
