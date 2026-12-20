### Security

- **The webhook test button has its own rate limit.** `POST /api/v1/users/current/webhook/test`
  sends one outbound request to the stored endpoint per call, and until now only the `/api`
  budget (300 per minute) capped it. It now also draws on a per-IP budget of 10 requests per
  15 minutes, tunable with `RATE_LIMIT_WEBHOOK_TEST_MAX` and `RATE_LIMIT_WEBHOOK_TEST_WINDOW`.
