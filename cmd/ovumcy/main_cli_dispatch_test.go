package main

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/db"
)

func TestTryRunCLICommandWithHandlersDispatchesUsersCommand(t *testing.T) {
	t.Setenv("DB_DRIVER", "sqlite")
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "cli-users.db"))
	t.Setenv("DATABASE_URL", "")

	called := false
	handled, err := tryRunCLICommandWithHandlers([]string{"users", "list"}, cliCommandHandlers{
		runResetPassword: func(db.Config, []string) error {
			t.Fatal("did not expect reset-password handler")
			return nil
		},
		runUsers: func(databaseConfig db.Config, args []string) error {
			called = true
			if databaseConfig.Driver != db.DriverSQLite {
				t.Fatalf("expected sqlite driver, got %q", databaseConfig.Driver)
			}
			if len(args) != 1 || args[0] != "list" {
				t.Fatalf("unexpected users args: %#v", args)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !handled {
		t.Fatal("expected CLI command to be handled")
	}
	if !called {
		t.Fatal("expected users handler to be called")
	}
}

func TestTryRunCLICommandWithHandlersRejectsMissingUsersSubcommand(t *testing.T) {
	handled, err := tryRunCLICommandWithHandlers([]string{"users"}, cliCommandHandlers{})
	if !handled {
		t.Fatal("expected users command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "usage: ovumcy users <list|delete|create|set-email>") {
		t.Fatalf("expected users usage error, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersPropagatesUsersError(t *testing.T) {
	t.Setenv("DB_DRIVER", "sqlite")
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "cli-users.db"))
	t.Setenv("DATABASE_URL", "")

	expectedErr := errors.New("delete failed")
	handled, err := tryRunCLICommandWithHandlers([]string{"users", "delete", "owner@example.com", "--yes"}, cliCommandHandlers{
		runResetPassword: func(db.Config, []string) error {
			t.Fatal("did not expect reset-password handler")
			return nil
		},
		runUsers: func(db.Config, []string) error {
			return expectedErr
		},
	})
	if !handled {
		t.Fatal("expected users command to be handled")
	}
	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected propagated users error, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersDispatchesHealthcheck(t *testing.T) {
	t.Setenv("PORT", "9876")

	var receivedPort string
	handled, err := tryRunCLICommandWithHandlers([]string{"healthcheck"}, cliCommandHandlers{
		runHealthcheck: func(port string, _ time.Duration) error {
			receivedPort = port
			return nil
		},
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !handled {
		t.Fatal("expected healthcheck command to be handled")
	}
	if receivedPort != "9876" {
		t.Fatalf("expected port forwarded from PORT env, got %q", receivedPort)
	}
}

func TestTryRunCLICommandWithHandlersRejectsHealthcheckExtraArgs(t *testing.T) {
	handled, err := tryRunCLICommandWithHandlers([]string{"healthcheck", "extra"}, cliCommandHandlers{
		runHealthcheck: func(string, time.Duration) error {
			t.Fatal("did not expect healthcheck handler to be called")
			return nil
		},
	})
	if !handled {
		t.Fatal("expected healthcheck command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "usage: ovumcy healthcheck") {
		t.Fatalf("expected healthcheck usage error, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersPropagatesHealthcheckError(t *testing.T) {
	expectedErr := errors.New("probe failed")
	handled, err := tryRunCLICommandWithHandlers([]string{"healthcheck"}, cliCommandHandlers{
		runHealthcheck: func(string, time.Duration) error {
			return expectedErr
		},
	})
	if !handled {
		t.Fatal("expected healthcheck command to be handled")
	}
	if !errors.Is(err, expectedErr) {
		t.Fatalf("expected propagated healthcheck error, got %v", err)
	}
}

// TestTryRunCLICommandWithHandlersReadycheckBranches covers the readycheck
// dispatch the same way healthcheck is covered above: the port travels from
// PORT, extra arguments are refused, a missing handler and an unusable PORT are
// reported, and the probe's own error propagates so the process exits non-zero.
func TestTryRunCLICommandWithHandlersReadycheckBranches(t *testing.T) {
	t.Run("forwards the configured port", func(t *testing.T) {
		t.Setenv("PORT", "9877")

		var receivedPort string
		handled, err := tryRunCLICommandWithHandlers([]string{"readycheck"}, cliCommandHandlers{
			runReadycheck: func(port string, _ time.Duration) error {
				receivedPort = port
				return nil
			},
		})
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if !handled {
			t.Fatal("expected readycheck command to be handled")
		}
		if receivedPort != "9877" {
			t.Fatalf("expected port forwarded from PORT env, got %q", receivedPort)
		}
	})

	t.Run("rejects extra args", func(t *testing.T) {
		handled, err := tryRunCLICommandWithHandlers([]string{"readycheck", "extra"}, cliCommandHandlers{
			runReadycheck: func(string, time.Duration) error {
				t.Fatal("did not expect readycheck handler to be called")
				return nil
			},
		})
		if !handled {
			t.Fatal("expected readycheck command to be handled")
		}
		if err == nil || !strings.Contains(err.Error(), "usage: ovumcy readycheck") {
			t.Fatalf("expected readycheck usage error, got %v", err)
		}
	})

	t.Run("requires a handler", func(t *testing.T) {
		handled, err := tryRunCLICommandWithHandlers([]string{"readycheck"}, cliCommandHandlers{})
		if !handled || err == nil {
			t.Fatalf("expected handled error, got (%t, %v)", handled, err)
		}
	})

	t.Run("reports an invalid port", func(t *testing.T) {
		t.Setenv("PORT", "70000")
		handled, err := tryRunCLICommandWithHandlers([]string{"readycheck"}, cliCommandHandlers{
			runReadycheck: func(string, time.Duration) error { return nil },
		})
		if !handled || err == nil {
			t.Fatalf("expected handled port error, got (%t, %v)", handled, err)
		}
	})

	t.Run("propagates the probe error", func(t *testing.T) {
		expectedErr := errors.New("not ready")
		handled, err := tryRunCLICommandWithHandlers([]string{"readycheck"}, cliCommandHandlers{
			runReadycheck: func(string, time.Duration) error { return expectedErr },
		})
		if !handled {
			t.Fatal("expected readycheck command to be handled")
		}
		if !errors.Is(err, expectedErr) {
			t.Fatalf("expected propagated readycheck error, got %v", err)
		}
	})
}

func TestTryRunCLICommandWithHandlersDispatchesNotify(t *testing.T) {
	// SECRET_KEY is required by the notify dispatch (it resolves the decrypt key
	// before invoking the handler); provide a valid one and the flags to forward.
	t.Setenv("SECRET_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("TZ", "UTC")
	t.Setenv("WEBHOOK_BLOCK_PRIVATE_ADDRESSES", "true")

	var (
		receivedArgs         []string
		receivedBlock        bool
		receivedSecretNonNil bool
		receivedLangNonEmpty bool
	)
	handled, err := tryRunCLICommandWithHandlers([]string{"notify", "--dry-run"}, cliCommandHandlers{
		runNotify: func(_ db.Config, secretKey string, defaultLanguage string, location *time.Location, blockPrivateAddresses bool, args []string) error {
			receivedArgs = args
			receivedBlock = blockPrivateAddresses
			receivedSecretNonNil = secretKey != ""
			receivedLangNonEmpty = defaultLanguage != ""
			if location == nil {
				t.Fatal("expected a non-nil location forwarded to the notify handler")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !handled {
		t.Fatal("expected notify command to be handled")
	}
	if len(receivedArgs) != 1 || receivedArgs[0] != "--dry-run" {
		t.Fatalf("expected --dry-run forwarded as args, got %v", receivedArgs)
	}
	if !receivedBlock {
		t.Fatal("expected WEBHOOK_BLOCK_PRIVATE_ADDRESSES=true forwarded as true")
	}
	if !receivedSecretNonNil {
		t.Fatal("expected the resolved SECRET_KEY forwarded to the notify handler")
	}
	if !receivedLangNonEmpty {
		t.Fatal("expected a default language forwarded to the notify handler")
	}
}

func TestTryRunCLICommandWithHandlersNotifyRequiresHandler(t *testing.T) {
	handled, err := tryRunCLICommandWithHandlers([]string{"notify"}, cliCommandHandlers{})
	if !handled {
		t.Fatal("expected notify command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "notify handler is required") {
		t.Fatalf("expected notify-handler-required error, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersNotifyReportsInvalidSecretKey(t *testing.T) {
	// No SECRET_KEY set -> the notify dispatch fails at key resolution before the
	// handler runs.
	t.Setenv("SECRET_KEY", "")
	t.Setenv("SECRET_KEY_FILE", "")

	handled, err := tryRunCLICommandWithHandlers([]string{"notify"}, cliCommandHandlers{
		runNotify: func(db.Config, string, string, *time.Location, bool, []string) error {
			t.Fatal("did not expect the notify handler to be called without a SECRET_KEY")
			return nil
		},
	})
	if !handled {
		t.Fatal("expected notify command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "SECRET_KEY") {
		t.Fatalf("expected an invalid-SECRET_KEY error, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersNotifyReportsInvalidDatabaseConfig(t *testing.T) {
	// The notify dispatch resolves the database config first; an unsupported
	// DB_DRIVER fails validation before the handler runs.
	t.Setenv("DB_DRIVER", "mysql")

	handled, err := tryRunCLICommandWithHandlers([]string{"notify"}, cliCommandHandlers{
		runNotify: func(db.Config, string, string, *time.Location, bool, []string) error {
			t.Fatal("did not expect the notify handler to be called with an invalid DB config")
			return nil
		},
	})
	if !handled {
		t.Fatal("expected notify command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "invalid database config") {
		t.Fatalf("expected an invalid-database-config error, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersNotifyParsesWebhookBlockPrivateAddresses(t *testing.T) {
	// Verify that the notify CLI path accepts yes/on values for
	// WEBHOOK_BLOCK_PRIVATE_ADDRESSES, fixing the inconsistency with the server path
	// which uses getEnvBool (accepts 1/true/yes/on).
	cases := []struct {
		name  string
		value string
		want  bool
	}{
		{name: "true", value: "true", want: true},
		{name: "1", value: "1", want: true},
		{name: "yes", value: "yes", want: true},
		{name: "on", value: "on", want: true},
		{name: "false", value: "false", want: false},
		{name: "0", value: "0", want: false},
		{name: "no", value: "no", want: false},
		{name: "off", value: "off", want: false},
		{name: "unset", value: "", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SECRET_KEY", "0123456789abcdef0123456789abcdef")
			t.Setenv("TZ", "UTC")
			t.Setenv("WEBHOOK_BLOCK_PRIVATE_ADDRESSES", tc.value)

			var receivedBlock bool
			handled, err := tryRunCLICommandWithHandlers([]string{"notify"}, cliCommandHandlers{
				runNotify: func(_ db.Config, _ string, _ string, _ *time.Location, blockPrivateAddresses bool, _ []string) error {
					receivedBlock = blockPrivateAddresses
					return nil
				},
			})
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			if !handled {
				t.Fatal("expected notify command to be handled")
			}
			if receivedBlock != tc.want {
				t.Fatalf("WEBHOOK_BLOCK_PRIVATE_ADDRESSES=%q: got %t, want %t", tc.value, receivedBlock, tc.want)
			}
		})
	}
}

func TestTryRunCLICommandWithHandlersDispatchesWebhook(t *testing.T) {
	// SECRET_KEY is required by the webhook dispatch (it resolves the encrypt/
	// decrypt key before invoking the handler); provide a valid one.
	t.Setenv("SECRET_KEY", "0123456789abcdef0123456789abcdef")

	var (
		receivedArgs         []string
		receivedSecretNonNil bool
	)
	handled, err := tryRunCLICommandWithHandlers([]string{"webhook", "show", "owner@example.com"}, cliCommandHandlers{
		runWebhook: func(_ db.Config, secretKey string, args []string) error {
			receivedArgs = args
			receivedSecretNonNil = secretKey != ""
			return nil
		},
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !handled {
		t.Fatal("expected webhook command to be handled")
	}
	if len(receivedArgs) != 2 || receivedArgs[0] != "show" || receivedArgs[1] != "owner@example.com" {
		t.Fatalf("expected show+email forwarded as args, got %v", receivedArgs)
	}
	if !receivedSecretNonNil {
		t.Fatal("expected the resolved SECRET_KEY forwarded to the webhook handler")
	}
}

func TestTryRunCLICommandWithHandlersDispatchesRepair(t *testing.T) {
	// No SECRET_KEY is set, deliberately. This subcommand runs on an instance a
	// migration has stopped, so a prerequisite beyond the database location
	// would be one the operator meets least easily exactly when they need it.
	t.Setenv("DB_DRIVER", "sqlite")
	t.Setenv("SECRET_KEY", "")
	t.Setenv("SECRET_KEY_FILE", "")

	var receivedArgs []string
	handled, err := tryRunCLICommandWithHandlers([]string{"repair", "symptom-names", "--apply"}, cliCommandHandlers{
		runRepair: func(_ db.Config, args []string) error {
			receivedArgs = args
			return nil
		},
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !handled {
		t.Fatal("expected repair command to be handled")
	}
	if len(receivedArgs) != 2 || receivedArgs[0] != "symptom-names" || receivedArgs[1] != "--apply" {
		t.Fatalf("expected the repair name and its flag forwarded as args, got %v", receivedArgs)
	}
}

func TestTryRunCLICommandWithHandlersRepairWithNoArgumentsReachesItsHandler(t *testing.T) {
	// `ovumcy repair` alone is what the migration refusal tells the operator to
	// run, and it has to reach the handler that lists the repairs rather than be
	// rejected here as a missing subcommand.
	t.Setenv("DB_DRIVER", "sqlite")

	called := false
	handled, err := tryRunCLICommandWithHandlers([]string{"repair"}, cliCommandHandlers{
		runRepair: func(_ db.Config, args []string) error {
			called = true
			if len(args) != 0 {
				t.Fatalf("expected no args, got %v", args)
			}
			return nil
		},
	})
	if err != nil || !handled || !called {
		t.Fatalf("expected the repair handler to be reached, got handled=%t called=%t err=%v", handled, called, err)
	}
}

func TestTryRunCLICommandWithHandlersRepairRequiresHandler(t *testing.T) {
	handled, err := tryRunCLICommandWithHandlers([]string{"repair", "symptom-names"}, cliCommandHandlers{})
	if !handled {
		t.Fatal("expected repair command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "repair handler is required") {
		t.Fatalf("expected repair-handler-required error, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersRepairReportsInvalidDatabaseConfig(t *testing.T) {
	t.Setenv("DB_DRIVER", "mysql")

	handled, err := tryRunCLICommandWithHandlers([]string{"repair", "symptom-names"}, cliCommandHandlers{
		runRepair: func(db.Config, []string) error {
			t.Fatal("did not expect the repair handler to be called with an invalid DB config")
			return nil
		},
	})
	if !handled {
		t.Fatal("expected repair command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "invalid database config") {
		t.Fatalf("expected an invalid-database-config error, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersRejectsMissingWebhookSubcommand(t *testing.T) {
	handled, err := tryRunCLICommandWithHandlers([]string{"webhook"}, cliCommandHandlers{})
	if !handled {
		t.Fatal("expected webhook command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "usage: ovumcy webhook") {
		t.Fatalf("expected webhook usage error, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersWebhookRequiresHandler(t *testing.T) {
	handled, err := tryRunCLICommandWithHandlers([]string{"webhook", "show", "owner@example.com"}, cliCommandHandlers{})
	if !handled {
		t.Fatal("expected webhook command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "webhook handler is required") {
		t.Fatalf("expected webhook-handler-required error, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersWebhookReportsInvalidDatabaseConfig(t *testing.T) {
	// The webhook dispatch resolves the database config first; an unsupported
	// DB_DRIVER fails validation before the handler runs.
	t.Setenv("DB_DRIVER", "mysql")

	handled, err := tryRunCLICommandWithHandlers([]string{"webhook", "show", "owner@example.com"}, cliCommandHandlers{
		runWebhook: func(db.Config, string, []string) error {
			t.Fatal("did not expect the webhook handler to be called with an invalid DB config")
			return nil
		},
	})
	if !handled {
		t.Fatal("expected webhook command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "invalid database config") {
		t.Fatalf("expected an invalid-database-config error, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersWebhookReportsInvalidSecretKey(t *testing.T) {
	// A valid DB driver but no SECRET_KEY -> the webhook dispatch fails at key
	// resolution before the handler runs.
	t.Setenv("DB_DRIVER", "sqlite")
	t.Setenv("SECRET_KEY", "")
	t.Setenv("SECRET_KEY_FILE", "")

	handled, err := tryRunCLICommandWithHandlers([]string{"webhook", "show", "owner@example.com"}, cliCommandHandlers{
		runWebhook: func(db.Config, string, []string) error {
			t.Fatal("did not expect the webhook handler to be called without a SECRET_KEY")
			return nil
		},
	})
	if !handled {
		t.Fatal("expected webhook command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "SECRET_KEY") {
		t.Fatalf("expected an invalid-SECRET_KEY error, got %v", err)
	}
}

func testResponseCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, cookie := range cookies {
		if cookie != nil && cookie.Name == name {
			return cookie
		}
	}
	return nil
}
