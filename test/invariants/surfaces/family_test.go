package surfaces_test

import (
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/surfaces"
)

func cleanSurfaceTree() map[string]string {
	md := graph.CapabilityMatrixMarkdown(frameworks.Builtin())
	return map[string]string{
		"internal/graph/capabilities.go":            "package graph\n\nfunc Capabilities() {}\nfunc SurfacesWith() {}\nfunc CapabilityMatrixMarkdown() {}\nfunc EvaluateConformance() {}\n",
		"internal/graph/conformance/conformance.go": "package conformance\n\nfunc Run() {}\n",
		"internal/graph/frameworks/f.go":            "package frameworks\n\nfunc Builtin() {}\n",
		"docs/analysis.md": "# Analysis\n\n<!-- BEGIN GENERATED: thinmint languages --format markdown -->\n" +
			md +
			"\n<!-- END GENERATED: thinmint languages --format markdown -->\n",
	}
}

func TestEveryCellIsSupportedOrReasoned(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, surfaces.Family, "every-cell-is-supported-or-reasoned"))
	c := snibtest.Fixture(t, invariants.Layout, "", cleanSurfaceTree())
	defer c.Close()
	snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)

	t.Run("all-unsupported matrix fails even when every cell has a reason", func(t *testing.T) {
		t.Parallel()
		mat := graph.CapabilityMatrix{
			Capabilities: []graph.CapabilityInfo{{ID: "checks", Description: "Checks"}},
			Surfaces: []graph.SurfaceInfo{{
				Name:             "py",
				Extensions:       []string{".py"},
				DefaultFramework: "pytest",
				Capabilities: map[string]graph.CapabilityStatus{
					"checks": {Supported: false, Reason: "disabled"},
				},
			}},
		}
		errs := surfaces.CheckCapabilityMatrix(mat)
		if len(errs) != 2 {
			t.Fatalf("expected 2 errors (zero supported on surface and capability), got %v", errs)
		}
	})
}

func TestCapabilitiesDerivedFromConformance(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, surfaces.Family, "capabilities-derived-from-conformance"))
	c := snibtest.Fixture(t, invariants.Layout, "", cleanSurfaceTree())
	defer c.Close()
	snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
}

func TestAnalysisDocMatchesMatrix(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, surfaces.Family, "analysis-doc-matches-matrix"))

	t.Run("matching doc passes", func(t *testing.T) {
		t.Parallel()
		c := snibtest.Fixture(t, invariants.Layout, "", cleanSurfaceTree())
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
	})

	t.Run("stale doc fails", func(t *testing.T) {
		t.Parallel()
		files := snibtest.With(cleanSurfaceTree(), map[string]string{
			"docs/analysis.md": "# Analysis\n\n<!-- BEGIN GENERATED: thinmint languages --format markdown -->\n| stale |\n<!-- END GENERATED: thinmint languages --format markdown -->\n",
		})
		c := snibtest.Fixture(t, invariants.Layout, "", files)
		defer c.Close()
		snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Violates, 1)
	})
}

func TestFrameworkTablesBindRegisteredSurfaces(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, surfaces.Family, "framework-tables-bind-registered-surfaces"))
	c := snibtest.Fixture(t, invariants.Layout, "", cleanSurfaceTree())
	defer c.Close()
	snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
}
