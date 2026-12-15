package services

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ovumcy/ovumcy-web/internal/models"
	"github.com/ovumcy/ovumcy-web/internal/security"
)

// TestCalendarFeedRestoreFenceAdvanceMovesBothHalvesTogether pins what makes
// the boot comparison able to see a restore at all. A token minted once per
// boot agrees with any backup taken during that same boot — and the supported
// procedure takes the backup with the app stopped, so that is the ordinary
// case, not a corner. Advancing on the change itself is what puts the backup's
// copy behind the file's.
func TestCalendarFeedRestoreFenceAdvanceMovesBothHalvesTogether(t *testing.T) {
	appState := &stubFenceAppState{values: map[string]string{
		models.AppStateKeyCalendarFeedRestoreFence: fenceTestToken,
	}}
	anchor := &stubFenceAnchor{value: fenceTestToken, found: true}
	fence := NewCalendarFeedRestoreFence(appState, &stubFenceUserStore{}, anchor)

	if err := fence.Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}

	advanced := appState.values[models.AppStateKeyCalendarFeedRestoreFence]
	if advanced == fenceTestToken || advanced == "" {
		t.Fatalf("the database half must move to a fresh token, got %q", advanced)
	}
	if anchor.written != advanced {
		t.Fatalf("both halves must hold the same token; file %q, app_state %q", anchor.written, advanced)
	}

	// And the boot that follows sees an ordinary restart, not a restore.
	outcome, err := fence.Enforce(context.Background())
	if err != nil {
		t.Fatalf("Enforce after Advance: %v", err)
	}
	if outcome != (CalendarFeedRestoreFenceOutcome{}) {
		t.Fatalf("a boot after an advance must be a no-op, got %+v", outcome)
	}
}

// TestCalendarFeedRestoreFenceAdvanceRecordsNothingWithoutAFence pins the
// opposite of the case below, and the two only make sense together. A fence
// that is not CONFIGURED needs no record at all: Enforce's unanchored path
// already disarms every armed feed on every boot, so writing the database half
// alone would add a per-request write and a disagreement nothing ever reads.
// A fence that is configured but unwritable is the case below, and there the
// database half moving alone IS the answer.
func TestCalendarFeedRestoreFenceAdvanceRecordsNothingWithoutAFence(t *testing.T) {
	appState := &stubFenceAppState{values: map[string]string{}}
	anchor := &stubFenceAnchor{writeErr: security.ErrCalendarFeedFenceNotConfigured}
	fence := NewCalendarFeedRestoreFence(appState, &stubFenceUserStore{}, anchor)

	if err := fence.Advance(context.Background()); err != nil {
		t.Fatalf("an unconfigured fence must not fail a revocation: %v", err)
	}
	if len(appState.values) != 0 {
		t.Fatalf("an unconfigured fence must record nothing, got %v", appState.values)
	}
	if anchor.written != "" {
		t.Fatalf("an unconfigured fence must write no file, got %q", anchor.written)
	}
}

// TestCalendarFeedRestoreFenceAdvanceBreaksTheFenceWhenTheFileRefuses pins the
// fail-closed half. An owner revoking a feed must not be refused because a
// volume could not be written, and the revocation must not be reported as
// durable when it is not. Letting the database half move on ALONE satisfies
// both: the call succeeds, the halves now disagree, and the next boot answers
// that by disarming every feed.
func TestCalendarFeedRestoreFenceAdvanceBreaksTheFenceWhenTheFileRefuses(t *testing.T) {
	appState := &stubFenceAppState{values: map[string]string{
		models.AppStateKeyCalendarFeedRestoreFence: fenceTestToken,
	}}
	anchor := &stubFenceAnchor{value: fenceTestToken, found: true, writeErr: errors.New("read-only file system")}
	// Row counts per call, as the real bulk disarm reports them: the rows go on
	// the first pass and the second finds none.
	users := &countingFenceUserStore{counts: []int64{2, 0}}
	fence := NewCalendarFeedRestoreFence(appState, users, anchor)

	if err := fence.Advance(context.Background()); err != nil {
		t.Fatalf("a revocation must not fail because the fence file refused: %v", err)
	}
	if anchor.value != fenceTestToken {
		t.Fatalf("the file half must be left where it was, got %q", anchor.value)
	}
	if appState.values[models.AppStateKeyCalendarFeedRestoreFence] == fenceTestToken {
		t.Fatal("the database half must move on alone, so the halves disagree")
	}

	outcome, err := fence.Enforce(context.Background())
	if err != nil {
		t.Fatalf("Enforce: %v", err)
	}
	if !outcome.Unanchored || outcome.DisarmedFeeds != 2 {
		t.Fatalf("the next boot must disarm; got %+v", outcome)
	}
}

