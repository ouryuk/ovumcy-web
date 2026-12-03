package bootstrap

import (
	"context"

	"github.com/ovumcy/ovumcy-web/internal/models"
	"github.com/ovumcy/ovumcy-web/internal/services"
	"gorm.io/gorm"
)

// BuildSecretRotationStore is the one way `ovumcy rotate-secret` reaches the
// users table: a services.SecretRotationStore over the migrated database
// handle. It lives here rather than in internal/db because the store's
// transaction callback is typed with the service's own interface, and the
// repository package does not import services — bootstrap is the layer that
// already holds both.
//
// The store writes exactly one column per call and never auth_session_version,
// totp_enabled, totp_last_used_step, webhook_config_version or the delivery
// mark: a re-encryption of the SAME plaintext changes no security posture and
// no destination, so the mark "a delivery to this endpoint was accepted"
// stays true and every session keeps working. The calendar-feed columns are
// not touched at all — those invalidate on rotation by design. No repository
// set or restore fence is built: the pass changes no feed access, so there is
// nothing for the fence to record.
func BuildSecretRotationStore(database *gorm.DB) services.SecretRotationStore {
	return &secretRotationStore{database: database}
}

type secretRotationStore struct {
	database *gorm.DB
}

// secretRotationTransaction is the transaction-bound implementation the
// rotation service writes through; every method runs on the one tx so the
// service's reads and writes see the same snapshot.
type secretRotationTransaction struct {
	tx *gorm.DB
}

// nonEmptyEncryptedRowsFilter selects the rows that carry at least one non-empty
// encrypted field. Empty and NULL values are skipped rather than rotated:
// both columns store "nothing configured" as empty, and there is no
// plaintext to carry across.
// #nosec G101 -- a SQL predicate over two column names, not a credential; the names are the users table's own.
const nonEmptyEncryptedRowsFilter = "(totp_secret IS NOT NULL AND totp_secret <> '') OR (webhook_url IS NOT NULL AND webhook_url <> '')"

// LoadSecretRotationRows lists the rows with at least one stored ciphertext,
// in id order, outside any transaction (the read-only inspection pass).
func (store *secretRotationStore) LoadSecretRotationRows(ctx context.Context) ([]services.SecretRotationRow, error) {
	return loadSecretRotationRows(store.database.WithContext(ctx))
}

// InTransaction runs fn against a transaction-bound reader/writer and commits
// when fn returns nil; any error from fn rolls back the whole pass and is
// returned unchanged, so the caller's sentinel survives errors.Is.
func (store *secretRotationStore) InTransaction(ctx context.Context, fn func(services.SecretRotationTransaction) error) error {
	return store.database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(&secretRotationTransaction{tx: tx})
	})
}

func loadSecretRotationRows(runner *gorm.DB) ([]models.SecretRotationRow, error) {
	var rows []models.SecretRotationRow
	err := runner.Model(&models.User{}).
		Select("id", "totp_secret", "webhook_url").
		Where(nonEmptyEncryptedRowsFilter).
		Order("id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// LoadSecretRotationRows lists the rows inside the transaction.
func (transaction *secretRotationTransaction) LoadSecretRotationRows(ctx context.Context) ([]services.SecretRotationRow, error) {
	return loadSecretRotationRows(transaction.tx.WithContext(ctx))
}

// UpdateTOTPSecretCiphertext rewrites only users.totp_secret.
func (transaction *secretRotationTransaction) UpdateTOTPSecretCiphertext(ctx context.Context, userID uint, ciphertext string) error {
	return transaction.tx.WithContext(ctx).Model(&models.User{}).
		Where("id = ?", userID).
		UpdateColumn("totp_secret", ciphertext).Error
}

// UpdateWebhookURLCiphertext rewrites only users.webhook_url. The delivery mark
// and webhook_config_version deliberately stay: the plaintext destination is
// unchanged by a re-encryption, so the ledger still describes the endpoint it
// did before.
func (transaction *secretRotationTransaction) UpdateWebhookURLCiphertext(ctx context.Context, userID uint, ciphertext string) error {
	return transaction.tx.WithContext(ctx).Model(&models.User{}).
		Where("id = ?", userID).
		UpdateColumn("webhook_url", ciphertext).Error
}
