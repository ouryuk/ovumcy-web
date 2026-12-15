package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ovumcy/ovumcy-web/internal/db"
)

// TestResolveSecretKeyFromHoldsOldSecretKeyToTheSameStandard pins the
// `ovumcy rotate-secret` key input: the outgoing key resolves through the
// same precedence, file read, placeholder refusal and minimum length as the
// incoming one — with its own variable name in every error, so an operator is
// told which of the two keys is wrong. A weaker check for the old key would
// let a rotation be keyed by a value the server would never have booted on.
func TestResolveSecretKeyFromHoldsOldSecretKeyToTheSameStandard(t *testing.T) {
	t.Setenv("SECRET_KEY", "")
	t.Setenv("SECRET_KEY_FILE", "")
	valid := "0123456789abcdef0123456789abcdef"

	t.Run("requires a source", func(t *testing.T) {
		t.Setenv("OLD_SECRET_KEY", "")
		t.Setenv("OLD_SECRET_KEY_FILE", "")
		_, err := resolveSecretKeyFrom("OLD_SECRET_KEY", "OLD_SECRET_KEY_FILE")
		if err == nil || !strings.Contains(err.Error(), "OLD_SECRET_KEY is required") {
			t.Fatalf("expected OLD_SECRET_KEY is required, got %v", err)
		}
	})

	t.Run("rejects a placeholder naming the variable", func(t *testing.T) {
		t.Setenv("OLD_SECRET_KEY", "change_me_in_production")
		t.Setenv("OLD_SECRET_KEY_FILE", "")
		_, err := resolveSecretKeyFrom("OLD_SECRET_KEY", "OLD_SECRET_KEY_FILE")
		if err == nil || !strings.Contains(err.Error(), "OLD_SECRET_KEY cannot use placeholder value") {
			t.Fatalf("expected a placeholder refusal naming OLD_SECRET_KEY, got %v", err)
		}
	})

	t.Run("rejects a short value naming the variable", func(t *testing.T) {
		t.Setenv("OLD_SECRET_KEY", "too-short-secret")
		t.Setenv("OLD_SECRET_KEY_FILE", "")
		_, err := resolveSecretKeyFrom("OLD_SECRET_KEY", "OLD_SECRET_KEY_FILE")
		if err == nil || !strings.Contains(err.Error(), "OLD_SECRET_KEY must be at least 32 characters") {
			t.Fatalf("expected a length refusal naming OLD_SECRET_KEY, got %v", err)
		}
	})

	t.Run("reads and trims OLD_SECRET_KEY_FILE", func(t *testing.T) {
		t.Setenv("OLD_SECRET_KEY", "")
		t.Setenv("OLD_SECRET_KEY_FILE", writeSecretKeyFile(t, valid+"\n"))
		resolved, err := resolveSecretKeyFrom("OLD_SECRET_KEY", "OLD_SECRET_KEY_FILE")
		if err != nil {
			t.Fatalf("resolveSecretKeyFrom() unexpected error: %v", err)
		}
		if resolved != valid {
			t.Fatalf("resolved = %q, want the trimmed file contents", resolved)
		}
	})

	t.Run("fails on an unreadable OLD_SECRET_KEY_FILE naming the variable", func(t *testing.T) {
		t.Setenv("OLD_SECRET_KEY", "")
		t.Setenv("OLD_SECRET_KEY_FILE", filepath.Join(t.TempDir(), "missing-old-secret.txt"))
		_, err := resolveSecretKeyFrom("OLD_SECRET_KEY", "OLD_SECRET_KEY_FILE")
		if err == nil || !strings.Contains(err.Error(), "failed to read OLD_SECRET_KEY_FILE") {
			t.Fatalf("expected a read failure naming OLD_SECRET_KEY_FILE, got %v", err)
		}
	})

	t.Run("accepts a valid value", func(t *testing.T) {
		t.Setenv("OLD_SECRET_KEY", valid)
		t.Setenv("OLD_SECRET_KEY_FILE", "")
		_, err := resolveSecretKeyFrom("OLD_SECRET_KEY", "OLD_SECRET_KEY_FILE")
		if err != nil {
			t.Fatalf("a valid key must resolve, got %v", err)
		}
	})
}

