package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// TestScopedStateDoesNotPoisonCallableProvenance verifies that scoped environment
// state (monkeypatch.delenv/setenv, t.Setenv) does not mark subsequent calls as
// potentially replaced by a double, while true callable replacement (monkeypatch.setattr)
// still preserves uncertainty.
func TestScopedStateDoesNotPoisonCallableProvenance(t *testing.T) {
	t.Run("python_t408_and_controls", func(t *testing.T) {
		files := map[string]string{
			"prod.py": `class Style:
    def __init__(self, bold=False, color=None):
        self.bold = bold
        self.color = color

class Console:
    def get_style(self, name, default=None):
        return Style(bold=True, color=default)

def lookup_style(name):
    return name
`,
			"conftest.py": `import pytest

@pytest.fixture(autouse=True)
def reset_color_envvars(monkeypatch):
    monkeypatch.delenv("FORCE_COLOR", raising=False)
    monkeypatch.delenv("NO_COLOR", raising=False)
`,
			"test_console.py": `import pytest
from unittest.mock import MagicMock
from prod import Console, Style, lookup_style

class LocalStyle:
    def __init__(self, bold=False):
        self.bold = bold

def local_style():
    return LocalStyle(bold=True)

def test_discarded_production_comparison():
    console = Console()
    console.get_style("repr.brace") == Style(bold=True)

def test_discarded_production_comparison_default():
    console = Console()
    console.get_style("foobar", default="red") == Style(color="red")

def test_asserted_production_comparison_clears():
    console = Console()
    assert console.get_style("repr.brace") == Style(bold=True)

def test_expected_exception_clears():
    console = Console()
    with pytest.raises(ValueError):
        console.get_style("missing") == Style(bold=True)

def test_non_production_comparison_clears():
    local_style() == LocalStyle(bold=True)

def test_bare_mock_reset_clears():
    m = MagicMock()
    m.reset_mock()
    m.return_value = "ok"
    assert m() == "ok"
    m.assert_called_once()

def test_true_setattr_replacement_withholds(monkeypatch):
    import prod
    monkeypatch.setattr(prod, dynamic_attr(), lambda name: "bold")
    lookup_style("repr.brace") == "bold"

def test_mapping_setitem_replacement_withholds(monkeypatch):
    import prod
    monkeypatch.setitem(prod.__dict__, "lookup_style", lambda name: "bold")
    prod.lookup_style("repr.brace") == "bold"

def test_patch_dict_replacement_withholds():
    from unittest import mock
    import prod
    with mock.patch.dict(prod.__dict__, {"lookup_style": lambda name: "bold"}):
        prod.lookup_style("repr.brace") == "bold"
`,
		}
		scanRevisions(t, files, files)
		plan := bundledPlanForTests(t)
		rep, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
		if err != nil {
			t.Fatalf("engine.Scan: %v", err)
		}

		for _, name := range []string{
			"test_discarded_production_comparison",
			"test_discarded_production_comparison_default",
		} {
			if !hasRuleForTest(*rep, "T408", name) {
				t.Errorf("%s: expected T408 under autouse monkeypatch.delenv, got findings=%+v", name, findingsForTest(rep, name))
			}
		}

		for _, name := range []string{
			"test_asserted_production_comparison_clears",
			"test_expected_exception_clears",
			"test_non_production_comparison_clears",
			"test_bare_mock_reset_clears",
			"test_true_setattr_replacement_withholds",
			"test_mapping_setitem_replacement_withholds",
			"test_patch_dict_replacement_withholds",
		} {
			if hasRuleForTest(*rep, "T408", name) {
				t.Errorf("%s: unexpected T408, got findings=%+v", name, findingsForTest(rep, name))
			}
		}

		// Verify true callable replacement and mapping mutations withhold due to
		// uncertainty tied to the affected call (not a silent clear).
		for _, tc := range []struct {
			test string
			call string
			line int
		}{
			{"test_true_setattr_replacement_withholds", "lookup_style", 42},
			{"test_mapping_setitem_replacement_withholds", "prod.lookup_style", 47},
			{"test_patch_dict_replacement_withholds", "prod.lookup_style", 53},
		} {
			why, err := engine.ExplainRule(plan, engine.Options{}, "T408", "test_console.py::"+tc.test)
			if err != nil {
				t.Fatalf("ExplainRule(T408, %s): %v", tc.test, err)
			}
			if len(why.Bindings) > 0 && !slices.ContainsFunc(why.Bindings, func(b engine.WhyNotBinding) bool { return b.Truth == query.Unknown }) {
				t.Errorf("%s: expected T408 unknown binding, got %+v", tc.test, why.Bindings)
			}
			if !slices.ContainsFunc(why.Unknowns, func(u engine.UnknownEntry) bool {
				return u.Reason == "a double may answer this call" && u.Call == tc.call && u.Span.Line == tc.line
			}) {
				t.Errorf("%s: expected double-replacement unknown on %s:%d, got unknowns=%+v", tc.test, tc.call, tc.line, why.Unknowns)
			}
		}
	})

	t.Run("iterator_input_after_scoped_mutation", func(t *testing.T) {
		const file = "test_render.py"
		for _, tc := range []struct {
			name, setup         string
			kind                graph.IteratorKind
			replaced, uncertain bool
		}{
			{"environment", "pass", graph.IteratorShortest, false, false},
			{"strict", "pass", graph.IteratorStrictZip, false, false},
			{"binding", `monkeypatch.setattr(prod, "render", lambda x: [x])`, graph.IteratorShortest, true, false},
			{"dynamic", `monkeypatch.setattr(prod, os.getenv("ATTR"), lambda x: [x])`, graph.IteratorShortest, false, true},
			{"mapping", `monkeypatch.setitem(prod.__dict__, "render", lambda x: [x])`, graph.IteratorShortest, false, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				option := ""
				if tc.kind == graph.IteratorStrictZip {
					option = ", strict=True"
				}
				files := map[string]string{
					"prod.py": "def render(x):\n    return [x, x+1]\n",
					"conftest.py": `import pytest
@pytest.fixture(autouse=True)
def reset_env(monkeypatch):
    monkeypatch.delenv("FORCE_COLOR", raising=False)
`,
					file: `import os, prod
def test_render(monkeypatch):
    ` + tc.setup + `
    items = prod.render(1)
    for got, want in zip(items, [1, 2]` + option + `):
        assert got == want
`,
				}
				idx := index.New(map[string]bool{file: true}, frameworks.Builtin())
				for path, src := range files {
					if err := idx.Add(path, []byte(src)); err != nil {
						t.Fatal(err)
					}
				}
				tests, readErr := idx.Open().Tests(file, graph.FileLimit)
				if readErr != nil {
					t.Fatal(readErr)
				}
				if len(tests) != 1 || len(tests[0].Loops) != 1 || len(tests[0].Loops[0].Checks) != 1 {
					t.Fatalf("missing loop check in %v", tests)
				}
				gt := tests[0]
				guard := gt.Loops[0].Guard
				if guard == nil || guard.IterKind != tc.kind || len(guard.IterSources()) != 2 {
					t.Fatalf("iterator: %+v", guard)
				}
				if !slices.ContainsFunc(gt.Operations, func(op *graph.Operation) bool {
					return op.Path == "conftest.py" && op.Name == "monkeypatch.delenv"
				}) {
					t.Fatal("environment fixture did not run")
				}
				var render *graph.Operation
				for _, op := range gt.Operations {
					if op.Name == "prod.render" {
						render = op
					}
				}
				if render == nil || render.Line != 4 || len(render.Results) == 0 {
					t.Fatalf("render call: %+v", render)
				}
				if used := graph.ValueDependsOn(guard.IterSources()[0], render.Results[0]); used == tc.replaced {
					t.Fatalf("uses original result=%v, want replaced=%v", used, tc.replaced)
				}
				replaced := slices.ContainsFunc(gt.Operations, func(op *graph.Operation) bool {
					return op.Replacement != nil && slices.Contains(op.Replacement.Answered, render)
				})
				uncertain := slices.ContainsFunc(gt.Unknowns, func(u *graph.Unknown) bool { return u.Call == render })
				if replaced != tc.replaced || uncertain != tc.uncertain || (!replaced && !uncertain && !render.Production) {
					t.Fatalf("production=%v replaced=%v uncertain=%v", render.Production, replaced, uncertain)
				}
			})
		}
	})

	t.Run("go_t_setenv_preserves_production_provenance", func(t *testing.T) {
		files := map[string]string{
			"go.mod":  "module example.test/env\n",
			"prod.go": "package env\n\nfunc label(s string) string { return s }\n",
			"env_test.go": `package env

import (
	"strings"
	"testing"
)

func TestDiscardedUnderSetenv(t *testing.T) {
	t.Setenv("MODE", "test")
	strings.EqualFold(label("ok"), "ok")
}

func TestAssertedUnderSetenvClears(t *testing.T) {
	t.Setenv("MODE", "test")
	if !strings.EqualFold(label("ok"), "ok") {
		t.Fatal("mismatch")
	}
}
`,
		}
		scanRevisions(t, files, files)
		plan := bundledPlanForTests(t)
		rep, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
		if err != nil {
			t.Fatalf("engine.Scan: %v", err)
		}
		if !hasRuleForTest(*rep, "T408", "TestDiscardedUnderSetenv") {
			t.Errorf("TestDiscardedUnderSetenv: expected T408 under t.Setenv, got %+v", findingsForTest(rep, "TestDiscardedUnderSetenv"))
		}
		if hasRuleForTest(*rep, "T408", "TestAssertedUnderSetenvClears") {
			t.Errorf("TestAssertedUnderSetenvClears: unexpected T408, got %+v", findingsForTest(rep, "TestAssertedUnderSetenvClears"))
		}
	})
}
