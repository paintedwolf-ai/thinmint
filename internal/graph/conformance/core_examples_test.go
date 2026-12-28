package conformance_test

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// singleExampleOutcome requires an isolated example run to report both a
// completed count and a passing count of 1 when no failures are recorded.
func singleExampleOutcome(expect string, rep *engine.ExampleTestReport, err error) (got, detail string) {
	switch {
	case err != nil:
		return "error", err.Error()
	case rep == nil:
		return "error", "missing example report"
	case len(rep.Failures) > 0:
		return rep.Failures[0].Got, rep.Failures[0].Detail
	case rep.Total != 1 || rep.Passed != 1:
		return "error", fmt.Sprintf("expected 1 completed passing example, got total=%d passed=%d", rep.Total, rep.Passed)
	default:
		return expect, ""
	}
}

// exemplified runs one example of a rule through the common tree.
func exemplified(plan query.Plan, rule query.Rule, ex query.Example) (got, detail string) {
	defer func() {
		if at := recover(); at != nil {
			got, detail = "panic", fmt.Sprint(at)
		}
	}()
	rule.Examples = []query.Example{ex}
	plan.Rules = []query.Rule{rule}
	rep, err := engine.TestRuleExamples(&plan, engine.Options{})
	return singleExampleOutcome(ex.Expect, rep, err)
}

func TestSingleExampleOutcomeRequiresCompletedCounts(t *testing.T) {
	if got, detail := singleExampleOutcome("match", &engine.ExampleTestReport{Total: 1, Passed: 1}, nil); got != "match" || detail != "" {
		t.Fatalf("completed passing report = (%q, %q), want (\"match\", \"\")", got, detail)
	}
	for name, rep := range map[string]*engine.ExampleTestReport{
		"nil report":            nil,
		"empty report":          {Total: 0, Passed: 0},
		"unpassed single count": {Total: 1, Passed: 0},
		"extra completed count": {Total: 2, Passed: 2},
	} {
		got, detail := singleExampleOutcome("match", rep, nil)
		if got != "error" || detail == "" {
			t.Errorf("%s: got (%q, %q), want (\"error\", non-empty detail)", name, got, detail)
		}
	}
	got, detail := singleExampleOutcome("match", &engine.ExampleTestReport{
		Total:    1,
		Failures: []engine.ExampleFailure{{Got: "unknown", Detail: "unresolved call"}},
	}, nil)
	if got != "unknown" || detail != "unresolved call" {
		t.Fatalf("failure report = (%q, %q), want (\"unknown\", \"unresolved call\")", got, detail)
	}
}

func validateCoreSurface(only string) error {
	if only == "" {
		return nil
	}
	for _, s := range language.Surfaces() {
		if s.Name == only {
			return nil
		}
	}
	return fmt.Errorf("unknown THINMINT_CORE_SURFACE %q", only)
}

func TestCoreSurfaceSelectorRejectsUnknown(t *testing.T) {
	if err := validateCoreSurface(""); err != nil {
		t.Fatalf("empty surface selector rejected: %v", err)
	}
	for _, s := range language.Surfaces() {
		if err := validateCoreSurface(s.Name); err != nil {
			t.Fatalf("known surface %q rejected: %v", s.Name, err)
		}
	}
	if err := validateCoreSurface("nonexistent_surface_xyz"); err == nil {
		t.Fatal("expected unknown surface selector to fail validation")
	}
}

