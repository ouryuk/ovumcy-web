package services

import (
	"strings"
	"testing"

	"github.com/ovumcy/ovumcy-web/internal/i18n"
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

func TestDayCycleFactorPresentationHelpersNormalizeInputAndFallBack(t *testing.T) {
	supported := SupportedDayCycleFactorKeys()
	if len(supported) == 0 {
		t.Fatal("expected at least one supported cycle factor")
	}

	for _, key := range supported {
		if got, want := DayCycleFactorTranslationKey("  "+key+"  "), "dashboard.cycle_factors."+key; got != want {
			t.Errorf("DayCycleFactorTranslationKey(%q) = %q, want %q", key, got, want)
		}
		if icon := DayCycleFactorIcon(key); icon == "" || icon == "•" {
			t.Errorf("DayCycleFactorIcon(%q) = %q, want a factor-specific icon", key, icon)
		}
	}

	if got := DayCycleFactorTranslationKey("unknown"); got != "" {
		t.Errorf("expected no translation key for an unknown factor, got %q", got)
	}
	if got := DayCycleFactorTranslationKey(""); got != "" {
		t.Errorf("expected no translation key for an empty factor, got %q", got)
	}
	if got := DayCycleFactorIcon("unknown"); got != "•" {
		t.Errorf("expected the generic bullet for an unknown factor, got %q", got)
	}
}

func TestDayCycleFactorTranslationKeysResolveInEveryLocale(t *testing.T) {
	manager, err := i18n.NewManager(i18n.LangEN)
	if err != nil {
		t.Fatalf("i18n.NewManager: %v", err)
	}

	for _, language := range manager.SupportedLanguages() {
		messages := manager.Messages(language)
		for _, key := range SupportedDayCycleFactorKeys() {
			translationKey := DayCycleFactorTranslationKey(key)
			if copyText, ok := messages[translationKey]; !ok || strings.TrimSpace(copyText) == "" {
				t.Errorf("locale %s has no copy for %s (factor %q)", language, translationKey, key)
			}
		}
	}
}
