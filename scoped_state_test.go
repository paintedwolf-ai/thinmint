package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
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

	t.Run("python_t638_under_delenv_vs_setattr", func(t *testing.T) {
		files := map[string]string{
			"prod.py": `def render(x):
    return [x, x + 1]
`,
			"conftest.py": `import pytest

@pytest.fixture(autouse=True)
def reset_env(monkeypatch):
    monkeypatch.delenv("FORCE_COLOR", raising=False)
`,
			"test_zip_env.py": `from prod import render

def test_zip_truncating_under_delenv():
    items = render(1)
    for got, want in zip(items, [1, 2]):
        assert got == want

def test_zip_strict_under_delenv_clears():
    items = render(1)
    for got, want in zip(items, [1, 2], strict=True):
        assert got == want

def test_zip_under_resolved_setattr_clears(monkeypatch):
    import prod
    monkeypatch.setattr(prod, "render", lambda x: [x, x + 1])
    items = prod.render(1)
    for got, want in zip(items, [1, 2]):
        assert got == want

def test_zip_under_unresolved_setattr_withholds(monkeypatch):
    import prod
    monkeypatch.setattr(prod, dynamic_attr(), lambda x: [x, x + 1])
    items = prod.render(1)
    for got, want in zip(items, [1, 2]):
        assert got == want

def test_zip_under_setitem_withholds(monkeypatch):
    import prod
    monkeypatch.setitem(prod.__dict__, "render", lambda x: [x, x + 1])
    items = prod.render(1)
    for got, want in zip(items, [1, 2]):
        assert got == want
`,
		}
		scanRevisions(t, files, files)
		plan := bundledPlanForTests(t)
		rep, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
		if err != nil {
			t.Fatalf("engine.Scan: %v", err)
		}

		if !hasRuleForTest(*rep, "T638", "test_zip_truncating_under_delenv") {
			t.Errorf("test_zip_truncating_under_delenv: expected T638 under autouse monkeypatch.delenv, got %+v", findingsForTest(rep, "test_zip_truncating_under_delenv"))
		}
		if hasRuleForTest(*rep, "T638", "test_zip_strict_under_delenv_clears") {
			t.Errorf("test_zip_strict_under_delenv_clears: unexpected T638, got %+v", findingsForTest(rep, "test_zip_strict_under_delenv_clears"))
		}
		if hasRuleForTest(*rep, "T638", "test_zip_under_resolved_setattr_clears") {
			t.Errorf("test_zip_under_resolved_setattr_clears: unexpected T638 under resolved monkeypatch.setattr, got %+v", findingsForTest(rep, "test_zip_under_resolved_setattr_clears"))
		}
		for _, tc := range []struct {
			test string
			line int
		}{
			{"test_zip_under_unresolved_setattr_withholds", 23},
			{"test_zip_under_setitem_withholds", 30},
		} {
			if hasRuleForTest(*rep, "T638", tc.test) {
				t.Errorf("%s: unexpected T638, got %+v", tc.test, findingsForTest(rep, tc.test))
			}
			why, err := engine.ExplainRule(plan, engine.Options{}, "T638", "test_zip_env.py::"+tc.test)
			if err != nil {
				t.Fatalf("ExplainRule(T638, %s): %v", tc.test, err)
			}
			if !slices.ContainsFunc(why.Unknowns, func(u engine.UnknownEntry) bool {
				return u.Reason == "a double may answer this call" && u.Call == "prod.render" && u.Span.Line == tc.line
			}) {
				t.Errorf("%s: expected replacement uncertainty on prod.render:%d, got unknowns=%+v", tc.test, tc.line, why.Unknowns)
			}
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
