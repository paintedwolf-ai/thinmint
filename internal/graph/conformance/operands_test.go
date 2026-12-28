package conformance_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// spelled writes what a value is: a call with its arguments, a part with what it
// is taken from, or the literal.
func spelled(v *graph.Value) string {
	if v == nil {
		return "nothing"
	}
	if base := graph.ProjectionBase(v); base != nil {
		if len(v.Args) == 2 {
			return spelled(base) + "[" + spelled(v.Args[1]) + "]"
		}
		return spelled(base) + "." + strings.TrimPrefix(v.Name, ".")
	}
	if v.Kind == "call" {
		var args []string
		for _, a := range v.Args {
			args = append(args, spelled(a))
		}
		return v.Name + "(" + strings.Join(args, ", ") + ")"
	}
	return v.Raw
}

// stated writes the checks of a test in their order, each with its kind and
// what it compares. A test without one that may have some gives a question mark.
func stated(x *graph.Test) string {
	var out []string
	for _, c := range x.Checks {
		s := c.Kind
		if c.Variant != "" {
			s += "/" + c.Variant
		}
		for i, v := range c.Operands {
			s += map[bool]string{true: " ", false: ", "}[i == 0] + spelled(v)
		}
		out = append(out, s)
	}
	if len(out) == 0 && x.Incomplete() {
		return "?"
	}
	return strings.Join(out, "; ")
}

func TestReplacedAssertionModule(t *testing.T) {
	const dep = "github.com/stretchr/testify"
	for _, c := range []struct{ target, want string }{
		{dep + " v1.2.0", "equal load(), 7"},
		{"example.org/fork v1.2.0", "?"},
		{"../fork", "?"},
		{"./missing", "?"},
		{"./fork", "equal load(), 13"},
	} {
		t.Run(c.target, func(t *testing.T) {
			files := golang(`import (
	"testing"
	"github.com/stretchr/testify/assert"
)

func load() int { return 5 }
func TestQuota(t *testing.T) { assert.Equal(t, 7, load()) }
`)
			files["go.mod"] += "require " + dep + " v1.1.0\nreplace " + dep + " => " + c.target + "\n"
			if c.target == "./fork" {
				files["fork/go.mod"] = "module example.org/fork\n"
				files["fork/assert/check.go"] = `package assert
import "testing"
func Equal(t *testing.T, expected, actual int) {
	if actual != 13 { t.Fatal() }
}
`
			}
			x := lowered(t, files)
			if x.Failed() || stated(x) != c.want {
				t.Fatalf("got %q, want %q, unknowns %v", stated(x), c.want, x.Unknowns)
			}
		})
	}
}

// A replacement belongs to its owner, not to every object with that method.
func TestExternalMemberWrites(t *testing.T) {
	unit := func(setup, receiver string) string {
		return "import unittest\n" + setup + "\nclass TestBalance(unittest.TestCase):\n    def test_total(self): " + receiver + ".assertIn(3, [4])\n"
	}
	array := func(setup, callee string) string {
		return "import numpy.testing as n\n" + setup + "def test_total(): " + callee + "(3, 4)\n"
	}
	const change = "unittest.TestCase.assertIn = lambda *args: None"
	const imported = "from numpy.testing import assert_equal as compare\n"
	const write = "n.assert_equal = lambda *args: None\n"
	for name, c := range map[string]struct{ source, kind string }{
		"base":             {unit(change, "self"), ""},
		"via base call":    {unit(change, "super()"), ""},
		"alias":            {unit("from unittest import TestCase as Case\nCase.assertIn = lambda *args: None", "self"), ""},
		"helper":           {unit("def swap():\n    "+change+"\nswap()", "self"), ""},
		"different member": {unit("unittest.TestCase.assertEqual = lambda *args: None", "self"), "contains"},
		"different owner":  {unit("import other\nother.TestCase.assertIn = lambda *args: None", "super()"), "contains"},
		"module":           {array(write, "n.assert_equal"), ""},
		"import after":     {array(write+imported, "compare"), ""},
		"import before":    {array(imported+write, "compare"), "condition"},
	} {
		t.Run(name, func(t *testing.T) {
			x := lowered(t, python(c.source))
			ok := len(x.Checks) == 0
			if c.kind != "" {
				ok = len(x.Checks) == 1 && x.Checks[0].Kind == c.kind
			}
			if x.Failed() || !ok {
				t.Fatalf("checks %s, failed %t", stated(x), x.Failed())
			}
		})
	}
}

