// Command upstream-patches is the CI gate behind docs/UPSTREAM-PATCHES.md, the
// ledger of every commit this fork carries that canonical upstream
// (ovumcy/ovumcy-web) does not.
//
// It lists the commits with `git rev-list <upstream>..<head>`: every commit
// reachable from head but not from upstream, merge commits included. Each one
// needs a ledger row; there is no exemption. A row names the commit by a hash
// prefix (the ledger writes “ `abcdef12` “), and the gate accepts any prefix
// of at least minHashLen hexadecimal characters that matches the commit's full
// SHA. A row is only a row when its Paths cell equals the set of paths the
// commit changed, its Why cell is not empty, and its Upstream cell is a link
// into canonical upstream or the literal `intentional`; a keyed line that
// fails any of these is refused, not counted.
//
// A commit cannot contain its own hash, so the commit that lands a ledger row
// is itself unledgered until the next row names it. That is the intended
// friction: the gate on main reports it, and the following change adds it.
//
// This tool never merges, never pushes and never fetches: the caller resolves
// the upstream ref (the workflow fetches it into FETCH_HEAD) and passes it in.
//
// Exit codes follow scripts/changelogd: 0 pass, 1 the gate itself failing
// (unledgered commits), 2 tool breakage (git unavailable, unreadable or
// malformed ledger, bad flags, ambiguous hash prefix, unexpected git output).
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// minHashLen is the shortest ledger key the gate accepts. git's own default
// abbreviation is 7; one more leaves room for the repository growing.
const minHashLen = 8

const (
	ledgerColumns = 6
	intentional   = "intentional"
)

var (
	upstreamLink = regexp.MustCompile(`^https://github\.com/ovumcy/ovumcy-web/(issues|pull)/[0-9]+/?$`)
	fullSHA      = regexp.MustCompile(`^[0-9a-f]{40}$`)
	ledgerCell   = regexp.MustCompile("^`([0-9a-f]{" + strconv.Itoa(minHashLen) + ",40})`$")
)

// commit is one entry of `git rev-list upstream..head` with the paths it
// changed.
type commit struct {
	sha   string
	paths []string
}

// row is a parsed ledger row.
type row struct {
	key   string
	paths []string
}

func main() {
	ledger := flag.String("ledger", "docs/UPSTREAM-PATCHES.md", "ledger file to read")
	upstream := flag.String("upstream", "", "commit-ish holding canonical upstream (required)")
	head := flag.String("head", "HEAD", "commit-ish holding the fork tip")
	flag.Parse()
	if *upstream == "" {
		fmt.Fprintln(os.Stderr, "upstream-patches: -upstream is required")
		os.Exit(2)
	}
	os.Exit(run(".", *ledger, *upstream, *head))
}

// run executes the gate inside the git repository dir.
func run(dir, ledger, upstream, head string) int {
	raw, err := os.ReadFile(ledger)
	if err != nil {
		fmt.Fprintf(os.Stderr, "upstream-patches: read ledger: %v\n", err)
		return 2
	}
	rows, err := parseLedger(raw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "upstream-patches: %v\n", err)
		return 2
	}

	commits, err := listCommits(dir, upstream, head)
	if err != nil {
		fmt.Fprintf(os.Stderr, "upstream-patches: %v\n", err)
		return 2
	}

	problems, err := check(commits, rows)
	if err != nil {
		fmt.Fprintf(os.Stderr, "upstream-patches: %v\n", err)
		return 2
	}

	fmt.Printf("upstream-patches: %d fork-only commit(s), %d problem(s)\n", len(commits), len(problems))
	for _, p := range problems {
		fmt.Printf("  %s\n", p)
	}
	if len(problems) > 0 {
		fmt.Fprintf(os.Stderr,
			"upstream-patches: %d problem(s) against %s; every fork-only commit needs a row (paths, why, upstream link or 'intentional')\n",
			len(problems), ledger)
		return 1
	}
	return 0
}

