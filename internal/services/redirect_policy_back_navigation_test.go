package services

import (
	"strings"
	"testing"
)

// TestSanitizeBackNavigationValue pins the single decision about what a
// caller-supplied back-link value may become, exercised DIRECTLY rather than
// through SanitizeCurrentPathQuery's `back` parameter or the privacy page. It
// is the one function both surfaces call, so a branch that only one of them
// happens to reach is a branch the other surface runs unwatched.
func TestSanitizeBackNavigationValue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		value  string
		want   string
		wantOK bool
	}{
		{name: "a local route survives", value: "/dashboard", want: "/dashboard", wantOK: true},
		{name: "a deep local route survives", value: "/calendar/day/2026-02-21", want: "/calendar/day/2026-02-21", wantOK: true},
		{
			name:   "an allowlisted query rides along",
			value:  "/calendar?month=2026-02&edit=1",
			want:   "/calendar?edit=1&month=2026-02",
			wantOK: true,
		},
		{
			name:   "a parameter the pages do not read is dropped, the path is kept",
			value:  "/login?email=victim%40example.com",
			want:   "/login",
			wantOK: true,
		},
		{
			name:   "the fragment is cut off, not carried into the link",
			value:  "/login#email=victim@example.com",
			want:   "/login",
			wantOK: true,
		},
		{
			name:   "an unparseable query keeps the path and drops the whole query",
			value:  "/login?email=%zz",
			want:   "/login",
			wantOK: true,
		},
		{
			// Nesting stops after one level: the inner `back` is not recursed
			// into, it is dropped along with the rest of the unrecognised query.
			name:   "a nested back is not recursed into",
			value:  "/privacy?back=%2Fdashboard",
			want:   "/privacy",
			wantOK: true,
		},

		{name: "an absolute url is refused", value: "https://evil.example/path", wantOK: false},
		{name: "a protocol-relative url is refused", value: "//evil.example/path", wantOK: false},
		{name: "a backslash-smuggled url is refused", value: "/\\evil.example", wantOK: false},
		{name: "a path that is not absolute is refused", value: "dashboard", wantOK: false},
		{name: "a CR in the value is refused", value: "/dashboard\r\nSet-Cookie: x=1", wantOK: false},
		{name: "an empty value is refused", value: "", wantOK: false},
		{name: "a whitespace-only value is refused", value: "   ", wantOK: false},

		// The route character set on top of SanitizeRedirectPath's structural
		// rules: an address or an error code smuggled in as a "local path".
		{name: "an at-sign outside the route characters is refused", value: "/victim@example.com", wantOK: false},
		{name: "a space outside the route characters is refused", value: "/calendar day", wantOK: false},
		{name: "a percent-escape outside the route characters is refused", value: "/%2F%2Fevil.example", wantOK: false},
		{name: "a route-template colon is refused", value: "/calendar/day/:date", wantOK: false},

		// A query with no path in front of it. The redirect guards alone accept
		// it — "?back=/dashboard" is a relative Reference and is not absolute —
		// and the route check reads only the part before the "?", where an empty
		// path has no disallowed character in it. Rendered into the privacy
		// page's back link it resolved against /privacy and sent the owner back
		// to the page they were reading.
		{name: "a query-only value is refused", value: "?back=%2Fdashboard", wantOK: false},
		{name: "a query-only value with a dropped parameter is refused", value: "?email=victim%40example.com", wantOK: false},
		{name: "a bare query separator is refused", value: "?", wantOK: false},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			got, ok := SanitizeBackNavigationValue(testCase.value)
			if ok != testCase.wantOK {
				t.Fatalf("SanitizeBackNavigationValue(%q) ok = %t, want %t (value %q)", testCase.value, ok, testCase.wantOK, got)
			}
			if got != testCase.want {
				t.Fatalf("SanitizeBackNavigationValue(%q) = %q, want %q", testCase.value, got, testCase.want)
			}
			if !ok && got != "" {
				t.Fatalf("a refused value must come back empty, got %q", got)
			}
		})
	}
}

// TestSanitizeCurrentPathQueryNeverReturnsAQueryWithoutAPath is the producer
// side of the same rule, asserted where it can be observed: whatever the
// caller passes, an address that carries a query must carry a path in front of
// it. An empty path half is rendered into a page's own address, and a browser
// resolves it against the current page, so "?back=/dashboard" would keep the
// owner where they are instead of moving them.
func TestSanitizeCurrentPathQueryNeverReturnsAQueryWithoutAPath(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{
		"?back=%2Fdashboard",
		"?month=2026-02",
		"?",
		"?#back=%2Fdashboard",
		"",
	} {
		got := SanitizeCurrentPathQuery(raw)
		path, _, hasQuery := strings.Cut(got, "?")
		if hasQuery && path == "" {
			t.Fatalf("SanitizeCurrentPathQuery(%q) = %q, which carries a query with no path", raw, got)
		}
	}
}

// TestBuildPrivacyBackNavigationRefusesAQueryOnlyBack pins the user-visible
// consequence on the surface that renders the value into markup: a crafted
// query-only back link falls back to the page's own destination instead of
// bouncing the owner to /privacy under a dashboard breadcrumb.
func TestBuildPrivacyBackNavigationRefusesAQueryOnlyBack(t *testing.T) {
	t.Parallel()

	for _, testCase := range []struct {
		name            string
		back            string
		isAuthenticated bool
		wantPath        string
		wantLabelKey    string
	}{
		{name: "guest", back: "?back=%2Fdashboard", isAuthenticated: false, wantPath: "/login", wantLabelKey: "common.home"},
		{name: "signed in", back: "?back=%2Fstats", isAuthenticated: true, wantPath: "/dashboard", wantLabelKey: "nav.dashboard"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			navigation := BuildPrivacyBackNavigation(testCase.back, testCase.isAuthenticated)
			if navigation.BackPath != testCase.wantPath {
				t.Fatalf("expected back path %q, got %q", testCase.wantPath, navigation.BackPath)
			}
			if navigation.BreadcrumbBackLabelKey != testCase.wantLabelKey {
				t.Fatalf("expected breadcrumb key %q, got %q", testCase.wantLabelKey, navigation.BreadcrumbBackLabelKey)
			}
		})
	}
}
