package graph

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestPythonUnittestSetUp(t *testing.T) {
	pos := one(t, "test_setup.py", `import unittest

class MyTest(unittest.TestCase):
    def setUp(self):
        self.x = f(1)

    def test_reads(self):
        self.assertEqual(self.x, 3)
`)
	if pos.Incomplete() || pos.HasWrites || len(pos.Checks) != 1 {
		t.Fatalf("positive setup: incomplete=%v hasWrites=%v checks=%d reasons=%v", pos.Incomplete(), pos.HasWrites, len(pos.Checks), pos.Reasons)
	}
	got := pos.Checks[0].Operands[0]
	if got.Kind != "call" || got.Name != "f" || pos.Checks[0].Operands[1].Raw != "3" {
		t.Fatalf("positive setup operand: %+v vs %+v", got, pos.Checks[0].Operands[1])
	}
	if !pos.Supports(got) {
		t.Fatalf("positive setup should support self.x")
	}

	// Control 1: test body overrides self.x with a literal before checking.
	override := one(t, "test_override.py", `import unittest

class MyTest(unittest.TestCase):
    def setUp(self):
        self.x = f(1)

    def test_reads(self):
        self.x = 3
        self.assertEqual(self.x, 3)
`)
	if override.Checks[0].Operands[0].Name == "f" || override.Checks[0].Operands[0].Raw != "3" {
		t.Fatalf("override control should bind literal 3, got %+v", override.Checks[0].Operands[0])
	}

	// Control 2: setUp assigns a different attribute; self.x is not traced to f.
	unset := one(t, "test_unset.py", `import unittest

class MyTest(unittest.TestCase):
    def setUp(self):
        self.other = f(1)

    def test_reads(self):
        self.assertEqual(self.x, 3)
`)
	if unset.Checks[0].Operands[0].Name == "f" {
		t.Fatalf("unset control should not trace f, got %+v", unset.Checks[0].Operands[0])
	}

	// Control 3: hook-local variables do not leak out of setUp into the test.
	local := one(t, "test_local.py", `import unittest

class MyTest(unittest.TestCase):
    def setUp(self):
        tmp = f(1)
        self.x = 2

    def test_reads(self):
        self.assertEqual(tmp, 3)
`)
	if local.Checks[0].Operands[0].Name == "f" {
		t.Fatalf("hook-local variable leaked into test: %+v", local.Checks[0].Operands[0])
	}

	// Scoped unknown: an unresolved call on self reaches self.x, whereas an
	// unrelated call does not.
	for _, tc := range []struct {
		call        string
		wantReached bool
	}{
		{"self.mutate()", true},
		{"unrelated()", false},
	} {
		x := one(t, "test_reach.py", fmt.Sprintf(`import unittest

class MyTest(unittest.TestCase):
    def setUp(self):
        self.x = f(1)

    def test_reads(self):
        %s
        self.assertEqual(self.x, 3)
`, tc.call))
		op := x.Checks[0].Operands[0]
		if x.Reached(op) != tc.wantReached {
			t.Fatalf("%s: Reached(self.x)=%v, want %v (reasons=%v)", tc.call, x.Reached(op), tc.wantReached, x.Reasons)
		}
		if x.Supports(op) == tc.wantReached {
			t.Fatalf("%s: Supports(self.x)=%v, want %v", tc.call, x.Supports(op), !tc.wantReached)
		}
	}
}

func TestPythonUnittestSetUpClassAndTearDown(t *testing.T) {
	pos := one(t, "test_lifecycle.py", `import unittest

class MyTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.base = f(1)

    def setUp(self):
        self.val = g(self.base)

    def tearDown(self):
        cleanup()

    def test_reads(self):
        self.assertEqual(self.val, 3)
`)
	if len(pos.Checks) != 1 {
		t.Fatalf("expected 1 check, got %d", len(pos.Checks))
	}
	got := pos.Checks[0].Operands[0]
	if got.Kind != "call" || got.Name != "g" || len(got.Args) != 1 || got.Args[0].Name != "f" {
		t.Fatalf("expected g(f(1)), got %+v (args=%+v)", got, got.Args)
	}
	if operationNamed(pos, "cleanup") == nil {
		t.Fatalf("expected tearDown cleanup operation on test")
	}

	// Control: setUp overrides cls.base before calling g.
	ctrl := one(t, "test_lifecycle_ctrl.py", `import unittest

class MyTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.base = f(1)

    def setUp(self):
        self.base = 2
        self.val = g(self.base)

    def test_reads(self):
        self.assertEqual(self.val, 3)
`)
	ctrlGot := ctrl.Checks[0].Operands[0]
	if ctrlGot.Name != "g" || len(ctrlGot.Args) != 1 || ctrlGot.Args[0].Raw != "2" {
		t.Fatalf("expected g(2), got %+v (args=%+v)", ctrlGot, ctrlGot.Args)
	}

	// Early return in setUp returns from setUp and continues into the test body.
	ret := one(t, "test_setup_return.py", `import unittest

class MyTest(unittest.TestCase):
    def setUp(self):
        self.x = f(1)
        return

    def test_reads(self):
        self.assertEqual(self.x, 3)
`)
	if len(ret.Paths) == 0 || ret.Paths[0].HasExit("return") || !ret.IsPathSuccessful(ret.Paths[0]) {
		t.Fatalf("early return in setUp should not terminate test: %+v", ret.Paths)
	}
}