// TestExamplesThroughCommonTree runs the examples of every rule through the
// common tree. Set THINMINT_CORE_SURFACE to inspect one surface.
func TestExamplesThroughCommonTree(t *testing.T) {
	plan := *pairPlan(t)
	only := os.Getenv("THINMINT_CORE_SURFACE")
	if err := validateCoreSurface(only); err != nil {
		t.Fatal(err)
	}
	type sum struct{ holds, unknown, wrong int }
	totals := map[string]*sum{}
	var lines []string
	selected := 0
	for _, rule := range plan.Rules {
		for _, ex := range rule.Examples {
			if only != "" && ex.Surface != only {
				continue
			}
			selected++
			key := ex.Surface + " " + rule.ID
			if totals[key] == nil {
				totals[key] = &sum{}
			}
			got, detail := exemplified(plan, rule, ex)
			kind := "wrong"
			switch {
			case detail == "" && got == ex.Expect:
				settle(t, rule.ID+" "+ex.Name, true, false, "")
				totals[key].holds++
				continue
			case got == "unknown":
				kind = "unknown"
				totals[key].unknown++
			default:
				totals[key].wrong++
			}
			lines = append(lines, fmt.Sprintf("%s %s %s: got %s, want %s; %s", kind, key, ex.Name, got, ex.Expect, detail))
			settle(t, rule.ID+" "+ex.Name, false, got == "unknown", lines[len(lines)-1])
		}
	}
	if selected == 0 {
		t.Fatalf("THINMINT_CORE_SURFACE=%q selected 0 examples", only)
	}
	all := sum{}
	for _, key := range slices.Sorted(maps.Keys(totals)) {
		n := totals[key]
		all = sum{all.holds + n.holds, all.unknown + n.unknown, all.wrong + n.wrong}
		if n.unknown+n.wrong > 0 {
			t.Logf("%s: %d hold, %d unknown, %d wrong", key, n.holds, n.unknown, n.wrong)
		}
	}
	slices.Sort(lines)
	t.Logf("%s examples: %d hold, %d are unknown, %d are wrong\n%s", only, all.holds, all.unknown, all.wrong, strings.Join(lines, "\n"))
}

// waiting lists cases that the analyzer currently leaves open, with the
// concrete unresolved behavior. It excuses no wrong answer, and it ends when
// the answer holds.
var waiting = map[string]string{
	"configured member with a fixed spec":                    "member configuration with an unknown spec",
	"go/calls_resolved/a method through an interface":        "a method that is called through an interface",
	"go/T409/behind a call that panics":                      "missing semantic: modeling recover() return value in deferred panic handlers",
	"go/check_reachable/generated, verified by its maker":    "expected calls of generated test doubles",
	"py/check_reachable/check without what it compares with": "check missing its compared argument",
	"py/check_reachable/check of an awaited call":            "awaited calls of a test double",
}

// settle fails for a case that does not hold, except for one that waits and that
// the answer leaves open, and for one that holds and is still said to wait.
func settle(t *testing.T, id string, holds, open bool, message string) {
	t.Helper()
	switch why := waiting[id]; {
	case holds && why != "":
		t.Errorf("%s holds now, so remove what it waits for: %s", id, why)
	case !holds && (why == "" || !open):
		t.Error(message)
	}
}

