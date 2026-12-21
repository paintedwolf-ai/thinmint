package engine

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestRegistryFactClassification(t *testing.T) {
	reg := Registry()
	if err := ValidateRegistryClasses(reg); err != nil {
		t.Fatalf("live Registry failed classification check: %v", err)
	}
	if len(reg.Facts) < 100 {
		t.Fatalf("expected full fact registry, got %d facts", len(reg.Facts))
	}

	// Positive cases required by FM01/FM07.
	checks := map[string]string{
		"check_operator":    FactClassPrimitive,
		"positive_constant": FactClassDerivable,
		"accepts_family":    FactClassReplay,
		"accepts_before":    FactClassReplay,
		"accepts_after":     FactClassReplay,
		"consistent":        FactClassReplay,
		"flows_to":          FactClassPrimitive,
		"flow_kind":         FactClassPrimitive,
		"unknown_extent":    FactClassPrimitive,
		"unknown_reaches":   FactClassPrimitive,
		"testing_handle":    FactClassPrimitive,
	}
	for name, want := range checks {
		got := reg.FactDocs[name].Class
		if got != want {
			t.Errorf("fact %q class = %q, want %q", name, got, want)
		}
	}
}

func TestValidateRegistryClassesRejectsUnclassified(t *testing.T) {
	reg := query.Registry{
		Facts: map[string][]string{
			"known_prim":   {"Value"},
			"unclassified": {"Check"},
		},
		FactDocs: map[string]query.FactMeta{
			"known_prim":   {Class: FactClassPrimitive},
			"unclassified": {Question: "missing class"},
		},
	}
	err := ValidateRegistryClasses(reg)
	if err == nil {
		t.Fatal("expected ValidateRegistryClasses to reject unclassified fact")
	}
	if !strings.Contains(err.Error(), "unclassified") {
		t.Fatalf("expected error to name unclassified fact, got %v", err)
	}

	// Also reject a fact completely missing from FactDocs.
	reg2 := query.Registry{
		Facts: map[string][]string{
			"orphan_fact": {"Test"},
		},
		FactDocs: map[string]query.FactMeta{},
	}
	if err := ValidateRegistryClasses(reg2); err == nil || !strings.Contains(err.Error(), "orphan_fact") {
		t.Fatalf("expected error naming orphan_fact, got %v", err)
	}
}
