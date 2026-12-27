package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func TestProtectsSummaryBoundedAndRetainsEffects(t *testing.T) {
	lowerPair := func(prodSrc, testSrc string) *graph.Test {
		t.Helper()
		lang, ok := language.ForPath("test_a.py")
		if !ok {
			t.Fatal("no python surface")
		}
		prodTree, err := syntax.Parse("src/lib.py", lang, []byte(prodSrc))
		if err != nil {
			t.Fatal(err)
		}
		testTree, err := syntax.Parse("tests/test_a.py", lang, []byte(testSrc))
		if err != nil {
			t.Fatal(err)
		}
		set := frameworks.Builtin()
		l := New(resolve.New([]*syntax.Tree{prodTree, testTree}, nil, set, nil), set, nil)
		tests, _, err := l.File(testTree, graph.FileLimit)
		if err != nil || len(tests) != 1 {
			t.Fatalf("%d tests and %v", len(tests), err)
		}
		return tests[0]
	}

	const prod = `import contextlib

def safe_op(x):
    with contextlib.suppress(AttributeError):
        return x.missing

def throwing_op(x):
    with contextlib.suppress(AttributeError):
        x.missing
    raise ValueError("bad")

def mutating_op(box):
    with contextlib.suppress(AttributeError):
        box[0] = 1

def callback_op(cb):
    with contextlib.suppress(AttributeError):
        cb()
`

	gt := lowerPair(prod, "from src.lib import safe_op\n\ndef test_a():\n    safe_op(object())\n    assert 1 == 1\n")
	if gt.Cost.Entered != 0 {
		t.Errorf("production suppress entered %d work, want 0", gt.Cost.Entered)
	}
	var sawSafe bool
	for _, op := range gt.Operations {
		if op.Name == "safe_op" {
			sawSafe = true
			if op.Total {
				t.Errorf("production suppress marked Total=true, want false")
			}
		}
	}
	if !sawSafe {
		t.Errorf("safe_op operation not recorded")
	}

	gt = lowerPair(prod, "from src.lib import throwing_op\n\ndef test_a():\n    try:\n        throwing_op(object())\n    except ValueError:\n        return\n")
	if gt.Cost.Entered != 0 {
		t.Errorf("throwing production suppress entered %d work, want 0", gt.Cost.Entered)
	}
	if got := returned(gt); got == never {
		t.Errorf("throwing production suppress lost throw: returns %s, want maybe or always", got)
	}

	gt = lowerPair(prod, "from src.lib import callback_op\n\ndef test_a():\n    def cb():\n        assert 1 == 2\n    callback_op(cb)\n")
	if len(gt.Checks) != 1 {
		t.Fatalf("callback check lost: got %d checks, want 1", len(gt.Checks))
	}

	mut := lowerPair(prod, "from src.lib import mutating_op\n\ndef test_a():\n    box = [0]\n    mutating_op(box)\n    if box[0] == 0:\n        return\n")
	ctrl := lowerPair(prod, "def test_a():\n    box = [0]\n    if box[0] == 0:\n        return\n")
	if returned(mut) != maybe || returned(ctrl) != always {
		t.Errorf("mutation under production suppress: mut=%s (want %s), ctrl=%s (want %s)", returned(mut), maybe, returned(ctrl), always)
	}

	suppressed := testOf(t, "py", "try:\n    helper()\nexcept ValueError:\n    return",
		"import contextlib\ndef helper():\n    with contextlib.suppress(ValueError):\n        raise ValueError()")
	propagated := testOf(t, "py", "try:\n    helper()\nexcept TypeError:\n    return",
		"import contextlib\ndef helper():\n    with contextlib.suppress(ValueError):\n        raise TypeError()")
	if got := returned(suppressed); got != never {
		t.Errorf("matching exception not suppressed in helper: returns %s, want %s", got, never)
	}
	if got := returned(propagated); got != always {
		t.Errorf("nonmatching exception not propagated from helper: returns %s, want %s", got, always)
	}
}

