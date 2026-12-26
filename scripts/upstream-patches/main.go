// Command upstream-patches is the CI gate behind docs/UPSTREAM-PATCHES.md, the
// ledger of every commit this fork carries that canonical upstream
// (ovumcy/ovumcy-web) does not.
//
// It lists the commits with `git rev-list <upstream>..<head>`: every commit
// reachable from head but not from upstream, merge commits included. Each one
// must be covered:
//
//   - a hash-keyed row (8–40 hex characters, a prefix of the commit's SHA)
//     whose Paths equal the paths the commit changed against its first parent;
//   - or the commit carries a pull request number in its subject (the `(#N)`
//     of a squash merge, the `Merge pull request #N from …` of a merge) and a
//     `#N` row's Paths equal that diff — written before the PR merges, so the
//     commit GitHub creates is covered the moment it lands;
//   - or its diff against its first parent touches nothing but the ledger;
//   - or it is a merge and every fork-only commit it brings in is covered.
//
// There is no "following change": the last commit of a branch is ledger-only,
// and the squash/merge commit is ledgered in advance. Paths are read from
// git's NUL-separated output and written percent-encoded, so a path with a
// space, a pipe or a newline is ledgered and validated exactly.
//
// This tool never merges, never pushes and never fetches: the caller resolves
// the upstream ref (the workflow fetches it into FETCH_HEAD) and passes it in.
//
// Exit codes follow scripts/changelogd: 0 pass, 1 the gate itself failing
// (uncovered commits), 2 tool breakage (git unavailable, unreadable or
// malformed ledger, bad flags, ambiguous hash prefix, unexpected git output).
package main

import (
	"bufio"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
	printKeyLen   = 12
)

var (
	upstreamLink = regexp.MustCompile(`^https://github\.com/ovumcy/ovumcy-web/(issues|pull)/[0-9]+/?$`)
	fullSHA      = regexp.MustCompile(`^[0-9a-f]{40}$`)
	ledgerCell   = regexp.MustCompile("^`([0-9a-f]{8,40}|#[0-9]+)`$")
	squashPR     = regexp.MustCompile(`\(#([0-9]+)\)$`)
	mergePR      = regexp.MustCompile(`^Merge pull request #([0-9]+) from `)
)

// commit is one entry of `git rev-list upstream..head`.
type commit struct {
	sha     string
	parents []string // in git's order; empty for a root commit
	date    string
	subject string
	paths   []string // changed against the first parent (the whole tree for a root)
	brings  []string // merges only: listed commits reachable from parents[1:] but not parents[0]
}

// row is a parsed ledger row; key is a hash prefix or "#N".
type row struct {
	key   string
	paths []string
}

func main() {
	ledger := flag.String("ledger", "docs/UPSTREAM-PATCHES.md", "ledger file to read")
	upstream := flag.String("upstream", "", "commit-ish holding canonical upstream (required)")
	head := flag.String("head", "HEAD", "commit-ish holding the fork tip")
	rows := flag.Bool("rows", false, "print a ledger row for every uncovered commit instead of checking")
	prBase := flag.String("pr-base", "", "with -rows: also print the #N row for merging head into this base (e.g. origin/main)")
	pr := flag.Int("pr", 0, "with -rows -pr-base: the pull request number")
	flag.Parse()
	if *upstream == "" {
		fmt.Fprintln(os.Stderr, "upstream-patches: -upstream is required")
		os.Exit(2)
	}
	if *rows {
		if err := printRows(os.Stdout, ".", *ledger, *upstream, *head, *prBase, *pr); err != nil {
			fmt.Fprintf(os.Stderr, "upstream-patches: %v\n", err)
			os.Exit(2)
		}
		return
	}
	if *prBase != "" || *pr != 0 {
		fmt.Fprintln(os.Stderr, "upstream-patches: -pr-base and -pr need -rows")
		os.Exit(2)
	}
	os.Exit(run(".", *ledger, *upstream, *head))
}

func readLedger(dir, path string) ([]row, error) {
	raw, err := os.ReadFile(filepath.Join(dir, path))
	if errors.Is(err, os.ErrNotExist) { // a fork without a ledger yet has no rows
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read ledger: %w", err)
	}
	return parseLedger(raw)
}

