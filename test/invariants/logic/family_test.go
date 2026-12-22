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

func TestCatalogOrder(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, logic.Family, "catalog-compile-is-order-independent"))
	for _, want := range []snibtest.Outcome{snibtest.Passes, snibtest.Violates} {
		c := snibtest.Fixture(t, invariants.Layout, "", cleanLogicTree)
		defer c.Close()
		if want == snibtest.Violates {
			invariants.Catalog(c).Digest = "order-dependent"
		}
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, want, 1)
		if want == snibtest.Violates {
			snibtest.ExpectSite(t, res.Violations, "rules/r.yaml", 3, "catalog:reversed")
		}
	}
}
