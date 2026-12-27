package engine

import (
	"fmt"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"os"
	"path/filepath"
	"slices"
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
		got, why := plan.RuleSurfaceSupport("R908", surfaces, facts, reasons)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s supported %v, excluded %v", tc.where, got, why)
		}
	}
}
