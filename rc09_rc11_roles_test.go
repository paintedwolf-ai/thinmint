package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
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

	plan := bundledPlanForTests(t)
	rep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Run.Tests != 10 {
		t.Fatalf("expected ten tests for Rust, got %d", rep.Run.Tests)
	}
	requireAnalyzedSurfaces(t, rep.Run.Languages, "rs")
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
	tsSrc := `import { test, expect } from "vitest";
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

	plan := bundledPlanForTests(t)
	rep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	wantSelectors := []string{
		"throws.test.ts::js_toThrow_unconstrained",
		"throws.test.ts::js_toThrow_constrained_message",
		"panics_test.go::TestPanicsBare",
		"panics_test.go::TestPanicsWithDiagnosticMessage",
		"panics_test.go::TestPanicsfWithDiagnosticMessage",
		"panics_test.go::TestPanicsWithValueConstrained",
		"panics_test.go::TestNotPanicsNegated",
		"test_raises.py::test_pytest_raises_broad",
		"test_raises.py::test_pytest_raises_specific",
	}
	if rep.Run.Tests != len(wantSelectors) {
		t.Fatalf("expected %d declarations discovered, got %d", len(wantSelectors), rep.Run.Tests)
	}
	requireAnalyzedSurfaces(t, rep.Run.Languages, "ts")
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
		{"test_raises.py::test_pytest_raises_broad", query.True},
		{"test_raises.py::test_pytest_raises_specific", query.False},
	}
	for _, tc := range cases {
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
