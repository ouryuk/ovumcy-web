package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// The gate's verdict is a pure function of two lists — the fork-only commits
// and the parsed ledger rows — so its invariants are pinned as properties over
// arbitrary inputs rather than against one hand-written repository:

//   1. A commit with no matching row is reported MISSING, one whose row lists
//      other paths is reported PATHS, a correct row reports nothing, two rows
//      for one commit refuse — and nothing is ever reported twice, in order.
//   2. A key is accepted at any prefix length from minHashLen to the full SHA
//      and refused one character shorter.
//   3. The ledger parser recovers exactly the keyed rows (key and paths) of a
//      document whatever prose surrounds them, and refuses every keyed row
//      that is malformed: wrong column count, empty Paths or Why, a bad
//      Upstream cell, a duplicate key.
//
// Hermetic end-to-end cases then drive the real git plumbing: a root commit
// with content is listed with its paths and must be ledgered, merge commits
// are listed too, and a PATHS verdict needs the row to match exactly.

const hex = "0123456789abcdef"

func drawHash(t *rapid.T, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = hex[rapid.IntRange(0, len(hex)-1).Draw(t, "digit")]
	}
	return string(b)
}

func drawKey(t *rapid.T, sha string) string {
	return sha[:rapid.IntRange(minHashLen, 40).Draw(t, "keyLen")]
}

func drawPaths(t *rapid.T) []string {
	n := rapid.IntRange(1, 4).Draw(t, "n")
	paths := make([]string, n)
	for i := range paths {
		paths[i] = fmt.Sprintf("internal/pkg%d/file%d.go", rapid.IntRange(0, 2).Draw(t, "pkg"), rapid.IntRange(0, 3).Draw(t, "file"))
	}
	return paths
}

func TestCheckPartition(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		size := rapid.IntRange(0, 12).Draw(t, "size")
		commits := make([]commit, size)
		var rows []row
		var want []string
		for i := range commits {
			c := commit{sha: drawHash(t, 40), paths: drawPaths(t)}
			commits[i] = c
			switch rapid.IntRange(0, 2).Draw(t, "case") {
			case 0: // unledgered
				want = append(want, "MISSING "+c.sha)
			case 1: // ledgered with the right paths, in any order
				rows = append(rows, row{key: drawKey(t, c.sha), paths: shuffled(t, c.paths)})
			case 2: // ledgered with the wrong paths
				other := drawPaths(t)
				if samePaths(other, c.paths) {
					other = append(other, "extra.txt")
				}
				rows = append(rows, row{key: drawKey(t, c.sha), paths: other})
				want = append(want, fmt.Sprintf("PATHS %s: ledger %v, commit %v", c.sha, other, c.paths))
			}
		}
		rows = shuffled(t, rows)
		got, err := check(commits, rows)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	})
}

func TestAmbiguousKeysRefuse(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		sha := drawHash(t, 40)
		a, b := drawKey(t, sha), drawKey(t, sha)
		if a == b {
			t.Skip("identical keys are one entry")
		}
		c := []commit{{sha: sha, paths: drawPaths(t)}}
		if _, err := check(c, []row{{key: a}, {key: b}}); err == nil {
			t.Fatalf("two keys matching one commit must refuse")
		}
	})
}

func TestKeyLengthBoundary(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		sha := drawHash(t, 40)
		paths := drawPaths(t)
		c := []commit{{sha: sha, paths: paths}}

		if got, _ := check(c, []row{{key: drawKey(t, sha), paths: paths}}); len(got) != 0 {
			t.Fatalf("a key of %d+ chars should ledger %s: %v", minHashLen, sha, got)
		}
		if got, _ := check(c, []row{{key: sha[:minHashLen-1], paths: paths}}); len(got) != 1 {
			t.Fatalf("a %d-char key must not ledger %s: %v", minHashLen-1, sha, got)
		}
	})
}

func ledgerLine(key, paths, why, up string) string {
	return fmt.Sprintf("| `%s` | 2026-12-21 | subject | %s | %s | %s |\n", key, paths, why, up)
}

func TestParseLedgerRecoversRows(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		size := rapid.IntRange(0, 10).Draw(t, "size")
		var doc strings.Builder
		var want []row
		for range size {
			r := row{key: drawKey(t, drawHash(t, 40)), paths: drawPaths(t)}
			want = append(want, r)
			up := intentional
			if rapid.Bool().Draw(t, "linked") {
				up = fmt.Sprintf("https://github.com/ovumcy/ovumcy-web/%s/%d", rapid.OneOf(rapid.Just("issues"), rapid.Just("pull")).Draw(t, "kind"), rapid.IntRange(1, 9999).Draw(t, "n"))
			}
			doc.WriteString(ledgerLine(r.key, strings.Join(r.paths, "<br>"), "why it stays", up))
		}
		for range rapid.IntRange(0, 6).Draw(t, "noise") {
			doc.WriteString(rapid.OneOf(
				rapid.Just("| Commit | Date | Subject | Paths | Why | Upstream |"),
				rapid.Just("|---|---|---|---|---|---|"),
				rapid.Just("| `1234567` | too short to be a key | x | y | z | w |"),
				rapid.Just("| `abcdefghij` | not hex | x | y | z | w |"),
				rapid.Just("Prose mentioning `abcdef1234` in backticks is not a row."),
				rapid.Just(""),
			).Draw(t, "line"))
			doc.WriteByte('\n')
		}

		got, err := parseLedger([]byte(doc.String()))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if len(got) != len(want) {
			t.Fatalf("got %d rows, want %d", len(got), len(want))
		}
		for i := range want {
			if got[i].key != want[i].key || !slices.Equal(got[i].paths, want[i].paths) {
				t.Fatalf("row %d: got %+v, want %+v", i, got[i], want[i])
			}
		}
	})
}

