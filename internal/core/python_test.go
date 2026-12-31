package core

import (
	"fmt"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

func mustPySurface(t *testing.T) *language.Surface {
	t.Helper()
	s, ok := language.ForPath("test_case.py")
	if !ok {
		t.Fatal("python surface not found")
	}
	return s
}

func scanPy(t *testing.T, src string) FileResult {
	t.Helper()
	return ScanBytes("test_case.py", mustPySurface(t), []byte(src))
}

func hasRule(fr FileResult, rule string) bool {
	for _, f := range fr.Findings {
		if f.RuleID == rule {
			return true
		}
	}
	return false
}

func assertQuietAndRead(t *testing.T, fr FileResult, rule string) {
	t.Helper()
	if len(fr.Checks) == 0 {
		t.Fatalf("expected check to be recognized, got 0 checks (unread=%+v)", fr.Unread)
	}
	if hasRule(fr, rule) {
		t.Fatalf("expected no %s finding, got %+v", rule, fr.Findings)
	}
}

func TestPythonT405Controls(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		wantMatch bool
		wantRead  bool
	}{
		// Failing constants are quiet.
		{"assert_false_quiet", "def test_a():\n    assert False\n", false, true},
		{"assert_empty_list_quiet", "def test_a():\n    assert []\n", false, true},
		{"assert_empty_tuple_quiet", "def test_a():\n    assert ()\n", false, true},
		{"assert_else_false_quiet", "def test_a(x, c):\n    assert x if c else False\n", false, true},
		{"assert_x_and_true_quiet", "def test_a(x):\n    assert x and True\n", false, true},

		// Constant arm counts unless written as True.
		{"cond_else_4_match", "def test_a(a, b, c):\n    assert a == b if c else 4\n", true, true},
		{"cond_else_str_match", "def test_a(a, b, c):\n    assert a == b if c else 'bad'\n", true, true},
		{"cond_else_true_quiet", "def test_a(a, b, c):\n    assert a == b if c else True\n", false, true},

		// Lone literal is quiet, EXCEPT lone text/number followed by non-literal further arg.
		{"lone_true_quiet", "def test_a():\n    assert True\n", false, true},
		{"lone_text_quiet", "def test_a():\n    assert 'marker'\n", false, true},
		{"lone_number_quiet", "def test_a():\n    assert 1\n", false, true},
		{"lone_text_with_literal_msg_quiet", "def test_a():\n    assert 'foo', 'bar'\n", false, true},
		{"lone_text_with_nonlit_msg_match", "def test_a(x):\n    assert 'foo', repr(x)\n", true, true},
		{"lone_num_with_nonlit_msg_match", "def test_a(x):\n    assert 1, repr(x)\n", true, true},

		// `or` counts if truthy constant stands after non-constant. `True or f()` is quiet.
		{"or_const_after_expr_num_match", "def test_a(x):\n    assert x == 1 or 2\n", true, true},
		{"or_const_after_expr_true_match", "def test_a(x):\n    assert x or True\n", true, true},
		{"or_const_first_quiet", "def test_a(f):\n    assert True or f()\n", false, true},

		// Literal lists, tuples, and comparisons of literals.
		{"nonempty_list_match", "def test_a():\n    assert [1, 2]\n", true, true},
		{"nonempty_tuple_match", "def test_a():\n    assert (1, 'msg')\n", true, true},
		// Literal-to-literal comparisons are now quiet.
		{"lit_cmp_true_quiet", "def test_a():\n    assert 1 == 1\n", false, true},
		{"lit_cmp_false_quiet", "def test_a():\n    assert 1 == 2\n", false, true},
		{"computed_cmp_quiet", "def test_a(x):\n    assert x == 1\n", false, true},
		// Dictionaries and sets are quiet.
		{"nonempty_dict_quiet", "def test_a(x):\n    assert {x: 1}\n", false, true},
		{"nonempty_set_quiet", "def test_a(x):\n    assert {x}\n", false, true},

		// Tuple/list as left operand of comparisons, arithmetic, calls, index, await, comprehension.
		{"tuple_eq_quiet", "def test_a(a, b):\n    assert (a, b) == (1, 2)\n", false, true},
		{"tuple_ne_quiet", "def test_a(a, b):\n    assert (a, b) != (1, 2)\n", false, true},
		{"tuple_lt_quiet", "def test_a(a, b):\n    assert (a, b) < (1, 2)\n", false, true},
		{"tuple_in_quiet", "def test_a(x):\n    assert ('frc-dpl', 2024) in x\n", false, true},
		{"tuple_not_in_quiet", "def test_a(x):\n    assert ('a', 1) not in x\n", false, true},
		{"tuple_is_quiet", "def test_a(x):\n    assert (1, 2) is x\n", false, true},
		{"list_eq_quiet", "def test_a(x):\n    assert [type(x)] == [dict]\n", false, true},
		{"list_ne_quiet", "def test_a(x):\n    assert [x] != [1]\n", false, true},
		{"list_lt_quiet", "def test_a(x):\n    assert [x] < [1]\n", false, true},
		{"list_in_quiet", "def test_a(x, y):\n    assert [x] in y\n", false, true},
		{"tuple_add_quiet", "def test_a(a, b, c):\n    assert (a, b) + c\n", false, true},
		{"list_index_quiet", "def test_a(a, b):\n    assert [a, b][0]\n", false, true},
		{"await_call_tuple_quiet", "async def test_a(f):\n    assert await f((1, 2))\n", false, true},
		{"list_comprehension_quiet", "def test_a(xs):\n    assert [x for x in xs]\n", false, true},
		{"tuple_opaque_wrapper_quiet", "def test_a(a, b):\n    assert (a, b) ^ (1, 2)\n", false, true},

		// Unittest assertTrue.
		{"unittest_else_4_match", "import unittest\nclass T(unittest.TestCase):\n    def test_a(self, a, b, c):\n        self.assertTrue(a == b if c else 4)\n", true, true},
		{"unittest_else_true_quiet", "import unittest\nclass T(unittest.TestCase):\n    def test_a(self, a, b, c):\n        self.assertTrue(a == b if c else True)\n", false, true},
		{"unittest_kwarg_expr_computed_quiet", "import unittest\nclass T(unittest.TestCase):\n    def test_a(self, compute):\n        self.assertTrue(msg='failed', expr=compute())\n", false, true},
		{"unittest_kwarg_expr_list_match", "import unittest\nclass T(unittest.TestCase):\n    def test_a(self):\n        self.assertTrue(msg='failed', expr=[1, 2])\n", true, true},
		{"unittest_kwarg_msg_nonlit_match", "import unittest\nclass T(unittest.TestCase):\n    def test_a(self, x):\n        self.assertTrue('ok', msg=repr(x))\n", true, true},
		{"spread_only_list_quiet", "def test_a(xs):\n    assert [*xs]\n", false, true},
		{"spread_only_tuple_quiet", "def test_a(xs):\n    assert (*xs,)\n", false, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fr := scanPy(t, tc.src)
			if tc.wantRead && len(fr.Checks) == 0 {
				t.Fatalf("expected check to be recognized, got 0 checks (unread=%+v)", fr.Unread)
			}
			got := hasRule(fr, "T405")
			if got != tc.wantMatch {
				t.Fatalf("T405=%v, want %v; checks=%d findings=%+v", got, tc.wantMatch, len(fr.Checks), fr.Findings)
			}
		})
	}
}

