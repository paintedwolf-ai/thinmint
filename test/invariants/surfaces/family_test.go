package surfaces_test

import (
	"strings"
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

func TestConformanceRejectsSwappedAndDroppedOperands(t *testing.T) {
	t.Parallel()
	fw := frameworks.Builtin()

	// Python allclose: valid order passes; swapped actual/expected fails.
	pyCtrl := "def test_exact():\n    assert f(1) == 3\n"
	if st := graph.EvaluateConformanceCell("tolerances", graph.ConformanceCell{
		Path:     "test_tol.py",
		Positive: "from numpy.testing import assert_allclose\ndef test_near():\n    assert_allclose(f(1), 3.0)\n",
		Control:  pyCtrl,
	}, fw); !st.Supported {
		t.Fatalf("expected valid Python allclose to pass, got %+v", st)
	}
	if st := graph.EvaluateConformanceCell("tolerances", graph.ConformanceCell{
		Path:     "test_tol.py",
		Positive: "from numpy.testing import assert_allclose\ndef test_near():\n    assert_allclose(3.0, f(1))\n",
		Control:  pyCtrl,
	}, fw); st.Supported {
		t.Fatalf("swapped Python allclose operands must fail conformance, got %+v", st)
	}

	// Go InDelta: valid 0.1 delta passes; wrong delta, dropped delta, and swapped operands fail.
	goCtrl := "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestExact(t *testing.T) {\n\tassert.Equal(t, 3, f(1))\n}\n"
	if st := graph.EvaluateConformanceCell("tolerances", graph.ConformanceCell{
		Path:     "tol_test.go",
		Positive: "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestNear(t *testing.T) {\n\tassert.InDelta(t, 3.0, f(1), 0.1)\n}\n",
		Control:  goCtrl,
	}, fw); !st.Supported {
		t.Fatalf("expected valid Go InDelta to pass, got %+v", st)
	}
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"wrong_delta", "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestNear(t *testing.T) {\n\tassert.InDelta(t, 3.0, f(1), 0.5)\n}\n"},
		{"dropped_delta", "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestNear(t *testing.T) {\n\tassert.InDelta(t, 3.0, f(1))\n}\n"},
		{"swapped_operands", "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestNear(t *testing.T) {\n\tassert.InDelta(t, f(1), 3.0, 0.1)\n}\n"},
	} {
		if st := graph.EvaluateConformanceCell("tolerances", graph.ConformanceCell{
			Path:     "tol_test.go",
			Positive: tc.src,
			Control:  goCtrl,
		}, fw); st.Supported {
			t.Fatalf("Go InDelta %s must fail conformance, got %+v", tc.name, st)
		}
	}

	// The registered cell of each surface stops passing when its operands or
	// tolerance change position, or when the tolerance disappears.
	cells := graph.ConformanceFixtures(fw)
	for surface, swaps := range map[string][]string{
		"java":  {"f(1), 3.0, 0.1", "3.0, 0.1, f(1)", "3.0, f(1)"},
		"kt":    {"f(1), 3.0, absoluteTolerance = 0.1", "3.0, f(1), absoluteTolerance = 0.5", "3.0, f(1)"},
		"cs":    {"f(1), 3.0, 0.1", "3.0, 0.1, f(1)", "3.0, f(1)", "3.0, f(1), 1"},
		"swift": {"3.0, f(1), accuracy: 0.1", "f(1), 0.1, accuracy: 3.0", "f(1), 3.0"},
	} {
		cell := cells[graph.ConformanceKey{Capability: "tolerances", Surface: surface}]
		if st := graph.EvaluateConformanceCell("tolerances", cell, fw); !st.Supported {
			t.Errorf("%s tolerance cell: %+v", surface, st)
		}
		valid := map[string]string{"java": "3.0, f(1), 0.1", "kt": "3.0, f(1), absoluteTolerance = 0.1", "cs": "3.0, f(1), 0.1", "swift": "f(1), 3.0, accuracy: 0.1"}[surface]
		if !strings.Contains(cell.Positive, valid) {
			t.Fatalf("%s tolerance cell does not call an assertion with %q", surface, valid)
		}
		for _, args := range swaps {
			broken := cell
			broken.Positive = strings.Replace(cell.Positive, valid, args, 1)
			if st := graph.EvaluateConformanceCell("tolerances", broken, fw); st.Supported {
				t.Errorf("%s tolerance cell accepts (%s)", surface, args)
			}
		}
	}

	// Checks operand order: actual == expected passes; swapped expected == actual fails.
	if st := graph.EvaluateConformanceCell("checks", graph.ConformanceCell{
		Path:     "test_chk.py",
		Positive: "def test_swapped():\n    assert 3 == f(1)\n",
		Control:  "def test_ctrl():\n    unknown_helper(f(1))\n",
	}, fw); st.Supported {
		t.Fatalf("swapped checks operands (3 == f(1)) must fail conformance, got %+v", st)
	}
}

func TestUnregisteredSurfaceViolates(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, surfaces.Family, "framework-tables-bind-registered-surfaces"))
	c := snibtest.Fixture(t, invariants.Layout, "", cleanSurfaceTree)
	defer c.Close()
	table := &frameworks.Table{Framework: "pytest", Surfaces: []string{"unknown"}, Bindings: []frameworks.Binding{{Kind: "import", Value: "pytest"}}}
	invariants.Part(c, "framework tables", func() (*frameworks.Set, error) { return &frameworks.Set{Tables: []*frameworks.Table{table}}, nil })
	invariants.Part(c, "capability matrix", func() (invariants.Matrix, error) {
		return invariants.Matrix{Surfaces: []graph.SurfaceInfo{{Name: "py"}}}, nil
	})
	result := invariants.Evaluate(c, rule)
	snibtest.Expect(t, result, snibtest.Violates, 1)
	snibtest.ExpectSite(t, result.Violations, "internal/graph/frameworks/f.go", 3, "pytest:unknown")
}
