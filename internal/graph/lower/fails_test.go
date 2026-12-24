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

// Only a literal boolean false guard suppresses a failure exit in throwing;
// a mutable module binding initialized to False must keep its failure exit.
func TestThrowingIgnoresLiteralFalseOnly(t *testing.T) {
	mutable := lowerFiles(t, map[string]string{
		"prod.py":    "broken = False\ndef make_item():\n    if broken:\n        raise ValueError(\"item\")\n    return 1\n",
		"test_ef.py": "from prod import make_item\ndef test_mutable():\n    make_item()\n",
	}, "test_ef.py")
	var op *graph.Operation
	for _, o := range mutable.Operations {
		if o.Name == "make_item" {
			op = o
			break
		}
	}
	if op == nil {
		t.Fatalf("make_item operation not found in %+v", mutable.Operations)
	}
	if op.Total || len(op.FailureExits) != 1 || !slices.Contains(op.FailureTypes, "builtins.ValueError") {
		t.Errorf("mutable flag guard: got Total=%v FailureExits=%v FailureTypes=%v, want Total=false 1 exit builtins.ValueError",
			op.Total, op.FailureExits, op.FailureTypes)
	}

	dead := lowerFiles(t, map[string]string{
		"prod.py":    "def dead_item():\n    if False:\n        raise ValueError(\"dead\")\n    return 1\n",
		"test_ef.py": "from prod import dead_item\ndef test_dead():\n    dead_item()\n",
	}, "test_ef.py")
	op = nil
	for _, o := range dead.Operations {
		if o.Name == "dead_item" {
			op = o
			break
		}
	}
	if op == nil {
		t.Fatalf("dead_item operation not found in %+v", dead.Operations)
	}
	if len(op.FailureExits) != 0 || len(op.FailureTypes) != 0 {
		t.Errorf("literal false guard: got FailureExits=%v FailureTypes=%v, want empty",
			op.FailureExits, op.FailureTypes)
	}
}

// strings.Repeat and bytes.Repeat are pure Go stdlib functions; an unrelated
// package's Repeat remains impure.
func TestGoStringsRepeatIsPure(t *testing.T) {
	pure := lowerFiles(t, map[string]string{
		"prod.go":        "package demo\nimport \"strings\"\nfunc render(n int) string { return strings.Repeat(\"ab\", n) }\n",
		"render_test.go": "package demo\nimport \"testing\"\nfunc TestRender(t *testing.T) {\n\t_ = render(1)\n}\n",
	}, "render_test.go")
	var op *graph.Operation
	for _, o := range pure.Operations {
		if o.Name == "render" {
			op = o
			break
		}
	}
	if op == nil {
		t.Fatalf("render operation not found in %+v", pure.Operations)
	}
	if !op.Pure || len(op.Effects) != 0 {
		t.Errorf("strings.Repeat callee: got Pure=%v Effects=%v, want Pure=true Effects=empty",
			op.Pure, op.Effects)
	}

	control := lowerFiles(t, map[string]string{
		"prod.go":        "package demo\nimport \"example.com/other\"\nfunc render(n int) string { return other.Repeat(\"ab\", n) }\n",
		"render_test.go": "package demo\nimport \"testing\"\nfunc TestRender(t *testing.T) {\n\t_ = render(1)\n}\n",
	}, "render_test.go")
	op = nil
	for _, o := range control.Operations {
		if o.Name == "render" {
			op = o
			break
		}
	}
	if op == nil {
		t.Fatalf("control render operation not found in %+v", control.Operations)
	}
	if op.Pure {
		t.Errorf("unresolved other.Repeat callee: got Pure=true, want false")
	}
}