// run executes the gate inside the git repository dir.
func run(dir, ledger, upstream, head string) int {
	rows, err := readLedger(dir, ledger)
	if err == nil {
		var commits []commit
		commits, err = listCommits(dir, upstream, head)
		if err == nil {
			return report(commits, rows, ledger)
		}
	}
	fmt.Fprintf(os.Stderr, "upstream-patches: %v\n", err)
	return 2
}

func report(commits []commit, rows []row, ledger string) int {
	problems, err := check(commits, rows, ledger)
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

// printRows writes a ledger row for every uncovered commit, and when prBase is
// set the #pr row ledgering the commit GitHub creates when head merges into
// prBase. Rows carry WHY and TODO placeholders the gate refuses, so they must
// be filled in before they can pass.
func printRows(w io.Writer, dir, ledger, upstream, head, prBase string, pr int) error {
	if prBase != "" && pr <= 0 {
		return fmt.Errorf("-pr-base needs -pr")
	}
	rows, err := readLedger(dir, ledger)
	if err != nil {
		return err
	}
	commits, err := listCommits(dir, upstream, head)
	if err != nil {
		return err
	}
	problems, err := check(commits, rows, ledger)
	if err != nil {
		return err
	}
	for _, p := range problems {
		sha := strings.Fields(p)[1]
		if i := slices.IndexFunc(commits, func(c commit) bool { return c.sha == sha }); i >= 0 {
			if err := writeRow(w, commits[i].sha[:printKeyLen], commits[i].date, commits[i].subject, commits[i].paths); err != nil {
				return err
			}
		}
	}
	if prBase == "" {
		return nil
	}
	base, err := git(dir, "merge-base", prBase, head)
	if err != nil {
		return err
	}
	out, err := git(dir, "diff", "--name-only", "-z", strings.TrimSpace(base), head)
	if err != nil {
		return err
	}
	date := ""
	if len(commits) > 0 {
		date = commits[0].date
	}
	return writeRow(w, fmt.Sprintf("#%d", pr), date, fmt.Sprintf("pull request #%d merged into %s", pr, prBase), splitNUL(out))
}

func writeRow(w io.Writer, key, date, subject string, paths []string) error {
	_, err := fmt.Fprintf(w, "| `%s` | %s | %s | %s | WHY | TODO |\n", key, date, escapeText(subject), encodePaths(paths))
	return err
}

// encodePaths joins percent-encoded paths with single spaces.
func encodePaths(paths []string) string {
	enc := make([]string, len(paths))
	for i, p := range paths {
		enc[i] = encodePath(p)
	}
	return strings.Join(enc, " ")
}

var pathUnreserved = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._/~-"

// encodePath percent-encodes every byte outside the unreserved set, so a
// Paths cell never holds whitespace, a pipe or a line break and the
// space-separated list is unambiguous.
func encodePath(p string) string {
	var b strings.Builder
	for i := range len(p) {
		if strings.IndexByte(pathUnreserved, p[i]) >= 0 {
			b.WriteByte(p[i])
		} else {
			fmt.Fprintf(&b, "%%%02X", p[i])
		}
	}
	return b.String()
}

// decodePath inverts encodePath and refuses anything else.
func decodePath(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b.WriteByte(s[i])
			continue
		}
		if i+2 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2]) {
			return "", fmt.Errorf("bad percent escape %q", s[max(i-8, 0):min(i+3, len(s))])
		}
		v, _ := strconv.ParseUint(s[i+1:i+3], 16, 8)
		b.WriteByte(byte(v))
		i += 2
	}
	return b.String(), nil
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// escapeText makes free text a single markdown table cell: backslash, pipe,
// tab, carriage return and line break become escapes. unescapeText inverts it.
func escapeText(s string) string {
	r := strings.NewReplacer("\\", "\\\\", "|", "\\|", "\n", "\\n", "\r", "\\r", "\t", "\\t")
	return r.Replace(s)
}

func unescapeText(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		i++
		if i >= len(s) {
			return "", fmt.Errorf("dangling backslash in %q", s)
		}
		switch s[i] {
		case '\\', '|':
			b.WriteByte(s[i])
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		default:
			return "", fmt.Errorf("unknown escape \\%c in %q (write \\\\ for a backslash)", s[i], s)
		}
	}
	return b.String(), nil
}

