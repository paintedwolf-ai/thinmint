package surfaces_test

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/conformance"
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
		mat := invariants.Matrix{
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
		result := invariants.Evaluate(c, rule)
		snibtest.Expect(t, result, snibtest.Violates, 1)
		snibtest.ExpectSite(t, result.Violations, "docs/analysis.md", 3, "languages")
	})
}

func TestFrameworkTablesBindRegisteredSurfaces(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, surfaces.Family, "framework-tables-bind-registered-surfaces"))
	c := snibtest.Fixture(t, invariants.Layout, "", cleanSurfaceTree())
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

func TestSurfaceViolations(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, file, key string }{
		{"every-cell-is-supported-or-reasoned", "internal/graph/capabilities.go", "py:framework"},
		{"framework-tables-bind-registered-surfaces", "internal/graph/frameworks/f.go", "pytest:unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := snibtest.Bare(snibtest.Rule(t, surfaces.Family, tc.name))
			for _, want := range []snibtest.Outcome{snibtest.Passes, snibtest.Violates} {
				c := snibtest.Fixture(t, invariants.Layout, "", cleanSurfaceTree())
				defer c.Close()
				surface := graph.SurfaceInfo{Name: "py", Extensions: []string{".py"}, DefaultFramework: "pytest", Capabilities: map[string]graph.CapabilityStatus{"checks": {Supported: true}}}
				table := &frameworks.Table{Framework: "pytest", Surfaces: []string{"py"}, Bindings: []frameworks.Binding{{Kind: "import", Value: "pytest"}}}
				if want == snibtest.Violates {
					switch tc.name {
					case "every-cell-is-supported-or-reasoned":
						surface.DefaultFramework = ""
					case "framework-tables-bind-registered-surfaces":
						table.Surfaces = []string{"unknown"}
					}
				}
				mat := invariants.Matrix{Surfaces: []graph.SurfaceInfo{surface}, Capabilities: []graph.CapabilityInfo{{ID: "checks"}}}
				invariants.Part(c, "capability matrix", func() (invariants.Matrix, error) { return mat, nil })
				invariants.Part(c, "framework tables", func() (*frameworks.Set, error) { return &frameworks.Set{Tables: []*frameworks.Table{table}}, nil })
				result := invariants.Evaluate(c, rule)
				snibtest.Expect(t, result, want, 1)
				if want == snibtest.Violates {
					snibtest.ExpectSite(t, result.Violations, tc.file, 3, tc.key)
				}
			}
		})
	}
}

func TestConformanceRequiresBothCells(t *testing.T) {
	t.Parallel()
	rule := snibtest.Bare(snibtest.Rule(t, surfaces.Family, "capabilities-derived-from-conformance"))
	for _, tc := range []struct {
		name               string
		declared, measured bool
		want               snibtest.Outcome
	}{
		{"matching zero values", true, true, snibtest.Passes},
		{"no declaration", false, true, snibtest.Violates},
		{"no measurement", true, false, snibtest.Violates},
		{"both missing", false, false, snibtest.Violates},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := snibtest.Fixture(t, invariants.Layout, "", cleanSurfaceTree())
			defer c.Close()
			invariants.Part(c, "conformance", func() (conformance.Report, error) {
				cells := map[string]graph.CapabilityStatus{"control": {Supported: true}}
				if tc.declared {
					cells["checks"] = graph.CapabilityStatus{}
				}
				rep := conformance.Report{
					Surfaces:     []graph.SurfaceInfo{{Name: "py", Capabilities: cells}},
					Capabilities: []graph.CapabilityInfo{{ID: "checks"}, {ID: "control"}},
					Results:      []graph.ConformanceResult{{Surface: "py", Capability: "control", Status: graph.CapabilityStatus{Supported: true}}},
				}
				if tc.measured {
					rep.Results = append(rep.Results, graph.ConformanceResult{Surface: "py", Capability: "checks"})
				}
				return rep, nil
			})
			res := invariants.Evaluate(c, rule)
			snibtest.Expect(t, res, tc.want, 1)
			if tc.want == snibtest.Violates {
				snibtest.ExpectSite(t, res.Violations, "internal/graph/conformance/conformance.go", 3, "py:checks")
			}
		})
	}
}
