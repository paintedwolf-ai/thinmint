package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func checkEligibility(t *testing.T, where string, surfaces, want []string, excluded map[string]string) {
	t.Helper()
	for _, surface := range surfaces {
		reason, missing := excluded[surface]
		if missing == slices.Contains(want, surface) || missing && reason == "" {
			t.Errorf("%s: want support on %v, got exclusions %v", where, want, excluded)
		}
	}
}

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
	const webPair = `      - name: %[1]s_match
        surface: %[1]s
        expect: match
        files:
          error.test.%[1]s: |
            import { test, expect } from 'vitest'
            test('handler', () => {
              try { throw new Error() } catch (err) { expect(true).toBeTruthy() }
            })
      - name: %[1]s_control
        surface: %[1]s
        expect: clear
        files:
          error.test.%[1]s: |
            import { test, expect } from 'vitest'
            test('outside', () => { expect(true).toBeTruthy() })
`
	web := ""
	for _, surface := range []string{"js", "ts", "tsx"} {
		web += fmt.Sprintf(webPair, surface)
	}
	for _, tc := range []struct{ name, examples, surface, failure string }{
		{"pair", control, "", ""},
		{"missing_control", "", "py", "missing_surface"},
		{"unsupported_match", control + unsupported, "go", "unsupported_surface"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := query.Compile([]query.Source{{Name: "handlers.yaml", Data: []byte(rule + web + tc.examples)}}, Registry())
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
			if len(sup.Rules) != 1 {
				t.Fatalf("expected one rule: %+v", sup.Rules)
			}
			for _, surface := range []string{"go", "py", "js", "ts", "tsx", "rs"} {
				want := surface != "go" && surface != "rs"
				if reason := sup.Rules[0].Reasons[surface]; (reason == "") != want {
					t.Errorf("%s: want support %v, exclusion %q", surface, want, reason)
				}
			}
		})
	}

	t.Run("standalone_exit_caught_not_excluded_on_go", func(t *testing.T) {
		factSurfaces, factReasons := factEligibility([]string{"go", "py"}, frameworks.Builtin())
		src := query.Source{
			Name: "go_live_facts.yaml",
			Data: []byte(`schema: thinmint.rules/v1
rules:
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
		excl := plan.RuleSurfaceExclusions("R905", []string{"go", "py"}, factSurfaces, factReasons)
		if _, missing := excl["go"]; missing {
			t.Fatalf("exit_caught must not exclude go: excluded=%v", excl)
		}
	})
}

func TestQuantifierSupport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sequence.yaml")
	const table = `framework: sequence
surfaces: [js]
bind: [{import: sequence}]
names:
  every: {effect: quantifier, holds: all, subject: {argument: 0}, operands: [{arguments: 1}]}
`
	if err := os.WriteFile(path, []byte(table), 0600); err != nil {
		t.Fatal(err)
	}
	set, err := frameworks.Extended(path)
	if err != nil {
		t.Fatal(err)
	}
	const source = `schema: thinmint.rules/v1
rules:
- id: R907
  title: Universal assertion
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where: %s
  witness: source_span
  risk: Empty input can hide errors.
  advice: Check the input.
  examples:
  - name: universal
    surface: js
    expect: match
    files:
      rows.test.js: |
        import { test } from 'node:test'
        import { ok } from 'node:assert/strict'
        import { every } from 'sequence'
        test('rows', () => ok(every([], n => n > 0)))
  - name: direct
    surface: js
    expect: clear
    files:
      rows.test.js: |
        import { test } from 'node:test'
        import { ok } from 'node:assert/strict'
        test('rows', () => ok(true))
`
	const all = "{fact: [quantifier_kind, c.subject, all]}"
	const anyRow = "{fact: [quantifier_kind, c.subject, any]}"
	surfaces := []string{"go", "js", "py", "rs"}
	for _, tc := range []struct {
		where string
		want  []string
	}{
		{all, []string{"js", "py"}},
		{anyRow, []string{"go", "py"}},
		{"{any: [" + all + ", " + anyRow + "]}", []string{"go", "js", "py"}},
		{"{any: [" + all + ", {fact: [check_operator, c, constant]}]}", surfaces},
	} {
		plan, err := query.Compile([]query.Source{{Name: "checks.yaml", Data: []byte(fmt.Sprintf(source, tc.where))}}, Registry())
		if err != nil {
			t.Fatal(err)
		}
		facts, reasons := factEligibility(surfaces, set)
		excluded := plan.RuleSurfaceExclusions("R907", surfaces, facts, reasons)
		checkEligibility(t, tc.where, surfaces, tc.want, excluded)
		if tc.where == all {
			rep, err := TestRuleExamples(plan, Options{Frameworks: set, RequireExamples: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(rep.Failures) > 0 {
				t.Errorf("authored universal check: %+v", rep.Failures)
			}
		}
	}
}

func TestThrowOutsideExpectationSupport(t *testing.T) {
	const rule = `schema: thinmint.rules/v1
rules:
- id: Intercept
  title: Intercepted throw
  scope: test
  severity: low
  claim: admits
  select:
    from: test.paths
    as: p
    where:
      exists:
        from: p.exits
        as: ex
        where:
          all:
          - fact: [exit_kind, ex, throw]
          - fact: [exit_caught_outside_expectation, ex]
  witness: feasible_path
  risk: A failure may be ignored.
  advice: Check the handler.
  examples:
  - name: intercepted
    surface: rs
    expect: match
    files:
      tests/example.rs: |
        use shielding::protect;
        #[test]
        fn intercepted() { protect(|| assert!(false)); }
  - name: accepted
    surface: rs
    expect: clear
    files:
      tests/example.rs: |
        #[test]
        #[should_panic]
        fn accepted() { assert!(false); }
`
	plan, err := query.Compile([]query.Source{{Name: "catch.yaml", Data: []byte(rule)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	extend := func(dir, name, rows string) *frameworks.Set {
		t.Helper()
		src := fmt.Sprintf("framework: %s\nsurfaces: [rs]\nbind: [{import: %s}]\nnames:\n%s\n", name, name, rows)
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		set, err := frameworks.Extended(dir)
		if err != nil {
			t.Fatal(err)
		}
		return set
	}
	check := func(set *frameworks.Set, want bool) {
		t.Helper()
		surfaces := []string{"rs"}
		facts, reasons := factEligibility(surfaces, set)
		why := plan.RuleSurfaceExclusions("Intercept", surfaces, facts, reasons)
		if _, missing := why["rs"]; missing == want || missing && why["rs"] == "" {
			t.Errorf("want eligible %t: excluded %v", want, why)
		}
	}
	check(frameworks.Builtin(), false)
	dir := t.TempDir()
	extend(dir, "ordinary", "  raises: {effect: check, subject: {argument: 0}, use: must_fail}")
	check(extend(dir, "separate", "  absent: {effect: check, kind: truthy, subject: {argument: 0}, negates: next}"), false)
	check(extend(t.TempDir(), "negative", "  rejects: {effect: check, subject: {argument: 0}, use: must_fail, negates: next}"), true)
	set := extend(t.TempDir(), "shielding", "  protect: {effect: protects, subject: {argument: 0}}")
	check(set, true)
	rep, err := TestRuleExamples(plan, Options{Frameworks: set})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Failures) != 0 {
		t.Errorf("interception examples: %+v", rep.Failures)
	}
}