func TestTryRunCLICommandWithHandlersDispatchesRotateSecret(t *testing.T) {
	t.Setenv("DB_DRIVER", "sqlite")
	t.Setenv("SECRET_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("SECRET_KEY_FILE", "")
	t.Setenv("OLD_SECRET_KEY", "fedcba9876543210fedcba9876543210")
	t.Setenv("OLD_SECRET_KEY_FILE", "")

	var (
		receivedArgs     []string
		receivedOldKey   string
		receivedNewKey   string
		receivedDBConfig db.Config
	)
	handled, err := tryRunCLICommandWithHandlers([]string{"rotate-secret", "--apply", "--json"}, cliCommandHandlers{
		runRotateSecret: func(config db.Config, oldKey string, newKey string, args []string) error {
			receivedDBConfig = config
			receivedOldKey = oldKey
			receivedNewKey = newKey
			receivedArgs = args
			return nil
		},
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !handled {
		t.Fatal("expected rotate-secret command to be handled")
	}
	if len(receivedArgs) != 2 || receivedArgs[0] != "--apply" || receivedArgs[1] != "--json" {
		t.Fatalf("expected the flags forwarded as args, got %v", receivedArgs)
	}
	if receivedOldKey != "fedcba9876543210fedcba9876543210" || receivedNewKey != "0123456789abcdef0123456789abcdef" {
		t.Fatal("expected OLD_SECRET_KEY and SECRET_KEY resolved and forwarded as the old and new keys")
	}
	if receivedDBConfig.Driver != db.DriverSQLite {
		t.Fatalf("expected the database config forwarded, got %+v", receivedDBConfig)
	}
}

func TestTryRunCLICommandWithHandlersRotateSecretRequiresHandler(t *testing.T) {
	t.Setenv("DB_DRIVER", "sqlite")
	handled, err := tryRunCLICommandWithHandlers([]string{"rotate-secret"}, cliCommandHandlers{})
	if !handled {
		t.Fatal("expected rotate-secret command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "rotate-secret handler is required") {
		t.Fatalf("expected rotate-secret-handler-required error, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersRotateSecretRefusesAMissingOldKeyBeforeTheHandler(t *testing.T) {
	// The incoming key is present and valid; it is the OUTGOING one that is
	// missing. The refusal must name OLD_SECRET_KEY — not SECRET_KEY, which is
	// set — and must reach the operator before the handler runs.
	t.Setenv("DB_DRIVER", "sqlite")
	t.Setenv("SECRET_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("SECRET_KEY_FILE", "")
	t.Setenv("OLD_SECRET_KEY", "")
	t.Setenv("OLD_SECRET_KEY_FILE", "")

	handled, err := tryRunCLICommandWithHandlers([]string{"rotate-secret"}, cliCommandHandlers{
		runRotateSecret: func(db.Config, string, string, []string) error {
			t.Fatal("did not expect the rotate-secret handler to be called without an OLD_SECRET_KEY")
			return nil
		},
	})
	if !handled {
		t.Fatal("expected rotate-secret command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "invalid OLD_SECRET_KEY") || !strings.Contains(err.Error(), "OLD_SECRET_KEY is required") {
		t.Fatalf("expected an invalid-OLD_SECRET_KEY error, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersRotateSecretRefusesAWeakOldKeyBeforeTheHandler(t *testing.T) {
	t.Setenv("DB_DRIVER", "sqlite")
	t.Setenv("SECRET_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("SECRET_KEY_FILE", "")
	t.Setenv("OLD_SECRET_KEY", "replace_me")
	t.Setenv("OLD_SECRET_KEY_FILE", "")

	handled, err := tryRunCLICommandWithHandlers([]string{"rotate-secret"}, cliCommandHandlers{
		runRotateSecret: func(db.Config, string, string, []string) error {
			t.Fatal("did not expect the rotate-secret handler to be called with a placeholder OLD_SECRET_KEY")
			return nil
		},
	})
	if !handled {
		t.Fatal("expected rotate-secret command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "invalid OLD_SECRET_KEY") || !strings.Contains(err.Error(), "placeholder") {
		t.Fatalf("expected a placeholder refusal for OLD_SECRET_KEY, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersRotateSecretReportsInvalidDatabaseConfig(t *testing.T) {
	t.Setenv("DB_DRIVER", "mysql")
	t.Setenv("SECRET_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("OLD_SECRET_KEY", "fedcba9876543210fedcba9876543210")

	handled, err := tryRunCLICommandWithHandlers([]string{"rotate-secret"}, cliCommandHandlers{
		runRotateSecret: func(db.Config, string, string, []string) error {
			t.Fatal("did not expect the rotate-secret handler to be called with an invalid DB config")
			return nil
		},
	})
	if !handled {
		t.Fatal("expected rotate-secret command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "invalid database config") {
		t.Fatalf("expected an invalid-database-config error, got %v", err)
	}
}

func TestTryRunCLICommandWithHandlersRotateSecretRefusesAMissingNewKeyBeforeTheHandler(t *testing.T) {
	// The mirror of the missing-old-key case: OLD_SECRET_KEY is present and
	// valid, and it is the INCOMING SECRET_KEY that did not resolve. The
	// refusal must say SECRET_KEY and not reach the handler.
	t.Setenv("DB_DRIVER", "sqlite")
	t.Setenv("SECRET_KEY", "")
	t.Setenv("SECRET_KEY_FILE", "")
	t.Setenv("OLD_SECRET_KEY", "fedcba9876543210fedcba9876543210")
	t.Setenv("OLD_SECRET_KEY_FILE", "")

	handled, err := tryRunCLICommandWithHandlers([]string{"rotate-secret"}, cliCommandHandlers{
		runRotateSecret: func(db.Config, string, string, []string) error {
			t.Fatal("did not expect the rotate-secret handler to be called without a SECRET_KEY")
			return nil
		},
	})
	if !handled {
		t.Fatal("expected rotate-secret command to be handled")
	}
	if err == nil || !strings.Contains(err.Error(), "invalid SECRET_KEY") || !strings.Contains(err.Error(), "SECRET_KEY is required") {
		t.Fatalf("expected an invalid-SECRET_KEY error, got %v", err)
	}
}