func TestAnnotatedDecoratorSoundness(t *testing.T) {
	mut := testOf(t, "py", "global n\nn = 1\n@functools.wraps(choose())\ndef f():\n    pass\nif n == 1:\n    return",
		"import functools\nn = 0\ndef choose():\n    global n\n    n = 2\n    return lambda: None")
	plain := testOf(t, "py", "global n\nn = 1\n@functools.wraps(base)\ndef f():\n    pass\nif n == 1:\n    return",
		"import functools\nn = 0\ndef base():\n    pass")
	if returned(mut) != maybe || returned(plain) != always {
		t.Errorf("factory arg mutation: mut=%s (want %s), plain=%s (want %s)", returned(mut), maybe, returned(plain), always)
	}

	checksArg := testOf(t, "py", "@functools.wraps(choose())\ndef f():\n    pass",
		"import functools\ndef choose():\n    assert 1 == 2\n    return lambda: None")
	plainNoCheck := testOf(t, "py", "@functools.wraps(base)\ndef f():\n    pass",
		"import functools\ndef base():\n    pass")
	if len(checksArg.Checks) != 1 || len(plainNoCheck.Checks) != 0 {
		t.Errorf("factory arg assertion: got %d checks (want 1), control %d (want 0)", len(checksArg.Checks), len(plainNoCheck.Checks))
	}

	throwsArg := testOf(t, "py", "try:\n    @functools.wraps(choose())\n    def f():\n        pass\nexcept ValueError:\n    return",
		"import functools\ndef choose():\n    raise ValueError('boom')")
	plainNoThrow := testOf(t, "py", "try:\n    @functools.wraps(base)\n    def f():\n        pass\nexcept ValueError:\n    return",
		"import functools\ndef base():\n    pass")
	if returned(throwsArg) != always || returned(plainNoThrow) != never {
		t.Errorf("factory arg throw: throws=%s (want %s), plain=%s (want %s)", returned(throwsArg), always, returned(plainNoThrow), never)
	}

	const sessionMethods = "    def __enter__(self):\n        return self\n    def __exit__(self, *a):\n        return None\n"
	const quietDef = "import typing\ndef quiet(cls):\n    cls.__exit__ = lambda self, *a: True\n    return cls\n"
	for _, tc := range []struct {
		name, body, rest, want string
	}{
		{"module @quiet", "with Session():\n    raise ValueError()\nreturn", quietDef + "@quiet\nclass Session:\n" + sessionMethods, maybe},
		{"module undecorated", "with Session():\n    raise ValueError()\nreturn", quietDef + "class Session:\n" + sessionMethods, never},
		{"module @typing.final", "with Session():\n    raise ValueError()\nreturn", quietDef + "@typing.final\nclass Session:\n" + sessionMethods, never},
		{"local @quiet", "@quiet\nclass Session:\n" + sessionMethods + "with Session():\n    raise ValueError()\nreturn", quietDef, maybe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := returned(testOf(t, "py", tc.body, tc.rest)); got != tc.want {
				t.Errorf("%s: returns %s, want %s", tc.name, got, tc.want)
			}
		})
	}
	for _, tc := range []struct {
		name, body string
		wantOpen   bool
	}{
		{"local @quiet unknown", "@quiet\nclass Session:\n" + sessionMethods, true},
		{"local undecorated clean", "class Session:\n" + sessionMethods, false},
		{"local @typing.final clean", "@typing.final\nclass Session:\n" + sessionMethods, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gt := testOf(t, "py", tc.body, quietDef)
			hasDec := slices.ContainsFunc(gt.Unknowns, func(u *graph.Unknown) bool { return u.Reason == "an unmodeled decorator" })
			if hasDec != tc.wantOpen {
				t.Errorf("%s: unmodeled decorator unknown=%v, want %v", tc.name, hasDec, tc.wantOpen)
			}
		})
	}

	lockTest := testOf(t, "py", "with threading.Lock():\n    raise ValueError()\nreturn", "import threading")
	if got := returned(lockTest); got != never {
		t.Errorf("threading.Lock with raise: returns %s, want %s", got, never)
	}
	for _, op := range lockTest.Operations {
		if op.Setup {
			t.Errorf("threading.Lock operation %q set Setup=true, want false", op.Name)
		}
	}

	cmTest := testOf(t, "py", "with open_it() as got:\n    assert got",
		"from contextlib import contextmanager\n@contextmanager\ndef open_it():\n    yield 0")
	if len(cmTest.Checks) != 1 || len(cmTest.Checks[0].Operands) == 0 {
		t.Fatalf("resolved @contextmanager: got %d checks, want 1 with operand", len(cmTest.Checks))
	}
	if op := cmTest.Checks[0].Operands[0]; op.Kind != "opened" || !op.Unknown {
		t.Errorf("resolved @contextmanager: operand=%+v, want opened+unknown", op)
	}

	for name, rest := range map[string]string{
		"replacing @tolerant":                "def tolerant(f):\n    return lambda: 0\n@tolerant\ndef open_it():\n    yield 0",
		"shadowed @contextmanager":           "def contextmanager(f):\n    return lambda: 0\n@contextmanager\ndef open_it():\n    yield 0",
		"stacked @tolerant over @cm":         "from contextlib import contextmanager\ndef tolerant(f):\n    return lambda: 0\n@tolerant\n@contextmanager\ndef open_it():\n    yield 0",
		"stacked @cm over @tolerant":         "from contextlib import contextmanager\ndef tolerant(f):\n    return lambda: 0\n@contextmanager\n@tolerant\ndef open_it():\n    yield 0",
		"ordinary resource row @nullcontext": "from contextlib import nullcontext\n@nullcontext\ndef open_it():\n    yield 0",
	} {
		gt := testOf(t, "py", "got = open_it()\nassert got", rest)
		if len(gt.Checks) != 1 || len(gt.Checks[0].Operands) == 0 {
			t.Fatalf("%s on generator: got %d checks, want 1 with operand", name, len(gt.Checks))
		}
		if gt.Checks[0].Operands[0].AlwaysTruthy() {
			t.Errorf("%s on generator: AlwaysTruthy=true, want false (opaque)", name)
		}
	}

	directFactory := testOf(t, "py", "with contextmanager(open_it):\n    raise ValueError()\nreturn",
		"from contextlib import contextmanager\ndef open_it():\n    yield 0")
	if got := returned(directFactory); got != maybe {
		t.Errorf("direct contextmanager(open_it) in with: returns %s, want %s (factory, not open resource)", got, maybe)
	}

	plainGen := testOf(t, "py", "got = open_it()\nassert got",
		"def open_it():\n    yield 0")
	if len(plainGen.Checks) != 1 || len(plainGen.Checks[0].Operands) == 0 {
		t.Fatalf("undecorated generator: got %d checks, want 1 with operand", len(plainGen.Checks))
	}
	if !plainGen.Checks[0].Operands[0].AlwaysTruthy() {
		t.Errorf("undecorated generator: AlwaysTruthy=false, want true (postponed generator)")
	}

	// Bare @functools.wraps returns a partial rather than the target function,
	// so it must NOT preserve identity, unlike @functools.wraps(base).
	bareWraps := testOf(t, "py", "try:\n    f()\nexcept ValueError:\n    return",
		"import functools\n@functools.wraps\ndef f():\n    raise ValueError('boom')")
	calledWraps := testOf(t, "py", "try:\n    f()\nexcept ValueError:\n    return",
		"import functools\ndef base():\n    pass\n@functools.wraps(base)\ndef f():\n    raise ValueError('boom')")
	plainWraps := testOf(t, "py", "try:\n    f()\nexcept ValueError:\n    return",
		"def f():\n    raise ValueError('boom')")
	if returned(bareWraps) != maybe || returned(calledWraps) != always || returned(plainWraps) != always {
		t.Errorf("bare vs called @functools.wraps: bare=%s (want %s), called=%s (want %s), plain=%s (want %s)",
			returned(bareWraps), maybe, returned(calledWraps), always, returned(plainWraps), always)
	}

	// A decorated method inside a local class must NOT be marked as an uninvoked
	// local helper check merely because functions.class creates a lambda for it.
	decMethod := testOf(t, "py", "class C:\n    @typing.final\n    def check(self):\n        assert 1 == 2\nassert 1 == 1", "import typing")
	for _, ck := range decMethod.Checks {
		if decMethod.IsIdle(ck) {
			t.Errorf("decorated class method check at line %d falsely marked idle/uninvoked", ck.Span.Line)
		}
	}
}

