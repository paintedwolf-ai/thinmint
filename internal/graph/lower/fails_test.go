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

func lowerFiles(t *testing.T, files map[string]string, testPath string) *graph.Test {
	t.Helper()
	var trees []*syntax.Tree
	var target *syntax.Tree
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
		if path == testPath {
			target = tree
		}
	}
	set := frameworks.Builtin()
	l := New(resolve.New(trees, nil, set, nil), set, nil)
	tests, _, err := l.File(target)
	if err != nil {
		t.Fatalf("lower %s: %v", testPath, err)
	}
	if len(tests) != 1 {
		t.Fatalf("got %d tests, want 1", len(tests))
	}
	return tests[0]
}

func operationNamed(t *testing.T, gt *graph.Test, name string) *graph.Operation {
	t.Helper()
	for _, o := range gt.Operations {
		if o.Name == name {
			return o
		}
	}
	t.Fatalf("operation %q not found in %+v", name, gt.Operations)
	return nil
}

// Literal false and language-enforced immutable constant false suppress dead
// failure exits in throwing; a mutable module binding initialized to False
// must keep its failure exit.
func TestThrowingIgnoresImmutableFalseOnly(t *testing.T) {
	mutable := lowerFiles(t, map[string]string{
		"prod.py":    "broken = False\ndef make_item():\n    if broken:\n        raise ValueError(\"item\")\n    return 1\n",
		"test_ef.py": "from prod import make_item\ndef test_mutable():\n    make_item()\n",
	}, "test_ef.py")
	op := operationNamed(t, mutable, "make_item")
	if op.Total || len(op.FailureExits) != 1 || !slices.Contains(op.FailureTypes, "builtins.ValueError") {
		t.Errorf("mutable flag guard: got Total=%v FailureExits=%v FailureTypes=%v, want Total=false 1 exit builtins.ValueError",
			op.Total, op.FailureExits, op.FailureTypes)
	}

	dead := lowerFiles(t, map[string]string{
		"prod.py":    "def dead_item():\n    if False:\n        raise ValueError(\"dead\")\n    return 1\n",
		"test_ef.py": "from prod import dead_item\ndef test_dead():\n    dead_item()\n",
	}, "test_ef.py")
	op = operationNamed(t, dead, "dead_item")
	if len(op.FailureExits) != 0 || len(op.FailureTypes) != 0 {
		t.Errorf("literal false guard: got FailureExits=%v FailureTypes=%v, want empty",
			op.FailureExits, op.FailureTypes)
	}

	goConst := lowerFiles(t, map[string]string{
		"prod.go":    "package demo\nconst broken = false\nfunc makeItem() int {\n\tif broken {\n\t\tpanic(\"dead\")\n\t}\n\treturn 1\n}\n",
		"ef_test.go": "package demo\nimport \"testing\"\nfunc TestConst(t *testing.T) {\n\t_ = makeItem()\n}\n",
	}, "ef_test.go")
	op = operationNamed(t, goConst, "makeItem")
	if len(op.FailureExits) != 0 || len(op.FailureTypes) != 0 {
		t.Errorf("Go const false guard: got FailureExits=%v FailureTypes=%v, want empty",
			op.FailureExits, op.FailureTypes)
	}
}

// strings.Repeat is pure (side-effect free) yet not total (negative or huge
// counts panic); an unrelated package's Repeat remains impure.
func TestGoStringsRepeatIsPureButNotTotal(t *testing.T) {
	direct := lowerFiles(t, map[string]string{
		"repeat_test.go": "package demo\nimport (\n\t\"strings\"\n\t\"testing\"\n)\nfunc TestDirect(t *testing.T) {\n\t_ = strings.Repeat(\"ab\", -1)\n}\n",
	}, "repeat_test.go")
	op := operationNamed(t, direct, "strings.Repeat")
	if !op.Pure || op.Total {
		t.Errorf("direct strings.Repeat: got Pure=%v Total=%v, want Pure=true Total=false", op.Pure, op.Total)
	}

	wrapped := lowerFiles(t, map[string]string{
		"prod.go":        "package demo\nimport \"strings\"\nfunc render(n int) string { return strings.Repeat(\"ab\", n) }\n",
		"render_test.go": "package demo\nimport \"testing\"\nfunc TestRender(t *testing.T) {\n\t_ = render(1)\n}\n",
	}, "render_test.go")
	op = operationNamed(t, wrapped, "render")
	if !op.Pure || op.Total || len(op.Effects) != 0 {
		t.Errorf("strings.Repeat callee: got Pure=%v Total=%v Effects=%v, want Pure=true Total=false Effects=empty",
			op.Pure, op.Total, op.Effects)
	}

	control := lowerFiles(t, map[string]string{
		"prod.go":        "package demo\nimport \"example.com/other\"\nfunc render(n int) string { return other.Repeat(\"ab\", n) }\n",
		"render_test.go": "package demo\nimport \"testing\"\nfunc TestRender(t *testing.T) {\n\t_ = render(1)\n}\n",
	}, "render_test.go")
	op = operationNamed(t, control, "render")
	if op.Pure {
		t.Errorf("unresolved other.Repeat callee: got Pure=true, want false")
	}
}
