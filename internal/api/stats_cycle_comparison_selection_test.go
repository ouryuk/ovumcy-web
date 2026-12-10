package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/ovumcy/ovumcy-web/internal/services"
)

// The comparison picks ride in the query string under the two names the
// cycle-history form's radios carry, so a plain submit and an htmx swap ask
// for the same page. The reader trims and passes the values through: whether
// a key names a cycle is decided against the owner's own rows, never here.
func TestCycleComparisonSelectionReadsBothQueryParameters(t *testing.T) {
	app := fiber.New()
	app.Get("/stats", func(c fiber.Ctx) error {
		selection := cycleComparisonSelectionFromRequest(c)
		return c.SendString(strings.Join([]string{selection.First, selection.Second, yesNo(selection)}, "\x1f"))
	})

	for name, target := range map[string]string{
		"both picks":    "/stats?compare=2026-01-01&with=2026-01-29",
		"one pick":      "/stats?compare=2026-01-01",
		"same row":      "/stats?compare=2026-01-01&with=2026-01-01",
		"padded":        "/stats?compare=%202026-01-01%20&with=2026-01-29",
		"nothing":       "/stats",
		"unknown names": "/stats?first=2026-01-01&second=2026-01-29",
	} {
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, target, nil), testConfigNoTimeout)
		if err != nil {
			t.Fatalf("%s: probe failed: %v", name, err)
		}
		body := mustReadBodyString(t, resp.Body)
		_ = resp.Body.Close()

		parts := strings.Split(body, "\x1f")
		if len(parts) != 3 {
			t.Fatalf("%s: unexpected probe answer %q", name, body)
		}
		want := "0"
		if (services.CycleComparisonSelection{First: parts[0], Second: parts[1]}).IsSet() {
			want = "1"
		}
		if parts[2] != want {
			t.Errorf("%s: IsSet disagreed with the selection it was built from: %q", name, body)
		}
	}

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/stats?compare=2026-01-01&with=2026-01-29", nil), testConfigNoTimeout)
	if err != nil {
		t.Fatalf("both picks probe failed: %v", err)
	}
	if got := mustReadBodyString(t, resp.Body); got != "2026-01-01\x1f2026-01-29\x1f1" {
		t.Fatalf("both picks = %q", got)
	}
	_ = resp.Body.Close()

	resp, err = app.Test(httptest.NewRequest(http.MethodGet, "/stats?compare=%202026-01-01%20&with=2026-01-29", nil), testConfigNoTimeout)
	if err != nil {
		t.Fatalf("padded probe failed: %v", err)
	}
	if got := mustReadBodyString(t, resp.Body); got != "2026-01-01\x1f2026-01-29\x1f1" {
		t.Fatalf("padded picks = %q, want trimmed keys", got)
	}
	_ = resp.Body.Close()
}

func yesNo(selection services.CycleComparisonSelection) string {
	if selection.IsSet() {
		return "1"
	}
	return "0"
}
