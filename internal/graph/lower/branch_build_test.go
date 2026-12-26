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
	s := *st.Surface(t, name)
	s.Unresolved = ""
	tree, err := syntax.Parse(file, &s, []byte(src))
	if err != nil || len(tree.Losses()) != 0 {
		t.Fatalf("parse %s: %v", src, err)
	}
	set := frameworks.Builtin()
	tests, open, err := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil).File(tree)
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
		{"alternatives", "#[cfg(feature=\"a\")] 1", "#[cfg(feature=\"b\")] 1", []int{2, 3, 4}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := branchTest(t, "rs", "src/lib.rs", `#[test] fn choose(){ let n = 1; let got = match n {
`+tc.first+` => { assert_eq!(n,1); 11 },
`+tc.second+` => { assert_ne!(n,0); 22 },
_ => { assert!(n > 0); 33 }
}; assert_ne!(got,0); }`)
			var lines []int
			for _, p := range g.Paths {
				if len(p.Checks) != 2 || p.Checks[1].Line != 5 || p.Unknown != tc.open {
					t.Fatalf("branch and continuation: %+v", p)
				}
				lines = append(lines, p.Checks[0].Line)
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
import "testing"
func TestPick(t *testing.T) { switch 1 { default: t.Fatal(); `
	for _, tc := range []struct {
		arm  string
		open bool
	}{
		{"case 1:", false},
		{"default:", true},
	} {
		g := branchTest(t, "go", "p_test.go", prefix+tc.arm+" t.Error() } }")
		if g.Incomplete() != tc.open {
			t.Errorf("%s: unknowns %v", tc.arm, g.Unknowns)
		}
	}
}
