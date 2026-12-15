package services

import (
	"context"
	"errors"
	"testing"

	"github.com/ovumcy/ovumcy-web/internal/models"
	"github.com/ovumcy/ovumcy-web/internal/security"
)

// TestCalendarFeedRestoreFencePropagatesTheUnanchoredStampReadFailure closes
// the gap the plain database-failure test above leaves: that one sets a
// KEYLESS getErr, which fails the token read at the top of Enforce before the
// both-empty branch is ever reached, so it can never exercise
// unanchoredHistory's own error return. Here the anchor and the token are both
// a genuine "not found", so Enforce reaches the both-empty branch, and only
// the STAMP read fails. A database that cannot answer this one Get must fail
// the boot exactly like any other storage error — never be misread as "no
// stamp, first boot" — and must disarm and record nothing.
func TestCalendarFeedRestoreFencePropagatesTheUnanchoredStampReadFailure(t *testing.T) {
	stampReadFailure := errors.New("app_state read failed for the unanchored stamp")
	appState := &stubFenceAppState{
		values: map[string]string{},
		getErrByKey: map[string]error{
			models.AppStateKeyCalendarFeedFenceUnanchored: stampReadFailure,
		},
	}
	users := &stubFenceUserStore{disarmed: 9}
	anchor := &stubFenceAnchor{}

	outcome, err := NewCalendarFeedRestoreFence(appState, users, anchor).Enforce(context.Background())
	if !errors.Is(err, stampReadFailure) {
		t.Fatalf("expected the unanchored-stamp read failure, got %v", err)
	}
	if outcome != (CalendarFeedRestoreFenceOutcome{}) {
		t.Fatalf("a database failure must not report a decided outcome, got %+v", outcome)
	}
	if users.callCount != 0 {
		t.Fatalf("a read failure must disarm nothing, got %d disarm(s)", users.callCount)
	}
	if len(appState.values) != 0 || anchor.written != "" {
		t.Fatalf("a read failure must record nothing, appState=%v anchor=%q", appState.values, anchor.written)
	}
}

// TestCalendarFeedRestoreFenceUnanchoredBootStampsTheDatabase pins the write
// half of the unanchored stamp. A boot with no usable fence has nowhere outside
// the database to leave a token, so the database itself has to carry the fact
// that this happened: without it, a backup taken from an unfenced instance is
// indistinguishable from one taken by an instance that never served, and the
// first boot that finally has a fence adopts its armed rows.
func TestCalendarFeedRestoreFenceUnanchoredBootStampsTheDatabase(t *testing.T) {
	appState := &stubFenceAppState{}
	users := &stubFenceUserStore{disarmed: 2}

	outcome, err := NewCalendarFeedRestoreFence(appState, users, &stubFenceAnchor{
		readErr: security.ErrCalendarFeedFenceNotConfigured,
	}).Enforce(context.Background())
	if err != nil {
		t.Fatalf("an unconfigured fence is an operator state, not a boot failure: %v", err)
	}
	if !outcome.Unanchored || outcome.DisarmedFeeds != 2 {
		t.Fatalf("expected the unanchored disarm of both rows, got %+v", outcome)
	}
	if !appState.has(models.AppStateKeyCalendarFeedFenceUnanchored) {
		t.Fatal("the boot ran without a fence and left nothing in the database saying so: a later restore of a backup taken now cannot be told from a first boot")
	}
	if appState.has(models.AppStateKeyCalendarFeedRestoreFence) {
		t.Fatal("no fence token may remain on this path: nothing outside the database holds its other half, so anything left here is a token the next boot could read as agreement")
	}
}

