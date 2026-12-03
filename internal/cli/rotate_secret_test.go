package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/db"
	"github.com/ovumcy/ovumcy-web/internal/models"
	"github.com/ovumcy/ovumcy-web/internal/security"
	"github.com/ovumcy/ovumcy-web/internal/services"
	"github.com/pquerna/otp/totp"
	"gorm.io/gorm"
)

const (
	rotateCLIOldKey  = "outgoing-secret-key-0123456789abcdef"
	rotateCLINewKey  = "incoming-secret-key-9876543210fedcba"
	rotateCLITOTP    = "JBSWY3DPEHPK3PXP"
	rotateCLIWebhook = "https://ntfy.example.io/ovumcy?token=tok_SECRET"
)

func TestParseRotateSecretArgs(t *testing.T) {
	cases := []struct {
		name      string
		args      []string
		wantApply bool
		wantJSON  bool
		wantUsage bool
	}{
		{name: "no flags is a read-only inspection", args: nil},
		{name: "apply", args: []string{"--apply"}, wantApply: true},
		{name: "json", args: []string{"--json"}, wantJSON: true},
		{name: "apply and json in either order", args: []string{"--json", "--apply"}, wantApply: true, wantJSON: true},
		{name: "blank arguments are ignored", args: []string{" ", ""}},
		{name: "a key on argv is refused", args: []string{"--old-key", rotateCLIOldKey}, wantUsage: true},
		{name: "a positional is refused", args: []string{"apply"}, wantUsage: true},
		{name: "an unknown flag is refused", args: []string{"--dry-run"}, wantUsage: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			opts, err := parseRotateSecretArgs(testCase.args)
			if testCase.wantUsage {
				if err == nil || err.Error() != rotateSecretUsage {
					t.Fatalf("parseRotateSecretArgs(%q) err = %v, want the usage string", testCase.args, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseRotateSecretArgs(%q) unexpected error: %v", testCase.args, err)
			}
			if opts.apply != testCase.wantApply || opts.json != testCase.wantJSON {
				t.Fatalf("parseRotateSecretArgs(%q) = %+v, want apply=%t json=%t", testCase.args, opts, testCase.wantApply, testCase.wantJSON)
			}
		})
	}

	if strings.Contains(rotateSecretUsage, rotateCLIOldKey) || strings.Contains(rotateSecretUsage, rotateCLINewKey) {
		t.Fatal("the usage string must never carry a key")
	}
	for _, name := range []string{"OLD_SECRET_KEY", "OLD_SECRET_KEY_FILE", "SECRET_KEY", "SECRET_KEY_FILE", "--apply", "--json"} {
		if !strings.Contains(rotateSecretUsage, name) {
			t.Fatalf("usage string must name %s: %q", name, rotateSecretUsage)
		}
	}
}

func TestRunRotateSecretCommandRejectsKeysBeforeOpeningTheDatabase(t *testing.T) {
	// A config that would fail loudly if the database were ever opened: the
	// key refusals below must return before that happens.
	untouched := db.Config{Driver: "no-such-driver"}
	cases := []struct {
		name    string
		oldKey  string
		newKey  string
		want    error
		wantMsg string
	}{
		{name: "empty old key", oldKey: "", newKey: rotateCLINewKey, want: services.ErrSecretRotationKeyMissing, wantMsg: "OLD_SECRET_KEY is required"},
		{name: "empty new key", oldKey: rotateCLIOldKey, newKey: "", want: services.ErrSecretRotationKeyMissing, wantMsg: "SECRET_KEY is required"},
		{name: "identical keys", oldKey: rotateCLIOldKey, newKey: rotateCLIOldKey, want: services.ErrSecretRotationKeysIdentical},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var output bytes.Buffer
			err := runRotateSecretCommand(untouched, []byte(testCase.oldKey), []byte(testCase.newKey), nil, &output)
			if !errors.Is(err, testCase.want) {
				t.Fatalf("runRotateSecretCommand() err = %v, want %v", err, testCase.want)
			}
			if testCase.wantMsg != "" && !strings.Contains(err.Error(), testCase.wantMsg) {
				t.Fatalf("error %q must name %q", err.Error(), testCase.wantMsg)
			}
			if strings.Contains(err.Error(), rotateCLIOldKey) || strings.Contains(err.Error(), rotateCLINewKey) {
				t.Fatalf("error leaked a key: %q", err.Error())
			}
			if strings.Contains(err.Error(), "no-such-driver") || strings.Contains(err.Error(), "unsupported DB_DRIVER") {
				t.Fatal("the key refusal must happen before the database config is touched")
			}
			if output.Len() != 0 {
				t.Fatalf("a refused invocation must print nothing, got %q", output.String())
			}
		})
	}
}