// parseLedger reads the key and Paths of every keyed row and validates the
// other cells. Prose is ignored; a keyed row that is malformed refuses the
// whole ledger.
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
		var paths []string
		for _, f := range strings.Fields(cells[3]) {
			p, err := decodePath(f)
			if err != nil {
				return nil, fmt.Errorf("ledger line %d (%s): Paths: %w", line, key, err)
			}
			paths = append(paths, p)
		}
		if len(paths) == 0 {
			return nil, fmt.Errorf("ledger line %d (%s): Paths cell is empty", line, key)
		}
		why, err := unescapeText(cells[4])
		if err != nil {
			return nil, fmt.Errorf("ledger line %d (%s): Why: %w", line, key, err)
		}
		if strings.TrimSpace(why) == "" {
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

// splitRow splits a markdown table row into trimmed cells, honouring the
// backslash escapes of escapeText. The closing pipe is dropped; a row without
// one keeps a trailing cell, so it fails the column count.
func splitRow(text string) []string {
	text = strings.TrimPrefix(text, "|")
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '\\' && i+1 < len(text) {
			cur.WriteByte(text[i])
			cur.WriteByte(text[i+1])
			i++
		} else if text[i] == '|' {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
		} else {
			cur.WriteByte(text[i])
		}
	}
	last := strings.TrimSpace(cur.String())
	if last != "" {
		cells = append(cells, last)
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

// splitNUL splits NUL-terminated git output, dropping empty fields.
func splitNUL(out string) []string {
	var fields []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" {
			fields = append(fields, f)
		}
	}
	return fields
}

// listCommits returns every commit in upstream..head with its parents,
// subject and changed paths, and for merges the listed commits it brings in.
// Any line of git's output that does not parse is a refusal, never a skip.
func listCommits(dir, upstream, head string) ([]commit, error) {
	out, err := git(dir, "log", "--date=short", "--format=%x00%H%x00%P%x00%ad%x00%s", upstream+".."+head)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(out, "\x00")
	if len(parts) == 1 && parts[0] == "" {
		return nil, nil
	}
	if len(parts) == 0 || parts[0] != "" || (len(parts)-1)%4 != 0 {
		return nil, fmt.Errorf("git log printed %d fields, want 4 per commit", len(parts))
	}
	var commits []commit
	for i := 1; i < len(parts); i += 4 {
		sha, parents, date, subject := parts[i], parts[i+1], parts[i+2], strings.TrimSuffix(parts[i+3], "\n")
		if !fullSHA.MatchString(sha) {
			return nil, fmt.Errorf("git log printed %q, want a 40-hex sha", sha)
		}
		for _, p := range strings.Fields(parents) {
			if !fullSHA.MatchString(p) {
				return nil, fmt.Errorf("git log printed parent %q of %s, want a 40-hex sha", p, sha)
			}
		}
		paths, err := changedPaths(dir, sha)
		if err != nil {
			return nil, err
		}
		commits = append(commits, commit{sha: sha, parents: strings.Fields(parents), date: date, subject: subject, paths: paths})
	}
	listed := map[string]bool{}
	for _, c := range commits {
		listed[c.sha] = true
	}
	for i, c := range commits {
		if len(c.parents) < 2 {
			continue
		}
		args := append([]string{"rev-list"}, c.parents[1:]...)
		args = append(args, "^"+c.parents[0])
		out, err := git(dir, args...)
		if err != nil {
			return nil, err
		}
		for _, s := range strings.Fields(out) {
			if listed[s] {
				commits[i].brings = append(commits[i].brings, s)
			}
		}
	}
	return commits, nil
}

// changedPaths lists what a commit did to the tree, always against its first
// parent: --root so a root commit's content is not read as empty, and an
// explicit two-commit diff for a merge because diff-tree shows nothing for
// one. -z keeps paths with spaces or newlines intact.
func changedPaths(dir, sha string) ([]string, error) {
	out, err := git(dir, "rev-list", "--parents", "-1", sha)
	if err != nil {
		return nil, err
	}
	if fields := strings.Fields(out); len(fields) > 2 {
		out, err = git(dir, "diff", "--name-only", "-z", fields[1], sha)
	} else {
		out, err = git(dir, "diff-tree", "--root", "--no-commit-id", "--name-only", "-z", "-r", sha)
	}
	if err != nil {
		return nil, err
	}
	return splitNUL(out), nil
}

