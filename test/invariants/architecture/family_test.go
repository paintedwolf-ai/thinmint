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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/special.go", 3, 45, invariants.ID{Call: "detector_ids", Finding: "rule_id_literal", Key: "internal/engine/special.go:special:T900"})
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

	t.Run("named constant concat and prefix fail while dynamic filter passes", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/engine/named_concat.go": "package engine\n\nconst pfx = \"T\"\n\nfunc specialConcat(id string) bool { return id == pfx+\"900\" }\n",
			"internal/engine/named_prefix.go": "package engine\n\nimport \"strings\"\n\nconst pfx90 = \"T90\"\n\nfunc specialPrefix(id string) bool { return strings.HasPrefix(id, pfx90) }\n",
			"internal/engine/dot_prefix.go":   "package engine\n\nimport . \"strings\"\n\nfunc dotPrefix(id string) bool { return HasPrefix(id, pfx90) }\n",
			"internal/engine/local_prefix.go": "package engine\n\ntype localMatcher struct{}\n\nfunc (localMatcher) HasPrefix(a, b string) bool { return false }\n\nfunc unrelatedPrefix(id string) bool { return (localMatcher{}).HasPrefix(id, pfx90) }\n",
			"internal/engine/filter.go":       "package engine\n\nfunc matchesFilter(id, userFilter string) bool { return userFilter == \"\" || id == userFilter }\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 3)
		snibtest.ExpectSite(t, res.Violations, "internal/engine/named_concat.go", 5, 51, invariants.ID{Call: "detector_ids", Finding: "rule_id_concat", Key: "internal/engine/named_concat.go:specialConcat:T900"})
		snibtest.ExpectSite(t, res.Violations, "internal/engine/named_prefix.go", 7, 45, invariants.ID{Call: "detector_ids", Finding: "rule_id_prefix", Key: "internal/engine/named_prefix.go:specialPrefix:T90"})
		snibtest.ExpectSite(t, res.Violations, "internal/engine/dot_prefix.go", 5, 41, invariants.ID{Call: "detector_ids", Finding: "rule_id_prefix", Key: "internal/engine/dot_prefix.go:dotPrefix:T90"})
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
type Check struct{ Fatal bool; Binding BindingMatch; SameType bool }
type Test struct{ Name string }
type Path struct{ Unknown bool }
type BindingMatch uint8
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
		snibtest.ExpectSite(t, res.Violations, "main.go", 5, 43, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "main.go:buildAlt:query.Registry"})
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
		snibtest.ExpectSite(t, res.Violations, "internal/engine/alt.go", 3, 42, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "internal/engine/alt.go:alternate:query.Registry"})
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

	t.Run("zero-value var query.Registry fails while initialized var passes", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(typedBase, map[string]string{
			"main.go": `package main

import (
	"example.com/fixture/internal/engine"
	"example.com/fixture/internal/query"
)

func bad()  { var r query.Registry; _ = r }
func good() { var r = engine.Registry(); _ = r }
func main() { bad(); good() }
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "main.go", 8, 19, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "main.go:bad:query.Registry"})
	})

	t.Run("named-result field initialization fails while forwarding, alias, and struct storage pass", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(typedBase, map[string]string{
			"main.go": `package main

import (
	"example.com/fixture/internal/engine"
	"example.com/fixture/internal/query"
)

type regAlias = query.Registry
type holder struct{ reg query.Registry }

func buildNamed() (r query.Registry) {
	r.Facts = map[string][]string{"k": nil}
	return
}

func buildNamedAlias() (r regAlias) {
	r.Facts = map[string][]string{"k": nil}
	return
}

func passThroughNamed(in query.Registry) (out query.Registry) {
	out = in
	return
}

func passThroughAlias(in regAlias) (out regAlias) {
	out = in
	return
}

func storeInStruct() holder {
	var h holder
	h.reg = engine.Registry()
	return h
}

func main() {
	r := engine.Registry()
	_ = passThroughNamed(r)
	_ = passThroughAlias(r)
	_ = storeInStruct()
	_ = buildNamed()
	_ = buildNamedAlias()
}
`,
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 2)
		snibtest.ExpectSite(t, res.Violations, "main.go", 12, 2, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "main.go:buildNamed:query.Registry"})
		snibtest.ExpectSite(t, res.Violations, "main.go", 17, 2, invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: "main.go:buildNamedAlias:query.Registry"})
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
