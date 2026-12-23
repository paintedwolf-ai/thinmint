package lower

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func lowerPython(t *testing.T, files map[string]string) map[string]*graph.Test {
	t.Helper()
	var trees []*syntax.Tree
	for path, src := range files {
		surface, _ := language.ForPath(path)
		tree, err := syntax.Parse(path, surface, []byte(src))
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		trees = append(trees, tree)
	}
	set := frameworks.Builtin()
	l := New(resolve.New(trees, nil, set, nil), set, nil)
	out := map[string]*graph.Test{}
	for _, tree := range trees {
		tests, _, err := l.File(tree)
		if err != nil {
			t.Fatalf("lower %s: %v", tree.Path(), err)
		}
		for _, test := range tests {
			out[test.Name] = test
		}
	}
	return out
}

func TestFoldPureValueSelectingBranches(t *testing.T) {
	t.Run("20 sequential default assignments stay on one path without path limit", func(t *testing.T) {
		var params, assigns strings.Builder
		for i := range 20 {
			if i > 0 {
				params.WriteString(", ")
			}
			fmt.Fprintf(&params, "a%d=None", i)
			fmt.Fprintf(&assigns, "        if a%d is None:\n            self.a%d = %d\n        else:\n            self.a%d = a%d\n", i, i, i, i, i)
		}
		src := fmt.Sprintf("class Config:\n    def __init__(self, %s):\n%s\ndef test_a():\n    x = get_val()\n    c = Config(x, x, x, x, x, x, x, x, x, x, x, x, x, x, x, x, x, x, x, x)\n    assert c.a0 == 0\n", params.String(), assigns.String())
		got := lowerPython(t, map[string]string{"test_a.py": src})["test_a"]
		if slices.Contains(got.Reasons, "path limit") {
			t.Errorf("pure default branches hit path limit: reasons=%v", got.Reasons)
		}
		if len(got.Paths) != 1 {
			t.Errorf("got %d paths, want 1", len(got.Paths))
		}
	})

	t.Run("20 sequential ternaries stay on one path", func(t *testing.T) {
		var body strings.Builder
		for i := range 20 {
			fmt.Fprintf(&body, "    y%d = 1 if x.c%d else 2\n", i, i)
		}
		src := "def test_a(x):\n" + body.String() + "    assert y0 == 1\n"
		got := lowerPython(t, map[string]string{"test_a.py": src})["test_a"]
		if slices.Contains(got.Reasons, "path limit") {
			t.Errorf("pure ternaries hit path limit: reasons=%v", got.Reasons)
		}
		if len(got.Paths) != 1 {
			t.Errorf("got %d paths, want 1", len(got.Paths))
		}
	})

	t.Run("preserves correlation across folded variables", func(t *testing.T) {
		src := `def test_a():
    ok = flag()
    if ok:
        valid = True
        x = 1
    else:
        valid = False
        x = 2
    if valid:
        if x == 2:
            assert False
        assert x == 1
`
		got := lowerPython(t, map[string]string{"test_a.py": src})["test_a"]
		for _, c := range got.Checks {
			if c.Span.Line == 11 {
				onPath, known := got.OnModeledPath(c)
				if onPath || !known {
					t.Errorf("impossible correlated branch (assert False) reported onPath=%v known=%v", onPath, known)
				}
			}
		}
	})

	t.Run("preserves correlation through equality guard on folded value", func(t *testing.T) {
		src := `def test_a():
    ok = flag()
    if ok:
        err = None
        x = 1
    else:
        err = "bad"
        x = 2
    if err is None:
        if x == 2:
            assert False
        assert x == 1
`
		got := lowerPython(t, map[string]string{"test_a.py": src})["test_a"]
		for _, c := range got.Checks {
			if c.Span.Line == 11 {
				onPath, known := got.OnModeledPath(c)
				if onPath || !known {
					t.Errorf("impossible correlated branch via err is None reported onPath=%v known=%v", onPath, known)
				}
			}
		}
	})

	t.Run("defeating controls do not fold checks, throws, or calls", func(t *testing.T) {
		withCheck := lowerPython(t, map[string]string{
			"test_a.py": "def test_a():\n    c = flag()\n    if c:\n        assert c\n",
		})["test_a"]
		if len(withCheck.Paths) != 2 {
			t.Errorf("branch with check got %d paths, want 2", len(withCheck.Paths))
		}

		withReturn := lowerPython(t, map[string]string{
			"test_a.py": "def test_a():\n    c = flag()\n    if c:\n        return\n    assert 1 == 1\n",
		})["test_a"]
		if len(withReturn.Paths) != 2 {
			t.Errorf("branch with return got %d paths, want 2", len(withReturn.Paths))
		}

		withThrow := lowerPython(t, map[string]string{
			"test_a.py": "def test_a():\n    c = flag()\n    if c:\n        raise ValueError('bad')\n    assert 1 == 1\n",
		})["test_a"]
		if len(withThrow.Checks) != 2 {
			t.Errorf("branch with throw got %d checks, want 2 (guard failure check + assert)", len(withThrow.Checks))
		}

		withCall := lowerPython(t, map[string]string{
			"test_a.py": "def test_a():\n    c = flag()\n    if c:\n        x = make()\n    else:\n        x = 1\n    assert x == 1\n",
		})["test_a"]
		if !withCall.Incomplete() {
			t.Errorf("branch with unresolved call must remain incomplete")
		}
	})

	t.Run("aliasing writes preserve sequential write order", func(t *testing.T) {
		src := `class Item:
    def __init__(self):
        self.count = 0

def fill(a, b, c1, c2):
    if c1:
        a.count = 1
    if c2:
        b.count = 2

def test_aliased():
    item = Item()
    fill(item, item, True, True)
    if item.count == 1:
        assert False
    assert item.count == 2
`
		got := lowerPython(t, map[string]string{"test_a.py": src})["test_aliased"]
		for _, c := range got.Checks {
			if c.Span.Line == 15 {
				onPath, known := got.OnModeledPath(c)
				if onPath || !known {
					t.Errorf("overwritten aliased write branch reported onPath=%v known=%v", onPath, known)
				}
			}
		}
	})
}