func TestPythonT409Controls(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		wantMatch bool
		wantRead  bool
	}{
		{
			name: "pytest_raises_trailing_reads_exc_match",
			src: `import pytest
def test_bad(fn):
    with pytest.raises(ValueError) as exc:
        fn()
        assert "boom" in str(exc.value)
`,
			wantMatch: true, wantRead: true,
		},
		{
			name: "pytest_raises_alias_module_match",
			src: `import pytest as pt
def test_bad(fn):
    with pt.raises(ValueError) as exc:
        fn()
        assert exc.value
`,
			wantMatch: true, wantRead: true,
		},
		{
			name: "pytest_raises_alias_symbol_match",
			src: `from pytest import raises as r
def test_bad(fn):
    with r(ValueError) as exc:
        fn()
        assert "x" in str(exc.value)
`,
			wantMatch: true, wantRead: true,
		},
		{
			name: "pytest_raises_check_outside_quiet",
			src: `import pytest
def test_good(fn):
    with pytest.raises(ValueError) as exc:
        fn()
    assert "boom" in str(exc.value)
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "pytest_raises_no_as_binding_quiet",
			src: `import pytest
def test_good(fn):
    with pytest.raises(ValueError):
        fn()
        assert fn() == 1
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "pytest_raises_not_reading_exc_quiet",
			src: `import pytest
def test_good(fn, other):
    with pytest.raises(ValueError) as exc:
        fn()
        assert other() == 1
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "pytest_raises_reassigned_quiet",
			src: `import pytest
def test_reassigned(fn):
    with pytest.raises(ValueError) as exc:
        exc = fn()
        assert exc == 1
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "pytest_raises_no_prior_stmt_quiet",
			src: `import pytest
def test_only_check(fn):
    with pytest.raises(ValueError) as exc:
        assert exc.value
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "pytest_raises_inside_try_quiet",
			src: `import pytest
def test_in_try(fn):
    with pytest.raises(ValueError) as exc:
        try:
            fn()
            assert exc.value
        except Exception:
            pass
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "pytest_raises_inside_if_quiet",
			src: `import pytest
def test_in_if(fn, flag):
    with pytest.raises(ValueError) as exc:
        fn()
        if flag:
            assert exc.value
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "unittest_assert_raises_match",
			src: `import unittest
class T(unittest.TestCase):
    def test_bad(self, fn):
        with self.assertRaises(ValueError) as ctx:
            fn()
            self.assertIn("boom", str(ctx.exception))
`,
			wantMatch: true, wantRead: true,
		},
		{
			name: "unittest_assert_raises_regex_match",
			src: `import unittest
class T(unittest.TestCase):
    def test_bad(self, fn):
        with self.assertRaisesRegex(ValueError, "boom") as ctx:
            fn()
            self.assertEqual(str(ctx.exception), "boom")
`,
			wantMatch: true, wantRead: true,
		},
		{
			name: "django_assert_raises_message_match",
			src: `from django.test import TestCase
class T(TestCase):
    def test_bad(self, fn):
        with self.assertRaisesMessage(ValueError, "boom") as ctx:
            fn()
            self.assertTrue(ctx.exception)
`,
			wantMatch: true, wantRead: true,
		},
		{
			name: "unknown_base_class_quiet",
			src: `from other_pkg import TestCasePlus
class T(TestCasePlus):
    def test_bad(self, fn):
        with self.assertRaises(ValueError) as ctx:
            fn()
            assert ctx.exception
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "async_with_pytest_raises_match",
			src: `import pytest
async def test_bad(fn):
    async with pytest.raises(ValueError) as exc:
        await fn()
        assert "boom" in str(exc.value)
`,
			wantMatch: true, wantRead: true,
		},
		{
			name: "rebound_by_for_quiet",
			src: `import pytest
def test_ok(fn, items):
    with pytest.raises(ValueError) as e:
        for e in items:
            fn(e)
        assert e
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "rebound_by_async_for_quiet",
			src: `import pytest
async def test_ok(fn, items):
    with pytest.raises(ValueError) as e:
        async for e in items:
            await fn(e)
        assert e
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "rebound_by_import_as_quiet",
			src: `import pytest
def test_ok(fn):
    with pytest.raises(ValueError) as e:
        import os as e
        fn()
        assert e
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "rebound_by_plain_import_quiet",
			src: `import pytest
def test_ok(fn):
    with pytest.raises(ValueError) as os:
        import os
        fn()
        assert os
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "rebound_by_dotted_import_quiet",
			src: `import pytest
def test_ok(fn):
    with pytest.raises(ValueError) as os:
        import os.path
        fn()
        assert os
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "rebound_by_def_quiet",
			src: `import pytest
def test_ok(fn):
    with pytest.raises(ValueError) as e:
        def e():
            return 1
        fn()
        assert e
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "rebound_by_class_quiet",
			src: `import pytest
def test_ok(fn):
    with pytest.raises(ValueError) as e:
        class e:
            pass
        fn()
        assert e
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "rebound_by_except_as_quiet",
			src: `import pytest
def test_ok(fn):
    with pytest.raises(ValueError) as e:
        try:
            fn()
        except KeyError as e:
            pass
        assert e
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "rebound_by_case_quiet",
			src: `import pytest
def test_ok(fn, x):
    with pytest.raises(ValueError) as e:
        match x:
            case e:
                fn(e)
        assert e
`,
			wantMatch: false, wantRead: true,
		},
		{
			name: "comprehension_target_stays_match",
			src: `import pytest
def test_bad(fn, items):
    with pytest.raises(ValueError) as e:
        vals = [e for e in items]
        fn(vals)
        assert "boom" in str(e.value)
`,
			wantMatch: true, wantRead: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fr := scanPy(t, tc.src)
			if tc.wantRead && len(fr.Checks) == 0 {
				t.Fatalf("expected check to be recognized, got 0 checks (unread=%+v)", fr.Unread)
			}
			got := hasRule(fr, "T409")
			if got != tc.wantMatch {
				t.Fatalf("T409=%v, want %v; checks=%d findings=%+v", got, tc.wantMatch, len(fr.Checks), fr.Findings)
			}
		})
	}
}