// TestCalendarFeedRestoreFenceUnanchoredBootDropsTheDatabaseHalf is the finding.
// A FENCED instance that loses CALENDAR_FEED_FENCE_PATH for a start while its
// data volume — and the fence file on it — is kept would leave both halves
// holding the same token: nothing during an unfenced period advances either
// half, so a backup taken then and restored beside the untouched file compares
// equal, continuity holds, and the stamp is never consulted because it is read
// only where both halves are empty. Dropping the database half is what turns the
// file's return into a disagreement.
func TestCalendarFeedRestoreFenceUnanchoredBootDropsTheDatabaseHalf(t *testing.T) {
	journal := []string{}
	appState := &stubFenceAppState{
		values:  map[string]string{models.AppStateKeyCalendarFeedRestoreFence: fenceTestToken},
		journal: &journal,
	}
	users := &stubFenceUserStore{disarmed: 2, journal: &journal}
	// A CONFIGURED fence that cannot be read — the shape of a lost mount. Not
	// ErrCalendarFeedFenceNotConfigured, so the drop is pinned for every
	// unanchored cause rather than only for the unset variable.
	anchor := &stubFenceAnchor{readErr: errors.New("permission denied"), journal: &journal}

	outcome, err := NewCalendarFeedRestoreFence(appState, users, anchor).Enforce(context.Background())
	if err != nil {
		t.Fatalf("an unreadable fence is an operator state, not a boot failure: %v", err)
	}
	if !outcome.Unanchored || outcome.DisarmedFeeds != 2 {
		t.Fatalf("expected the unanchored disarm of both rows, got %+v", outcome)
	}
	if appState.has(models.AppStateKeyCalendarFeedRestoreFence) {
		t.Fatal("the database half of the token survived an unanchored start: a fence file kept across this gap would still compare equal on its return, and the stamp is never read there")
	}
	if !appState.has(models.AppStateKeyCalendarFeedFenceUnanchored) {
		t.Fatal("the boot ran without a fence and left nothing in the database saying so")
	}
	if want := []string{"disarm", "delete", "set"}; !equalStrings(journal, want) {
		t.Fatalf("order is disarm → drop the token → stamp: the disarm first so a boot that fails there changes nothing, the token before the stamp so a crash between them leaves a database the next fenced boot reads as a disagreement; got %v, want %v", journal, want)
	}
}

// TestCalendarFeedRestoreFenceUnanchoredTokenDropFailureFailsTheBoot pins the
// drop as a database write like the stamp beside it: a database that cannot
// erase the half whose partner this start could not read is not an operator
// state to boot through, and starting anyway would leave exactly the agreeing
// pair the drop exists to break. Nothing after it runs.
func TestCalendarFeedRestoreFenceUnanchoredTokenDropFailureFailsTheBoot(t *testing.T) {
	journal := []string{}
	dropFailure := errors.New("app_state delete refused")
	appState := &stubFenceAppState{
		values:    map[string]string{models.AppStateKeyCalendarFeedRestoreFence: fenceTestToken},
		deleteErr: dropFailure,
		journal:   &journal,
	}
	users := &stubFenceUserStore{disarmed: 2, journal: &journal}
	anchor := &stubFenceAnchor{readErr: errors.New("permission denied"), journal: &journal}

	outcome, err := NewCalendarFeedRestoreFence(appState, users, anchor).Enforce(context.Background())
	if !errors.Is(err, dropFailure) {
		t.Fatalf("expected the drop failure to reach the caller, got %v", err)
	}
	if !outcome.Unanchored {
		t.Fatalf("the outcome must still say what this boot was, got %+v", outcome)
	}
	if appState.has(models.AppStateKeyCalendarFeedFenceUnanchored) {
		t.Fatal("a stamp beside a token that still matches the file is the state the drop exists to prevent, and the stamp is not read there")
	}
	if !appState.has(models.AppStateKeyCalendarFeedRestoreFence) {
		t.Fatal("the drop failed, so the token must still be there: a test that passes over a token the stub removed anyway proves nothing")
	}
	if want := []string{"disarm"}; !equalStrings(journal, want) {
		t.Fatalf("a failed drop must record nothing else, got %v", journal)
	}
}

// TestCalendarFeedRestoreFenceUnanchoredStampFailureFailsTheBoot pins the
// choice made where the two failure classes meet. The anchor being unusable is
// deliberately NOT a boot failure — an unmounted volume is an ordinary operator
// state. The database refusing to record that fact is: an instance that serves
// unanchored and leaves no evidence is exactly the state the stamp exists to
// prevent, so it is returned rather than logged and stepped over.
func TestCalendarFeedRestoreFenceUnanchoredStampFailureFailsTheBoot(t *testing.T) {
	stampFailure := errors.New("app_state write refused")
	users := &stubFenceUserStore{disarmed: 1}

	outcome, err := NewCalendarFeedRestoreFence(
		&stubFenceAppState{setErr: stampFailure},
		users,
		&stubFenceAnchor{readErr: security.ErrCalendarFeedFenceNotConfigured},
	).Enforce(context.Background())
	if !errors.Is(err, stampFailure) {
		t.Fatalf("expected the stamp failure to reach the caller, got %v", err)
	}
	if !outcome.Unanchored {
		t.Fatalf("the outcome must still say what this boot was, got %+v", outcome)
	}
	if users.callCount != 1 {
		t.Fatalf("the disarm runs before the stamp, so a failed stamp still leaves the feeds down, got %d disarm calls", users.callCount)
	}
}

