package engine

import (
	"fmt"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"os"
	"path/filepath"
	"testing"
)

func TestMembershipSupport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.yaml")
	const table = `framework: catalog
surfaces: [js, rs]
bind: [{import: catalog}]
names:
  member: {effect: comparison, kind: excludes, negates: next, subject: {argument: 0}, operands: [{expected: 1}], returns: passed}
`
	if err := os.WriteFile(path, []byte(table), 0600); err != nil {
		t.Fatal(err)
	}
	extended, err := frameworks.Extended(path)
	if err != nil {
		t.Fatal(err)
	}
	const source = `schema: thinmint.rules/v1
rules:
- id: R908
  title: Membership check
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where: %s
  witness: source_span
  risk: The loop supplies the test inputs.
  advice: Derive independent inputs.
`
	const lookup = "{exists: {from: test.loops, as: cycle, where: {fact: [iterated_membership, c.subject.origin, cycle]}}}"
	const member = "{all: [{fact: [check_operator, c, contains]}, {fact: [collection, c.subject]}]}"
	const unrelated = "{all: [{fact: [check_operator, c, contains]}, {exists: {from: test.checks, as: other, where: {fact: [collection, other.subject]}}}]}"
	const other = "{all: [{fact: [check_operator, c, contains]}, {fact: [collection, c.expected]}]}"
	surfaces := []string{"go", "js", "py", "rs"}
	for _, tc := range []struct {
		where string
		set   *frameworks.Set
		want  []string
	}{
		{lookup, nil, []string{"go", "py"}},
		{member, nil, []string{"go", "js", "py"}},
		{other, nil, surfaces},
		{unrelated, nil, surfaces},
		{lookup, extended, surfaces},
		{member, extended, surfaces},
	} {
		plan, err := query.Compile([]query.Source{{Name: "checks.yaml", Data: []byte(fmt.Sprintf(source, tc.where))}}, Registry())
		if err != nil {
			t.Fatal(err)
		}
		facts, reasons := factEligibility(surfaces, tc.set)
		excluded := plan.RuleSurfaceExclusions("R908", surfaces, facts, reasons)
		checkEligibility(t, tc.where, surfaces, tc.want, excluded)
	}

	// Both pairs can exclude the same Rust check. Supplying membership
	// leaves interception as the only missing prerequisite.
	const caught = `{exists: {from: test.paths, as: p, where: {exists: {from: p.exits, as: ex, where: {all: [
      {fact: [exit_kind, ex, throw]},
      {fact: [exit_caught_outside_expectation, ex]},
      {fact: [exit_check, ex, c]},
      {fact: [check_operator, c, contains]},
      {fact: [collection, c.subject]}
    ]}}}}}`
	checks := query.Source{Name: "checks.yaml", Data: []byte(fmt.Sprintf(source, caught))}
	plan, err := query.Compile([]query.Source{checks}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MeasureSupport(plan, nil); err == nil {
		t.Fatal("accepted a plan without any examples")
	}

	// A rule without examples still needs its exclusion reasons when other
	// rules in the same plan have measured support.
	const sibling = `schema: thinmint.rules/v1
rules:
- id: R909
  title: Constant check
  scope: test
  severity: low
  claim: cannot_fail
  select: {from: test.checks, as: c, where: {fact: [check_operator, c, constant]}}
  witness: source_span
  risk: A constant cannot detect a change.
  advice: Check the result.
  examples:
  - name: constant
    surface: py
    expect: match
    files:
      test_flag.py: |
        def test_flag():
            assert True
  - name: no_check
    surface: py
    expect: clear
    files:
      test_flag.py: |
        def test_flag():
            pass
`
	mixed, err := query.Compile([]query.Source{checks, {Name: "constants.yaml", Data: []byte(sibling)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		set *frameworks.Set
		key string
	}{
		{nil, "check_operator:contains+collection.subject"},
		{extended, "exit_kind:throw+exit_caught_outside_expectation"},
	} {
		_, reasons := factEligibility(surfaces, tc.set)
		want := reasons[tc.key]["rs"]
		report, err := TestRuleExamples(plan, Options{Frameworks: tc.set, RequireExamples: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Coverage) != 1 || want == "" || report.Coverage[0].excluded["rs"] != want {
			t.Fatalf("expected missing %s in coverage without examples, got %+v", tc.key, report.Coverage)
		}
		support, err := MeasureSupport(mixed, tc.set)
		if err != nil {
			t.Fatal(err)
		}
		if len(support.Rules) != 2 || support.Rules[0].ID != "R908" || support.Rules[0].Reasons["rs"] != want || support.Rules[1].Reasons["py"] != "" {
			t.Fatalf("expected missing %s in measured support, got %+v", tc.key, support.Rules)
		}
	}
}
