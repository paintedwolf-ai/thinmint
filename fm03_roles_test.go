package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func TestFM03FallibilityAndBoundRoleControls(t *testing.T) {
	t.Run("expected_failure fallibility: pure-but-partial vs known-total vs unresolved", func(t *testing.T) {
		const helpers = `
def add_one(x):
    return x + 1

def div_one(x):
    return 1 / x
`
		cases := []struct {
			name     string
			body     string
			wantT627 bool
			wantT626 bool
			wantPath string
			wantLine int
		}{
			{
				name: "pure-but-partial helper plus subject is fallible and fires T626/T627",
				body: `import pytest
from helpers import div_one

def test_case():
    with pytest.raises(Exception):
        y = div_one(0)
        work(y)
`,
				wantT627: true,
				wantT626: true,
				wantPath: "test_case.py",
				wantLine: 7,
			},
			{
				name: "known-total helper plus single opaque subject clears T626/T627",
				body: `import pytest
from helpers import add_one

def test_case():
    with pytest.raises(Exception):
        y = add_one(1)
        work(y)
`,
				wantT627: false,
				wantT626: false,
			},
			{
				name: "unresolved call plus subject is fallible and fires T626/T627",
				body: `import pytest

def test_case():
    with pytest.raises(Exception):
        y = unknown_setup()
        work(y)
`,
				wantT627: true,
				wantT626: true,
				wantPath: "test_case.py",
				wantLine: 6,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rep := lossScan(t, nil, map[string]string{
					"helpers.py":   helpers,
					"test_case.py": tc.body,
				})
				got627 := hasRule(rep, "T627")
				got626 := hasRule(rep, "T626")
				if got627 != tc.wantT627 {
					t.Errorf("T627 = %v, want %v", got627, tc.wantT627)
				}
				if got626 != tc.wantT626 {
					t.Errorf("T626 = %v, want %v", got626, tc.wantT626)
				}
				// Verify predicate, witness, and competing-site evidence agree when T626 fires.
				if tc.wantT626 {
					found := findRuleFinding(rep, "T626")
					if found == nil || found.Witness == nil || found.Witness.Type != "source_span" || found.Witness.Value != "work" {
						t.Fatalf("expected T626 competing-site witness value %q, got %+v", "work", found)
					}
					if !hasRelatedSpan(found, tc.wantPath, tc.wantLine) {
						t.Fatalf("expected T626 Related to contain competing site %s:%d, got %+v", tc.wantPath, tc.wantLine, found.Related)
					}
				}
			})
		}
	})

	t.Run("region boundary controls: before-region vs inside-region vs unrelated-region vs nested-call", func(t *testing.T) {
		// 1. prep() BEFORE entering with pytest.raises(Exception) -> must CLEAR T626 & T627!
		beforeRep := lossScan(t, nil, map[string]string{
			"test_before.py": `import pytest

def test_before():
    y = prep()
    with pytest.raises(Exception):
        work(y)
`,
		})
		if hasRule(beforeRep, "T626") || hasRule(beforeRep, "T627") {
			t.Fatalf("prep() before expected_failure region must not be treated as competing; got groups=%+v", beforeRep.Groups)
		}

		// 2. Both prep() and work(y) INSIDE with pytest.raises(Exception) -> fires T626 with exact site line 6 & label "work".
		insideRep := lossScan(t, nil, map[string]string{
			"test_inside.py": `import pytest

def test_inside():
    with pytest.raises(Exception):
        y = prep()
        work(y)
`,
		})
		fInside := findRuleFinding(insideRep, "T626")
		if fInside == nil || fInside.Witness == nil || fInside.Witness.Value != "work" || !hasRelatedSpan(fInside, "test_inside.py", 6) {
			t.Fatalf("expected T626 inside region with witness 'work' and related test_inside.py:6, got %+v", fInside)
		}

		// 3. Unrelated earlier expected_failure region -> must CLEAR T626 on second single-call region.
		unrelatedRep := lossScan(t, nil, map[string]string{
			"test_unrelated.py": `import pytest

def test_unrelated():
    with pytest.raises(ValueError):
        prep()
    with pytest.raises(Exception):
        work(-1)
`,
		})
		if hasRule(unrelatedRep, "T626") {
			t.Fatalf("unrelated earlier expected_failure region must not cause T626 on single-call region; got groups=%+v", unrelatedRep.Groups)
		}

		// 4. Nested call inside expected_failure region -> fires T626 with exact site line 5 & label "work".
		nestedRep := lossScan(t, nil, map[string]string{
			"test_nested.py": `import pytest

def test_nested():
    with pytest.raises(Exception):
        work(make_item(), -1)
`,
		})
		fNested := findRuleFinding(nestedRep, "T626")
		if fNested == nil || fNested.Witness == nil || fNested.Witness.Value != "work" || !hasRelatedSpan(fNested, "test_nested.py", 5) {
			t.Fatalf("expected T626 nested call with witness 'work' and related test_nested.py:5, got %+v", fNested)
		}
	})

	t.Run("bound framework role vs no-binding control", func(t *testing.T) {
		bound := lossScan(t, nil, map[string]string{
			"test_bound.py": `import pytest

def test_bound():
    with pytest.raises(Exception):
        prep()
        work(-1)
`,
		})
		if !hasRule(bound, "T626") || !hasRule(bound, "T627") {
			t.Fatalf("expected bound pytest.raises(Exception) to fire T626 and T627, got groups=%d", len(bound.Groups))
		}

		unbound := lossScan(t, nil, map[string]string{
			"test_unbound.py": `def raises(exc):
    return exc

def test_unbound():
    with raises(Exception):
        prep()
        work(-1)
`,
		})
		if hasRule(unbound, "T626") || hasRule(unbound, "T627") {
			t.Fatalf("unbound local raises(Exception) without framework import must not bind expected_failure role; got groups=%+v", unbound.Groups)
		}
	})

	t.Run("non-throws check inside expected_failure block does not fire T627", func(t *testing.T) {
		rep := lossScan(t, nil, map[string]string{
			"test_inner_assert.py": `import pytest

def test_inner_check():
    with pytest.raises(ValueError):
        x = prep()
        assert x == 1
        work(x)
`,
		})
		var t627Count int
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T627" {
					t627Count++
					if f.Span.Line != 4 {
						t.Fatalf("T627 must fire only on the throws check at line 4, got line %d (%s)", f.Span.Line, f.Evidence)
					}
				}
			}
		}
		if t627Count != 1 {
			t.Fatalf("expected exactly 1 T627 finding on pytest.raises, got %d", t627Count)
		}
	})

	t.Run("js expected_failure closure stays resolved and avoids duplicate ops", func(t *testing.T) {
		rep := lossScan(t, nil, map[string]string{
			"schema.test.ts": `import { expect, test } from "vitest";
import { z } from "zod";

test("nested call in toThrow closure", () => {
  expect(() => z.string().parse(buildInput())).toThrow();
});
`,
		})
		if rep.Run.Unresolved != 0 {
			t.Fatalf("expected 0 unresolved tests for toThrow closure, got %d", rep.Run.Unresolved)
		}
		f := findRuleFinding(rep, "T626")
		if f == nil {
			t.Fatalf("expected T626 on nested calls inside toThrow closure")
		}
	})

	t.Run("rust built-in attributes vs qualified lookalikes and framework bindings", func(t *testing.T) {
		// Real unqualified #[should_panic] fires T626; #[should_panic(expected = ...)] clears T626;
		// qualified lookalike #[my_crate::should_panic] must NOT bind as should_panic.
		broad := lossScan(t, nil, map[string]string{
			"lib.rs": `#[test]
#[should_panic]
fn test_broad() {
    prep();
    work();
}
`,
		})
		if !hasRule(broad, "T626") {
			t.Fatalf("unqualified #[should_panic] with two fallible calls must fire T626")
		}

		expected := lossScan(t, nil, map[string]string{
			"lib.rs": `#[test]
#[should_panic(expected = "boom")]
fn test_expected() {
    prep();
    work();
}
`,
		})
		if hasRule(expected, "T626") {
			t.Fatalf("#[should_panic(expected = ...)] must clear T626")
		}

		lookalikePanic := lossScan(t, nil, map[string]string{
			"lib.rs": `#[test]
#[my_crate::should_panic]
fn test_lookalike_panic() {
    prep();
    work();
}
`,
		})
		if hasRule(lookalikePanic, "T626") {
			t.Fatalf("qualified lookalike #[my_crate::should_panic] must not bind as built-in should_panic")
		}

		// Real unqualified #[ignore] sets Skipped=true; qualified lookalike #[other::ignore] must NOT skip.
		lowerAll := func(src string) []*graph.Test {
			t.Helper()
			idx := &graph.Index{Frameworks: frameworks.Builtin()}
			if err := idx.Add("lib.rs", []byte(src)); err != nil {
				t.Fatal(err)
			}
			return idx.Lowerer(map[string]bool{"lib.rs": true})("lib.rs")
		}
		lowerOne := func(src string) *graph.Test {
			t.Helper()
			tests := lowerAll(src)
			if len(tests) != 1 {
				t.Fatalf("expected 1 lowered test, got %d", len(tests))
			}
			return tests[0]
		}
		realIgnore := lowerOne(`#[test]
#[ignore]
fn test_ignored() {
    assert_eq!(1, 1);
}
`)
		if !realIgnore.Skipped {
			t.Fatalf("unqualified #[ignore] must set Test.Skipped=true")
		}

		lookalikeIgnore := lowerOne(`#[test]
#[other::ignore]
fn test_lookalike_ignore() {
    assert_eq!(1, 1);
}
`)
		if lookalikeIgnore.Skipped {
			t.Fatalf("qualified lookalike #[other::ignore] must not set Test.Skipped=true")
		}

		// Supported framework quickcheck forms MUST both discover the test AND bind property_verdict (clearing T702).
		for _, attr := range []string{"#[quickcheck]", "#[quickcheck_macros::quickcheck]", "#[quickcheck::quickcheck]"} {
			src := "pub fn total(x: i32) -> i32 { x + 1 }\n" + attr + "\nfn prop_total(x: i32) -> bool { total(x) > x }\n"
			gt := lowerOne(src)
			if len(gt.Checks) != 1 || gt.Checks[0].Variant != "property_verdict" {
				t.Fatalf("supported framework attribute %s must discover test and bind property_verdict check, got checks=%+v", attr, gt.Checks)
			}
			qc := lossScan(t, nil, map[string]string{"lib.rs": src})
			if hasRule(qc, "T702") {
				t.Fatalf("supported framework attribute %s must clear T702", attr)
			}
		}

		// Qualified lookalike #[other::quickcheck] WITHOUT #[test] must NOT manufacture a test.
		if tests := lowerAll("pub fn total(x: i32) -> i32 { x + 1 }\n#[other::quickcheck]\nfn prop_lookalike(x: i32) -> bool { total(x) > x }\n"); len(tests) != 0 {
			t.Fatalf("qualified lookalike #[other::quickcheck] alone must not discover a test, got %d", len(tests))
		}

		// Explicit #[test] control: #[other::quickcheck] WITH #[test] discovers the test but must NOT bind property_verdict.
		lookalikeQC := lowerOne("pub fn total(x: i32) -> i32 { x + 1 }\n#[test]\n#[other::quickcheck]\nfn prop_lookalike(x: i32) -> bool { total(x) > x }\n")
		if len(lookalikeQC.Checks) != 0 {
			t.Fatalf("qualified lookalike #[other::quickcheck] with #[test] must not bind property_verdict, got checks=%+v", lookalikeQC.Checks)
		}
	})

	t.Run("caught-detail inspection clears T626 via check.reachable", func(t *testing.T) {
		rep := lossScan(t, nil, map[string]string{
			"test_caught_detail.py": `import pytest

def test_caught_detail():
    with pytest.raises(Exception) as exc:
        prep()
        work(-1)
    assert "boom" in str(exc.value)
`,
		})
		if hasRule(rep, "T626") {
			t.Fatalf("reachable inspection of caught exception value must clear T626, got groups=%+v", rep.Groups)
		}
	})
}

func findRuleFinding(rep *engine.Report, ruleID string) *engine.Finding {
	for _, g := range rep.Groups {
		for i := range g.Findings {
			if g.Findings[i].Rule.ID == ruleID {
				return &g.Findings[i]
			}
		}
	}
	return nil
}

func hasRelatedSpan(f *engine.Finding, path string, line int) bool {
	if f == nil {
		return false
	}
	for _, sp := range f.Related {
		if sp.Path == path && sp.Line == line {
			return true
		}
	}
	return false
}
