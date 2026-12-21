package architecture_test

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/architecture"
)

var cleanArchTree = map[string]string{
	"main.go": "package main\n\nfunc main() {}\n",
	"output_views.go": `package main

type ruleMeta struct{ ID string }
type finding struct{ Rule ruleMeta }

func render(f finding) string { return f.Rule.ID }
`,
	"internal/graph/model.go": `package graph

type Span struct{}
type Value struct{}

type Check struct {
	CallSite Span
	Fatal    bool
	Caught   *Value
	State    int
	Span
	Kind, Expr, Variant string
	Operands, Controls  []*Value
	Message             *Value
	Original            []string
}
`,
	"internal/query/plan.go":  "package query\n\ntype Plan struct{}\n",
	"internal/engine/scan.go": "package engine\n\nfunc Scan() {}\n",
	"predicates/p.yaml": `schema: thinmint.rules/v1
predicates:
  - name: sample.is_check
    params: [{item: Check}]
    where:
      fact: [equality, item]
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

func TestPackageBoundaries(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, architecture.Family, "package-boundaries"))

	t.Run("clean tree passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanArchTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("graph importing engine fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/graph/leak.go": "package graph\n\nimport _ \"example.com/fixture/internal/engine\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
}

func TestNoDetectorIDsInGo(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, architecture.Family, "no-detector-ids-in-go"))

	t.Run("clean tree passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanArchTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("seeded rule ID literal fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/engine/special.go": "package engine\n\nfunc special(id string) bool { return id == \"T900\" }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		if !strings.Contains(res.Violations[0], "internal/engine/special.go:3:") {
			t.Fatalf("expected violation at internal/engine/special.go:3, got %q", res.Violations[0])
		}
	})
}

func TestAdaptersEmitNoFindingsOrSeverity(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, architecture.Family, "adapters-emit-no-findings-or-severity"))

	t.Run("clean tree passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanArchTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("adapter declaring Severity field fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/graph/bad.go": "package graph\n\ntype Extra struct { Severity string }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
}

func TestAdapterFieldsAreModelFields(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, architecture.Family, "adapter-fields-are-model-fields"))

	t.Run("clean model passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanArchTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("adding Weak bool to Check fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/graph/model.go": "package graph\n\ntype Check struct {\n\tFatal bool\n\tWeak  bool\n}\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		if !strings.Contains(res.Violations[0], "Weak") {
			t.Fatalf("expected Weak field violation, got %q", res.Violations[0])
		}
	})
}

func TestReportsDoNotBranchOnRuleID(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, architecture.Family, "reports-do-not-branch-on-rule-id"))

	t.Run("clean report passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanArchTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("report branching on f.Rule.ID fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"output_views.go": "package main\n\ntype ruleMeta struct{ ID string }\ntype finding struct{ Rule ruleMeta }\n\nfunc render(f finding) string {\n\tif f.Rule.ID == \"T900\" {\n\t\treturn \"special\"\n\t}\n\treturn f.Rule.ID\n}\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
}

func TestSingleSourceOfTruthOwners(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, architecture.Family, "single-source-of-truth-owners"))

	t.Run("clean ownership passes including docload and graph subpackage", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/docload/load.go":             "package docload\n\nimport _ \"go.yaml.in/yaml/v4\"\n",
			"internal/graph/settlement/tracker.go": "package settlement\n\nimport _ \"github.com/tree-sitter/go-tree-sitter\"\n",
			"internal/query/compile.go":            "package query\n\nfunc Compile() *Plan { return nil }\n",
			"internal/engine/registry.go":          "package engine\n\nfunc Registry() int { return 0 }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("competing YAML decoder in engine fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/engine/alt_yaml.go": "package engine\n\nimport _ \"go.yaml.in/yaml/v4\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})

	t.Run("competing tree-sitter import in engine fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/engine/alt_parse.go": "package engine\n\nimport _ \"github.com/tree-sitter/go-tree-sitter\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})

	t.Run("competing Compile or Plan outside query fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/engine/alt_compile.go": "package engine\n\ntype Plan struct{}\nfunc Compile() *Plan { return nil }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 2)
	})

	t.Run("competing Registry outside engine fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/graph/alt_registry.go": "package graph\n\nfunc Registry() int { return 0 }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
}
