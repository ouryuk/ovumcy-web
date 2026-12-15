package db

import (
	"context"
	"errors"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
	"gorm.io/gorm"
)

// SaveCalendarFeedToken sets (creates or rotates) the calendar-feed token
// columns for one owner, scoped strictly to userID. VerifierHash MUST already be
// a bcrypt hash and VerifierMAC an already-computed keyed authenticator — the
// caller derives both from the secret verifier via
// services.GenerateCalendarFeedToken before this method runs, so persistence
// never writes the verifier plaintext. Selector is the non-secret,
// UNIQUE-indexed lookup id.
//
// Both verifier columns are written on every mint: the MAC is what the feed
// endpoint compares, and the bcrypt hash stays current so a rollback to a binary
// that predates migration 032 keeps verifying freshly minted tokens.
//
// Rotation reuses this method: writing a fresh triple overwrites the previous
// one, so the old token stops verifying (its verifier matches neither the new MAC
// nor the new hash, and its selector no longer resolves). It touches only the
// feed-token columns and deliberately does NOT bump auth_session_version: a feed
// token is a per-surface capability, not an account credential, so rotating it
// must not revoke the owner's login sessions.
//
// It also NULLs calendar_feed_revealed_at in the SAME Updates(): a mint arms a
// fresh one-time reveal of the new subscribe URL, so the consumption mark of the
// previous one must not outlive the token it was about. Riding the same write
// means a mint can never leave a token armed with a stale mark that would refuse
// its own reveal.
//
// calendar_feed_key_epoch (migration 039) rides it for the same reason and is
// the only place that value is ever stamped: it names the verification regime
// this token was minted under, so arming a token and recording what armed it are
// one event. Revoke and both bulk disarms deliberately leave it standing — they
// clear the token, and a stamp without a token asserts nothing. That keeps this
// the sole writer, so the restore-fence completeness guard needs no exemption
// for it.
func (repo *UserRepository) SaveCalendarFeedToken(ctx context.Context, userID uint, columns models.CalendarFeedTokenColumns) error {
	// Fence first: see advanceCalendarFeedFence. A rotation retires the previous
	// token, so this write is a revocation as much as ClearCalendarFeedToken is.
	if err := repo.advanceCalendarFeedFence(ctx); err != nil {
		return err
	}
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{
		"calendar_feed_selector":      columns.Selector,
		"calendar_feed_verifier_hash": columns.VerifierHash,
		"calendar_feed_verifier_mac":  columns.VerifierMAC,
		"calendar_feed_revealed_at":   nil,
		"calendar_feed_key_epoch":     columns.KeyEpoch,
	}).Error
}

