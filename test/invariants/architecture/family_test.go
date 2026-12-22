package architecture_test

import (
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/architecture"
)

var cleanArchTree = map[string]string{
	"main.go":                 "package main\n\nfunc main() {}\n",
	"internal/graph/model.go": "package graph\n\ntype Check struct{}\n",
	"internal/query/plan.go":  "package query\n\ntype Plan struct{}\n",
	"internal/engine/scan.go": "package engine\n\nfunc Scan() {}\n",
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

	t.Run("allowed owners pass including docload and graph subpackage", func(t *testing.T) {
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
			{Key: "internal/graph/settlement/go_settlement.go:treesitter:github.com/tree-sitter/go-tree-sitter", Reason: "permanent: Go settlement examines syntax nodes."},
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
