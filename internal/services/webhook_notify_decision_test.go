package services

import (
	"context"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

// TestAppendUniqueID pins the failed-owner dedup helper directly: appending an
// id already present is a no-op (so an owner with multiple failing reminders is
// listed once); a new id is appended. Driving the helper directly makes the
// "already present" branch deterministic without depending on a cycle position
// that yields two simultaneously-due reminders.
func TestAppendUniqueID(t *testing.T) {
	var ids []uint

	ids = appendUniqueID(ids, 7)
	if len(ids) != 1 || ids[0] != 7 {
		t.Fatalf("expected [7], got %v", ids)
	}

	ids = appendUniqueID(ids, 7) // duplicate -> no-op
	if len(ids) != 1 {
		t.Fatalf("appending a duplicate must be a no-op, got %v", ids)
	}

	ids = appendUniqueID(ids, 9) // new id -> appended
	if len(ids) != 2 || ids[1] != 9 {
		t.Fatalf("expected [7 9], got %v", ids)
	}
}

// TestResolveOwnerLocationPrefersPersistedTimezone proves the per-owner timezone
// resolution shared by both request-free egress passes (the webhook notify pass
// and the .ics calendar feed): a valid persisted IANA zone is used; an invalid
// one falls back to the injected location; an empty one falls back too.
//
// "Local" is a separate arm because it is the one bad value that does NOT fail to
// load: time.LoadLocation("Local") returns time.Local with no error, so without an
// input-side rejection a stored "Local" would pin the owner to the server's zone
// instead of falling back. Identity with the fallback is asserted rather than a
// name, since time.Local stringifies to the host's real zone name when TZ is set.
func TestResolveOwnerLocationPrefersPersistedTimezone(t *testing.T) {
	fallback := time.UTC

	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}

	if got := resolveOwnerLocation("America/New_York", fallback); got.String() != ny.String() {
		t.Fatalf("valid persisted zone should be used, got %q", got.String())
	}
	if got := resolveOwnerLocation("Not/AZone", fallback); got != fallback {
		t.Fatalf("invalid persisted zone should fall back to server location, got %q", got.String())
	}
	if got := resolveOwnerLocation("   ", fallback); got != fallback {
		t.Fatalf("empty persisted zone should fall back to server location, got %q", got.String())
	}
	for _, localToken := range []string{"Local", "local", " LOCAL "} {
		if got := resolveOwnerLocation(localToken, fallback); got != fallback {
			t.Fatalf("the %q token must fall back to the injected location, got %q", localToken, got.String())
		}
	}
}

// TestNotifyDecisionMatchesDashboardWhenLogsAreEmpty is a regression test for the
// bug where userFromNotifyRecord built a models.User without Role, causing
// ApplyUserCycleBaseline to bail out early (it gates on user.Role ==
// models.RoleOwner) for the webhook pass only — the dashboard and .ics feed
// build a full user and always apply the baseline. With zero day logs (e.g. an
// owner onboarded with auto_period_fill=false), BuildCycleStats alone has
// nothing to project from, so without the baseline the webhook decision saw no
// next-period date at all and DecideDueReminders returned nothing, while the
// dashboard still showed a next-period date from the user's LastPeriodStart
// anchor. This asserts the webhook decision's period-due date equals the
// dashboard path's (BuildCycleStatsFromLogs with a full owner user +
// DashboardUpcomingPredictions) for the SAME zero-log input.
func TestNotifyDecisionMatchesDashboardWhenLogsAreEmpty(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	record := dueRecord(1, "https://a.example/hook", now, 26)

	user := userFromNotifyRecord(record)
	settings := WebhookReminderSettingsFromNotifyRecord(record)
	decided := DecideDueReminders(&user, settings, nil, now, time.UTC)
	if len(decided) != 1 || decided[0].Type != DueReminderTypePeriod {
		t.Fatalf("expected exactly one period reminder from the webhook decision with zero logs, got %+v", decided)
	}

	fullUser := models.User{
		ID:              record.ID,
		Role:            models.RoleOwner,
		CycleLength:     record.CycleLength,
		PeriodLength:    record.PeriodLength,
		LutealPhase:     record.LutealPhase,
		LastPeriodStart: record.LastPeriodStart,
	}
	stats := NewStatsService(nil, nil).BuildCycleStatsFromLogs(&fullUser, nil, now, time.UTC)
	today := DateAtLocation(now, time.UTC)
	cycleLength := DashboardCycleReferenceLength(&fullUser, stats)
	prediction := DashboardUpcomingPredictions(stats, &fullUser, today, cycleLength)

	if prediction.NextPeriodStart.IsZero() {
		t.Fatal("test setup: dashboard path should still predict a next period from LastPeriodStart alone")
	}
	if got, want := decided[0].EventDate.Format("2006-01-02"), prediction.NextPeriodStart.Format("2006-01-02"); got != want {
		t.Fatalf("webhook decision period date %q must equal dashboard path date %q", got, want)
	}
}

