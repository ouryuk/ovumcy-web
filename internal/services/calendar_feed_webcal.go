package services

import (
	"net/url"
	"strings"
)

// WebcalSubscribeURL converts an http(s) calendar (.ics) subscribe URL into the
// webcal:// form that calendar clients accept as a one-tap "subscribe by URL"
// action.
//
// This is the transport-free half of the one-tap subscription affordance: the
// api layer owns the token, the reveal cookie and the page; this file only
// rewrites the scheme of an already-revealed subscribe URL. It performs NO
// network access, NO persistence and NO auth.
//
// Security invariant: the function NEVER invents, completes or repairs a URL.
// It either returns the caller's URL with its scheme swapped for webcal, or it
// returns the empty string. A caller therefore cannot render a subscribe link
// for a URL it did not receive — an empty result renders no link at all rather
// than a link to some placeholder address.
//
// Scheme invariant: only http and https are converted. Any other scheme (and
// any URL that does not parse, or that carries no host) yields the empty
// string, because a webcal:// link to a schemeless or opaque target is not a
// subscription any calendar client can act on.
const webcalScheme = "webcal"

// WebcalSubscribeURL returns the webcal:// form of raw, or the empty string
// when raw is not a usable http(s) URL.
//
// The rewrite is scheme-only: scheme, host, path, query and fragment are
// preserved verbatim, so the secret token embedded in the path survives the
// conversion unchanged and no part of the URL is re-encoded on the way.
func WebcalSubscribeURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}

	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
	default:
		return ""
	}
	if parsed.Host == "" {
		return ""
	}
	// A subscribe URL never carries userinfo. Refusing it here keeps the
	// rendered link free of a credential-shaped segment, and keeps the
	// conversion total: a URL with userinfo is not a subscribe URL at all.
	if parsed.User != nil {
		return ""
	}

	parsed.Scheme = webcalScheme
	return parsed.String()
}
