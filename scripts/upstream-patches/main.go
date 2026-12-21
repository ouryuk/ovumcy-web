// Command upstream-patches is the CI gate behind docs/UPSTREAM-PATCHES.md, the
// ledger of every commit this fork carries that canonical upstream
// (ovumcy/ovumcy-web) does not.
//
// It lists the commits with `git cherry <upstream> HEAD`: each line is a
// commit reachable from HEAD but not from upstream, marked `+` when upstream
// holds no patch-equivalent of it and `-` when it does. Only `+` commits need
// a ledger row — a `-` commit has already landed upstream in some form and is
// no longer fork-only state. The gate fails when a `+` commit has no row.
//
// A row is keyed by a hash prefix: the ledger writes `abcdef12` and the
// gate accepts any prefix of at least minHashLen hexadecimal characters that
// matches the commit's full SHA. A commit cannot contain its own hash, so a
// commit that touches nothing but the ledger, this tool, its workflow and the
// changelog fragments is self-describing and needs no row — so is an empty
// commit, which carries no delta; that is the one exemption, and it is judged
// on paths, not on author or subject. The documents that route readers to the
// ledger (ledgerPointers) extend it by one step: a commit may also touch them,
// provided every one of its other paths is a ledger path and its patch adds a
// reference to the ledger, so a row can be announced where readers look.
//
// This tool never merges, never pushes and never fetches: the caller resolves
// the upstream ref (the workflow fetches it into FETCH_HEAD) and passes it in.
//
// Exit codes follow scripts/changelogd: 0 pass, 1 the gate itself failing
// (unledgered commits), 2 tool breakage (git unavailable, unreadable ledger,
// bad flags, ambiguous hash prefix).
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
	"strings"
)

// minHashLen is the shortest ledger key the gate accepts. git's own default
// abbreviation is 7; one more leaves room for the repository growing.
const minHashLen = 8

// selfDescribingPrefixes are the paths a ledger-maintenance commit may touch
// without needing a row of its own.
var selfDescribingPrefixes = []string{
	"docs/UPSTREAM-PATCHES.md",
	"scripts/upstream-patches/",
	".github/workflows/upstream-patches.yml",
	"changelog.d/",
}

// ledgerPointers are the documents that only route readers to the ledger. A
// commit may touch them alongside the paths above and still need no row, when
// its patch adds a line naming the ledger.
var ledgerPointers = []string{
	"README.md",
	"AGENTS.md",
	"docs/fork-delta.md",
}

// ledgerName is what a pointer commit's added lines must mention.
const ledgerName = "docs/UPSTREAM-PATCHES.md"

// ledgerKey matches a hash key as the ledger writes it: backticked hex.
var ledgerKey = regexp.MustCompile("^[0-9a-f]+$")

// commit is one `git cherry` `+` entry with the paths it touches.
type commit struct {
	sha   string
	paths []string
	// selfDescribing is settled while listing, where git is at hand: the
	// commit touches only ledger paths, or only those plus pointer documents
	// and its patch names the ledger.
	selfDescribing bool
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
	listed, err := parseLedger(raw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "upstream-patches: %v\n", err)
		return 2
	}

	commits, err := cherry(dir, upstream, head)
	if err != nil {
		fmt.Fprintf(os.Stderr, "upstream-patches: %v\n", err)
		return 2
	}

	missing, err := unledgered(commits, listed)
	if err != nil {
		fmt.Fprintf(os.Stderr, "upstream-patches: %v\n", err)
		return 2
	}

	fmt.Printf("upstream-patches: %d fork-only commit(s), %d ledgered, %d missing\n",
		len(commits), len(commits)-len(missing), len(missing))
	for _, c := range missing {
		fmt.Printf("  MISSING %s\n", c.sha)
	}
	if len(missing) > 0 {
		fmt.Fprintf(os.Stderr,
			"upstream-patches: %d commit(s) absent upstream have no row in %s; add one (path, why, upstream link or 'intentional')\n",
			len(missing), ledger)
		return 1
	}
	return 0
}

// parseLedger returns every hash key the ledger lists, lower-cased.
func parseLedger(raw []byte) ([]string, error) {
	var keys []string
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		for _, field := range strings.Fields(sc.Text()) {
			if len(field) >= minHashLen+2 && field[0] == '`' && field[len(field)-1] == '`' {
				key := strings.ToLower(field[1 : len(field)-1])
				if ledgerKey.MatchString(key) {
					keys = append(keys, key)
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("scan ledger: %w", err)
	}
	return keys, nil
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

// cherry lists the `+` commits of `git cherry upstream head` with their paths.
func cherry(dir, upstream, head string) ([]commit, error) {
	out, err := git(dir, "cherry", upstream, head)
	if err != nil {
		return nil, err
	}
	var commits []commit
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		mark, sha, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		if mark != "+" {
			continue
		}
		paths, err := git(dir, "diff-tree", "--no-commit-id", "--name-only", "-r", sha)
		if err != nil {
			return nil, err
		}
		c := commit{sha: sha, paths: strings.Fields(paths)}
		c.selfDescribing = isLedgerOnly(c.paths)
		if !c.selfDescribing && isPointerOnly(c.paths) {
			self, err := namesLedger(dir, sha)
			if err != nil {
				return nil, err
			}
			c.selfDescribing = self
		}
		commits = append(commits, c)
	}
	return commits, nil
}

// inLedgerPaths reports whether a path belongs to the ledger and its gate.
func inLedgerPaths(p string) bool {
	return slices.ContainsFunc(selfDescribingPrefixes, func(prefix string) bool {
		return p == prefix || strings.HasPrefix(p, prefix)
	})
}

// isLedgerOnly reports whether every path belongs to the ledger and its gate.
// A commit that touches nothing carries no delta and qualifies.
func isLedgerOnly(paths []string) bool {
	return !slices.ContainsFunc(paths, func(p string) bool { return !inLedgerPaths(p) })
}

// isPointerOnly reports whether every path belongs to the ledger or is one of
// the documents that route readers to it.
func isPointerOnly(paths []string) bool {
	return len(paths) > 0 && !slices.ContainsFunc(paths, func(p string) bool {
		return !inLedgerPaths(p) && !slices.Contains(ledgerPointers, p)
	})
}

// namesLedger reports whether a commit's patch adds a line that names the
// ledger.
func namesLedger(dir, sha string) (bool, error) {
	patch, err := git(dir, "diff-tree", "--no-commit-id", "-p", "-r", sha)
	if err != nil {
		return false, err
	}
	return patchNamesLedger(patch), nil
}

// patchNamesLedger reports whether any added line of a unified diff names the
// ledger. Only `+` lines count: removing the pointer is not announcing it, and
// a context or `-` line that happens to carry the name says nothing new.
func patchNamesLedger(patch string) bool {
	for line := range strings.Lines(patch) {
		if strings.HasPrefix(line, "+") && strings.Contains(line, ledgerName) {
			return true
		}
	}
	return false
}

// unledgered returns the fork-only commits with no ledger row, in order.
func unledgered(commits []commit, listed []string) ([]commit, error) {
	var missing []commit
	for _, c := range commits {
		if c.selfDescribing {
			continue
		}
		hits := 0
		for _, key := range listed {
			if len(key) >= minHashLen && strings.HasPrefix(c.sha, key) {
				hits++
			}
		}
		switch hits {
		case 0:
			missing = append(missing, c)
		case 1:
		default:
			return nil, fmt.Errorf("commit %s matches %d ledger keys; make each key unique", c.sha, hits)
		}
	}
	return missing, nil
}
