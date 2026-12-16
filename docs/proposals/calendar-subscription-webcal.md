# Proposal: one-tap calendar subscription (webcal) + a subscribe link on the stats page

## Status

Prototype shipped on this branch (`agent/scout-ovumcy-prediction-ics-20261215-2015`).
The reader-facing half of the original idea — a private, owner-scoped `.ics`
feed of the upcoming predicted period and fertile/ovulation windows — was
**already built and shipped** before this branch, so this proposal does not
rebuild it. See "What already existed" below.

## Why

The calendar feed itself is done: the owner mints a private subscribe URL in
Settings, it is revealed exactly once, and `/calendar/feed/<token>.ics` serves
the next three predicted cycles with a neutral summary, the medical-safety
suppression gate and the owner-scoped token machinery already in place.

What is missing is the last mile, and it is the part a self-hosted owner meets
first:

* Subscribing is a two-step ritual — open Settings, generate a link, wait for
  the one-time reveal page, read the URL, then paste it into a calendar app by
  hand. The reveal page shows the URL as text in a code box with a **Copy
  link** button and nothing else. The owner has to know that their calendar
  app can also *accept* a `webcal://` URL, and that the URL is the same URL
  with another scheme.
* The feed is discoverable only from Settings. An owner who has just looked at
  their cycle insights on `/stats` — the page that shows the predictions the
  feed carries — has no route to the subscription at all.

Both gaps are small, and both are pure affordances: no new data, no new
schema, no new token, no change to what the feed serves.

## What already existed (why this branch did not rebuild the feed)

| Piece | Where | State before this branch |
| --- | --- | --- |
| `.ics` builder, 3 projected cycles, neutral summaries | `internal/services/calendar_feed_ics.go` | shipped |
| Owner-scoped token, rotation, revocation, restore fence | `internal/services/calendar_feed_*.go`, `internal/security/` | shipped |
| `GET /calendar/feed/<token>.ics` (rate-limited, `text/calendar`, `noindex`) | `internal/api/handlers_calendar_feed.go` | shipped |
| One-time reveal of the subscribe URL | `internal/api/calendar_feed_reveal_cookie.go`, `internal/templates/calendar_feed_reveal.html` | shipped |
| Settings UI for generate / rotate / revoke | `internal/templates/components/settings_egress.html` | shipped |
| `webcal://` one-tap subscribe action | — | **missing → this branch** |
| A subscribe route from the stats page | — | **missing → this branch** |

## What

### 1. A one-tap subscribe action on the feed reveal page

The reveal page — the one place the secret URL is shown, exactly once — gains a
primary **Subscribe in calendar** button next to the existing copy button. The
button carries the `webcal://` form of the very same revealed URL, and hands it
to the OS calendar app on click.

* The scheme conversion is a pure function,
  `services.WebcalSubscribeURL(raw string) string`: it rewrites **only** the
  scheme (`http`/`https` → `webcal`) and preserves host, path, query and
  fragment verbatim, so the secret token in the path survives untouched. Any
  other scheme, a URL without a host, a URL that carries userinfo, or an
  unparsable URL yields the empty string, and the page then renders no button
  at all — the conversion never invents a URL.
* The `webcal://` URL travels in a `data-webcal-url` attribute, not in an
  `href`. Two reasons: `html/template` refuses to emit a scheme it does not
  know in a URL context (a `webcal://` href renders as the `#ZgotmplZ`
  placeholder), and a data attribute keeps the value inside the ordinary
  attribute escaper, so no typed `template.URL` (and no escaping bypass) is
  needed for a URL that carries the owner's secret token.
* The action is an addition to the reveal, never a replacement: the `https://`
  URL and the copy button stay exactly where they were, so a calendar app that
  does not understand `webcal://` is unaffected.

### 2. A subscribe link on the stats page

`/stats` gains a quiet card with a **Subscribe in calendar** link that points
at the calendar-feed section of Settings (`/settings#calendar-feed`, a new
anchor on the feed card).

The link deliberately does **not** carry the token. The subscribe URL is a
secret shown exactly once, so a stats-page link cannot be a working
subscription link without either re-showing the secret or minting a new token
on every page view. It is a *route* to the subscription, not a copy of it; the
settings section is where the owner generates or rotates the URL.

## How

### Service layer

