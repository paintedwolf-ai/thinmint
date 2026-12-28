package lower_test

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func lowerSource(t *testing.T, files map[string]string) []*graph.Test {
	t.Helper()
	var trees []*syntax.Tree
	for path, src := range files {
		surface, ok := language.ForPath(path)
		if !ok {
			t.Fatalf("no surface for %s", path)
		}
		tree, err := syntax.Parse(path, surface, []byte(src))
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		if tree.HasLoss() {
			t.Fatalf("parse %s had syntax loss", path)
		}
		trees = append(trees, tree)
	}
	set := frameworks.Builtin()
	program := resolve.New(trees, nil, set, nil)
	scan := lifecycle.New(program, set, nil)
	l := lower.New(program, set, scan)
	var out []*graph.Test
	for _, tree := range trees {
		tests, _, err := l.File(tree, graph.FileLimit)
		if err != nil {
			t.Fatalf("lower %s: %v", tree.Path(), err)
		}
		out = append(out, tests...)
	}
	return out
}

// TestLoopElementDeclaredType verifies that loop elements inherit declared
// slice/array element types only on declaration-typed surfaces (scope.types:
// declaration), preserving float NaN negation and never trusting unenforced
// dynamic-language annotations (scope.types: value).
func TestLoopElementDeclaredType(t *testing.T) {
	cases := []struct {
		name        string
		files       map[string]string
		wantType    string
		wantKind    string
		wantVariant string
	}{
		{
			name: "go slice of strings is totally ordered text",
			files: map[string]string{
				"prod.go": "package p\nimport \"os\"\nfunc fetch() []string { return os.Args[1:] }\n",
				"a_test.go": `package p
import "testing"
func TestA(t *testing.T) {
	for _, row := range fetch() {
		if row < "a" {
			t.Fatal()
		}
	}
}
`,
			},
			wantType:    "text",
			wantKind:    "ge",
			wantVariant: "",
		},
		{
			name: "go array of ints is totally ordered number",
			files: map[string]string{
				"prod.go": "package p\nfunc fetch() [2]int { return [2]int{1, 2} }\n",
				"a_test.go": `package p
import "testing"
func TestA(t *testing.T) {
	for _, row := range fetch() {
		if row < 1 {
			t.Fatal()
		}
	}
}
`,
			},
			wantType:    "number",
			wantKind:    "ge",
			wantVariant: "",
		},
		{
			name: "go slice of float64 preserves NaN negation",
			files: map[string]string{
				"prod.go": "package p\nfunc fetch() []float64 { return nil }\n",
				"a_test.go": `package p
import "testing"
func TestA(t *testing.T) {
	for _, row := range fetch() {
		if row < 1.0 {
			t.Fatal()
		}
	}
}
`,
			},
			wantType:    "number",
			wantKind:    "lt",
			wantVariant: "negated",
		},
		{
			name: "python list[str] annotation is not enforced at runtime",
			files: map[string]string{
				"prod.py": "import sys\ndef fetch() -> list[str]:\n    return sys.argv[1:]\n",
				"test_a.py": `from prod import fetch
def test_a():
    for row in fetch():
        assert not (row < "a")
`,
			},
			wantType:    "",
			wantKind:    "lt",
			wantVariant: "negated",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tests := lowerSource(t, tc.files)
			if len(tests) != 1 || len(tests[0].Loops) != 1 || len(tests[0].Checks) != 1 {
				t.Fatalf("expected 1 test with 1 loop and 1 check, got tests=%d", len(tests))
			}
			elem := tests[0].Loops[0].Element
			if elem == nil {
				t.Fatal("loop element is nil")
			}
			if elem.Type != tc.wantType {
				t.Errorf("element.Type = %q, want %q", elem.Type, tc.wantType)
			}
			c := tests[0].Checks[0]
			if c.Kind != tc.wantKind || c.Variant != tc.wantVariant {
				t.Errorf("check = (%q, %q), want (%q, %q)", c.Kind, c.Variant, tc.wantKind, tc.wantVariant)
			}
		})
	}
}

