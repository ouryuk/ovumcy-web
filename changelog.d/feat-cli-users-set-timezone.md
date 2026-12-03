### Security

- **`ovumcy users set-timezone` gives a CLI-provisioned owner a timezone before their first browser visit.**
  Reminders and the calendar feed resolve "today" in the owner's persisted `users.timezone` and fall
  back to the server's zone when it is empty — and until now only a browser could write that column.
  An owner created with `ovumcy users create` who only used the webhook or the feed therefore had every
  reminder and feed date computed in the server's zone; the only override was `predict --tz`, which
  touched nothing persistent.

  `ovumcy users set-timezone <email>|--id <id> <IANA zone>` persists it: the zone must be an IANA name
  `time.LoadLocation` accepts (abbreviations, the `Local` token and unknown names are refused, and
  nothing is written), only `users.timezone` is updated (no session is revoked), and the readers load
  the column on each pass, so it applies to the very next reminder pass. An address matching more than
  one row is refused, naming the ids; retry with `--id`. `ovumcy predict` now projects in the stored
  zone when `--tz` is omitted (previously always `UTC`); `--tz` still overrides.