// TestCalendarFeedRestoreFenceConcurrentAdvancesLeaveTheHalvesAgreeing pins the
// one thing the two writes cannot be trusted to do on their own. They run one
// after the other, so without serialization two concurrent revocations can land
// as the file from one and the marker from the other — halves that disagree
// with nothing restored, which the next boot answers by disarming every armed
// feed on the instance. The doubles carry their own locks, so what fails here
// is the fence's serialization and not a data race inside the test.
func TestCalendarFeedRestoreFenceConcurrentAdvancesLeaveTheHalvesAgreeing(t *testing.T) {
	appState := &serializedFenceAppState{}
	anchor := &serializedFenceAnchor{}
	fence := NewCalendarFeedRestoreFence(appState, &stubFenceUserStore{}, anchor)

	var waiting sync.WaitGroup
	for range 16 {
		waiting.Add(1)
		go func() {
			defer waiting.Done()
			if err := fence.Advance(context.Background()); err != nil {
				t.Errorf("Advance: %v", err)
			}
		}()
	}
	waiting.Wait()

	if appState.last() == "" {
		t.Fatal("no advance reached app_state")
	}
	if anchor.last() != appState.last() {
		t.Fatalf("the halves must end on the same token; file %q, app_state %q", anchor.last(), appState.last())
	}
}

// TestCalendarFeedRestoreFenceAdvanceIsMutuallyExclusive states the property
// the end-state test above can only sample: no two advances are ever inside the
// pair of writes at once. It is the positive anchor for that test, because a
// pair of interleaved writes can happen to end on the same token and read as a
// pass — the anchor asserts the mechanism instead of one of its outcomes.
//
// The anchor's Write announces that it was entered and then waits, briefly, for
// a second entrant. A serialized fence cannot produce one, because the second
// caller is still queued on the lock, so the wait times out and that timeout IS
// the proof. An unserialized fence produces it immediately and fails here.
func TestCalendarFeedRestoreFenceAdvanceIsMutuallyExclusive(t *testing.T) {
	anchor := newOverlapDetectingFenceAnchor()
	fence := NewCalendarFeedRestoreFence(&serializedFenceAppState{}, &stubFenceUserStore{}, anchor)

	var waiting sync.WaitGroup
	for range 2 {
		waiting.Add(1)
		go func() {
			defer waiting.Done()
			if err := fence.Advance(context.Background()); err != nil {
				t.Errorf("Advance: %v", err)
			}
		}()
	}

	// Wait for the first caller to be inside, then give the second one the same
	// chance to arrive. Serialized, it cannot: it is queued on the fence's lock
	// while this one is held here.
	<-anchor.arrived
	select {
	case <-anchor.arrived:
		anchor.overlapped.Store(true)
	case <-time.After(500 * time.Millisecond):
	}
	close(anchor.release)
	waiting.Wait()

	if anchor.overlapped.Load() {
		t.Fatal("two advances were inside the pair of writes at once: they can then leave the file holding one token and app_state another, which the next boot disarms every armed feed for")
	}
	// The counter has to have moved, or the anchor was never entered and the
	// assertion above is about nothing.
	if anchor.entries.Load() != 2 {
		t.Fatalf("expected both advances to reach the anchor, got %d", anchor.entries.Load())
	}
}

// overlapDetectingFenceAnchor counts how many callers are inside Write at once,
// and holds the first one there until the test releases it. The wait is a
// handshake rather than a sleep on purpose: a fixed delay would let an
// unserialized fence pass whenever the second goroutine happened to be
// scheduled late, which is the one direction this guard must not be wrong in.
// The bound exists only so a serialized run terminates.
type overlapDetectingFenceAnchor struct {
	mutex      sync.Mutex
	value      string
	inside     atomic.Int32
	entries    atomic.Int32
	overlapped atomic.Bool
	arrived    chan struct{}
	release    chan struct{}
}

func newOverlapDetectingFenceAnchor() *overlapDetectingFenceAnchor {
	return &overlapDetectingFenceAnchor{
		arrived: make(chan struct{}, 2),
		release: make(chan struct{}),
	}
}