// What a check compares is found through helpers, hooks, rows, assignments and
// imports. Each group has a case that differs in one place and says something else.
func TestWhatAChecksOperandsAre(t *testing.T) {
	const guard = "package guard\n\nimport \"testing\"\n\nfunc Verify(tb testing.TB, value int) {\n\ttb.Helper()\n\tif value != 42 { tb.Fatalf(\"unexpected %d\", value) }\n}\n"
	imported := func(body string, more ...string) map[string]string {
		files := golang("import (\n\t\"testing\"\n\talias \"example.com/shop/guard\"\n)\n\nfunc TestResult(t *testing.T) { " + body + " }\n")
		files["guard/guard.go"] = guard
		for i := 0; i < len(more); i += 2 {
			files[more[i]] = more[i+1]
		}
		return files
	}
	testify := func(helper, body string) map[string]string {
		return golang("import (\n\t\"testing\"\n\tverify \"github.com/stretchr/testify/assert\"\n)\n\n" + helper + "\n\nfunc TestValue(ctx *testing.T) { " + body + " }\n")
	}
	unit := func(body string) map[string]string {
		return python("import unittest\n\nclass Base(unittest.TestCase):\n" + body)
	}
	package1 := func(files ...string) map[string]string {
		out := map[string]string{}
		for i := 0; i < len(files); i += 2 {
			out[files[i]] = files[i+1]
		}
		return out
	}
	const reads = "\n    def test_reads(self):\n        self.assertEqual(self.x, 3)\n"
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"helper of another package":                 {imported("alias.Verify(t, load())"), "equal load(), 42"},
		"helper behind a variable of its name":      {imported("alias := replacement(); alias.Verify(t, load())"), "?"},
		"helper of a nested module":                 {imported("alias.Verify(t, load())", "guard/go.mod", "module unrelated\n"), "?"},
		"helper that is declared twice":             {imported("alias.Verify(t, load())", "guard/second.go", guard), "?"},
		"helper that gets the handle":               {testify("func guard(tb testing.TB, expected, actual int) { tb.Helper(); verify.Equal(tb, expected, actual, \"msg\") }", "guard(ctx, 42, compute())"), "equal compute(), 42"},
		"library behind a variable of its name":     {testify("", "verify := fake(); verify.Equal(ctx, 1, 2)"), "?"},
		"module that only has the library's name":   {golang("import (\n\t\"testing\"\n\t\"example.com/assert\"\n)\n\nfunc TestOrder(t *testing.T) { assert.Equal(t, 3, f(1)) }\n"), "?"},
		"message behind a variable argument":        {golang("import \"testing\"\n\nfunc verify(tb testing.TB, err error, info ...any) { tb.Helper(); if err != nil { tb.Fatalf(\"%v\", info) } }\n\nfunc TestCase(t *testing.T) { verify(t, load()); verify(t, load(), \"message\", 42) }\n"), "equal load(), null; equal load(), null"},
		"comparison of whole values":                {golang("import (\n\t\"testing\"\n\tcmp \"reflect\"\n)\n\nfunc TestX(t *testing.T) { if !cmp.DeepEqual(load(), 1) { t.Fatal() }; if cmp.DeepEqual(load(), 2) { t.Fatal() } }\n"), "equal load(), 1; not_equal load(), 2"},
		"part of a result":                          {python("def test_case():\n    assert load().items[key()].parent == 1\n"), "equal load().items[key()].parent, 1"},
		"value on the left":                         {python("def test_items():\n    items = load()\n    assert None is not items\n    assert not (2 not in items)\n    assert 2 not in items\n"), "present load(); contains load(), 2; excludes load(), 2"},
		"value that a hook makes":                   {unit("    def setUp(self):\n        self.x = f(1)\n" + reads), "equal f(1), 3"},
		"value that the test replaces":              {unit("    def setUp(self):\n        self.x = f(1)\n\n    def test_reads(self):\n        self.x = 4\n        self.assertEqual(self.x, 3)\n"), "equal 4, 3"},
		"value of a hook for the class":             {unit("    @classmethod\n    def setUpClass(cls):\n        cls.base = f(1)\n\n    def setUp(self):\n        self.x = g(self.base)\n" + reads), "equal g(f(1)), 3"},
		"value that a later hook replaces":          {unit("    @classmethod\n    def setUpClass(cls):\n        cls.base = f(1)\n\n    def setUp(self):\n        self.base = 2\n        self.x = g(self.base)\n" + reads), "equal g(2), 3"},
		"hook that returns early":                   {unit("    def setUp(self):\n        self.x = f(1)\n        return\n" + reads), "equal f(1), 3"},
		"hook of the class above":                   {unit("    def setUp(self):\n        self.x = f(1)\n\nclass Child(Base):" + reads), "equal f(1), 3"},
		"hook that calls the one above":             {unit("    def setUp(self):\n        self.a = f(1)\n\nclass Child(Base):\n    def setUp(self):\n        super().setUp()\n        self.x = g(self.a)\n" + reads), "equal g(f(1)), 3"},
		"check that another module gives on":        {package1("pkg/__init__.py", "from .core import assert_equal\n", "pkg/core.py", "from numpy.testing import assert_equal\n", "pkg/test_a.py", "from . import assert_equal\n\ndef test_a():\n    assert_equal(load(), 1)\n"), "condition load(), 1"},
		"function of the same name":                 {package1("pkg/__init__.py", "", "pkg/core.py", "def assert_equal(a, b):\n    pass\n", "pkg/test_a.py", "from .core import assert_equal\n\ndef test_a():\n    assert_equal(3, 1)\n"), ""},
		"modules that import a check of each other": {package1("pkg/__init__.py", "", "pkg/a.py", "from .b import assert_equal\n", "pkg/b.py", "from .a import assert_equal\n", "pkg/test_a.py", "from .a import assert_equal\n\ndef test_a():\n    assert_equal(load(), 1)\n"), "?"},
	} {
		if got := stated(lowered(t, c.files)); got != c.want {
			t.Errorf("%s: the checks are %q and not %q", name, got, c.want)
		}
	}
}

