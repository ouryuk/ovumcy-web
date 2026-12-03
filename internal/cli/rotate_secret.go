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

	"github.com/ovumcy/ovumcy-web/internal/bootstrap"
	"github.com/ovumcy/ovumcy-web/internal/db"
	"github.com/ovumcy/ovumcy-web/internal/services"
)

// rotateSecretUsage is the single usage string returned for every argument
// error so the contract is stable and testable. Neither key is ever an argv
// argument: argv leaks into shell history, `ps`, and process listings, and
// these are the two values that between them open every TOTP secret and every
// webhook endpoint on the instance. The outgoing key comes from
// OLD_SECRET_KEY/OLD_SECRET_KEY_FILE and the incoming one from
// SECRET_KEY/SECRET_KEY_FILE, each through the same resolver and strength
// checks the server boots with (cmd/ovumcy).
const rotateSecretUsage = "usage: ovumcy rotate-secret [--apply] [--json] " +
	"(keys via OLD_SECRET_KEY/OLD_SECRET_KEY_FILE and SECRET_KEY/SECRET_KEY_FILE, never argv)"

// rotateSecretOptions holds the parsed rotate-secret flags.
type rotateSecretOptions struct {
	// apply performs the re-encryption. Without it the command is a read-only
	// inspection that classifies every stored field under the two keys and
	// prints counts — the operator's look before the leap.
	apply bool
	// json prints the report as an ovumcy-rotate-secret/v1 document instead of
	// the text table.
	json bool
}

// rotateSecretRunner is the narrow behaviour the command needs from the
// rotation service, so the command can be tested with a stub that never opens
// a database.
type rotateSecretRunner interface {
	Inspect(ctx context.Context) (services.SecretRotationReport, error)
	Apply(ctx context.Context) (services.SecretRotationReport, error)
}

// RunRotateSecretCommand is the operator entry point for `ovumcy
// rotate-secret`: it re-encrypts users.totp_secret and users.webhook_url from
// oldKey (the outgoing SECRET_KEY) to newKey (the incoming one) so a secret
// rotation does not break 2FA or silently disarm every owner's webhook
// reminder. It is local-only, mirroring the other subcommands.
//
// Without --apply nothing is written: the command inspects and prints counts.
// With --apply the whole pass runs in ONE transaction and rolls back
// completely if any stored field opens under neither key. The report — text or
// --json — never carries a plaintext, a ciphertext, or any part of a key.
//
// Both keys arrive resolved by the caller (cmd/ovumcy, through the server's
// own SECRET_KEY/SECRET_KEY_FILE resolver applied to OLD_SECRET_KEY as well);
// they are validated here again before the database is opened, so a direct
// caller cannot skip the check.
func RunRotateSecretCommand(databaseConfig db.Config, oldKey string, newKey string, args []string) error {
	return runRotateSecretCommand(databaseConfig, []byte(oldKey), []byte(newKey), args, os.Stdout)
}

// runRotateSecretCommand parses the flags, validates the key pair, opens the
// database and runs the chosen pass. output is injected so tests drive the
// flow with buffers. Arguments and keys are checked before the database is
// opened so a bad invocation never touches persistence.
func runRotateSecretCommand(databaseConfig db.Config, oldKey []byte, newKey []byte, args []string, output io.Writer) error {
	opts, err := parseRotateSecretArgs(args)
	if err != nil {
		return err
	}
	if err := validateRotateSecretKeys(oldKey, newKey); err != nil {
		return err
	}

	database, err := db.OpenDatabase(databaseConfig)
	if err != nil {
		return fmt.Errorf("database init failed: %w", err)
	}
	sqlDB, err := database.DB()
	// codecov:ignore:start -- defensive: (*gorm.DB).DB() only errors when the
	// underlying connection pool is unavailable, which cannot happen on the
	// handle OpenDatabase just returned successfully. Mirrors the same guard
	// in notify.go and webhook.go.
	if err != nil {
		return fmt.Errorf("database init failed: %w", err)
	}
	// codecov:ignore:end
	defer func() {
		_ = sqlDB.Close()
	}()

	service, err := services.NewSecretRotationService(bootstrap.BuildSecretRotationStore(database), oldKey, newKey)
	if err != nil {
		return err
	}
	return runRotateSecret(service, opts, output)
}