func TestRunRotateSecretCommandRejectsUnknownArgsBeforeOpeningTheDatabase(t *testing.T) {
	var output bytes.Buffer
	err := runRotateSecretCommand(db.Config{Driver: "no-such-driver"}, []byte(rotateCLIOldKey), []byte(rotateCLINewKey), []string{"--old-key", "x"}, &output)
	if err == nil || err.Error() != rotateSecretUsage {
		t.Fatalf("expected the usage error before any database work, got %v", err)
	}
}

func TestRunRotateSecretCommandPublicEntrySurfacesTheDatabaseError(t *testing.T) {
	// RunRotateSecretCommand is the signature cmd/ovumcy dispatches to. Its
	// happy path writes to the real stdout, so what is pinned here is that it
	// reaches the database and surfaces the failure an operator must see.
	err := RunRotateSecretCommand(db.Config{Driver: "no-such-driver"}, rotateCLIOldKey, rotateCLINewKey, nil)
	if err == nil || !strings.Contains(err.Error(), "unsupported DB_DRIVER") {
		t.Fatalf("expected the driver error to surface, got %v", err)
	}
}

// rotateCLIFixture is one seeded SQLite database and the helpers its rows
// need. Going through db.OpenDatabase (migrations applied) and the real gorm
// store is the point: these cases cover bootstrap.BuildSecretRotationStore,
// including that the whole pass really runs in one transaction.
type rotateCLIFixture struct {
	databasePath string
	config       db.Config
}

func newRotateCLIFixture(t *testing.T) *rotateCLIFixture {
	t.Helper()
	databasePath := createCLIUsersDatabase(t)
	return &rotateCLIFixture{databasePath: databasePath, config: db.Config{Driver: db.DriverSQLite, SQLitePath: databasePath}}
}

// seedExtras are the non-secret columns a case wants pinned on a seeded row so
// it can prove the pass leaves them alone.
type seedExtras struct {
	authSessionVersion      int
	calendarFeedVerifierMAC string
}

// seed writes one owner with the given stored fields, straight through the
// model so the ciphertexts land exactly as a prior build would have left them.
func (fixture *rotateCLIFixture) seed(t *testing.T, email string, totpCiphertext string, webhookCiphertext string, extras seedExtras) models.User {
	t.Helper()
	user := createCLIUsersUser(t, fixture.databasePath, email, "Rotate Owner", models.RoleOwner, true, time.Now().UTC())
	database := fixture.open(t)
	if err := database.Model(&models.User{}).Where("id = ?", user.ID).Updates(map[string]any{
		"totp_secret":                totpCiphertext,
		"totp_enabled":               totpCiphertext != "",
		"webhook_url":                webhookCiphertext,
		"auth_session_version":       extras.authSessionVersion,
		"calendar_feed_verifier_mac": extras.calendarFeedVerifierMAC,
	}).Error; err != nil {
		t.Fatalf("seed fields for %s: %v", email, err)
	}
	return fixture.read(t, user.ID)
}