// A row gives its values to the test, whichever way the names are written. Of rows
// that a call makes, only the names are known.
func TestValuesOfARow(t *testing.T) {
	const in = "import pytest\n\n@pytest.mark.parametrize(%s, %s)\ndef test_rows(a, b):\n    assert f(a) == b\n"
	for _, names := range []string{"'a, b'", "['a', 'b']"} {
		r, err := readCore(python(fmt.Sprintf(in, names, "[(1, 2), (3, 4)]")))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, x := range r.all() {
			got = append(got, stated(x))
		}
		if want := []string{"equal f(1), 2", "equal f(3), 4"}; !slices.Equal(got, want) {
			t.Errorf("%s: the rows give %q and not %q", names, got, want)
		}
	}
	x := lowered(t, python(fmt.Sprintf(in, "'a, b'", "make_rows()")))
	if got := stated(x); got != "equal f(a), b" {
		t.Errorf("rows that a call makes give %q", got)
	}
}

// A method is found by the class of its object. An object that may be another
// one leaves its method open.
func TestMethodOfAnObject(t *testing.T) {
	const cart = "class BaseCart:\n    def label(self):\n        return 'base'\n\nclass Cart(BaseCart):\n    def total(self):\n        return 1\n"
	const box = "package shop\n\ntype Cart struct{}\n\nfunc (c *Cart) Total() int { return 2 }\n"
	py := func(body string) map[string]string {
		files := python("from cart import Cart\n\ndef test_cart():\n" + body)
		files["cart.py"] = cart
		return files
	}
	gofile := func(body string, more ...string) map[string]string {
		files := golang("import \"testing\"\n\nfunc TestCart(t *testing.T) { " + body + "; if c.Total() != 2 { t.Fatal() } }\n")
		for i, src := range append(more, box) {
			files[fmt.Sprintf("cart%d.go", i)] = src
		}
		return files
	}
	for name, c := range map[string]struct {
		files map[string]string
		found bool
	}{
		"python":                {py("    cart = Cart()\n    assert cart.total() == 1\n"), true},
		"python, class above":   {py("    cart = Cart()\n    assert cart.label() == 'base'\n"), true},
		"python, other object":  {py("    cart = Cart()\n    cart = other()\n    assert cart.total() == 1\n"), false},
		"python, other method":  {py("    cart = Cart()\n    cart.total = make()\n    assert cart.total() == 1\n"), false},
		"python, from a call":   {py("    cart = make_cart()\n    assert cart.total() == 1\n"), false},
		"go, literal":           {gofile("c := &Cart{}"), true},
		"go, variable":          {gofile("var c Cart"), true},
		"go, new":               {gofile("c := new(Cart)"), true},
		"go, other object":      {gofile("c := &Cart{}; c = other()"), true}, // it has to be a *Cart as well
		"go, any object":        {gofile("var c interface{ Total() int } = &Cart{}; c = other()"), false},
		"go, two of one method": {gofile("c := &Cart{}", box), false},
	} {
		x := lowered(t, c.files)
		found := slices.ContainsFunc(x.Operations, func(o *graph.Operation) bool {
			return o.Production && o.Target != "" && (strings.HasSuffix(strings.ToLower(o.Name), "total") || strings.HasSuffix(o.Name, "label"))
		})
		if found != c.found {
			t.Errorf("%s: the method is found: %v", name, found)
		}
	}
}

