package main

import (
	"bytes"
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

//   1. Every commit is reported exactly once, in order: MISSING when nothing
//      covers it, PATHS when its row (hash- or #-keyed) lists other paths,
//      nothing when a correct row, a ledger-only diff, a #-keyed row for its
//      PR subject, or a merge of only covered commits covers it. Two keys for
//      one commit refuse.
//   2. A key is accepted at any prefix length from minHashLen to the full SHA
//      and refused one character shorter.
//   3. Path encoding is a bijection on every byte string without NUL, and its
//      output never contains whitespace or a pipe, so a space-separated cell
//      splits back exactly.
//   4. The ledger parser recovers the keyed rows (key and paths) of a document
//      whatever prose surrounds them, with pipes and line breaks in Subject and
//      Why escaped, and refuses every keyed row that is malformed: wrong column
//      count, empty Paths or Why, a bad Upstream cell, a bad escape, a
//      duplicate key.
//
// Hermetic end-to-end cases then drive the real git plumbing: a root commit
// with content is listed with its paths, merge commits are listed with what
// they brought in, generated commits with spaces, pipes and newlines in their
// paths are ledgered and validated exactly, and a fully ledgered branch is
// green at every step of a pull request — on the branch, under GitHub's
// synthetic merge checkout, and as the squash commit the merge creates.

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

func drawText(t *rapid.T, label string) string {
	pieces := []string{"fix: a", "|pipe", `back\slash`, "line\nbreak", "tab\there", "plain", "é"}
	n := rapid.IntRange(1, 5).Draw(t, label+"Len")
	var b strings.Builder
	for range n {
		b.WriteString(pieces[rapid.IntRange(0, len(pieces)-1).Draw(t, label)])
	}
	return b.String()
}

func TestCheckPartition(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		size := rapid.IntRange(0, 12).Draw(t, "size")
		commits := make([]commit, size)
		clean := make([]bool, size)
		problem := make([]string, size)
		brings := make([][]int, size)
		var rows []row
		seen := map[string]bool{}
		for i := range commits {
			c := commit{sha: drawHash(t, 40), paths: drawPaths(t)}
			for seen[c.sha] { // commits are distinct
				c.sha = drawHash(t, 40)
			}
			seen[c.sha] = true
			switch rapid.IntRange(0, 6).Draw(t, "case") {
			case 0: // unledgered
			case 1: // ledgered with the right paths, in any order
				rows = append(rows, row{key: drawKey(t, c.sha), paths: shuffled(t, c.paths)})
				clean[i] = true
			case 2: // ledgered with the wrong paths
				other := drawPaths(t)
				if samePaths(other, c.paths) {
					other = append(other, "extra.txt")
				}
				rows = append(rows, row{key: drawKey(t, c.sha), paths: other})
				problem[i] = fmt.Sprintf("PATHS %s: ledger %v, commit %v", c.sha, other, c.paths)
			case 3: // touches nothing but the ledger
				c.paths = []string{ledgerName}
				clean[i] = true
			case 4: // a squash commit: covered by a #N row for its PR number, by nothing else
				n := fmt.Sprintf("#%d", rapid.IntRange(1, 9999).Draw(t, "pr"))
				c.subject = "feat: x (" + n + ")"
				if rapid.Bool().Draw(t, "row") {
					rows = append(rows, row{key: n, paths: shuffled(t, c.paths)})
					clean[i] = true
				}
			case 5: // a merge of later commits: covered iff there are some and all are covered
				c.parents = []string{drawHash(t, 40), drawHash(t, 40)}
				for j := i + 1; j < size; j++ {
					if rapid.Bool().Draw(t, "brings") {
						brings[i] = append(brings[i], j)
						clean[i] = true
					}
				}
			case 6: // a merge bringing in nothing listed needs a row like anyone else
				c.parents = []string{drawHash(t, 40), drawHash(t, 40)}
			}
			commits[i] = c
		}
		// A merge depends on later commits only, so judge them from the end.
		for i := size - 1; i >= 0; i-- {
			for _, j := range brings[i] {
				commits[i].brings = append(commits[i].brings, commits[j].sha)
				if !clean[j] {
					clean[i] = false
				}
			}
		}
		var want []string
		for i := range commits {
			if !clean[i] && problem[i] == "" {
				problem[i] = "MISSING " + commits[i].sha
			}
			if problem[i] != "" {
				want = append(want, problem[i])
			}
		}
		rows = shuffled(t, rows)

		got, err := check(commits, rows, ledgerName)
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
		if _, err := check(c, []row{{key: a}, {key: b}}, ledgerName); err == nil {
			t.Fatalf("two keys matching one commit must refuse")
		}
	})
}