func TestParseLedgerRefusesMalformedRows(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		key := drawKey(t, drawHash(t, 40))
		paths := strings.Join(drawPaths(t), " ")
		var line string
		switch rapid.IntRange(0, 5).Draw(t, "kind") {
		case 0: // wrong column count
			line = fmt.Sprintf("| `%s` | 2026-12-21 | subject | %s | why |\n", key, paths)
		case 1: // empty paths
			line = ledgerLine(key, "", "why", intentional)
		case 2: // empty why
			line = ledgerLine(key, paths, "  ", intentional)
		case 3: // upstream is neither a link nor intentional
			line = ledgerLine(key, paths, "why", "https://github.com/ouryuk/ovumcy-web/pull/1")
		case 4: // a bare number is not a link
			line = ledgerLine(key, paths, "why", "#12")
		case 5: // duplicated key
			line = ledgerLine(key, paths, "why", intentional) + ledgerLine(key, paths, "why", intentional)
		}
		if _, err := parseLedger([]byte(line)); err == nil {
			t.Fatalf("expected a refusal for:\n%s", line)
		}
	})
}

// shuffled returns a copy of list in a rapid-drawn order (in place, so two
// equal elements are indistinguishable, as they are to the gate).
func shuffled[S ~[]E, E any](t *rapid.T, list S) S {
	out := append(S(nil), list...)
	for i := len(out) - 1; i > 0; i-- {
		j := rapid.IntRange(0, i).Draw(t, "swap")
		out[i], out[j] = out[j], out[i]
	}
	return out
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
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", name, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", msg)
	return runGit(t, dir, "rev-parse", "HEAD")
}

// TestGateAgainstRepository builds a fork whose history is disjoint from
// upstream's (separate roots), so `upstream..head` lists the root commit and a
// merge. Both must be ledgered with their exact paths; the root's content must
// not read as empty.
func TestGateAgainstRepository(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.name", "Test")
	runGit(t, dir, "config", "user.email", "test@example.com")

	root := commitFile(t, dir, "README.md", "fork root\n", "root")
	side := func() string {
		runGit(t, dir, "checkout", "-q", "-b", "side", root)
		return commitFile(t, dir, "internal/side.go", "side\n", "side")
	}()
	runGit(t, dir, "checkout", "-q", "main")
	merge := commitFile(t, dir, "internal/main.go", "main\n", "main change")
	runGit(t, dir, "merge", "-q", "--no-ff", "-m", "merge side", "side")
	mergeTip := runGit(t, dir, "rev-parse", "HEAD")

	// Canonical upstream: an unrelated root of its own.
	runGit(t, dir, "checkout", "-q", "--orphan", "upstream")
	runGit(t, dir, "rm", "-rq", "--cached", ".")
	commitFile(t, dir, "UPSTREAM.md", "upstream root\n", "upstream root")
	upstream := runGit(t, dir, "rev-parse", "HEAD")

	commits, err := listCommits(dir, upstream, mergeTip)
	if err != nil {
		t.Fatalf("listCommits: %v", err)
	}
	var shas []string
	for _, c := range commits {
		shas = append(shas, c.sha)
	}
	// rev-list order: merge, main change, side, root.
	if want := strings.Join([]string{mergeTip, merge, side, root}, ","); strings.Join(shas, ",") != want {
		t.Fatalf("listed %v, want [%s]", shas, want)
	}
	bySHA := map[string]commit{}
	for _, c := range commits {
		bySHA[c.sha] = c
	}
	if got := bySHA[root].paths; !slices.Equal(got, []string{"README.md"}) {
		t.Fatalf("root commit paths = %v, want [README.md] (--root)", got)
	}
	if got := bySHA[mergeTip].paths; !slices.Equal(got, []string{"internal/side.go"}) {
		t.Fatalf("the merge must list what it brought into main, got %v", got)
	}

	exact := []row{
		{key: root[:8], paths: []string{"README.md"}},
		{key: side, paths: []string{"internal/side.go"}},
		{key: merge[:12], paths: []string{"internal/main.go"}},
		{key: mergeTip, paths: []string{"internal/side.go"}},
	}
	if got, err := check(commits, exact); err != nil || len(got) != 0 {
		t.Fatalf("exact ledger: %v %v", got, err)
	}
	if got, err := check(commits, exact[:3]); err != nil || len(got) != 1 || got[0] != "MISSING "+mergeTip {
		t.Fatalf("without the merge row: %v %v", got, err)
	}
	wrong := append([]row(nil), exact[:3]...)
	wrong[1].paths = []string{"internal/side.go", "README.md"}
	if got, err := check(commits, wrong); err != nil || len(got) != 2 || !strings.HasPrefix(got[1], "PATHS "+side) {
		t.Fatalf("want MISSING for the merge and PATHS for the side row, got: %v %v", got, err)
	}
}