func TestKnownTypeIsInstance(t *testing.T) {
	t.Run("case 17 default decides via isinstance", func(t *testing.T) {
		files := map[string]string{
			"shop.py": `import json

DEFAULT = {"tax": 2}


class Shop:
    def __init__(self, config=DEFAULT):
        self.config = config
        self.tax = 0
        self.load()

    def load(self):
        if self.config is None:
            return
        if isinstance(self.config, dict):
            self.tax = self.config["tax"]
        elif isinstance(self.config, str) and self.config.endswith(".json"):
            with open(self.config) as file:
                self.tax = json.load(file)["tax"]
`,
			"test_shop.py": `from elsewhere import config
from shop import Shop


class Quiet(Shop):
    def load(self):
        self.tax = 5


def test_default():
    assert Shop().tax == 2


def test_none():
    assert Shop(None).tax == 0


def test_file():
    assert Shop("shop.json").tax == 2


def test_not_known():
    assert Shop(config()).tax == 2


def test_overridden():
    assert Quiet("shop.json").tax == 5
`,
		}
		tests := lowerPython(t, files)
		for _, name := range []string{"test_default", "test_none", "test_overridden"} {
			if tests[name].Incomplete() {
				for _, u := range tests[name].Unknowns {
					t.Logf("%s unknown: %s at %s:%d (extent=%v)", name, u.Reason, u.Site.Path, u.Site.Line, u.Extent)
				}
				t.Errorf("%s unexpectedly incomplete: reasons=%v", name, tests[name].Reasons)
			}
		}
		for _, name := range []string{"test_file", "test_not_known"} {
			if !tests[name].Incomplete() {
				t.Errorf("%s expected incomplete, got complete", name)
			}
		}
	})

	t.Run("builtins, subclasses, and tuples", func(t *testing.T) {
		src := `class Base:
    pass

class Child(Base):
    pass

class MyDict(dict):
    pass

def test_exact():
    if not isinstance(True, int):
        assert False
    if isinstance(1, float):
        assert False
    if isinstance(1.5, int):
        assert False
    if not isinstance("hi", (int, str)):
        assert False
    if isinstance(1.5, (int, str)):
        assert False
    if not isinstance(Child(), Base):
        assert False
    if isinstance(Base(), Child):
        assert False
    if isinstance(1, Base):
        assert False
    if not isinstance(MyDict(), dict):
        assert False
    assert 1 == 1
`
		got := lowerPython(t, map[string]string{"test_a.py": src})["test_exact"]
		if len(got.Paths) != 1 || len(got.Paths[0].Checks) != 1 {
			t.Errorf("expected only final assert to execute on 1 path, got %d paths with %d checks on path 0", len(got.Paths), len(got.Paths[0].Checks))
		}
	})

	t.Run("defeating controls preserve unknown for shadowed, metaclass, ABC, and unknown subject", func(t *testing.T) {
		cases := map[string]string{
			"shadowed isinstance": `def isinstance(a, b):
    return False

def test_a():
    if isinstance({}, dict):
        assert True
`,
			"custom metaclass": `class Meta(type):
    def __instancecheck__(cls, inst):
        return True

class Custom(metaclass=Meta):
    pass

def test_a():
    if isinstance(1, Custom):
        assert True
`,
			"external ABC base": `from abc import ABC

class Base(ABC):
    pass

def test_a():
    if isinstance(1, Base):
        assert True
`,
			"external ABC target": `from collections.abc import Mapping

def test_a():
    if isinstance({}, Mapping):
        assert True
`,
			"unknown subject": `def test_a(x):
    if isinstance(x, dict):
        assert True
`,
		}
		for name, src := range cases {
			got := lowerPython(t, map[string]string{"test_a.py": src})["test_a"]
			if len(got.Paths) != 2 && !got.Incomplete() {
				t.Errorf("%s: expected branch to remain open (2 paths or incomplete), got %d paths, incomplete=%v", name, len(got.Paths), got.Incomplete())
			}
		}
	})
}
