package services

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/security"
	"github.com/pquerna/otp/totp"
)

const (
	rotationOldKey = "outgoing-secret-key-0123456789abcdef"
	rotationNewKey = "incoming-secret-key-9876543210fedcba"
	rotationTOTP   = "JBSWY3DPEHPK3PXP"
	rotationURL    = "https://ntfy.example.io/ovumcy?token=tok_SECRET"
)

// memorySecretRotationStore is an in-memory SecretRotationStore. Its
// transaction runs the callback against a STAGING copy of the rows and only
// swaps it in on a nil return, so a refusal from the service provably leaves
// every row — including rows rewritten before the failing one — untouched,
// which is the property the real store gets from a database transaction.
type memorySecretRotationStore struct {
	rows          map[uint]SecretRotationRow
	transactions  int
	writes        int
	committed     bool
	rolledBack    bool
}

func newMemorySecretRotationStore(rows ...SecretRotationRow) *memorySecretRotationStore {
	store := &memorySecretRotationStore{rows: map[uint]SecretRotationRow{}}
	for _, row := range rows {
		store.rows[row.ID] = row
	}
	return store
}

func (store *memorySecretRotationStore) LoadSecretRotationRows(_ context.Context) ([]SecretRotationRow, error) {
	return store.snapshot(), nil
}

func (store *memorySecretRotationStore) InTransaction(_ context.Context, fn func(SecretRotationTransaction) error) error {
	store.transactions++
	staging := newMemorySecretRotationStoreFrom(store.snapshot())
	if err := fn(staging); err != nil {
		store.rolledBack = true
		return err
	}
	store.rows = staging.rows
	store.writes += staging.writes
	store.committed = true
	return nil
}

func newMemorySecretRotationStoreFrom(rows []SecretRotationRow) *memorySecretRotationStore {
	store := &memorySecretRotationStore{rows: map[uint]SecretRotationRow{}}
	for _, row := range rows {
		store.rows[row.ID] = row
	}
	return store
}

// snapshot returns the rows in id order — the order the real store promises.
func (store *memorySecretRotationStore) snapshot() []SecretRotationRow {
	ids := make([]int, 0, len(store.rows))
	for id := range store.rows {
		ids = append(ids, int(id))
	}
	sort.Ints(ids)
	rows := make([]SecretRotationRow, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, store.rows[uint(id)])
	}
	return rows
}

func (store *memorySecretRotationStore) UpdateTOTPSecretCiphertext(_ context.Context, userID uint, ciphertext string) error {
	row := store.rows[userID]
	row.TOTPSecret = ciphertext
	store.rows[userID] = row
	store.writes++
	return nil
}

func (store *memorySecretRotationStore) UpdateWebhookURLCiphertext(_ context.Context, userID uint, ciphertext string) error {
	row := store.rows[userID]
	row.WebhookURL = ciphertext
	store.rows[userID] = row
	store.writes++
	return nil
}

func (store *memorySecretRotationStore) row(userID uint) SecretRotationRow {
	return store.rows[userID]
}

func encryptRotationTOTP(t *testing.T, key []byte, userID uint) string {
	t.Helper()
	ciphertext, err := security.EncryptField(rotationTOTP, key, aadForTOTPSecret(userID))
	if err != nil {
		t.Fatalf("encrypt totp for %d: %v", userID, err)
	}
	return ciphertext
}

func encryptRotationWebhook(t *testing.T, key []byte, userID uint) string {
	t.Helper()
	ciphertext, err := security.EncryptField(rotationURL, key, aadForWebhookURL(userID))
	if err != nil {
		t.Fatalf("encrypt webhook for %d: %v", userID, err)
	}
	return ciphertext
}