func TestPythonUnittestInheritedSetup(t *testing.T) {
	// Positive: same-file base class setup inherited implicitly.
	implicit := one(t, "test_inherit.py", `import unittest

class BaseTest(unittest.TestCase):
    def setUp(self):
        self.x = f(1)

class ChildTest(BaseTest):
    def test_reads(self):
        self.assertEqual(self.x, 3)
`)
	if implicit.Incomplete() {
		t.Fatalf("same-file inherited setup should be complete, got reasons=%v", implicit.Reasons)
	}
	if got := implicit.Checks[0].Operands[0]; got.Name != "f" {
		t.Fatalf("expected f(1) from BaseTest.setUp, got %+v", got)
	}

	// Positive: same-file base class with super().setUp() chain.
	chained := one(t, "test_super.py", `import unittest

class BaseTest(unittest.TestCase):
    def setUp(self):
        self.a = f(1)

class ChildTest(BaseTest):
    def setUp(self):
        super().setUp()
        self.b = g(self.a)

    def test_reads(self):
        self.assertEqual(self.b, 3)
`)
	if chained.Incomplete() {
		t.Fatalf("same-file super().setUp() should be complete, got reasons=%v", chained.Reasons)
	}
	if got := chained.Checks[0].Operands[0]; got.Name != "g" || len(got.Args) != 1 || got.Args[0].Name != "f" {
		t.Fatalf("expected g(f(1)) from chained super().setUp(), got %+v", got)
	}

	// Control: direct unittest.TestCase calling super().setUp() stays complete.
	directSuper := one(t, "test_direct_super.py", `from unittest import TestCase

class MyTest(TestCase):
    def setUp(self):
        super().setUp()
        self.x = f(1)

    def test_reads(self):
        self.assertEqual(self.x, 3)
`)
	if directSuper.Incomplete() || directSuper.Checks[0].Operands[0].Name != "f" {
		t.Fatalf("direct unittest.TestCase super().setUp() should be complete: reasons=%v", directSuper.Reasons)
	}

	// Countercase 1: base class in an untracked file stays unknown.
	untracked := one(t, "test_untracked.py", `from base_cases import BaseTest

class ChildTest(BaseTest):
    def test_reads(self):
        self.assertEqual(self.x, 3)
`)
	if !untracked.Incomplete() || untracked.Widest() != ConstructExtent || !slices.Contains(untracked.Reasons, "inherited setup") {
		t.Fatalf("untracked base class must stay unknown with inherited setup: widest=%v reasons=%v", untracked.Widest(), untracked.Reasons)
	}
	if untracked.Supports(untracked.Checks[0].Operands[0]) {
		t.Fatalf("untracked base class must not support claims on self.x")
	}

	// Countercase 2: TestCase imported from a non-unittest module is untracked.
	shadowed := one(t, "test_shadowed_tc.py", `from local_helpers import TestCase

class ChildTest(TestCase):
    def test_reads(self):
        self.assertEqual(self.x, 3)
`)
	if !shadowed.Incomplete() || !slices.Contains(shadowed.Reasons, "inherited setup") {
		t.Fatalf("non-unittest TestCase import must stay unknown: reasons=%v", shadowed.Reasons)
	}
}