func (fixture *rotateCLIFixture) open(t *testing.T) *gorm.DB {
	t.Helper()
	database, err := db.OpenDatabase(fixture.config)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("open sql db: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return database
}

func (fixture *rotateCLIFixture) read(t *testing.T, userID uint) models.User {
	t.Helper()
	var user models.User
	if err := fixture.open(t).First(&user, userID).Error; err != nil {
		t.Fatalf("read user %d: %v", userID, err)
	}
	return user
}

func (fixture *rotateCLIFixture) run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var output bytes.Buffer
	err := runRotateSecretCommand(fixture.config, []byte(rotateCLIOldKey), []byte(rotateCLINewKey), args, &output)
	return output.String(), err
}

func rotateCLIEncrypt(t *testing.T, plaintext string, key string, userID uint, purpose string) string {
	t.Helper()
	aad := []byte(fmt.Sprintf("ovumcy.field.%s:%d", purpose, userID))
	ciphertext, err := security.EncryptField(plaintext, []byte(key), aad)
	if err != nil {
		t.Fatalf("encrypt %s for %d: %v", purpose, userID, err)
	}
	return ciphertext
}

// rotateCLINoopTOTPRepo lets TOTPService.ValidateCode run against a stored
// ciphertext without a repository: the claim always succeeds.
type rotateCLINoopTOTPRepo struct{}

func (*rotateCLINoopTOTPRepo) UpdateTOTPFieldsAndRevokeSessions(context.Context, uint, string, bool) error {
	return nil
}
func (*rotateCLINoopTOTPRepo) UpdateTOTPSecretCiphertext(context.Context, uint, string) error { return nil }
func (*rotateCLINoopTOTPRepo) ClaimTOTPStep(context.Context, uint, int64) (bool, error) { return true, nil }

func requireRotateCLITOTPVerifiesUnder(t *testing.T, key string, user models.User, wantVerify bool) {
	t.Helper()
	service := services.NewTOTPService(&rotateCLINoopTOTPRepo{}, []byte(key), nil)
	code, err := totp.GenerateCode(rotateCLITOTP, time.Now())
	if err != nil {
		t.Fatalf("generate code: %v", err)
	}
	valid, err := service.ValidateCode(context.Background(), user.ID, user.TOTPSecret, code)
	if wantVerify && (err != nil || !valid) {
		t.Fatalf("user %d: a valid code must verify under this key, got valid=%t err=%v", user.ID, valid, err)
	}
	if !wantVerify && (err == nil || valid) {
		t.Fatalf("user %d: the stored secret must NOT open under this key, got valid=%t err=%v", user.ID, valid, err)
	}
}

func requireRotateCLIWebhookOpensUnder(t *testing.T, key string, user models.User, wantOpen bool) {
	t.Helper()
	service := services.NewWebhookSettingsService(nil, []byte(key))
	plaintext, err := service.DecryptWebhookURL(user.ID, user.WebhookURL)
	if wantOpen && (err != nil || plaintext != rotateCLIWebhook) {
		t.Fatalf("user %d: the stored webhook must open to its endpoint under this key, got err=%v", user.ID, err)
	}
	if !wantOpen && err == nil {
		t.Fatalf("user %d: the stored webhook must NOT open under this key, got %q", user.ID, plaintext)
	}
}

func TestRunRotateSecretCommandDryRunInspectsAndWritesNothing(t *testing.T) {
	fixture := newRotateCLIFixture(t)
	underOld := fixture.seed(t, "old@example.com",
		rotateCLIEncrypt(t, rotateCLITOTP, rotateCLIOldKey, 1, "totp_secret"),
		rotateCLIEncrypt(t, rotateCLIWebhook, rotateCLIOldKey, 1, "webhook_url"), seedExtras{})
	underNew := fixture.seed(t, "new@example.com",
		rotateCLIEncrypt(t, rotateCLITOTP, rotateCLINewKey, 2, "totp_secret"),
		rotateCLIEncrypt(t, rotateCLIWebhook, rotateCLINewKey, 2, "webhook_url"), seedExtras{})
	plain := fixture.seed(t, "plain@example.com", "", "", seedExtras{})
	before := []models.User{underOld, underNew, plain}

	output, err := fixture.run(t)
	if err != nil {
		t.Fatalf("dry run returned error: %v\n%s", err, output)
	}

	for _, want := range []string{
		"SECRET_KEY rotation inspection (read-only",
		"totp secrets to rotate:            1",
		"totp legacy (pre-AAD) upgraded:    0",
		"totp already under new key:        1",
		"webhook urls to rotate:            1",
		"webhook legacy (pre-AAD) upgraded: 0",
		"webhook already under new key:     1",
		"unreadable fields:                 0",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("dry-run output missing %q:\n%s", want, output)
		}
	}
	for _, secret := range []string{rotateCLITOTP, rotateCLIWebhook, underOld.TOTPSecret, underOld.WebhookURL, rotateCLIOldKey, rotateCLINewKey} {
		if strings.Contains(output, secret) {
			t.Fatalf("dry-run output leaked %q:\n%s", secret, output)
		}
	}

	for _, row := range before {
		after := fixture.read(t, row.ID)
		if after.TOTPSecret != row.TOTPSecret || after.WebhookURL != row.WebhookURL {
			t.Fatalf("dry run rewrote user %d: %+v -> %+v", row.ID, row, after)
		}
	}
}