// parseLedger reads the Commit and Paths columns of every table row and
// validates Why and Upstream. Prose is ignored; a row whose Commit cell is a
// keyed hash must be well-formed, or the ledger is refused.
func parseLedger(raw []byte) ([]row, error) {
	var rows []row
	seen := map[string]bool{}
	line := 0
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(text, "|") {
			continue
		}
		cells := splitRow(text)
		if len(cells) == 0 {
			return nil, fmt.Errorf("ledger line %d: empty row", line)
		}
		m := ledgerCell.FindStringSubmatch(cells[0])
		if m == nil {
			continue
		}
		key := m[1]
		if len(cells) != ledgerColumns {
			return nil, fmt.Errorf("ledger line %d (%s): got %d columns, want %d", line, key, len(cells), ledgerColumns)
		}
		if seen[key] {
			return nil, fmt.Errorf("ledger line %d: duplicate key %s", line, key)
		}
		seen[key] = true
		paths := strings.Fields(strings.ReplaceAll(cells[3], "<br>", " "))
		if len(paths) == 0 {
			return nil, fmt.Errorf("ledger line %d (%s): Paths cell is empty", line, key)
		}
		if cells[4] == "" {
			return nil, fmt.Errorf("ledger line %d (%s): Why cell is empty", line, key)
		}
		if up := cells[5]; up != intentional && !upstreamLink.MatchString(up) {
			return nil, fmt.Errorf("ledger line %d (%s): Upstream cell must be a link into ovumcy/ovumcy-web or %q, got %q", line, key, intentional, up)
		}
		rows = append(rows, row{key: key, paths: paths})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("scan ledger: %w", err)
	}
	return rows, nil
}

// splitRow splits a markdown table row into trimmed cells.
func splitRow(text string) []string {
	text = strings.TrimPrefix(text, "|")
	text = strings.TrimSuffix(text, "|")
	cells := strings.Split(text, "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// listCommits returns every commit in upstream..head with the paths it
// changed. Any line of git's output that is not exactly one full SHA is a
// refusal, never a skip.
func listCommits(dir, upstream, head string) ([]commit, error) {
	out, err := git(dir, "rev-list", upstream+".."+head)
	if err != nil {
		return nil, err
	}
	var commits []commit
	for _, sha := range strings.Split(out, "\n") {
		if sha == "" {
			continue
		}
		if !fullSHA.MatchString(sha) {
			return nil, fmt.Errorf("git rev-list printed %q, want a 40-hex sha", sha)
		}
		paths, err := changedPaths(dir, sha)
		if err != nil {
			return nil, err
		}
		commits = append(commits, commit{sha: sha, paths: paths})
	}
	return commits, nil
}

// changedPaths lists what a commit did to the tree. A plain commit is
// diffed against its parent, with --root so the first commit's delta is seen
// too (without it a root commit reports no paths and would read as empty). A
// merge commit is diffed against its first parent, which is what it brought
// into the line; diff-tree itself shows nothing for a merge.
func changedPaths(dir, sha string) ([]string, error) {
	parents, err := git(dir, "rev-list", "--parents", "-1", sha)
	if err != nil {
		return nil, err
	}
	if fields := strings.Fields(parents); len(fields) > 2 {
		out, err := git(dir, "diff", "--name-only", fields[1], sha)
		if err != nil {
			return nil, err
		}
		return strings.Fields(out), nil
	}
	out, err := git(dir, "diff-tree", "--root", "--no-commit-id", "--name-only", "-r", sha)
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

// check matches every commit against the ledger. A commit is clean when
// exactly one row keys it and that row's Paths equal the commit's changed
// paths. Everything else is a problem string.
func check(commits []commit, rows []row) ([]string, error) {
	var problems []string
	for _, c := range commits {
		var hits []row
		for _, r := range rows {
			if len(r.key) >= minHashLen && strings.HasPrefix(c.sha, r.key) {
				hits = append(hits, r)
			}
		}
		switch len(hits) {
		case 0:
			problems = append(problems, "MISSING "+c.sha)
		case 1:
			if !samePaths(hits[0].paths, c.paths) {
				problems = append(problems, fmt.Sprintf("PATHS %s: ledger %v, commit %v", c.sha, hits[0].paths, c.paths))
			}
		default:
			return nil, fmt.Errorf("commit %s matches %d ledger keys; make each key unique", c.sha, len(hits))
		}
	}
	return problems, nil
}

// samePaths reports whether two path lists name the same set.
func samePaths(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x := append([]string(nil), a...)
	y := append([]string(nil), b...)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}