// encryptRotationWebhook seals rotationURL exactly as SaveWebhookSettings
// would, aad-bound to userID.
func requireTOTPOpensUnder(t *testing.T, key []byte, userID uint, ciphertext string, wantOpen bool) {
	t.Helper()
	service := NewTOTPService(&stubTOTPUserRepo{}, key, nil)
	code, err := totp.GenerateCode(rotationTOTP, time.Now())
	if err != nil {
		t.Fatalf("generate code: %v", err)
	}
	valid, err := service.ValidateCode(context.Background(), userID, ciphertext, code)
	if wantOpen && (err != nil || !valid) {
		t.Fatalf("totp for user %d should open under this key, got valid=%t err=%v", userID, valid, err)
	}
	if !wantOpen && (err == nil || valid) {
		t.Fatalf("totp for user %d must NOT open under this key, got valid=%t err=%v", userID, valid, err)
	}
}

func requireWebhookOpensUnder(t *testing.T, key []byte, userID uint, ciphertext string, wantOpen bool) {
	t.Helper()
	service := NewWebhookSettingsService(nil, key)
	plaintext, err := service.DecryptWebhookURL(userID, ciphertext)
	if wantOpen && (err != nil || plaintext != rotationURL) {
		t.Fatalf("webhook for user %d should open to its endpoint under this key, got err=%v", userID, err)
	}
	if !wantOpen && err == nil {
		t.Fatalf("webhook for user %d must NOT open under this key, got %q", userID, plaintext)
	}
}

func TestNewSecretRotationServiceRefusesMissingOrIdenticalKeys(t *testing.T) {
	store := newMemorySecretRotationStore()
	cases := []struct {
		name   string
		oldKey string
		newKey string
		want   error
	}{
		{name: "empty old key", oldKey: "", newKey: rotationNewKey, want: ErrSecretRotationKeyMissing},
		{name: "empty new key", oldKey: rotationOldKey, newKey: "", want: ErrSecretRotationKeyMissing},
		{name: "both empty", oldKey: "", newKey: "", want: ErrSecretRotationKeyMissing},
		{name: "identical keys", oldKey: rotationOldKey, newKey: rotationOldKey, want: ErrSecretRotationKeysIdentical},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			service, err := NewSecretRotationService(store, []byte(testCase.oldKey), []byte(testCase.newKey))
			if !errors.Is(err, testCase.want) {
				t.Fatalf("NewSecretRotationService() err = %v, want %v", err, testCase.want)
			}
			if service != nil {
				t.Fatalf("expected no service on refusal, got %+v", service)
			}
			if store.transactions != 0 {
				t.Fatal("a key refusal must happen before any transaction is opened")
			}
		})
	}

	service, err := NewSecretRotationService(store, []byte(rotationOldKey), []byte(rotationNewKey))
	if err != nil {
		t.Fatalf("distinct keys: unexpected error %v", err)
	}
	if service == nil {
		t.Fatal("distinct keys: expected a service")
	}
}