func TestRunRotateSecretCommandDryRunJSONCarriesTheSchemaAndCounts(t *testing.T) {
	fixture := newRotateCLIFixture(t)
	stored := fixture.seed(t, "old@example.com",
		rotateCLIEncrypt(t, rotateCLITOTP, rotateCLIOldKey, 1, "totp_secret"),
		rotateCLIEncrypt(t, rotateCLIWebhook, rotateCLIOldKey, 1, "webhook_url"), seedExtras{})

	output, err := fixture.run(t, "--json")
	if err != nil {
		t.Fatalf("dry run --json returned error: %v\n%s", err, output)
	}

	var document struct {
		Schema                string `json:"schema"`
		Applied               bool   `json:"applied"`
		TOTPToRotate          int    `json:"totp_to_rotate"`
		TOTPLegacyUpgraded    int    `json:"totp_legacy_upgraded"`
		TOTPAlreadyNew        int    `json:"totp_already_new"`
		WebhookToRotate       int    `json:"webhook_to_rotate"`
		WebhookLegacyUpgraded int    `json:"webhook_legacy_upgraded"`
		WebhookAlreadyNew     int    `json:"webhook_already_new"`
		UnreadableFields      int    `json:"unreadable_fields"`
	}
	if err := json.Unmarshal([]byte(output), &document); err != nil {
		t.Fatalf("--json output is not JSON: %v\n%s", err, output)
	}
	if document.Schema != "ovumcy-rotate-secret/v1" {
		t.Fatalf("schema = %q, want ovumcy-rotate-secret/v1", document.Schema)
	}
	if document.Applied || document.TOTPToRotate != 1 || document.TOTPLegacyUpgraded != 0 || document.TOTPAlreadyNew != 0 ||
		document.WebhookToRotate != 1 || document.WebhookLegacyUpgraded != 0 || document.WebhookAlreadyNew != 0 || document.UnreadableFields != 0 {
		t.Fatalf("unexpected document: %+v", document)
	}
	for _, secret := range []string{rotateCLITOTP, rotateCLIWebhook, rotateCLIOldKey, rotateCLINewKey, stored.TOTPSecret} {
		if strings.Contains(output, secret) {
			t.Fatalf("--json output leaked %q:\n%s", secret, output)
		}
	}
}

