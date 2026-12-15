package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/ovumcy/ovumcy-web/internal/models"
	"github.com/ovumcy/ovumcy-web/internal/security"
)

// RotationReportSchema tags the JSON document `ovumcy rotate-secret --json`
// prints, so a consumer can pin the shape it parses.
const RotationReportSchema = "ovumcy-rotate-secret/v1"

// The two columns `ovumcy rotate-secret` re-encrypts, spelled as the report and
// the unreadable error name them. They are the only two fields encrypted at
// rest that must SURVIVE a SECRET_KEY rotation: every other SECRET_KEY
// derivative (sealed cookies, session signing, rate-limit identity HMACs, the
// calendar-feed verifier MACs and the key-epoch tripwire) invalidates on
// rotation by design and is deliberately out of this pass's reach.
const (
	// #nosec G101 -- a database column name, not a credential; it must stay the literal users.totp_secret so the unreadable error can name the column.
	RotationColumnTOTP    = "totp_secret"
	RotationColumnWebhook = "webhook_url"
)

// ErrRotationKeysMissing is returned when either key is empty. Named and
// worded without "secret" deliberately: gosec G101 flags a package-level
// string whose value merely mentions one, and this is an error message, not
// a credential. Keys are
// never accepted on argv, so an empty one means the operator's
// OLD_SECRET_KEY/SECRET_KEY (or their _FILE) did not resolve.
var ErrRotationKeysMissing = errors.New("rotation: the outgoing and incoming keys are required")

// ErrSecretRotationKeysIdentical is returned when the outgoing and incoming
// keys are byte-equal: there is nothing to rotate, and running the pass would
// only re-randomise nonces while reporting a rotation that never happened.
var ErrSecretRotationKeysIdentical = errors.New("secret rotation: OLD_SECRET_KEY and SECRET_KEY are identical, nothing to rotate")

// ErrSecretRotationUnreadable is returned by Apply when a non-empty stored
// ciphertext opens under neither key. The whole transaction rolls back; the
// wrapped error names ONLY the user id and the column, never any plaintext,
// ciphertext or key material.
var ErrSecretRotationUnreadable = errors.New("secret rotation: a stored field opens under neither the old nor the new key")

// SecretRotationRow is one stored ciphertext pair; the database side of the
// pass is models.SecretRotationRow.
type SecretRotationRow = models.SecretRotationRow

// SecretRotationTransaction is what the pass reads and writes through inside
// its one transaction. Every method runs on the same tx so the classification
// of a row and the rewrite of that row see the same snapshot.
type SecretRotationTransaction interface {
	// LoadSecretRotationRows lists every user row holding at least one
	// non-empty encrypted field, in id order.
	LoadSecretRotationRows(ctx context.Context) ([]SecretRotationRow, error)
	// UpdateTOTPSecretCiphertext rewrites only users.totp_secret for one row.
	UpdateTOTPSecretCiphertext(ctx context.Context, userID uint, ciphertext string) error
	// UpdateWebhookURLCiphertext rewrites only users.webhook_url for one row.
	// It must leave the delivery mark and webhook_config_version alone: the
	// plaintext destination is unchanged by a re-encryption.
	UpdateWebhookURLCiphertext(ctx context.Context, userID uint, ciphertext string) error
}

// SecretRotationStore is the persistence SecretRotationService needs: a
// read-only listing for the inspection pass and a single-transaction runner
// for the apply pass. InTransaction commits only when fn returns nil and
// returns fn's error unchanged so the caller's sentinel survives errors.Is.
type SecretRotationStore interface {
	LoadSecretRotationRows(ctx context.Context) ([]SecretRotationRow, error)
	InTransaction(ctx context.Context, fn func(SecretRotationTransaction) error) error
}