func TestSecretRotationServiceInspectCountsAndWritesNothing(t *testing.T) {
	rows := []SecretRotationRow{
		{ID: 1, TOTPSecret: encryptRotationTOTP(t, []byte(rotationOldKey), 1), WebhookURL: encryptRotationWebhook(t, []byte(rotationOldKey), 1)},
		{ID: 2, TOTPSecret: encryptRotationTOTP(t, []byte(rotationNewKey), 2), WebhookURL: encryptRotationWebhook(t, []byte(rotationNewKey), 2)},
		{ID: 3, TOTPSecret: "", WebhookURL: encryptRotationWebhook(t, []byte(rotationOldKey), 3)},
		{ID: 4, TOTPSecret: "", WebhookURL: ""},
	}
	// Row 4 carries nothing: the real store never lists it, so drop it here too.
	store := newMemorySecretRotationStore(rows[0], rows[1], rows[2])
	before := store.snapshot()

	service, err := NewSecretRotationService(store, []byte(rotationOldKey), []byte(rotationNewKey))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	report, err := service.Inspect(context.Background())
	if err != nil {
		t.Fatalf("Inspect() error: %v", err)
	}

	if report.Schema != SecretRotationSchema || report.Applied {
		t.Fatalf("Inspect() report header = %+v, want schema %s and applied=false", report, SecretRotationSchema)
	}
	if report.TOTPToRotate != 1 || report.WebhookToRotate != 2 {
		t.Fatalf("to_rotate counts = totp %d webhook %d, want 1 and 2", report.TOTPToRotate, report.WebhookToRotate)
	}
	if report.TOTPAlreadyNew != 1 || report.WebhookAlreadyNew != 1 {
		t.Fatalf("already_new counts = totp %d webhook %d, want 1 and 1", report.TOTPAlreadyNew, report.WebhookAlreadyNew)
	}
	if report.TOTPLegacyUpgraded != 0 || report.WebhookLegacyUpgraded != 0 || report.UnreadableFields != 0 || len(report.Unreadable) != 0 {
		t.Fatalf("an all-readable inspection must report no legacy, no unreadable: %+v", report)
	}

	if store.transactions != 0 || store.writes != 0 {
		t.Fatalf("Inspect() opened %d transactions and made %d writes; it is read-only", store.transactions, store.writes)
	}
	after := store.snapshot()
	if len(after) != len(before) {
		t.Fatalf("row count changed: %d -> %d", len(before), len(after))
	}
	for index := range before {
		if before[index] != after[index] {
			t.Fatalf("row %d changed during Inspect(): %+v -> %+v", before[index].ID, before[index], after[index])
		}
	}
}

func TestSecretRotationServiceApplyReencryptsBothColumns(t *testing.T) {
	rows := []SecretRotationRow{
		{ID: 1, TOTPSecret: encryptRotationTOTP(t, []byte(rotationOldKey), 1), WebhookURL: encryptRotationWebhook(t, []byte(rotationOldKey), 1)},
		{ID: 2, TOTPSecret: encryptRotationTOTP(t, []byte(rotationOldKey), 2), WebhookURL: ""},
		{ID: 3, TOTPSecret: "", WebhookURL: encryptRotationWebhook(t, []byte(rotationOldKey), 3)},
	}
	store := newMemorySecretRotationStore(rows...)
	service, err := NewSecretRotationService(store, []byte(rotationOldKey), []byte(rotationNewKey))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	report, err := service.Apply(context.Background())
	if err != nil {
		t.Fatalf("Apply() error: %v", err)
	}

	if !report.Applied {
		t.Fatal("Apply() must report applied=true")
	}
	if report.TOTPToRotate != 2 || report.WebhookToRotate != 2 || report.TOTPAlreadyNew != 0 || report.WebhookAlreadyNew != 0 {
		t.Fatalf("Apply() counts = %+v, want 2 totp and 2 webhook rotated, nothing already new", report)
	}
	if store.transactions != 1 || !store.committed || store.rolledBack {
		t.Fatalf("Apply() must run in exactly one committed transaction: transactions=%d committed=%t rolledBack=%t", store.transactions, store.committed, store.rolledBack)
	}
	if store.writes != 4 {
		t.Fatalf("Apply() made %d column writes, want 4", store.writes)
	}

	// The owner's authenticator still verifies under the new key, and nothing
	// opens under the old one any more.
	for _, userID := range []uint{1, 2} {
		ciphertext := store.row(userID).TOTPSecret
		requireTOTPOpensUnder(t, []byte(rotationNewKey), userID, ciphertext, true)
		requireTOTPOpensUnder(t, []byte(rotationOldKey), userID, ciphertext, false)
		if ciphertext == rows[userID-1].TOTPSecret {
			t.Fatalf("totp ciphertext for user %d was not rewritten", userID)
		}
	}
	for _, userID := range []uint{1, 3} {
		ciphertext := store.row(userID).WebhookURL
		requireWebhookOpensUnder(t, []byte(rotationNewKey), userID, ciphertext, true)
		requireWebhookOpensUnder(t, []byte(rotationOldKey), userID, ciphertext, false)
	}
	if store.row(2).WebhookURL != "" || store.row(3).TOTPSecret != "" {
		t.Fatalf("empty fields must stay empty, got %+v", store.snapshot())
	}

	// No report surface carries the plaintext or the ciphertext.
	if rendered := fmt.Sprintf("%+v", report); strings.Contains(rendered, rotationTOTP) || strings.Contains(rendered, rotationURL) || strings.Contains(rendered, store.row(1).TOTPSecret) {
		t.Fatalf("report leaked a plaintext or ciphertext: %s", rendered)
	}
}

