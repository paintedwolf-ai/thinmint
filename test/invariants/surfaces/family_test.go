package surfaces_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/surfaces"
)

var cleanSurfaceTree = map[string]string{
	"internal/frameworks/f.go": "package frameworks\n\nfunc Builtin() {}\n",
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
	dir := t.TempDir()
	checksDir := filepath.Join(dir, "checks")
	if err := os.MkdirAll(checksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "lifecycle"), 0o755); err != nil {
		t.Fatal(err)
	}
	table := "framework: pytest\nsurfaces: [py]\nbind:\n  - {import: pytest}\nnames:\n  fail: {effect: failure}\n"
	if err := os.WriteFile(filepath.Join(checksDir, "pytest.yaml"), []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := frameworks.Load(dir)
	if err != nil {
		t.Fatalf("frameworks.Load: %v", err)
	}
	invariants.Part(c, "framework tables", func() (*frameworks.Set, error) { return set, nil })
	invariants.Part(c, "language surfaces", func() ([]string, error) { return []string{"go"}, nil })
	result := invariants.Evaluate(c, rule)
	snibtest.Expect(t, result, snibtest.Violates, 1)
	snibtest.ExpectSite(t, result.Violations, "internal/frameworks/f.go", 3, 1, invariants.ID{Call: "surface_bindings", Finding: "unregistered_surface", Key: "pytest:py"})
}
