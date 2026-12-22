package logic_test

import (
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/logic"
)

var cleanLogicTree = map[string]string{
	"internal/query/eval.go": `package query

type Plan struct{}
func (p *Plan) Eval() {}
`,
	"predicates/p.yaml": `schema: thinmint.rules/v1
predicates:
  - name: sample.is_eq
    params: [{item: Check}]
    where:
      fact: [check_operator, item, equal]
`,
	"rules/r.yaml": `schema: thinmint.rules/v1
rules:
  - id: T900
    title: Sample rule
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        call: [sample.is_eq, item]
    witness: source_span
    risk: Sample risk.
    advice: Sample advice.
`,
}

func TestLogicProperties(t *testing.T) {
	t.Parallel()
	c := snibtest.Fixture(t, invariants.Layout, "", cleanLogicTree)
	defer c.Close()

	for _, name := range []string{
		"three-valued-truth-tables",
		"refinement-is-monotone",
		"catalog-compile-is-order-independent",
	} {
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rule := snibtest.Bare(snibtest.Rule(t, logic.Family, name))
			snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
		})
	}
}
