### Fixed

- **A crafted privacy back link can no longer send you back to the page you are reading.** The
  value rendered into the privacy page's back link is accepted only when it names a real path,
  but a query with no path in front of it, reached through the privacy link's own `back`
  parameter (`/privacy?back=?back=%2Fdashboard`), slipped past every check: it is not an
  absolute URL, and the route-character check saw nothing to object to in the empty part before
  the `?`. The link then resolved against `/privacy` itself, so the back link pointed at the page
  it was on. Such a value now falls back to the page's normal destination (`/dashboard` signed
  in, `/login` otherwise), and the address filter never returns a query without the path it
  belongs to.