// SecretRotationUnreadableField names one stored value that opens under
// neither key. Nothing about the value itself is recorded — only which row
// and which column, which is what an operator needs to find it and all the
// report may say.
type SecretRotationUnreadableField struct {
	UserID uint   `json:"user_id"`
	Column string `json:"column"`
}

// SecretRotationReport is what both passes print. It carries counts only:
// never a plaintext, a ciphertext, a key, or a key fingerprint.
//
// The `*_to_rotate` counts are fields that opened under the OLD key and are
// (dry-run: would be) re-encrypted under the new one. `*_legacy_upgraded`
// counts the subset that were in the deprecated pre-AAD format and move to
// the aad-bound format as part of the same write. `*_already_new` counts
// fields that already open under the NEW key and are left untouched, which is
// what makes a re-run idempotent. `unreadable_fields` counts non-empty fields
// that open under neither key — the dry run lists them by user id and column,
// the apply pass refuses and rolls back on the first one.
type SecretRotationReport struct {
	Schema                string                          `json:"schema"`
	Applied               bool                            `json:"applied"`
	TOTPToRotate          int                             `json:"totp_to_rotate"`
	TOTPLegacyUpgraded    int                             `json:"totp_legacy_upgraded"`
	TOTPAlreadyNew        int                             `json:"totp_already_new"`
	WebhookToRotate       int                             `json:"webhook_to_rotate"`
	WebhookLegacyUpgraded int                             `json:"webhook_legacy_upgraded"`
	WebhookAlreadyNew     int                             `json:"webhook_already_new"`
	UnreadableFields      int                             `json:"unreadable_fields"`
	Unreadable            []SecretRotationUnreadableField `json:"unreadable,omitempty"`
}

// SecretRotationService re-encrypts users.totp_secret and users.webhook_url
// from an outgoing SECRET_KEY to an incoming one so operators can rotate the
// application secret without breaking 2FA or silently disarming every owner's
// webhook reminder. It touches nothing else: calendar_feed_verifier_mac,
// app_state.calendar_feed_key_epoch, sessions and auth_session_version are
// untouched, so long-lived bearer feeds still revoke cleanly on the next
// server start under the new key.
//
// The service is pure with respect to storage: it works through
// SecretRotationStore and never opens a database itself. Both keys are held
// in memory for the lifetime of the service and never leave it.
type SecretRotationService struct {
	store  SecretRotationStore
	oldKey []byte
	newKey []byte
}

// NewSecretRotationService validates the key pair and returns the service.
// It refuses an empty key (ErrRotationKeysMissing) and an identical pair
// (ErrSecretRotationKeysIdentical) before anything is read from storage.
// Strength and placeholder checks are the caller's (cmd/ovumcy) job, applied
// to each key through the same resolver the server boots with.
func NewSecretRotationService(store SecretRotationStore, oldKey []byte, newKey []byte) (*SecretRotationService, error) {
	if len(oldKey) == 0 || len(newKey) == 0 {
		return nil, ErrRotationKeysMissing
	}
	if string(oldKey) == string(newKey) {
		return nil, ErrSecretRotationKeysIdentical
	}
	return &SecretRotationService{store: store, oldKey: oldKey, newKey: newKey}, nil
}

// Inspect is the read-only pass: it classifies every non-empty stored field
// under the two keys and returns the counts. Nothing is written, and an
// unreadable field is reported (by user id and column) rather than refused,
// because the point of this pass is to show the operator what --apply would
// trip over before it does.
func (service *SecretRotationService) Inspect(ctx context.Context) (SecretRotationReport, error) {
	return service.classifyStored(ctx, service.store.LoadSecretRotationRows, nil)
}