func TestSecretRotationServiceApplyUpgradesLegacyCiphertexts(t *testing.T) {
	// The golden pre-AAD TOTP ciphertext, sealed under legacyTOTPSecretKey with
	// nil aad (see totp_service_aad_test.go). Use that key as the OLD key so
	// the legacy fallback is what opens it.
	oldKey := []byte(legacyTOTPSecretKey)
	store := newMemorySecretRotationStore(
		SecretRotationRow{ID: uint(legacyTOTPOwnerID), TOTPSecret: legacyTOTPCiphertext, WebhookURL: ""},
	)
	service, err := NewSecretRotationService(store, oldKey, []byte(rotationNewKey))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	inspect, err := service.Inspect(context.Background())
	if err != nil {
		t.Fatalf("Inspect(): %v", err)
	}
	if inspect.TOTPToRotate != 1 || inspect.TOTPLegacyUpgraded != 1 {
		t.Fatalf("Inspect() = %+v, want one totp to rotate and one legacy upgrade", inspect)
	}

	report, err := service.Apply(context.Background())
	if err != nil {
		t.Fatalf("Apply(): %v", err)
	}
	if report.TOTPToRotate != 1 || report.TOTPLegacyUpgraded != 1 {
		t.Fatalf("Apply() = %+v, want one totp to rotate and one legacy upgrade", report)
	}

	rotated := store.row(uint(legacyTOTPOwnerID)).TOTPSecret
	plaintext, isLegacy, err := security.DecryptField(rotated, []byte(rotationNewKey), aadForTOTPSecret(uint(legacyTOTPOwnerID)))
	if err != nil || isLegacy || plaintext != legacyTOTPRawSecret {
		t.Fatalf("rotated ciphertext must open aad-bound under the new key, got legacy=%t err=%v", isLegacy, err)
	}
	// AAD-bound means a swap into another row fails to open.
	if _, _, err := security.DecryptField(rotated, []byte(rotationNewKey), aadForTOTPSecret(uint(legacyTOTPOwnerID)+1)); err == nil {
		t.Fatal("rotated ciphertext must not open under another user's aad")
	}
}

func TestSecretRotationServiceApplyReupgradesALegacyCiphertextUnderTheNewKey(t *testing.T) {
	// A row already keyed by the NEW key but still in the deprecated no-AAD
	// format (a pre-AAD build wrote it under what is now the incoming key):
	// nothing to carry across keys, but the pass still moves it to the
	// aad-bound format. The golden legacy ciphertext is sealed under
	// legacyTOTPSecretKey, so that key plays the incoming one here.
	newKey := []byte(legacyTOTPSecretKey)
	store := newMemorySecretRotationStore(SecretRotationRow{ID: uint(legacyTOTPOwnerID), TOTPSecret: legacyTOTPCiphertext})
	service, err := NewSecretRotationService(store, []byte(rotationOldKey), newKey)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	inspect, err := service.Inspect(context.Background())
	if err != nil {
		t.Fatalf("Inspect(): %v", err)
	}
	if inspect.TOTPToRotate != 1 || inspect.TOTPLegacyUpgraded != 1 || inspect.TOTPAlreadyNew != 0 {
		t.Fatalf("Inspect() = %+v, want one totp legacy upgrade, none already new", inspect)
	}
	if _, isLegacy, err := security.DecryptField(store.row(uint(legacyTOTPOwnerID)).TOTPSecret, newKey, aadForTOTPSecret(uint(legacyTOTPOwnerID))); err != nil || !isLegacy {
		t.Fatalf("Inspect() must leave the legacy ciphertext as it was, got legacy=%t err=%v", isLegacy, err)
	}

	if _, err := service.Apply(context.Background()); err != nil {
		t.Fatalf("Apply(): %v", err)
	}
	rotated := store.row(uint(legacyTOTPOwnerID)).TOTPSecret
	if plaintext, isLegacy, err := security.DecryptField(rotated, newKey, aadForTOTPSecret(uint(legacyTOTPOwnerID))); err != nil || isLegacy || plaintext != legacyTOTPRawSecret {
		t.Fatalf("Apply() must leave the totp secret aad-bound under the new key, got legacy=%t err=%v", isLegacy, err)
	}
}