func (s *overlapDetectingFenceAnchor) Read() (string, bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.value, s.value != "", nil
}

func (s *overlapDetectingFenceAnchor) Write(value string) error {
	s.entries.Add(1)
	if s.inside.Add(1) > 1 {
		s.overlapped.Store(true)
	}
	s.arrived <- struct{}{}
	// Wait to be released, so the first caller is still INSIDE while the test
	// looks. A serialized fence keeps the second caller on the lock and never
	// closes this, hence the bound.
	select {
	case <-s.release:
	case <-time.After(2 * time.Second):
	}
	s.inside.Add(-1)

	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.value = value
	return nil
}

type serializedFenceAppState struct {
	mutex sync.Mutex
	value string
}

func (s *serializedFenceAppState) Get(_ context.Context, _ string) (string, bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.value, s.value != "", nil
}

func (s *serializedFenceAppState) Set(_ context.Context, _ string, value string) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.value = value
	return nil
}

// Delete completes the interface. This double holds ONE slot — the fence
// token the two concurrency guards drive through Advance and AdvanceConfirmed
// — and neither method ever touches the unanchored stamp, so there is no
// second slot to model. Rather than answer an unmodeled key with a silent
// no-op (a double that "deletes" without deleting anything is vacuous), it
// panics: the day either method starts deleting a key this double does not
// carry, the test doubling for it has to be extended, not stay quietly wrong.
func (s *serializedFenceAppState) Delete(_ context.Context, key string) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if key != models.AppStateKeyCalendarFeedRestoreFence {
		panic("serializedFenceAppState: Delete called for an unmodeled key " + key)
	}
	s.value = ""
	return nil
}

func (s *serializedFenceAppState) last() string {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.value
}

type serializedFenceAnchor struct {
	mutex sync.Mutex
	value string
}

func (s *serializedFenceAnchor) Read() (string, bool, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.value, s.value != "", nil
}

func (s *serializedFenceAnchor) Write(value string) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	s.value = value
	return nil
}

func (s *serializedFenceAnchor) last() string {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.value
}

// TestCalendarFeedRestoreFenceAdvanceConfirmedAdvancesBothHalvesWhenTheyAgree
// is the one case AdvanceConfirmed is willing to move forward from: the two
// halves already hold the SAME token, so nothing stands between this call and
// the server's own boot-time no-op (TestCalendarFeedRestoreFenceAgreementIsANoOp).
func TestCalendarFeedRestoreFenceAdvanceConfirmedAdvancesBothHalvesWhenTheyAgree(t *testing.T) {
	appState := &stubFenceAppState{values: map[string]string{
		models.AppStateKeyCalendarFeedRestoreFence: fenceTestToken,
	}}
	anchor := &stubFenceAnchor{value: fenceTestToken, found: true}
	fence := NewCalendarFeedRestoreFence(appState, &stubFenceUserStore{}, anchor)

	if err := fence.AdvanceConfirmed(context.Background()); err != nil {
		t.Fatalf("AdvanceConfirmed: %v", err)
	}

	advanced := appState.values[models.AppStateKeyCalendarFeedRestoreFence]
	if advanced == fenceTestToken || advanced == "" {
		t.Fatalf("the database half must move to a fresh token, got %q", advanced)
	}
	if anchor.written != advanced {
		t.Fatalf("both halves must hold the same token; file %q, app_state %q", anchor.written, advanced)
	}
}

// TestCalendarFeedFenceStepErrorCarriesBothTheSentinelAndTheCause pins the
// contract every AdvanceConfirmed refusal with an underlying failure rests on:
// errors.Is finds the sentinel that says WHICH step refused and what it left
// behind, and errors.As reaches anything typed inside the cause.
//
// The operator CLI quotes that cause in its refusal, and it used to reach it by
// pulling member [1] out of a two-verb fmt.Errorf's Unwrap() []error — a
// position, not a name, which any later "%w: %w: %w" would have silently
// re-pointed at an unrelated error.
func TestCalendarFeedFenceStepErrorCarriesBothTheSentinelAndTheCause(t *testing.T) {
	cause := &stubFenceTypedCause{detail: "permission denied"}
	err := error(&CalendarFeedFenceStepError{Sentinel: ErrCalendarFeedFenceUnreachable, Cause: cause})

	if !errors.Is(err, ErrCalendarFeedFenceUnreachable) {
		t.Fatalf("the sentinel must stay reachable through errors.Is, got %v", err)
	}
	if errors.Is(err, ErrCalendarFeedFenceHalfAdvanced) {
		t.Fatalf("only the step's OWN sentinel may match, got %v", err)
	}
	var typed *stubFenceTypedCause
	if !errors.As(err, &typed) || typed.detail != "permission denied" {
		t.Fatalf("the cause must stay reachable through errors.As, got %v", err)
	}
	want := ErrCalendarFeedFenceUnreachable.Error() + ": permission denied"
	if err.Error() != want {
		t.Fatalf("step error text:\n got %q\nwant %q", err.Error(), want)
	}
}