func TestRunRotateSecretCommandDryRunNamesUnreadableFieldsByUserAndColumnOnly(t *testing.T) {
	fixture := newRotateCLIFixture(t)
	fixture.seed(t, "good@example.com",
		rotateCLIEncrypt(t, rotateCLITOTP, rotateCLIOldKey, 1, "totp_secret"), "", seedExtras{})
	bad := fixture.seed(t, "bad@example.com", "garbage-ciphertext-value",
		rotateCLIEncrypt(t, rotateCLIWebhook, "a-third-key-neither-side-has-0", 2, "webhook_url"), seedExtras{})

	output, err := fixture.run(t)
	if err != nil {
		t.Fatalf("an inspection must not fail on an unreadable field: %v\n%s", err, output)
	}
	if !strings.Contains(output, "unreadable fields:                 2") {
		t.Fatalf("expected two unreadable fields:\n%s", output)
	}
	for _, column := range []string{"totp_secret", "webhook_url"} {
		if !strings.Contains(output, fmt.Sprintf("user_id=%d column=%s", bad.ID, column)) {
			t.Fatalf("expected the unreadable field %s named by user id and column:\n%s", column, output)
		}
	}
	if !strings.Contains(output, "--apply will refuse and roll back") {
		t.Fatalf("expected the apply warning:\n%s", output)
	}
	if strings.Contains(output, "garbage-ciphertext-value") || strings.Contains(output, rotateCLIWebhook) {
		t.Fatalf("inspection output leaked a stored value:\n%s", output)
	}

	var report services.SecretRotationReport
	if err := json.Unmarshal([]byte(mustRotateSecretJSON(t, fixture)), &report); err != nil {
		t.Fatalf("--json output is not JSON: %v", err)
	}
	if len(report.Unreadable) != 2 || report.Unreadable[0].UserID != bad.ID || report.Unreadable[0].Column != "totp_secret" || report.Unreadable[1].Column != "webhook_url" {
		t.Fatalf("--json unreadable = %+v, want user %d totp_secret then webhook_url", report.Unreadable, bad.ID)
	}
}

func mustRotateSecretJSON(t *testing.T, fixture *rotateCLIFixture) string {
	t.Helper()
	output, err := fixture.run(t, "--json")
	if err != nil {
		t.Fatalf("--json returned error: %v\n%s", err, output)
	}
	return output
}

func TestRunRotateSecretCommandApplyReencryptsAndLeavesSecurityColumnsAlone(t *testing.T) {
	fixture := newRotateCLIFixture(t)
	first := fixture.seed(t, "first@example.com",
		rotateCLIEncrypt(t, rotateCLITOTP, rotateCLIOldKey, 1, "totp_secret"),
		rotateCLIEncrypt(t, rotateCLIWebhook, rotateCLIOldKey, 1, "webhook_url"),
		seedExtras{authSessionVersion: 7, calendarFeedVerifierMAC: "feed-mac-left-alone"})
	second := fixture.seed(t, "second@example.com",
		rotateCLIEncrypt(t, rotateCLITOTP, rotateCLIOldKey, 2, "totp_secret"), "", seedExtras{authSessionVersion: 3})
	// An owner whose field is already under the new key is left as it is.
	already := fixture.seed(t, "already@example.com",
		rotateCLIEncrypt(t, rotateCLITOTP, rotateCLINewKey, 3, "totp_secret"), "", seedExtras{})

	output, err := fixture.run(t, "--apply")
	if err != nil {
		t.Fatalf("--apply returned error: %v\n%s", err, output)
	}
	for _, want := range []string{
		"SECRET_KEY rotation applied (one transaction, committed).",
		"totp secrets to rotate:            2",
		"webhook urls to rotate:            1",
		"totp already under new key:        1",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("apply output missing %q:\n%s", want, output)
		}
	}

	afterFirst := fixture.read(t, first.ID)
	afterSecond := fixture.read(t, second.ID)
	requireRotateCLITOTPVerifiesUnder(t, rotateCLINewKey, afterFirst, true)
	requireRotateCLITOTPVerifiesUnder(t, rotateCLIOldKey, afterFirst, false)
	requireRotateCLIWebhookOpensUnder(t, rotateCLINewKey, afterFirst, true)
	requireRotateCLIWebhookOpensUnder(t, rotateCLIOldKey, afterFirst, false)
	requireRotateCLITOTPVerifiesUnder(t, rotateCLINewKey, afterSecond, true)
	requireRotateCLITOTPVerifiesUnder(t, rotateCLIOldKey, afterSecond, false)

	if afterFirst.AuthSessionVersion != 7 || afterSecond.AuthSessionVersion != 3 {
		t.Fatalf("auth_session_version changed (%d, %d): the pass must not revoke sessions", afterFirst.AuthSessionVersion, afterSecond.AuthSessionVersion)
	}
	if afterFirst.CalendarFeedVerifierMAC != "feed-mac-left-alone" {
		t.Fatalf("calendar_feed_verifier_mac changed to %q: the pass must not touch feed verifiers", afterFirst.CalendarFeedVerifierMAC)
	}
	if !afterFirst.TOTPEnabled || !afterSecond.TOTPEnabled {
		t.Fatal("totp_enabled must not change")
	}
	if after := fixture.read(t, already.ID); after.TOTPSecret != already.TOTPSecret {
		t.Fatal("a field already under the new key was rewritten; the pass must be idempotent")
	}

	// Re-running the same --apply is a no-op and says so.
	output, err = fixture.run(t, "--apply")
	if err != nil {
		t.Fatalf("second --apply returned error: %v\n%s", err, output)
	}
	for _, want := range []string{"totp secrets to rotate:            0", "totp already under new key:        3", "webhook already under new key:     1"} {
		if !strings.Contains(output, want) {
			t.Fatalf("second --apply must report everything already new (missing %q):\n%s", want, output)
		}
	}
	if after := fixture.read(t, first.ID); after.TOTPSecret != afterFirst.TOTPSecret || after.WebhookURL != afterFirst.WebhookURL {
		t.Fatal("the second --apply rewrote a row it had already rotated")
	}
}

