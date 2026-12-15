package db

import (
	"context"
	"errors"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
	"gorm.io/gorm"
)

// CalendarFeedFence records, OUTSIDE the database, that the set of armed
// calendar feeds just changed. Every write below that arms, rotates or removes
// a feed calls it, in the same shape and for the same reason the webhook
// revocation epoch is advanced by every writer of a delivery configuration: a
// revocation that exists only inside the database is undone by restoring a
// backup taken before it, and the restored rows carry no sign that it happened.
//
// Implemented by services.CalendarFeedRestoreFence; declared here so this layer
// depends on the behaviour rather than on the layer above it.
type CalendarFeedFence interface {
	Advance(ctx context.Context) error
}

type UserRepository struct {
	database *gorm.DB
	// calendarFeedFence is nil in tests and in any binary that provably never
	// changes feed state; the advance is then a no-op. Production wiring goes
	// through bootstrap.BuildRepositories, which always attaches one.
	calendarFeedFence CalendarFeedFence
}

func NewUserRepository(database *gorm.DB) *UserRepository {
	return &UserRepository{database: database}
}

// advanceCalendarFeedFence is called by every write that changes which calendar
// feeds are armed. Where it sits relative to that write is decided by which
// mistake costs more, and the two cases genuinely differ:
//
//   - SaveCalendarFeedToken and ClearCalendarFeedToken advance FIRST. There the
//     write IS the revocation, and the rule is that the fence may never be
//     BEHIND the row state. Advancing after leaves a window in which the row
//     says revoked and the fence does not, and a restore across that window
//     revives the feed — the defect this whole mechanism exists for. Advancing
//     first cannot produce it: a crash in the window leaves the fence ahead of
//     a row that never changed, which is a still-armed feed and a revocation
//     the owner never saw succeed, so they retry it.
//
//     Note what this does NOT rest on. After an advance the two halves AGREE,
//     so no later boot disarms on its account; the safety comes from the
//     ordering itself, never from a boot-time backstop.
//
//     What it does not close is a backup taken INSIDE the window. The advance
//     and the row write are separate transactions, so a consistent snapshot
//     between them holds the new token beside a row that is still armed, and
//     restoring that snapshot compares equal and revives the feed. The window
//     is sub-millisecond and the runbook takes backups with the app stopped,
//     which is why it is named rather than engineered away; the reverse order
//     trades it for the strictly worse crash window described above.
//
//   - Everything else advances AFTER. There the feed clear is a side effect of
//     a credential rotation, a clear-data wipe or an erasure, and advancing
//     first would refuse the whole operation whenever the fence's own write
//     fails — a password change blocked by a calendar-feed marker. That trade
//     is not worth closing a window these paths only touch incidentally, and
//     their containment does not rest on the feed (the same statement bumps
//     auth_session_version). The window is named as a residual risk rather
//     than engineered away.
//
//     Every "advances AFTER" caller drops this call's error (`_ =`) rather
//     than returning it, because by the time it runs their own write has
//     already committed: reporting a completed password reset, recovery-code
//     rotation or clear-data as failed would be a bigger lie than the missing
//     fence record. The cost is bounded either way the fence can actually
//     fail — a write that moved the file but not app_state leaves the halves
//     disagreeing, and a write that moved neither leaves the fence unanchored
//     — and Enforce answers both by disarming every armed feed on the next
//     boot, never by losing a revocation silently. This reasoning is the
//     server's own; it holds only for a write acting on the account's OWN
//     feed, never for the operator CLI acting on someone else's, which is why
//     AdvanceConfirmed (internal/services) exists and refuses instead of
//     degrading.
//
// Deliberately NOT called by the two boot-time bulk disarms: the restore fence
// records its own token immediately after its disarm, and the key-rotation
// sentinel's disarm is answered by the key epoch, which a restore brings back
// together with the rows it belongs to. Nor by BackfillCalendarFeedVerifierMAC,
// which neither grants nor removes access — it rewrites a derived column for a
// token that already verified, on a read path taken by every first poll.
func (repo *UserRepository) advanceCalendarFeedFence(ctx context.Context) error {
	if repo.calendarFeedFence == nil {
		return nil
	}
	return repo.calendarFeedFence.Advance(ctx)
}

// advanceCalendarFeedFenceBestEffort is the "advances AFTER" form, and the only
// place the dropped error is explained: every caller of it has already
// committed its own write, so reporting a completed password reset,
// recovery-code rotation, reset-token consumption, clear-data wipe or account
// erasure as failed would be a bigger lie than the missing fence record — and
// the last of those would be told to an owner who can no longer sign in to
// retry.
//
// The cost is bounded on either route the fence can actually fail. A write that
// moved the file but not app_state leaves the two halves disagreeing; one that
// moved neither means the fence file is unwritable, which sends every later
// boot down Enforce's unanchored path. Both disarm every armed feed on the next
// start, so no revocation is lost silently. The third route — a failed token
// mint, neither half written over a writable fence — WOULD lose the record, and
// takes an OS-level entropy fault; Advance marks it unreachable for the same
// reason.
func (repo *UserRepository) advanceCalendarFeedFenceBestEffort(ctx context.Context) {
	_ = repo.advanceCalendarFeedFence(ctx)
}