// Specializing a child must not overwrite a key the parent already bound.
func TestLoopRowBinding(t *testing.T) {
	check := func(children []*graph.Test, want []string) {
		t.Helper()
		if want == nil {
			if len(children) != 1 || children[0].RowKind != graph.UnidentifiedRows || len(children[0].Parameters) != 0 {
				t.Fatalf("expected an unexpanded registration, got %v", children)
			}
			for _, u := range children[0].Unknowns {
				if u.Extent == graph.VariableExtent && u.Reason != "" {
					return
				}
			}
			t.Fatal("missing input uncertainty")
		}
		if len(children) != len(want) {
			t.Fatalf("got %d children, want %d", len(children), len(want))
		}
		for i, g := range children {
			if g.RowKind != graph.IndexedRow || len(g.Parameters) != 1 || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
				t.Fatalf("row %d: %v checks %v", i, g.Parameters, g.Checks)
			}
			v := g.Checks[0].Operands[0]
			if v.Kind != "number" || v.Raw != want[i] {
				t.Errorf("row %d: checked %q (%s), want %q", i, v.Raw, v.Kind, want[i])
			}
		}
	}
	for _, tc := range []struct {
		loop, known string
		values      []string
	}{
		{"for i:=range []int{10}", "0", []string{"0"}},
		{"for i:=range [2]int{1:10,0:20}", "", []string{"0", "1"}},
		{"var i int; for i=range []int{10}", "0", []string{"0"}},
		{"m:=map[int]int{2:10}; for i:=range m", "2", nil},
		{"for i:=range 3", "", nil},
		{"const n=3;for i:=range n", "", nil},
		{"for _,i:=range \"ab\"", "", nil},
		{"for i:=range [0]int{}", "", []string{}},
		{"for i:=range [2]int{}", "", nil},
		{"for _,i:=range map[int]int{2:10}", "10", []string{"10"}},
		{"for _,i:=range [2]int{1:20,0:10}", "", []string{"10", "20"}},
	} {
		t.Run(tc.loop, func(t *testing.T) {
			const use = "assert.Equal(t,0,i)"
			source := "package p\nimport (\"testing\";\"github.com/stretchr/testify/assert\")\nfunc TestValue(t *testing.T){" + tc.loop + "{" + use + ";t.Run(\"child\",func(t *testing.T){" + use + "})}}"
			tests := lowerSource(t, map[string]string{"value_test.go": source})
			if len(tests) == 0 {
				t.Fatal("missing parent")
			}
			check(tests[1:], tc.values)
			if tc.known != "" {
				for _, g := range tests {
					if len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 || g.Checks[0].Operands[0].Raw != tc.known {
						t.Errorf("%s: expected checked input %s, got %v", g.Name, tc.known, g.Checks)
					}
				}
			}
		})
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		for loop, want := range map[string][]string{"in {a:1}": nil, "in [10,20]": nil, "of 'ab'": nil, "of chars": nil, "of [10,20]": {"10", "20"}} {
			t.Run(ext+"/"+loop, func(t *testing.T) {
				src := "import {test,expect} from 'vitest'; const chars='ab'; for (const i " + loop + "){test('child',()=>{expect(i).toEqual(0)})}"
				check(lowerSource(t, map[string]string{"a.test." + ext: src}), want)
			})
		}
	}
}

func TestLoopPairInChild(t *testing.T) {
	for source, rows := range map[string][][2]string{
		"[]int{10}":              {{"0", "10"}},
		"map[int]int{2:10}":      {{"2", "10"}},
		"map[int]int{7:10,2:30}": {{"7", "10"}, {"2", "30"}},
	} {
		src := `package p
import ("testing"; "github.com/stretchr/testify/assert")
func TestValue(t *testing.T) {
	for k, v := range ` + source + ` {
		t.Run("child", func(t *testing.T) {
			assert.Equal(t, 1, k)
			assert.Equal(t, 1, v)
		})
	}
}`
		tests := lowerSource(t, map[string]string{"value_test.go": src})
		if len(tests) != 1+len(rows) {
			t.Fatalf("%s: expected %d rows", source, len(rows))
		}
		for j, pair := range rows {
			child := tests[j+1]
			if child.RowKind != graph.IndexedRow || len(child.Checks) != 2 {
				t.Fatalf("%s: row %d should check both variables", source, j)
			}
			for i, want := range pair {
				got := child.Checks[i].Operands[0]
				if got.Kind != "number" || got.Raw != want {
					t.Errorf("%s row %d operand %d: got %s %q, want %s", source, j, i, got.Kind, got.Raw, want)
				}
			}
		}
	}
}

