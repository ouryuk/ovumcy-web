package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"pgregory.net/rapid"
)

// For every budget, the webhook test probe is refused after exactly
// WebhookTestMax requests, while the /api catch-all — sized far above it — and
// the sibling webhook save route keep answering. Each probe makes the instance
// send one outbound request, so this cap, not APIMax, is what bounds how often
// one client can make it call a third party.
func TestWebhookTestProbeHasItsOwnBudget(t *testing.T) {
	handler := newRateLimitTestHandler(t)

	rapid.Check(t, func(rt *rapid.T) {
		budget := rapid.IntRange(1, 8).Draw(rt, "budget")

		app := fiber.New(fiberConfig(proxySettings{}))
		configureFiberMiddleware(app, runtimeConfig{
			RateLimits: rateLimitSettings{
				APIMax:            budget + 50,
				APIWindow:         time.Minute,
				WebhookTestMax:    budget,
				WebhookTestWindow: time.Minute,
			},
		}, handler)
		noContent := func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) }
		app.Post("/api/v1/users/current/webhook/test", noContent)
		app.Post("/api/v1/users/current/webhook", noContent)
		app.Get("/api/v1/ping", noContent)

		send := func(method, target string) int {
			request := httptest.NewRequest(method, target, nil)
			// A JSON client gets the 429 envelope; a browser form would be
			// redirected back to settings with a flash instead.
			request.Header.Set(fiber.HeaderAccept, fiber.MIMEApplicationJSON)
			response, err := app.Test(request, testConfigNoTimeout)
			if err != nil {
				rt.Fatalf("%s %s failed: %v", method, target, err)
			}
			defer func() { _ = response.Body.Close() }()
			return response.StatusCode
		}

		// The limiter runs ahead of CSRF, so a token-less POST within budget is
		// counted and then refused by CSRF (403); past it the limiter answers.
		for i := 1; i <= budget; i++ {
			if status := send(http.MethodPost, "/api/v1/users/current/webhook/test"); status == http.StatusTooManyRequests {
				rt.Fatalf("webhook test request %d of a budget of %d was rate limited", i, budget)
			}
		}
		if status := send(http.MethodPost, "/api/v1/users/current/webhook/test"); status != http.StatusTooManyRequests {
			rt.Fatalf("webhook test request past its budget of %d: got %d, want 429", budget, status)
		}
		if status := send(http.MethodPost, "/api/v1/users/current/webhook"); status == http.StatusTooManyRequests {
			rt.Fatalf("webhook save was rate limited by the test probe's budget")
		}
		if status := send(http.MethodGet, "/api/v1/ping"); status != http.StatusNoContent {
			rt.Fatalf("api request after the webhook test budget was spent: got %d, want 204", status)
		}
	})
}