func (repo *UserRepository) CountUsers(ctx context.Context) (int64, error) {
	var count int64
	if err := repo.database.WithContext(ctx).Model(&models.User{}).Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func (repo *UserRepository) ListOperatorUserSummaries(ctx context.Context) ([]models.OperatorUserSummary, error) {
	summaries := make([]models.OperatorUserSummary, 0)
	if err := repo.database.WithContext(ctx).
		Model(&models.User{}).
		Select("id", "display_name", "email", "role", "onboarding_completed", "created_at").
		Order("created_at ASC").
		Order("id ASC").
		Find(&summaries).Error; err != nil {
		return nil, err
	}
	return summaries, nil
}

func (repo *UserRepository) FindByID(ctx context.Context, userID uint) (models.User, error) {
	var user models.User
	if err := repo.database.WithContext(ctx).First(&user, userID).Error; err != nil {
		return models.User{}, err
	}
	return user, nil
}

func (repo *UserRepository) FindByIDOptional(ctx context.Context, userID uint) (models.User, bool, error) {
	var user models.User
	if err := repo.database.WithContext(ctx).First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return models.User{}, false, nil
		}
		return models.User{}, false, err
	}
	return user, true, nil
}

func (repo *UserRepository) FindByNormalizedEmail(ctx context.Context, email string) (models.User, error) {
	var user models.User
	if err := repo.database.WithContext(ctx).Where("lower(trim(email)) = ?", email).First(&user).Error; err != nil {
		return models.User{}, err
	}
	return user, nil
}

func (repo *UserRepository) FindByNormalizedEmailOptional(ctx context.Context, email string) (models.User, bool, error) {
	var user models.User
	if err := repo.database.WithContext(ctx).Where("lower(trim(email)) = ?", email).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return models.User{}, false, nil
		}
		return models.User{}, false, err
	}
	return user, true, nil
}

// FindAllByNormalizedEmail returns every row matching the normalized address,
// ordered by id, instead of gorm's arbitrary first match. A legacy database
// can hold more than one: two accounts on one mailbox is exactly the case the
// boot-time email renormalizer leaves standing (RenormalizeUserEmail) when it
// keeps the older row's address and locks the newer one out. A caller acting
// on a single row must use this, not FindByNormalizedEmailOptional, wherever
// picking the wrong one silently would be a mistake worth refusing instead.
func (repo *UserRepository) FindAllByNormalizedEmail(ctx context.Context, email string) ([]models.User, error) {
	var users []models.User
	if err := repo.database.WithContext(ctx).
		Where("lower(trim(email)) = ?", email).
		Order("id ASC").
		Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}

func (repo *UserRepository) ExistsByNormalizedEmail(ctx context.Context, email string) (bool, error) {
	var matched int64
	if err := repo.database.WithContext(ctx).Model(&models.User{}).
		Where("lower(trim(email)) = ?", email).
		Count(&matched).Error; err != nil {
		return false, err
	}
	return matched > 0, nil
}

// ExistsByNormalizedEmailExcludingUser reports whether any user OTHER than
// excludeUserID already answers to the normalized email. The boot-time email
// renormalizer needs the self-exclusion: rewriting a row whose stored value
// differs from the canonical form only by case or whitespace would otherwise
// see the row itself as the "conflict" and skip the repair.
func (repo *UserRepository) ExistsByNormalizedEmailExcludingUser(ctx context.Context, email string, excludeUserID uint) (bool, error) {
	var count int64
	err := repo.database.WithContext(ctx).Model(&models.User{}).
		Where("lower(trim(email)) = ? AND id != ?", email, excludeUserID).
		Count(&count).Error
	return count > 0, err
}

// RenormalizeUserEmail rewrites one user's stored email to its canonical form
// under a compare-and-set on the previous value: if the row changed between
// the read and this write, zero rows match and the caller sees changed=false
// instead of clobbering a concurrent update. It deliberately does not bump
// auth_session_version — the mailbox identity is unchanged, only its stored
// spelling; this is a repair, not a credential rotation.
func (repo *UserRepository) RenormalizeUserEmail(ctx context.Context, userID uint, fromEmail string, toEmail string) (bool, error) {
	result := repo.database.WithContext(ctx).Model(&models.User{}).
		Where("id = ? AND email = ?", userID, fromEmail).
		Update("email", toEmail)
	return result.RowsAffected == 1, result.Error
}

