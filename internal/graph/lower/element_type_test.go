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
