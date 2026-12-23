package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestRustShouldPanicParsedExpectedCases(t *testing.T) {
	rustSrc := `
const MSG: &str = "boom";

#[test]
#[should_panic]
fn absent_expected() {
    prep();
    work(-1);
}

#[test]
#[should_panic(expected = "")]
fn empty_expected() {
    prep();
    work(-1);
}

#[test]
#[should_panic(expected = r#""#)]
fn empty_raw_expected() {
    prep();
    work(-1);
}

#[test]
#[should_panic(expected = "\
   ")]
fn continuation_empty_expected() {
    prep();
    work(-1);
}

#[test]
#[should_panic(expected = "\
   boom")]
fn continuation_nonempty_expected() {
    prep();
    work(-1);
}

#[test]
#[should_panic(expected = "boom")]
fn nonempty_expected() {
    prep();
    work(-1);
}

#[test]
#[should_panic(expected = r#"boom"#)]
fn nonempty_raw_expected() {
    prep();
    work(-1);
}

#[test]
#[should_panic(expected = MSG)]
fn unmodeled_const_expected() {
    prep();
    work(-1);
}

#[test]
#[should_panic(expected = concat!("a", "b"))]
fn unmodeled_macro_expected() {
    prep();
    work(-1);
}

#[test]
#[should_panic(expected = "\q")]
fn unmodeled_escape_expected() {
    prep();
    work(-1);
}
` + failingRS
	initFactTestRepo(t, map[string]string{"lib.rs": rustSrc})

	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	wantTests := []string{
		"lib.rs::absent_expected",
		"lib.rs::empty_expected",
		"lib.rs::empty_raw_expected",
		"lib.rs::continuation_empty_expected",
		"lib.rs::continuation_nonempty_expected",
		"lib.rs::nonempty_expected",
		"lib.rs::nonempty_raw_expected",
		"lib.rs::unmodeled_const_expected",
		"lib.rs::unmodeled_macro_expected",
		"lib.rs::unmodeled_escape_expected",
	}
	if rep.Run.Tests != len(wantTests) {
		t.Fatalf("expected %d Rust declarations discovered, got %d", len(wantTests), rep.Run.Tests)
	}

	// Verify structured expected_failure attribute Region on every declaration.
	idx := index.New(nil, nil)
	if err := idx.Add("lib.rs", []byte(rustSrc)); err != nil {
		t.Fatal(err)
	}
	lowered := idx.Open().Tests("lib.rs")
	if len(lowered) != len(wantTests) {
		t.Fatalf("expected %d lowered Rust declarations, got %d", len(wantTests), len(lowered))
	}
	for _, lt := range lowered {
		var sawRegion bool
		for _, r := range lt.Regions {
			if r.Kind == "expected_failure" && r.Variant == "attribute" {
				sawRegion = true
				break
			}
		}
		if !sawRegion {
			t.Fatalf("%q: expected Region{Kind:expected_failure, Variant:attribute}, got %+v", lt.Name, lt.Regions)
		}
	}

	// Verify three-valued root_failure truth under both positive and negated probes.
	probeYAML := `schema: thinmint.rules/v1
rules:
  - id: P_POS
    title: Positive root_failure probe
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [root_failure, item]
    witness: source_span
    risk: probe
    advice: probe
  - id: P_NEG
    title: Negated root_failure probe
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        not:
          fact: [root_failure, item]
    witness: source_span
    risk: probe
    advice: probe
`
	probePath := filepath.Join(t.TempDir(), "probe.yaml")
	if err := os.WriteFile(probePath, []byte(probeYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	probePlan, err := compile(probePath, false)
	if err != nil {
		t.Fatal(err)
	}

	hasT626 := func(name string) bool {
		for _, g := range rep.Groups {
			if g.Test != name {
				continue
			}
			for _, f := range g.Findings {
				if f.Rule.ID == "T626" {
					return true
				}
			}
		}
		return false
	}

	cases := []struct {
		name     string
		wantPos  query.Truth
		wantNeg  query.Truth
		wantT626 bool
	}{
		{"absent_expected", query.True, query.False, true},
		{"empty_expected", query.True, query.False, true},
		{"empty_raw_expected", query.True, query.False, true},
		{"continuation_empty_expected", query.True, query.False, true},
		{"continuation_nonempty_expected", query.False, query.True, false},
		{"nonempty_expected", query.False, query.True, false},
		{"nonempty_raw_expected", query.False, query.True, false},
		{"unmodeled_const_expected", query.Unknown, query.Unknown, false},
		{"unmodeled_macro_expected", query.Unknown, query.Unknown, false},
		{"unmodeled_escape_expected", query.Unknown, query.Unknown, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sel := "lib.rs::" + tc.name
			pos, err := engine.ExplainRule(probePlan, engine.Options{}, "P_POS", sel)
			if err != nil {
				t.Fatal(err)
			}
			neg, err := engine.ExplainRule(probePlan, engine.Options{}, "P_NEG", sel)
			if err != nil {
				t.Fatal(err)
			}
			if len(pos.Bindings) != 1 || pos.Bindings[0].Truth != tc.wantPos {
				t.Fatalf("%s: P_POS = %+v, want %s", tc.name, pos.Bindings, tc.wantPos)
			}
			if len(neg.Bindings) != 1 || neg.Bindings[0].Truth != tc.wantNeg {
				t.Fatalf("%s: P_NEG = %+v, want %s", tc.name, neg.Bindings, tc.wantNeg)
			}
			if got := hasT626(tc.name); got != tc.wantT626 {
				t.Fatalf("%s: hasT626 = %v, want %v", tc.name, got, tc.wantT626)
			}
		})
	}
}

func TestTestifyPanicsDiagnosticArgsPreserveOtherFrameworkConstraints(t *testing.T) {
	goSrc := `package p

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPanicsBare(t *testing.T) {
	assert.Panics(t, func() { prep(); work(-1) })
}

func TestPanicsWithDiagnosticMessage(t *testing.T) {
	assert.Panics(t, func() { prep(); work(-1) }, "expected panic on bad input")
}

func TestPanicsfWithDiagnosticMessage(t *testing.T) {
	assert.Panicsf(t, func() { prep(); work(-1) }, "expected panic for %d", -1)
}

func TestPanicsWithValueConstrained(t *testing.T) {
	assert.PanicsWithValue(t, "boom", func() { prep(); work(-1) })
}

func TestNotPanicsNegated(t *testing.T) {
	assert.NotPanics(t, func() { prep(); work(-1) })
}
`
	tsSrc := `
test('js_toThrow_unconstrained', () => {
  expect(() => { prep(); work(-1); }).toThrow();
});

test('js_toThrow_constrained_message', () => {
  expect(() => { prep(); work(-1); }).toThrow('boom');
});
`
	pySrc := `
import pytest

def test_pytest_raises_broad():
    with pytest.raises(Exception):
        prep()
        work(-1)

def test_pytest_raises_specific():
    with pytest.raises(ValueError):
        prep()
        work(-1)
`
	initFactTestRepo(t, map[string]string{
		"panics_test.go": goSrc,
		"throws.test.ts": tsSrc,
		"test_raises.py": pySrc,
	})

	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	wantSelectors := []string{
		"panics_test.go::TestPanicsBare",
		"panics_test.go::TestPanicsWithDiagnosticMessage",
		"panics_test.go::TestPanicsfWithDiagnosticMessage",
		"panics_test.go::TestPanicsWithValueConstrained",
		"panics_test.go::TestNotPanicsNegated",
		"throws.test.ts::js_toThrow_unconstrained",
		"throws.test.ts::js_toThrow_constrained_message",
		"test_raises.py::test_pytest_raises_broad",
		"test_raises.py::test_pytest_raises_specific",
	}
	waits := map[string]bool{}
	wantSelectors = slices.DeleteFunc(wantSelectors, func(selector string) bool {
		path, name, _ := strings.Cut(selector, "::")
		waits[selector] = whereOn(t, path, name) == nil
		return waits[selector]
	})
	if rep.Run.Tests != len(wantSelectors) {
		t.Fatalf("expected %d declarations discovered, got %d", len(wantSelectors), rep.Run.Tests)
	}
	for _, sel := range wantSelectors {
		if _, err := engine.InspectFacts(engine.Options{}, sel, "", ""); err != nil {
			t.Fatalf("expected declaration %q to be discovered: %v", sel, err)
		}
	}

	probeYAML := `schema: thinmint.rules/v1
rules:
  - id: P_ROOT
    title: Root failure probe
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [root_failure, item]
    witness: source_span
    risk: probe
    advice: probe
`
	probePath := filepath.Join(t.TempDir(), "probe_root.yaml")
	if err := os.WriteFile(probePath, []byte(probeYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	probePlan, err := compile(probePath, false)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		sel      string
		wantRoot query.Truth
	}{
		{"panics_test.go::TestPanicsBare", query.True},
		{"panics_test.go::TestPanicsWithDiagnosticMessage", query.True},
		{"panics_test.go::TestPanicsfWithDiagnosticMessage", query.True},
		{"panics_test.go::TestPanicsWithValueConstrained", query.False},
		{"panics_test.go::TestNotPanicsNegated", query.False},
		{"throws.test.ts::js_toThrow_unconstrained", query.True},
		{"throws.test.ts::js_toThrow_constrained_message", query.False},
		{"test_raises.py::test_pytest_raises_broad", query.True},
		{"test_raises.py::test_pytest_raises_specific", query.False},
	}
	for _, tc := range cases {
		if waits[tc.sel] {
			continue
		}
		t.Run(tc.sel, func(t *testing.T) {
			why, err := engine.ExplainRule(probePlan, engine.Options{}, "P_ROOT", tc.sel)
			if err != nil {
				t.Fatal(err)
			}
			if len(why.Bindings) == 0 || why.Bindings[0].Truth != tc.wantRoot {
				t.Fatalf("%s: root_failure = %+v, want %s", tc.sel, why.Bindings, tc.wantRoot)
			}
		})
	}
}