func TestSharedDeclaredRows(t *testing.T) {
	// Positive: Python list-of-names and comma-string parametrize + JS test.each.
	for _, tc := range []struct {
		name, path, src string
	}{
		{
			"py-string-params",
			"test_rows.py",
			"import pytest\n\n@pytest.mark.parametrize('a, b', [(1, 2), (3, 4)])\ndef test_rows(a, b):\n    assert f(a) == b\n",
		},
		{
			"py-list-params",
			"test_rows_list.py",
			"import pytest\n\n@pytest.mark.parametrize(['a', 'b'], [(1, 2), (3, 4)])\ndef test_rows(a, b):\n    assert f(a) == b\n",
		},
		{
			"js-each",
			"rows.test.js",
			"test.each([[1, 2], [3, 4]])('row', (a, b) => { expect(f(a)).toBe(b) })\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			xs := tests(t, map[string]string{tc.path: tc.src})
			if len(xs) != 2 {
				t.Fatalf("expected 2 expanded cases, got %d", len(xs))
			}
			wantA := []string{"1", "3"}
			wantB := []string{"2", "4"}
			for i, x := range xs {
				if x.Incomplete() || len(x.Checks) != 1 {
					t.Fatalf("case %d: incomplete=%v checks=%d reasons=%v", i, x.Incomplete(), len(x.Checks), x.Reasons)
				}
				c := x.Checks[0]
				if c.Operands[0].Name != "f" || len(c.Operands[0].Args) != 1 || c.Operands[0].Args[0].Raw != wantA[i] || c.Operands[1].Raw != wantB[i] {
					t.Fatalf("case %d: unexpected operands %+v vs %+v", i, c.Operands[0], c.Operands[1])
				}
			}
		})
	}

	// Countercase 1: rows supplied by a function call stay unknown.
	for _, tc := range []struct {
		name, path, src string
	}{
		{
			"py-call-rows",
			"test_dyn.py",
			"import pytest\n\n@pytest.mark.parametrize('a,b', make_rows())\ndef test_rows(a, b):\n    assert f(a) == b\n",
		},
		{
			"js-call-rows",
			"dyn.test.js",
			"test.each(makeRows())('row', (a, b) => { expect(f(a)).toBe(b) })\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			xs := tests(t, map[string]string{tc.path: tc.src})
			if len(xs) != 1 {
				t.Fatalf("expected 1 unexpanded declaration, got %d", len(xs))
			}
			if !xs[0].Incomplete() || xs[0].Widest() != DeclarationExtent || !slices.Contains(xs[0].Reasons, "unsupported declaration") {
				t.Fatalf("dynamic rows must stay unknown: widest=%v reasons=%v", xs[0].Widest(), xs[0].Reasons)
			}
		})
	}

	// Countercase 2: a row inside the list supplied by a function call stays unknown.
	rowCall := tests(t, map[string]string{
		"test_row_call.py": "import pytest\n\n@pytest.mark.parametrize('a,b', [make_row(), (3, 4)])\ndef test_rows(a, b):\n    assert f(a) == b\n",
	})
	if len(rowCall) != 2 || !rowCall[0].Incomplete() || !slices.Contains(rowCall[0].Reasons, "parameter arity") {
		t.Fatalf("row supplied by function call must stay unknown: %+v", rowCall)
	}

	// Countercase 3: over-budget rows (> 256) truncate with existing reason;
	// at-budget rows (== 256) expand cleanly.
	makePyRows := func(n int) string {
		var items []string
		for i := range n {
			items = append(items, fmt.Sprintf("(%d, %d)", i, i+1))
		}
		return fmt.Sprintf("import pytest\n\n@pytest.mark.parametrize('a,b', [%s])\ndef test_rows(a, b):\n    assert f(a) == b\n", strings.Join(items, ", "))
	}
	over := tests(t, map[string]string{"test_over.py": makePyRows(maxDeclaredRows + 1)})
	if len(over) != 1 || !over[0].Incomplete() || over[0].Widest() != DeclarationExtent || !slices.Contains(over[0].Reasons, "unsupported declaration") {
		t.Fatalf("over-budget rows must stay unknown: len=%d reasons=%v", len(over), over[0].Reasons)
	}
	atBudget := tests(t, map[string]string{"test_budget.py": makePyRows(maxDeclaredRows)})
	if len(atBudget) != maxDeclaredRows {
		t.Fatalf("at-budget rows: got %d, want %d", len(atBudget), maxDeclaredRows)
	}
	if atBudget[0].Incomplete() || atBudget[maxDeclaredRows-1].Incomplete() {
		t.Fatalf("at-budget rows should be complete")
	}
}
