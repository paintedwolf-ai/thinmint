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
	"internal/graph/model.go": `package graph

type Span struct{}
type Value struct{}

type Check struct {
	Comparison *Value
	CallSite Span
	Fatal    bool
	Caught   *Value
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
		snibtest.ExpectSite(t, res.Violations, "internal/graph/leak.go", 3, 8, invariants.ID{Call: "package_boundaries", Finding: "forbidden_import", Key: "internal/graph:internal/engine"})
	})

	t.Run("the tree importing a later stage fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/syntax/resolve/leak.go": "package resolve\n\nimport _ \"example.com/fixture/internal/frameworks\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})

	t.Run("index importing query fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/index/leak.go": "package index\n\nimport _ \"example.com/fixture/internal/query\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/index/leak.go", 3, 8, invariants.ID{Call: "package_boundaries", Finding: "forbidden_import", Key: "internal/index:internal/query"})
	})

	t.Run("query importing graph fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/query/leak.go": "package query\n\nimport _ \"example.com/fixture/internal/graph\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/query/leak.go", 3, 8, invariants.ID{Call: "package_boundaries", Finding: "forbidden_import", Key: "internal/query:internal/graph"})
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
		snibtest.ExpectSite(t, res.Violations, "internal/graph/bad.go", 3, 21, invariants.ID{Call: "adapter_types", Finding: "forbidden_field", Key: "internal/graph/bad.go:field:Severity"})
	})

	t.Run("adapter declaring Finding type fails while benign type passes", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/graph/badtype.go": "package graph\n\ntype Finding struct{}\ntype Node struct{}\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/graph/badtype.go", 3, 6, invariants.ID{Call: "adapter_types", Finding: "forbidden_type", Key: "internal/graph/badtype.go:type:Finding"})
	})
}

func TestAdapterFieldsAreModelFields(t *testing.T) {
	t.Parallel()
	rule := snibtest.Rule(t, architecture.Family, "adapter-fields-are-model-fields")
	const model = "internal/graph/model.go"
	const source = `package graph
type Check struct{ Fatal bool; Binding BindingMatch; SameType bool; Accepts TypeDomain }
type Test struct{ Name string }
type Path struct{ Unknown bool }
type BindingMatch uint8
type TypeDomain uint8
`
	base := snibtest.With(cleanArchTree, map[string]string{model: source})
	t.Run("clean model passes", func(t *testing.T) {
		c := snibtest.Fixture(t, invariants.Layout, "", base)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	for _, tc := range []struct {
		key, field, addition string
		line, col            int
	}{
		{"Check.Weak", "Fatal bool", "Weak bool", 2, 32},
		{"Test.verdicts", "Name string", "verdicts map[*Check]bool", 3, 32},
		{"Path.Unverified", "Unknown bool", "Unverified bool", 4, 33},
	} {
		t.Run(tc.key, func(t *testing.T) {
			modified := strings.Replace(source, tc.field, tc.field+"; "+tc.addition, 1)
			files := snibtest.With(base, map[string]string{model: modified})
			c := snibtest.Fixture(t, invariants.Layout, "", files)
			defer c.Close()
			res := invariants.Evaluate(c, rule)
			snibtest.Expect(t, res, snibtest.Violates, 1)
			snibtest.ExpectSite(t, res.Violations, model, tc.line, tc.col, invariants.ID{Call: "model_fields", Finding: "non_model_field", Key: tc.key})
		})
	}
	t.Run("a type of another package below the model passes", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(base, map[string]string{
			"internal/graph/lifecycle/test.go": "package lifecycle\n\ntype Test struct{ Hooks []string }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

}

func TestSingleOwnerParserAndYAMLImports(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, architecture.Family, "single-owner-parser-and-yaml-imports"))

	t.Run("the syntax package owns the parser", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/syntax/parse.go": `package syntax
import (
	_ "github.com/odvcencio/gotreesitter"
	_ "github.com/odvcencio/gotreesitter/grammars/runtime"
)
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})
	t.Run("the parser owner cannot import stock grammars", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/syntax/parse.go": "package syntax\nimport _ `github.com/odvcencio/gotreesitter/grammars`\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
	t.Run("the resolver sees no parser node", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/syntax/resolve/resolve.go": "package resolve\n\nimport _ \"github.com/odvcencio/gotreesitter/grammars/runtime\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
	t.Run("allowed owners pass including docload and an exempt file", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/docload/load.go":       "package docload\n\nimport _ \"go.yaml.in/yaml/v4\"\n",
			"internal/graph/custom_parse.go": "package graph\n\nimport _ \"github.com/odvcencio/gotreesitter\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		allowed := rule
		allowed.Exempt = []invariants.Exemption{
			{Call: "import_ownership", Finding: "competing_yaml", Key: "internal/docload/load.go:yaml:go.yaml.in/yaml/v4", Reason: "permanent: Shared document decoder."},
			{Call: "import_ownership", Finding: "unexpected_parser", Key: "internal/graph/custom_parse.go:treesitter:github.com/odvcencio/gotreesitter", Reason: "permanent: Synthetic exempt parser fixture."},
		}
		snibtest.Expect(t, invariants.Evaluate(c, allowed), snibtest.Passes, 0)
	})

	t.Run("independent decoders in former owner packages fail", func(t *testing.T) {
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/query/alt.go": "package query\nimport _ \"go.yaml.in/yaml/v4\"\n",
			"internal/graph/alt.go": "package graph\nimport _ \"github.com/odvcencio/gotreesitter\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 2)
		snibtest.ExpectSite(t, res.Violations, "internal/query/alt.go", 2, 8, invariants.ID{Call: "import_ownership", Finding: "competing_yaml", Key: "internal/query/alt.go:yaml:go.yaml.in/yaml/v4"})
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/alt_yaml.go", 3, 8, invariants.ID{Call: "import_ownership", Finding: "competing_yaml", Key: "internal/engine/alt_yaml.go:yaml:go.yaml.in/yaml/v4"})
	})

	t.Run("competing tree-sitter parser import in engine fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/engine/alt_parse.go": "package engine\n\nimport _ \"github.com/odvcencio/gotreesitter\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
}
