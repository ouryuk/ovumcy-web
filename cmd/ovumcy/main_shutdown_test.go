package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/ovumcy/ovumcy-web/internal/db"
	"gorm.io/gorm"
)

// TestCloseDatabaseClosesUnderlyingConnection verifies the close-on-exit
// path actually releases the database: after closeDatabase the underlying
// *sql.DB must reject further use, so SQLite has checkpointed its WAL and
// freed the file before process exit.
func TestCloseDatabaseClosesUnderlyingConnection(t *testing.T) {
	database, err := db.OpenDatabase(db.Config{Driver: db.DriverSQLite, SQLitePath: filepath.Join(t.TempDir(), "close-test.db")})
	if err != nil {
		t.Fatalf("OpenDatabase() unexpected error: %v", err)
	}

	closeDatabase(database)

	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("database.DB() unexpected error: %v", err)
	}
	if err := sqlDB.Ping(); err == nil {
		t.Fatal("expected Ping to fail after closeDatabase, got nil")
	}

	// A second close must stay quiet (idempotent exit path).
	closeDatabase(database)
}

// TestRunServerReturnsListenError pins the failure exit path: when the listener
// cannot bind, runServer returns the error. runServer no longer closes the
// database itself (main sequences closeDatabase after the scheduler drain, on
// this same exit path); this test asserts the error is surfaced and that main's
// subsequent closeDatabase still checkpoints and closes it, so SQLite releases
// the file even on a failed start.
func TestRunServerReturnsListenError(t *testing.T) {
	database, err := db.OpenDatabase(db.Config{Driver: db.DriverSQLite, SQLitePath: filepath.Join(t.TempDir(), "runserver-err.db")})
	if err != nil {
		t.Fatalf("OpenDatabase() unexpected error: %v", err)
	}
	app := fiber.New()

	if err := runServer(app, "256.256.256.256:0"); err == nil {
		t.Fatal("expected runServer to fail on an unbindable address")
	}

	// main closes the DB after runServer returns on both exit paths; mirror that.
	closeDatabase(database)

	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("database.DB() unexpected error: %v", err)
	}
	if err := sqlDB.Ping(); err == nil {
		t.Fatal("expected database to be closed after main's post-runServer close")
	}
}

// TestRunServerReturnsAfterGracefulStop pins the graceful exit path: Listen
// returns nil after a graceful stop and hands control back to the caller. The
// stop is issued only after a full HTTP exchange against the bound listener
// completes. A bare dial is not enough: the kernel listener exists before
// Listen enters Serve, so a dial can succeed while fasthttp has no registered
// listener yet, and a Shutdown issued in that window returns nil without
// stopping anything (fasthttp's ShutdownWithContext no-ops when s.ln is nil) —
// the stop is lost and Listen hangs forever (the 30s CI flake). A served
// response proves the accept loop is running, which is the precondition for
// Shutdown to take effect. The DB close now happens in main after runServer
// returns; this test mirrors that final close and asserts the file is released.
func TestRunServerReturnsAfterGracefulStop(t *testing.T) {
	database, err := db.OpenDatabase(db.Config{Driver: db.DriverSQLite, SQLitePath: filepath.Join(t.TempDir(), "runserver-stop.db")})
	if err != nil {
		t.Fatalf("OpenDatabase() unexpected error: %v", err)
	}
	app := fiber.New()

	addrCh := make(chan string, 1)
	app.Hooks().OnListen(func(listenData fiber.ListenData) error {
		addrCh <- net.JoinHostPort(listenData.Host, listenData.Port)
		return nil
	})
	go func() {
		address := <-addrCh
		for {
			conn, dialErr := net.Dial("tcp", address)
			if dialErr != nil {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			// HTTP/1.0 implies Connection: close, so the server ends the
			// exchange and io.Copy returns once the response is written.
			_, _ = conn.Write([]byte("GET / HTTP/1.0\r\n\r\n"))
			served, _ := io.Copy(io.Discard, conn)
			_ = conn.Close()
			if served == 0 {
				// No response bytes: the accept loop may not be running
				// yet, so a stop now could be silently lost. Retry.
				time.Sleep(10 * time.Millisecond)
				continue
			}
			_ = app.Shutdown()
			return
		}
	}()

	done := make(chan error, 1)
	go func() { done <- runServer(app, "127.0.0.1:0") }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runServer after graceful stop: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("runServer did not return within 30s of the graceful stop")
	}

	// main closes the DB after runServer returns (after the scheduler drain).
	closeDatabase(database)

	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("database.DB() unexpected error: %v", err)
	}
	if err := sqlDB.Ping(); err == nil {
		t.Fatal("expected database to be closed after main's post-runServer close")
	}
}