// Apply re-encrypts every field that opens under the old key, inside ONE
// transaction, skipping fields that already open under the new key and
// upgrading legacy pre-AAD ciphertexts to the aad-bound format as it goes.
// If any non-empty field opens under neither key the transaction is rolled
// back entirely — no row keeps a partially rotated state — and an error
// wrapping ErrSecretRotationUnreadable is returned, naming only the user id
// and column.
func (service *SecretRotationService) Apply(ctx context.Context) (SecretRotationReport, error) {
	var report SecretRotationReport
	err := service.store.InTransaction(ctx, func(transaction SecretRotationTransaction) error {
		var err error
		report, err = service.classifyStored(ctx, transaction.LoadSecretRotationRows, transaction)
		return err
	})
	if err != nil {
		return SecretRotationReport{}, err
	}
	return report, nil
}

// classifyStored is the pass both entry points share: it loads the stored
// fields through load and classifies each row, rewriting only when a
// transaction is present. Any error yields an empty report.
func (service *SecretRotationService) classifyStored(ctx context.Context, load func(context.Context) ([]SecretRotationRow, error), transaction SecretRotationTransaction) (SecretRotationReport, error) {
	rows, err := load(ctx)
	if err != nil {
		return SecretRotationReport{}, fmt.Errorf("secret rotation: load stored fields: %w", err)
	}

	report := SecretRotationReport{Schema: RotationReportSchema, Applied: transaction != nil}
	for _, row := range rows {
		if err := service.classifyRow(ctx, &report, row, transaction); err != nil {
			return SecretRotationReport{}, err
		}
	}
	return report, nil
}

// classifyRow accounts for one row's two fields on report. With a nil
// transaction it only counts (the inspection pass); with a transaction it
// also performs the rewrite and refuses on an unreadable field.
func (service *SecretRotationService) classifyRow(ctx context.Context, report *SecretRotationReport, row SecretRotationRow, transaction SecretRotationTransaction) error {
	if err := service.classifyField(ctx, report, row.ID, RotationColumnTOTP, row.TOTPSecret, aadForTOTPSecret(row.ID), transaction); err != nil {
		return err
	}
	return service.classifyField(ctx, report, row.ID, RotationColumnWebhook, row.WebhookURL, aadForWebhookURL(row.ID), transaction)
}

// classifyField classifies one field, counts it on report and — when a
// transaction is present — writes the re-encryption for the dispositions that
// need one. An unreadable field is counted in both passes; only the apply
// pass turns it into the refusing error.
func (service *SecretRotationService) classifyField(ctx context.Context, report *SecretRotationReport, userID uint, column string, stored string, aad []byte, transaction SecretRotationTransaction) error {
	if stored == "" {
		return nil
	}

	plaintext, disposition, legacy := openForRotation(stored, service.oldKey, service.newKey, aad)

	var counts *secretRotationColumnCounts
	switch column {
	case RotationColumnTOTP:
		counts = &secretRotationColumnCounts{toRotate: &report.TOTPToRotate, legacyUpgraded: &report.TOTPLegacyUpgraded, alreadyNew: &report.TOTPAlreadyNew}
	case RotationColumnWebhook:
		counts = &secretRotationColumnCounts{toRotate: &report.WebhookToRotate, legacyUpgraded: &report.WebhookLegacyUpgraded, alreadyNew: &report.WebhookAlreadyNew}
	// codecov:ignore:start -- defensive: the two columns are named by the
	// caller (classifyRow) from the constants above; no other column reaches here.
	default:
		return fmt.Errorf("secret rotation: unknown column %q for user_id=%d", column, userID)
	}
	// codecov:ignore:end

	if transaction != nil && needsRewrite(disposition) {
		if err := service.rewrite(ctx, transaction, userID, column, plaintext, aad); err != nil {
			return err
		}
	}

	switch disposition {
	case secretFieldAlreadyNew:
		*counts.alreadyNew++
	case secretFieldRotate, secretFieldUpgrade:
		*counts.toRotate++
		if legacy || disposition == secretFieldUpgrade {
			*counts.legacyUpgraded++
		}
	case secretFieldUnreadable:
		report.UnreadableFields++
		report.Unreadable = append(report.Unreadable, SecretRotationUnreadableField{UserID: userID, Column: column})
		if transaction != nil {
			return fmt.Errorf("%w: user_id=%d column=%s", ErrSecretRotationUnreadable, userID, column)
		}
	}
	return nil
}

