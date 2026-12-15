### Added

- **`ovumcy rotate-secret` carries the field-encrypted columns across a `SECRET_KEY` rotation.**
  `users.totp_secret` and `users.webhook_url` are encrypted under a key derived from `SECRET_KEY`, so
  until now rotating the secret broke every 2FA-enabled account (the challenge answered HTTP 500 even
  for a valid code) and silently disarmed every owner's webhook reminder, because `ovumcy notify`
  treats an undecryptable `webhook_url` as "no deliverable endpoint". The new operator CLI reads the
  outgoing key from `OLD_SECRET_KEY`/`OLD_SECRET_KEY_FILE` and the incoming one from
  `SECRET_KEY`/`SECRET_KEY_FILE` — the same resolver and minimum-strength checks the server boots
  with, never argv — and refuses identical or missing keys. Without `--apply` it is a read-only
  inspection that prints counts (`totp_to_rotate`, `totp_legacy_upgraded`, `totp_already_new`,
  `webhook_to_rotate`, `webhook_legacy_upgraded`, `webhook_already_new`, `unreadable_fields`) as text
  or as an `ovumcy-rotate-secret/v1` JSON document, never a plaintext, ciphertext or key.
  `--apply` re-encrypts every field that opens under the old key in one transaction, upgrading pre-AAD
  legacy ciphertexts, skipping fields already under the new key (idempotent), and rolling back
  completely when a stored field opens under neither key — naming only the user id and the column.
  Calendar-feed verifier MACs, the feed key epoch, sessions and `auth_session_version` are untouched:
  sealed cookies and bearer feeds still invalidate on the next server start, by design.