func TestPythonUnreadAndCompareAndAck(t *testing.T) {
	fr := scanPy(t, "def helper(x):\n    return x + 1\n")
	if fr.Unread == nil || fr.Unread.Reason != ReasonNoCheckRecognized {
		t.Fatalf("expected unread %q, got %+v", ReasonNoCheckRecognized, fr.Unread)
	}

	// Count-based comparison: 2 on base + 3 on head = 1 new.
	base := []Finding{
		{RuleID: "T405", Path: "a.py", Function: "test_1", CheckText: "assert [1, 2]"},
		{RuleID: "T405", Path: "b.py", Function: "test_2", CheckText: "assert [1, 2]"},
	}
	head := []Finding{
		{RuleID: "T405", Path: "a.py", Function: "test_1", Line: 2, CheckText: "assert [1, 2]"},
		{RuleID: "T405", Path: "b.py", Function: "test_2", Line: 2, CheckText: "assert [1, 2]"},
		{RuleID: "T405", Path: "c.py", Function: "test_3", Line: 2, CheckText: "assert [1, 2]"},
	}
	cmpRes := Compare(base, head, nil)
	if cmpRes.OldCount != 2 || cmpRes.NewCount != 1 {
		t.Fatalf("expected 2 old and 1 new, got old=%d new=%d", cmpRes.OldCount, cmpRes.NewCount)
	}
	for _, f := range cmpRes.Findings {
		if f.Path == "c.py" && f.Status != "new" {
			t.Fatalf("expected c.py finding to be new (same path+fn matched first), got %+v", cmpRes.Findings)
		}
	}

	// Ack requires (rule, path, text): ack on other.py must NOT accept c.py.
	wrongAck := []Ack{{Rule: "T405", Path: "other.py", Text: "assert [1, 2]"}}
	cmpWrong := Compare(base, head, wrongAck)
	if cmpWrong.NewCount != 1 || cmpWrong.AckCount != 0 {
		t.Fatalf("ack on wrong path must not accept finding: %+v", cmpWrong)
	}
	rightAck := []Ack{{Rule: "T405", Path: "c.py", Text: "assert [1, 2]"}}
	cmpRight := Compare(base, head, rightAck)
	if cmpRight.NewCount != 0 || cmpRight.AckCount != 1 {
		t.Fatalf("ack on exact (rule,path,text) must accept finding: %+v", cmpRight)
	}

	// Check matching both T405 and T409 emits two findings, each with its own reason.
	both := scanPy(t, `import pytest
def test_both(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert (e.value, "x")
`)
	if len(both.Findings) != 2 {
		t.Fatalf("expected 2 findings (T405 + T409), got %+v", both.Findings)
	}
	reasons := map[string]string{}
	for _, f := range both.Findings {
		reasons[f.RuleID] = f.Reason
	}
	if reasons["T405"] == "" || reasons["T409"] == "" || reasons["T405"] == reasons["T409"] {
		t.Fatalf("expected distinct non-empty reasons for T405 and T409, got %+v", reasons)
	}

	// Control: `for e in items:` inside `pytest.raises(...) as e` rebinds `e` (T409 quiet).
	forRebind := scanPy(t, `import pytest
def test_for_rebind(fn, items):
    with pytest.raises(ValueError) as e:
        fn()
        for e in items:
            assert e > 0
`)
	if hasRule(forRebind, "T409") {
		t.Fatalf("for loop rebinding caught name must keep T409 quiet: %+v", forRebind.Findings)
	}

	// Control: parameter named `pytest` shadows the imported `pytest` module.
	shadowPytest := scanPy(t, `import pytest
def test_shadowed(pytest):
    with pytest.raises(ValueError) as e:
        pytest.do_work()
        assert e.value
`)
	if hasRule(shadowPytest, "T409") {
		t.Fatalf("shadowed pytest param must not trigger T409: %+v", shadowPytest.Findings)
	}
	for _, c := range shadowPytest.Checks {
		if c.Library == "pytest" {
			t.Fatalf("shadowed pytest param must not record a pytest check: %+v", c)
		}
	}

	// Control: import alias shadowed as parameter drops it.
	shadowAlias := scanPy(t, `import pytest as pt
def test_alias(pt):
    with pt.raises(ValueError) as e:
        pt.do_work()
        assert e.value
`)
	if hasRule(shadowAlias, "T409") {
		t.Fatalf("shadowed pytest alias param must not trigger T409: %+v", shadowAlias.Findings)
	}

	// Control: imported raises shadowed as parameter drops it.
	shadowRaises := scanPy(t, `from pytest import raises
def test_raises(raises):
    with raises(ValueError) as e:
        raises.do_work()
        assert e.value
`)
	if hasRule(shadowRaises, "T409") {
		t.Fatalf("shadowed raises param must not trigger T409: %+v", shadowRaises.Findings)
	}

	// Control: module-level rebinding `pytest = Fake()` drops pytest for the file.
	rebindMod := scanPy(t, `import pytest
pytest = Fake()
def test_rebound(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`)
	if hasRule(rebindMod, "T409") {
		t.Fatalf("module-level pytest rebinding must not trigger T409: %+v", rebindMod.Findings)
	}

	// Positive: `import pytest` inside a function makes pytest known in that scope.
	localImport := scanPy(t, `def test_local(fn):
    import pytest
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`)
	if !hasRule(localImport, "T409") {
		t.Fatalf("local import pytest inside function must still trigger T409: %+v", localImport.Findings)
	}

	// Positive: `import pytest` inside an `if` makes pytest known in that block.
	ifImport := scanPy(t, `def test_if_import(cond, fn):
    if cond:
        import pytest
        with pytest.raises(ValueError) as e:
            fn()
            assert e.value
`)
	if !hasRule(ifImport, "T409") {
		t.Fatalf("import pytest inside if block must still trigger T409: %+v", ifImport.Findings)
	}

	// Control: `from custom import *` at module level drops builtin len.
	starLen := scanPy(t, `from custom import *
def test_star_len(xs):
    len(xs) == 0
`)
	if hasRule(starLen, "T411") {
		t.Fatalf("star import must drop builtin len for T411: %+v", starLen.Findings)
	}

	// Control: attribute/index assignment (`holder.e = 1`, `e[0] = 1`) does not rebind `e`.
	attrAssign := scanPy(t, `import pytest
def test_attr_assign(fn, holder):
    with pytest.raises(ValueError) as e:
        fn()
        holder.e = 1
        e[0] = 2
        assert e.value
`)
	if !hasRule(attrAssign, "T409") {
		t.Fatalf("attribute/index assignment must not rebind caught name: %+v", attrAssign.Findings)
	}
}

