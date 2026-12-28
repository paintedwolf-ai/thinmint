package lifecycle

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// TestFieldMarkIntermediateRelianceBounded verifies that intermediate
// fieldMarkState assumption slices stay deduplicated and bounded under
// repetition, retain distinct origin nodes, and reset on unconditional
// replacement.
func TestFieldMarkIntermediateRelianceBounded(t *testing.T) {
	t.Parallel()
	buildScope := func(t *testing.T, files map[string]string, target string) *scope {
		t.Helper()
		var trees []*syntax.Tree
		var targetTree *syntax.Tree
		for path, src := range files {
			surf, ok := language.ForPath(path)
			if !ok {
				t.Fatalf("surface not found for %s", path)
			}
			tree, err := syntax.Parse(path, surf, []byte(src))
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			trees = append(trees, tree)
			if path == target {
				targetTree = tree
			}
		}
		fw := frameworks.Builtin()
		prog := resolve.New(trees, nil, fw, nil)
		scan := New(prog, fw, nil)
		eng := &engine{
			reader: scan.newReader(scan.forFile(targetTree)),
			scopes: map[syntax.Node]*scope{},
			scan:   scan,
		}
		eng.project = newProject(scan, eng.constantText)
		eng.rebound = eng.Rebindings(targetTree.Root())
		return eng.fileScope(targetTree)
	}

	countDir := func(list []resolve.Assumption) int {
		n := 0
		for _, a := range list {
			if a.Reason == resolve.DirectorySearched {
				n++
			}
		}
		return n
	}

	// 1. Repeated enclosing guards and conditional appends keep intermediate
	// fieldMarkState reliance bounded to one entry per origin.
	var repeated strings.Builder
	repeated.WriteString("import os, pytest\nfrom flags import FLAG\npytestmark = [pytest.mark.xfail(True, reason=\"base\")]\n")
	for range 16 {
		repeated.WriteString("if FLAG:\n    if os.environ.get(\"EXTRA\"):\n        pytestmark += [pytest.mark.xfail(FLAG, reason=\"rep\")]\n")
	}
	repeated.WriteString("def test_a():\n    assert True\n")

	repScope := buildScope(t, map[string]string{
		"third_party/flags/__init__.py": "FLAG = True\n",
		"test_marks.py":                 repeated.String(),
	}, "test_marks.py")
	st := repScope.fieldMarks["pytestmark"]
	if st == nil {
		t.Fatal("expected pytestmark fieldMarkState")
	}
	if got := countDir(st.mark.assumed); got != 1 {
		t.Errorf("intermediate st.mark.assumed DirectorySearched=%d, want 1 (assumed=%+v)", got, st.mark.assumed)
	}
	if st.mark.lenient == nil || countDir(st.mark.lenient.assumed) != 1 {
		t.Errorf("intermediate st.mark.lenient.assumed=%+v, want 1 DirectorySearched", lenientAssumed(st.mark.lenient))
	}

	// 2. Distinct imported origins remain distinct by At node in intermediate state.
	distScope := buildScope(t, map[string]string{
		"third_party/flags_a/__init__.py": "FLAG_A = True\n",
		"third_party/flags_b/__init__.py": "FLAG_B = False\n",
		"test_marks.py": `import pytest
from flags_a import FLAG_A
from flags_b import FLAG_B
if FLAG_A:
    pytestmark = [pytest.mark.xfail(True, reason="a")]
if FLAG_B:
    pytestmark = [pytest.mark.skip(reason="b")]
def test_a():
    assert True
`,
	}, "test_marks.py")
	distState := distScope.fieldMarks["pytestmark"]
	if distState == nil {
		t.Fatal("expected pytestmark fieldMarkState for distinct origins")
	}
	var dirNodes []syntax.Node
	for _, a := range distState.mark.assumed {
		if a.Reason == resolve.DirectorySearched {
			dirNodes = append(dirNodes, a.At)
		}
	}
	if len(dirNodes) != 2 || dirNodes[0] == dirNodes[1] {
		t.Fatalf("intermediate distinct origin nodes=%+v, want 2 distinct At nodes", dirNodes)
	}

	// 3. Unconditional replacement resets intermediate reliance completely.
	resetScope := buildScope(t, map[string]string{
		"third_party/flags/__init__.py": "FLAG = True\n",
		"test_marks.py": `import pytest
from flags import FLAG
if FLAG:
    pytestmark = [pytest.mark.xfail(True, reason="a")]
pytestmark = []
def test_a():
    assert True
`,
	}, "test_marks.py")
	resetState := resetScope.fieldMarks["pytestmark"]
	if resetState == nil {
		t.Fatal("expected pytestmark fieldMarkState after reset")
	}
	if len(resetState.mark.assumed) != 0 || resetState.mark.lenient != nil {
		t.Errorf("intermediate state leaked after unconditional replacement: assumed=%+v lenient=%+v",
			resetState.mark.assumed, resetState.mark.lenient)
	}
}