func TestReassignedLoopPosition(t *testing.T) {
	const src = `package p
import ("testing"; "github.com/stretchr/testify/assert")
func TestValue(t *testing.T){
 for i := range []int{10,20} {
   i = 99
   t.Run("child", func(t *testing.T){ assert.Equal(t, 1, i) })
 }
}`
	tests := lowerSource(t, map[string]string{"value_test.go": src})
	if len(tests) != 3 {
		t.Fatalf("got %d tests", len(tests))
	}
	for _, g := range tests[1:] {
		if g.RowKind != graph.UnidentifiedRows || len(g.Checks) != 1 || g.Checks[0].Operands[0].Raw != "99" {
			t.Errorf("%s: position replaced the value written before registration", g.Name)
		}
	}
}

func TestReassignedLoopItem(t *testing.T) {
	for _, tc := range []struct {
		name     string
		body     string
		wantKind graph.RowKind
		wantVals [][3]string // [key, item, unrelated] per child
	}{
		{
			name: "paired slice item reassigned",
			body: `
	extra := 7
	for k, v := range []int{10, 20} {
		v = 99
		t.Run("child", func(t *testing.T) {
			assert.Equal(t, 1, k)
			assert.Equal(t, 1, v)
			assert.Equal(t, 1, extra)
		})
	}`,
			wantKind: graph.UnidentifiedRows,
			wantVals: [][3]string{{"0", "99", "7"}, {"1", "99", "7"}},
		},
		{
			name: "paired slice declared outside reassigned",
			body: `
	extra := 7
	var k, v int
	for k, v = range []int{10, 20} {
		v = 99
		t.Run("child", func(t *testing.T) {
			assert.Equal(t, 1, k)
			assert.Equal(t, 1, v)
			assert.Equal(t, 1, extra)
		})
	}`,
			wantKind: graph.UnidentifiedRows,
			wantVals: [][3]string{{"0", "99", "7"}, {"1", "99", "7"}},
		},
		{
			name: "blank key slice item reassigned",
			body: `
	extra := 7
	for _, v := range []int{10, 20} {
		v = 99
		t.Run("child", func(t *testing.T) {
			assert.Equal(t, 1, extra)
			assert.Equal(t, 1, v)
			assert.Equal(t, 1, extra)
		})
	}`,
			wantKind: graph.UnidentifiedRows,
			wantVals: [][3]string{{"7", "99", "7"}, {"7", "99", "7"}},
		},
		{
			name: "paired map item reassigned",
			body: `
	extra := 7
	for k, v := range map[int]int{2: 10, 5: 20} {
		v = 99
		t.Run("child", func(t *testing.T) {
			assert.Equal(t, 1, k)
			assert.Equal(t, 1, v)
			assert.Equal(t, 1, extra)
		})
	}`,
			wantKind: graph.UnidentifiedRows,
			wantVals: [][3]string{{"2", "99", "7"}, {"5", "99", "7"}},
		},
		{
			name: "paired slice key-only reassigned",
			body: `
	extra := 7
	for k, v := range []int{10, 20} {
		k = 99
		t.Run("child", func(t *testing.T) {
			assert.Equal(t, 1, k)
			assert.Equal(t, 1, v)
			assert.Equal(t, 1, extra)
		})
	}`,
			wantKind: graph.UnidentifiedRows,
			wantVals: [][3]string{{"99", "10", "7"}, {"99", "20", "7"}},
		},
		{
			name: "untouched paired slice control",
			body: `
	extra := 7
	for k, v := range []int{10, 20} {
		t.Run("child", func(t *testing.T) {
			assert.Equal(t, 1, k)
			assert.Equal(t, 1, v)
			assert.Equal(t, 1, extra)
		})
	}`,
			wantKind: graph.IndexedRow,
			wantVals: [][3]string{{"0", "10", "7"}, {"1", "20", "7"}},
		},
		{
			name: "shadowed inner range preserves outer item",
			body: `
	extra := 7
	for k, v := range []int{10, 20} {
		for _, v := range []int{30} {
			_ = v
		}
		t.Run("child", func(t *testing.T) {
			assert.Equal(t, 1, k)
			assert.Equal(t, 1, v)
			assert.Equal(t, 1, extra)
		})
	}`,
			wantKind: graph.IndexedRow,
			wantVals: [][3]string{{"0", "10", "7"}, {"1", "20", "7"}},
		},
		{
			name: "inner range overwriting outer item invalidates outer item",
			body: `
	extra := 7
	for k, v := range []int{10, 20} {
		for _, v = range []int{30} {
			_ = v
		}
		t.Run("child", func(t *testing.T) {
			assert.Equal(t, 1, k)
			assert.Equal(t, 1, v)
			assert.Equal(t, 1, extra)
		})
	}`,
			wantKind: graph.UnidentifiedRows,
			wantVals: [][3]string{{"0", "30", "7"}, {"1", "30", "7"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "package p\nimport (\"testing\"; \"github.com/stretchr/testify/assert\")\nfunc TestValue(t *testing.T) {" + tc.body + "\n}\n"
			tests := lowerSource(t, map[string]string{"value_test.go": src})
			if len(tests) != 1+len(tc.wantVals) {
				t.Fatalf("got %d tests, want %d", len(tests), 1+len(tc.wantVals))
			}
			for j, want := range tc.wantVals {
				g := tests[j+1]
				if g.RowKind != tc.wantKind {
					t.Errorf("row %d: RowKind = %v, want %v", j, g.RowKind, tc.wantKind)
				}
				if len(g.Checks) != 3 {
					t.Fatalf("row %d: got %d checks, want 3", j, len(g.Checks))
				}
				for i, w := range want {
					got := g.Checks[i].Operands[0]
					if got.Kind != "number" || got.Raw != w {
						t.Errorf("row %d check %d: got %s %q, want %q", j, i, got.Kind, got.Raw, w)
					}
				}
				if tc.wantKind == graph.UnidentifiedRows {
					hasVarUnknown := false
					for _, u := range g.Unknowns {
						if u.Extent == graph.VariableExtent {
							hasVarUnknown = true
							break
						}
					}
					if !hasVarUnknown {
						t.Errorf("row %d: missing variable-extent unknown", j)
					}
				}
			}
		})
	}

	// Two sibling subtest registrations over a 1-element loop slot with a parent
	// check in between: untouched child restores loop item for parent/sibling,
	// whereas an actual child write stays visible to parent and second sibling.
	for _, tc := range []struct {
		name           string
		firstChildBody string
		wantParentVal  string
		wantSecondKind graph.RowKind
		wantSecondVal  string
	}{
		{
			name:           "untouched child restores loop item for parent and second sibling",
			firstChildBody: `assert.Equal(t, 1, v)`,
			wantParentVal:  "10",
			wantSecondKind: graph.IndexedRow,
			wantSecondVal:  "10",
		},
		{
			name:           "child write remains visible to parent and second sibling",
			firstChildBody: `v = 99; assert.Equal(t, 1, v)`,
			wantParentVal:  "99",
			wantSecondKind: graph.UnidentifiedRows,
			wantSecondVal:  "99",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `package p
import ("testing"; "github.com/stretchr/testify/assert")
func TestSiblings(t *testing.T) {
	for _, v := range []int{10} {
		t.Run("first", func(t *testing.T) { ` + tc.firstChildBody + ` })
		assert.Equal(t, 1, v)
		t.Run("second", func(t *testing.T) { assert.Equal(t, 1, v) })
	}
}
`
			tests := lowerSource(t, map[string]string{"siblings_test.go": src})
			if len(tests) != 3 {
				t.Fatalf("got %d tests, want 3 (parent + 2 children)", len(tests))
			}
			parent, second := tests[0], tests[2]
			if len(parent.Checks) != 1 || parent.Checks[0].Operands[0].Raw != tc.wantParentVal {
				t.Errorf("parent check between siblings = %+v, want %q", parent.Checks, tc.wantParentVal)
			}
			if second.RowKind != tc.wantSecondKind {
				t.Errorf("second child RowKind = %v, want %v", second.RowKind, tc.wantSecondKind)
			}
			if len(second.Checks) != 1 || second.Checks[0].Operands[0].Raw != tc.wantSecondVal {
				t.Errorf("second child check = %+v, want %q", second.Checks, tc.wantSecondVal)
			}
		})
	}
}