// TestUnmetSupportedExampleFailsVerification verifies that breaking a bundled
// example on a live surface fails TestRuleExamples rather than silently
// degrading reported support.
func TestUnmetSupportedExampleFailsVerification(t *testing.T) {
	plan := *pairPlan(t)
	var broken query.Rule
	found := false
	for _, r := range plan.Rules {
		for _, ex := range r.Examples {
			if ex.Expect == "match" {
				broken = r
				bad := ex
				bad.Expect = "clear"
				broken.Examples = []query.Example{bad}
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		t.Fatal("no live-surface match example found in bundled rules")
	}
	plan.Rules = []query.Rule{broken}
	rep, err := engine.TestRuleExamples(&plan, engine.Options{})
	if err != nil {
		t.Fatalf("TestRuleExamples failed: %v", err)
	}
	if len(rep.Failures) == 0 {
		t.Fatalf("expected unmet supported example %s/%s to fail verification, got 0 failures", broken.ID, broken.Examples[0].Name)
	}
}

// TestUnknownRemainsUnknownUnderNegation verifies end-to-end that an unknown
// fact evaluates to unknown under both a positive rule and its negation.
func TestUnknownRemainsUnknownUnderNegation(t *testing.T) {
	const rulesYAML = `schema: thinmint.rules/v1
rules:
- id: P_POS_OP
  title: Positive operator probe
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      fact: [check_operator, c, ge]
  witness: source_span
  risk: probe
  advice: probe
  examples:
  - name: negated_float_order
    surface: py
    expect: unknown
    files:
      test_u.py: |
        def test_u(x):
            assert not (x < 1.0)
- id: P_NEG_OP
  title: Negated operator probe
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      not:
        fact: [check_operator, c, ge]
  witness: source_span
  risk: probe
  advice: probe
  examples:
  - name: negated_float_order
    surface: py
    expect: unknown
    files:
      test_u.py: |
        def test_u(x):
            assert not (x < 1.0)
- id: P_POS_ROOT
  title: Positive root failure probe
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      fact: [root_failure, c]
  witness: source_span
  risk: probe
  advice: probe
  examples:
  - name: unresolved_exception
    surface: py
    expect: unknown
    files:
      test_u.py: |
        import pytest
        import pkg
        def test_u():
            with pytest.raises(pkg.CustomError):
                work()
- id: P_NEG_ROOT
  title: Negated root failure probe
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      not:
        fact: [root_failure, c]
  witness: source_span
  risk: probe
  advice: probe
  examples:
  - name: unresolved_exception
    surface: py
    expect: unknown
    files:
      test_u.py: |
        import pytest
        import pkg
        def test_u():
            with pytest.raises(pkg.CustomError):
                work()
`
	plan, err := query.Compile([]query.Source{{Name: "negation_probe.yaml", Data: []byte(rulesYAML)}}, engine.Registry())
	if err != nil {
		t.Fatalf("compile negation probes: %v", err)
	}
	rep, err := engine.TestRuleExamples(plan, engine.Options{})
	if err != nil {
		t.Fatalf("TestRuleExamples: %v", err)
	}
	if len(rep.Failures) > 0 {
		t.Fatalf("unknown-under-negation probes failed: %+v", rep.Failures)
	}
}

func TestSuppliedSizeProjection(t *testing.T) {
	path := t.TempDir() + "/sizes.yaml"
	const table = `framework: sizes
surfaces: [rs]
bind: [{import: sizes}]
names:
  width: {effect: size, subject: {argument: 0}}
`
	if err := os.WriteFile(path, []byte(table), 0600); err != nil {
		t.Fatal(err)
	}
	set, err := frameworks.Extended(path)
	if err != nil {
		t.Fatal(err)
	}
	source := func(check string) map[string]string {
		return map[string]string{
			"Cargo.toml": "[package]\nname='probe'\nversion='0.1.0'\nedition='2021'\n[lib]\npath='render.rs'\n",
			"render.rs": `fn render(x: i32) -> &'static str { "ab" }
#[test]
fn confirm() {
    use sizes::width;
    let v = render(1);
    ` + check + `
}`,
		}
	}
	plan := pairPlan(t)
	const exact = `assert_eq!(v, "ab");`
	const size = "assert_eq!(width(v), 2);"
	alt := `"xb"`
	for i := range plan.Rules {
		switch plan.Rules[i].ID {
		case "T703":
			plan.Rules[i].Examples = []query.Example{
				{Name: "size only", Surface: "rs", Expect: "match", Files: source(size), WitnessType: "observation_trace"},
				{Name: "also checked", Surface: "rs", Expect: "clear", Files: source(size + exact)},
				{Name: "opaque check", Surface: "rs", Expect: "unknown", Files: source(size + "use vendor::inspect; inspect(v);")},
			}
		case "T654":
			plan.Rules[i].Examples = []query.Example{
				{Name: "width", Surface: "rs", Expect: "match", Before: source(exact), Files: source(size), WitnessValue: &alt},
				{Name: "retained", Surface: "rs", Expect: "clear", Before: source(exact), Files: source(size + exact)},
			}
		}
	}
	rep, err := engine.TestRuleExamples(plan, engine.Options{Rules: []string{"T654", "T703"}, Frameworks: set})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Total != 5 || len(rep.Failures) != 0 {
		t.Fatalf("tested %d examples, failures %+v", rep.Total, rep.Failures)
	}
}