// validateRotateSecretKeys refuses an empty key by the name the operator set
// it under, then an identical pair. It mirrors the service's own constructor
// so the refusal happens before the database is opened.
func validateRotateSecretKeys(oldKey []byte, newKey []byte) error {
	if len(oldKey) == 0 {
		return fmt.Errorf("%w: OLD_SECRET_KEY is required", services.ErrSecretRotationKeyMissing)
	}
	if len(newKey) == 0 {
		return fmt.Errorf("%w: SECRET_KEY is required", services.ErrSecretRotationKeyMissing)
	}
	if bytes.Equal(oldKey, newKey) {
		return services.ErrSecretRotationKeysIdentical
	}
	return nil
}

// runRotateSecret runs the chosen pass and prints the report. The context is
// rooted here, at the command boundary, as every CLI pass does.
func runRotateSecret(service rotateSecretRunner, opts rotateSecretOptions, output io.Writer) error {
	if output == nil {
		output = os.Stdout
	}

	ctx := context.Background()
	var (
		report services.SecretRotationReport
		err    error
	)
	if opts.apply {
		report, err = service.Apply(ctx)
	} else {
		report, err = service.Inspect(ctx)
	}
	if err != nil {
		return fmt.Errorf("rotate-secret: %w", err)
	}

	if opts.json {
		return printRotateSecretJSON(output, report)
	}
	printRotateSecretText(output, report)
	return nil
}

// printRotateSecretJSON writes the report as an indented document. The report
// type's tags are the schema; nothing is added here.
func printRotateSecretJSON(output io.Writer, report services.SecretRotationReport) error {
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	// codecov:ignore:start -- defensive: encoding a struct of ints, a bool and
	// strings to a writer can only fail on a broken pipe.
	if err := encoder.Encode(report); err != nil {
		return fmt.Errorf("rotate-secret: encode report: %w", err)
	}
	// codecov:ignore:end
	return nil
}

// printRotateSecretText writes the counts. It states the mode first so a
// reader of an operator log can tell an inspection from an applied rotation,
// then the same seven counts the JSON carries, then — inspection only, since
// an applied pass refuses on the first one — which user id and column each
// unreadable field belongs to. Never a plaintext, a ciphertext, or a key.
func printRotateSecretText(output io.Writer, report services.SecretRotationReport) {
	if report.Applied {
		_, _ = fmt.Fprintln(output, "SECRET_KEY rotation applied (one transaction, committed).")
	} else {
		_, _ = fmt.Fprintln(output, "SECRET_KEY rotation inspection (read-only: nothing written; pass --apply to re-encrypt).")
	}
	_, _ = fmt.Fprintf(output, "  totp secrets to rotate:            %d\n", report.TOTPToRotate)
	_, _ = fmt.Fprintf(output, "  totp legacy (pre-AAD) upgraded:    %d\n", report.TOTPLegacyUpgraded)
	_, _ = fmt.Fprintf(output, "  totp already under new key:        %d\n", report.TOTPAlreadyNew)
	_, _ = fmt.Fprintf(output, "  webhook urls to rotate:            %d\n", report.WebhookToRotate)
	_, _ = fmt.Fprintf(output, "  webhook legacy (pre-AAD) upgraded: %d\n", report.WebhookLegacyUpgraded)
	_, _ = fmt.Fprintf(output, "  webhook already under new key:     %d\n", report.WebhookAlreadyNew)
	_, _ = fmt.Fprintf(output, "  unreadable fields:                 %d\n", report.UnreadableFields)
	if report.Applied {
		return
	}
	for _, field := range report.Unreadable {
		_, _ = fmt.Fprintf(output, "    user_id=%d column=%s (opens under neither key; --apply will refuse and roll back)\n", field.UserID, field.Column)
	}
	if report.UnreadableFields > 0 {
		_, _ = fmt.Fprintln(output, "  an unreadable field means neither the old nor the new key wrote it: check OLD_SECRET_KEY, or have the owner re-save the value")
	}
}

// parseRotateSecretArgs parses the rotate-secret flags, returning
// rotateSecretUsage on any unknown argument or positional. The command takes
// no positional arguments and accepts no key on argv.
func parseRotateSecretArgs(args []string) (rotateSecretOptions, error) {
	opts := rotateSecretOptions{}
	for _, arg := range args {
		switch strings.TrimSpace(arg) {
		case "":
			continue
		case "--apply":
			opts.apply = true
		case "--json":
			opts.json = true
		default:
			return rotateSecretOptions{}, errors.New(rotateSecretUsage)
		}
	}
	return opts, nil
}