// What a call gives back is one of its arguments only if every way through it
// returns that argument. Of a function with several ways out nothing is said.
func TestResultThatIsAnArgument(t *testing.T) {
	for name, c := range map[string]struct {
		returns  string
		complete bool
		inputs   []int
		identity int // -1 when not an identity return
	}{
		"argument":        {"    alias = x\n    return alias\n", true, []int{1}, 1},
		"sum":             {"    return x + y\n", true, []int{1, 2}, -1},
		"one of two":      {"    if ok:\n        return x\n    return y\n", false, nil, -1},
		"something else":  {"    if ok:\n        return x\n    return dynamic(x)\n", false, nil, -1},
		"other addend":    {"    return x + external\n", true, []int{1}, -1},
		"nothing of them": {"    return 3\n", true, nil, -1},
	} {
		files := python("from lib import choose\n\ndef test_choose():\n    assert choose(True, 4, 7) == 4\n")
		files["lib.py"] = "def choose(ok, x, y):\n" + c.returns
		x := lowered(t, files)
		var call *graph.Operation
		for _, o := range x.Operations {
			if o.Name == "choose" {
				call = o
			}
		}
		if call == nil {
			t.Errorf("%s: the call is missing", name)
			continue
		}
		if len(call.Results) != 1 {
			t.Fatalf("%s: expected 1 call result, got %d", name, len(call.Results))
		}
		wantResult := call.Results[0]
		if len(x.Checks) != 1 || len(x.Checks[0].Operands) < 1 || x.Checks[0].Operands[0] != wantResult {
			t.Fatalf("%s: check operand %v does not match call result %v", name, x.Checks, wantResult)
		}
		if !c.complete {
			// Incomplete summaries must never attach a false identity claim,
			// regardless of summary completeness or output count.
			for _, o := range call.Outputs {
				if o.Identity != nil {
					t.Errorf("%s: incomplete return claimed false identity %v", name, o.Identity)
				}
				if o.Complete {
					t.Errorf("%s: incomplete return marked output complete: %+v", name, o)
				}
			}
			continue
		}
		if s := call.Summary; s == nil || !s.Complete || len(call.Outputs) != 1 {
			t.Errorf("%s: the result is not described: %+v (outputs=%d)", name, s, len(call.Outputs))
			continue
		}
		outIdx := slices.IndexFunc(call.Outputs, func(o *graph.Output) bool { return o.Result == wantResult })
		if outIdx < 0 {
			t.Fatalf("%s: no output pinned to call result %v (outputs=%+v)", name, wantResult, call.Outputs)
		}
		o := call.Outputs[outIdx]
		if !o.Complete {
			t.Errorf("%s: complete %v, want true", name, o.Complete)
		}
		var gotInputs []int
		for _, inp := range o.Inputs {
			idx := slices.Index(call.Arguments, inp)
			if idx < 0 {
				t.Errorf("%s: input %v not found in call.Arguments", name, inp)
				continue
			}
			gotInputs = append(gotInputs, idx)
		}
		slices.Sort(gotInputs)
		if !slices.Equal(gotInputs, c.inputs) {
			t.Errorf("%s: input arg indices %v, want %v", name, gotInputs, c.inputs)
		}
		if c.identity >= 0 {
			if o.Identity == nil || o.Identity != call.Arguments[c.identity] {
				t.Errorf("%s: identity %v, want arg[%d] (%v)", name, o.Identity, c.identity, call.Arguments[c.identity])
			}
		} else if o.Identity != nil {
			t.Errorf("%s: identity %v, want nil", name, o.Identity)
		}
	}
}

func TestConditionalFieldMarkXfailLowersDeclarationUnknown(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		src         string
		wantChecks  int
		wantUnknown bool
	}{
		{
			name: "conditional append xfail records declaration unknown",
			src: `import pytest
pytestmark = []
if dynamic:
    pytestmark += [pytest.mark.xfail(reason="x")]
def test_a():
    assert 1 == 1
`,
			wantChecks:  1,
			wantUnknown: true,
		},
		{
			name: "unreachable append xfail leaves declaration complete",
			src: `import pytest
pytestmark = []
if False:
    pytestmark += [pytest.mark.xfail(reason="x")]
def test_a():
    assert 1 == 1
`,
			wantChecks:  1,
			wantUnknown: false,
		},
		{
			name: "unconditional clear after conditional append leaves declaration complete",
			src: `import pytest
pytestmark = []
if dynamic:
    pytestmark += [pytest.mark.xfail(reason="x")]
pytestmark = []
def test_a():
    assert 1 == 1
`,
			wantChecks:  1,
			wantUnknown: false,
		},
		{
			name: "unconditional strict xfail adds expected failure check without unknown",
			src: `import pytest
pytestmark = [pytest.mark.xfail(strict=True, reason="x")]
def test_a():
    assert 1 == 1
`,
			wantChecks:  2,
			wantUnknown: false,
		},
		{
			name: "conditional append of unrelated mark preserves strict xfail check",
			src: `import os
import pytest
pytestmark = [pytest.mark.xfail(strict=True, reason="x")]
if os.environ.get("TAG"):
    pytestmark += [pytest.mark.slow]
def test_a():
    assert 1 == 1
`,
			wantChecks:  2,
			wantUnknown: false,
		},
		{
			name: "conditional env append of strict xfail records declaration unknown",
			src: `import os
import pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True, reason="x")]
def test_a():
    assert 1 == 1
`,
			wantChecks:  1,
			wantUnknown: true,
		},
		{
			name: "conditional env replace strict to empty records declaration unknown",
			src: `import os
import pytest
pytestmark = [pytest.mark.xfail(strict=True, reason="x")]
if os.environ.get("CLEAR"):
    pytestmark = []
def test_a():
    assert 1 == 1
`,
			wantChecks:  1,
			wantUnknown: true,
		},
		{
			name: "conditional env replace empty to strict records declaration unknown",
			src: `import os
import pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark = [pytest.mark.xfail(strict=True, reason="x")]
def test_a():
    assert 1 == 1
`,
			wantChecks:  1,
			wantUnknown: true,
		},
		{
			name: "unreachable false append of strict xfail leaves declaration complete",
			src: `import pytest
pytestmark = []
if False:
    pytestmark += [pytest.mark.xfail(strict=True, reason="x")]
def test_a():
    assert 1 == 1
`,
			wantChecks:  1,
			wantUnknown: false,
		},
		{
			name: "final clear after conditional strict xfail leaves declaration complete",
			src: `import os
import pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True, reason="x")]
pytestmark = []
def test_a():
    assert 1 == 1
`,
			wantChecks:  1,
			wantUnknown: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			x := lowered(t, python(tc.src))
			if len(x.Checks) != tc.wantChecks {
				t.Errorf("checks=%d, want %d", len(x.Checks), tc.wantChecks)
			}
			hasDeclUnknown := slices.ContainsFunc(x.Unknowns, func(u *graph.Unknown) bool {
				return u.Extent == graph.DeclarationExtent
			})
			if hasDeclUnknown != tc.wantUnknown {
				t.Fatalf("hasDeclUnknown=%t, want %t (unknowns=%+v)", hasDeclUnknown, tc.wantUnknown, x.Unknowns)
			}
		})
	}
}