func TestRunRotateSecretCommandApplyRollsBackEverythingOnAnUnreadableRow(t *testing.T) {
	fixture := newRotateCLIFixture(t)
	// Lower ids are processed first, so these two are re-encrypted BEFORE the
	// pass reaches the bad row: a real rollback has to undo them.
	first := fixture.seed(t, "first@example.com",
		rotateCLIEncrypt(t, rotateCLITOTP, rotateCLIOldKey, 1, "totp_secret"),
		rotateCLIEncrypt(t, rotateCLIWebhook, rotateCLIOldKey, 1, "webhook_url"), seedExtras{})
	second := fixture.seed(t, "second@example.com",
		rotateCLIEncrypt(t, rotateCLITOTP, rotateCLIOldKey, 2, "totp_secret"), "", seedExtras{})
	bad := fixture.seed(t, "bad@example.com", "", "corrupted-webhook-ciphertext", seedExtras{})

	var output bytes.Buffer
	err := runRotateSecretCommand(fixture.config, []byte(rotateCLIOldKey), []byte(rotateCLINewKey), []string{"--apply"}, &output)
	if !errors.Is(err, services.ErrSecretRotationUnreadable) {
		t.Fatalf("--apply err = %v, want ErrSecretRotationUnreadable", err)
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("user_id=%d column=webhook_url", bad.ID)) {
		t.Fatalf("the error must name only the user id and column, got %q", err.Error())
	}
	for _, secret := range []string{"corrupted-webhook-ciphertext", rotateCLITOTP, rotateCLIWebhook, rotateCLIOldKey, rotateCLINewKey} {
		if strings.Contains(err.Error(), secret) || strings.Contains(output.String(), secret) {
			t.Fatalf("refusal leaked %q: err=%q out=%q", secret, err.Error(), output.String())
		}
	}

	// Every row is exactly as it was: the two rotated ones still open under
	// the OLD key and not the new one, and the bad one is still bad.
	afterFirst := fixture.read(t, first.ID)
	afterSecond := fixture.read(t, second.ID)
	requireRotateCLITOTPVerifiesUnder(t, rotateCLIOldKey, afterFirst, true)
	requireRotateCLITOTPVerifiesUnder(t, rotateCLINewKey, afterFirst, false)
	requireRotateCLIWebhookOpensUnder(t, rotateCLIOldKey, afterFirst, true)
	requireRotateCLIWebhookOpensUnder(t, rotateCLINewKey, afterFirst, false)
	requireRotateCLITOTPVerifiesUnder(t, rotateCLIOldKey, afterSecond, true)
	requireRotateCLITOTPVerifiesUnder(t, rotateCLINewKey, afterSecond, false)
	if after := fixture.read(t, bad.ID); after.WebhookURL != "corrupted-webhook-ciphertext" {
		t.Fatal("the unreadable row was modified")
	}

	// Repairing the bad row (the owner re-saves the endpoint under the old
	// key) lets the same --apply complete.
	database := fixture.open(t)
	if err := database.Model(&models.User{}).Where("id = ?", bad.ID).Update("webhook_url",
		rotateCLIEncrypt(t, rotateCLIWebhook, rotateCLIOldKey, bad.ID, "webhook_url")).Error; err != nil {
		t.Fatalf("repair row %d: %v", bad.ID, err)
	}
	if output, err := fixture.run(t, "--apply"); err != nil {
		t.Fatalf("--apply after repair returned error: %v\n%s", err, output)
	} else if !strings.Contains(output, "webhook urls to rotate:            2") {
		t.Fatalf("--apply after repair must rotate both webhooks:\n%s", output)
	}
}