// TestCalendarFeedRestoreFenceUnanchoredDisarmFailurePropagates pins the
// disarm-error branch inside disarmUnanchored itself, reached when the ANCHOR
// cannot be read rather than when the halves disagree or a stamped history is
// found (those are TestCalendarFeedRestoreFencePropagatesDatabaseFailures and
// TestCalendarFeedRestoreFenceUnanchoredHistoryDisarmFailurePropagates below).
// Neither write runs before a disarm that succeeded: a boot that fails at the
// disarm leaves the database exactly as it found it — no stamp, and the token
// untouched — so the next start with the fence back reads continuity, because a
// failed boot served nothing and lost nothing.
func TestCalendarFeedRestoreFenceUnanchoredDisarmFailurePropagates(t *testing.T) {
	journal := []string{}
	disarmFailure := errors.New("disarm failed")
	appState := &stubFenceAppState{
		values:  map[string]string{models.AppStateKeyCalendarFeedRestoreFence: fenceTestToken},
		journal: &journal,
	}
	users := &stubFenceUserStore{disarmErr: disarmFailure, journal: &journal}
	anchor := &stubFenceAnchor{readErr: security.ErrCalendarFeedFenceNotConfigured}

	outcome, err := NewCalendarFeedRestoreFence(appState, users, anchor).Enforce(context.Background())
	if !errors.Is(err, disarmFailure) {
		t.Fatalf("expected the disarm failure, got %v", err)
	}
	if !outcome.Unanchored {
		t.Fatalf("expected Unanchored, got %+v", outcome)
	}
	if appState.has(models.AppStateKeyCalendarFeedFenceUnanchored) {
		t.Fatal("a failed disarm must leave no stamp: the database would otherwise say this boot completed an unanchored pass it never finished")
	}
	if !appState.has(models.AppStateKeyCalendarFeedRestoreFence) {
		t.Fatal("a failed disarm must leave the token too: dropping it first would cost every owner a subscribe URL on the next start with the fence back, for a boot that served nothing")
	}
	if want := []string{"disarm"}; !equalStrings(journal, want) {
		t.Fatalf("a failed disarm must record nothing else, got %v", journal)
	}
}

// TestCalendarFeedRestoreFenceEmptyHalvesOverAStampedDatabaseDisarm is the
// finding itself, at the unit layer: both halves empty is the signature of a
// first boot AND of a restore of a backup taken while the instance had no
// fence. The stamp is what separates them, and the stamped case has to be
// answered the same way any other unprovable continuity is.
//
// Its opposite — both halves empty, no stamp, nothing disarmed — is pinned by
// TestCalendarFeedRestoreFenceFirstBootArmsWithoutDisarming above; the two are
// the pair, and losing either would let this branch collapse into one answer.
func TestCalendarFeedRestoreFenceEmptyHalvesOverAStampedDatabaseDisarm(t *testing.T) {
	journal := []string{}
	appState := &stubFenceAppState{
		values:  map[string]string{models.AppStateKeyCalendarFeedFenceUnanchored: "booted without a usable fence"},
		journal: &journal,
	}
	users := &stubFenceUserStore{disarmed: 3, journal: &journal}
	anchor := &stubFenceAnchor{journal: &journal}

	outcome, err := NewCalendarFeedRestoreFence(appState, users, anchor).Enforce(context.Background())
	if err != nil {
		t.Fatalf("Enforce: %v", err)
	}
	if !outcome.ContinuityBroken || !outcome.UnanchoredHistory || outcome.FirstBoot {
		t.Fatalf("a stamped database with two empty halves is not a first boot, got %+v", outcome)
	}
	if outcome.DisarmedFeeds != 3 {
		t.Fatalf("every armed row must go, got %d", outcome.DisarmedFeeds)
	}
	if anchor.written == "" || appState.values[models.AppStateKeyCalendarFeedRestoreFence] != anchor.written {
		t.Fatalf("the pass must arm the fence it just answered for: file=%q database=%q", anchor.written, appState.values[models.AppStateKeyCalendarFeedRestoreFence])
	}
	if appState.has(models.AppStateKeyCalendarFeedFenceUnanchored) {
		t.Fatal(`the stamp must be gone once it has been answered for: a stamp left behind is inert while the halves agree (read only where both are empty), so erasure is hygiene that keeps the stamp meaning "the last boot ran unanchored," not a guard against a disarm loop`)
	}
	if want := []string{"disarm", "anchor", "set", "delete"}; !equalStrings(journal, want) {
		t.Fatalf("the disarm has to precede the token, and the token the erasure:\n got %v\nwant %v", journal, want)
	}
}

