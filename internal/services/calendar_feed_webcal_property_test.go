package services

import (
	"net/url"
	"strings"
	"testing"
)

// FuzzWebcalSubscribeURL pins the invariant the one-tap calendar subscription
// rests on: the conversion rewrites the scheme and NOTHING else.
//
// The subscribe URL carries the owner's secret feed token, so a conversion
// that dropped a path segment, re-encoded a character or invented a host would
// silently publish a link to the wrong — or to no — feed. The properties below
// are universal over every input, so they are stated as a fuzz target rather
// than as a table of examples.
func FuzzWebcalSubscribeURL(f *testing.F) {
	f.Add("https://ovumcy.example/calendar/feed/ABCDEFGHJKLMNPQR1234567890ABCD.ics")
	f.Add("http://ovumcy.example/calendar/feed/ABCDEFGHJKLMNPQR1234567890ABCD.ics")
	f.Add("https://ovumcy.example/calendar/feed/TOKEN.ics?x=1#frag")
	f.Add("webcal://ovumcy.example/calendar/feed/TOKEN.ics")
	f.Add("javascript:alert(1)")
	f.Add("")
	f.Add("   ")
	f.Add("not a url")
	f.Add("/calendar/feed/TOKEN.ics")
	f.Add("https://")
	// A URL that does not parse (an invalid percent escape) and a URL that
	// carries userinfo: the two refusals the conversion owns besides the
	// scheme check, seeded so that the ordinary test run exercises them too.
	f.Add("https://ovumcy.example/calendar/feed/%zzTOKEN.ics")
	f.Add("https://owner:secret@ovumcy.example/calendar/feed/TOKEN.ics")
	f.Fuzz(func(t *testing.T, raw string) {
		got := WebcalSubscribeURL(raw)

		if got == "" {
			// A refused conversion is always allowed, and it is always a
			// refusal: nothing about the input may leak into it.
			return
		}

		if !strings.HasPrefix(got, "webcal://") {
			t.Fatalf("converted URL %q does not carry the webcal scheme", got)
		}

		parsed, err := url.Parse(got)
		if err != nil {
			t.Fatalf("converted URL %q does not parse: %v", got, err)
		}
		if parsed.Host == "" {
			t.Fatalf("converted URL %q lost its host", got)
		}
		if parsed.User != nil {
			t.Fatalf("converted URL %q carries userinfo", got)
		}

		// The scheme is the ONLY thing that changes. Everything the original
		// URL carried — host, path, query, fragment — is preserved verbatim,
		// so the secret token in the path survives untouched.
		original, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			t.Fatalf("original URL %q does not parse: %v", raw, err)
		}
		if parsed.Host != original.Host {
			t.Fatalf("converted URL %q changed the host (want %q)", got, original.Host)
		}
		if parsed.Path != original.Path {
			t.Fatalf("converted URL %q changed the path (want %q)", got, original.Path)
		}
		if parsed.RawQuery != original.RawQuery {
			t.Fatalf("converted URL %q changed the query (want %q)", got, original.RawQuery)
		}
		if parsed.Fragment != original.Fragment {
			t.Fatalf("converted URL %q changed the fragment (want %q)", got, original.Fragment)
		}

		// The conversion is not re-entrant: a webcal:// URL is not an
		// http(s) URL, so converting it again is a refusal rather than a
		// second rewrite. A caller that loops on the conversion therefore
		// stops instead of minting new URLs.
		if again := WebcalSubscribeURL(got); again != "" {
			t.Fatalf("converted URL %q converted again into %q", got, again)
		}
	})
}