// TestRetryShutdownBridgesBootWindow pins the boot-window hardening: a single
// app.ShutdownWithContext call is a silent no-op while fasthttp's s.ln is
// still nil (the gap between fiber's net.Listen and fasthttp's Serve
// registering the listener) — without a retry, Listen would serve forever
// and runServer would never return. retryShutdown is started against an
// app that has not been Listen'd yet, guaranteeing its first attempts land
// in that gap deterministically (no reliance on real signal timing, unlike
// the actual boot-window race), then Listen is started afterward; the retry
// loop must still notice and bridge the gap once Serve registers the
// listener.
func TestRetryShutdownBridgesBootWindow(t *testing.T) {
	database, err := db.OpenDatabase(db.Config{Driver: db.DriverSQLite, SQLitePath: filepath.Join(t.TempDir(), "boot-window-stop.db")})
	if err != nil {
		t.Fatalf("OpenDatabase() unexpected error: %v", err)
	}
	app := fiber.New()

	served := make(chan struct{})
	go retryShutdown(app, context.Background(), served)

	// Give retryShutdown a few iterations against the not-yet-listening app,
	// so its early attempts are guaranteed genuine no-ops (s.ln == nil).
	time.Sleep(60 * time.Millisecond)

	done := make(chan error, 1)
	go func() {
		err := runServer(app, "127.0.0.1:0")
		close(served)
		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runServer after boot-window stop: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runServer did not return after a boot-window stop; retry did not bridge the gap")
	}

	// main closes the DB after runServer returns; mirror that final close.
	closeDatabase(database)

	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("database.DB() unexpected error: %v", err)
	}
	if err := sqlDB.Ping(); err == nil {
		t.Fatal("expected database to be closed after main's post-runServer close")
	}
}

// TestRetryShutdownReturnsOnContextDeadline pins the ctx.Done() exit: a
// signal that arrives but never sees the server finish (served never
// closes) must still let retryShutdown return once its bounding context
// expires, rather than looping forever.
func TestRetryShutdownReturnsOnContextDeadline(t *testing.T) {
	app := fiber.New()
	served := make(chan struct{}) // deliberately never closed
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()

	done := make(chan struct{})
	go func() {
		retryShutdown(app, ctx, served)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("retryShutdown did not return after its context deadline expired")
	}
}

// TestRetryShutdownLogsPersistentShutdownError pins the error-return branch:
// once the shutdown call itself fails (in production, app.ShutdownWithContext
// returning its context error while a connection is still open), retryShutdown
// must log the failure and stop retrying rather than spinning on a shutdown
// that will never succeed.
//
// The shutdown func is injected (retryShutdownFunc, the exact loop production's
// retryShutdown runs) so the error is produced deterministically. The previous
// version drove a real listener + a raw connection and relied on fasthttp still
// counting that connection as open at the instant of the stop call to force the
// error; under a loaded runner the stop could win the race against fasthttp's
// accept loop, leave open == 0, and return nil — no error, no log — flaking the
// assertion. A stub shutdown removes that timing dependence entirely while still
// exercising the real loop: it no-ops twice (the boot-window path) before
// failing, proving retryShutdown retries, then logs and terminates on the error.
func TestRetryShutdownLogsPersistentShutdownError(t *testing.T) {
	var buffer bytes.Buffer
	log.SetOutput(&buffer)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	shutdownErr := errors.New("shutdown context deadline exceeded")
	var calls int
	shutdown := func(context.Context) error {
		calls++
		if calls <= 2 {
			return nil // boot-window no-op: keep retrying
		}
		return shutdownErr
	}

	served := make(chan struct{}) // never closed: only the error may end the loop
	done := make(chan struct{})
	go func() {
		defer close(done)
		// A tiny interval keeps the two no-op retries instant; the loop still
		// exits on the injected error, not on the tick or the context.
		retryShutdownFunc(shutdown, context.Background(), served, time.Millisecond)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("retryShutdown did not terminate after a persistent shutdown error")
	}

	if calls != 3 {
		t.Fatalf("shutdown call count = %d, want 3 (two boot-window no-ops then the failure)", calls)
	}
	if got := buffer.String(); !strings.Contains(got, "server shutdown failed") ||
		!strings.Contains(got, shutdownErr.Error()) {
		t.Fatalf("expected a logged shutdown failure carrying %q, got %q", shutdownErr, got)
	}
}