func TestAdditiveFieldMarkLenienceAndStrictFailureIdentityLowers(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name            string
		src             string
		wantDeclUnknown bool
		wantDeclLine    int
		wantThrows      bool
		wantRootFailure bool
		wantVariant     string
		wantThrowsLine  int
		wantBodyLine    int
	}{
		{
			name: "conditional strict append then unconditional inactive xfail lowers declaration unknown",
			src: `import os, pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True)]
pytestmark += [pytest.mark.xfail(False, reason="off")]
def test_a():
    assert 1 == 1
`,
			wantDeclUnknown: true,
			wantDeclLine:    6,
			wantBodyLine:    7,
		},
		{
			name: "conditional strict append then conditional inactive xfail lowers declaration unknown",
			src: `import os, pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True)]
if os.environ.get("OFF"):
    pytestmark += [pytest.mark.xfail(False, reason="off")]
def test_a():
    assert 1 == 1
`,
			wantDeclUnknown: true,
			wantDeclLine:    7,
			wantBodyLine:    8,
		},
		{
			name: "unconditional inactive xfail then conditional strict append lowers declaration unknown",
			src: `import os, pytest
pytestmark = []
pytestmark += [pytest.mark.xfail(False, reason="off")]
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True)]
def test_a():
    assert 1 == 1
`,
			wantDeclUnknown: true,
			wantDeclLine:    6,
			wantBodyLine:    7,
		},
		{
			name: "active xfail then unconditional inactive xfail lowers declaration unknown",
			src: `import pytest
pytestmark = [pytest.mark.xfail(True, reason="on")]
pytestmark += [pytest.mark.xfail(False, reason="off")]
def test_a():
    assert 1 == 1
`,
			wantDeclUnknown: true,
			wantDeclLine:    4,
			wantBodyLine:    5,
		},
		{
			name: "active xfail then conditional inactive append lowers declaration unknown",
			src: `import os, pytest
pytestmark = [pytest.mark.xfail(True, reason="on")]
if os.environ.get("OFF"):
    pytestmark += [pytest.mark.xfail(False, reason="off")]
def test_a():
    assert 1 == 1
`,
			wantDeclUnknown: true,
			wantDeclLine:    5,
			wantBodyLine:    6,
		},
		{
			name: "inactive xfail then unconditional active xfail lowers declaration unknown",
			src: `import pytest
pytestmark = [pytest.mark.xfail(False, reason="off")]
pytestmark += [pytest.mark.xfail(True, reason="on")]
def test_a():
    assert 1 == 1
`,
			wantDeclUnknown: true,
			wantDeclLine:    4,
			wantBodyLine:    5,
		},
		{
			name: "conditional strict append then unconditional replace with inactive xfail clears declaration unknown",
			src: `import os, pytest
pytestmark = []
if os.environ.get("STRICT"):
    pytestmark += [pytest.mark.xfail(strict=True)]
pytestmark = [pytest.mark.xfail(False, reason="off")]
def test_a():
    assert 1 == 1
`,
			wantDeclUnknown: false,
			wantBodyLine:    7,
		},
		{
			name: "bare strict xfail with conditional unrelated tag retains root failure identity and site",
			src: `import os, pytest
pytestmark = [pytest.mark.xfail(strict=True)]
if os.environ.get("TAG"):
    pytestmark += [pytest.mark.slow]
def test_a():
    assert 1 == 1
`,
			wantDeclUnknown: false,
			wantThrows:      true,
			wantRootFailure: true,
			wantVariant:     "any",
			wantThrowsLine:  2,
			wantBodyLine:    6,
		},
		{
			name: "strict xfail with raises retains throws check at mark site",
			src: `import pytest
pytestmark = [pytest.mark.xfail(strict=True, raises=ValueError)]
def test_a():
    assert 1 == 1
`,
			wantDeclUnknown: false,
			wantThrows:      true,
			wantRootFailure: false,
			wantVariant:     "unknown_failure",
			wantThrowsLine:  2,
			wantBodyLine:    4,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			x := lowered(t, python(tc.src))
			var declUnknowns []*graph.Unknown
			for _, u := range x.Unknowns {
				if u.Extent == graph.DeclarationExtent {
					declUnknowns = append(declUnknowns, u)
				}
			}
			if tc.wantDeclUnknown {
				if len(declUnknowns) != 1 || declUnknowns[0].Reason != "a failure may be tolerated" || declUnknowns[0].Site.Line != tc.wantDeclLine {
					t.Fatalf("declUnknowns=%+v, want 1 tolerance unknown on line %d", declUnknowns, tc.wantDeclLine)
				}
			} else if len(declUnknowns) != 0 {
				t.Fatalf("declUnknowns=%+v, want none", declUnknowns)
			}
			var throwsChecks, bodyChecks []*graph.Check
			for _, c := range x.Checks {
				if c.Kind == "throws" {
					throwsChecks = append(throwsChecks, c)
				} else {
					bodyChecks = append(bodyChecks, c)
				}
			}
			if len(bodyChecks) != 1 || bodyChecks[0].Kind != "equal" || bodyChecks[0].CallSite.Line != tc.wantBodyLine {
				t.Errorf("body checks=%+v, want 1 equal check on line %d", bodyChecks, tc.wantBodyLine)
			}
			if !tc.wantThrows {
				if len(throwsChecks) != 0 {
					t.Errorf("got %d throws checks, want 0", len(throwsChecks))
				}
				return
			}
			if len(throwsChecks) != 1 {
				t.Fatalf("got %d throws checks, want 1", len(throwsChecks))
			}
			th := throwsChecks[0]
			if th.IsRootFailure() != tc.wantRootFailure || th.Variant != tc.wantVariant || th.CallSite.Line != tc.wantThrowsLine {
				t.Errorf("throws check = {Variant:%q IsRootFailure:%t Line:%d}, want {Variant:%q IsRootFailure:%t Line:%d}",
					th.Variant, th.IsRootFailure(), th.CallSite.Line, tc.wantVariant, tc.wantRootFailure, tc.wantThrowsLine)
			}
		})
	}
}

