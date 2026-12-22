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
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/graph/leak.go", 3, "internal/graph/leak.go:internal/engine")
	})

	t.Run("the tree importing a later stage fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/syntax/resolve/leak.go": "package resolve\n\nimport _ \"example.com/fixture/internal/graph/frameworks\"\n",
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/special.go", 3, "internal/engine/special.go:special:T900")
	})

	t.Run("concatenated rule ID literal fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/engine/concat.go": "package engine\n\nfunc special(id string) bool { return id == \"T\"+\"900\" }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		if !strings.Contains(res.Violations[0].Message, "T900") {
			t.Fatalf("expected T900 concat violation, got %q", res.Violations[0])
		}
	})

	t.Run("rule ID prefix dispatch fails while benign filter passes", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/engine/prefix.go": "package engine\n\nimport \"strings\"\n\nfunc special(id string) bool { return strings.HasPrefix(id, \"T90\") }\n",
			"internal/engine/filter.go": "package engine\n\nfunc matchesFilter(id, userFilter string) bool { return userFilter == \"\" || id == userFilter }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		if !strings.Contains(res.Violations[0].Message, `"T90"`) {
			t.Fatalf("expected T90 prefix violation, got %q", res.Violations[0])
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
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/graph/bad.go", 3, "internal/graph/bad.go:field:Severity")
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
		snibtest.ExpectSite(t, res.Violations, "internal/graph/model.go", 5, "Check.Weak")
		if !strings.Contains(res.Violations[0].Message, "Weak") {
			t.Fatalf("expected Weak field violation, got %q", res.Violations[0])
		}
	})

	t.Run("reintroducing detector conclusions via indirect storage on Test fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/graph/model.go": cleanArchTree["internal/graph/model.go"] + `
type Test struct {
	Name            string
	idleChecks      map[*Check]bool
	unsettledChecks map[*Check]bool
	failureScopes   map[*Check]struct{}
}
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 3)
	})

	t.Run("reintroducing superseded path flags on Path fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/graph/model.go": cleanArchTree["internal/graph/model.go"] + `
type Path struct {
	Successful    bool
	CaughtFailure bool
	EarlyReturn   bool
	Conditional   bool
	HandlerPath   bool
}
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 5)
	})

	t.Run("reintroducing superseded detector flags on event fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/graph/syntax.go": "package graph\n\ntype event struct {\n\tidle                  bool\n\tunsettled             bool\n\tbare                  bool\n\tbroadFailure          bool\n\tambiguousFailure      bool\n\tcompetingFailure      Span\n\tcompetingFailureLabel string\n}\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 7)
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
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "output_views.go", 7, "output_views.go:render")
	})
}

func TestSingleOwnerRegistryConstruction(t *testing.T) {
	t.Parallel()
	rule := snibtest.Rule(t, architecture.Family, "single-owner-registry-construction")

	typedBase := snibtest.With(cleanArchTree, map[string]string{
		"internal/query/plan.go": "package query\n\ntype Registry struct{ Facts map[string][]string }\ntype Plan struct{}\n",
		"internal/engine/registry.go": `package engine

import "example.com/fixture/internal/query"

func Registry() query.Registry { return query.Registry{} }
`,
	})

	t.Run("allowed consumer passing registry through and unrelated same-named declaration pass", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(typedBase, map[string]string{
			"main.go": `package main

import (
	"example.com/fixture/internal/engine"
	"example.com/fixture/internal/query"
)

func passThrough(r query.Registry, p *query.Registry) (query.Registry, *query.Registry) { return r, p }
func main() {
	r := engine.Registry()
	new := func(existing *query.Registry) *query.Registry { return existing }
	_, _ = passThrough(r, new(&r))
}
`,
			"internal/graph/unrelated.go": `package graph

type Registry struct{ Name string }

func RegistryHelper() Registry { return Registry{Name: "local"} }
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("renamed unauthorized query.Registry constructor fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(typedBase, map[string]string{
			"main.go": `package main

import "example.com/fixture/internal/query"

func buildAlt() *query.Registry { return &query.Registry{} }
func main() { _ = buildAlt() }
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "main.go", 5, "main.go:buildAlt:query.Registry")
	})

	t.Run("aliased unauthorized query.Registry constructor and new fail", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(typedBase, map[string]string{
			"main.go": `package main

import "example.com/fixture/internal/query"

type regAlias = query.Registry

func buildAlias() regAlias { return regAlias{} }
func buildNew() *regAlias  { return new(regAlias) }
func main()                { _, _ = buildAlias(), buildNew() }
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 2)
	})

	t.Run("second engine constructor fails", func(t *testing.T) {
		files := snibtest.With(typedBase, map[string]string{
			"internal/engine/alt.go": `package engine
import "example.com/fixture/internal/query"
func alternate() query.Registry { return query.Registry{} }
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/alt.go", 3, "internal/engine/alt.go:alternate:query.Registry")
	})
	t.Run("unauthorized query.Registry construction inside internal/query fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(typedBase, map[string]string{
			"internal/query/alt.go": "package query\n\nfunc defaultRegistry() Registry { return Registry{} }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
}

func TestSingleOwnerParserAndYAMLImports(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, architecture.Family, "single-owner-parser-and-yaml-imports"))

	t.Run("the syntax package owns the parser", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/syntax/parse.go": "package syntax\n\nimport _ \"github.com/tree-sitter/go-tree-sitter\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})
	t.Run("the resolver sees no parser node", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/syntax/resolve/resolve.go": "package resolve\n\nimport _ \"github.com/tree-sitter/go-tree-sitter\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
	t.Run("allowed owners pass including docload and an exempt file", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/docload/load.go":                   "package docload\n\nimport _ \"go.yaml.in/yaml/v4\"\n",
			"internal/graph/settlement/go_settlement.go": "package settlement\n\nimport _ \"github.com/tree-sitter/go-tree-sitter\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		allowed := rule
		allowed.Exempt = []invariants.Exemption{
			{Key: "internal/docload/load.go:yaml:go.yaml.in/yaml/v4", Reason: "permanent: Shared document decoder."},
			{Key: "internal/graph/settlement/go_settlement.go:treesitter:github.com/tree-sitter/go-tree-sitter", Reason: "LC08: Go settlement examines syntax nodes."},
		}
		snibtest.Expect(t, invariants.Evaluate(c, allowed), snibtest.Passes, 0)
	})

	t.Run("independent decoders in former owner packages fail", func(t *testing.T) {
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/query/alt.go": "package query\nimport _ \"go.yaml.in/yaml/v4\"\n",
			"internal/graph/alt.go": "package graph\nimport _ \"github.com/tree-sitter/go-tree-sitter\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 2)
		snibtest.ExpectSite(t, res.Violations, "internal/query/alt.go", 2, "internal/query/alt.go:yaml:go.yaml.in/yaml/v4")
	})
	t.Run("competing YAML decoder in engine fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/engine/alt_yaml.go": "package engine\n\nimport _ \"go.yaml.in/yaml/v4\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/alt_yaml.go", 3, "internal/engine/alt_yaml.go:yaml:go.yaml.in/yaml/v4")
	})

	t.Run("competing tree-sitter parser import in engine fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/engine/alt_parse.go": "package engine\n\nimport _ \"github.com/tree-sitter/go-tree-sitter\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
}
