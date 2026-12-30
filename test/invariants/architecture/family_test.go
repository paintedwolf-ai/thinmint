package architecture

import (
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

var cleanArchTree = map[string]string{
	"go.mod":                   "module example.com/fixture\n\ngo 1.26.12\n",
	"internal/docload/load.go": "package docload\n",
	"internal/syntax/parse.go": "package syntax\n",
	"internal/core/scan.go":    "package core\n",
}

func TestSingleOwnerParserAndYAMLImports(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, Family, "single-owner-parser-and-yaml-imports"))

	t.Run("clean tree passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanArchTree)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})
	t.Run("grammar runtime in syntax passes", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/syntax/parse.go": "package syntax\nimport _ \"github.com/odvcencio/gotreesitter/grammars/runtime\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})
	t.Run("grammar runtime subpackage in syntax fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/syntax/parse.go": "package syntax\nimport _ \"github.com/odvcencio/gotreesitter/grammars/runtime/sub\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
	t.Run("grammar runtime outside syntax fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/core/alt_runtime.go": "package core\n\nimport _ \"github.com/odvcencio/gotreesitter/grammars/runtime\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
	t.Run("stock grammar bundle in syntax fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/syntax/parse.go": "package syntax\nimport _ `github.com/odvcencio/gotreesitter/grammars`\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
	t.Run("competing YAML decoder in core fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/core/alt_yaml.go": "package core\n\nimport _ \"go.yaml.in/yaml/v4\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		res := invariants.Evaluate(c, rule)
		snibtest.Expect(t, res, snibtest.Violates, 1)
		snibtest.ExpectSite(t, res.Violations, "internal/core/alt_yaml.go", 3, 8, invariants.ID{Call: "import_ownership", Finding: "competing_yaml", Key: "internal/core/alt_yaml.go:yaml:go.yaml.in/yaml/v4"})
	})
	t.Run("competing tree-sitter parser import in core fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanArchTree, map[string]string{
			"internal/core/alt_parse.go": "package core\n\nimport _ \"github.com/odvcencio/gotreesitter\"\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
}