func TestSecretRotationServiceApplyIsIdempotent(t *testing.T) {
	store := newMemorySecretRotationStore(
		SecretRotationRow{ID: 1, TOTPSecret: encryptRotationTOTP(t, []byte(rotationOldKey), 1), WebhookURL: encryptRotationWebhook(t, []byte(rotationOldKey), 1)},
	)
	service, err := NewSecretRotationService(store, []byte(rotationOldKey), []byte(rotationNewKey))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	if _, err := service.Apply(context.Background()); err != nil {
		t.Fatalf("first Apply(): %v", err)
	}
	first := store.row(1)

	// The same invocation an operator re-runs after a interrupted shell, or a
	// scheduled job that fires twice: every field now opens under the new
	// key, so nothing is rewritten and the counts say so.
	inspect, err := service.Inspect(context.Background())
	if err != nil {
		t.Fatalf("Inspect() after Apply(): %v", err)
	}
	if inspect.TOTPToRotate != 0 || inspect.WebhookToRotate != 0 || inspect.TOTPAlreadyNew != 1 || inspect.WebhookAlreadyNew != 1 || inspect.TOTPLegacyUpgraded != 0 || inspect.WebhookLegacyUpgraded != 0 {
		t.Fatalf("post-Apply Inspect() = %+v, want everything already new", inspect)
	}

	writesBefore := store.writes
	report, err := service.Apply(context.Background())
	if err != nil {
		t.Fatalf("second Apply(): %v", err)
	}
	if report.TOTPToRotate != 0 || report.WebhookToRotate != 0 || report.TOTPAlreadyNew != 1 || report.WebhookAlreadyNew != 1 {
		t.Fatalf("second Apply() = %+v, want everything already new", report)
	}
	if store.writes != writesBefore {
		t.Fatalf("second Apply() made %d writes; an idempotent re-run must make none", store.writes-writesBefore)
	}
	if second := store.row(1); second != first {
		t.Fatalf("second Apply() changed the row: %+v -> %+v", first, second)
	}
}

