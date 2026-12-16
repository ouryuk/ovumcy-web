### Added

- **One-tap calendar subscription, and a subscribe link on the Insights page.** The calendar
  feed's one-time reveal page now carries a **Subscribe in calendar** button next to the copy
  button: it hands the very same subscribe URL to the OS calendar app in its `webcal://` form,
  so an owner no longer has to know that their calendar app can accept a URL by hand. The
  conversion is scheme-only — host, path, query and fragment are preserved verbatim, so the
  secret token in the path is untouched — and a URL that is not a usable `http(s)` URL renders
  no button at all rather than a link to a placeholder. The `https://` URL and the copy button
  stay where they were, for clients that only accept `https://` subscriptions. The Insights
  page (`/stats`) also gained a **Subscribe in calendar** link that points at the calendar-feed
  section of Settings: it carries no token, because the subscribe URL is a secret shown exactly
  once and a working link on every page view would re-expose it. Token rotation, revocation and
  the medical-safety suppression gate are unchanged.