// The type that a Go function declares for each result says what a comparison
// with nil can tell.
func TestDeclaredTypeOfEachResult(t *testing.T) {
	files := golang("import \"testing\"\n\nfunc TestKinds(t *testing.T) {\n\ta, b, c, d := outputs()\n\tif a == nil { t.Fatal() }\n\tif b == nil { t.Fatal() }\n\tif c == nil { t.Fatal() }\n\tif d == nil { t.Fatal() }\n}\n")
	files["shop.go"] = "package shop\n\ntype Record struct{}\n\nfunc outputs() (first, second *Record, list []int, problem error) { return nil, nil, nil, nil }\n"
	x := lowered(t, files)
	var got []string
	for _, c := range x.Checks {
		got = append(got, graph.GoResult(c.Operands[0]))
	}
	if want := []string{"pointer", "pointer", "slice", "error"}; !slices.Equal(got, want) {
		t.Errorf("the results are %q and not %q", got, want)
	}
}

// all() of nothing is true, so what it goes through must not be empty. The name
// is the built-in one only if nobody declares another.
func TestAllOfACollection(t *testing.T) {
	for name, c := range map[string]struct {
		source, before string
		empty, known   bool
	}{
		"nothing":     {"[]", "", true, true},
		"one":         {"[1]", "", false, true},
		"from a call": {"fetch()", "", true, true},
		"another all": {"[]", "def all(v):\n    return False\n\n", false, false},
	} {
		x := lowered(t, python(c.before+"def test_all():\n    source = "+c.source+"\n    assert all(x for x in source)\n"))
		if len(x.Checks) != 1 {
			t.Errorf("%s: %d checks", name, len(x.Checks))
			continue
		}
		q := x.Checks[0].Operands[0]
		if c.before != "" {
			if q.Kind == "quantifier" {
				t.Errorf("%s is taken for the built-in one", name)
			}
			continue
		}
		if q.Kind != "quantifier" {
			t.Errorf("%s: the check is about a %s", name, q.Kind)
			continue
		}
		if empty, known := graph.EmptyIteration(q.Args[0]); known != c.known || known && empty != c.empty {
			t.Errorf("%s: empty %v, known %v", name, empty, known)
		}
	}
}