func TestT409OpaqueInBlockQuiet(t *testing.T) {
	// Control: `except* ValueError as e:` (Opaque) inside the expected-error block keeps T409 quiet,
	// while other rules (such as T405) inside the same block still report.
	inBlock := scanPy(t, `import pytest
def test_except_star(fn, items):
    with pytest.raises(ValueError) as exc:
        try:
            fn()
        except* ValueError as e:
            pass
        assert len(items) >= 0
        assert "bad" in str(exc.value)
`)
	if hasRule(inBlock, "T409") {
		t.Fatalf("Opaque node inside expected-error block must keep T409 quiet: %+v", inBlock.Findings)
	}
	if !hasRule(inBlock, "T405") {
		t.Fatalf("Opaque node inside expected-error block must not silence T405: %+v", inBlock.Findings)
	}

	// Positive: same block with a plain statement instead of `try`/`except*` reports T409.
	plain := scanPy(t, `import pytest
def test_plain(fn):
    with pytest.raises(ValueError) as exc:
        fn()
        assert "bad" in str(exc.value)
`)
	if !hasRule(plain, "T409") {
		t.Fatalf("expected T409 for plain block: %+v", plain.Findings)
	}

	// Positive: an Opaque node AFTER the `with` block does not silence T409.
	afterBlock := scanPy(t, `import pytest
def test_opaque_after(fn):
    with pytest.raises(ValueError) as exc:
        fn()
        assert "bad" in str(exc.value)
    try:
        fn()
    except* ValueError as e:
        pass
`)
	if !hasRule(afterBlock, "T409") {
		t.Fatalf("Opaque node after expected-error block must not silence T409: %+v", afterBlock.Findings)
	}
}