// TestNotifyDecisionMatchesDashboardWithInferredLutealPhase is a regression test
// for the same userFromNotifyRecord Role gap, this time proving the ovulation
// date matches too when the owner's logs infer a non-default luteal phase (11
// days here, vs. the record's stored default of 14). Without Role set, the
// webhook decision never calls InferUserLutealPhase (ApplyUserCycleBaseline
// bails out before reaching it) and predicts ovulation off the wrong luteal
// phase — off by 3 days from what the dashboard/.ics feed show, and anchored to
// a different cycle start, which could also produce a spurious duplicate
// reminder against an already-sent watermark.
func TestNotifyDecisionMatchesDashboardWithInferredLutealPhase(t *testing.T) {
	day := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02", s, time.UTC)
		if err != nil {
			t.Fatalf("parse %q: %v", s, err)
		}
		return v
	}

	// Three period clusters (Jan1, Jan29, Feb26; 28-day cycles) with BBT rises
	// placed so each completed cycle's observed luteal length is 11 days (rise
	// starts 11 days before the next cycle's start), inferring luteal=11 overall.
	// The current (third) cycle has no BBT yet, matching a real in-progress cycle.
	logs := []models.DailyLog{
		{Date: day("2025-01-01"), IsPeriod: true, Flow: models.FlowMedium},
		{Date: day("2025-01-29"), IsPeriod: true, Flow: models.FlowMedium},
		{Date: day("2025-02-26"), IsPeriod: true, Flow: models.FlowMedium},

		// Cycle 1 (Jan1→Jan29, 28 days): coverline window Jan1-6, rise Jan19-21 →
		// ovulation Jan18 (day before first high) = cycle day 18, luteal = 28-18 = 10.
		{Date: day("2025-01-01"), BBT: new(36.20)},
		{Date: day("2025-01-02"), BBT: new(36.20)},
		{Date: day("2025-01-03"), BBT: new(36.20)},
		{Date: day("2025-01-04"), BBT: new(36.20)},
		{Date: day("2025-01-05"), BBT: new(36.20)},
		{Date: day("2025-01-06"), BBT: new(36.20)},
		{Date: day("2025-01-19"), BBT: new(36.50)},
		{Date: day("2025-01-20"), BBT: new(36.50)},
		{Date: day("2025-01-21"), BBT: new(36.50)},

		// Cycle 2 (Jan29→Feb26, 28 days): coverline window Jan29-Feb3, rise Feb16-18 →
		// ovulation Feb15 = cycle day 18, luteal = 28-18 = 10.
		{Date: day("2025-01-29"), BBT: new(36.20)},
		{Date: day("2025-01-30"), BBT: new(36.20)},
		{Date: day("2025-01-31"), BBT: new(36.20)},
		{Date: day("2025-02-01"), BBT: new(36.20)},
		{Date: day("2025-02-02"), BBT: new(36.20)},
		{Date: day("2025-02-03"), BBT: new(36.20)},
		{Date: day("2025-02-16"), BBT: new(36.50)},
		{Date: day("2025-02-17"), BBT: new(36.50)},
		{Date: day("2025-02-18"), BBT: new(36.50)},
	}

	// now = Feb26 + 15 days: with a 28-day cycle and the inferred 10-day luteal
	// phase, ovulation is projected on cycle day 18 = Feb26+17 = Mar15 — 2 days
	// out, inside a 3-day lead window. The record's own stored LutealPhase (14)
	// is deliberately different from the inferred value (10), so the assertion
	// only passes if the inference actually ran.
	now := day("2025-02-26").AddDate(0, 0, 15)
	last := day("2025-02-26")
	record := models.WebhookNotifyRecord{
		ID:                     2,
		CycleLength:            28,
		PeriodLength:           5,
		LutealPhase:            14,
		LastPeriodStart:        &last,
		WebhookEnabled:         true,
		WebhookURL:             "https://a.example/hook",
		WebhookNotifyOvulation: true,
		ReminderLeadDays:       3,
	}

	user := userFromNotifyRecord(record)
	settings := WebhookReminderSettingsFromNotifyRecord(record)
	decided := DecideDueReminders(&user, settings, logs, now, time.UTC)
	if len(decided) != 1 || decided[0].Type != DueReminderTypeOvulation {
		t.Fatalf("expected exactly one ovulation reminder from the webhook decision, got %+v", decided)
	}

	fullUser := models.User{
		ID:              record.ID,
		Role:            models.RoleOwner,
		CycleLength:     record.CycleLength,
		PeriodLength:    record.PeriodLength,
		LutealPhase:     record.LutealPhase,
		LastPeriodStart: record.LastPeriodStart,
	}
	stats := NewStatsService(nil, nil).BuildCycleStatsFromLogs(&fullUser, logs, now, time.UTC)
	if stats.LutealPhase != 10 {
		t.Fatalf("test setup: expected dashboard path to infer luteal phase 10, got %d", stats.LutealPhase)
	}
	today := DateAtLocation(now, time.UTC)
	cycleLength := DashboardCycleReferenceLength(&fullUser, stats)
	prediction := DashboardUpcomingPredictions(stats, &fullUser, today, cycleLength)

	if prediction.OvulationDate.IsZero() {
		t.Fatal("test setup: dashboard path should predict an ovulation date")
	}
	if got, want := decided[0].EventDate.Format("2006-01-02"), prediction.OvulationDate.Format("2006-01-02"); got != want {
		t.Fatalf("webhook decision ovulation date %q must equal dashboard path date %q", got, want)
	}
}

