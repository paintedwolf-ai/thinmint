package engine

import (
	"fmt"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A check that fails when x <= 1 holds must not be read as x <= 1.
func TestNegatedComparison(t *testing.T) {
	x := &graph.Value{Kind: "call"}
	one := &graph.Value{Kind: "number", Raw: "1"}
	for _, tc := range []struct {
		variant    string
		constrains bool
		gt, le     query.Truth
	}{
		{"", true, query.False, query.True},
		{"negated", false, query.Unknown, query.False},
	} {
		c := &graph.Check{Kind: "le", Variant: tc.variant, Operands: []*graph.Value{x, one}}
		if _, _, ok := lower(c); ok != tc.constrains {
			t.Errorf("%q: constrains %v, want %v", tc.variant, ok, tc.constrains)
		}
		a := newArena()
		n := a.wrap(c)
		for op, want := range map[string]query.Truth{"gt": tc.gt, "le": tc.le, "equal": query.False} {
			if got := a.fact("check_operator", []any{n, op}); got != want {
				t.Errorf("%q: %s is %v, want %v", tc.variant, op, got, want)
			}
		}
	}
}

// A constant, a call that must not happen and code that must not fail keep their
// kind when they are negated. A rule tells them apart by the variant.
func TestNegatedKindsThatKeepTheirMeaning(t *testing.T) {
	x := &graph.Value{Kind: "call"}
	for _, kind := range []string{"constant", "interaction", "throws"} {
		for _, variant := range []string{"", "negated"} {
			a := newArena()
			n := a.wrap(&graph.Check{Kind: kind, Variant: variant, Operands: []*graph.Value{x}})
			if got := a.fact("check_operator", []any{n, kind}); got != query.True {
				t.Errorf("%s %q: the operator is %v", kind, variant, got)
			}
			want := query.False
			if variant == "negated" {
				want = query.True
			}
			if got := a.fact("check_variant", []any{n, "negated"}); got != want {
				t.Errorf("%s %q: negated is %v, want %v", kind, variant, got, want)
			}
		}
	}
}

// A test that fails when x < 1 holds requires x >= 1 only where every two values
// have an order. A float may be NaN, and an unknown type may be a float.
func TestOrderOfComparisons(t *testing.T) {
	const (
		goTest = "package p\n\nimport \"testing\"\n\nfunc value() %s { return 2 }\n\nfunc TestValue(t *testing.T) {\n\tx := value()\n\tif x %s 1 {\n\t\tt.Fatal(x)\n\t}\n}\n"
		goOpen = "package p\n\nimport \"testing\"\n\nfunc TestValue(t *testing.T) {\n\tx := value()\n\tif x %s 1 {\n\t\tt.Fatal(x)\n\t}\n}\n"
		pyTest = "def test_value():\n    x = value()\n    assert %sx %s 1\n"
	)
	for written, kind := range map[string]string{"<": "lt", "<=": "le", ">": "gt", ">=": "ge"} {
		for name, tc := range map[string]struct {
			path, text  string
			fails, open bool // the test fails when the comparison holds, and its opposite is not known
		}{
			"integer":           {"p_test.go", fmt.Sprintf(goTest, "int", written), true, false},
			"float":             {"p_test.go", fmt.Sprintf(goTest, "float64", written), true, true},
			"unknown":           {"p_test.go", fmt.Sprintf(goOpen, written), true, true},
			"unknown in Python": {"test_p.py", fmt.Sprintf(pyTest, "not ", written), true, true},
			"not negated":       {"test_p.py", fmt.Sprintf(pyTest, "", written), false, false},
		} {
			t.Run(name+" "+written, func(t *testing.T) {
				x := index.New(nil, nil)
				if err := x.Add(tc.path, []byte(tc.text)); err != nil {
					t.Fatal(err)
				}
				tests, readErr := x.Open().Tests(tc.path, graph.FileLimit)
				if readErr != nil {
					t.Fatal(readErr)
				}
				if len(tests) != 1 || len(tests[0].Checks) != 1 {
					t.Fatalf("want one test with one check, got %d tests", len(tests))
				}
				c := tests[0].Checks[0]
				same, other := query.True, query.False
				switch {
				case tc.open:
					same, other = query.False, query.Unknown
				case tc.fails:
					same, other = query.False, query.True
				}
				a := newArena()
				n := a.wrap(c)
				for op, want := range map[string]query.Truth{kind: same, opposites[kind]: other} {
					if got := a.fact("check_operator", []any{n, op}); got != want {
						t.Errorf("%s is %v, want %v (%s %s)", op, got, want, c.Kind, c.Variant)
					}
				}
				if _, _, ok := lower(c); ok == tc.open {
					t.Errorf("the check constrains the value: %v", ok)
				}
			})
		}
	}
}