func TestKeyLengthBoundary(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		sha := drawHash(t, 40)
		paths := drawPaths(t)
		c := []commit{{sha: sha, paths: paths}}

		if got, _ := check(c, []row{{key: drawKey(t, sha), paths: paths}}, ledgerName); len(got) != 0 {
			t.Fatalf("a key of %d+ chars should ledger %s: %v", minHashLen, sha, got)
		}
		if got, _ := check(c, []row{{key: sha[:minHashLen-1], paths: paths}}, ledgerName); len(got) != 1 {
			t.Fatalf("a %d-char key must not ledger %s: %v", minHashLen-1, sha, got)
		}
	})
}

func TestPathEncoding(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw := make([]byte, rapid.IntRange(1, 24).Draw(t, "len"))
		for i := range raw {
			raw[i] = byte(rapid.IntRange(1, 255).Draw(t, "byte"))
		}
		enc := encodePath(string(raw))
		for _, f := range strings.Fields(enc) {
			if f != enc {
				t.Fatalf("encoding %q contains whitespace: %q", raw, enc)
			}
		}
		if strings.ContainsAny(enc, "|\n\r\t\x00") {
			t.Fatalf("encoding %q contains a pipe or control char: %q", raw, enc)
		}
		back, err := decodePath(enc)
		if err != nil || back != string(raw) {
			t.Fatalf("round trip of %q gave %q, %v", raw, back, err)
		}
	})
}

func TestPathEncodingRefuses(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		bad := rapid.OneOf(
			rapid.Just("%"),
			rapid.Just("a%0"),
			rapid.Just("a%GG"),
			rapid.Just("a%0g"),
		).Draw(t, "bad")
		if _, err := decodePath(bad); err == nil {
			t.Fatalf("%q must be refused", bad)
		}
		// every byte outside the unreserved set is escaped
		p := string([]byte{byte(rapid.IntRange(0, 255).Draw(t, "b"))})
		if strings.IndexByte(pathUnreserved, p[0]) < 0 && encodePath(p) == p {
			t.Fatalf("byte %d must be escaped", p[0])
		}
	})
}

func ledgerLine(key, subject, paths, why, up string) string {
	return fmt.Sprintf("| `%s` | 2026-12-21 | %s | %s | %s | %s |\n", key, escapeText(subject), paths, escapeText(why), up)
}

