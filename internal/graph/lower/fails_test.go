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
	tests, _, err := l.File(target, graph.FileLimit)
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

func TestFailureEvidenceSharedAcrossCalls(t *testing.T) {
	gt := lowerFiles(t, map[string]string{
		"prod.py": `def load(key):
    if key == 0:
        raise ValueError("empty")
    if key < 0:
        raise ValueError("negative")
    if key > 10:
        raise OverflowError("too large")
    return key
`,
		"test_load.py": `from prod import load
def test_load():
    load(1)
    load(2)
`,
	}, "test_load.py")
	if len(gt.Operations) != 2 || gt.Operations[0].Span == gt.Operations[1].Span {
		t.Fatalf("expected two distinct call sites, got %v", gt.Operations)
	}
	first, second := gt.Operations[0], gt.Operations[1]
	want := []string{"builtins.ValueError", "builtins.ValueError", "builtins.OverflowError"}
	for _, op := range gt.Operations {
		if !slices.Equal(op.FailureTypes, want) || len(op.FailureExits) != len(want) {
			t.Fatalf("types %v at %v", op.FailureTypes, op.FailureExits)
		}
		for i, site := range op.FailureExits {
			if site.Path != "prod.py" || site.Line != 3+2*i {
				t.Fatalf("failure %d at %v", i, site)
			}
		}
	}
	if &first.FailureExits[0] != &second.FailureExits[0] || &first.FailureTypes[0] != &second.FailureTypes[0] {
		t.Error("calls to the same function retained separate failure evidence")
	}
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

// Text conversion of a failure value only yields its single text argument for
// built-in failure types whose language rule establishes verbatim rendering.
// KeyError (repr-quoted), unknown external failures, and 0-arg constructors
// stay unknown under both direct and caught str(exc) conversions.
func TestFailureTextConversionProof(t *testing.T) {
	hasSuccess := func(gt *graph.Test) bool {
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) {
				return true
			}
		}
		return false
	}

	cases := []struct {
		name        string
		src         string
		wantSuccess bool
	}{
		{
			name:        "direct ValueError matches exact text",
			src:         "def test_t():\n    e = ValueError(\"bad\")\n    assert str(e) == \"bad\"\n",
			wantSuccess: true,
		},
		{
			name:        "direct ValueError refutes inequality with exact text",
			src:         "def test_t():\n    e = ValueError(\"bad\")\n    assert str(e) != \"bad\"\n",
			wantSuccess: false,
		},
		{
			name:        "direct ValueError refutes missing substring",
			src:         "def test_t():\n    e = ValueError(\"bad\")\n    assert \"other\" in str(e)\n",
			wantSuccess: false,
		},
		{
			name:        "caught ValueError refutes inequality with exact text",
			src:         "def test_t():\n    try:\n        raise ValueError(\"bad\")\n    except ValueError as e:\n        assert str(e) != \"bad\"\n",
			wantSuccess: false,
		},
		{
			name:        "direct AssertionError refutes inequality with exact text",
			src:         "def test_t():\n    e = AssertionError(\"bad\")\n    assert str(e) != \"bad\"\n",
			wantSuccess: false,
		},
		{
			name:        "caught AssertionError refutes missing substring",
			src:         "def test_t():\n    try:\n        raise AssertionError(\"bad\")\n    except AssertionError as e:\n        assert \"other\" in str(e)\n",
			wantSuccess: false,
		},
		{
			name:        "direct KeyError withholds equality proof",
			src:         "def test_t():\n    e = KeyError(\"bad\")\n    assert str(e) != \"bad\"\n",
			wantSuccess: true,
		},
		{
			name:        "caught KeyError withholds equality proof",
			src:         "def test_t():\n    try:\n        raise KeyError(\"bad\")\n    except KeyError as e:\n        assert str(e) != \"bad\"\n",
			wantSuccess: true,
		},
		{
			name:        "caught KeyError withholds refutation of quoted repr",
			src:         "def test_t():\n    try:\n        raise KeyError(\"bad\")\n    except KeyError as e:\n        assert str(e) == \"'bad'\"\n",
			wantSuccess: true,
		},
		{
			name:        "direct unknown external exception withholds proof",
			src:         "from ext import CustomError\ndef test_t():\n    e = CustomError(\"bad\")\n    assert str(e) != \"bad\"\n",
			wantSuccess: true,
		},
		{
			name:        "caught unknown external exception withholds proof",
			src:         "from ext import CustomError\ndef test_t():\n    try:\n        raise CustomError(\"bad\")\n    except Exception as e:\n        assert str(e) != \"bad\"\n",
			wantSuccess: true,
		},
		{
			name:        "direct zero-arg ValueError withholds empty text proof",
			src:         "def test_t():\n    e = ValueError()\n    assert str(e) != \"\"\n",
			wantSuccess: true,
		},
		{
			name:        "caught zero-arg ValueError withholds empty text proof",
			src:         "def test_t():\n    try:\n        raise ValueError()\n    except ValueError as e:\n        assert str(e) != \"\"\n",
			wantSuccess: true,
		},
		{
			name:        "ordinary literal text membership holds",
			src:         "def test_t():\n    assert \"b\" in \"abc\"\n",
			wantSuccess: true,
		},
		{
			name:        "ordinary literal text membership refutes absent substring",
			src:         "def test_t():\n    assert \"z\" in \"abc\"\n",
			wantSuccess: false,
		},
		{
			name:        "ordinary literal text non-membership refutes present substring",
			src:         "def test_t():\n    assert \"b\" not in \"abc\"\n",
			wantSuccess: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gt := lowerFiles(t, map[string]string{"test_exc_text.py": tc.src}, "test_exc_text.py")
			if got := hasSuccess(gt); got != tc.wantSuccess {
				t.Errorf("%s: hasSuccess=%v, want %v", tc.name, got, tc.wantSuccess)
			}
		})
	}
}