// TestCalendarFeedRestoreFenceStampErasureFailureFailsTheBoot keeps the last
// write of that sequence honest. There is no end-to-end effect to observe when
// the erasure is skipped — a stamp left beside two agreeing halves is never
// read again, because the stamp is consulted only where both halves are empty
// — so this is the only place the step is measured, and it is stated here
// rather than dressed up as a scenario that does not exist.
func TestCalendarFeedRestoreFenceStampErasureFailureFailsTheBoot(t *testing.T) {
	erasureFailure := errors.New("app_state delete refused")
	appState := &stubFenceAppState{
		values:    map[string]string{models.AppStateKeyCalendarFeedFenceUnanchored: "booted without a usable fence"},
		deleteErr: erasureFailure,
	}

	if _, err := NewCalendarFeedRestoreFence(
		appState, &stubFenceUserStore{disarmed: 1}, &stubFenceAnchor{},
	).Enforce(context.Background()); !errors.Is(err, erasureFailure) {
		t.Fatalf("expected the erasure failure to reach the caller, got %v", err)
	}
}

// TestCalendarFeedRestoreFenceUnanchoredHistoryDisarmFailurePropagates covers
// the disarm-error branch INSIDE the both-halves-empty-with-a-stamp path,
// which TestCalendarFeedRestoreFencePropagatesDatabaseFailures's disarm case
// cannot reach: that one runs with a disagreeing pair, not two empty halves
// over a stamp. A failed disarm here must fail the boot like every other
// disarm failure, keep BOTH outcome flags for a caller that only checks the
// error, and record nothing else — the crash-safety this pass relies on
// assumes the disarm ran to completion before either half of a new token is
// written.
func TestCalendarFeedRestoreFenceUnanchoredHistoryDisarmFailurePropagates(t *testing.T) {
	journal := []string{}
	disarmFailure := errors.New("disarm failed")
	appState := &stubFenceAppState{
		values:  map[string]string{models.AppStateKeyCalendarFeedFenceUnanchored: "booted without a usable fence"},
		journal: &journal,
	}
	users := &stubFenceUserStore{disarmErr: disarmFailure, journal: &journal}
	anchor := &stubFenceAnchor{journal: &journal}

	outcome, err := NewCalendarFeedRestoreFence(appState, users, anchor).Enforce(context.Background())
	if !errors.Is(err, disarmFailure) {
		t.Fatalf("expected the disarm failure, got %v", err)
	}
	if !outcome.ContinuityBroken || !outcome.UnanchoredHistory {
		t.Fatalf("expected ContinuityBroken and UnanchoredHistory both set, got %+v", outcome)
	}
	if want := []string{"disarm"}; !equalStrings(journal, want) {
		t.Fatalf("a failed disarm must record nothing else, got %v", journal)
	}
}

// TestCalendarFeedRestoreFenceIgnoresAStaleStampWhenTheHalvesAgree is the pin
// against the obvious over-correction: reading the stamp everywhere instead of
// only where both halves are empty. A stamp can outlive the pass that should
// have erased it — a crash between the token write and the erasure leaves
// exactly that — and a fence that consulted it on every start would answer a
// routine restart by disarming every armed feed, forever. Agreement between the
// two halves is proof of continuity on its own; nothing overrides it.
func TestCalendarFeedRestoreFenceIgnoresAStaleStampWhenTheHalvesAgree(t *testing.T) {
	appState := &stubFenceAppState{values: map[string]string{
		models.AppStateKeyCalendarFeedRestoreFence:    fenceTestToken,
		models.AppStateKeyCalendarFeedFenceUnanchored: "left behind by an older run",
	}}
	users := &stubFenceUserStore{disarmed: 4}

	outcome, err := NewCalendarFeedRestoreFence(
		appState, users, &stubFenceAnchor{value: fenceTestToken, found: true},
	).Enforce(context.Background())
	if err != nil {
		t.Fatalf("Enforce: %v", err)
	}
	if outcome != (CalendarFeedRestoreFenceOutcome{}) {
		t.Fatalf("two halves holding the same token is a routine restart, got %+v", outcome)
	}
	if users.callCount != 0 {
		t.Fatalf("a stale stamp must not turn every start into a disarm-all, got %d disarm calls", users.callCount)
	}
}
