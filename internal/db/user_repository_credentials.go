package db

import (
	"context"

	"github.com/ovumcy/ovumcy-web/internal/models"
	"gorm.io/gorm"
)

// UpdateRecoveryCodeHashAndRevokeSessions rotates the recovery-code hash and
// bumps auth_session_version in one atomic update (recovery-code regeneration).
//
// It ALSO force-clears the calendar-feed token in the SAME Updates() — the
// compromise arm of the approved force-rotate-on-recovery rule. A feed token is
// a long-lived bearer capability that outlives login sessions, so regenerating
// the recovery code (a security-posture reset the owner performs when they
// suspect the account is compromised) must also disarm any feed URL that may
// have leaked. Clearing (not silently re-minting) is deliberate: the old URL
// dies immediately and the owner re-generates a fresh one afterward from
// settings, so a compromise never leaves a working feed behind. It lives in the
// same Updates() as the version bump so a partial failure can never revoke
// sessions while leaving the feed armed (or vice versa).
//
// recovery_code_revealed_at is NULLed in that same statement because the fresh
// code arms its own one-time reveal (migration 036). Only a MINT clears a reveal
// mark: the feed columns are cleared here rather than re-minted, so
// calendar_feed_revealed_at is deliberately left standing — re-arming the reveal
// of a token that no longer resolves would only make a retained sealed cookie
// presentable again. Regression: TestEveryRecoveryCodeMintClearsItsRevealMark.
func (repo *UserRepository) UpdateRecoveryCodeHashAndRevokeSessions(ctx context.Context, userID uint, recoveryHash string) error {
	if err := repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{
		"recovery_code_hash":          recoveryHash,
		"recovery_code_revealed_at":   nil,
		"calendar_feed_selector":      nil,
		"calendar_feed_verifier_hash": nil,
		"calendar_feed_verifier_mac":  nil,
		"auth_session_version":        gorm.Expr("auth_session_version + 1"),
	}).Error; err != nil {
		return err
	}
	repo.advanceCalendarFeedFenceBestEffort(ctx)
	return nil
}

func (repo *UserRepository) UpdatePasswordAndRevokeSessions(ctx context.Context, userID uint, passwordHash string, mustChangePassword bool) error {
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{
		"password_hash":        passwordHash,
		"must_change_password": mustChangePassword,
		"local_auth_enabled":   true,
		"auth_session_version": gorm.Expr("auth_session_version + 1"),
	}).Error
}

// ForceResetPasswordAndRevokeSessions is the operator-driven variant of
// UpdatePasswordAndRevokeSessions (the CLI `ovumcy reset-password` path). It rewrites the
// password hash, forces a change-on-next-login, bumps auth_session_version, AND
// force-clears the calendar-feed token — all in one atomic Updates().
//
// It is deliberately SEPARATE from UpdatePasswordAndRevokeSessions because that
// method is ALSO the routine authenticated password-change path
// (SettingsService.ChangePassword), which must NOT disarm the feed: a routine
// change is not a compromise event, and the owner keeps a manual rotate control.
// A forced operator reset, by contrast, is used to recover a compromised or
// locked-out account, so it is the operator-reset arm of the approved
// force-rotate-on-recovery rule: any feed URL that may have leaked is cleared in
// the same write that resets the credential and revokes sessions.
func (repo *UserRepository) ForceResetPasswordAndRevokeSessions(ctx context.Context, userID uint, passwordHash string) error {
	if err := repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{
		"password_hash":               passwordHash,
		"must_change_password":        true,
		"local_auth_enabled":          true,
		"calendar_feed_selector":      nil,
		"calendar_feed_verifier_hash": nil,
		"calendar_feed_verifier_mac":  nil,
		"auth_session_version":        gorm.Expr("auth_session_version + 1"),
	}).Error; err != nil {
		return err
	}
	repo.advanceCalendarFeedFenceBestEffort(ctx)
	return nil
}

// UpdatePasswordHashOnly rewrites only the password_hash column without bumping
// auth_session_version and without touching must_change_password or
// local_auth_enabled. It exists for the transparent bcrypt-cost upgrade the
// auth service performs after a successful login (mirrors
// UpdateTOTPSecretCiphertext for the TOTP secret): the account's security
// posture is unchanged — same password, stronger hash — so no active session
// should be revoked by what is an internal storage upgrade.
func (repo *UserRepository) UpdatePasswordHashOnly(ctx context.Context, userID uint, passwordHash string) error {
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Update("password_hash", passwordHash).Error
}

// UpdatePasswordRecoveryCodeAndRevokeSessions writes a password hash and a fresh
// recovery-code hash in one atomic update, bumping auth_session_version with
// them. It NULLs recovery_code_revealed_at in the same statement: the code it
// writes is about to be revealed once, so its consumption mark starts unset
// (migration 036). Regression: TestEveryRecoveryCodeMintClearsItsRevealMark.
func (repo *UserRepository) UpdatePasswordRecoveryCodeAndRevokeSessions(ctx context.Context, userID uint, passwordHash string, recoveryHash string, mustChangePassword bool) error {
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{
		"password_hash":             passwordHash,
		"recovery_code_hash":        recoveryHash,
		"recovery_code_revealed_at": nil,
		"must_change_password":      mustChangePassword,
		"local_auth_enabled":        true,
		"auth_session_version":      gorm.Expr("auth_session_version + 1"),
	}).Error
}

