package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/db"
	"github.com/ovumcy/ovumcy-web/internal/services"
)

// Options shared by the report subcommands (export, summary, trends, predict).

// parseReportID parses the --id value. Zero is refused: it is the "no --id"
// marker, so accepting it would silently fall back to the email lookup.
func parseReportID(value string) (uint, bool) {
	parsed, err := strconv.ParseUint(value, 10, strconv.IntSize)
	if err != nil || parsed == 0 {
		return 0, false
	}
	return uint(parsed), true
}

// reportTimezone picks the zone that decides the owner's "today": the --tz
// flag, else the owner's persisted timezone, else UTC. "Local" is never taken
// from the stored row, matching services' own owner-location rule.
func reportTimezone(flag, stored string) (string, *time.Location) {
	for _, name := range []string{flag, strings.TrimSpace(stored)} {
		if name == "" || (name != flag && strings.EqualFold(name, "Local")) {
			continue
		}
		if location, err := time.LoadLocation(name); err == nil {
			return name, location
		}
	}
	return "UTC", time.UTC
}

// storedTimezone reads the owner's persisted timezone, which the operator
// summary row does not carry.
func storedTimezone(repositories *db.Repositories, userID uint) (string, error) {
	user, found, err := repositories.Users.FindByIDOptional(context.Background(), userID)
	// codecov:ignore:start -- defensive: the same row was resolved on this handle just before
	if err != nil {
		return "", fmt.Errorf("report user lookup: %w", err)
	}
	if !found {
		return "", fmt.Errorf("report user lookup: %w", services.ErrOperatorUserNotFound)
	}
	// codecov:ignore:end
	return user.Timezone, nil
}

// writeReport writes a rendered report, so a closed pipe or full disk is a
// failed command rather than a silently truncated one.
func writeReport(output io.Writer, payload []byte) error {
	if _, err := output.Write(payload); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	return nil
}
