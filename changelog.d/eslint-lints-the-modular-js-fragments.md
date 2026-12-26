### Internal

- **ESLint now lints the modular JavaScript sources instead of the generated bundles.**
  The IIFE fragments under `web/src/js/app/` and `web/src/js/settings-export/` are
  concatenated by `scripts/build-js.mjs` into a shared closure, so no fragment
  parses or scopes on its own; linting them one by one buried real findings under
  `no-undef` noise, and they were skipped in favour of the 6,000-line generated
  bundles in `web/static/js`. An ESLint processor now joins each directory's
  fragments in build order and lints the result once, resolving cross-fragment
  references by scope rather than a hand-maintained globals list, so duplicate
  declarations, unused helpers and undefined names are reported against the
  modular source file and line they come from. The generated `app.js`,
  `settings-export.js` and `settings-import.js` bundles are no longer linted
  directly; the CI stale-bundle guard keeps them in sync with their sources.
  No behaviour changes.
