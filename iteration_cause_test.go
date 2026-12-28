package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestSingleLoopOwnsChecks(t *testing.T) {
	files := map[string]string{
		"test_validation.py": `import sys
def validate():
    for item in sys.argv[1:]:
        assert item
`,
		"test_rows.py": `import sys
from test_validation import validate

def test_only():
    for i in [0, 2]:
        pass
    validate()

def test_continue():
    for i in [0, 2]:
        if i == 0: continue
        assert i > 0
    validate()

def test_branch():
    if sys.argv[0] == "a":
        validate()
    else:
        assert sys.argv[0]

def test_early_exit():
    validate()
    if sys.argv[0] == "a": return
    assert len(sys.argv) > 1

def test_late():
    validate()
    for n in [0, 2]:
        if n == 0: return
        assert n > 0
`,
		"validation_test.go": `package p
import ("testing"; "os")
func validate(t *testing.T) {
 for _, item := range os.Args[1:] {
  if item != "a" { t.Fatal() }
 }
}
`,
		"rows_test.go": `package p
import ("testing"; "os")
func values() []int { return []int{0, 2} }
func TestOnly(t *testing.T) {
 defer validate(t)
 for _, n := range values() { _ = n }
}
func TestContinue(t *testing.T) {
 defer validate(t)
 for _, n := range values() {
  if n == 0 { continue }
  if n != 2 { t.Error(n) }
 }
}
func TestBranch(t *testing.T) {
 if os.Args[0] == "a" {
  validate(t)
 } else if os.Args[0] != "b" { t.Fatal() }
}
func TestEarlyExit(t *testing.T) {
 validate(t)
 if os.Args[0] == "a" { return }
 if len(os.Args) <= 1 { t.Fatal() }
}
func TestBreak(t *testing.T) {
 defer validate(t)
 for _, n := range values() {
  if n == 0 { break }
  if n != 2 { t.Error(n) }
 }
}
`,
	}
	stageFixture(t, nil, files)
	r := scanCurrent(t, engine.Options{Rules: []string{"T621"}})
	if r.Run.Tests != 10 || r.Run.Checks != 18 || r.Run.Truncated != 0 {
		t.Errorf("tests=%d checks=%d truncated=%d", r.Run.Tests, r.Run.Checks, r.Run.Truncated)
	}
	want := map[string]graph.Span{
		"TestOnly":  {Path: "validation_test.go", Line: 4},
		"test_only": {Path: "test_validation.py", Line: 3},
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			helper, ok := want[g.Test]
			if !ok || f.Span != g.Declaration || f.Witness == nil || f.Witness.Type != "feasible_path" {
				t.Errorf("%s: unexpected finding at %s:%d", g.Test, f.Span.Path, f.Span.Line)
			}
			if !slices.ContainsFunc(f.Related, func(s graph.Span) bool { return s.Path == helper.Path && s.Line == helper.Line }) {
				t.Errorf("%s: missing helper loop in %v", g.Test, f.Related)
			}
			if !slices.ContainsFunc(f.Related, func(s graph.Span) bool { return s.Path == g.Declaration.Path }) {
				t.Errorf("%s: missing setup in %v", g.Test, f.Related)
			}
			delete(want, g.Test)
		}
	}
	if len(want) > 0 {
		t.Errorf("missing %v", want)
	}
}

