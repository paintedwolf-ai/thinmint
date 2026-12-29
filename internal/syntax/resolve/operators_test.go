package resolve

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// The outer operator is the first one in each example.
func constantExpression(t *testing.T, file, source string) (*Program, syntax.Node) {
	t.Helper()
	p := project(t, nil, map[string]string{file: source})
	tree, _ := p.Tree(file)
	var operator func(syntax.Node) syntax.Node
	operator = func(n syntax.Node) syntax.Node {
		if n.Kind() == syntax.OperatorNode {
			return n
		}
		for _, child := range n.Children() {
			if found := operator(child); found.Valid() {
				return found
			}
		}
		return syntax.Node{}
	}
	n := operator(tree.Root())
	if !n.Valid() {
		t.Fatalf("no operator in %s", source)
	}
	return p, n
}

func TestConstantOperators(t *testing.T) {
	for _, tc := range []struct{ file, source, want string }{
		{"n.go", "package m\nvar n = 3 * 4 - 5 + 2\n", "9"},
		{"n.go", "package m\nvar n = 2147483646 + 1\n", "2147483647"},
		{"n.go", "package m\nvar n = 2147483647 + 1\n", "unknown"},
		{"n.go", "package m\nvar x uint8 = 255\nvar n = x + 1\n", "unknown"},
		{"a.py", "x = 'a' + 'b' 'c'\n", "abc"},
		{"a.py", "x = 'a' + 1\n", "unknown"},
		{"a.py", "x = 1 + 'a'\n", "unknown"},
		{"a.py", "x = 'a' + missing\n", "unknown"},
	} {
		p, n := constantExpression(t, tc.file, tc.source)
		if got := shown(p.Constant(n)); got != tc.want {
			t.Errorf("%s gives %s, want %s", tc.source, got, tc.want)
		}
	}
}

func TestConstantAdditionGrowth(t *testing.T) {
	for _, start := range []string{`"x"`, "given"} {
		cost := func(depth int) float64 {
			const runs = 5
			expr := start + strings.Repeat(` + "y"`, depth)
			trees, support := parsed(t, map[string]string{"join.go": "package m\nfunc join(given string) string { return " + expr + " }\n"})
			programs := make([]*Program, runs+1)
			for i := range programs {
				programs[i] = New(trees, support, nil, nil)
			}
			tree, _ := programs[0].Tree("join.go")
			var operator func(syntax.Node) syntax.Node
			operator = func(n syntax.Node) syntax.Node {
				if n.Kind() == syntax.OperatorNode {
					return n
				}
				for _, child := range n.Children() {
					if found := operator(child); found.Valid() {
						return found
					}
				}
				return syntax.Node{}
			}
			n := operator(tree.Root())
			want := "unknown"
			if start != "given" {
				want = "x" + strings.Repeat("y", depth)
			}
			run := 0
			return testing.AllocsPerRun(runs, func() {
				p := programs[run]
				run++
				if got := shown(p.Constant(n)); got != want {
					t.Fatalf("%s gives %s, want %s", expr, got, want)
				}
			})
		}
		if short, long := cost(6), cost(12); long > 4*short {
			t.Errorf("doubling additions to %s took %.0f then %.0f allocations", start, short, long)
		}
	}
}

func TestTextAdditionAssumptions(t *testing.T) {
	for _, expr := range []string{"kit.PART + 'b'", "'b' + kit.PART"} {
		p := project(t, nil, map[string]string{
			"third_party/kit/__init__.py": "PART = 'a'\n",
			"use.py":                      "import kit\nresult = " + expr + " #1\n",
		})
		n := at(t, p, "use.py", "#1", "kit.PART").Parent()
		c, ok := p.Constant(n)
		if !ok || c.At != n || len(c.Assumed) == 0 || c.Assumed[0].Reason != DirectorySearched {
			t.Errorf("%s gives %s with assumptions %v", expr, shown(c, ok), c.Assumed)
		}
	}
}