func TestPythonNameJoinControls(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		rule      string
		wantMatch bool
	}{
		// if/else join on imports and bindings.
		{
			name: "if_only_import_after_match",
			src: `def test_x(cond, fn):
    if cond:
        import pytest
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "if_else_both_import_after_match",
			src: `def test_x(cond, fn):
    if cond:
        import pytest
    else:
        import pytest
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "if_rebind_else_import_after_quiet",
			src: `def test_x(cond, fn):
    if cond:
        pytest = fake
    else:
        import pytest
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: false,
		},
		{
			name: "if_return_else_import_after_match",
			src: `def test_x(cond, fn):
    if cond:
        return
    else:
        import pytest
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		// Function-local scoping: binding len anywhere in the function makes it local
		// (Python raises UnboundLocalError before the binding runs).
		{
			name: "if_rebind_len_then_return_local_quiet",
			src: `def test_x(cond, xs):
    if cond:
        len = custom
        return
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "if_rebind_len_no_return_drops_len",
			src: `if cond:
    len = custom
def test_x(xs):
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "if_rebind_len_then_raise_local_quiet",
			src: `def test_x(cond, xs):
    if cond:
        len = custom
        raise ValueError()
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		// Function-local scoping applies before the binding statement too.
		{
			name: "check_before_rebind_local_quiet",
			src: `def test_x(xs):
    assert len(xs) >= 0
    len = custom
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "check_after_rebind_quiet",
			src: `len = custom
def test_x(xs):
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		// try/except/else/finally join.
		{
			name: "try_import_except_none_inside_fn_match",
			src: `def test_x(fn):
    try:
        import pytest
    except ImportError:
        pytest = None
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "try_import_except_return_inside_fn_match",
			src: `def test_x(fn):
    try:
        import pytest
    except ImportError:
        return
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "try_else_import_except_import_match",
			src: `def test_x(fn):
    try:
        pass
    except Exception:
        import pytest
    else:
        import pytest
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "try_finally_rebind_len_quiet",
			src: `try:
    pass
finally:
    len = custom
def test_x(xs):
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "try_finally_import_pytest_match",
			src: `def test_x(fn):
    try:
        pass
    finally:
        import pytest
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "try_mid_rebind_then_raise_except_pass_quiet",
			src: `try:
    len = custom
    raise ValueError()
except Exception:
    pass
def test_x(xs):
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		// Loop continue/break vs return.
		{
			name: "for_rebind_len_break_quiet",
			src: `for item in items:
    len = custom
    break
def test_x(xs):
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "for_len_target_shadows_inside_body_quiet",
			src: `for len in items:
    def test_x(xs):
        assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "for_pytest_target_shadows_inside_body_quiet",
			src: `def test_x(items, fn):
    import pytest
    for pytest in items:
        with pytest.raises(ValueError) as e:
            fn()
            assert e.value
`,
			rule: "T409", wantMatch: false,
		},
		// Underscore as a normal name; case _ as wildcard.
		{
			name: "import_pytest_as_underscore_match",
			src: `import pytest as _
def test_x(fn):
    with _.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "import_pytest_as_underscore_rebound_quiet",
			src: `import pytest as _
def test_x(fn):
    _ = other
    with _.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: false,
		},
		{
			name: "import_pytest_as_underscore_case_wildcard_keeps_match",
			src: `import pytest as _
def test_x(v, fn):
    match v:
        case _:
            pass
    with _.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "import_pytest_as_underscore_param_shadows_quiet",
			src: `import pytest as _
def test_x(_, fn):
    with _.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: false,
		},
		// Nested list and tuple patterns in match/case.
		{
			name: "match_nested_list_tuple_binds_len_quiet",
			src: `match v:
    case [a, (b, len)]:
        def test_x(xs):
            assert len(xs) >= 0
    case _:
        pass
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "match_nested_list_tuple_binds_pytest_quiet",
			src: `def test_x(v, fn):
    import pytest
    match v:
        case [a, (b, pytest)]:
            with pytest.raises(ValueError) as e:
                fn()
                assert e.value
        case _:
            pass
`,
			rule: "T409", wantMatch: false,
		},
		{
			name: "match_nested_list_tuple_after_quiet",
			src: `match v:
    case [a, (b, len)]:
        pass
    case _:
        pass
def test_x(xs):
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "match_nested_tuple_list_return_local_quiet",
			src: `def test_x(v, xs):
    match v:
        case (a, [b, len]):
            return
        case _:
            pass
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "match_nested_list_tuple_other_name_keeps_len_match",
			src: `def test_x(v, xs):
    match v:
        case [a, (b, c)]:
            assert len(xs) >= 0
        case _:
            pass
`,
			rule: "T405", wantMatch: true,
		},
		// Direct module-level `try: import pytest / except ImportError: pytest = None` is preserved;
		// other module-level branches join properly.
		{
			name: "module_if_only_import_pytest_match",
			src: `if COND:
    import pytest
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "module_if_else_both_import_pytest_match",
			src: `if COND:
    import pytest
else:
    import pytest
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "module_guarded_pytest_then_rebind_quiet",
			src: `try:
    import pytest
except ImportError:
    pytest = None
pytest = fake
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: false,
		},
		// with statement binding order and exception swallowing.
		{
			name: "with_as_len_shadows_inside_quiet",
			src: `with ctx as len:
    def test_x(xs):
        assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "with_as_pytest_shadows_inside_quiet",
			src: `def test_x(ctx, fn):
    import pytest
    with ctx as pytest:
        with pytest.raises(ValueError) as e:
            fn()
            assert e.value
`,
			rule: "T409", wantMatch: false,
		},
		{
			name: "with_as_other_keeps_len_match",
			src: `def test_x(ctx, xs):
    with ctx as other:
        assert len(xs) >= 0
`,
			rule: "T405", wantMatch: true,
		},
		{
			name: "with_raise_after_keeps_len_match",
			src: `import pytest
def test_x(xs):
    with pytest.raises(ValueError):
        raise ValueError()
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: true,
		},
		{
			name: "with_rebind_len_then_raise_after_quiet",
			src: `import pytest
with pytest.raises(ValueError):
    len = custom
    raise ValueError()
def test_x(xs):
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "with_import_pytest_swallowed_after_match",
			src: `def test_x(ctx, fn):
    with ctx:
        import pytest
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		// Loop break/continue in conditional arm and loop else.
		{
			name: "for_if_rebind_len_break_after_quiet",
			src: `for x in items:
    if x:
        len = custom
        break
def test_x(xs):
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "for_if_rebind_other_break_after_match",
			src: `def test_x(items, xs):
    for x in items:
        if x:
            other = custom
            break
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: true,
		},
		{
			name: "for_if_rebind_len_continue_else_quiet",
			src: `for x in items:
    if x:
        len = custom
        continue
else:
    def test_x(xs):
        assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "for_if_rebind_pytest_continue_else_quiet",
			src: `def test_x(items, fn, fake):
    import pytest
    for x in items:
        if x:
            pytest = fake
            continue
    else:
        with pytest.raises(ValueError) as e:
            fn()
            assert e.value
`,
			rule: "T409", wantMatch: false,
		},
		{
			name: "loop_uses_pytest_then_rebinds_quiet",
			src: `def test_x(items, fn, fake):
    import pytest
    for _ in items:
        with pytest.raises(ValueError) as e:
            fn()
            assert e.value
        pytest = fake
`,
			rule: "T409", wantMatch: false,
		},
		{
			name: "loop_carried_alias_rebound_quiet",
			src: `def test_x(xs, fn, other):
    import pytest
    p = pytest
    for x in xs:
        r = p.raises
        p = other
        with r(ValueError) as e:
            fn()
            assert e.value
`,
			rule: "T409", wantMatch: false,
		},
		{
			name: "try_pytest_raises_alias_except_none_match",
			src: `def test_x(fn):
    try:
        import pytest
        raises = pytest.raises
    except ImportError:
        raises = None
    with raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "for_if_rebind_other_continue_else_match",
			src: `def test_x(items, xs):
    for x in items:
        if x:
            other = custom
            continue
    else:
        assert len(xs) >= 0
`,
			rule: "T405", wantMatch: true,
		},
		// try/except bindings must be unknown inside finally.
		{
			name: "try_rebind_len_in_body_finally_quiet",
			src: `try:
    len = custom
finally:
    def test_x(xs):
        assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "try_rebind_pytest_in_body_finally_quiet",
			src: `def test_x(fn, fake):
    import pytest
    try:
        pytest = fake
    finally:
        with pytest.raises(ValueError) as e:
            fn()
            assert e.value
`,
			rule: "T409", wantMatch: false,
		},
		{
			name: "try_rebind_other_in_body_finally_match",
			src: `def test_x(xs):
    try:
        other = custom
    finally:
        assert len(xs) >= 0
`,
			rule: "T405", wantMatch: true,
		},
		{
			name: "try_rebind_len_in_handler_finally_quiet",
			src: `try:
    pass
except Exception:
    len = custom
finally:
    def test_x(xs):
        assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "try_rebind_pytest_in_handler_finally_quiet",
			src: `def test_x(fn, fake):
    import pytest
    try:
        pass
    except Exception:
        pytest = fake
    finally:
        with pytest.raises(ValueError) as e:
            fn()
            assert e.value
`,
			rule: "T409", wantMatch: false,
		},
		{
			name: "try_rebind_other_in_handler_finally_match",
			src: `def test_x(xs):
    try:
        pass
    except Exception:
        other = custom
    finally:
        assert len(xs) >= 0
`,
			rule: "T405", wantMatch: true,
		},
		// Optional imports: ImportError / ModuleNotFoundError (or tuple of both).
		{
			name: "opt_import_except_pass_match",
			src: `try:
    import pytest
except ImportError:
    pass
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "opt_import_except_flag_match",
			src: `try:
    import pytest
except ImportError:
    HAS_PYTEST = False
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "opt_import_except_none_match",
			src: `try:
    import pytest
except ImportError:
    pytest = None
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "opt_import_module_not_found_match",
			src: `try:
    import pytest
except ModuleNotFoundError:
    pytest = None
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "opt_import_hypothesis_given_skips_t410",
			src: `try:
    from hypothesis import given
except ImportError:
    given = None
@given(1)
def test_x(s):
    try:
        ext_call(s)
    except ValueError as e:
        assert "boom" in str(e)
`,
			rule: "T410", wantMatch: false,
		},
		{
			name: "opt_import_hypothesis_given_other_binding_quiet_t410",
			src: `try:
    from hypothesis import given
except ImportError:
    given = fake
@given(1)
def test_x(s):
    try:
        ext_call(s)
    except ValueError as e:
        assert "boom" in str(e)
`,
			rule: "T410", wantMatch: false,
		},
		{
			name: "t410_without_given_import_reports",
			src: `given = fake
@given(1)
def test_x(s):
    try:
        ext_call(s)
    except ValueError as e:
        assert "boom" in str(e)
`,
			rule: "T410", wantMatch: true,
		},
		{
			name: "t410_may_be_pytest_fail_in_try_quiet",
			src: `import pytest
pytest = fake
def test_x(fn):
    try:
        fn()
        pytest.fail("expected error")
    except ValueError as e:
        assert "boom" in str(e)
`,
			rule: "T410", wantMatch: false,
		},
		{
			name: "t410_no_pytest_import_fail_in_try_reports",
			src: `pytest = fake
def test_x(fn):
    try:
        fn()
        pytest.fail("expected error")
    except ValueError as e:
        assert "boom" in str(e)
`,
			rule: "T410", wantMatch: true,
		},
		{
			name: "t410_may_be_pytest_fail_last_in_handler_quiet",
			src: `import pytest
pytest = fake
def test_x(fn):
    try:
        fn()
    except ValueError as e:
        assert "boom" in str(e)
        pytest.fail("bad")
`,
			rule: "T410", wantMatch: false,
		},
		{
			name: "t410_no_pytest_import_fail_in_handler_reports",
			src: `pytest = fake
def test_x(fn):
    try:
        fn()
    except ValueError as e:
        assert "boom" in str(e)
        pytest.fail("bad")
`,
			rule: "T410", wantMatch: true,
		},
		{
			name: "t410_may_be_pytest_raises_earlier_quiet",
			src: `import pytest
pytest = fake
def test_x(fn):
    with pytest.raises(KeyError):
        fn()
    try:
        fn()
    except ValueError as e:
        assert "boom" in str(e)
`,
			rule: "T410", wantMatch: false,
		},
		{
			name: "t410_no_pytest_import_raises_earlier_reports",
			src: `pytest = fake
def test_x(fn):
    with pytest.raises(KeyError):
        fn()
    try:
        fn()
    except ValueError as e:
        assert "boom" in str(e)
`,
			rule: "T410", wantMatch: true,
		},
		{
			name: "unittest_mock_try_import_keeps_unittest_t405",
			src: `import unittest
try:
    import unittest.mock
except ImportError:
    pass
class T(unittest.TestCase):
    def test_a(self):
        self.assertTrue([1, 2])
`,
			rule: "T405", wantMatch: true,
		},
		{
			name: "unittest_mock_with_import_keeps_unittest_t405",
			src: `import unittest
with warnings.catch_warnings():
    import unittest.mock
class T(unittest.TestCase):
    def test_a(self):
        self.assertTrue([1, 2])
`,
			rule: "T405", wantMatch: true,
		},
		{
			name: "star_import_in_with_drops_len_quiet",
			src: `with warnings.catch_warnings():
    from custom import *
def test_x(xs):
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "star_import_in_try_drops_len_quiet",
			src: `try:
    from custom import *
except ImportError:
    pass
def test_x(xs):
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "star_import_in_loop_drops_len_quiet",
			src: `for _ in items:
    from custom import *
def test_x(xs):
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "opt_import_handler_binds_other_quiet",
			src: `try:
    import pytest
except ImportError:
    pytest = fake
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: false,
		},
		{
			name: "opt_import_bound_before_module_none_overwrite_match",
			src: `pytest = fake
try:
    import pytest
except ImportError:
    pytest = None
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "opt_import_bound_before_fn_none_overwrite_match",
			src: `def test_x(fn):
    pytest = fake
    try:
        import pytest
    except ImportError:
        pytest = None
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "opt_import_try_except_else_flag_match",
			src: `try:
    import pytest
except ImportError:
    HAS = False
else:
    HAS = True
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "if_version_info_import_pytest_match",
			src: `if sys.version_info >= (3, 8):
    import pytest
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "with_warnings_import_pytest_match",
			src: `with warnings.catch_warnings():
    import pytest
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "if_else_different_imports_unknown_quiet",
			src: `if COND:
    import pytest
else:
    from other import pytest
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: false,
		},
		{
			name: "opt_import_none_before_try_match",
			src: `pytest = None
try:
    import pytest
except ImportError:
    pass
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: true,
		},
		{
			name: "opt_import_fake_before_try_pass_quiet",
			src: `pytest = fake
try:
    import pytest
except ImportError:
    pass
def test_x(fn):
    with pytest.raises(ValueError) as e:
        fn()
        assert e.value
`,
			rule: "T409", wantMatch: false,
		},
		{
			name: "opt_import_t410_pytest_fail_in_try_quiet",
			src: `try:
    import pytest
except ImportError:
    pytest = None
def test_x(fn):
    try:
        fn()
        pytest.fail("expected error")
    except ValueError as e:
        assert "boom" in str(e)
`,
			rule: "T410", wantMatch: false,
		},
		{
			name: "fn_fallback_try_import_raises_t410_quiet",
			src: `def test_x(fn):
    try:
        from compat import raises
    except ImportError:
        from pytest import raises
    with raises(KeyError):
        fn()
    try:
        fn()
    except ValueError as e:
        assert "boom" in str(e)
`,
			rule: "T410", wantMatch: false,
		},
		{
			name: "fn_fallback_if_else_import_raises_t410_quiet",
			src: `def test_x(c, fn):
    if c:
        raises = fn.other
    else:
        from pytest import raises
    with raises(KeyError):
        fn()
    try:
        fn()
    except ValueError as e:
        assert "boom" in str(e)
`,
			rule: "T410", wantMatch: false,
		},
		// with statement may swallow an exception even when its body appears to exit.
		{
			name: "module_with_if_rebind_len_raise_quiet",
			src: `from contextlib import suppress
with suppress(ValueError):
    if cond:
        len = custom
        raise ValueError()
def test_x(xs):
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: false,
		},
		{
			name: "module_with_if_rebind_other_raise_match",
			src: `from contextlib import suppress
with suppress(ValueError):
    if cond:
        other = custom
        raise ValueError()
def test_x(xs):
    assert len(xs) >= 0
`,
			rule: "T405", wantMatch: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fr := scanPy(t, tc.src)
			if len(fr.Checks) == 0 {
				t.Fatalf("expected check to be recognized, got 0 checks (unread=%+v)", fr.Unread)
			}
			got := hasRule(fr, tc.rule)
			if got != tc.wantMatch {
				t.Fatalf("%s=%v, want %v; checks=%d findings=%+v", tc.rule, got, tc.wantMatch, len(fr.Checks), fr.Findings)
			}
		})
	}
}

func TestPythonMayBeChainFinishes(t *testing.T) {
	var b strings.Builder
	b.WriteString("import a\n")
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, "a = a.b%d\n", i)
	}
	b.WriteString("def test_x(x):\n    assert x == 1\n")
	fr := scanPy(t, b.String())
	if len(fr.Checks) == 0 {
		t.Fatalf("expected check to be recognized, got 0 checks (unread=%+v)", fr.Unread)
	}
}
