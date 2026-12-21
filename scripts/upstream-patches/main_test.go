package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// The gate's verdict is a pure function of two sets — the fork-only commits
// and the ledger's hash keys — so its invariants are pinned as properties over
// arbitrary inputs rather than against one hand-written repository:

//   1. A listed commit is never reported, an unlisted non-self-describing one
//      always is, in `git cherry` order.
//   2. A self-describing commit (ledger, tool, workflow, changelog fragment
//      only) needs no row; one path outside that set removes the exemption,
//      unless it is a pointer document and the listing found the ledger named.
//   3. The ledger parser recovers exactly the backticked hex keys of a
//      document, whatever else the rows say.
//   4. A key is accepted at any prefix length from minHashLen to the full SHA
//      and refused one character shorter.
//
// One hermetic end-to-end case then drives the real `git cherry` plumbing
// against throwaway repositories, in the shape scripts/upstreamsync uses.

const hex = "0123456789abcdef"

func drawHash(t *rapid.T, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = hex[rapid.IntRange(0, len(hex)-1).Draw(t, "digit")]
	}
	return string(b)
}

func drawPaths(t *rapid.T) []string {
	return rapid.SliceOfN(rapid.OneOf(
		rapid.Just("docs/UPSTREAM-PATCHES.md"),
		rapid.Just("scripts/upstream-patches/main.go"),
		rapid.Just(".github/workflows/upstream-patches.yml"),
		rapid.Just("changelog.d/anything.md"),
		rapid.Just("internal/services/cycle.go"),
		rapid.Just("README.md"),
	), 1, 4).Draw(t, "paths")
}

func TestUnledgeredPartition(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		size := rapid.IntRange(0, 20).Draw(t, "size")
		commits := make([]commit, size)
		listed := []string{}
		var want []string
		for i := range commits {
			paths := drawPaths(t)
			commits[i] = commit{sha: drawHash(t, 40), paths: paths}
			if isPointerOnly(paths) && !isLedgerOnly(paths) && rapid.Bool().Draw(t, "namesLedger") {
				commits[i].selfDescribing = true
			}
			isListed := rapid.Bool().Draw(t, "listed")
			if isListed {
				listed = append(listed, commits[i].sha[:rapid.IntRange(minHashLen, 40).Draw(t, "keyLen")])
			} else if !commits[i].selfDescribing {
				want = append(want, commits[i].sha)
			}
		}
		got, err := unledgered(commits, listed)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var gotSHAs []string
		for _, c := range got {
			gotSHAs = append(gotSHAs, c.sha)
		}
		if strings.Join(gotSHAs, ",") != strings.Join(want, ",") {
			t.Fatalf("got missing %v, want %v", gotSHAs, want)
		}
	})
}

func TestKeyLengthBoundary(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		sha := drawHash(t, 40)
		c := []commit{{sha: sha, paths: []string{"internal/services/cycle.go"}}}

		ok := sha[:rapid.IntRange(minHashLen, 40).Draw(t, "keyLen")]
		if got, err := unledgered(c, []string{ok}); err != nil || len(got) != 0 {
			t.Fatalf("key %q should ledger %s: %v %v", ok, sha, got, err)
		}
		short := sha[:minHashLen-1]
		if got, err := unledgered(c, []string{short}); err != nil || len(got) != 1 {
			t.Fatalf("key %q must not ledger %s: %v %v", short, sha, got, err)
		}
	})
}

func TestSelfDescribingExemption(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		paths := drawPaths(t)
		code, pointer := false, false
		for _, p := range paths {
			code = code || p == "internal/services/cycle.go"
			pointer = pointer || p == "README.md"
		}
		ledgerOnly := !code && !pointer
		pointerOnly := !code
		if got := isLedgerOnly(paths); got != ledgerOnly {
			t.Fatalf("isLedgerOnly(%v) = %v, want %v", paths, got, ledgerOnly)
		}
		if got := isPointerOnly(paths); got != pointerOnly {
			t.Fatalf("isPointerOnly(%v) = %v, want %v", paths, got, pointerOnly)
		}
		// Nothing touched is no delta, but it is not a pointer commit either.
		if !isLedgerOnly(nil) || isPointerOnly(nil) {
			t.Fatalf("an empty path list must be ledger-only and not pointer-only")
		}
	})
}

func TestPatchNamesLedger(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		var patch strings.Builder
		want := false
		for range rapid.IntRange(0, 6).Draw(t, "lines") {
			kind := rapid.IntRange(0, 3).Draw(t, "kind")
			text := rapid.OneOf(
				rapid.Just("plain"),
				rapid.Just("docs/UPSTREAM-PATCHES.md"),
				rapid.Just("see UPSTREAM-PATCHES.md"),
			).Draw(t, "text")
			if kind == 0 && text == "docs/UPSTREAM-PATCHES.md" {
				want = true
			}
			switch kind {
			case 0:
				patch.WriteString("+")
			case 1:
				patch.WriteString("-")
			case 2:
				patch.WriteString(" ")
			}
			patch.WriteString(text)
			patch.WriteByte('\n')
		}
		if got := patchNamesLedger(patch.String()); got != want {
			t.Fatalf("patchNamesLedger = %v, want %v for:\n%s", got, want, patch.String())
		}
	})
}