func TestResourceExitSuppressionControls(t *testing.T) {
	// Definite True suppresses; definite False/None propagates; unknown decision
	// leaves post-block check unknown while keeping pre-block check modeled.
	for _, tc := range []struct {
		name, exitBody string
		wantAfterOn    bool
		wantAfterKnow  bool
	}{
		{"definite True", "return True", true, true},
		{"definite False", "return False", false, true},
		{"definite None", "return None", false, true},
		{"implicit None (pass)", "pass", false, true},
		{"bare return", "return", false, true},
		{"unknown decision", "return decide()", false, false},
		{"conditional return", "if cond:\n            return True\n        return False", false, false},
		{"finally override", "try:\n            return False\n        finally:\n            return True", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rest := "cond = False\nclass Q:\n    def __enter__(self):\n        return self\n    def __exit__(self, *a):\n        " + tc.exitBody
			gt := testOf(t, "py", "assert 1 == 1\nwith Q():\n    raise ValueError()\nassert 2 == 2", rest)
			if len(gt.Checks) != 2 {
				t.Fatalf("got %d checks, want 2", len(gt.Checks))
			}
			if on, known := gt.OnModeledPath(gt.Checks[0]); !on || !known {
				t.Errorf("pre-block check: on=%v known=%v, want true, true", on, known)
			}
			if on, known := gt.OnModeledPath(gt.Checks[1]); on != tc.wantAfterOn || known != tc.wantAfterKnow {
				t.Errorf("post-block check: on=%v known=%v, want %v, %v", on, known, tc.wantAfterOn, tc.wantAfterKnow)
			}
		})
	}

	// An __exit__ that independently raises after a normal body makes a
	// following check unreachable while keeping the preceding check modeled,
	// paired with a normal cleanup control; builtin open(...) propagates body
	// exceptions rather than suppressing them.
	for _, tc := range []struct {
		name, body, rest string
		wantAfterOn      bool
		wantAfterKnow    bool
	}{
		{
			"cleanup raises independently",
			"assert 1 == 1\nwith Q():\n    pass\nassert 2 == 2",
			"class Q:\n    def __enter__(self):\n        return self\n    def __exit__(self, *a):\n        raise RuntimeError()",
			false, true,
		},
		{
			"normal cleanup control",
			"assert 1 == 1\nwith Q():\n    pass\nassert 2 == 2",
			"class Q:\n    def __enter__(self):\n        return self\n    def __exit__(self, *a):\n        pass",
			true, true,
		},
		{
			"builtin open propagates body failure",
			"assert 1 == 1\nwith open('a'):\n    raise ValueError()\nassert 2 == 2",
			"",
			false, true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gt := testOf(t, "py", tc.body, tc.rest)
			if len(gt.Checks) != 2 {
				t.Fatalf("got %d checks, want 2", len(gt.Checks))
			}
			if on, known := gt.OnModeledPath(gt.Checks[0]); !on || !known {
				t.Errorf("pre-block check: on=%v known=%v, want true, true", on, known)
			}
			if on, known := gt.OnModeledPath(gt.Checks[1]); on != tc.wantAfterOn || known != tc.wantAfterKnow {
				t.Errorf("post-block check: on=%v known=%v, want %v, %v", on, known, tc.wantAfterOn, tc.wantAfterKnow)
			}
		})
	}

	// Conditional __enter__ returning a different value before `return self` must
	// not be treated as unconditionally binding self.
	condEnter := testOf(t, "py", "q = Q()\nq.n = 1\nwith q as got:\n    if got.n == 1:\n        return",
		"cond = False\nclass Other:\n    n = 2\nclass Q:\n    def __enter__(self):\n        if cond:\n            return Other()\n        return self\n    def __exit__(self, *a):\n        return False")
	straightEnter := testOf(t, "py", "q = Q()\nq.n = 1\nwith q as got:\n    if got.n == 1:\n        return",
		"class Q:\n    def __enter__(self):\n        return self\n    def __exit__(self, *a):\n        return False")
	rebindEnter := testOf(t, "py", "q = Q()\nq.n = 1\nwith q as got:\n    if got.n == 1:\n        return",
		"class Other:\n    n = 2\nclass Q:\n    def __enter__(self):\n        self = Other()\n        return self\n    def __exit__(self, *a):\n        return False")
	if returned(condEnter) != maybe || returned(rebindEnter) != maybe || returned(straightEnter) != always {
		t.Errorf("conditional/rebound __enter__: cond=%s rebind=%s (want %s), straight=%s (want %s)",
			returned(condEnter), returned(rebindEnter), maybe, returned(straightEnter), always)
	}
}

