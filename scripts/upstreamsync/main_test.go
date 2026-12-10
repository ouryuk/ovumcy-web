// Package upstreamsync holds a hermetic test for scripts/upstream-sync.sh.
//
// The script is the fork's read-only upstream drift check: it fetches the
// upstream remote, reports ahead/behind commit counts and the git merge-tree
// conflict surface, and exits non-zero when drift exceeds a threshold or a
// merge would conflict. It never merges or pushes.
//
// "Hermetic" here means every scenario runs against throwaway git repositories
// built in t.TempDir(): the upstream remote is a local path, so no network is
// touched, and GIT_CONFIG_GLOBAL/SYSTEM are pinned to os.DevNull so the host's
// git configuration (default branch, signing, remotes) cannot leak in.
package upstreamsync

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// scriptPath resolves scripts/upstream-sync.sh from this package's directory.
func scriptPath(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "upstream-sync.sh"))
	if err != nil {
		t.Fatalf("resolve script path: %v", err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("script not found at %s: %v", p, err)
	}
	return p
}

func gitEnv() []string {
	return append(os.Environ(),
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
	)
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = gitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s (in %s): %v\n%s", strings.Join(args, " "), dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// newRepo creates an empty git repository with a local identity and `main`.
func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "config", "user.name", "Test")
	git(t, dir, "config", "user.email", "test@example.com")
	return dir
}

func commitAll(t *testing.T, dir, msg string) {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", msg)
}

// fixture is a fork repo cloned from a local upstream, with `upstream`
// configured as a remote alias — the topology scripts/upstream-sync.sh expects.
type fixture struct {
	fork     string
	upstream string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	up := newRepo(t)
	writeFile(t, up, "README.md", "line one\n")
	commitAll(t, up, "base")

	fork := t.TempDir()
	clone := exec.Command("git", "clone", "-q", up, ".")
	clone.Dir = fork
	clone.Env = gitEnv()
	if out, err := clone.CombinedOutput(); err != nil {
		t.Fatalf("clone fork: %v\n%s", err, out)
	}
	git(t, fork, "config", "user.name", "Fork")
	git(t, fork, "config", "user.email", "fork@example.com")
	git(t, fork, "remote", "add", "upstream", up)
	git(t, fork, "fetch", "-q", "upstream")
	return fixture{fork: fork, upstream: up}
}

// runScript invokes the shell script through bash (so the test does not depend
// on the file's executable bit surviving checkout) and returns its exit code
// and combined output.
func runScript(t *testing.T, dir string, args ...string) (int, string) {
	t.Helper()
	cmd := exec.Command("bash", append([]string{scriptPath(t)}, args...)...)
	cmd.Dir = dir
	cmd.Env = gitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run script: %v\n%s", err, out)
		}
		return ee.ExitCode(), string(out)
	}
	return 0, string(out)
}

func TestNoDriftIsClean(t *testing.T) {
	f := newFixture(t)

	code, out := runScript(t, f.fork, "--dry-run", "--upstream", "upstream", "--branch", "main")
	if code != 0 {
		t.Fatalf("expected exit 0 for a fork level with upstream, got %d\n%s", code, out)
	}
	for _, want := range []string{
		"ahead (fork)    : 0",
		"behind (upstrm) : 0",
		"drift (total)   : 0",
		"conflict files  : 0",
		"OK (within threshold, no conflicts)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n--- output ---\n%s", want, out)
		}
	}
}

func TestForkAheadWithinThresholdIsClean(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		writeFile(t, f.fork, name, name+"\n")
		commitAll(t, f.fork, "fork change "+name)
	}

	headBefore := git(t, f.fork, "rev-parse", "HEAD")

	code, out := runScript(t, f.fork, "--dry-run", "--upstream", "upstream", "--branch", "main")
	if code != 0 {
		t.Fatalf("expected exit 0 within threshold, got %d\n%s", code, out)
	}
	if !strings.Contains(out, "ahead (fork)    : 3") {
		t.Errorf("expected ahead count 3\n--- output ---\n%s", out)
	}

	// Read-only contract: no new commit, clean working tree.
	if headAfter := git(t, f.fork, "rev-parse", "HEAD"); headAfter != headBefore {
		t.Errorf("script moved HEAD: %s -> %s", headBefore, headAfter)
	}
	if status := git(t, f.fork, "status", "--porcelain"); status != "" {
		t.Errorf("script dirtied the work tree:\n%s", status)
	}
}

func TestDriftExceedsThresholdFails(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		writeFile(t, f.fork, name, name+"\n")
		commitAll(t, f.fork, "fork change "+name)
	}

	code, out := runScript(t, f.fork, "--dry-run", "--upstream", "upstream", "--branch", "main", "--threshold", "1")
	if code == 0 {
		t.Fatalf("expected non-zero exit when drift exceeds threshold\n%s", out)
	}
	if !strings.Contains(out, "exceeds threshold") {
		t.Errorf("expected threshold failure message\n--- output ---\n%s", out)
	}
}

func TestConflictingMergeSurfaceFails(t *testing.T) {
	f := newFixture(t)

	// Both sides rewrite the same line of the same file, so a merge conflicts.
	writeFile(t, f.fork, "README.md", "fork version\n")
	commitAll(t, f.fork, "fork change")
	writeFile(t, f.upstream, "README.md", "upstream version\n")
	commitAll(t, f.upstream, "upstream change")

	// A generous threshold ensures the non-zero exit is attributable to the
	// conflict surface, not to drift.
	code, out := runScript(t, f.fork, "--dry-run", "--upstream", "upstream", "--branch", "main", "--threshold", "100")
	if code == 0 {
		t.Fatalf("expected non-zero exit on a conflicting merge\n%s", out)
	}
	if !strings.Contains(out, "conflict") {
		t.Errorf("expected a conflict report\n--- output ---\n%s", out)
	}
	if !strings.Contains(out, "README.md") {
		t.Errorf("expected the conflicted file to be named\n--- output ---\n%s", out)
	}
}

func TestDryRunIsRequired(t *testing.T) {
	f := newFixture(t)

	code, out := runScript(t, f.fork, "--upstream", "upstream", "--branch", "main")
	if code != 2 {
		t.Fatalf("expected exit 2 without --dry-run, got %d\n%s", code, out)
	}
	if !strings.Contains(out, "only --dry-run") {
		t.Errorf("expected the read-only refusal message\n--- output ---\n%s", out)
	}
}

func TestNoUpstreamRemoteIsClean(t *testing.T) {
	dir := newRepo(t)
	writeFile(t, dir, "README.md", "local only\n")
	commitAll(t, dir, "local commit")

	code, out := runScript(t, dir, "--dry-run", "--upstream", "upstream", "--branch", "main")
	if code != 0 {
		t.Fatalf("expected exit 0 with no upstream remote, got %d\n%s", code, out)
	}
	if !strings.Contains(out, "no 'upstream' remote configured") {
		t.Errorf("expected the no-upstream notice\n--- output ---\n%s", out)
	}
}
