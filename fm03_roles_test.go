package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Definitions that give the calls in expected-failure fixtures a known failure.
// They follow the test, so the lines of its calls do not move.
const (
	failingPy = `
def prep():
    if broken:
        raise ValueError("prep")
    return 1

def make_item():
    if broken:
        raise ValueError("item")
    return 1

def work(x):
    if x < 0:
        raise ValueError("work")
    return x
`
	failingTS = `
function prep() { if (broken) { throw new Error("prep"); } return 1; }
function makeItem() { if (broken) { throw new Error("item"); } return 1; }
function work(x) { if (x < 0) { throw new Error("work"); } return x; }
`
	failingRS = `
fn prep() -> i32 { if BROKEN { panic!("prep"); } 1 }
fn work(x: i32) -> i32 { if x < 0 { panic!("work"); } x }
`
)

func TestFM03FallibilityAndBoundRoleControls(t *testing.T) {
	t.Run("expected_failure fallibility: pure-but-partial vs known-total vs unresolved", func(t *testing.T) {
		const helpers = `
def add_one(x):
    return x + 1

def div_one(x):
    return 1 / x

def setup(x):
    if x < 0:
        raise ValueError("setup")
    return x
`
		cases := []struct {
			name      string
			body      string
			wantT627  bool
			wantT626  bool
			wantLabel string
			wantPath  string
			wantLine  int
			wantLine2 int
		}{
			{
				name: "helper that fails only implicitly is not proven to fail",
				body: `import pytest
from helpers import div_one

def test_case():
    with pytest.raises(Exception):
        y = div_one(0)
        work(y)
`,
				wantT627: false,
				wantT626: false,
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
				name: "helper with a failure exit plus subject fires T626/T627",
				body: `import pytest
from helpers import setup
def test_case():
    with pytest.raises(Exception):
        y = setup(1)
        work(y)
`,
				wantT627:  true,
				wantT626:  true,
				wantLabel: "setup; work",
				wantPath:  "test_case.py",
				wantLine:  5,
				wantLine2: 6,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rep := lossScan(t, nil, map[string]string{
					"helpers.py":   helpers,
					"test_case.py": tc.body + failingPy,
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
					if found == nil || found.Witness == nil || found.Witness.Type != "source_span" || found.Witness.Value != tc.wantLabel {
						t.Fatalf("expected T626 competing-site witness value %q, got %+v", tc.wantLabel, found)
					}
					if !hasRelatedSpan(found, tc.wantPath, tc.wantLine) || !hasRelatedSpan(found, tc.wantPath, tc.wantLine2) {
						t.Fatalf("expected T626 Related to contain both competing sites %s:%d and %s:%d, got %+v", tc.wantPath, tc.wantLine, tc.wantPath, tc.wantLine2, found.Related)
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
` + failingPy,
		})
		if hasRule(beforeRep, "T626") || hasRule(beforeRep, "T627") {
			t.Fatalf("prep() before expected_failure region must not be treated as competing; got groups=%+v", beforeRep.Groups)
		}

		// 2. Both prep() and work(y) INSIDE with pytest.raises(Exception) -> fires T626 with earlier competing site line 5 & label "prep".
		insideRep := lossScan(t, nil, map[string]string{
			"test_inside.py": `import pytest

def test_inside():
    with pytest.raises(Exception):
        y = prep()
        work(y)
` + failingPy,
		})
		fInside := findRuleFinding(insideRep, "T626")
		if fInside == nil || fInside.Witness == nil || fInside.Witness.Value != "prep; work" || !hasRelatedSpan(fInside, "test_inside.py", 5) || !hasRelatedSpan(fInside, "test_inside.py", 6) {
			t.Fatalf("expected T626 inside region with witness 'prep; work' and related test_inside.py:5,6, got %+v", fInside)
		}

		// 3. Unrelated earlier expected_failure region -> must CLEAR T626 on second single-call region.
		unrelatedRep := lossScan(t, nil, map[string]string{
			"test_unrelated.py": `import pytest

def test_unrelated():
    with pytest.raises(ValueError):
        prep()
    with pytest.raises(Exception):
        work(-1)
` + failingPy,
		})
		if hasRule(unrelatedRep, "T626") {
			t.Fatalf("unrelated earlier expected_failure region must not cause T626 on single-call region; got groups=%+v", unrelatedRep.Groups)
		}

		// 4. Nested call inside expected_failure region -> fires T626 with earlier nested call "make_item" at line 5.
		nestedRep := lossScan(t, nil, map[string]string{
			"test_nested.py": `import pytest

def test_nested():
    with pytest.raises(Exception):
        work(make_item())
` + failingPy,
		})
		fNested := findRuleFinding(nestedRep, "T626")
		if fNested == nil || fNested.Witness == nil || fNested.Witness.Value != "make_item; work" || !hasRelatedSpan(fNested, "test_nested.py", 5) {
			t.Fatalf("expected T626 nested call with witness 'make_item; work' and related test_nested.py:5, got %+v", fNested)
		}
	})

	t.Run("bound framework role vs no-binding control", func(t *testing.T) {
		bound := lossScan(t, nil, map[string]string{
			"test_bound.py": `import pytest

def test_bound():
    with pytest.raises(Exception):
        prep()
        work(-1)
` + failingPy,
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
` + failingPy,
		})
		if hasRule(unbound, "T626") || hasRule(unbound, "T627") {
			t.Fatalf("unbound local raises(Exception) without framework import must not bind expected_failure role; got groups=%+v", unbound.Groups)
		}
	})

	t.Run("non-throws check inside expected_failure block does not fire T627", func(t *testing.T) {
		rep := lossScan(t, nil, map[string]string{
			"test_inner_assert.py": `import pytest

def test_inner_check():
    with pytest.raises(Exception):
        x = prep()
        assert x == 1
        work(x)
` + failingPy,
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

test("nested call in toThrow closure", () => {
  expect(() => work(makeItem())).toThrow();
});
` + failingTS,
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
    work(1);
}
` + failingRS,
		})
		if !hasRule(broad, "T626") {
			t.Fatalf("unqualified #[should_panic] with two fallible calls must fire T626")
		}

		expected := lossScan(t, nil, map[string]string{
			"lib.rs": `#[test]
#[should_panic(expected = "boom")]
fn test_expected() {
    prep();
    work(1);
}
` + failingRS,
		})
		if hasRule(expected, "T626") {
			t.Fatalf("#[should_panic(expected = ...)] must clear T626")
		}

		lookalikePanic := lossScan(t, nil, map[string]string{
			"lib.rs": `#[test]
#[my_crate::should_panic]
fn test_lookalike_panic() {
    prep();
    work(1);
}
` + failingRS,
		})
		if hasRule(lookalikePanic, "T626") {
			t.Fatalf("qualified lookalike #[my_crate::should_panic] must not bind as built-in should_panic")
		}

		// Real unqualified #[ignore] sets Skipped=true; qualified lookalike #[other::ignore] must NOT skip.
		lowerAll := func(src string) []*graph.Test {
			t.Helper()
			idx := index.New(nil, nil)
			if err := idx.Add("lib.rs", []byte(src)); err != nil {
				t.Fatal(err)
			}
			return idx.Open().Tests("lib.rs")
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
` + failingPy,
		})
		if hasRule(rep, "T626") {
			t.Fatalf("reachable inspection of caught exception value must clear T626, got groups=%+v", rep.Groups)
		}
	})

	t.Run("proof-driven competing evidence: renamed/inlined predicates and multi-exit alongside another op", func(t *testing.T) {
		files := map[string]string{
			"test_inside.py": `import pytest

def test_inside():
    with pytest.raises(Exception):
        y = prep()
        work(y)
` + failingPy,
		}
		bundled := findRuleFinding(lossScan(t, nil, files), "T626")
		if bundled == nil || bundled.Witness == nil || bundled.Witness.Value != "prep; work" {
			t.Fatalf("expected bundled T626 witness 'prep; work', got %+v", bundled)
		}

		renamedYAML := `schema: thinmint.rules/v1
predicates:
- name: custom.rival_exit
  params: [{t: Test}, {c: Check}]
  where:
    all:
    - fact: [check_operator, c, throws]
    - exists:
        from: t.regions
        as: r
        where:
          all:
          - fact: [region_kind, r, expected_failure]
          - fact: [contains, r.checks, c]
          - exists:
              from: r.operations
              as: op1
              where:
                all:
                - fact: [fallible, op1]
                - exists:
                    from: r.operations
                    as: op2
                    where:
                      all:
                      - fact: [fallible, op2]
                      - not:
                          fact: [same, op1, op2]
rules:
- id: T626
  title: Renamed competing failure predicate
  scope: test
  severity: medium
  claim: admits
  select:
    from: test.checks
    as: item
    where:
      all:
      - fact: [root_failure, item]
      - call: [custom.rival_exit, test, item]
  witness: paired_slice
  risk: Renamed predicate risk.
  advice: Renamed predicate advice.
`
		inlinedYAML := `schema: thinmint.rules/v1
rules:
- id: T626
  title: Inlined competing failure predicate
  scope: test
  severity: medium
  claim: admits
  select:
    from: test.checks
    as: item
    where:
      all:
      - fact: [root_failure, item]
      - fact: [check_operator, item, throws]
      - exists:
          from: test.regions
          as: r
          where:
            all:
            - fact: [region_kind, r, expected_failure]
            - fact: [contains, r.checks, item]
            - exists:
                from: r.operations
                as: op1
                where:
                  all:
                  - fact: [fallible, op1]
                  - exists:
                      from: r.operations
                      as: op2
                      where:
                        all:
                        - fact: [fallible, op2]
                        - not:
                            fact: [same, op1, op2]
  witness: paired_slice
  risk: Inlined predicate risk.
  advice: Inlined predicate advice.
`
		for _, variant := range []struct {
			name string
			yaml string
		}{
			{"renamed", renamedYAML},
			{"inlined", inlinedYAML},
		} {
			ruleFile := filepath.Join(t.TempDir(), variant.name+".yaml")
			if err := os.WriteFile(ruleFile, []byte(variant.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			_, probeRep := scanWithProbe(t, ruleFile, files)
			got := findRuleFinding(probeRep, "T626")
			if got == nil || got.Witness == nil {
				t.Fatalf("%s: expected T626 finding with witness, got %+v", variant.name, got)
			}
			if got.ID != bundled.ID {
				t.Fatalf("%s: Finding.ID = %s, want %s", variant.name, got.ID, bundled.ID)
			}
			if got.Witness.Type != bundled.Witness.Type || got.Witness.Value != bundled.Witness.Value {
				t.Fatalf("%s: Witness = %+v, want %+v", variant.name, got.Witness, bundled.Witness)
			}
			if !hasRelatedSpan(got, "test_inside.py", 5) || !hasRelatedSpan(got, "test_inside.py", 6) {
				t.Fatalf("%s: expected Related to contain both test_inside.py:5 and test_inside.py:6, got %+v", variant.name, got.Related)
			}
		}

		// Multi-exit control: first operation already has multiple failure exits alongside another operation.
		// Evidence must follow the actual winning proof (multi_failure_exit on multi_fail -> second raise at line 4).
		multiRep := lossScan(t, nil, map[string]string{
			"helpers.py": `def multi_fail(x):
    if x < 0:
        raise ValueError("neg")
    raise RuntimeError("other")
`,
			"test_multi.py": `import pytest
from helpers import multi_fail

def test_multi_alongside_other():
    with pytest.raises(Exception):
        multi_fail(1)
        work()
` + failingPy,
		})
		fMulti := findRuleFinding(multiRep, "T626")
		if fMulti == nil || fMulti.Witness == nil || fMulti.Witness.Value != "multi_fail second failure exit" {
			t.Fatalf("expected multi-exit winning proof witness 'multi_fail second failure exit', got %+v", fMulti)
		}
		if !hasRelatedSpan(fMulti, "helpers.py", 4) {
			t.Fatalf("expected multi-exit Related to contain helpers.py:4, got %+v", fMulti.Related)
		}

		// Proof-scope control 1: predicate proves an extra outside fallible call BEFORE the
		// expected-failure region; witness must still select the inside op, not outer_prep.
		outsideProofYAML := `schema: thinmint.rules/v1
rules:
- id: T626
  title: Proof with extra outside fallible call
  scope: test
  severity: medium
  claim: admits
  select:
    from: test.checks
    as: item
    where:
      all:
      - exists:
          from: test.operations
          as: pre
          where:
            fact: [fallible, pre]
      - fact: [root_failure, item]
      - fact: [check_operator, item, throws]
      - exists:
          from: test.regions
          as: r
          where:
            all:
            - fact: [region_kind, r, expected_failure]
            - fact: [contains, r.checks, item]
            - exists:
                from: r.operations
                as: op1
                where:
                  all:
                  - fact: [fallible, op1]
                  - exists:
                      from: r.operations
                      as: op2
                      where:
                        all:
                        - fact: [fallible, op2]
                        - not:
                            fact: [same, op1, op2]
  witness: paired_slice
  risk: Outside op proof-scope risk.
  advice: Outside op proof-scope advice.
`
		outsideRuleFile := filepath.Join(t.TempDir(), "outside_proof.yaml")
		if err := os.WriteFile(outsideRuleFile, []byte(outsideProofYAML), 0o600); err != nil {
			t.Fatal(err)
		}
		_, outsideRep := scanWithProbe(t, outsideRuleFile, map[string]string{
			"test_outside_proof.py": `import pytest

def test_outside_in_proof():
    outer_prep()
    with pytest.raises(Exception):
        inner_a()
        inner_b()
`,
		})
		fOut := findRuleFinding(outsideRep, "T626")
		if fOut == nil || fOut.Witness == nil || fOut.Witness.Value != "inner_a; inner_b" {
			t.Fatalf("proof with extra outside fallible op must select inside 'inner_a; inner_b', got %+v", fOut)
		}
		if !hasRelatedSpan(fOut, "test_outside_proof.py", 6) || !hasRelatedSpan(fOut, "test_outside_proof.py", 7) {
			t.Fatalf("expected Related to contain both test_outside_proof.py:6 and :7, got %+v", fOut.Related)
		}

		// Proof-scope control 2: predicate proves a different expected_failure region earlier in
		// the proof; witness must come only from the matched check's own region.
		otherRegionProofYAML := `schema: thinmint.rules/v1
rules:
- id: T626
  title: Proof with unrelated expected_failure region
  scope: test
  severity: medium
  claim: admits
  select:
    from: test.checks
    as: item
    where:
      all:
      - exists:
          from: test.regions
          as: other_r
          where:
            all:
            - fact: [region_kind, other_r, expected_failure]
            - exists:
                from: other_r.operations
                as: other_op
                where:
                  fact: [fallible, other_op]
      - fact: [root_failure, item]
      - fact: [check_operator, item, throws]
      - exists:
          from: test.regions
          as: r
          where:
            all:
            - fact: [region_kind, r, expected_failure]
            - fact: [contains, r.checks, item]
            - exists:
                from: r.operations
                as: op1
                where:
                  all:
                  - fact: [fallible, op1]
                  - exists:
                      from: r.operations
                      as: op2
                      where:
                        all:
                        - fact: [fallible, op2]
                        - not:
                            fact: [same, op1, op2]
  witness: paired_slice
  risk: Other region proof-scope risk.
  advice: Other region proof-scope advice.
`
		otherRegionFile := filepath.Join(t.TempDir(), "other_region_proof.yaml")
		if err := os.WriteFile(otherRegionFile, []byte(otherRegionProofYAML), 0o600); err != nil {
			t.Fatal(err)
		}
		_, otherRegionRep := scanWithProbe(t, otherRegionFile, map[string]string{
			"test_two_regions_proof.py": `import pytest

def test_two_regions_in_proof():
    with pytest.raises(ValueError):
        first_a()
        first_b()
    with pytest.raises(Exception):
        second_a()
        second_b()
`,
		})
		fOther := findRuleFinding(otherRegionRep, "T626")
		if fOther == nil || fOther.Witness == nil || fOther.Witness.Value != "second_a; second_b" {
			t.Fatalf("proof with earlier unrelated expected_failure region must select matched region's 'second_a; second_b', got %+v", fOther)
		}
		if !hasRelatedSpan(fOther, "test_two_regions_proof.py", 8) || !hasRelatedSpan(fOther, "test_two_regions_proof.py", 9) {
			t.Fatalf("expected Related to contain both test_two_regions_proof.py:8 and :9, got %+v", fOther.Related)
		}
	})

	t.Run("root exception positive identity and three-valued unknown preservation", func(t *testing.T) {
		probeYAML := `schema: thinmint.rules/v1
rules:
- id: P_ROOT
  title: Positive root_failure probe
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: item
    where:
      fact: [root_failure, item]
  witness: paired_slice
  risk: Probe positive root_failure.
  advice: Probe only.
- id: P_NOT_ROOT
  title: Negated root_failure probe
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: item
    where:
      all:
      - fact: [check_operator, item, throws]
      - not:
          fact: [root_failure, item]
  witness: paired_slice
  risk: Probe negated root_failure.
  advice: Probe only.
`
		probeFile := filepath.Join(t.TempDir(), "root_probe.yaml")
		if err := os.WriteFile(probeFile, []byte(probeYAML), 0o600); err != nil {
			t.Fatal(err)
		}

		cases := []struct {
			name        string
			files       map[string]string
			wantT626    bool
			wantRoot    bool
			wantNotRoot bool
		}{
			{
				name: "real unshadowed pytest.raises(Exception) is broad root",
				files: map[string]string{"test_real.py": `import pytest
def test_real():
    with pytest.raises(Exception):
        prep()
        work(1)
` + failingPy},
				wantT626:    true,
				wantRoot:    true,
				wantNotRoot: false,
			},
			{
				name: "shadowing custom class Exception is narrow (not broad root)",
				files: map[string]string{"test_shadow.py": `import pytest
class Exception(ValueError):
    pass
def test_shadow():
    with pytest.raises(Exception):
        prep()
        work(1)
` + failingPy},
				wantT626:    false,
				wantRoot:    false,
				wantNotRoot: true,
			},
			{
				name: "qualified pkg.Exception is unknown (not broad root and not negated to narrow)",
				files: map[string]string{"test_pkg.py": `import pytest
import pkg
def test_pkg():
    with pytest.raises(pkg.Exception):
        prep()
        work(1)
` + failingPy},
				wantT626:    false,
				wantRoot:    false,
				wantNotRoot: false,
			},
			{
				name: "imported alias of real builtin (from builtins import Exception as E) is broad root",
				files: map[string]string{"test_alias.py": `import pytest
from builtins import Exception as E
def test_alias():
    with pytest.raises(E):
        prep()
        work(1)
` + failingPy},
				wantT626:    true,
				wantRoot:    true,
				wantNotRoot: false,
			},
			{
				name: "unresolved binding preserves unknown under both positive and negated root_failure",
				files: map[string]string{"test_unres.py": `import pytest
def test_unres():
    with pytest.raises(CustomError):
        prep()
        work(1)
` + failingPy},
				wantT626:    false,
				wantRoot:    false,
				wantNotRoot: false,
			},
			{
				name: "tuple (Exception, ValueError) is broad root",
				files: map[string]string{"test_tup_broad.py": `import pytest
def test_tup_broad():
    with pytest.raises((Exception, ValueError)):
        prep()
        work(1)
` + failingPy},
				wantT626:    true,
				wantRoot:    true,
				wantNotRoot: false,
			},
			{
				name: "tuple (pkg.Exception, ValueError) preserves unknown under negation",
				files: map[string]string{"test_tup_pkg.py": `import pytest
import pkg
def test_tup_pkg():
    with pytest.raises((pkg.Exception, ValueError)):
        prep()
        work(1)
` + failingPy},
				wantT626:    false,
				wantRoot:    false,
				wantNotRoot: false,
			},
			{
				name: "js real global Error is broad root",
				files: map[string]string{"real.test.ts": `import { expect, test } from "vitest";
test("real error", () => {
  expect(() => { prep(); work(1); }).toThrow(Error);
});
` + failingTS},
				wantT626:    true,
				wantRoot:    true,
				wantNotRoot: false,
			},
			{
				name: "js shadowing local class Error is narrow (not broad root)",
				files: map[string]string{"shadow.test.ts": `import { expect, test } from "vitest";
class Error {}
test("shadow error", () => {
  expect(() => { prep(); work(1); }).toThrow(Error);
});
` + failingTS},
				wantT626:    false,
				wantRoot:    false,
				wantNotRoot: true,
			},
			{
				name: "js qualified pkg.Error preserves unknown under negation",
				files: map[string]string{"pkg.test.ts": `import { expect, test } from "vitest";
import * as pkg from "./pkg";
test("pkg error", () => {
  expect(() => { prep(); work(1); }).toThrow(pkg.Error);
});
` + failingTS},
				wantT626:    false,
				wantRoot:    false,
				wantNotRoot: false,
			},
			{
				name: "predicate-only manager pytest.raises(check=...) preserves unknown",
				files: map[string]string{"test_check_only.py": `import pytest
def test_check_only():
    with pytest.raises(check=lambda e: True):
        prep()
        work(1)
` + failingPy},
				wantT626:    false,
				wantRoot:    false,
				wantNotRoot: false,
			},
			{
				name: "root with filtering predicate pytest.raises(Exception, check=...) does not fire T626",
				files: map[string]string{"test_root_check.py": `import pytest
def test_root_check():
    with pytest.raises(Exception, check=lambda e: "boom" in str(e)):
        prep()
        work(1)
` + failingPy},
				wantT626:    false,
				wantRoot:    false,
				wantNotRoot: false,
			},
			{
				name: "keyword-bound narrow type pytest.raises(expected_exception=ValueError) is narrow",
				files: map[string]string{"test_kw_narrow.py": `import pytest
def test_kw_narrow():
    with pytest.raises(expected_exception=ValueError):
        prep()
        work(1)
` + failingPy},
				wantT626:    false,
				wantRoot:    false,
				wantNotRoot: true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				bundled, probe := scanWithProbe(t, probeFile, tc.files)
				if got := hasRule(bundled, "T626"); got != tc.wantT626 {
					t.Errorf("T626 = %v, want %v", got, tc.wantT626)
				}
				if got := hasRule(probe, "P_ROOT"); got != tc.wantRoot {
					t.Errorf("P_ROOT (root_failure) = %v, want %v", got, tc.wantRoot)
				}
				if got := hasRule(probe, "P_NOT_ROOT"); got != tc.wantNotRoot {
					t.Errorf("P_NOT_ROOT (not root_failure) = %v, want %v", got, tc.wantNotRoot)
				}
			})
		}
	})

	t.Run("post-call check inside expected_failure block requires positive narrow builtin evidence", func(t *testing.T) {
		idleCases := []struct {
			name     string
			src      string
			wantT409 bool
		}{
			{
				name: "alias of builtins.Exception does not mark following assertion idle",
				src: `import pytest
from builtins import Exception as E

def test_alias_root():
    with pytest.raises(E):
        res = work()
        assert res == 1
`,
				wantT409: false,
			},
			{
				name: "unresolved exception type does not mark following assertion idle",
				src: `import pytest

def test_unresolved_exc():
    with pytest.raises(CustomError):
        res = work()
        assert res == 1
`,
				wantT409: false,
			},
			{
				name: "known narrow builtin ValueError marks following assertion idle (T409)",
				src: `import pytest

def test_known_narrow():
    with pytest.raises(ValueError):
        res = work()
        assert res == 1
`,
				wantT409: true,
			},
		}
		for _, tc := range idleCases {
			t.Run(tc.name, func(t *testing.T) {
				rep := lossScan(t, nil, map[string]string{"test_idle_raises.py": tc.src})
				if got := hasRule(rep, "T409"); got != tc.wantT409 {
					t.Errorf("T409 = %v, want %v (groups=%+v)", got, tc.wantT409, rep.Groups)
				}
			})
		}
	})
}

func TestT626AboutCheckIndependentVsUnresolvedOperand(t *testing.T) {
	// 1. Resolved competing operations that can genuinely throw, alongside an
	// unrelated unknown on a separate binding -> T626 fires.
	resolved := lossScan(t, nil, map[string]string{
		"competing.test.ts": `import { expect, test } from "vitest";

function stepA(x: number) {
  if (x < 0) throw new Error("a");
  return x;
}
function stepB(x: number) {
  if (x < 0) throw new Error("b");
  return x;
}

test("resolved competitors survive unrelated unknown", () => {
  const unrelated = opaqueHelper();
  expect(() => stepB(stepA(-1))).toThrow(Error);
});
`,
	})
	if !hasRule(resolved, "T626") {
		t.Fatalf("expected T626 on resolved competing operations despite unrelated unknown, got groups=%+v", resolved.Groups)
	}

	// 2. Paired control: the same calls with the modeled unknown reaching an
	// operand of the check itself -> T626 abstains as Unknown caused by unknown_reaches.
	const unresolvedSrc = `import { expect, test } from "vitest";

function stepA(x: number) {
  if (x < 0) throw new Error("a");
  return x;
}
function stepB(x: number) {
  if (x < 0) throw new Error("b");
  return x;
}

test("unknown reaching check operand abstains", () => {
  opaqueMutate(Error);
  expect(() => stepB(stepA(-1))).toThrow(Error);
});
`
	unresolved := lossScan(t, nil, map[string]string{
		"competing.test.ts": unresolvedSrc,
	})
	if hasRule(unresolved, "T626") {
		t.Fatalf("expected T626 to abstain when unknown reaches check operand under about:check, got groups=%+v", unresolved.Groups)
	}
	repo := initIdentityRepo(t, map[string]string{
		"competing.test.ts": unresolvedSrc,
	})
	orig, _ := os.Getwd()
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	why, err := engine.ExplainRule(plan, engine.Options{}, "T626", "competing.test.ts::unknown reaching check operand abstains")
	if err != nil {
		t.Fatalf("ExplainRule(T626): %v", err)
	}
	if len(why.Bindings) != 1 || why.Bindings[0].Truth != query.Unknown || why.Bindings[0].Decisive == nil || why.Bindings[0].Decisive.Op != "unknown_reaches" {
		t.Fatalf("expected single Unknown binding caused by unknown_reaches, got %+v", why.Bindings)
	}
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

func TestT307DeferredCaptureAndUnrelatedClosureScan(t *testing.T) {
	cases := []struct {
		name         string
		src          string
		wantMatch    bool
		wantTruth    query.Truth
		wantDecisive string
	}{
		{
			name: "unrelated lambda preserves T307 finding",
			src: `def test_case():
    unused = lambda: 1
    assert parse(2) == 4
    out = emit("alpha")
    assert "alpha" in out
`,
			wantMatch: true,
			wantTruth: query.True,
		},
		{
			name: "deferred lambda capture defined before subject withholds T307",
			src: `def test_case():
    fn = lambda: out
    assert parse(2) == 4
    out = emit("alpha")
    assert "alpha" in out
    assert fn() == "alpha!"
`,
			wantMatch:    false,
			wantTruth:    query.False,
			wantDecisive: "consistent",
		},
		{
			name: "deferred nested def defined before subject withholds T307",
			src: `def test_case():
    def read_out():
        return out
    assert parse(2) == 4
    out = emit("alpha")
    assert "alpha" in out
    assert read_out() == "alpha!"
`,
			wantMatch:    false,
			wantTruth:    query.False,
			wantDecisive: "consistent",
		},
		{
			name: "deferred lambda that gives more than the subject withholds T307",
			src: `from away import change

def test_case():
    fn = lambda: change(out)
    assert parse(2) == 4
    out = emit("alpha")
    assert "alpha" in out
    assert fn() == "alpha!"
`,
			wantMatch:    false,
			wantTruth:    query.Unknown,
			wantDecisive: "consistent",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := lossScan(t, nil, map[string]string{"test_case.py": tc.src})
			if got := hasRule(rep, "T307"); got != tc.wantMatch {
				t.Fatalf("Scan T307 = %v, want %v (groups=%+v)", got, tc.wantMatch, rep.Groups)
			}
			exp, err := engine.ExplainRule(bundledPlanForTests(t), engine.Options{Severity: "low", Workers: 1}, "T307", "test_case.py::test_case")
			if err != nil {
				t.Fatalf("ExplainRule T307: %v", err)
			}
			found := false
			for _, b := range exp.Bindings {
				if b.Truth != tc.wantTruth {
					continue
				}
				// What settles a no is the last step of it, and an earlier one says why.
				steps := b.Steps
				if tc.wantTruth == query.Unknown {
					steps = nil
					if b.Decisive != nil {
						steps = append(steps, *b.Decisive)
					}
				}
				if tc.wantDecisive == "" || slices.ContainsFunc(steps, func(s query.Step) bool { return s.Op == tc.wantDecisive && s.Truth == tc.wantTruth }) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("ExplainRule T307 missing binding truth=%s decisive=%q; bindings=%+v", tc.wantTruth, tc.wantDecisive, exp.Bindings)
			}
		})
	}
}

func TestT621NonEmptyContainerCardinalityControls(t *testing.T) {
	scanCases := []struct {
		name     string
		src      string
		wantT621 bool
	}{
		{
			name: "assigned tuple with opaque lambda element is nonempty",
			src: `def test_case():
    int_funcs = (int, lambda x: x.__int__())
    for int_func in int_funcs:
        assert int_func(0) == 0
`,
			wantT621: false,
		},
		{
			name: "inline tuple with opaque lambda element is nonempty",
			src: `def test_case():
    for int_func in (int, lambda x: x.__int__()):
        assert int_func(0) == 0
`,
			wantT621: false,
		},
		{
			name: "assigned list with opaque lambda element is nonempty",
			src: `def test_case():
    int_funcs = [int, lambda x: x.__int__()]
    for int_func in int_funcs:
        assert int_func(0) == 0
`,
			wantT621: false,
		},
		{
			name: "inline list with opaque lambda element is nonempty",
			src: `def test_case():
    for int_func in [int, lambda x: x.__int__()]:
        assert int_func(0) == 0
`,
			wantT621: false,
		},
		{
			name: "assigned empty tuple fires T621",
			src: `def test_case():
    xs = ()
    for x in xs:
        assert x == 0
`,
			wantT621: true,
		},
		{
			name: "assigned empty list fires T621",
			src: `def test_case():
    xs = []
    for x in xs:
        assert x == 0
`,
			wantT621: true,
		},
		{
			name: "dynamic iterable fires T621",
			src: `def test_case():
    xs = load_funcs()
    for fn in xs:
        assert fn(0) == 0
`,
			wantT621: true,
		},
		{
			name: "one-element tuple destructuring binds empty list and fires T621",
			src: `def test_case():
    (xs,) = ([],)
    for x in xs:
        assert x == 0
`,
			wantT621: true,
		},
		{
			name: "scalar assignment of one-element tuple containing empty list is nonempty",
			src: `def test_case():
    xs = ([],)
    for x in xs:
        assert x == []
`,
			wantT621: false,
		},
		{
			name: "unparenthesized one-element tuple with trailing comma is nonempty",
			src: `def test_case():
    xs = [],
    for x in xs:
        assert x == []
`,
			wantT621: false,
		},
		{
			name: "ordinary multi-target destructuring binds empty element and fires T621",
			src: `def test_case():
    a, b = ([], [1])
    for x in a:
        assert x == 0
`,
			wantT621: true,
		},
		{
			name: "ordinary multi-target destructuring binds nonempty element and clears T621",
			src: `def test_case():
    a, b = ([], [1])
    for x in b:
        assert x == 1
`,
			wantT621: false,
		},
	}

	for _, tc := range scanCases {
		t.Run(tc.name, func(t *testing.T) {
			rep := lossScan(t, nil, map[string]string{"test_iter.py": tc.src})
			if got := hasRule(rep, "T621"); got != tc.wantT621 {
				t.Fatalf("Scan T621 = %v, want %v (groups=%+v)", got, tc.wantT621, rep.Groups)
			}
		})
	}

	// Verify starred expansions do NOT assume nonempty, while concrete elements do.
	cardCases := []struct {
		name         string
		src          string
		wantPossible bool
		wantKnown    bool
	}{
		{
			name:         "assigned starred tuple alone is unknown not nonempty",
			src:          "def test_case(items):\n    xs = (*items,)\n    for x in xs:\n        assert x == 0\n",
			wantPossible: false,
			wantKnown:    false,
		},
		{
			name:         "unparenthesized starred tuple alone is unknown not nonempty",
			src:          "def test_case(items):\n    xs = *items,\n    for x in xs:\n        assert x == 0\n",
			wantPossible: false,
			wantKnown:    false,
		},
		{
			name:         "assigned starred list alone is unknown not nonempty",
			src:          "def test_case(items):\n    xs = [*items]\n    for x in xs:\n        assert x == 0\n",
			wantPossible: false,
			wantKnown:    false,
		},
		{
			name:         "starred tuple with concrete element is nonempty",
			src:          "def test_case(items):\n    xs = (*items, int)\n    for x in xs:\n        assert x == 0\n",
			wantPossible: false,
			wantKnown:    true,
		},
		{
			name:         "assigned tuple with opaque lambda is nonempty",
			src:          "def test_case():\n    xs = (int, lambda x: x.__int__())\n    for x in xs:\n        assert x(0) == 0\n",
			wantPossible: false,
			wantKnown:    true,
		},
	}
	for _, tc := range cardCases {
		t.Run(tc.name, func(t *testing.T) {
			idx := index.New(nil, nil)
			if err := idx.Add("test_card.py", []byte(tc.src)); err != nil {
				t.Fatal(err)
			}
			tests := idx.Open().Tests("test_card.py")
			if len(tests) != 1 || len(tests[0].Loops) != 1 {
				t.Fatalf("expected 1 test with 1 loop, got %d tests", len(tests))
			}
			possible, known := graph.EmptyIteration(tests[0].Loops[0].Guard)
			if possible != tc.wantPossible || known != tc.wantKnown {
				t.Fatalf("EmptyIteration = (possible=%v, known=%v), want (possible=%v, known=%v)", possible, known, tc.wantPossible, tc.wantKnown)
			}
		})
	}
}

func TestTypedFailureCompatibilityControls(t *testing.T) {
	const helpers = `
def parse_cfg(x):
    if not x:
        raise ValueError("bad config")
    return x

def work(cfg):
    if cfg == "x":
        raise ValueError("bad work")

def always_fail(x):
    raise ValueError("always fails")

def dead_after_return(x):
    return x
    raise ValueError("dead")

def dead_under_false(x):
    if False:
        raise ValueError("dead")
    return x

async def async_always_fail(x):
    raise ValueError("rejected coroutine")

def gen_always_fail(x):
    yield x
    raise ValueError("generator stop")

def nested_once(a, b):
    if a:
        if b:
            raise ValueError("single nested exit")
    return a

def nested_twice(a, b):
    if a:
        raise ValueError("first exit")
    if b:
        raise ValueError("second exit")
    return a

def caught_locally(x):
    try:
        raise ValueError("caught")
    except ValueError:
        return x

def lookup_key(x):
    if not x:
        raise KeyError("missing")
    return x

def raise_user_warning(x):
    if not x:
        raise UserWarning("not a warning emission")
    return x

class CustomErr(Exception):
    pass

def raise_custom(x):
    if not x:
        raise CustomErr("local")
    return x
`
	const shadowedHelpers = `
class ValueError(Exception):
    pass

def raise_shadowed(x):
    if not x:
        raise ValueError("shadowed")
    return x
`
	cases := []struct {
		name      string
		src       string
		wantT627  bool
		wantT626  bool
		wantTruth query.Truth
		wantLabel string
	}{
		{
			name: "two reachable conditional ValueError exits fire T627 with both sites",
			src: `import pytest
from helpers import parse_cfg, work

def test_case(raw):
    with pytest.raises(ValueError):
        cfg = parse_cfg(raw)
        work(cfg)
`,
			wantT627:  true,
			wantT626:  false,
			wantTruth: query.True,
			wantLabel: "parse_cfg; work",
		},
		{
			name: "dead raise after return is not a reachable failure exit",
			src: `import pytest
from helpers import dead_after_return, work

def test_case(raw):
    with pytest.raises(ValueError):
        cfg = dead_after_return(raw)
        work(cfg)
`,
			wantT627:  false,
			wantT626:  false,
			wantTruth: query.Unknown,
		},
		{
			name: "dead raise under if False is not a reachable failure exit",
			src: `import pytest
from helpers import dead_under_false, work

def test_case(raw):
    with pytest.raises(ValueError):
        cfg = dead_under_false(raw)
        work(cfg)
`,
			wantT627:  false,
			wantT626:  false,
			wantTruth: query.Unknown,
		},
		{
			name: "unconditional first throw makes second call unreachable and withholds T627",
			src: `import pytest
from helpers import always_fail, work

def test_case():
    with pytest.raises(ValueError):
        cfg = always_fail("x")
        work(cfg)
`,
			wantT627:  false,
			wantT626:  false,
			wantTruth: query.False,
		},
		{
			name: "unconditional first throw also withholds broad T626 and T627",
			src: `import pytest
from helpers import always_fail, work

def test_case():
    with pytest.raises(Exception):
        cfg = always_fail("x")
        work(cfg)
`,
			wantT627:  false,
			wantT626:  false,
			wantTruth: query.False,
		},
		{
			name: "locally caught raise ValueError is not an escaping exit and abstains",
			src: `import pytest
from helpers import caught_locally, work

def test_case():
    with pytest.raises(ValueError):
        cfg = caught_locally("x")
        work(cfg)
`,
			wantT627:  false,
			wantT626:  false,
			wantTruth: query.Unknown,
		},
		{
			name: "shadowed ValueError class in callee does not match builtin ValueError",
			src: `import pytest
from shadowed import raise_shadowed
from helpers import work

def test_case():
    with pytest.raises(ValueError):
        cfg = raise_shadowed("x")
        work(cfg)
`,
			wantT627:  false,
			wantT626:  false,
			wantTruth: query.Unknown,
		},
		{
			name: "unrelated same-named local classes do not match by raw spelling",
			src: `import pytest
from helpers import raise_custom

class CustomErr(Exception):
    pass

def test_case():
    with pytest.raises(CustomErr):
        cfg = raise_custom("x")
        raise_custom(cfg)
`,
			wantT627:  false,
			wantT626:  false,
			wantTruth: query.Unknown,
		},
		{
			name: "different builtin KeyError exit abstains conservatively under typed ValueError",
			src: `import pytest
from helpers import lookup_key, work

def test_case():
    with pytest.raises(ValueError):
        cfg = lookup_key("x")
        work(cfg)
`,
			wantT627:  false,
			wantT626:  false,
			wantTruth: query.Unknown,
		},
		{
			name: "opaque parse_cfg and work abstain under typed ValueError",
			src: `import pytest

def test_case():
    with pytest.raises(ValueError):
        cfg = parse_cfg("x")
        work(cfg)
`,
			wantT627:  false,
			wantT626:  false,
			wantTruth: query.Unknown,
		},
		{
			name: "opaque warning setup plus subject abstains under typed ValueError",
			src: `import warnings
import pytest

def test_case():
    with pytest.raises(ValueError):
        with warnings.catch_warnings():
            warnings.simplefilter("error")
            astype(1)
`,
			wantT627:  false,
			wantT626:  false,
			wantTruth: query.Unknown,
		},
		{
			name: "pytest.warns abstains even when callees raise UserWarning exception",
			src: `import pytest
from helpers import raise_user_warning

def test_case():
    with pytest.warns(UserWarning):
        a = raise_user_warning("a")
        raise_user_warning(a)
`,
			wantT627:  false,
			wantT626:  false,
			wantTruth: query.Unknown,
		},
		{
			name: "broad Exception contract fires T626 and T627 for two failing calls",
			src: `import pytest
from helpers import parse_cfg, work

def test_case():
    with pytest.raises(Exception):
        cfg = parse_cfg("x")
        work(cfg)
`,
			wantT627:  true,
			wantT626:  true,
			wantTruth: query.True,
			wantLabel: "parse_cfg; work",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := lossScan(t, nil, map[string]string{
				"helpers.py":   helpers,
				"shadowed.py":  shadowedHelpers,
				"test_case.py": tc.src,
			})
			if got := hasRule(rep, "T627"); got != tc.wantT627 {
				t.Fatalf("Scan T627 = %v, want %v (groups=%+v)", got, tc.wantT627, rep.Groups)
			}
			if got := hasRule(rep, "T626"); got != tc.wantT626 {
				t.Fatalf("Scan T626 = %v, want %v (groups=%+v)", got, tc.wantT626, rep.Groups)
			}
			if tc.wantLabel != "" {
				found := findRuleFinding(rep, "T627")
				if found == nil || found.Witness == nil || found.Witness.Value != tc.wantLabel {
					t.Fatalf("T627 witness = %+v, want %q", found, tc.wantLabel)
				}
			}
			exp, err := engine.ExplainRule(bundledPlanForTests(t), engine.Options{Severity: "low", Workers: 1}, "T627", "test_case.py::test_case")
			if err != nil {
				t.Fatalf("ExplainRule T627: %v", err)
			}
			matchedTruth := false
			for _, b := range exp.Bindings {
				if b.Truth == tc.wantTruth {
					matchedTruth = true
					break
				}
			}
			if !matchedTruth {
				t.Fatalf("ExplainRule T627 missing binding with truth=%s; bindings=%+v", tc.wantTruth, exp.Bindings)
			}
		})
	}

	t.Run("nested conditional records exactly one failure exit per throw and two for distinct throws", func(t *testing.T) {
		idx := index.New(nil, nil)
		if err := idx.Add("helpers.py", []byte(helpers)); err != nil {
			t.Fatalf("Add helpers.py: %v", err)
		}
		if err := idx.Add("test_nested.py", []byte(`import pytest
from helpers import nested_once, nested_twice

def test_one(a, b):
    with pytest.raises(ValueError):
        nested_once(a, b)

def test_two(a, b):
    with pytest.raises(ValueError):
        nested_twice(a, b)
`)); err != nil {
			t.Fatalf("Add test_nested.py: %v", err)
		}
		tests := idx.Open().Tests("test_nested.py")
		findOp := func(testName, opName string) *graph.Operation {
			for _, test := range tests {
				if test.Name != testName {
					continue
				}
				for _, op := range test.Operations {
					if op.Name == opName {
						return op
					}
				}
			}
			return nil
		}
		opOne := findOp("test_one", "nested_once")
		if opOne == nil || len(opOne.FailureExits) != 1 {
			t.Fatalf("nested_once must record exactly 1 failure exit, got %+v", opOne)
		}
		opTwo := findOp("test_two", "nested_twice")
		if opTwo == nil || len(opTwo.FailureExits) != 2 {
			t.Fatalf("nested_twice must record exactly 2 failure exits, got %+v", opTwo)
		}
		if opTwo.FailureExits[0] == opTwo.FailureExits[1] {
			t.Fatalf("nested_twice failure exits must be distinct spans, got %+v", opTwo.FailureExits)
		}
	})

	t.Run("literal parse_cfg(\"x\") reports modeled pair of operation spans under T627", func(t *testing.T) {
		rep := lossScan(t, nil, map[string]string{
			"helpers.py": helpers,
			"test_lit.py": `import pytest
from helpers import parse_cfg, work

def test_case():
    with pytest.raises(ValueError):
        cfg = parse_cfg("x")
        work(cfg)
`,
		})
		f := findRuleFinding(rep, "T627")
		if f == nil || f.Witness == nil || f.Witness.Value != "parse_cfg; work" {
			t.Fatalf("expected T627 modeled-site pair 'parse_cfg; work', got %+v", f)
		}
		if !hasRelatedSpan(f, "test_lit.py", 6) || !hasRelatedSpan(f, "test_lit.py", 7) {
			t.Fatalf("expected Related spans for both test_lit.py:6 and :7, got %+v", f.Related)
		}
	})

	t.Run("async and generator callees do not truncate subsequent reachable checks", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			call string
		}{
			{name: "async_always_fail", call: "async_always_fail(raw)"},
			{name: "gen_always_fail", call: "gen_always_fail(raw)"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rep := lossScan(t, nil, map[string]string{
					"helpers.py": helpers,
					"test_case.py": fmt.Sprintf(`from helpers import %s

def test_case(raw):
    obj = %s
    assert True
`, tc.name, tc.call),
				})
				if !hasRule(rep, "T405") {
					t.Fatalf("subsequent reachable check after %s must not be truncated; groups=%+v", tc.name, rep.Groups)
				}
			})
		}
	})
}

func TestT609BudgetAndUncertaintyControls(t *testing.T) {
	const shop = `
def price(x):
    return x * 2

def tax(x):
    return x + 1
`
	t.Run("T609 positive patched subject fires", func(t *testing.T) {
		rep := lossScan(t, nil, map[string]string{
			"shop.py": shop,
			"test_shop.py": `from unittest.mock import patch
import shop

def test_subject_patched():
    with patch("shop.price", return_value=10):
        assert shop.price(5) == 10
`,
		})
		if !hasRule(rep, "T609") {
			t.Fatalf("expected T609 on patched subject, got groups=%+v", rep.Groups)
		}
		if rep.Run.Truncated != 0 {
			t.Fatalf("unexpected truncation: %d (%v)", rep.Run.Truncated, rep.Run.Warnings)
		}
	})

	t.Run("T609 no-patch control clears without truncation", func(t *testing.T) {
		rep := lossScan(t, nil, map[string]string{
			"shop.py": shop,
			"test_shop.py": `import shop

def test_unpatched():
    assert shop.price(5) == 10
`,
		})
		if hasRule(rep, "T609") {
			t.Fatalf("unexpected T609 without patch, got groups=%+v", rep.Groups)
		}
		exp, err := engine.ExplainRule(bundledPlanForTests(t), engine.Options{Severity: "low", Workers: 1}, "T609", "test_shop.py::test_unpatched")
		if err != nil {
			t.Fatalf("ExplainRule T609: %v", err)
		}
		for _, b := range exp.Bindings {
			if b.Truth != query.False {
				t.Fatalf("no-patch binding truth = %s, want False", b.Truth)
			}
		}
	})

	t.Run("T609 unresolved target with patch preserves Unknown", func(t *testing.T) {
		rep := lossScan(t, nil, map[string]string{
			"shop.py": shop,
			"test_shop.py": `from unittest.mock import patch

def test_unresolved():
    with patch("shop.price", return_value=10):
        assert mystery(5) == 10
`,
		})
		if hasRule(rep, "T609") {
			t.Fatalf("unresolved target must not fire T609, got groups=%+v", rep.Groups)
		}
		exp, err := engine.ExplainRule(bundledPlanForTests(t), engine.Options{Severity: "low", Workers: 1}, "T609", "test_shop.py::test_unresolved")
		if err != nil {
			t.Fatalf("ExplainRule T609: %v", err)
		}
		sawUnknown := false
		for _, b := range exp.Bindings {
			if b.Truth == query.Unknown {
				sawUnknown = true
			}
		}
		if !sawUnknown {
			t.Fatalf("expected Unknown binding for unresolved target under patch; bindings=%+v", exp.Bindings)
		}
	})

	t.Run("T609 stays within tuple budget on many unresolved operations", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString("import shop\ndef test_many():\n    unused = shop.tax(1)\n")
		for i := range 120 {
			fmt.Fprintf(&sb, "    v%d = ext_call(%d)\n", i, i)
		}
		for i := range 60 {
			fmt.Fprintf(&sb, "    assert v%d == %d\n", i, i)
		}
		rep := lossScan(t, nil, map[string]string{
			"shop.py":      shop,
			"test_many.py": sb.String(),
		})
		if rep.Run.Truncated != 0 {
			t.Fatalf("expected 0 truncations on 120-op 60-check test, got %d (%v)", rep.Run.Truncated, rep.Run.Warnings)
		}
		if hasRule(rep, "T609") {
			t.Fatalf("unexpected T609 without patch on many-op test")
		}
	})
}