// UpdatePasswordRecoveryCodeAndRevokeSessionsCAS is the single-use variant
// used by the password-reset flow. It adds a CAS predicate — `WHERE id = ?
// AND password_hash = <oldHash>` — so concurrent or replayed redeems of the
// same reset token both race to write the new hash and only one wins.
//
// The token embeds a fingerprint of the password_hash at issuance time
// (IsPasswordStateFingerprintMatch). If two requests arrive simultaneously
// with the same valid token, the first UPDATE wins (RowsAffected == 1) and
// writes the new hash; the second finds password_hash != oldHash and affects
// 0 rows, returning ErrResetTokenAlreadyConsumed.
//
// Returns ErrResetTokenAlreadyConsumed when RowsAffected == 0 (token was
// already redeemed or the password state changed since the token was issued).
//
// It ALSO force-clears the calendar-feed token in the SAME Updates() — the
// password-reset arm of the approved force-rotate-on-recovery rule. A reset via
// recovery code is a compromise-recovery event (the owner lost the password), so
// any feed URL that may have leaked alongside the password is disarmed in the
// same atomic write that rotates the credential and revokes sessions; the owner
// re-generates a fresh feed afterward. Because the clear rides the same CAS
// UPDATE, a replayed/concurrent redeem that loses the race (RowsAffected == 0)
// neither rotates the credential nor clears the feed — both stay consistent.
//
// recovery_code_revealed_at rides that CAS as well, NULLed because the fresh
// code arms its own one-time reveal (migration 036) — and for the same
// consistency reason: the redeem that loses the race must not re-arm a reveal it
// minted no code for. Regression: TestEveryRecoveryCodeMintClearsItsRevealMark.
func (repo *UserRepository) UpdatePasswordRecoveryCodeAndRevokeSessionsCAS(ctx context.Context, userID uint, oldPasswordHash string, newPasswordHash string, recoveryHash string) error {
	result := repo.database.WithContext(ctx).Model(&models.User{}).
		Where("id = ? AND password_hash = ?", userID, oldPasswordHash).
		Updates(map[string]any{
			"password_hash":               newPasswordHash,
			"recovery_code_hash":          recoveryHash,
			"recovery_code_revealed_at":   nil,
			"must_change_password":        false,
			"local_auth_enabled":          true,
			"calendar_feed_selector":      nil,
			"calendar_feed_verifier_hash": nil,
			"calendar_feed_verifier_mac":  nil,
			"auth_session_version":        gorm.Expr("auth_session_version + 1"),
		})
	if result.Error != nil {
		return result.Error // codecov:ignore -- DB-layer error on the CAS UPDATE; not reachable in unit tests
	}
	if result.RowsAffected == 0 {
		return ErrResetTokenAlreadyConsumed
	}
	repo.advanceCalendarFeedFenceBestEffort(ctx)
	return nil
}

func (repo *UserRepository) BumpAuthSessionVersion(ctx context.Context, userID uint) error {
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).UpdateColumn("auth_session_version", gorm.Expr("auth_session_version + 1")).Error
}

// UpdateTOTPFieldsAndRevokeSessions atomically rewrites the TOTP-related
// columns and increments auth_session_version, so every active auth cookie
// for the user is invalidated in the same transaction. Both 2FA enable and
// disable change the account's auth posture and therefore must invalidate
// any session that was issued before the change.
func (repo *UserRepository) UpdateTOTPFieldsAndRevokeSessions(ctx context.Context, userID uint, encryptedSecret string, enabled bool) error {
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{
		"totp_secret":          encryptedSecret,
		"totp_enabled":         enabled,
		"totp_last_used_step":  0,
		"auth_session_version": gorm.Expr("auth_session_version + 1"),
	}).Error
}

// UpdateTOTPSecretCiphertext rewrites only the encrypted TOTP secret column
// without bumping auth_session_version and without touching totp_enabled or
// totp_last_used_step. It exists for transparent re-encryption of legacy
// (pre-aad-binding) ciphertexts under the current aad-bound format: the
// account's security posture has not changed, so no active session should
// be revoked by what is otherwise an internal storage upgrade.
func (repo *UserRepository) UpdateTOTPSecretCiphertext(ctx context.Context, userID uint, encryptedSecret string) error {
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Update("totp_secret", encryptedSecret).Error
}

// ClaimTOTPStep atomically claims a TOTP step for the given user. Returns true
// iff the row was updated, i.e. the persisted totp_last_used_step was strictly
// less than `step` at the moment of the UPDATE. Replays and concurrent losers
// observe RowsAffected == 0 and get false.
func (repo *UserRepository) ClaimTOTPStep(ctx context.Context, userID uint, step int64) (bool, error) {
	result := repo.database.WithContext(ctx).Model(&models.User{}).
		Where("id = ? AND totp_last_used_step < ?", userID, step).
		Update("totp_last_used_step", step)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

func (repo *UserRepository) UpdateByID(ctx context.Context, userID uint, updates map[string]any) error {
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Updates(updates).Error
}
