package db

import (
	"path/filepath"
	"strings"
	"testing"
)

// userRepositorySources lists every non-test file the UserRepository is written
// in, for the guards that parse its source. It is a glob rather than a list so
// that a writer added in a new sibling file is judged like any other.
func userRepositorySources(t *testing.T) []string {
	t.Helper()
	matches, err := filepath.Glob("user_repository*.go")
	if err != nil {
		t.Fatalf("list the user repository sources: %v", err)
	}
	var sources []string
	for _, match := range matches {
		if !strings.HasSuffix(match, "_test.go") {
			sources = append(sources, match)
		}
	}
	if len(sources) == 0 {
		t.Fatal("found no user repository source: the guard would pass over nothing")
	}
	return sources
}