// ClaimCalendarFeedReveal atomically claims the one-time reveal of the owner's
// calendar-feed subscribe URL, scoped strictly to userID. It returns true iff
// this call is the one that consumed it — the persisted
// calendar_feed_revealed_at was NULL at the moment of the UPDATE.
//
// The compare-and-set is the whole mechanism: clearing the sealed cookie in the
// reveal response asks the browser to forget the value, while a client that kept
// it can present it again. A replay and a concurrent second reveal both find the
// column already set, affect zero rows, and get false. Shaped after ClaimTOTPStep,
// which claims a TOTP step the same way and for the same reason.
func (repo *UserRepository) ClaimCalendarFeedReveal(ctx context.Context, userID uint, revealedAt time.Time) (bool, error) {
	result := repo.database.WithContext(ctx).Model(&models.User{}).
		Where("id = ? AND calendar_feed_revealed_at IS NULL", userID).
		Update("calendar_feed_revealed_at", revealedAt.UTC())
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

// ClaimRecoveryCodeReveal atomically claims the one-time reveal of the owner's
// recovery code, scoped strictly to userID, and returns true iff this call is
// the one that consumed it. It is the recovery-code half of
// ClaimCalendarFeedReveal above and carries the same reasoning: both reveal
// surfaces enforced "shown once" by retracting a cookie, which a retained sealed
// value survives.
func (repo *UserRepository) ClaimRecoveryCodeReveal(ctx context.Context, userID uint, revealedAt time.Time) (bool, error) {
	result := repo.database.WithContext(ctx).Model(&models.User{}).
		Where("id = ? AND recovery_code_revealed_at IS NULL", userID).
		Update("recovery_code_revealed_at", revealedAt.UTC())
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

// BackfillCalendarFeedVerifierMAC writes the keyed verifier authenticator into a
// row minted before migration 032, which carries a bcrypt hash but no MAC. The
// MAC cannot be derived from the hash (that is the point of a hash), so the only
// moment it can be computed is a request that presents the correct verifier
// plaintext — the feed's own verification path calls this after a successful
// bcrypt fallback, and the row then joins the microsecond fast path.
//
// The UPDATE is a compare-and-set, not a blind write, and every predicate earns
// its place:
//
//   - id = ? scopes the write to the resolved owner (never another row).
//   - calendar_feed_selector = ? pins it to the token that was just verified. If
//     the owner rotated or revoked the feed between the read and this write, the
//     selector no longer matches, zero rows are affected, and the stale MAC is
//     NOT written — without this, a backfill racing a rotation could pair the old
//     token's MAC with the new token's hash and break the fresh subscribe URL
//     until the next rotation.
//   - the NULL-or-empty guard keeps it idempotent and one-way: a row that already
//     carries a MAC is never overwritten, so this path can never replace a live
//     authenticator (in particular it can never "repair" a MAC that mismatches
//     because SECRET_KEY was rotated — that case is a deliberate hard refusal).
//
// A zero-row outcome is a normal, expected result, so it is not an error: the
// caller treats a failed backfill as a missed optimization and still serves the
// feed.
func (repo *UserRepository) BackfillCalendarFeedVerifierMAC(ctx context.Context, userID uint, selector string, verifierMAC string) error {
	return repo.database.WithContext(ctx).Model(&models.User{}).
		Where("id = ? AND calendar_feed_selector = ? AND (calendar_feed_verifier_mac IS NULL OR calendar_feed_verifier_mac = '')", userID, selector).
		Update("calendar_feed_verifier_mac", verifierMAC).Error
}

// ClearCalendarFeedToken revokes an owner's calendar feed by NULLing every feed
// token column, scoped strictly to userID. After this the feed URL 404s (its
// selector resolves no row). Like SaveCalendarFeedToken it does not bump
// auth_session_version — revoking a per-surface capability is not a change to the
// account's login security posture. Uses a typed nil so the columns become SQL
// NULL (feed off), matching the "both NULL = off" default.
func (repo *UserRepository) ClearCalendarFeedToken(ctx context.Context, userID uint) error {
	// Fence first: see advanceCalendarFeedFence. This write IS the revocation,
	// so the fence has to be ahead of it — a crash in between then leaves the
	// owner's intent enforced at the next boot instead of lost.
	if err := repo.advanceCalendarFeedFence(ctx); err != nil {
		return err
	}
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{
		"calendar_feed_selector":      nil,
		"calendar_feed_verifier_hash": nil,
		"calendar_feed_verifier_mac":  nil,
	}).Error
}

// DisarmCalendarFeedTokensWithoutMAC clears the feed-token columns of every row
// that is armed (non-empty selector) but carries NO verifier MAC — the rows
// minted before migration 032, whose bcrypt hash verifies independently of
// SECRET_KEY. The boot-time rotation sentinel calls it on two boots: one where
// the calendar-feed key epoch changed, and one where no epoch is stored yet.
// After a rotation the rotated key already turns MAC verification into a hard
// refusal for every other armed row, so this narrow predicate is exactly the
// set that would otherwise SURVIVE it — and be silently re-armed under the new
// key by the first successful bcrypt poll's MAC backfill. On the absent-epoch
// boot no key changed and that inference is unavailable: the same rows are
// cleared because nothing records which key minted them.
//
// Rows that do carry a MAC are deliberately left in place: they fail closed on
// their own, and the narrow predicate keeps the blast radius of a boot with a
// mistyped SECRET_KEY as small as the revocation rule allows (only legacy rows
// are irreversibly disarmed; the operator runbook calls this out).
//
// Like every feed-token write it does not bump auth_session_version: a feed
// capability is not a login credential. The row count feeds the startup log.
func (repo *UserRepository) DisarmCalendarFeedTokensWithoutMAC(ctx context.Context) (int64, error) {
	result := repo.database.WithContext(ctx).Model(&models.User{}).
		Where("calendar_feed_selector IS NOT NULL AND calendar_feed_selector != '' AND (calendar_feed_verifier_mac IS NULL OR calendar_feed_verifier_mac = '')").
		Updates(map[string]any{
			"calendar_feed_selector":      nil,
			"calendar_feed_verifier_hash": nil,
			"calendar_feed_verifier_mac":  nil,
		})
	return result.RowsAffected, result.Error
}

// DisarmAllCalendarFeedTokens clears the feed-token columns of EVERY armed row,
// whatever its verifier generation. The boot-time restore fence calls it when
// the database turns out not to be the one this instance last ran with — a
// backup restore, or a fence that was recreated.
//
// The wider predicate is what the trigger demands, and is the one difference
// from DisarmCalendarFeedTokensWithoutMAC above. That sentinel narrows to
// MAC-less rows because its trigger IS a changed SECRET_KEY, which already
// turns every MAC-bearing row into a hard refusal. A restore changes no key:
// selector, bcrypt hash and MAC all come back valid together, and every armed
// row — legacy or current — would serve its old subscribe URL again. Narrowing
// here would leave exactly the rows the finding is about.
//
// calendar_feed_revealed_at is deliberately left standing, as in every other
// disarm: whether the owner has already been shown a URL is a separate fact
// from whether one is armed. Like every feed-token write it does not bump
// auth_session_version — a feed capability is not a login credential — and the
// row count feeds the startup log.
func (repo *UserRepository) DisarmAllCalendarFeedTokens(ctx context.Context) (int64, error) {
	result := repo.database.WithContext(ctx).Model(&models.User{}).
		Where("calendar_feed_selector IS NOT NULL AND calendar_feed_selector != ''").
		Updates(map[string]any{
			"calendar_feed_selector":      nil,
			"calendar_feed_verifier_hash": nil,
			"calendar_feed_verifier_mac":  nil,
		})
	return result.RowsAffected, result.Error
}

// FindByCalendarFeedSelector resolves the single owner whose calendar_feed_selector
// equals selector, for the by-selector feed lookup (a later slice). It returns
// (user, true, nil) on a hit and (zero, false, nil) when no row matches — the
// same not-found shape as FindByNormalizedEmailOptional — so the caller can keep
// a missing selector and a wrong verifier observationally identical (no oracle).
//
// An empty selector is treated as an immediate miss and never hits the database:
// a feed-off row stores NULL (not the empty string), and an equality match on the
// empty string would never match a NULL column anyway, but the guard makes the
// intent explicit and avoids a pointless query. The returned user carries both
// CalendarFeedVerifierMAC and CalendarFeedVerifierHash so the caller can
// constant-time-verify the verifier half — via the MAC, or via bcrypt for a row
// minted before migration 032 — without a second read.
func (repo *UserRepository) FindByCalendarFeedSelector(ctx context.Context, selector string) (models.User, bool, error) {
	if selector == "" {
		return models.User{}, false, nil
	}
	var user models.User
	if err := repo.database.WithContext(ctx).Where("calendar_feed_selector = ?", selector).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return models.User{}, false, nil
		}
		return models.User{}, false, err
	}
	return user, true, nil
}