// stubRotateSecretRunner lets the printing half run with no database.
type stubRotateSecretRunner struct {
	report services.SecretRotationReport
	err    error
	apply  bool
}

func (stub *stubRotateSecretRunner) Inspect(context.Context) (services.SecretRotationReport, error) {
	if stub.err != nil {
		return services.SecretRotationReport{}, stub.err
	}
	stub.report.Applied = false
	return stub.report, nil
}

func (stub *stubRotateSecretRunner) Apply(context.Context) (services.SecretRotationReport, error) {
	stub.apply = true
	if stub.err != nil {
		return services.SecretRotationReport{}, stub.err
	}
	stub.report.Applied = true
	return stub.report, nil
}

func TestRunRotateSecretDefaultsToStdoutWhenNoWriterIsGiven(t *testing.T) {
	// os.Stdout is swapped for a pipe so the default branch's destination can
	// be observed without a terminal.
	original := os.Stdout
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = writeEnd
	t.Cleanup(func() { os.Stdout = original })

	service := &stubRotateSecretRunner{report: services.SecretRotationReport{Schema: services.SecretRotationSchema, TOTPToRotate: 1}}
	if err := runRotateSecret(service, rotateSecretOptions{}, nil); err != nil {
		t.Fatalf("runRotateSecret() error: %v", err)
	}
	if err := writeEnd.Close(); err != nil {
		t.Fatalf("close pipe: %v", err)
	}
	printed, err := io.ReadAll(readEnd)
	if err != nil {
		t.Fatalf("read stdout: %v", err)
	}
	if !strings.Contains(string(printed), "SECRET_KEY rotation inspection (read-only") || !strings.Contains(string(printed), "totp secrets to rotate:            1") {
		t.Fatalf("expected the inspection report on the default writer, got %q", printed)
	}
}

func TestRunRotateSecretApplyPrintsNoUnreadableListAndPropagatesErrors(t *testing.T) {
	var output bytes.Buffer
	service := &stubRotateSecretRunner{report: services.SecretRotationReport{
		UnreadableFields: 1,
		Unreadable:       []services.SecretRotationUnreadableField{{UserID: 9, Column: "totp_secret"}},
	}}
	if err := runRotateSecret(service, rotateSecretOptions{apply: true}, &output); err != nil {
		t.Fatalf("runRotateSecret(apply) error: %v", err)
	}
	if !service.apply || !strings.Contains(output.String(), "SECRET_KEY rotation applied (one transaction, committed).") {
		t.Fatalf("expected the applied header, got %q", output.String())
	}
	if strings.Contains(output.String(), "user_id=9") || strings.Contains(output.String(), "re-save") {
		t.Fatalf("an applied pass never prints the unreadable list or its hint: %q", output.String())
	}

	failing := &stubRotateSecretRunner{err: errors.New("boom")}
	if err := runRotateSecret(failing, rotateSecretOptions{}, &output); err == nil || !strings.Contains(err.Error(), "rotate-secret: boom") {
		t.Fatalf("expected the service error wrapped, got %v", err)
	}
}
