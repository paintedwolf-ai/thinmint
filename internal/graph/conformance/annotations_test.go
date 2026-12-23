package conformance_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// settled says that a value is known, and so is all that it comes from.
func settled(v *graph.Value) bool {
	seen := map[*graph.Value]bool{}
	var known func(v *graph.Value) bool
	known = func(v *graph.Value) bool {
		if v == nil || seen[v] {
			return true
		}
		seen[v] = true
		if v.Unknown || v.Origin != nil && v.Origin.Unknown || !known(v.Receiver) {
			return false
		}
		return !slices.ContainsFunc(slices.Concat(v.Args, v.Deps), func(d *graph.Value) bool { return !known(d) })
	}
	return known(v)
}

// TestAnnotationOfTheLibrary asks what a call of a function means under an
// annotation of Python's library. Each one that leaves something certain stands
// beside one that does not.
func TestAnnotationOfTheLibrary(t *testing.T) {
	const twice = "    a = make()\n    a[0] = 2\n    c = make()\n"
	for name, c := range map[string]struct {
		above, body, read string
		known             bool
	}{
		"wraps runs the function each time":   {"@functools.wraps(print)\ndef make():\n    return [1]\n", twice, "c[0]", true},
		"another annotation may replace it":   {"@given\ndef make():\n    return [1]\n", twice, "c[0]", false},
		"a cache can give the kept object":    {"@functools.cache\ndef make():\n    return [1]\n", twice, "c[0]", false},
		"so can one with a size":              {"@functools.lru_cache(maxsize=2)\ndef make():\n    return [1]\n", twice, "c[0]", false},
		"wraps changes the name":              {"@functools.wraps(print)\ndef make():\n    return 1\n", "", "make.__name__", false},
		"final":                               {"@typing.final\ndef make():\n    return [1]\n", twice, "c[0]", true},
		"a deprecated one may fail first":     {"@warnings.deprecated('a')\ndef make():\n    return [1]\n", twice, "c[0]", false},
		"what overload marks is replaced":     {"@typing.overload\ndef make(): ...\ndef make():\n    return [1]\n", twice, "c[0]", true},
		"an abstract method, called by super": {"class A(abc.ABC):\n    @abc.abstractmethod\n    def make(self):\n        return [1]\n\nclass B(A):\n    def make(self):\n        return super().make()\n", "    c = B().make()\n", "c[0]", true},
		"a static method":                     {"class A:\n    @staticmethod\n    def make():\n        return [1]\n", "    c = A.make()\n", "c[0]", true},
		"a static method under another one":   {"class A:\n    @given\n    @staticmethod\n    def make():\n        return [1]\n", "    c = A.make()\n", "c[0]", false},
		"a class method":                      {"class A:\n    @classmethod\n    def make(cls):\n        return [1]\n", "    c = A.make()\n", "c[0]", true},
		"a class method under another one":    {"class A:\n    @given\n    @classmethod\n    def make(cls):\n        return [1]\n", "    c = A.make()\n", "c[0]", false},
		"a property":                          {"class A:\n    @property\n    def made(self):\n        return [1]\n", "    c = A().made\n", "c[0]", true},
		"a property of another kind":          {"class A:\n    @given\n    def made(self):\n        return [1]\n", "    c = A().made\n", "c[0]", false},
		"a cached property keeps its object":  {"class A:\n    @functools.cached_property\n    def made(self):\n        return [1]\n", "    a = A()\n    b = a.made\n    b[0] = 2\n    c = a.made\n", "c[0]", false},
		"a property gives a new object":       {"class A:\n    @property\n    def made(self):\n        return [1]\n", "    a = A()\n    b = a.made\n    b[0] = 2\n    c = a.made\n", "c[0]", true},
		"a method of a dataclass":             {"@dataclasses.dataclass\nclass A:\n    n: int = 0\n\n    def make(self):\n        return [1]\n", "    c = A().make()\n", "c[0]", true},
		"a method of a class that is changed": {"@given\nclass A:\n    n: int = 0\n\n    def make(self):\n        return [1]\n", "    c = A().make()\n", "c[0]", false},
	} {
		x := lowered(t, python("import abc, dataclasses, functools, typing, warnings\nfrom elsewhere import given\n\n"+c.above+"\ndef test_it():\n"+c.body+"    assert "+c.read+" == 1\n"))
		if len(x.Checks) != 1 {
			t.Errorf("%s: %d checks", name, len(x.Checks))
			continue
		}
		if known := settled(x.Checks[0].Operands[0]); known != c.known {
			t.Errorf("%s: %s is known: %t, want %t", name, c.read, known, c.known)
		}
	}
}