// stubFenceTypedCause is a cause with a type of its own, so the test above can
// prove errors.As reaches INTO the cause rather than merely that something is
// wrapped.
type stubFenceTypedCause struct {
	detail string
}

func (err *stubFenceTypedCause) Error() string {
	return err.detail
}

// TestCalendarFeedRestoreFenceAdvanceConfirmedRefusesWithoutAnAnchorAndWritesNothing
// pins the state buildRepositories handed every subcommand before this fix: an
// operator's shell with CALENDAR_FEED_FENCE_PATH unset. Unlike Advance, this
// must be a hard refusal — a caller acting on someone else's behalf must never
// let the database half move on alone.
func TestCalendarFeedRestoreFenceAdvanceConfirmedRefusesWithoutAnAnchorAndWritesNothing(t *testing.T) {
	appState := &stubFenceAppState{values: map[string]string{}}
	anchor := &stubFenceAnchor{readErr: security.ErrCalendarFeedFenceNotConfigured}
	fence := NewCalendarFeedRestoreFence(appState, &stubFenceUserStore{}, anchor)

	err := fence.AdvanceConfirmed(context.Background())
	if !errors.Is(err, ErrCalendarFeedFenceUnreachable) || !errors.Is(err, security.ErrCalendarFeedFenceNotConfigured) {
		t.Fatalf("expected ErrCalendarFeedFenceUnreachable wrapping the not-configured cause, got %v", err)
	}
	if len(appState.values) != 0 {
		t.Fatalf("an unreachable anchor must record no marker, got %v", appState.values)
	}
	if anchor.written != "" {
		t.Fatalf("an unreachable anchor must write no file, got %q", anchor.written)
	}
}

// TestCalendarFeedRestoreFenceAdvanceConfirmedRefusesWhenTheAnchorWriteFailsAndLeavesTheDatabaseHalfAlone
// is the one behaviour that must NOT match Advance: TestCalendarFeedRestoreFenceAdvanceBreaksTheFenceWhenTheFileRefuses
// lets the database half move on alone on the same fake shape, and that is
// exactly the defect AdvanceConfirmed exists to close for an operator-driven
// caller — a removal recorded only inside the database, with the file left
// unable to contradict it.
func TestCalendarFeedRestoreFenceAdvanceConfirmedRefusesWhenTheAnchorWriteFailsAndLeavesTheDatabaseHalfAlone(t *testing.T) {
	appState := &stubFenceAppState{values: map[string]string{
		models.AppStateKeyCalendarFeedRestoreFence: fenceTestToken,
	}}
	anchor := &stubFenceAnchor{value: fenceTestToken, found: true, writeErr: errors.New("read-only file system")}
	fence := NewCalendarFeedRestoreFence(appState, &stubFenceUserStore{}, anchor)

	err := fence.AdvanceConfirmed(context.Background())
	if !errors.Is(err, ErrCalendarFeedFenceUnreachable) {
		t.Fatalf("expected ErrCalendarFeedFenceUnreachable, got %v", err)
	}
	if got := appState.values[models.AppStateKeyCalendarFeedRestoreFence]; got != fenceTestToken {
		t.Fatalf("the database half must NOT move on alone, got %q", got)
	}
	if anchor.value != fenceTestToken {
		t.Fatalf("the file half must be left where it was, got %q", anchor.value)
	}
}

