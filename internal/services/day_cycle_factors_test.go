package services

import (
	"strings"
	"testing"

	"github.com/ovumcy/ovumcy-web/internal/models"
)

func TestNormalizeDayCycleFactorKeysStabilizesOrderAndRejectsUnknownValues(t *testing.T) {
	keys, allValid := NormalizeDayCycleFactorKeys([]string{
		models.CycleFactorTravel,
		"  stress ",
		models.CycleFactorTravel,
		"unknown",
	})

	if allValid {
		t.Fatal("expected invalid values to be reported")
	}
	if len(keys) != 2 {
		t.Fatalf("expected two normalized keys, got %#v", keys)
	}
	if keys[0] != models.CycleFactorStress || keys[1] != models.CycleFactorTravel {
		t.Fatalf("expected stable supported order, got %#v", keys)
	}
}

func TestDayCycleFactorKeySetUsesNormalizedKeys(t *testing.T) {
	set := DayCycleFactorKeySet([]string{" travel ", models.CycleFactorStress, models.CycleFactorStress})
	if len(set) != 2 {
		t.Fatalf("expected two unique factors, got %#v", set)
	}
	if !set[models.CycleFactorStress] || !set[models.CycleFactorTravel] {
		t.Fatalf("expected normalized factor keys, got %#v", set)
	}
}

// TestSupportedDayCycleFactorKeysReturnsDefensiveCopy pins that the catalogue
// handed to page views (page_view_data_helpers) is a copy: a handler appending
// to or reordering it must not change what any later request is offered, and
// every entry must itself be a key the normalizer accepts.
func TestSupportedDayCycleFactorKeysReturnsDefensiveCopy(t *testing.T) {
	first := SupportedDayCycleFactorKeys()
	if len(first) != len(supportedDayCycleFactorKeys) || len(first) == 0 {
		t.Fatalf("expected the full catalogue, got %#v", first)
	}
	for _, key := range first {
		if normalizeDayCycleFactorKey(key) != key {
			t.Fatalf("catalogue entry %q is not a canonical key", key)
		}
	}

	// Overwrite both ends of the returned slice: a shared backing array would
	// hand both slots to the next caller.
	first[0] = "tampered"
	first[len(first)-1] = "tampered"

	second := SupportedDayCycleFactorKeys()
	if second[0] == "tampered" || second[len(second)-1] == "tampered" || len(second) != len(supportedDayCycleFactorKeys) {
		t.Fatalf("mutating a returned catalogue leaked into the next call: %#v", second)
	}
}

// TestDayCycleFactorResolversCoverEverySupportedKey walks the catalogue and
// checks each key resolves to a non-empty, pairwise-distinct translation key
// and icon, so no two factors can render with the same label or glyph.
func TestDayCycleFactorResolversCoverEverySupportedKey(t *testing.T) {
	seenKeys := map[string]string{}
	seenIcons := map[string]string{}
	for _, key := range supportedDayCycleFactorKeys {
		label := DayCycleFactorTranslationKey(key)
		if label == "" {
			t.Fatalf("supported key %q has no translation key", key)
		}
		if other, dup := seenKeys[label]; dup {
			t.Fatalf("keys %q and %q share translation key %q", other, key, label)
		}
		seenKeys[label] = key

		icon := DayCycleFactorIcon(key)
		if icon == "" {
			t.Fatalf("supported key %q has no icon", key)
		}
		if other, dup := seenIcons[icon]; dup {
			t.Fatalf("keys %q and %q share icon %q", other, key, icon)
		}
		seenIcons[icon] = key
	}
}

// TestDayCycleFactorResolversNormalizeInput mirrors how the template helper
// receives keys: the normalizer accepts surrounding whitespace and case, and
// the resolvers must agree with it rather than fall to the fallback.
func TestDayCycleFactorResolversNormalizeInput(t *testing.T) {
	if got := DayCycleFactorTranslationKey("  SLEEP_DISRUPTION "); got != "dashboard.cycle_factors.sleep_disruption" {
		t.Fatalf("expected the sleep_disruption label for a padded, upper-cased key, got %q", got)
	}
	if got := DayCycleFactorIcon(" Medication_Change "); got != "💊" {
		t.Fatalf("expected the medication icon for a padded, mixed-case key, got %q", got)
	}
}

// TestDayCycleFactorResolversFallBackForUnknownKeys pins the fallbacks the
// day template relies on: an empty label (so the helper can skip the entry)
// and the neutral bullet icon, never an empty glyph.
func TestDayCycleFactorResolversFallBackForUnknownKeys(t *testing.T) {
	for _, raw := range []string{"", "   ", "unknown", "stress!", strings.Repeat("stress", 100)} {
		if got := DayCycleFactorTranslationKey(raw); got != "" {
			t.Fatalf("expected no translation key for %q, got %q", raw, got)
		}
		if got := DayCycleFactorIcon(raw); got != "•" {
			t.Fatalf("expected the fallback icon for %q, got %q", raw, got)
		}
	}
}