func TestParseLedgerRecoversRows(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		size := rapid.IntRange(0, 10).Draw(t, "size")
		var doc strings.Builder
		var want []row
		seen := map[string]bool{}
		for len(want) < size {
			var r row
			if rapid.Bool().Draw(t, "pr") {
				r = row{key: fmt.Sprintf("#%d", rapid.IntRange(1, 9999).Draw(t, "n")), paths: drawPaths(t)}
			} else {
				r = row{key: drawKey(t, drawHash(t, 40)), paths: drawPaths(t)}
			}
			if seen[r.key] { // duplicate keys are the parser's refusal, not this property's
				continue
			}
			seen[r.key] = true
			want = append(want, r)
			up := intentional
			if rapid.Bool().Draw(t, "linked") {
				up = fmt.Sprintf("https://github.com/ovumcy/ovumcy-web/%s/%d", rapid.OneOf(rapid.Just("issues"), rapid.Just("pull")).Draw(t, "kind"), rapid.IntRange(1, 9999).Draw(t, "n"))
			}
			doc.WriteString(ledgerLine(r.key, drawText(t, "subject"), encodePaths(r.paths), drawText(t, "why"), up))
		}
		for range rapid.IntRange(0, 6).Draw(t, "noise") {
			doc.WriteString(rapid.OneOf(
				rapid.Just("| Commit | Date | Subject | Paths | Why | Upstream |"),
				rapid.Just("|---|---|---|---|---|---|"),
				rapid.Just("| `1234567` | too short to be a key | x | y | z | w |"),
				rapid.Just("| `abcdefghij` | not hex | x | y | z | w |"),
				rapid.Just("| `#12x` | not a PR key | x | y | z | w |"),
				rapid.Just("Prose mentioning `abcdef1234` and `#12` in backticks is not a row."),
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
		paths := encodePaths(drawPaths(t))
		var line string
		switch rapid.IntRange(0, 8).Draw(t, "kind") {
		case 0: // wrong column count
			line = fmt.Sprintf("| `%s` | 2026-12-21 | subject | %s | why |\n", key, paths)
		case 1: // empty paths
			line = ledgerLine(key, "subject", "", "why", intentional)
		case 2: // empty why
			line = ledgerLine(key, "subject", paths, "  ", intentional)
		case 3: // upstream is neither a link nor intentional
			line = ledgerLine(key, "subject", paths, "why", "https://github.com/ouryuk/ovumcy-web/pull/1")
		case 4: // a bare number is not a link
			line = ledgerLine(key, "subject", paths, "why", "#12")
		case 5: // duplicated key
			line = ledgerLine(key, "subject", paths, "why", intentional) + ledgerLine(key, "subject", paths, "why", intentional)
		case 6: // an unescaped pipe in the subject adds a column
			line = "| `" + key + "` | 2026-12-21 | a | b | " + paths + " | why | intentional |\n"
		case 7: // a bad percent escape in Paths
			line = ledgerLine(key, "subject", paths+" a%zz", "why", intentional)
		case 8: // an unknown escape in Why
			line = "| `" + key + "` | 2026-12-21 | subject | " + paths + " | why\\q | intentional |\n"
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

const (
	ledgerName = "docs/UPSTREAM-PATCHES.md"
	prSubject  = "feat: odd file names (#7)"
)

func gitEnv() []string {
	return append(os.Environ(),
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_SYSTEM="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
	)
}

func runGit(t helperT, dir string, args ...string) string {
	t.Helper()
	return runGitIn(t, dir, "", args...)
}

func runGitIn(t helperT, dir, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = gitEnv()
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s (in %s): %v\n%s", strings.Join(args, " "), dir, err, out)
	}
	return string(out)
}

func initRepo(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.name", "Test")
	runGit(t, dir, "config", "user.email", "test@example.com")
	return dir
}

func commitFiles(t helperT, dir string, files map[string]string, msg string) string {
	t.Helper()
	for name, content := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir for %q: %v", name, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %q: %v", name, err)
		}
	}
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "--allow-empty", "-m", msg)
	return strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
}

func commitFile(t testing.TB, dir, name, content, msg string) string {
	t.Helper()
	return commitFiles(t, dir, map[string]string{name: content}, msg)
}

// orphan makes an unrelated root on a new branch, for canonical upstream.
func orphan(t testing.TB, dir, branch, name, msg string) string {
	t.Helper()
	runGit(t, dir, "checkout", "-q", "--orphan", branch)
	runGit(t, dir, "rm", "-rfq", "--ignore-unmatch", ".")
	return commitFile(t, dir, name, "upstream root\n", msg)
}