// TestInstallGracefulShutdownReturnsSignalContextAndStop covers the wiring
// contract cross-platform (the SIGTERM self-delivery test below is Linux-only):
// installGracefulShutdown returns a non-nil signal context (observed by the
// reminder scheduler) plus a stop function, and calling the stop function
// cancels that context and unblocks the internal goroutine. served is closed up
// front so the goroutine's retryShutdown returns promptly once the stop fires.
func TestInstallGracefulShutdownReturnsSignalContextAndStop(t *testing.T) {
	app := fiber.New()
	served := make(chan struct{})
	close(served) // retryShutdown returns as soon as it observes served closed

	sigCtx, stopSignals := installGracefulShutdown(app, served)
	if sigCtx == nil {
		t.Fatal("expected a non-nil signal context for the scheduler to observe")
	}
	if stopSignals == nil {
		t.Fatal("expected a non-nil stop function")
	}

	select {
	case <-sigCtx.Done():
		t.Fatal("signal context should still be live before stop is called or a signal arrives")
	default:
	}

	stopSignals() // cancels sigCtx and unblocks the internal goroutine

	select {
	case <-sigCtx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("stop function did not cancel the signal context")
	}
}

// TestInstallGracefulShutdownBridgesSIGTERM pins the signal-wiring itself:
// a real SIGTERM delivered to the process must reach retryShutdown through
// installGracefulShutdown's goroutine, not just via a direct call to
// retryShutdown (as the other regressions in this file exercise). os.Process
// only supports delivering os.Kill on windows (any other signal, including
// SIGTERM, returns "not supported by windows"), so this is validated on
// Linux (dev container / CI) and skipped on windows.
func TestInstallGracefulShutdownBridgesSIGTERM(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SIGTERM self-delivery is not supported by the Go runtime on windows; validated in Linux CI")
	}

	database, err := db.OpenDatabase(db.Config{Driver: db.DriverSQLite, SQLitePath: filepath.Join(t.TempDir(), "sigterm-stop.db")})
	if err != nil {
		t.Fatalf("OpenDatabase() unexpected error: %v", err)
	}
	app := fiber.New()

	served := make(chan struct{})
	_, stopSignals := installGracefulShutdown(app, served)
	defer stopSignals()

	addrCh := make(chan string, 1)
	app.Hooks().OnListen(func(listenData fiber.ListenData) error {
		addrCh <- net.JoinHostPort(listenData.Host, listenData.Port)
		return nil
	})

	done := make(chan error, 1)
	go func() {
		err := runServer(app, "127.0.0.1:0")
		close(served)
		done <- err
	}()
	<-addrCh

	proc, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatalf("os.FindProcess() unexpected error: %v", err)
	}
	if err := proc.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("failed to deliver SIGTERM to self: %v", err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runServer after SIGTERM: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("runServer did not return after SIGTERM within 15s")
	}

	// main closes the DB after runServer returns; mirror that final close.
	closeDatabase(database)

	sqlDB, err := database.DB()
	if err != nil {
		t.Fatalf("database.DB() unexpected error: %v", err)
	}
	if err := sqlDB.Ping(); err == nil {
		t.Fatal("expected database to be closed after a SIGTERM-triggered stop")
	}
}

// TestCloseDatabaseLogsWhenPoolUnavailable covers the defensive branch: a
// gorm handle without a connection pool cannot be closed, and closeDatabase
// must log instead of panicking.
func TestCloseDatabaseLogsWhenPoolUnavailable(t *testing.T) {
	var buffer bytes.Buffer
	log.SetOutput(&buffer)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	closeDatabase(&gorm.DB{Config: &gorm.Config{}})

	if !strings.Contains(buffer.String(), "database close:") {
		t.Fatalf("expected close failure to be logged, got %q", buffer.String())
	}
}
