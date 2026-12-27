package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func branchTest(t *testing.T, name, file, src string) *graph.Test {
	t.Helper()
	s := st.Surface(t, name)
	tree, err := syntax.Parse(file, s, []byte(src))
	if err != nil || len(tree.Losses()) != 0 {
		t.Fatalf("parse %s: %v", src, err)
	}
	set := frameworks.Builtin()
	tests, open, err := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil).File(tree, graph.FileLimit)
	if err != nil || len(open) != 0 || len(tests) != 1 {
		t.Fatalf("tests %d, open %d, error %v", len(tests), len(open), err)
	}
	return tests[0]
}

func TestBuildGuardedPatterns(t *testing.T) {
	for _, tc := range []struct {
		name, first, second string
		lines               []int
		open                bool
	}{
		{"plain", "1", "2", []int{2}, false},
		{"test build", "#[cfg(test)] 1", "2", []int{2}, false},
		{"guard fails", "#[cfg(test)] 1 if false", "2", []int{4}, false},
		{"excluded", "#[cfg(not(test))] 1", "2", []int{4}, false},
		{"optional", "#[cfg(feature=\"a\")] 1", "2", []int{2, 4}, true},
		{"complement", "#[cfg(feature=\"a\")] 1", "#[cfg(not(feature=\"a\"))] 1", []int{2, 3}, true},
		{"alternatives", "#[cfg(feature=\"a\")] 1", "#[cfg(feature=\"b\")] 1", []int{2, 3, 4}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := branchTest(t, "rs", "src/lib.rs", `#[test] fn choose(){ let n = 1; let got = match n {
`+tc.first+` => { assert_eq!(n,1); 11 },
`+tc.second+` => { assert_ne!(n,0); 22 },
_ => { assert!(n > 0); 33 }
}; assert_ne!(got,0); }`)
			if tc.name == "excluded" && slices.ContainsFunc(g.Checks, func(c *graph.Check) bool { return c.Line == 2 }) {
				t.Error("the excluded arm contributed a check")
			}
			var lines []int
			for _, p := range g.Paths {
				if len(p.Checks) != 2 || p.Checks[1].Line != 5 || p.Unknown != tc.open {
					t.Fatalf("branch and continuation: %+v", p)
				}
				// Complementary configurations may leave an uncertain
				// fallback until the predicates can be correlated.
				if tc.name != "complement" || p.Checks[0].Line != 4 {
					lines = append(lines, p.Checks[0].Line)
				}
			}
			slices.Sort(lines)
			if !slices.Equal(lines, tc.lines) {
				t.Errorf("reached arms %v, want %v", lines, tc.lines)
			}
		})
	}
}

func TestChoiceDefault(t *testing.T) {
	const prefix = `package p
import ("testing"; "github.com/stretchr/testify/assert")
func TestPick(t *testing.T) { switch 1 { case 1: default: t.Error(); `
	for _, tc := range []struct {
		arm  string
		open bool
	}{
		{"case 2:", false},
		{"default:", true},
	} {
		g := branchTest(t, "go", "p_test.go", prefix+tc.arm+" t.Error() }\n assert.Equal(t, 1, 1) }")
		if len(g.Paths) != 1 || !slices.ContainsFunc(g.Paths[0].Checks, func(c *graph.Check) bool { return c.Line == 4 }) {
			t.Errorf("%s: continuation paths %+v", tc.arm, g.Paths)
		}
		if g.Incomplete() != tc.open {
			t.Errorf("%s: unknowns %v", tc.arm, g.Unknowns)
		}
	}
}

func TestPatternBeforeWildcard(t *testing.T) {
	for n, line := range map[string]int{"1": 4, "2": 6} {
		g := branchTest(t, "py", "test_pick.py", `def test_pick():
    match `+n+`:
        case 1:
            assert 1 == 1
        case _:
            assert 2 == 2
`)
		if len(g.Paths) != 1 || g.Paths[0].Unknown || len(g.Paths[0].Checks) != 1 || g.Paths[0].Checks[0].Line != line {
			t.Errorf("match %s: paths %+v", n, g.Paths)
		}
	}
}

func TestConditionalStatementPaths(t *testing.T) {
	for _, tc := range []struct {
		guard             string
		included, omitted bool
	}{
		{"all()", true, false},
		{"any()", false, true},
		{`feature = "fast"`, true, true},
	} {
		t.Run(tc.guard, func(t *testing.T) {
			g := branchTest(t, "rs", "src/lib.rs", `#[test] fn demo() {
 assert!(true);
 #[cfg(`+tc.guard+`)]
 { assert_eq!(3,3); }
 assert_ne!(1,2);
}`)
			var included, omitted bool
			for _, p := range g.Paths {
				if p.Unknown != (tc.included && tc.omitted) || len(p.Checks) < 2 || p.Checks[0].Line != 2 || p.Checks[len(p.Checks)-1].Line != 5 {
					t.Fatalf("before and after statement: %+v", p)
				}
				if len(p.Checks) == 2 {
					omitted = true
				} else if len(p.Checks) == 3 && p.Checks[1].Line == 4 {
					included = true
				} else {
					t.Fatalf("unexpected checks: %v", p.Checks)
				}
			}
			if included != tc.included || omitted != tc.omitted {
				t.Fatalf("included %t, omitted %t", included, omitted)
			}
		})
	}
}

// An unresolved comparison can become a check on the continuing path.
// A return in place of the panic does not impose that requirement.
func TestComputedGuardFailure(t *testing.T) {
	for _, tc := range []struct {
		body          string
		check, opaque bool
	}{
		{`panic!("x")`, true, false}, {"return", false, false}, {"return vendorlib::bail()", false, true},
	} {
		t.Run(tc.body, func(t *testing.T) {
			g := branchTest(t, "rs", "src/lib.rs", `pub fn compute(x: i32) -> i32 { x + 1 }

#[cfg(test)]
mod tests {
use super::*;
#[test]
fn a() {
    let 2 = compute(1) else {
        `+tc.body+`
    };
}
}`)
			opaque := slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool { return u.Call != nil && u.Site.Line == 9 })
			if opaque != tc.opaque {
				t.Fatalf("unresolved guard alternative %t, want %t", opaque, tc.opaque)
			}
			if !tc.check {
				if len(g.Checks) != 0 {
					t.Fatalf("return imposed a check: %v", g.Checks)
				}
				return
			}
			if len(g.Checks) != 1 || len(g.Operations) != 1 {
				t.Fatalf("checks %v operations %v", g.Checks, g.Operations)
			}
			c := g.Checks[0]
			if !c.Fatal || c.Kind != "equal" || len(c.Operands) != 2 {
				t.Fatalf("expected a fatal equality, got %+v", c)
			}
			if !slices.ContainsFunc(c.Operands, func(v *graph.Value) bool { return v.Origin == g.Operations[0] }) {
				t.Errorf("computed value missing from %v", c.Operands)
			}
			if !slices.ContainsFunc(c.Operands, func(v *graph.Value) bool { return v.Raw == "2" }) {
				t.Errorf("literal pattern missing from %v", c.Operands)
			}
		})
	}
}