`internal/services/calendar_feed_webcal.go` — the pure, transport-free
conversion. No network, no persistence, no auth; the api layer still owns the
token, the reveal cookie and the page.

### Transport layer

`internal/api/handlers_settings_calendar_feed.go` — the reveal handler adds one
key to the render map, `CalendarFeedWebcalURL`, computed from the revealed URL
through the service function. The empty string means "not a usable URL", and
the template renders no button in that case.

### Templates and browser script

* `internal/templates/calendar_feed_reveal.html` — the subscribe button and its
  hint, rendered only when a webcal URL exists.
* `internal/templates/stats.html` — the stats-page subscribe card.
* `internal/templates/components/settings_egress.html` — the `calendar-feed`
  anchor the stats link targets.
* `web/src/js/app/58b-calendar-feed-webcal.js` (new) — binds the click on
  `[data-calendar-feed-webcal]` and hands the URL to `window.location.assign`.
  Wired into `initCSPFriendlyComponents` in `web/src/js/app/59-init.js`, so it
  is bound on load and after every HTMX swap.
* `scripts/build-js.mjs` — the new source is part of the app bundle;
  `web/static/js/app.js` is regenerated by `npm run build:js`.

### Localization

Four new keys in all six locales: `settings.calendar_feed.reveal.subscribe`,
`settings.calendar_feed.reveal.subscribe_hint`, `stats.calendar_subscribe`,
`stats.calendar_subscribe_hint`.

### Tests

* `internal/services/calendar_feed_webcal_property_test.go` — a Go native fuzz
  target (`FuzzWebcalSubscribeURL`) over the conversion's universal
  invariants: the result is empty or carries the `webcal` scheme; host, path,
  query and fragment are preserved verbatim; no userinfo is carried; and the
  conversion is not re-entrant (a `webcal://` URL converts to the empty
  string, so a caller that loops on it stops instead of minting new URLs).
* The repository's existing guards cover the rest: the locale key parity and
  reachability tests, the template call-site and literal-copy tests, and the
  `data-*` DOM-contract test (which requires every rendered hook to have a
  consumer outside the templates — the new hooks are read by the browser
  script).

No new example-based unit tests and no new e2e specs were added, per the
repository's verification policy.

## Tradeoffs

* **Token revocation.** The one-tap button does not change the token lifecycle:
  the URL is still a bearer secret with the same one-time reveal, the same
  rotation and the same revocation. Rotating the link kills every subscription
  that was made with the old one, exactly as before — the button is only a
  faster way to hand the same secret to a calendar app.
* **Window shifting as logs arrive.** The feed is a *subscription*, not a
  snapshot: the calendar app polls it, and every poll re-derives the
  predictions from the current logs. A window that moves because a new log
  arrived therefore updates in the subscriber on the next poll. The `UID` of an
  event is a pure function of (kind, date), so a date that does not move keeps
  its identity — and a date that does move is a *different* event, which the
  subscriber sees as a removal plus an addition. The one-tap action does not
  change that; it only makes subscribing less error-prone, which matters
  because a mistyped URL is one of the ways a subscription silently stops
  being one.
* **No JS, no button.** The reveal page's subscribe action needs the app
  bundle. Without JavaScript the owner still has the URL and the copy button —
  the feature degrades to what shipped before, never to a broken page.
* **A link to Settings, not a link to the feed.** The stats-page link is one
  click away from the subscription but is not one. That is a deliberate
  consequence of showing the secret exactly once; the alternative — a working
  link on every stats page — would mean re-exposing a bearer token in a page
  that is not the reveal, which the existing one-time reveal exists to
  prevent.
* **`webcal://` is not universal.** Apple Calendar, Thunderbird and several
  others accept it; some apps only accept `https://` subscriptions. The `https`
  URL stays on the page for those.

## Next steps

1. Decide whether the stats-page affordance should stay a link to Settings or
   become a per-session reveal (a short-lived, owner-scoped "subscribe" token
   minted for the current session only) — the latter is a larger security
   decision and is deliberately out of scope here.
2. Consider a `webcal://` entry on the settings feed card itself for owners
   who rotate their link often, so the one-tap path does not require a reveal
   round-trip.
3. Consider carrying the fertile-window *range* (not only the ovulation day)
   in the feed, which the app already predicts and shows in the UI — a
   medical-safety review is required first, because a multi-day window in a
   calendar client is a longer-lived disclosure than a single day.