func TestSecretRotationServiceRollsBackCompletelyOnAnUnreadableRow(t *testing.T) {
	rows := []SecretRotationRow{
		{ID: 1, TOTPSecret: encryptRotationTOTP(t, []byte(rotationOldKey), 1), WebhookURL: encryptRotationWebhook(t, []byte(rotationOldKey), 1)},
		{ID: 2, TOTPSecret: encryptRotationTOTP(t, []byte(rotationOldKey), 2), WebhookURL: encryptRotationWebhook(t, []byte(rotationOldKey), 2)},
		{ID: 3, TOTPSecret: encryptRotationTOTP(t, []byte(rotationOldKey), 3), WebhookURL: "not-a-ciphertext"},
	}
	store := newMemorySecretRotationStore(rows...)
	before := store.snapshot()
	service, err := NewSecretRotationService(store, []byte(rotationOldKey), []byte(rotationNewKey))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	// The inspection pass reports the row instead of refusing: this is how
	// the operator learns what --apply will trip over.
	inspect, err := service.Inspect(context.Background())
	if err != nil {
		t.Fatalf("Inspect() must not fail on an unreadable field: %v", err)
	}
	if inspect.UnreadableFields != 1 || len(inspect.Unreadable) != 1 {
		t.Fatalf("Inspect() unreadable = %+v, want exactly one named field", inspect.Unreadable)
	}
	if inspect.Unreadable[0].UserID != 3 || inspect.Unreadable[0].Column != SecretRotationColumnWebhookURL {
		t.Fatalf("Inspect() named %+v, want user 3 webhook_url", inspect.Unreadable[0])
	}
	if inspect.WebhookToRotate != 2 {
		t.Fatalf("Inspect() webhook_to_rotate = %d, want 2 (the unreadable row is not a rotation)", inspect.WebhookToRotate)
	}

	report, err := service.Apply(context.Background())
	if !errors.Is(err, ErrSecretRotationUnreadable) {
		t.Fatalf("Apply() err = %v, want ErrSecretRotationUnreadable", err)
	}
	if !strings.Contains(err.Error(), "user_id=3") || !strings.Contains(err.Error(), SecretRotationColumnWebhookURL) {
		t.Fatalf("Apply() error must name the user id and column, got %q", err.Error())
	}
	for _, secret := range []string{rotationTOTP, rotationURL, "not-a-ciphertext", rotationOldKey, rotationNewKey} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("Apply() error leaked %q: %s", secret, err.Error())
		}
	}
	if report.Applied {
		t.Fatal("a refused Apply() must not report applied=true")
	}
	if !store.rolledBack || store.committed {
		t.Fatalf("Apply() must roll back on an unreadable row: committed=%t rolledBack=%t", store.committed, store.rolledBack)
	}
	after := store.snapshot()
	for index := range before {
		if before[index] != after[index] {
			t.Fatalf("row %d was left re-encrypted by a rolled-back pass: %+v -> %+v", before[index].ID, before[index], after[index])
		}
	}

	// What a rollback preserves: the rows that DO open still open under the
	// old key, so the operator can fix the bad row and re-run.
	requireTOTPOpensUnder(t, []byte(rotationOldKey), 1, store.row(1).TOTPSecret, true)
	requireTOTPOpensUnder(t, []byte(rotationNewKey), 1, store.row(1).TOTPSecret, false)
}

func TestSecretRotationServiceRollsBackWhenACiphertextBelongsToAnotherRow(t *testing.T) {
	// A ciphertext swapped into the wrong row (the attack aad binding exists
	// to close) opens under the right key but the wrong aad, and the legacy
	// fallback does not reach it either: unreadable, and the pass refuses.
	store := newMemorySecretRotationStore(
		SecretRotationRow{ID: 1, TOTPSecret: "", WebhookURL: ""},
		SecretRotationRow{ID: 2, TOTPSecret: encryptRotationTOTP(t, []byte(rotationOldKey), 1), WebhookURL: ""},
	)
	service, err := NewSecretRotationService(store, []byte(rotationOldKey), []byte(rotationNewKey))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	_, err = service.Apply(context.Background())
	if !errors.Is(err, ErrSecretRotationUnreadable) || !strings.Contains(err.Error(), "user_id=2") || !strings.Contains(err.Error(), SecretRotationColumnTOTPSecret) {
		t.Fatalf("a swapped ciphertext must be refused naming user 2 totp_secret, got %v", err)
	}
	if !store.rolledBack || store.committed {
		t.Fatalf("swapped ciphertext: committed=%t rolledBack=%t", store.committed, store.rolledBack)
	}
}

func TestSecretRotationServicePropagatesAStoreFailure(t *testing.T) {
	store := &failingSecretRotationStore{err: errors.New("disk on fire")}
	service, err := NewSecretRotationService(store, []byte(rotationOldKey), []byte(rotationNewKey))
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	if _, err := service.Inspect(context.Background()); err == nil || !strings.Contains(err.Error(), "disk on fire") {
		t.Fatalf("Inspect() must surface the store error, got %v", err)
	}
	if _, err := service.Apply(context.Background()); err == nil || !strings.Contains(err.Error(), "disk on fire") {
		t.Fatalf("Apply() must surface the store error, got %v", err)
	}
}

