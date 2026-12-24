package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// TestAttributeAssignmentT406Controls verifies that assigning into an
// externally owned attribute or a property/descriptor attribute does not claim
// provable alias identity (T406), while genuine local binding aliases still
// fire T406.
func TestAttributeAssignmentT406Controls(t *testing.T) {
	t.Run("python_external_and_property_controls", func(t *testing.T) {
		files := map[string]string{
			"prod.py": `class DocBox:
    def __init__(self):
        self._doc = "orig"

    @property
    def doc(self):
        return self._doc

    @doc.setter
    def doc(self, value):
        self._doc = value.strip()

class CustomSetattr:
    def __setattr__(self, name, value):
        object.__setattr__(self, name, str(value))

def normalize_attr(self, name, value):
    object.__setattr__(self, name, str(value))

class AssignedSetattr:
    __setattr__ = normalize_attr

class Descriptor:
    def __get__(self, obj, objtype=None):
        return obj._val
    def __set__(self, obj, value):
        obj._val = value.strip()

class DescriptorBox:
    doc = Descriptor()

def decorate(cls):
    return cls

@decorate
class DecoratedBox:
    pass

class PlainBox:
    pass
`,
			"test_attr_alias.py": `import ext_pkg
from prod import DocBox, CustomSetattr, AssignedSetattr, DescriptorBox, DecoratedBox, PlainBox

def test_external_attribute_setter_withholds():
    new_doc = "new docs"
    ext_pkg.add.__doc__ = new_doc
    assert ext_pkg.add.__doc__ == new_doc

def test_property_setter_withholds():
    box = DocBox()
    new_doc = "new docs"
    box.doc = new_doc
    assert box.doc == new_doc

def test_custom_setattr_withholds():
    box = CustomSetattr()
    new_doc = "new docs"
    box.doc = new_doc
    assert box.doc == new_doc

def test_assigned_setattr_binding_withholds():
    box = AssignedSetattr()
    new_doc = "new docs"
    box.doc = new_doc
    assert box.doc == new_doc

def test_descriptor_field_withholds():
    box = DescriptorBox()
    new_doc = "new docs"
    box.doc = new_doc
    assert box.doc == new_doc

def test_decorated_class_withholds():
    box = DecoratedBox()
    new_doc = "new docs"
    box.doc = new_doc
    assert box.doc == new_doc

def test_closure_stored_on_unknown_attribute_retains_escape():
    calls = 0
    def bump():
        nonlocal calls
        calls += 1
    ext_pkg.hook = bump
    ext_pkg.run()
    before = calls
    ext_pkg.run()
    assert calls == before

def test_plain_local_object_field_fires_t406():
    box = PlainBox()
    new_doc = "new docs"
    box.doc = new_doc
    assert box.doc == new_doc

def test_local_binding_alias_fires_t406():
    new_doc = "new docs"
    alias = new_doc
    assert alias == new_doc
`,
		}
		scanRevisions(t, files, files)
		plan := bundledPlanForTests(t)
		rep, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
		if err != nil {
			t.Fatalf("engine.Scan: %v", err)
		}

		for _, name := range []string{
			"test_external_attribute_setter_withholds",
			"test_property_setter_withholds",
			"test_custom_setattr_withholds",
			"test_assigned_setattr_binding_withholds",
			"test_descriptor_field_withholds",
			"test_decorated_class_withholds",
			"test_closure_stored_on_unknown_attribute_retains_escape",
		} {
			if d := requireDiagnostic(t, rep, name); d.Checks != 1 {
				t.Errorf("%s: expected 1 modeled check, got %d", name, d.Checks)
			}
			if hasRuleForTest(*rep, "T406", name) {
				t.Errorf("%s: unexpected T406 on attribute setter/getter check, got %+v", name, findingsForTest(rep, name))
			}
			why, err := engine.ExplainRule(plan, engine.Options{}, "T406", "test_attr_alias.py::"+name)
			if err != nil {
				t.Fatalf("ExplainRule(T406, %s): %v", name, err)
			}
			if len(why.Bindings) != 1 || why.Bindings[0].Truth == query.True || why.Bindings[0].Emitted {
				t.Errorf("%s: expected T406 not true/emitted on attribute check, got bindings=%+v", name, why.Bindings)
			}
		}

		for _, name := range []string{
			"test_plain_local_object_field_fires_t406",
			"test_local_binding_alias_fires_t406",
		} {
			if !hasRuleForTest(*rep, "T406", name) {
				t.Errorf("%s: expected T406 on provable alias, got %+v", name, findingsForTest(rep, name))
			}
		}
	})

	t.Run("go_struct_field_alias_preserved", func(t *testing.T) {
		files := map[string]string{
			"go.mod": "module example.test/attr\n",
			"attr_test.go": `package attr

import "testing"

type box struct{ doc string }

func TestPlainStructFieldAlias(t *testing.T) {
	b := box{}
	want := "new docs"
	b.doc = want
	if b.doc != want {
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
		if !hasRuleForTest(*rep, "T406", "TestPlainStructFieldAlias") {
			t.Errorf("TestPlainStructFieldAlias: expected T406 on Go struct field alias, got %+v", findingsForTest(rep, "TestPlainStructFieldAlias"))
		}
	})

	t.Run("python_inherited_setup_vs_inherited_property_on_suite", func(t *testing.T) {
		files := map[string]string{
			"test_suite_attr.py": `import unittest

class BasePlain(unittest.TestCase):
    def setUp(self):
        self.val = "plain"

class ChildPlain(BasePlain):
    def test_inherited_plain_alias_fires_t406(self):
        alias = self.val
        self.assertEqual(self.val, alias)

class BaseProperty(unittest.TestCase):
    @property
    def doc(self):
        return self._doc

    @doc.setter
    def doc(self, value):
        self._doc = value.strip()

class ChildProperty(BaseProperty):
    def test_inherited_property_setter_withholds(self):
        new_doc = "new docs"
        self.doc = new_doc
        self.assertEqual(self.doc, new_doc)
`,
		}
		scanRevisions(t, files, files)
		plan := bundledPlanForTests(t)
		rep, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
		if err != nil {
			t.Fatalf("engine.Scan: %v", err)
		}
		if !hasRuleForTest(*rep, "T406", "test_inherited_plain_alias_fires_t406") {
			t.Errorf("test_inherited_plain_alias_fires_t406: expected T406 on plain inherited setUp field alias, got %+v", findingsForTest(rep, "test_inherited_plain_alias_fires_t406"))
		}
		if d := requireDiagnostic(t, rep, "test_inherited_property_setter_withholds"); d.Checks != 1 {
			t.Errorf("test_inherited_property_setter_withholds: expected 1 modeled check, got %d", d.Checks)
		}
		if hasRuleForTest(*rep, "T406", "test_inherited_property_setter_withholds") {
			t.Errorf("test_inherited_property_setter_withholds: unexpected T406 on inherited @property setter, got %+v", findingsForTest(rep, "test_inherited_property_setter_withholds"))
		}
	})
}