// TestGateAgainstRepository builds a fork whose history is disjoint from
// upstream's (separate roots), so `upstream..head` lists the root commit and a
// merge. The root's content must not read as empty; the merge lists what it
// brought into main and is covered by a row or by the commits it brought in.
func TestGateAgainstRepository(t *testing.T) {
	dir := initRepo(t)
	root := commitFile(t, dir, "README.md", "fork root\n", "root")
	runGit(t, dir, "checkout", "-q", "-b", "side", root)
	side := commitFile(t, dir, "internal/side.go", "side\n", "side")
	runGit(t, dir, "checkout", "-q", "main")
	main := commitFile(t, dir, "internal/main.go", "main\n", "main change")
	runGit(t, dir, "merge", "-q", "--no-ff", "-m", "merge side", "side")
	mergeTip := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	upstream := orphan(t, dir, "upstream", "UPSTREAM.md", "upstream root")

	commits, err := listCommits(dir, upstream, mergeTip)
	if err != nil {
		t.Fatalf("listCommits: %v", err)
	}
	var shas []string
	for _, c := range commits {
		shas = append(shas, c.sha)
	}
	// rev-list order: merge, main change, side, root.
	if want := strings.Join([]string{mergeTip, main, side, root}, ","); strings.Join(shas, ",") != want {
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
	if got := bySHA[mergeTip].brings; !slices.Equal(got, []string{side}) {
		t.Fatalf("the merge brings in the side commit, got %v", got)
	}

	rows := []row{
		{key: root[:8], paths: []string{"README.md"}},
		{key: side, paths: []string{"internal/side.go"}},
		{key: main[:12], paths: []string{"internal/main.go"}},
	}
	if got, err := check(commits, rows, ledgerName); err != nil || len(got) != 0 {
		t.Fatalf("the merge is covered by the commit it brought in: %v %v", got, err)
	}
	withMergeRow := append(append([]row(nil), rows...), row{key: mergeTip, paths: []string{"README.md"}})
	if got, err := check(commits, withMergeRow, ledgerName); err != nil || len(got) != 1 || !strings.HasPrefix(got[0], "PATHS "+mergeTip) {
		t.Fatalf("a wrong row for the merge is PATHS, got: %v %v", got, err)
	}
	wrong := append([]row(nil), rows...)
	wrong[1].paths = []string{"internal/side.go", "README.md"}
	if got, err := check(commits, wrong, ledgerName); err != nil || len(got) != 2 ||
		got[0] != "MISSING "+mergeTip || !strings.HasPrefix(got[1], "PATHS "+side) {
		t.Fatalf("want MISSING for the merge and PATHS for the side row, got: %v %v", got, err)
	}
}

// FuzzWeirdPathsRoundTripThroughGit commits arbitrary paths — spaces,
// pipes, newlines, tabs, percent signs, multibyte runes, whatever the fuzzer
// sends — through git's own plumbing and checks the gate reads them with -z,
// encodes them into one Paths cell and validates them exactly. Paths that
// would clash in a tree (one a directory of another) or that git cannot hold
// are skipped, as they are not valid commits.
func FuzzWeirdPathsRoundTripThroughGit(f *testing.F) {
	dir := initRepo(f)
	f.Add("we ird|name.txt", "new\nline.txt", "")
	f.Add("a%20b/c\\d", "`x`", "é/t\tab")
	f.Add("internal/a", "internal/a/b", "")
	f.Fuzz(func(t *testing.T, a, b, c string) {
		var raw []string
		for _, p := range []string{"internal/" + a, "internal/" + b, "internal/" + c} {
			if p == "internal/" || strings.Contains(p, "\x00") || strings.HasSuffix(p, "/") ||
				strings.Contains(p, "/../") || strings.Contains(p, "/./") || strings.HasSuffix(p, "/.") || strings.HasSuffix(p, "/..") ||
				strings.Contains(p, "/.git/") || strings.HasSuffix(p, "/.git") || strings.Contains(p, "//") {
				t.Skip("not a path git can commit")
			}
			for _, q := range raw {
				if strings.HasPrefix(p+"/", q+"/") || strings.HasPrefix(q+"/", p+"/") {
					t.Skip("one path is a directory of another")
				}
			}
			raw = append(raw, p)
		}
		runGit(t, dir, "read-tree", "--empty") // a fresh index per input
		var index strings.Builder
		for _, p := range raw {
			blob := strings.TrimSpace(runGitIn(t, dir, "x\n", "hash-object", "-w", "--stdin"))
			fmt.Fprintf(&index, "100644 %s\t%s\x00", blob, p)
		}
		runGitIn(t, dir, index.String(), "update-index", "-z", "--index-info")
		tree := strings.TrimSpace(runGit(t, dir, "write-tree"))
		sha := strings.TrimSpace(runGit(t, dir, "commit-tree", tree, "-m", "weird paths"))

		paths, err := changedPaths(dir, sha)
		if err != nil {
			t.Fatalf("changedPaths: %v", err)
		}
		if !samePaths(paths, raw) {
			t.Fatalf("git listed %q, want the set of %q", paths, raw)
		}
		rows, err := parseLedger([]byte(ledgerLine(sha[:12], "weird paths", encodePaths(paths), "why", intentional)))
		if err != nil {
			t.Fatalf("parse the row: %v", err)
		}
		if !slices.Equal(rows[0].paths, paths) {
			t.Fatalf("ledgered %q, committed %q", rows[0].paths, paths)
		}
	})
}

// TestPullRequestLifecycleIsGreen proves a change ledgered the documented way
// never leaves a MISSING commit: the feature commit and its ledger-only
// follow-up are green on the branch, the synthetic merge GitHub checks out
// for a pull request is green, and the squash commit the merge creates is
// covered the moment it lands by the #N row written before the merge. Without
// that row the squash commit is reported.
func TestPullRequestLifecycleIsGreen(t *testing.T) {
	dir := initRepo(t)
	_ = commitFile(t, dir, "README.md", "fork root\n", "root")
	base := commitFile(t, dir, "internal/main.go", "main\n", "main change")
	runGit(t, dir, "checkout", "-q", "-b", "feature", base)
	odd := map[string]string{"we ird|name.txt": "a\n", "new\nline.txt": "b\n"}
	feature := commitFiles(t, dir, odd, "feat: odd file names")
	runGit(t, dir, "checkout", "-q", "main")
	upstream := orphan(t, dir, "upstream", "UPSTREAM.md", "upstream root")
	runGit(t, dir, "checkout", "-q", "feature")

	// The gate's own -rows output ledgers the branch; its placeholders refuse
	// until filled in.
	var buf bytes.Buffer
	if err := printRows(&buf, dir, ledgerName, upstream, feature, "", 0); err != nil {
		t.Fatalf("printRows: %v", err)
	}
	filled := strings.ReplaceAll(buf.String(), "WHY | TODO", "why it stays | intentional")
	// The squash of the PR touches the feature's files and the ledger itself.
	squashPaths := encodePaths(append([]string{ledgerName}, "new\nline.txt", "we ird|name.txt"))
	if !strings.Contains(filled, "| "+encodePaths([]string{"new\nline.txt", "we ird|name.txt"})+" |") {
		t.Fatalf("-rows did not print the feature commit's encoded paths:\n%s", filled)
	}
	var buf2 bytes.Buffer
	if err := printRows(&buf2, dir, ledgerName, upstream, feature, "main", 7); err != nil {
		t.Fatalf("printRows -pr-base: %v", err)
	}
	if !strings.Contains(buf2.String(), "| `#7` | ") || !strings.Contains(buf2.String(), encodePaths([]string{"new\nline.txt"})+" ") {
		t.Fatalf("-rows -pr-base did not print the #7 row for the squash:\n%s", buf2.String())
	}
	prRow := "| `#7` | 2026-12-21 | PR | " + squashPaths + " | squash of feature | intentional |\n"
	ledger := filled + prRow
	if _, err := parseLedger([]byte(ledger)); err != nil {
		t.Fatalf("the printed rows must parse once filled: %v\n%s", err, ledger)
	}
	tip := commitFiles(t, dir, map[string]string{ledgerName: ledger}, "docs: ledger")

	if got := run(dir, ledgerName, upstream, tip); got != 0 {
		t.Fatalf("the branch itself must be green, exit %d\nrows:\n%s", got, ledger)
	}

	// GitHub's pull_request checkout: a synthetic merge of the branch into base.
	runGit(t, dir, "checkout", "-q", "--detach", base)
	runGit(t, dir, "merge", "-q", "--no-ff", "-m", "Merge "+tip[:7]+" into "+base[:7], "feature")
	synthetic := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	if got := run(dir, ledgerName, upstream, synthetic); got != 0 {
		t.Fatalf("the synthetic merge checkout must be green, exit %d", got)
	}

	// The squash merge GitHub creates on main.
	runGit(t, dir, "checkout", "-q", "main")
	runGit(t, dir, "merge", "-q", "--squash", "feature")
	runGit(t, dir, "commit", "-q", "-m", prSubject)
	squash := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	if got := run(dir, ledgerName, upstream, squash); got != 0 {
		t.Fatalf("the squash commit must be covered by the #7 row, exit %d", got)
	}

	// A merge commit created by the merge strategy, subject and all.
	runGit(t, dir, "checkout", "-q", "--detach", base)
	runGit(t, dir, "merge", "-q", "--no-ff", "-m", "Merge pull request #7 from test/feature", "feature")
	merged := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	if got := run(dir, ledgerName, upstream, merged); got != 0 {
		t.Fatalf("the merge commit must be green, exit %d", got)
	}

	// Without the #7 row the squash commit is reported: the row is what covers it.
	runGit(t, dir, "checkout", "-q", "main")
	without := commitFiles(t, dir, map[string]string{ledgerName: filled}, "docs: drop the PR row")
	if got := run(dir, ledgerName, upstream, without); got != 1 {
		t.Fatalf("without the #7 row the squash commit must be MISSING, exit %d", got)
	}
}

// helperT is what the hermetic helpers need from a *testing.T or a *rapid.T.
type helperT interface {
	Helper()
	Fatalf(format string, args ...any)
}
