package catalog_test

import (
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/catalog"
)

var cleanCatalogTree = map[string]string{
	"internal/engine/registry.go": "package engine\n\nfunc Registry() {}\n",
	"predicates/p.yaml": `schema: thinmint.rules/v1
predicates:
  - name: sample.is_check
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
        call: [sample.is_check, item]
    witness: source_span
    risk: Sample risk.
    advice: Sample advice.
`,
}

func TestUniqueIDsAndResolvedReferences(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, catalog.Family, "unique-ids-and-resolved-references"))

	t.Run("clean catalog passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanCatalogTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("broken predicate reference fails to compile", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanCatalogTree, map[string]string{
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
        call: [sample.missing_pred, item]
    witness: source_span
    risk: Sample risk.
    advice: Sample advice.
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Fails, 0)
	})
}

func TestYAMLAndJSONNormalizeIdentically(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, catalog.Family, "yaml-and-json-normalize-identically"))

	c := snibtest.Fixture(t, invariants.Layout, "", cleanCatalogTree)
	defer c.Close()
	snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
}

func TestRulesCarryRequiredMetadata(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, catalog.Family, "rules-carry-required-metadata"))

	t.Run("complete rule passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanCatalogTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("rule without advice fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanCatalogTree, map[string]string{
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
        call: [sample.is_check, item]
    witness: source_span
    risk: Sample risk.
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		// Compiler itself rejects missing advice or invariant reports it; both fail closed.
		res := invariants.Evaluate(c, rule)
		if !res.Failed() {
			t.Fatalf("expected rule without advice to fail, got pass")
		}
	})
}

func TestNoHeuristicFactNames(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, catalog.Family, "no-heuristic-fact-names"))

	c := snibtest.Fixture(t, invariants.Layout, "", cleanCatalogTree)
	defer c.Close()
	snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
}

func TestCompiledCatalog(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, file, key string
		mutate          func(*invariants.Corpus)
	}{
		{"unique-ids-and-resolved-references", "rules/r.yaml", "rule:T900", func(c *invariants.Corpus) { p := invariants.Catalog(c); p.Rules = append(p.Rules, p.Rules[0]) }},
		{"yaml-and-json-normalize-identically", "rules/r.yaml", "catalog:json:digest", func(c *invariants.Corpus) { invariants.Catalog(c).Digest = "yaml-only" }},
		{"rules-carry-required-metadata", "rules/r.yaml", "T900:advice", func(c *invariants.Corpus) { invariants.Catalog(c).Rules[0].Advice = "" }},
		{"no-heuristic-fact-names", "internal/engine/registry.go", "fact:assertion_count", func(c *invariants.Corpus) { invariants.Registry(c).Facts["assertion_count"] = []string{"Check"} }},
		{"every-fact-explicitly-classified", "internal/engine/registry.go", "fact:check_operator", func(c *invariants.Corpus) { delete(invariants.Registry(c).FactDocs, "check_operator") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := snibtest.Bare(snibtest.Rule(t, catalog.Family, tc.name))
			for _, want := range []snibtest.Outcome{snibtest.Passes, snibtest.Violates} {
				c := snibtest.Fixture(t, invariants.Layout, "", cleanCatalogTree)
				defer c.Close()
				if want == snibtest.Violates {
					tc.mutate(c)
				}
				res := invariants.Evaluate(c, rule)
				snibtest.Expect(t, res, want, 1)
				if want == snibtest.Violates {
					snibtest.ExpectSite(t, res.Violations, tc.file, 3, tc.key)
				}
			}
		})
	}
}