// TestCalendarFeedRestoreFenceAdvanceConfirmedRefusesWhenTheHalvesAreNotAKnownAgreeingPairAndWritesNothing
// covers every shape that is not "both halves already hold the same token":
// a real disagreement, either asymmetric shape, and both halves empty — which
// means the server has never booted with this fence configured, and arming it
// is Enforce's job on a first boot, never an operator command's.
func TestCalendarFeedRestoreFenceAdvanceConfirmedRefusesWhenTheHalvesAreNotAKnownAgreeingPairAndWritesNothing(t *testing.T) {
	cases := []struct {
		name            string
		stored          map[string]string
		anchor          *stubFenceAnchor
		wantAnchorFound bool
		wantStoredFound bool
	}{
		{
			name:            "the halves disagree",
			stored:          map[string]string{models.AppStateKeyCalendarFeedRestoreFence: "an-older-generation"},
			anchor:          &stubFenceAnchor{value: fenceTestToken, found: true},
			wantAnchorFound: true,
			wantStoredFound: true,
		},
		{
			name:            "only the database half has a token",
			stored:          map[string]string{models.AppStateKeyCalendarFeedRestoreFence: fenceTestToken},
			anchor:          &stubFenceAnchor{},
			wantAnchorFound: false,
			wantStoredFound: true,
		},
		{
			name:            "only the file half has a token",
			stored:          map[string]string{},
			anchor:          &stubFenceAnchor{value: fenceTestToken, found: true},
			wantAnchorFound: true,
			wantStoredFound: false,
		},
		{
			name:            "both halves are empty",
			stored:          map[string]string{},
			anchor:          &stubFenceAnchor{},
			wantAnchorFound: false,
			wantStoredFound: false,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			appState := &stubFenceAppState{values: testCase.stored}
			fence := NewCalendarFeedRestoreFence(appState, &stubFenceUserStore{}, testCase.anchor)

			before := map[string]string{}
			for key, value := range testCase.stored {
				before[key] = value
			}

			err := fence.AdvanceConfirmed(context.Background())
			var continuity *CalendarFeedFenceContinuityError
			if !errors.As(err, &continuity) {
				t.Fatalf("expected *CalendarFeedFenceContinuityError, got %v", err)
			}
			if continuity.AnchorFound != testCase.wantAnchorFound || continuity.StoredFound != testCase.wantStoredFound {
				t.Fatalf("expected AnchorFound=%t StoredFound=%t, got %+v", testCase.wantAnchorFound, testCase.wantStoredFound, continuity)
			}
			if got := appState.values; len(got) != len(before) {
				t.Fatalf("a refused advance must write nothing to app_state, before=%v after=%v", before, got)
			}
			for key, value := range before {
				if appState.values[key] != value {
					t.Fatalf("a refused advance must write nothing to app_state, before=%v after=%v", before, appState.values)
				}
			}
			if testCase.anchor.written != "" {
				t.Fatalf("a refused advance must write no file, got %q", testCase.anchor.written)
			}
		})
	}
}

// TestCalendarFeedRestoreFenceAdvanceConfirmedPropagatesADatabaseFailureAfterTheFileHasAlreadyMoved
// pins the one failure this method cannot avoid recording partially: unlike
// the unreachable-anchor path, a database failure here happens AFTER the file
// half has already moved, so the two now disagree — and AdvanceConfirmed
// returns the raw error (never wrapped in ErrCalendarFeedFenceUnreachable,
// which names an ANCHOR failure) because the caller's operation must be
// reported as failed, and the next boot's Enforce is what actually answers
// the disagreement by disarming.
func TestCalendarFeedRestoreFenceAdvanceConfirmedPropagatesADatabaseFailureAfterTheFileHasAlreadyMoved(t *testing.T) {
	refused := errors.New("app_state is unavailable")
	appState := &stubFenceAppState{values: map[string]string{
		models.AppStateKeyCalendarFeedRestoreFence: fenceTestToken,
	}, setErr: refused}
	anchor := &stubFenceAnchor{value: fenceTestToken, found: true}
	fence := NewCalendarFeedRestoreFence(appState, &stubFenceUserStore{}, anchor)

	err := fence.AdvanceConfirmed(context.Background())
	if !errors.Is(err, refused) {
		t.Fatalf("expected the raw app_state failure, got %v", err)
	}
	if !errors.Is(err, ErrCalendarFeedFenceHalfAdvanced) {
		t.Fatalf("a database write failure after the file moved must say so, got %v", err)
	}
	if errors.Is(err, ErrCalendarFeedFenceUnreachable) || errors.Is(err, ErrCalendarFeedFenceMarkerUnavailable) {
		t.Fatal("a database write failure must not be reported as an anchor failure or an unreadable marker")
	}
	if anchor.written == "" || anchor.written == fenceTestToken {
		t.Fatalf("the file half must already have moved to a fresh token, got %q", anchor.written)
	}
	if got := appState.values[models.AppStateKeyCalendarFeedRestoreFence]; got != fenceTestToken {
		t.Fatalf("the database half must be left at its old value, got %q", got)
	}
}