func TestStaticMethodHelperControls(t *testing.T) {
	lowerClassTest := func(src string) *graph.Test {
		t.Helper()
		lang, ok := language.ForPath("test_a.py")
		if !ok {
			t.Fatal("no python surface")
		}
		tr, err := syntax.Parse("tests/test_a.py", lang, []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		set := frameworks.Builtin()
		l := New(resolve.New([]*syntax.Tree{tr}, nil, set, nil), set, nil)
		tests, _, err := l.File(tr, graph.FileLimit)
		if err != nil || len(tests) != 1 {
			t.Fatalf("%d tests and %v", len(tests), err)
		}
		return tests[0]
	}

	// Instance and class calls to a resolved @staticmethod helper recover its
	// check and bind arguments without shifting an implicit self receiver.
	for _, tc := range []struct {
		name string
		call string
	}{
		{"instance call", "self"},
		{"class call", "TestSuite"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkSrc := `class TestSuite:
    @staticmethod
    def check(a, b):
        assert a == b

    def test_case(self):
        ` + tc.call + `.check(1, 2)
`
			gt := lowerClassTest(checkSrc)
			if len(gt.Checks) != 1 {
				t.Fatalf("%s: got %d checks, want 1", tc.name, len(gt.Checks))
			}

			argSrc := `class TestSuite:
    @staticmethod
    def verify_args(a, b):
        if a == 1 and b == 2:
            raise ValueError()

    def test_case(self):
        try:
            ` + tc.call + `.verify_args(1, 2)
        except ValueError:
            return
`
			if got := returned(lowerClassTest(argSrc)); got != always {
				t.Errorf("%s: argument binding returned %s, want %s (no implicit self shift)", tc.name, got, always)
			}
		})
	}

	// Shadowed staticmethod, stacked replacing decorators (both orders), and
	// non-class @staticmethod must remain replaced/unknown.
	for _, tc := range []struct {
		name string
		src  string
	}{
		{
			"shadowed staticmethod",
			`def staticmethod(fn):
    return lambda *a: None

class TestSuite:
    @staticmethod
    def check(a, b):
        assert a == b

    def test_case(self):
        self.check(1, 2)
`,
		},
		{
			"stacked replace over staticmethod",
			`def replace(fn):
    return lambda *a: None

class TestSuite:
    @replace
    @staticmethod
    def check(a, b):
        assert a == b

    def test_case(self):
        self.check(1, 2)
`,
		},
		{
			"stacked staticmethod over replace",
			`def replace(fn):
    return lambda *a: None

class TestSuite:
    @staticmethod
    @replace
    def check(a, b):
        assert a == b

    def test_case(self):
        self.check(1, 2)
`,
		},
		{
			"non-class staticmethod",
			`@staticmethod
def check(a, b):
    assert a == b

def test_case():
    check(1, 2)
`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gt := lowerClassTest(tc.src)
			if len(gt.Checks) != 0 {
				t.Errorf("%s: got %d checks, want 0 (replaced/opaque)", tc.name, len(gt.Checks))
			}
		})
	}
}
