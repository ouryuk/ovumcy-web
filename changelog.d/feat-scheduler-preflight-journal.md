### Added

- **The built-in reminder scheduler logs the preflight verdict for every owner that needs attention.**
  `ovumcy notify --preflight` explained why an owner's reminders were not arriving, but it needed a
  shell. The scheduled daily pass now attaches the same recorder to the delivery pass it already
  runs and writes one line per actionable owner to the server log, for example
  `reminder scheduler: notify preflight owner_id=3 reason=endpoint_unreadable actionable=true`.
  The reason keys are the preflight's published ones (plus `delivery_failed` and its detail, which
  only a real pass can report); owners with nothing to act on write nothing. The line carries the
  owner id, the reason key and the flag and never the destination host, URL, path, query, userinfo
  or token. The CLI preflight and its output are unchanged.