// TestCalendarFeedRestoreFenceAdvanceConfirmedRefusesWhenTheMarkerCannotBeReadAndWritesNothing
// is the read-side counterpart: the anchor is fine, the database cannot
// answer, and the refusal must be typed as exactly that — not as an anchor
// failure, whose remedy (run the CLI elsewhere) would send the operator the
// wrong way — with neither half written.
func TestCalendarFeedRestoreFenceAdvanceConfirmedRefusesWhenTheMarkerCannotBeReadAndWritesNothing(t *testing.T) {
	unreadable := errors.New("app_state read failed")
	appState := &stubFenceAppState{getErr: unreadable}
	anchor := &stubFenceAnchor{value: fenceTestToken, found: true}
	fence := NewCalendarFeedRestoreFence(appState, &stubFenceUserStore{}, anchor)

	err := fence.AdvanceConfirmed(context.Background())
	if !errors.Is(err, ErrCalendarFeedFenceMarkerUnavailable) || !errors.Is(err, unreadable) {
		t.Fatalf("expected ErrCalendarFeedFenceMarkerUnavailable wrapping the read failure, got %v", err)
	}
	if errors.Is(err, ErrCalendarFeedFenceUnreachable) || errors.Is(err, ErrCalendarFeedFenceHalfAdvanced) {
		t.Fatal("an unreadable marker must not be reported as an anchor failure or a half-advanced fence")
	}
	if anchor.written != "" {
		t.Fatalf("an unreadable marker must write no file, got %q", anchor.written)
	}
	if len(appState.values) != 0 {
		t.Fatalf("an unreadable marker must record nothing, got %v", appState.values)
	}
}

// TestCalendarFeedRestoreFenceAdvanceConfirmedSharesTheMutexWithAdvance proves
// the CLI-facing method and the server-facing one serialize against the SAME
// lock. Mixing 8 Advance calls with 8 AdvanceConfirmed calls, unsynchronized,
// could pair a mint from one call with a write from the other and leave the
// halves disagreeing with nothing restored — the same two-writer race
// TestCalendarFeedRestoreFenceConcurrentAdvancesLeaveTheHalvesAgreeing already
// covers for two Advance calls alone. The pair is seeded to already agree,
// because AdvanceConfirmed correctly refusing a never-armed fence is not the
// property under test here and would be indistinguishable from a real bug in
// the loop below.
func TestCalendarFeedRestoreFenceAdvanceConfirmedSharesTheMutexWithAdvance(t *testing.T) {
	appState := &serializedFenceAppState{}
	anchor := &serializedFenceAnchor{}
	fence := NewCalendarFeedRestoreFence(appState, &stubFenceUserStore{}, anchor)

	if err := fence.Advance(context.Background()); err != nil {
		t.Fatalf("seed Advance: %v", err)
	}

	var waiting sync.WaitGroup
	errs := make(chan error, 16)
	for i := range 16 {
		waiting.Add(1)
		go func(i int) {
			defer waiting.Done()
			var err error
			if i%2 == 0 {
				err = fence.Advance(context.Background())
			} else {
				err = fence.AdvanceConfirmed(context.Background())
			}
			if err != nil {
				errs <- err
			}
		}(i)
	}
	waiting.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent advance: %v", err)
	}

	if appState.last() == "" || anchor.last() != appState.last() {
		t.Fatalf("the halves must end agreeing; file %q, app_state %q", anchor.last(), appState.last())
	}
}

// TestCalendarFeedFenceContinuityErrorNamesWhichHalfHeldAMarker pins the text
// the operator CLI falls back to when it cannot classify the shape itself:
// which half held a marker is what tells a never-booted fence from a restored
// one, so the message must carry both flags.
func TestCalendarFeedFenceContinuityErrorNamesWhichHalfHeldAMarker(t *testing.T) {
	got := (&CalendarFeedFenceContinuityError{AnchorFound: true, StoredFound: false}).Error()
	want := "calendar feed restore fence: the file and the database marker are not a known-agreeing pair (file present=true, database present=false)"
	if got != want {
		t.Fatalf("continuity error text:\n got %q\nwant %q", got, want)
	}
}
