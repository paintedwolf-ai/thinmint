package surfaces_test

import (
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/surfaces"
)

var cleanSurfaceTree = map[string]string{
	"internal/graph/frameworks/f.go": "package frameworks\n\nfunc Builtin() {}\n",
}

func TestFrameworkTablesBindRegisteredSurfaces(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, surfaces.Family, "framework-tables-bind-registered-surfaces"))
	c := snibtest.Fixture(t, invariants.Layout, "", cleanSurfaceTree)
	defer c.Close()
	snibtest.Expect(t, invariants.Evaluate(c, rule), snibtest.Passes, 0)
}

func TestUnregisteredSurfaceViolates(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, surfaces.Family, "framework-tables-bind-registered-surfaces"))
	c := snibtest.Fixture(t, invariants.Layout, "", cleanSurfaceTree)
	defer c.Close()
	table := &frameworks.Table{Framework: "pytest", Surfaces: []string{"unknown"}, Bindings: []frameworks.Binding{{Kind: "import", Value: "pytest"}}}
	invariants.Part(c, "framework tables", func() (*frameworks.Set, error) { return &frameworks.Set{Tables: []*frameworks.Table{table}}, nil })
	invariants.Part(c, "language surfaces", func() ([]graph.SurfaceInfo, error) { return []graph.SurfaceInfo{{Name: "py"}}, nil })
	result := invariants.Evaluate(c, rule)
	snibtest.Expect(t, result, snibtest.Violates, 1)
	snibtest.ExpectSite(t, result.Violations, "internal/graph/frameworks/f.go", 3, "pytest:unknown")
}