// TestCallThatACacheAnswers asks whether a call is certain to complete. The cache
// hashes the arguments before the function runs.
func TestCallThatACacheAnswers(t *testing.T) {
	for annotation, total := range map[string]bool{"@functools.wraps(print)\n": true, "@functools.cache\n": false, "@functools.lru_cache(maxsize=0)\n": false} {
		x := lowered(t, python("import functools\n\n"+annotation+"def make(a):\n    return 1\n\ndef test_it():\n    c = make([1])\n    assert c == 1\n"))
		i := slices.IndexFunc(x.Operations, func(o *graph.Operation) bool { return o.Name == "make" })
		if i < 0 {
			t.Errorf("%s: no operation", annotation)
			continue
		}
		if got := x.Operations[i].Total; got != total {
			t.Errorf("%s: total %t, want %t", annotation, got, total)
		}
	}
}

// TestMembersThatADataclassGets asks for what the class does not write itself. Two
// of its objects are equal if their fields are, and making one runs __post_init__.
func TestMembersThatADataclassGets(t *testing.T) {
	passes := func(src string) bool {
		t.Helper()
		x := lowered(t, python(src))
		for _, p := range x.Paths {
			if len(p.Checks) == 1 && x.IsPathSuccessful(p) {
				return true
			}
		}
		return false
	}
	if !passes("import dataclasses\n\n@dataclasses.dataclass\nclass A:\n    n: int\n\ndef test_it():\n    assert A(1) == A(1)\n") {
		t.Error("two equal objects of a dataclass are taken as different")
	}
	for name, c := range map[string]struct {
		member string
		known  bool
	}{
		"no __post_init__":          {"def other(self): b[0] = 2", true},
		"__post_init__ that writes": {"def __post_init__(self): b[0] = 2", false},
	} {
		x := lowered(t, python("import dataclasses\n\ndef test_it():\n    b = [1]\n    @dataclasses.dataclass\n    class A:\n        n: int\n        "+c.member+"\n    A(1)\n    assert b[0] == 1\n"))
		var v *graph.Value
		if len(x.Checks) == 1 {
			v = x.Checks[0].Operands[0]
		}
		if v == nil || c.known != settled(v) && v.Raw != "2" {
			t.Errorf("%s: b[0] is %v, want known %t", name, v != nil && settled(v), c.known)
		}
	}
}

// TestFunctionThatManagesABlock asks what a block under contextmanager is given.
// The code after the yield runs when the block ends, also if a check failed.
func TestFunctionThatManagesABlock(t *testing.T) {
	for name, c := range map[string]struct {
		annotation string
		known      bool
	}{
		"contextmanager":     {"contextlib.contextmanager", true},
		"another annotation": {"given", false},
	} {
		x := lowered(t, python("import contextlib\nfrom elsewhere import given\n\n@"+c.annotation+"\ndef one():\n    yield [1]\n\ndef test_it():\n    with one() as c:\n        assert c[0] == 1\n"))
		if len(x.Checks) != 1 {
			t.Errorf("%s: %d checks", name, len(x.Checks))
			continue
		}
		if known := settled(x.Checks[0].Operands[0]); known != c.known {
			t.Errorf("%s: c[0] is known: %t, want %t", name, known, c.known)
		}
	}
}

// TestAbstractClassThatIsMade asks for the failure of making an object of a class
// that has an abstract method left. A test that expects it can pass.
func TestAbstractClassThatIsMade(t *testing.T) {
	const shape = "import abc\nimport pytest\nfrom elsewhere import Other\n\nclass A(abc.ABC):\n    @abc.abstractmethod\n    def make(self):\n        return [1]\n\nclass Left(A):\n    def other(self):\n        return [1]\n\nclass Written(A):\n    def make(self):\n        return [1]\n\nclass Unread(A, Other):\n    pass\n\ndef test_it():\n"
	for _, class := range []string{"A", "Left", "Unread"} {
		x := lowered(t, python(shape+"    with pytest.raises(TypeError):\n        "+class+"()\n"))
		passes := false
		for _, p := range x.Paths {
			passes = passes || x.IsPathSuccessful(p)
		}
		if !passes {
			t.Errorf("%s(): making it is taken as certain to work", class)
		}
	}
	x := lowered(t, python(shape+"    c = Written().make()\n    assert c[0] == 1\n"))
	if len(x.Checks) != 1 {
		t.Fatalf("%d checks", len(x.Checks))
	}
	if !settled(x.Checks[0].Operands[0]) {
		t.Error("a class that writes the method is made as usual, but what it gives is unknown")
	}
}