// SetUserEmailByIDAndRevokeSessions re-homes ONE account to a new address, and
// unlike RenormalizeUserEmail above it DOES bump auth_session_version, in the
// same statement: the stored email is the login identity — the value both
// AuthenticateCredentials and the OIDC email match resolve an account by — so
// changing it is a change to the account's security posture, and no cookie
// issued against the old identity may keep resolving.
//
// The CAS on the previous value is what makes it safe to run against an
// instance that is up: fromEmail is the exact string the operator was shown by
// `users list`, so a row that moved between that listing and this write matches
// zero rows and the caller reports a conflict instead of overwriting whatever
// stands there now. Uniqueness is not decided here — the unique index on
// lower(trim(email)) is, and its violation surfaces as the error.
//
// It deliberately leaves the calendar-feed columns alone. Re-homing an address
// is a repair of a locked-out account, not a compromise event, so it follows
// the routine-password-change arm of the force-rotate rule: the feed capability
// belongs to the account, not to the address, and the owner keeps the manual
// rotate control.
func (repo *UserRepository) SetUserEmailByIDAndRevokeSessions(ctx context.Context, userID uint, fromEmail string, toEmail string) (bool, error) {
	result := repo.database.WithContext(ctx).Model(&models.User{}).
		Where("id = ? AND email = ?", userID, fromEmail).
		Updates(map[string]any{
			"email":                toEmail,
			"auth_session_version": gorm.Expr("auth_session_version + 1"),
		})
	if result.Error != nil {
		return false, classifyUniqueConstraintError(result.Error, "users.email")
	}
	return result.RowsAffected == 1, nil
}

// requireOwnerRole is the persistence half of the owner-role-only boundary, and
// it runs on both account-creating methods below — the only two writes in this
// package that put a role into the users table.
//
// The column's CHECK still admits 'partner', a role the product does not have:
// no constant declares it, no handler or template reads it, and narrowing the
// constraint would mean rebuilding the users table on SQLite, which has no
// ALTER for a CHECK. That rebuild would DROP the account table, and with
// foreign_keys=ON a DROP TABLE fires every ON DELETE CASCADE hanging off it, so
// the migration that tightened one unused constant would delete every day log
// on the instance. The value is therefore refused where it is written instead
// of where it is stored, which is also the only place any current caller can
// reach: containment used to be web-policy only
// (`docs/SECURITY_INVARIANTS.md` → the owner-role-only privacy boundary), and a
// row carrying another role would be accepted by the database and then read by
// code written on the assumption that owner is the only role.
//
// An empty role is the one value that is not a rejection: it means "take the
// column default", which is owner. It is written out explicitly so the row
// never depends on the gorm tag and the migration default agreeing.
func requireOwnerRole(user *models.User) error {
	if user == nil {
		return ErrUnsupportedUserRole
	}
	if user.Role == "" {
		user.Role = models.RoleOwner
		return nil
	}
	if user.Role != models.RoleOwner {
		return ErrUnsupportedUserRole
	}
	return nil
}

func (repo *UserRepository) Create(ctx context.Context, user *models.User) error {
	if err := requireOwnerRole(user); err != nil {
		return err
	}
	err := repo.database.WithContext(ctx).Create(user).Error
	return classifyUserCreateError(err)
}

func (repo *UserRepository) CreateUserWithSymptoms(ctx context.Context, user *models.User, symptoms []models.SymptomType) error {
	if err := requireOwnerRole(user); err != nil {
		return err
	}
	return repo.database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := classifyUserCreateError(tx.Create(user).Error); err != nil {
			return err
		}
		if len(symptoms) == 0 {
			return nil
		}

		prepared := make([]models.SymptomType, len(symptoms))
		copy(prepared, symptoms)
		for index := range prepared {
			prepared[index].UserID = user.ID
		}

		if err := tx.Create(&prepared).Error; err != nil {
			return &SymptomSeedError{Err: err}
		}
		return nil
	})
}

func (repo *UserRepository) UpdateDisplayName(ctx context.Context, userID uint, displayName string) error {
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Update("display_name", displayName).Error
}

// UpdateUserTimezone persists the owner's IANA timezone name (e.g.
// "Europe/Belgrade"), scoped strictly to userID. The caller (the settings
// service) is responsible for passing only a value that has already cleared the
// request-timezone validator; this method never validates and only writes the
// single column. It touches no security-posture field, so it deliberately does
// not bump auth_session_version.
func (repo *UserRepository) UpdateUserTimezone(ctx context.Context, userID uint, timezone string) error {
	return repo.database.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).Update("timezone", timezone).Error
}

// UpdateInterfaceLanguage persists the owner's chosen UI language
// (users.interface_language, migration 034) scoped strictly to userID. The
// caller (SettingsService) passes a code already validated against the shipped
// locale catalogue — this method never validates and writes the single column
// only. It touches no security-posture field, so it deliberately does not bump
// auth_session_version.
//
// It returns whether a row was actually updated. A settings save is the one
// caller, and for it a zero-row outcome means the account is gone: reporting it
// as "saved" would show the owner a success flash for a preference nothing
// stored. The distinction has to come from here, because an UPDATE that matches
// nothing is not an error to the driver.
func (repo *UserRepository) UpdateInterfaceLanguage(ctx context.Context, userID uint, language string) (bool, error) {
	result := repo.database.WithContext(ctx).Model(&models.User{}).
		Where("id = ?", userID).
		Update("interface_language", language)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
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
