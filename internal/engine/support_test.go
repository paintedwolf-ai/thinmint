package engine

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestDerivedSurfaceSupportAndExampleValidation(t *testing.T) {
	t.Run("derived_unsupported_clears_require_surfaces_and_reports_reason", func(t *testing.T) {
		src := query.Source{
			Name: "trunc.yaml",
			Data: []byte(`schema: thinmint.rules/v1
rules:
  - id: R901
    title: Truncating loop
    scope: test
    severity: medium
    claim: admits
    select:
      from: test.checks
      as: item
      where:
        exists:
          from: test.loops
          as: loop
          where:
            all:
              - fact: [truncating_loop, loop]
              - fact: [contains, loop.checks, item]
    witness: paired_slice
    risk: Stops at the shorter sequence.
    advice: Require equal lengths.
    examples:
      - name: py_match
        surface: py
        expect: match
        files:
          prod.py: |
            import sys
            def fetch():
                return sys.argv[1:]
          test_zip.py: |
            from prod import fetch
            def test_zip():
                for a, b in zip(fetch(), [1, 2]):
                    assert a == b
      - name: py_control
        surface: py
        expect: clear
        files:
          prod.py: |
            import sys
            def fetch():
                return sys.argv[1:]
          test_zip.py: |
            from prod import fetch
            def test_zip():
                for a, b in zip(fetch(), [1, 2], strict=True):
                    assert a == b
`),
		}
		plan, err := query.Compile([]query.Source{src}, Registry())
		if err != nil {
			t.Fatal(err)
		}
		rep, err := TestRuleExamples(plan, Options{RequireExamples: true, RequireSurfaces: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Failures) != 0 {
			t.Fatalf("expected derived go exclusion to clear RequireSurfaces, got failures: %+v", rep.Failures)
		}
		sup, err := MeasureSupport(plan, frameworks.Builtin())
		if err != nil {
			t.Fatal(err)
		}
		if len(sup.Rules) != 1 || !strings.Contains(sup.Rules[0].Reasons["go"], "truncating iterator") {
			t.Fatalf("expected MeasureSupport derived reason for go, got: %+v", sup.Rules)
		}
	})

	t.Run("incomplete_pair_on_supported_surface_fails", func(t *testing.T) {
		src := query.Source{
			Name: "incomplete.yaml",
			Data: []byte(`schema: thinmint.rules/v1
rules:
  - id: R902
    title: Incomplete pair
    scope: test
    severity: medium
    claim: admits
    select:
      from: test.checks
      as: item
      where:
        exists:
          from: test.loops
          as: loop
          where:
            all:
              - fact: [truncating_loop, loop]
              - fact: [contains, loop.checks, item]
    witness: paired_slice
    risk: Stops at the shorter sequence.
    advice: Require equal lengths.
    examples:
      - name: py_match_only
        surface: py
        expect: match
        files:
          prod.py: |
            import sys
            def fetch():
                return sys.argv[1:]
          test_zip.py: |
            from prod import fetch
            def test_zip():
                for a, b in zip(fetch(), [1, 2]):
                    assert a == b
`),
		}
		plan, err := query.Compile([]query.Source{src}, Registry())
		if err != nil {
			t.Fatal(err)
		}
		rep, err := TestRuleExamples(plan, Options{RequireExamples: true, RequireSurfaces: true})
		if err != nil {
			t.Fatal(err)
		}
		hasMissing := slices.ContainsFunc(rep.Failures, func(f ExampleFailure) bool {
			return f.Surface == "py" && f.Got == "missing_surface"
		})
		if !hasMissing {
			t.Fatalf("expected missing_surface on py for incomplete pair, got: %+v", rep.Failures)
		}
	})

	t.Run("failed_example_on_unsupported_surface_is_preserved", func(t *testing.T) {
		src := query.Source{
			Name: "failed_go.yaml",
			Data: []byte(`schema: thinmint.rules/v1
rules:
  - id: R903
    title: Failed example preserved
    scope: test
    severity: medium
    claim: admits
    select:
      from: test.checks
      as: item
      where:
        exists:
          from: test.loops
          as: loop
          where:
            all:
              - fact: [truncating_loop, loop]
              - fact: [contains, loop.checks, item]
    witness: paired_slice
    risk: Stops at the shorter sequence.
    advice: Require equal lengths.
    examples:
      - name: py_match
        surface: py
        expect: match
        files:
          prod.py: |
            import sys
            def fetch():
                return sys.argv[1:]
          test_zip.py: |
            from prod import fetch
            def test_zip():
                for a, b in zip(fetch(), [1, 2]):
                    assert a == b
      - name: py_control
        surface: py
        expect: clear
        files:
          prod.py: |
            import sys
            def fetch():
                return sys.argv[1:]
          test_zip.py: |
            from prod import fetch
            def test_zip():
                for a, b in zip(fetch(), [1, 2], strict=True):
                    assert a == b
      - name: go_bad_match
        surface: go
        expect: match
        files:
          zip_test.go: |
            package p
            import "testing"
            func TestZip(t *testing.T) {
                for _, x := range []int{1, 2} {
                    if x != 1 { t.Fatal() }
                }
            }
`),
		}
		plan, err := query.Compile([]query.Source{src}, Registry())
		if err != nil {
			t.Fatal(err)
		}
		rep, err := TestRuleExamples(plan, Options{RequireExamples: true, RequireSurfaces: true})
		if err != nil {
			t.Fatal(err)
		}
		hasGoFail := slices.ContainsFunc(rep.Failures, func(f ExampleFailure) bool {
			return f.Example == "go_bad_match" && f.Surface == "go"
		})
		if !hasGoFail {
			t.Fatalf("expected failed example on derived-unsupported surface to be preserved, got: %+v", rep.Failures)
		}
	})

	t.Run("standalone_mock_setup_and_exit_caught_not_excluded_on_go", func(t *testing.T) {
		factSurfaces, factReasons := factEligibility([]string{"go", "py"}, frameworks.Builtin())
		src := query.Source{
			Name: "go_live_facts.yaml",
			Data: []byte(`schema: thinmint.rules/v1
rules:
  - id: R904
    title: Standalone mock_setup
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.operations
      as: op
      where:
        fact: [mock_setup, op]
    witness: source_span
    risk: Risk.
    advice: Advice.
  - id: R905
    title: Standalone exit_caught
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.paths
      as: p
      where:
        exists:
          from: p.exits
          as: ex
          where:
            fact: [exit_caught, ex]
    witness: feasible_path
    risk: Risk.
    advice: Advice.
`),
		}
		plan, err := query.Compile([]query.Source{src}, Registry())
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"R904", "R905"} {
			sup, excl := plan.RuleSurfaceSupport(id, []string{"go", "py"}, factSurfaces, factReasons)
			if !slices.Contains(sup, "go") || excl["go"] != "" {
				t.Fatalf("%s must not exclude go: supported=%v excluded=%v", id, sup, excl)
			}
		}
	})
}