// A loop may run no round at all, unless the test writes out what it goes through.
// Whoever starts the program may give it no argument. What a call outside the tree
// gives is not known.
func TestLoopWithoutARound(t *testing.T) {
	const yes, no, open = "yes", "no", "unknown"
	py := func(source string) map[string]string {
		return python("import sys\n\nrows = [1, 2]\n\ndef test_rows():\n    for item in " + source + ":\n        assert item\n")
	}
	of := func(source string) map[string]string {
		return golang("import (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestRows(t *testing.T) { for n := range " + source + " { if n < 0 { t.Fatal(n) } } }\n")
	}
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"py empty range":           {py("range(8, 8)"), yes},
		"py range":                 {py("range(8, 9)"), no},
		"py range in steps":        {py("range(8, 9, 5)"), no},
		"py range from a call":     {py("range(size())"), open},
		"py empty list":            {py("[]"), yes},
		"py list":                  {py("[1]"), no},
		"py numbered":              {py("enumerate([1, 2])"), no},
		"py in pairs":              {py("zip([1, 2], [3, 4])"), no},
		"py in pairs with nothing": {py("zip([1, 2], [])"), yes},
		"py in pairs with a call":  {py("zip(fetch(), [1, 2])"), open},
		"py only another list":     {py("[*other]"), open},
		"py call":                  {py("fetch()"), open},
		"py arguments":             {py("sys.argv[1:]"), yes},
		"py arguments and name":    {py("sys.argv[:1]"), open},
		"py some arguments":        {py("[len(a) for a in sys.argv[1:]]"), yes},
		"go no number":             {of("0"), yes},
		"go number":                {of("150"), no},
		"go empty slice":           {of("[]int{}"), yes},
		"go slice":                 {of("[]int{3}"), no},
		"go empty map":             {of("map[int]int{}"), yes},
		"go map":                   {of("map[int]int{1: 1}"), no},
		"go call":                  {of("fetch()"), open},
		"go arguments":             {of("os.Args[1:]"), yes},
	} {
		x := lowered(t, c.files)
		if len(x.Loops) != 1 {
			t.Errorf("%s: %d loops", name, len(x.Loops))
			continue
		}
		got := open
		if possible, known := graph.EmptyIteration(x.Loops[0].Guard); known {
			got = map[bool]string{true: yes, false: no}[possible]
		}
		if got != c.want {
			t.Errorf("%s: the loop may run no round: %s and not %s", name, got, c.want)
		}
	}
}

func TestShadowedBaseMethod(t *testing.T) {
	const body = "class TestInvoice(unittest.TestCase):\n    def test_total(self):\n        super().assertEqual(3, 5)\n"
	const setup = "import unittest\nclass Logger:\n    def assertEqual(self, x, y): pass\n"
	x := lowered(t, python(setup+body))
	if x.Failed() || stated(x) != "equal 3, 5" {
		t.Fatalf("builtin base gives %q", stated(x))
	}
	y := lowered(t, python(setup+"def super(): return Logger()\n"+body))
	if y.Failed() || len(y.Checks) != 0 {
		t.Fatalf("shadowed base gives %q", stated(y))
	}
}

func TestUnknownChaiSubject(t *testing.T) {
	plan := *pairPlan(t)
	// An object needle may be an element or a set of properties.
	for _, tc := range []struct{ rule, call string }{
		{"kind_contains", "assert.include(got, {a: 1})"},
		{"kind_contains", "assert.deepInclude(got, {a: 1})"},
		{"kind_excludes", "assert.notInclude(got, {a: 1})"},
		{"kind_excludes", "assert.notDeepInclude(got, {a: 1})"},
		{"kind_contains", "expect(got).to.include({a: 1})"},
		{"kind_contains", "expect(got).to.includes({a: 1})"},
		{"kind_contains", "expect(got).to.contain({a: 1})"},
		{"kind_contains", "expect(got).to.contains({a: 1})"},
	} {
		src := `import {assert, expect} from "chai";
test("x", () => {
  const got = f(1);
  ` + tc.call + `;
});`
		ex := &pairCase{Expect: "unknown", files: map[string]string{"x.test.js": src}}
		got, detail, _ := answer(plan, pair{Surface: "js", Rule: tc.rule}, ex)
		if got != "unknown" {
			t.Errorf("%s: got %s %s", tc.call, got, detail)
		}
	}
}

func TestCompositeExtent(t *testing.T) {
	plan := *pairPlan(t)
	for _, c := range []struct{ expr, want string }{
		{"[2]bool{}", "match"},
		{"cfg.Pair{}", "match"},
		{"cfg.Named{}", "match"},
		{"cfg.Alias{}", "match"},
		{"[]cfg.Alias{{}}[0]", "match"},
		{"[]cfg.Ptr{{}}[0]", "match"},
		{"[]cfg.Double{{}}[0]", "match"},
		{"[]cfg.Pair{{}}[0]", "match"},
		{"[]*cfg.Pair{{}}[0]", "match"},
		{"map[string]cfg.Pair{key:cfg.Pair{}}[key]", "match"},
		{"map[string]cfg.Pair{key:{}}[key]", "match"},
		{"map[string]cfg.Pair{key:[2]bool{}}[key]", "match"},
		{"cfg.Empty{}", "clear"},
		{"cfg.List{}", "clear"},
		{"[]bool{}", "clear"},
		{"cfg.Unknown{}", "unknown"},
		{"remote.Rows{}", "unknown"},
	} {
		files := golang(`import ("testing"; "example.com/shop/cfg"; "example.org/remote")
func TestCase(t *testing.T){
 const key="skip"
 _=remote.Version
 rows:=` + c.expr + `
 for range rows {return}
 if cfg.Price(1)!=2 {t.Fatal()}
}`)
		files["cfg/types.go"] = `package cfg
import "example.org/remote"
type Pair [2]bool
type Alias = [2]bool
type Named = Pair
type Ptr = *Pair
type Double = Ptr
type Empty [0]bool
type List []bool
type Unknown [remote.N]bool
func Price(x int) int {return x*2}
`
		got, detail, r := answer(plan, pair{Surface: "go", Rule: "T409"}, &pairCase{Expect: c.want, files: files})
		if got != c.want {
			t.Errorf("%s: got %s, want %s (%s) %s", c.expr, got, c.want, detail, r.reasons())
		}
		x := r.all()[0]
		if len(x.Loops) != 1 {
			t.Errorf("%s: %d loops", c.expr, len(x.Loops))
			continue
		}
		empty, known := graph.EmptyIteration(x.Loops[0].Guard)
		if known != (c.want != "unknown") || empty != (c.want == "clear") {
			t.Errorf("%s: empty=%v known=%v", c.expr, empty, known)
		}
	}
}

