package query

import (
	"strings"
	"testing"
)

func testReg() Registry {
	return Registry{
		Scopes: map[string]map[string]string{
			"test": {"test": "Test"},
		},
		Fields: map[string]map[string]string{
			"Test":  {"checks": "[]Check"},
			"Check": {},
		},
		Facts: map[string][]string{
			"inert": {"Check"},
		},
		Witnesses: map[string][]string{
			"source_span":       {"Check"},
			"observation_trace": {"Check"},
			"typed_value":       {"Check"},
		},
	}
}

func TestGateValidation(t *testing.T) {
	reg := testReg()

	// Positive: gate: true on cannot_fail compiles and Describe shows gate: true.
	validYAML := `schema: thinmint.rules/v1
rules:
- id: G1
  title: Certain check
  scope: test
  severity: medium
  claim: cannot_fail
  gate: true
  select:
    from: test.checks
    as: c
    where:
      fact: [inert, c]
  witness: source_span
  risk: Never fails.
  advice: Fix the assertion.
`
	plan, err := Compile([]Source{{Name: "valid.yaml", Data: []byte(validYAML)}}, reg)
	if err != nil {
		t.Fatalf("expected valid gate rule to compile, got %v", err)
	}
	if !plan.Rules[0].Gate {
		t.Fatalf("expected Gate=true on compiled rule")
	}
	desc, err := plan.Describe("rules", "G1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(desc, "gate: true") {
		t.Fatalf("expected Describe to include gate: true, got:\n%s", desc)
	}

	// Countercase: gate: true on admits is rejected with source location.
	badYAML := `schema: thinmint.rules/v1
rules:
- id: G2
  title: Admits check
  scope: test
  severity: medium
  claim: admits
  gate: true
  select:
    from: test.checks
    as: c
    where:
      fact: [inert, c]
  witness: typed_value
  risk: Admits wrong value.
  advice: If contract requires it, check value.
`
	if _, err := Compile([]Source{{Name: "bad.yaml", Data: []byte(badYAML)}}, reg); err == nil {
		t.Fatalf("expected gate: true on admits rule to fail compilation")
	} else if !strings.Contains(err.Error(), "bad.yaml:") || !strings.Contains(err.Error(), "gate: true") {
		t.Fatalf("expected source-located gate error, got: %v", err)
	}
}

func TestAdviceTemplateValidation(t *testing.T) {
	reg := testReg()

	// Positive: {witness} and {check_kind} allowed on observation_trace.
	validAdmits := `schema: thinmint.rules/v1
rules:
- id: A1
  title: Weak check
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      fact: [inert, c]
  witness: observation_trace
  risk: Weak.
  advice: If contents matter, add a {check_kind} check that rejects {witness}.
  advice_variants:
    no_witness: If contents matter, add a value check.
`
	if _, err := Compile([]Source{{Name: "ok.yaml", Data: []byte(validAdmits)}}, reg); err != nil {
		t.Fatalf("expected valid advice template to compile, got %v", err)
	}

	// Countercase: {witness} on source_span is rejected with source location.
	badWitnessField := `schema: thinmint.rules/v1
rules:
- id: A2
  title: Source span rule
  scope: test
  severity: medium
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      fact: [inert, c]
  witness: source_span
  risk: Never fails.
  advice: Reject {witness}.
`
	if _, err := Compile([]Source{{Name: "bad_field.yaml", Data: []byte(badWitnessField)}}, reg); err == nil {
		t.Fatalf("expected {witness} on source_span to be rejected")
	} else if !strings.Contains(err.Error(), "bad_field.yaml:") || !strings.Contains(err.Error(), "witness") {
		t.Fatalf("expected source-located placeholder error, got: %v", err)
	}

	// Countercase: unknown placeholder in advice_variants is rejected.
	badVariant := `schema: thinmint.rules/v1
rules:
- id: A3
  title: Source span rule
  scope: test
  severity: medium
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      fact: [inert, c]
  witness: source_span
  risk: Never fails.
  advice: Fix it.
  advice_variants:
    collection_literal: Remove {unknown_field}.
`
	if _, err := Compile([]Source{{Name: "bad_variant.yaml", Data: []byte(badVariant)}}, reg); err == nil {
		t.Fatalf("expected unknown placeholder in advice_variants to be rejected")
	} else if !strings.Contains(err.Error(), "bad_variant.yaml:") || !strings.Contains(err.Error(), "unknown_field") {
		t.Fatalf("expected source-located unknown placeholder error, got: %v", err)
	}
}