// secretRotationColumnCounts points at the three counters one column of the
// report owns, so the disposition switch is written once rather than copied
// per column.
type secretRotationColumnCounts struct {
	toRotate       *int
	legacyUpgraded *int
	alreadyNew     *int
}

// rewrite seals plaintext under the new key with the row's aad and writes it
// to the one column being rotated. EncryptField fails only on an empty key or
// aad — neither is possible here — or a crypto/rand failure, which is exactly
// the case where stopping is right.
func (service *SecretRotationService) rewrite(ctx context.Context, transaction SecretRotationTransaction, userID uint, column string, plaintext string, aad []byte) error {
	// codecov:ignore:start -- defensive: EncryptField fails only on an empty
	// key or aad, and the constructor and the row id rule both out; only a
	// crypto/rand failure reaches this, which is exactly when stopping is right.
	ciphertext, err := security.EncryptField(plaintext, service.newKey, aad)
	if err != nil {
		return fmt.Errorf("secret rotation: encrypt %s for user_id=%d: %w", column, userID, err)
	}
	// codecov:ignore:end
	switch column {
	case RotationColumnTOTP:
		if err := transaction.UpdateTOTPSecretCiphertext(ctx, userID, ciphertext); err != nil {
			return fmt.Errorf("secret rotation: write %s for user_id=%d: %w", column, userID, err)
		}
	case RotationColumnWebhook:
		if err := transaction.UpdateWebhookURLCiphertext(ctx, userID, ciphertext); err != nil {
			return fmt.Errorf("secret rotation: write %s for user_id=%d: %w", column, userID, err)
		}
	}
	return nil
}

// secretFieldDisposition is what one stored ciphertext does under the pair of
// keys, decided before anything is written so the same decision serves the
// inspection and the apply pass.
type secretFieldDisposition int

const (
	// secretFieldUnreadable: opens under neither key. The zero value, so
	// a disposition nobody assigned fails closed.
	secretFieldUnreadable secretFieldDisposition = iota
	// secretFieldRotate: opens under the old key (the legacy flag says
	// whether through the no-AAD fallback). Re-encrypted under the new key.
	secretFieldRotate
	// secretFieldAlreadyNew: opens under the new key in the aad-bound format.
	// Left untouched — this is what makes a re-run idempotent.
	secretFieldAlreadyNew
	// secretFieldUpgrade: opens under the new key only through the legacy
	// no-AAD fallback — already under the new key, still in the deprecated
	// format, so it is re-sealed with aad.
	secretFieldUpgrade
)

func needsRewrite(disposition secretFieldDisposition) bool {
	return disposition == secretFieldRotate || disposition == secretFieldUpgrade
}

// openForRotation decides a stored ciphertext's disposition under the key
// pair. The new key is tried FIRST so a row an earlier run already rotated is
// recognised as done: the old key cannot open that row, so this order is the
// only one that tells it from an unreadable value. The legacy flag reports
// whether the value that opened was in the deprecated no-AAD format
// (security.DecryptField's fallback), which is what the `*_legacy_upgraded`
// counts record.
func openForRotation(stored string, oldKey []byte, newKey []byte, aad []byte) (plaintext string, disposition secretFieldDisposition, legacy bool) {
	if candidate, isLegacy, err := security.DecryptField(stored, newKey, aad); err == nil {
		if isLegacy {
			return candidate, secretFieldUpgrade, true
		}
		return candidate, secretFieldAlreadyNew, false
	}
	if candidate, isLegacy, err := security.DecryptField(stored, oldKey, aad); err == nil {
		return candidate, secretFieldRotate, isLegacy
	}
	return "", secretFieldUnreadable, false
}