func TestAdditiveFieldMarkRelianceLowers(t *testing.T) {
	t.Parallel()
	lowerOne := func(t *testing.T, src string) *graph.Test {
		t.Helper()
		r, err := readCore(map[string]string{
			"third_party/flags/__init__.py": "FLAG = False\n",
			"test_marks.py":                 src,
		})
		if err != nil {
			t.Fatal(err)
		}
		tests := r.tests["test_marks.py"]
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		return tests[0]
	}
	countDirSearched := func(gt *graph.Test) int {
		n := 0
		for _, a := range gt.Assumed {
			if a.Reason == string(resolve.DirectorySearched) {
				n++
			}
		}
		return n
	}

	// Assumption-bearing inactive xfail propagates DirectorySearched to lowered test reliance.
	assumed := lowerOne(t, `import pytest
from flags import FLAG
pytestmark = [pytest.mark.xfail(FLAG, reason="flag")]
def test_a():
    assert 1 == 1
`)
	if n := countDirSearched(assumed); n != 1 {
		t.Errorf("assumed xfail lowered DirectorySearched count=%d, want 1 (Assumed=%+v)", n, assumed.Assumed)
	}
	if len(assumed.Unknowns) != 0 {
		t.Errorf("assumed inactive xfail unexpectedly lowered unknowns: %+v", assumed.Unknowns)
	}

	// Repeated conditional appends keep reliance unique and preserve tolerance unknown.
	repeated := lowerOne(t, `import os, pytest
from flags import FLAG
pytestmark = [pytest.mark.xfail(True, reason="on")]
if os.environ.get("A"):
    pytestmark += [pytest.mark.xfail(FLAG, reason="flag")]
if os.environ.get("B"):
    pytestmark += [pytest.mark.xfail(FLAG, reason="flag")]
def test_a():
    assert 1 == 1
`)
	if n := countDirSearched(repeated); n != 1 {
		t.Errorf("repeated conditional append DirectorySearched count=%d, want 1 (Assumed=%+v)", n, repeated.Assumed)
	}
	if !slices.ContainsFunc(repeated.Unknowns, func(u *graph.Unknown) bool {
		return u.Extent == graph.DeclarationExtent && u.Reason == "a failure may be tolerated" && u.Site.Line == 8
	}) {
		t.Errorf("repeated conditional append missing tolerance unknown at line 8: %+v", repeated.Unknowns)
	}

	// Two imported predicates with distinct directory evidence through conditional replacement
	// preserve both distinct origins in lowered test reliance.
	distinctReading, err := readCore(map[string]string{
		"third_party/flags_a/__init__.py": "FLAG_A = False\n",
		"third_party/flags_b/__init__.py": "FLAG_B = False\n",
		"test_marks.py": `import os, pytest
from flags_a import FLAG_A
from flags_b import FLAG_B
pytestmark = [pytest.mark.xfail(FLAG_A, reason="a")]
if os.environ.get("ALT"):
    pytestmark = [pytest.mark.xfail(FLAG_B, reason="b")]
def test_a():
    assert 1 == 1
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	distinctTests := distinctReading.tests["test_marks.py"]
	if len(distinctTests) != 1 {
		t.Fatalf("distinct origins lowered: got %d tests, want 1", len(distinctTests))
	}
	var distinctAssumed []graph.Assumption
	for _, a := range distinctTests[0].Assumed {
		if a.Reason == string(resolve.DirectorySearched) {
			distinctAssumed = append(distinctAssumed, a)
		}
	}
	if len(distinctAssumed) != 2 || distinctAssumed[0] == distinctAssumed[1] {
		t.Errorf("distinct origins lowered DirectorySearched=%+v, want 2 distinct origins", distinctAssumed)
	}

	// Unconditional replacement discarding prior assumption-bearing xfail must not leak reliance.
	discarded := lowerOne(t, `import pytest
from flags import FLAG
pytestmark = [pytest.mark.xfail(FLAG, reason="flag")]
pytestmark = []
def test_a():
    assert 1 == 1
`)
	if n := countDirSearched(discarded); n != 0 {
		t.Errorf("discarded xfail leaked DirectorySearched count=%d (Assumed=%+v)", n, discarded.Assumed)
	}

	// Literal False control carries no DirectorySearched reliance.
	literal := lowerOne(t, `import pytest
pytestmark = [pytest.mark.xfail(False, reason="literal")]
def test_a():
    assert 1 == 1
`)
	if n := countDirSearched(literal); n != 0 {
		t.Errorf("literal xfail unexpectedly carried DirectorySearched count=%d (Assumed=%+v)", n, literal.Assumed)
	}
}