// prNumber returns the pull request a commit's subject names: the `(#N)`
// suffix of a squash merge or the `Merge pull request #N from …` subject.
func prNumber(subject string) (string, bool) {
	if m := squashPR.FindStringSubmatch(subject); m != nil {
		return "#" + m[1], true
	}
	if m := mergePR.FindStringSubmatch(subject); m != nil {
		return "#" + m[1], true
	}
	return "", false
}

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

func pathsProblem(c *commit, r row) string {
	if samePaths(r.paths, c.paths) {
		return ""
	}
	return fmt.Sprintf("PATHS %s: ledger %v, commit %v", c.sha, r.paths, c.paths)
}

// check judges every commit against the ledger, in order. Empty means
// covered; anything else is a problem string. ledger is the ledger's own
// path, relative to the repository root.
func check(commits []commit, rows []row, ledger string) ([]string, error) {
	bySHA := make(map[string]*commit, len(commits))
	for i := range commits {
		bySHA[commits[i].sha] = &commits[i]
	}
	prRows := map[string]row{}
	for _, r := range rows {
		if strings.HasPrefix(r.key, "#") {
			prRows[r.key] = r
		}
	}
	verdict := memoVerdict(bySHA, rows, prRows, ledger)
	var problems []string
	for i := range commits {
		p, err := verdict(&commits[i])
		if err != nil {
			return nil, err
		}
		if p != "" {
			problems = append(problems, p)
		}
	}
	return problems, nil
}

// memoVerdict returns the covered-ness judge of check: a commit is covered by
// a hash-keyed row, else a #N row, else by touching nothing but the ledger,
// else (merges) by bringing in only covered commits. A merge is judged
// through the commits it brings in, so verdicts are memoised.
func memoVerdict(bySHA map[string]*commit, rows []row, prRows map[string]row, ledger string) func(*commit) (string, error) {
	memo := map[string]string{}
	visiting := map[string]bool{}
	var verdict func(*commit) (string, error)
	verdict = func(c *commit) (string, error) {
		if p, ok := memo[c.sha]; ok {
			return p, nil
		}
		if visiting[c.sha] {
			return "", fmt.Errorf("commit %s brings itself in", c.sha)
		}
		visiting[c.sha] = true
		defer delete(visiting, c.sha)
		r, keyed, err := hashRow(c.sha, rows)
		if err != nil {
			return "", err
		}
		pr, isPR := prNumber(c.subject)
		_, prRow := prRows[pr]
		p := ""
		switch {
		case keyed:
			p = pathsProblem(c, r)
		case isPR && prRow:
			p = pathsProblem(c, prRows[pr])
		case ledgerOnly(c.paths, ledger):
		case len(c.brings) > 0:
			for _, s := range c.brings {
				b, ok := bySHA[s]
				if !ok {
					p = "MISSING " + c.sha
					break
				}
				q, err := verdict(b)
				if err != nil {
					return "", err
				}
				if q != "" {
					p = "MISSING " + c.sha
				}
			}
		default:
			p = "MISSING " + c.sha
		}
		memo[c.sha] = p
		return p, nil
	}
	return verdict
}

// hashKey returns the single row keyed by a prefix of sha, nil when none, and
// refuses an ambiguous prefix.
// hashRow returns the row keyed by a prefix of sha, if any; two such rows
// are an ambiguity the ledger must resolve, never a pick.
func hashRow(sha string, rows []row) (row, bool, error) {
	var hit row
	found := false
	for _, r := range rows {
		if len(r.key) >= minHashLen && !strings.HasPrefix(r.key, "#") && strings.HasPrefix(sha, r.key) {
			if found {
				return row{}, false, fmt.Errorf("commit %s matches %d ledger keys; make each key unique", sha, 2)
			}
			hit, found = r, true
		}
	}
	return hit, found, nil
}

func ledgerOnly(paths []string, ledger string) bool {
	if len(paths) == 0 {
		return false
	}
	for _, p := range paths {
		if p != ledger {
			return false
		}
	}
	return true
}