type failingSecretRotationStore struct{ err error }

func (store *failingSecretRotationStore) LoadSecretRotationRows(context.Context) ([]SecretRotationRow, error) {
	return nil, store.err
}

func (store *failingSecretRotationStore) InTransaction(_ context.Context, fn func(SecretRotationTransaction) error) error {
	return fn(&failingSecretRotationTransaction{err: store.err})
}

type failingSecretRotationTransaction struct{ err error }

func (transaction *failingSecretRotationTransaction) LoadSecretRotationRows(context.Context) ([]SecretRotationRow, error) {
	return nil, transaction.err
}

func (transaction *failingSecretRotationTransaction) UpdateTOTPSecretCiphertext(context.Context, uint, string) error {
	return transaction.err
}

func (transaction *failingSecretRotationTransaction) UpdateWebhookURLCiphertext(context.Context, uint, string) error {
	return transaction.err
}

// writeFailingSecretRotationStore loads rows normally but fails every write,
// so the error a persistence layer returns mid-pass reaches the operator with
// the row and column it concerns — and the pass reports a refusal, never an
// applied rotation.
type writeFailingSecretRotationStore struct {
	*memorySecretRotationStore
	failColumn string
	err        error
}

func (store *writeFailingSecretRotationStore) InTransaction(ctx context.Context, fn func(SecretRotationTransaction) error) error {
	return store.memorySecretRotationStore.InTransaction(ctx, func(transaction SecretRotationTransaction) error {
		return fn(&writeFailingSecretRotationTransaction{SecretRotationTransaction: transaction, failColumn: store.failColumn, err: store.err})
	})
}

type writeFailingSecretRotationTransaction struct {
	SecretRotationTransaction
	failColumn string
	err        error
}

func (transaction *writeFailingSecretRotationTransaction) UpdateTOTPSecretCiphertext(_ context.Context, userID uint, _ string) error {
	if transaction.failColumn == SecretRotationColumnTOTPSecret {
		return transaction.err
	}
	return transaction.SecretRotationTransaction.UpdateTOTPSecretCiphertext(context.Background(), userID, "unused-totp")
}

func (transaction *writeFailingSecretRotationTransaction) UpdateWebhookURLCiphertext(_ context.Context, userID uint, _ string) error {
	if transaction.failColumn == SecretRotationColumnWebhookURL {
		return transaction.err
	}
	return transaction.SecretRotationTransaction.UpdateWebhookURLCiphertext(context.Background(), userID, "unused-webhook")
}

func TestSecretRotationServiceApplySurfacesAWriteFailurePerColumn(t *testing.T) {
	for _, column := range []string{SecretRotationColumnTOTPSecret, SecretRotationColumnWebhookURL} {
		t.Run(column, func(t *testing.T) {
			memory := newMemorySecretRotationStore(SecretRotationRow{
				ID:         1,
				TOTPSecret: encryptRotationTOTP(t, []byte(rotationOldKey), 1),
				WebhookURL: encryptRotationWebhook(t, []byte(rotationOldKey), 1),
			})
			store := &writeFailingSecretRotationStore{memorySecretRotationStore: memory, failColumn: column, err: errors.New("disk on fire")}
			service, err := NewSecretRotationService(store, []byte(rotationOldKey), []byte(rotationNewKey))
			if err != nil {
				t.Fatalf("new service: %v", err)
			}

			report, err := service.Apply(context.Background())
			if !errors.Is(err, store.err) {
				t.Fatalf("Apply() err = %v, want the store's write error", err)
			}
			for _, want := range []string{column, "user_id=1"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("Apply() error %q must name %q", err.Error(), want)
				}
			}
			if report.Applied {
				t.Fatal("a failed Apply() must not report applied=true")
			}
			if !store.rolledBack || store.committed {
				t.Fatalf("a write failure must roll back: committed=%t rolledBack=%t", store.committed, store.rolledBack)
			}
		})
	}
}