// TestNotifyUsesOwnerPersistedTimezone drives the persisted-timezone path end to
// end: an owner with a persisted zone is scanned and its decision runs against
// that zone (the pass completes without error), covering resolveOwnerLocation's
// success return from within RunOnce.
func TestNotifyUsesOwnerPersistedTimezone(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	record := dueRecord(1, "https://a.example/hook", now, 26)
	record.Timezone = "America/New_York"
	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}}
	logs := stubLogReader{byUser: map[uint][]models.DailyLog{1: {periodStartLog(1, *record.LastPeriodStart)}}}
	deliverer := &stubDeliverer{}
	service := newTestNotifyService(repo, logs, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce with a persisted owner timezone: %v", err)
	}
	if report.OwnersScanned != 1 {
		t.Fatalf("expected 1 owner scanned, got %d", report.OwnersScanned)
	}
}

// TestNotifyKeepsThePregnancyPauseWhenTomorrowsCycleStartIsLogged pins the one
// surface that speaks outside the instance to the timeline the owner sees. The
// notify pass loads the owner's WHOLE stored history, while the dashboard and
// the .ics feed pass a set already bounded at today; ResolvePregnancyPause lifts
// a pause on any cycle start later than the positive test and has no today of
// its own, and manual entry permits a start up to two days ahead. So a positive
// test today plus a start recorded for tomorrow left the owner reading "paused"
// on every screen while this pass decided the pregnancy was over and sent
// period-soon to their endpoint. Nothing may leave, and no watermark may be
// claimed for what did not leave.
func TestNotifyKeepsThePregnancyPauseWhenTomorrowsCycleStartIsLogged(t *testing.T) {
	now := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	today := notifyDay(2026, time.March, 12)
	record := dueRecord(1, "https://a.example/hook", now, 26)

	history := []models.DailyLog{
		periodStartLog(1, *record.LastPeriodStart),
		{UserID: 1, Date: today, PregnancyTest: models.PregnancyTestPositive},
		// Permitted by manualCycleStartFutureDays (up to two days ahead), and not
		// part of any timeline that has happened yet.
		periodStartLog(1, today.AddDate(0, 0, 1)),
	}

	repo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{record}}
	deliverer := &stubDeliverer{}
	service := newTestNotifyService(repo, stubLogReader{byUser: map[uint][]models.DailyLog{1: history}}, stubDecryptor{}, deliverer)

	report, err := service.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if report.Due != 0 || report.Sent != 0 {
		t.Fatalf("a paused owner must produce no reminder at all, got due=%d sent=%d", report.Due, report.Sent)
	}
	if len(deliverer.deliveries()) != 0 {
		t.Fatalf("delivered a reminder for a paused owner: %#v", deliverer.deliveries())
	}
	if len(repo.writes()) != 0 {
		t.Fatalf("claimed a watermark for a reminder that never left: %#v", repo.writes())
	}
	if report.SkippedIdempotent != 0 {
		t.Fatalf("the pause is a suppression, not a watermark skip (skipped=%d)", report.SkippedIdempotent)
	}

	// Control: the same owner, the same instant, with the positive test BEFORE
	// the recorded cycle start. That is a real resumption, so the pass must speak
	// — otherwise this case would be green against a pass that had simply
	// stopped sending anything, or against a fixture that was never due.
	resumedRecord := dueRecord(1, "https://a.example/hook", now, 26)
	resumedHistory := []models.DailyLog{
		{UserID: 1, Date: today.AddDate(0, 0, -30), PregnancyTest: models.PregnancyTestPositive},
		periodStartLog(1, *resumedRecord.LastPeriodStart),
	}
	resumedRepo := &stubNotifyRepo{records: []models.WebhookNotifyRecord{resumedRecord}}
	resumedDeliverer := &stubDeliverer{}
	resumedService := newTestNotifyService(resumedRepo, stubLogReader{byUser: map[uint][]models.DailyLog{1: resumedHistory}}, stubDecryptor{}, resumedDeliverer)

	resumedReport, err := resumedService.RunOnce(context.Background(), now, time.UTC, false)
	if err != nil {
		t.Fatalf("RunOnce after a real resumption: %v", err)
	}
	if resumedReport.Sent == 0 {
		t.Fatalf("a cycle start already in the past lifts the pause, expected a reminder, got due=%d sent=%d", resumedReport.Due, resumedReport.Sent)
	}
}