func TestLoopAttributionNeedsEvidence(t *testing.T) {
	files := map[string]string{
		"test_items.py": `def test_one():
    for item in []: assert item

def test_two():
    for item in []: assert item
    for row in []: assert row

def test_unknown():
    for row in opaque(): assert row
`,
		"items_test.go": `package p
import "testing"
func TestOne(t *testing.T) {
 for _, item := range []string{} { if item != "a" { t.Fatal() } }
}
func TestTwo(t *testing.T) {
 for _, item := range []string{} { if item != "a" { t.Fatal() } }
 for _, row := range []string{} { if row != "b" { t.Error(row) } }
}
func TestUnknown(t *testing.T) {
 for _, row := range opaque() { if row != "a" { t.Fatal() } }
}
`,
	}
	scanRevisions(t, files, files)
	plan := bundledPlanForTests(t)
	for name, want := range map[string]query.Truth{
		"test_items.py::test_one": query.True, "items_test.go::TestOne": query.True,
		"test_items.py::test_two": query.False, "items_test.go::TestTwo": query.False,
		"test_items.py::test_unknown": query.Unknown, "items_test.go::TestUnknown": query.Unknown,
	} {
		why, err := engine.ExplainRule(plan, engine.Options{Severity: "low", Workers: 1}, "T621", name)
		if err != nil {
			t.Fatal(err)
		}
		if len(why.Bindings) == 0 {
			t.Fatalf("%s: no paths", name)
		}
		got := query.False
		for _, b := range why.Bindings {
			if b.Truth == query.True {
				got = query.True
				break
			}
			if b.Truth == query.Unknown {
				got = query.Unknown
			}
		}
		if got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

func TestExternalHelperLoopPrimarySpan(t *testing.T) {
	const (
		prod   = "import sys\ndef fetch():\n    return sys.argv[1:]\n"
		helper = "from prod import fetch\ndef verify(rows):\n    for row in rows:\n        assert row\n"
	)
	hasSite := func(sites []graph.Span, path string, line int) bool {
		return slices.ContainsFunc(sites, func(s graph.Span) bool {
			return s.Path == path && s.Line == line
		})
	}

	for _, tc := range []struct {
		name        string
		file        string
		body        string
		wantT621    bool
		wantLine    int
		wantRelated []int
	}{
		{
			name:        "const_if_prefix",
			file:        "test_helper_const_if.py",
			body:        "def test_x():\n    flag = True\n    if flag:\n        pass\n    verify(fetch())\n",
			wantT621:    true,
			wantLine:    5,
			wantRelated: []int{3, 7},
		},
		{
			name:        "unchecked_for_prefix",
			file:        "test_helper_unchecked_for.py",
			body:        "def test_x():\n    for a in fetch():\n        pass\n    verify(fetch())\n",
			wantT621:    true,
			wantLine:    5,
			wantRelated: []int{3, 6},
		},
		{
			name:        "trailing_if",
			file:        "test_helper_trailing_if.py",
			body:        "def test_x():\n    verify(fetch())\n    flag = True\n    if flag:\n        pass\n",
			wantT621:    true,
			wantLine:    5,
			wantRelated: []int{3, 8},
		},
		{
			name:        "no_prefix_control",
			file:        "test_helper_no_prefix.py",
			body:        "def test_x():\n    verify(fetch())\n",
			wantT621:    true,
			wantLine:    5,
			wantRelated: []int{3},
		},
		{
			name:        "multi_visit_setup_control",
			file:        "test_helper_multi_visit.py",
			body:        "def test_x():\n    for k in [1, 2]:\n        pass\n    verify(fetch())\n",
			wantT621:    true,
			wantLine:    5,
			wantRelated: []int{3, 6},
		},
		{
			name:     "nonempty_list_clear",
			file:     "test_helper_nonempty.py",
			body:     "def test_x():\n    flag = True\n    if flag:\n        pass\n    verify([\"a\"])\n",
			wantT621: false,
		},
		{
			name:     "prechecked_rows_clear",
			file:     "test_helper_prechecked.py",
			body:     "def test_x():\n    rows = fetch()\n    assert rows\n    verify(rows)\n",
			wantT621: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := scanBundledForCaught(t, map[string]string{
				"prod.py": prod,
				tc.file:   helper + tc.body,
			})
			if rep.Run.Tests != 1 {
				t.Fatalf("tests = %d, want 1", rep.Run.Tests)
			}
			var t621 []engine.Finding
			for _, g := range rep.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T624" {
						t.Errorf("unexpected T624 finding: %+v", f)
					}
					if f.Rule.ID == "T621" {
						t621 = append(t621, f)
					}
				}
			}
			if !tc.wantT621 {
				if len(t621) > 0 {
					t.Errorf("unexpected T621 on clear control: %+v", t621)
				}
				return
			}
			if len(t621) == 0 {
				t.Fatalf("expected T621 finding, groups=%+v", rep.Groups)
			}
			for _, f := range t621 {
				if f.Span.Path != tc.file || f.Span.Line != tc.wantLine {
					t.Errorf("T621 primary span = %s:%d, want %s:%d (related=%+v)", f.Span.Path, f.Span.Line, tc.file, tc.wantLine, f.Related)
				}
				for _, line := range tc.wantRelated {
					if !hasSite(f.Related, tc.file, line) {
						t.Errorf("T621 related = %+v, want site %s:%d", f.Related, tc.file, line)
					}
				}
			}
		})
	}
}
