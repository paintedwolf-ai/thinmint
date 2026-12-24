package engine

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestDerivedSurfaceSupportAndExampleValidation(t *testing.T) {
	const rule = `schema: thinmint.rules/v1
rules:
  - id: R901
    title: Constant check in an exception handler
    scope: test
    severity: medium
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        all:
        - fact: [check_operator, item, constant]
        - exists:
            from: item.regions
            as: region
            where:
              fact: [region_kind, region, handler]
    witness: source_span
    risk: The handler does not verify the error.
    advice: Check a property of the error.
    examples:
      - name: py_match
        surface: py
        expect: match
        files:
          test_error.py: |
            def test_error():
                try:
                    raise ValueError()
                except ValueError:
                    assert True
`
	const control = `      - name: py_control
        surface: py
        expect: clear
        files:
          test_error.py: |
            def test_error():
                assert True
`
	const unsupported = `      - name: go_bad_match
        surface: go
        expect: match
        files:
          total_test.go: |
            package p
            import "testing"
            func TestTotal(t *testing.T) {
                if 1 != 1 { t.Fatal() }
            }
`
	for _, tc := range []struct{ name, examples, surface, failure string }{
		{"pair", control, "", ""},
		{"missing_control", "", "py", "missing_surface"},
		{"unsupported_match", control + unsupported, "go", "unsupported_surface"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := query.Compile([]query.Source{{Name: "handlers.yaml", Data: []byte(rule + tc.examples)}}, Registry())
			if err != nil {
				t.Fatal(err)
			}
			rep, err := TestRuleExamples(plan, Options{RequireExamples: true, RequireSurfaces: true})
			if err != nil {
				t.Fatal(err)
			}
			if tc.failure != "" {
				if !slices.ContainsFunc(rep.Failures, func(f ExampleFailure) bool {
					return f.Surface == tc.surface && f.Got == tc.failure && (tc.surface != "go" || f.Example == "go_bad_match")
				}) {
					t.Fatalf("expected %s for %s, got %+v", tc.failure, tc.surface, rep.Failures)
				}
				return
			}
			if len(rep.Failures) != 0 {
				t.Fatalf("paired examples: %+v", rep.Failures)
			}
			sup, err := MeasureSupport(plan, frameworks.Builtin())
			if err != nil {
				t.Fatal(err)
			}
			if len(sup.Rules) != 1 || sup.Rules[0].Reasons["go"] == "" || sup.Rules[0].Reasons["py"] != "" {
				t.Fatalf("expected only Python support: %+v", sup.Rules)
			}
		})
	}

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