func TestParseLedgerRecoversKeys(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		size := rapid.IntRange(0, 10).Draw(t, "size")
		var doc strings.Builder
		var want []string
		for range size {
			key := drawHash(t, rapid.IntRange(minHashLen, 40).Draw(t, "keyLen"))
			// Keys are matched case-insensitively: the ledger writes lowercase,
			// and an upper-case key is still that commit.
			shown := key
			if rapid.Bool().Draw(t, "upper") {
				shown = strings.ToUpper(key)
			}
			want = append(want, key)
			fmt.Fprintf(&doc, "| `%s` | 2026-12-21 | subject %d | paths | why | intentional |\n", shown, rapid.Int().Draw(t, "n"))
		}
		for range rapid.IntRange(0, 5).Draw(t, "noiseLines") {
			doc.WriteString(rapid.OneOf(
				rapid.Just("| no key here | x |"),
				rapid.Just("`1234567` too short"),
				rapid.Just("`abcdefghij` not hex"),
				rapid.Just("# heading"),
				rapid.Just(""),
			).Draw(t, "noise"))
			doc.WriteByte('\n')
		}

		got, err := parseLedger([]byte(doc.String()))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
}

func TestAmbiguousKeysRefuse(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		sha := drawHash(t, 40)
		n := rapid.IntRange(minHashLen, 40).Draw(t, "a")
		m := rapid.IntRange(minHashLen, 40).Draw(t, "b")
		c := []commit{{sha: sha, paths: []string{"internal/services/cycle.go"}}}
		if n == m {
			t.Skip("identical keys are one entry")
		}
		if _, err := unledgered(c, []string{sha[:n], sha[:m]}); err == nil {
			t.Fatalf("two keys matching one commit must refuse")
		}
	})
}

// --- hermetic end-to-end -----------------------------------------------------

func gitEnv() []string {
	return append(os.Environ(),
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
	)
}

func runGit(t testing.TB, dir string, args ...string) string {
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

func commitFile(t testing.TB, dir, name, content, msg string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", name, err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", msg)
	return runGit(t, dir, "rev-parse", "HEAD")
}

func writeLedger(t *testing.T, keys ...string) []byte {
	t.Helper()
	var b strings.Builder
	b.WriteString("| Commit | Why | Upstream |\n|---|---|---|\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "| `%s` | fixture | intentional |\n", k)
	}
	return []byte(b.String())
}

// TestGateAgainstRepository drives the real `git cherry` plumbing over a
// throwaway repository shaped like the fork: of three commits on top of the
// base, one later lands upstream as an equivalent patch, one is fork-only, and
// one only maintains the ledger. Only the fork-only commit may ever be
// reported, and only while it has no row.
func TestGateAgainstRepository(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.name", "Test")
	runGit(t, dir, "config", "user.email", "test@example.com")
	commitFile(t, dir, "README.md", "base\n", "base")
	base := runGit(t, dir, "rev-parse", "HEAD")

	// The fork: an upstreamable patch, a fork-only change, a ledger edit.
	upstreamable := commitFile(t, dir, "internal/services/cycle.go", "shared\n", "shared fix")
	forkOnly := commitFile(t, dir, "internal/cli/export.go", "fork\n", "fork feature")
	ledgerEdit := commitFile(t, dir, "docs/UPSTREAM-PATCHES.md", "| ledger |\n", "ledger")
	pointer := commitFile(t, dir, "README.md", "base\nsee docs/UPSTREAM-PATCHES.md\n", "pointer")
	// A pointer document edited without naming the ledger is just a commit.
	barePointer := commitFile(t, dir, "AGENTS.md", "guide\n", "bare pointer")

	// Canonical upstream independently lands the equivalent patch.
	runGit(t, dir, "checkout", "-q", "-b", "upstream", base)
	commitFile(t, dir, "internal/services/cycle.go", "shared\n", "shared fix, upstream")
	upstream := runGit(t, dir, "rev-parse", "HEAD")
	runGit(t, dir, "checkout", "-q", "main")

	commits, err := cherry(dir, upstream, "HEAD")
	if err != nil {
		t.Fatalf("cherry: %v", err)
	}
	var shas []string
	for _, c := range commits {
		shas = append(shas, c.sha)
	}
	// base itself is in neither range; the upstreamed commit is `-` and gone.
	if want := strings.Join([]string{forkOnly, ledgerEdit, pointer, barePointer}, ","); strings.Join(shas, ",") != want {
		t.Fatalf("cherry listed %v, want [%s] (upstreamable=%s must be `-`)", shas, want, upstreamable)
	}
	for _, tc := range []struct {
		name    string
		ledger  []byte
		want    []string
		wantErr bool
	}{
		{name: "empty ledger reports the fork-only and bare-pointer commits", ledger: writeLedger(t), want: []string{forkOnly, barePointer}},
		{name: "a row for each clears the gate", ledger: writeLedger(t, forkOnly, barePointer)},
		{name: "a row for the fork-only commit alone still reports the bare pointer", ledger: writeLedger(t, forkOnly), want: []string{barePointer}},
		{name: "8-char keys are enough", ledger: writeLedger(t, forkOnly[:8], barePointer[:8])},
		{name: "two keys for one commit refuse", ledger: writeLedger(t, forkOnly[:8], forkOnly[:12], barePointer), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keys, err := parseLedger(tc.ledger)
			if err != nil {
				t.Fatalf("parse ledger: %v", err)
			}
			missing, err := unledgered(commits, keys)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected a refusal, got %v", missing)
				}
				return
			}
			if err != nil {
				t.Fatalf("unledgered: %v", err)
			}
			var got []string
			for _, c := range missing {
				got = append(got, c.sha)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
