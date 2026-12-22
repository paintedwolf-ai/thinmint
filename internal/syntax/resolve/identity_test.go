package resolve

import (
	"slices"
	"strings"
	"testing"
)

// An import can stop anywhere in a path, so the place where it stops says
// nothing about what the name refers to.
func TestInComparesFullPaths(t *testing.T) {
	t.Parallel()
	dotted, rooted := style{separator: "."}, style{root: `\`, separator: `\`}
	patch := Identity{Outcome: External, Module: "unittest.mock", Members: []string{"patch"}, style: dotted}
	longer := Identity{Outcome: External, Module: "unittest", Members: []string{"mock", "patch"}, style: dotted}
	bare := Identity{Outcome: External, Members: []string{"PHPUnit", "Framework", "TestCase"}, style: rooted}
	for _, c := range []struct {
		name   string
		id     Identity
		module string
		want   []string
		in     bool
	}{
		{"the import names the module", patch, "unittest.mock", []string{"patch"}, true},
		{"the import stops above the module", longer, "unittest.mock", []string{"patch"}, true},
		{"the module is above the import", patch, "unittest", nil, false},
		{"a name that only starts the same", longer, "unittest.mo", nil, false},
		{"the full name with its root", bare, `\PHPUnit\Framework\TestCase`, []string{}, true},
		{"the full name without its root", bare, `PHPUnit\Framework`, []string{"TestCase"}, true},
		{"nothing is known", Identity{Reason: "a parameter"}, "unittest", nil, false},
	} {
		got, in := c.id.In(c.module)
		if in != c.in || !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q %t", c.name, got, in)
		}
	}
	if patch.FullName() != longer.FullName() || bare.FullName() != `\PHPUnit\Framework\TestCase` {
		t.Errorf("full names: %s, %s, %s", patch.FullName(), longer.FullName(), bare.FullName())
	}
}

// A table describes a library by its full name, also where its source is in the
// tree. A project's own package that only ends the same is another one.
func TestDeclarationsHaveFullNames(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"go.mod":                    "module example.com/shop\n",
		"testing/t.go":              "package testing\n\ntype T struct{}\n\nfunc (T) Run() {}\n\nfunc Short() bool { return true }\n",
		"vendor/lib.org/check/c.go": "package check\n\nfunc Equal(a, b int) { local := a; _ = local }\n",
		"a.go": `package shop

import (
	"example.com/shop/testing"
	"lib.org/check"
)

func use(t testing.T) {
	testing.Short() //1
	t.Run() //2
	check.Equal(1, 2) //3
	local := 1
	_ = local //4
}
`,
		"pytest/__init__.py":  "from _pytest.raises import raises\n",
		"_pytest/__init__.py": "",
		"_pytest/raises.py":   "class Info:\n    def match(self):\n        pass\n\ndef raises():\n    pass\n",
		"shop/__init__.py":    "",
		"shop/mock.py":        "def patch():\n    pass\n",
		"tests/mock.py":       "def patch():\n    pass\n",
		"tests/test_a.py": `import pytest
import mock
from shop import mock as ours
from _pytest.raises import Info

pytest.raises()  #1
mock.patch()  #2
ours.patch()  #3
Info.match  #4
`,
	})
	for _, c := range []struct {
		file, mark, text, module string
		want                     string
		assumed                  bool
	}{
		{"a.go", "//1", "testing.Short", "example.com/shop/testing", "Short", false},
		{"a.go", "//1", "testing.Short", "testing", "", false},
		{"a.go", "//2", "t.Run", "example.com/shop/testing", "T.Run", false},
		{"a.go", "//3", "check.Equal", "lib.org/check", "Equal", false},
		{"a.go", "//4", "local", "example.com/shop", "", false},
		{"tests/test_a.py", "#1", "pytest.raises", "pytest", "raises", false},
		{"tests/test_a.py", "#1", "pytest.raises", "_pytest.raises", "raises", false},
		{"tests/test_a.py", "#2", "mock.patch", "mock", "patch", true},
		{"tests/test_a.py", "#3", "ours.patch", "shop.mock", "patch", false},
		{"tests/test_a.py", "#3", "ours.patch", "mock", "", false},
		{"tests/test_a.py", "#4", "Info.match", "_pytest.raises", "Info.match", false},
	} {
		id := p.Identity(at(t, p, c.file, c.mark, c.text))
		names, in := id.In(c.module)
		if id.Outcome != Definite || in != (c.want != "") || strings.Join(names, ".") != c.want || c.assumed != (len(id.Placed) > 0) {
			t.Errorf("%s %s in %s: got %q %t %s, placed %v (%s)", c.file, c.text, c.module, names, in, said(id), id.Placed, id.Reason)
		}
	}
}
