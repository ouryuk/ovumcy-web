### Internal

- **README now documents `ovumcy notify --preflight`.** The CLI section's `notify` bullet
  describes the dry-run diagnostic added in a10044f8: the identical pass with no request, claim,
  watermark or write, one row per owner with the stable reason reminders are not arriving and the
  next fix, or `ovumcy-notify-preflight/v1` JSON, and a link to the "Diagnosing one silent owner"
  section of docs/notifications.md. No code or behaviour change.
