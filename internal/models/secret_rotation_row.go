package models

// SecretRotationRow is the read projection the `ovumcy rotate-secret` pass
// works from: the row id and the two columns encrypted at rest under
// SECRET_KEY, and nothing else. Both TOTPSecret and WebhookURL hold
// CIPHERTEXT — the rotation service opens them under the outgoing key and
// seals the same plaintext under the incoming one, aad-bound to ID.
//
// It is intentionally NOT models.User: LoadSettingsByID stays the single
// settings whitelist, and a whole-table re-encryption has no business
// selecting password hashes, feed verifiers or anyone's health data.
type SecretRotationRow struct {
	ID         uint   `gorm:"column:id"`
	TOTPSecret string `gorm:"column:totp_secret"`
	WebhookURL string `gorm:"column:webhook_url"`
}
