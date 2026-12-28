package lifecycle

import (
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// TestLaunchesFilterStartersPerScannedSurface verifies that launch discovery
// filters member calls using each scanned tree's own surface rather than the
// requesting suite's surface.
func TestLaunchesFilterStartersPerScannedSurface(t *testing.T) {
	t.Parallel()
	const jsTable = `framework: two
surfaces: [js]
bind: [{import: plugin}]
names:
  Suite: {registers: suite, by: base}
  RunJS: {registers: suite, by: call, within: {argument: 1}}
`
	const tsTable = `framework: two
surfaces: [ts]
bind: [{import: plugin}]
names:
  RunTS: {registers: suite, by: call, within: {argument: 1}}
`
	const methods = `framework: two
surfaces: [js, ts]
bind: [{base: plugin.Suite}]
names:
  Test: {registers: test, by: convention, convention: {prefix: Test, kind: member}}
`
	set := chainTables(t, methods, jsTable, tsTable)
	suiteTree := st.File(t, st.Surface(t, "js"), "suite.js",
		class("Shop", []*syntax.Draft{dotted("plugin.Suite")}, st.Func("TestShop")),
	)

	for name, c := range map[string]struct {
		callee string
		want   string
	}{
		"launched from another surface": {"plugin.RunTS", "Shop/TestShop runs"},
		"control without starter":       {"plugin.Other", "Shop/TestShop unknown"},
	} {
		runnerTree := st.File(t, st.Surface(t, "ts"), "runner.ts",
			st.Call(dotted(c.callee), st.Name("t"), st.Call(st.Name("Shop"))),
		)
		d := &double{
			trees:   map[string]*syntax.Tree{"suite.js": suiteTree, "runner.ts": runnerTree},
			imports: map[string]string{"plugin": "plugin"},
		}
		tests, _ := discover(d, set, nil, suiteTree)
		if got := summary(tests); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

type assumedByFile struct {
	*double
	assumedFiles map[string][]resolve.Assumption
}

func (a *assumedByFile) Identity(n syntax.Node) resolve.Identity {
	id := a.double.Identity(n)
	if n.Valid() && id.Outcome == resolve.External {
		if more := a.assumedFiles[n.Tree().Path()]; len(more) > 0 {
			id.Assumed = slices.Concat(id.Assumed, more)
		}
	}
	return id
}

// TestLaunchesFewestAssumptionsOrderIndependent verifies that launch discovery
// keeps the fewest-assumption launch and returns identical results regardless
// of file discovery order or launcher path order.
func TestLaunchesFewestAssumptionsOrderIndependent(t *testing.T) {
	t.Parallel()
	set := chainTables(t, memberRows, launchedSuite)
	surf := st.Surface(t, "py")
	assumed := []resolve.Assumption{{Reason: "assumed launcher", Name: "plugin"}}

	for name, c := range map[string]struct {
		assumedFile string
	}{
		"assumed launcher first": {"a_launch.py"},
		"assumed launcher last":  {"z_launch.py"},
	} {
		suiteA := st.File(t, surf, "suite_a.py",
			class("Shop", []*syntax.Draft{dotted("plugin.Suite")}, st.Func("TestShop")),
		)
		suiteB := st.File(t, surf, "suite_b.py",
			class("Cart", []*syntax.Draft{dotted("plugin.Suite")}, st.Func("TestCart")),
		)
		launchA := st.File(t, surf, "a_launch.py",
			st.Call(dotted("plugin.Run"), st.Name("t"), st.Call(st.Name("Shop"))),
			st.Call(dotted("plugin.Run"), st.Name("t"), st.Call(st.Name("Cart"))),
		)
		launchZ := st.File(t, surf, "z_launch.py",
			st.Call(dotted("plugin.Run"), st.Name("t"), st.Call(st.Name("Shop"))),
		)
		trees := map[string]*syntax.Tree{
			"suite_a.py":  suiteA,
			"suite_b.py":  suiteB,
			"a_launch.py": launchA,
			"z_launch.py": launchZ,
		}
		runOrder := func(first, second *syntax.Tree) ([]*Test, []*Test) {
			prog := &assumedByFile{
				double:       &double{trees: trees, imports: map[string]string{"plugin": "plugin"}},
				assumedFiles: map[string][]resolve.Assumption{c.assumedFile: assumed},
			}
			scan := testScan(prog, set, nil)
			t1, _, err1 := scan.Discover(first)
			if err1 != nil {
				t.Fatalf("%s: first discover failed: %v", name, err1)
			}
			t2, _, err2 := scan.Discover(second)
			if err2 != nil {
				t.Fatalf("%s: second discover failed: %v", name, err2)
			}
			return t1, t2
		}

		a1, b1 := runOrder(suiteA, suiteB)
		b2, a2 := runOrder(suiteB, suiteA)

		if len(a1) != 1 || len(a2) != 1 || len(b1) != 1 || len(b2) != 1 {
			t.Fatalf("%s: unexpected test counts: a=(%d,%d) b=(%d,%d)", name, len(a1), len(a2), len(b1), len(b2))
		}
		if summary(a1) != "Shop/TestShop runs" || summary(a2) != "Shop/TestShop runs" {
			t.Fatalf("%s: unexpected Shop summary: %q vs %q", name, summary(a1), summary(a2))
		}
		if len(a1[0].Assumed) != 0 || len(a2[0].Assumed) != 0 {
			t.Errorf("%s: fewest-assumption launch not kept: forward=%v reverse=%v", name, a1[0].Assumed, a2[0].Assumed)
		}
		if summary(b1) != summary(b2) || len(b1[0].Assumed) != len(b2[0].Assumed) {
			t.Errorf("%s: discovery order changed Cart result: forward=(%q, %d) reverse=(%q, %d)",
				name, summary(b1), len(b1[0].Assumed), summary(b2), len(b2[0].Assumed))
		}
	}
}

// TestMarkReadsPerDirectorySettingsIsolation verifies that inspecting a base
// class in another directory does not pollute markReads settings for the
// requesting test file's directory.
func TestMarkReadsPerDirectorySettingsIsolation(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"base/helpers.py": "import pytest\n\n@pytest.mark.other\nclass Base:\n    pass\n",
		"sub/pytest.ini":  "[pytest]\naddopts = -m \"not slow\"\n",
		"sub/test_a.py":   "import pytest\nfrom base.helpers import Base\n\nclass TestA(Base):\n    @pytest.mark.slow\n    def test_one(self):\n        pass\n",
		"base/test_b.py":  "import pytest\n\n@pytest.mark.slow\ndef test_two():\n    pass\n",
	}
	scan, trees := scanOf(t, frameworks.Builtin(), files)
	byPath := map[string]*syntax.Tree{}
	for _, tree := range trees {
		byPath[tree.Path()] = tree
	}

	subTests, _, err := scan.Discover(byPath["sub/test_a.py"])
	if err != nil {
		t.Fatal(err)
	}
	if len(subTests) != 1 || state(subTests[0].Runs) != "unknown" {
		t.Errorf("sub/test_a.py: got %q, want test_one unknown (selected by sub/pytest.ini)", summary(subTests))
	}

	baseTests, _, err := scan.Discover(byPath["base/test_b.py"])
	if err != nil {
		t.Fatal(err)
	}
	if len(baseTests) != 1 || state(baseTests[0].Runs) != "runs" {
		t.Errorf("base/test_b.py control: got %q, want test_two runs (no pytest.ini in base/)", summary(baseTests))
	}
}

type assumedConstant struct {
	*double
	assumed []resolve.Assumption
}

func (a *assumedConstant) Constant(n syntax.Node) (resolve.Constant, bool) {
	c, ok := a.double.Constant(n)
	if ok && n.Kind() == syntax.Name {
		c.Assumed = slices.Concat(c.Assumed, a.assumed)
	}
	return c, ok
}

// TestMarkReaderIsolation verifies that computing sight.marksReadBy produces
// symmetric observable discovery verdicts and evidence regardless of which
// file triggers the shared sight first.
func TestMarkReaderIsolation(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"conftest.py": "MARK = 'slow'\n\ndef pytest_runtest_setup(item):\n    return item.get_closest_marker(MARK)\n",
		"test_a.py":   "import pytest\n\n@pytest.mark.slow\ndef test_a():\n    pass\n",
		"test_b.py":   "import pytest\n\n@pytest.mark.fast\ndef test_b():\n    pass\n",
	}
	surf := st.Surface(t, "py")
	trees := map[string]*syntax.Tree{}
	for name, src := range files {
		tree, err := syntax.Parse(name, surf, []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		trees[name] = tree
	}
	prog := &assumedConstant{
		double:  &double{trees: trees, imports: map[string]string{"pytest": "pytest"}},
		assumed: []resolve.Assumption{{Reason: "assumed mark name", Name: "MARK"}},
	}

	runOrder := func(first, second string) (string, string, []resolve.Assumption, []resolve.Assumption) {
		s := testScan(prog, frameworks.Builtin(), nil)
		t1, _, err1 := s.Discover(trees[first])
		t2, _, err2 := s.Discover(trees[second])
		if err1 != nil || err2 != nil {
			t.Fatalf("discover failed: %v / %v", err1, err2)
		}
		if len(t1) != 1 || len(t2) != 1 {
			t.Fatalf("expected 1 test per file, got %d and %d", len(t1), len(t2))
		}
		return summary(t1), summary(t2), t1[0].Assumed, t2[0].Assumed
	}
	a1, b1, aa1, ab1 := runOrder("test_a.py", "test_b.py")
	b2, a2, ab2, aa2 := runOrder("test_b.py", "test_a.py")
	if a1 != a2 || b1 != b2 || !slices.Equal(aa1, aa2) || !slices.Equal(ab1, ab2) {
		t.Errorf("asymmetric discovery: forward=(%q/%v, %q/%v) reverse=(%q/%v, %q/%v)",
			a1, aa1, b1, ab1, a2, aa2, b2, ab2)
	}
	if a1 != "test_a unknown" || b1 != "test_b runs" {
		t.Errorf("unexpected verdicts: a=%q b=%q", a1, b1)
	}
}

// TestScanConcurrentDiscovery exercises concurrent Scan.Discover starting on
// different files of shared surfaces simultaneously under -race, verifying
// every expected file was checked.
func TestScanConcurrentDiscovery(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"conftest.py": "def pytest_runtest_setup(item):\n    return item.get_closest_marker('slow')\n",
		"pytest.ini":  "[pytest]\naddopts = -m \"not flakey\"\n",
		"test_1.py":   "import pytest\n\n@pytest.mark.slow\ndef test_one():\n    pass\n",
		"test_2.py":   "import pytest\n\n@pytest.mark.flakey\ndef test_two():\n    pass\n",
		"test_3.py":   "import pytest\n\n@pytest.mark.fast\ndef test_three():\n    pass\n",
		"a_test.go":   "package shop\n\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/suite\"\n)\n\ntype Shop struct{ suite.Suite }\nfunc (s *Shop) TestA() {}\nfunc TestRun(t *testing.T) { suite.Run(t, new(Shop)) }\n",
		"b_test.go":   "package shop\n\nimport \"github.com/stretchr/testify/suite\"\n\ntype Cart struct{ suite.Suite }\nfunc (s *Cart) TestB() {}\n",
	}
	scan, trees := scanOf(t, frameworks.Builtin(), files)
	want := map[string]string{
		"test_1.py": "test_one unknown",
		"test_2.py": "test_two unknown",
		"test_3.py": "test_three runs",
		"a_test.go": "Shop/TestA runs, TestRun runs",
		"b_test.go": "Cart/TestB unknown",
	}

	const workers = 16
	start := make(chan struct{})
	var mu sync.Mutex
	checked := map[string]int{}
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(offset int) {
			defer wg.Done()
			<-start
			for i := range len(trees) {
				tree := trees[(offset+i)%len(trees)]
				tests, _, err := scan.Discover(tree)
				if err != nil {
					t.Errorf("%s: %v", tree.Path(), err)
					return
				}
				if expected, ok := want[tree.Path()]; ok {
					if got := summary(tests); got != expected {
						t.Errorf("%s: got %q, want %q", tree.Path(), got, expected)
					}
					mu.Lock()
					checked[tree.Path()]++
					mu.Unlock()
				}
			}
		}(w)
	}
	close(start)
	wg.Wait()

	for file := range want {
		if checked[file] != workers {
			t.Errorf("%s: checked %d times, want %d", file, checked[file], workers)
		}
	}
}

type panickingProgram struct {
	*double
}

func (p *panickingProgram) Identity(n syntax.Node) resolve.Identity {
	if n.Tree().Path() == "runner.py" {
		panic("boom launch")
	}
	return p.double.Identity(n)
}

// TestSightOnceValueCachesPanic verifies that a panic inside sight.launches is
// cached by sync.OnceValue so subsequent files also fail rather than observing
// an empty launch map.
func TestSightOnceValueCachesPanic(t *testing.T) {
	t.Parallel()
	set := chainTables(t, memberRows, launchedSuite)
	surf := st.Surface(t, "py")
	suiteA := st.File(t, surf, "a.py", class("Shop", []*syntax.Draft{dotted("plugin.Suite")}, st.Func("TestShop")))
	suiteB := st.File(t, surf, "b.py", class("Cart", []*syntax.Draft{dotted("plugin.Suite")}, st.Func("TestCart")))
	runner := st.File(t, surf, "runner.py", st.Call(dotted("plugin.Run"), st.Name("t"), st.Call(st.Name("Shop"))))
	prog := &panickingProgram{
		double: &double{
			trees:   map[string]*syntax.Tree{"a.py": suiteA, "b.py": suiteB, "runner.py": runner},
			imports: map[string]string{"plugin": "plugin"},
		},
	}
	scan := testScan(prog, set, nil)
	if _, _, err := scan.Discover(suiteA); err == nil {
		t.Fatal("first discover: expected error from cached panic")
	}
	if _, _, err := scan.Discover(suiteB); err == nil {
		t.Fatal("second discover: expected error from cached panic, got nil")
	}
}

// TestMarkCarrierResolutionAndIsolation verifies aliased imports, same-named
// unrelated helpers, unsupported dynamic transfers, nested-scope shadowing,
// and framework parameter eligibility in reachable.go.
func TestMarkCarrierResolutionAndIsolation(t *testing.T) {
	t.Parallel()
	const marked = "import pytest\n\n@pytest.mark.slow\ndef test_a():\n    pass\n"
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"aliased import from hook": {
			map[string]string{
				"helper.py":   "def inspect(x):\n    return x.get_closest_marker('slow')\n",
				"conftest.py": "from helper import inspect as check_item\n\ndef pytest_runtest_setup(item):\n    check_item(item)\n",
			},
			"test_a unknown",
		},
		"same-named unrelated helper": {
			map[string]string{
				"other.py":    "def inspect(x):\n    return None\n",
				"helper.py":   "def inspect(obj):\n    return obj.get_closest_marker('slow')\n",
				"conftest.py": "from other import inspect\n\ndef pytest_runtest_setup(item):\n    inspect(item)\n",
			},
			"test_a runs",
		},
		"dynamic transfer in hook": {
			map[string]string{
				"helper.py":   "def inspect(x):\n    return x.get_closest_marker('slow')\n",
				"conftest.py": "import helper\n\ndef pytest_runtest_setup(item):\n    getattr(helper, pick())(item)\n",
			},
			"test_a unknown",
		},
		"nested function shadowing does not leak": {
			map[string]string{
				"shop.py": "def words():\n    x = 'lit'\n    def inner(item):\n        x = item\n    return x.keywords\n",
			},
			"test_a runs",
		},
		"non-fixture function named request": {
			map[string]string{
				"views.py": "def handle(request):\n    return request.keywords\n",
			},
			"test_a runs",
		},
		"decorated non-fixture function named request": {
			map[string]string{
				"web.py":   "def route(fn):\n    return fn\n",
				"views.py": "from web import route\n\n@route\ndef handle(request):\n    return request.keywords\n",
			},
			"test_a runs",
		},
		"decorated non-fixture dynamic call with request": {
			map[string]string{
				"web.py":    "def route(fn):\n    return fn\n",
				"helper.py": "def inspect(x):\n    return x.get_closest_marker('slow')\n",
				"views.py":  "from web import route\nimport helper\n\n@route\ndef handle(request):\n    return getattr(helper, pick())(request)\n",
			},
			"test_a runs",
		},
		"fixture function named request": {
			map[string]string{
				"fixtures.py": "import pytest\n\n@pytest.fixture\ndef fix(request):\n    return request.node.keywords\n",
			},
			"test_a unknown",
		},
		"aliased fixture decorator named request": {
			map[string]string{
				"fixtures.py": "from pytest import fixture as fx\n\n@fx\ndef fix(request):\n    return request.node.keywords\n",
			},
			"test_a unknown",
		},
		"fixture invokes helper via dynamic callee": {
			map[string]string{
				"helper.py":   "def inspect(x):\n    return x.get_closest_marker('slow')\n",
				"fixtures.py": "import pytest\nimport helper\n\n@pytest.fixture\ndef fix(request):\n    return getattr(helper, pick())(request.node)\n",
			},
			"test_a unknown",
		},
	} {
		files := map[string]string{"tests/test_a.py": marked}
		maps.Copy(files, c.files)
		tests := read(t, files)
		if got := under(tests); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestSuiteLaunchReader(t *testing.T) {
	t.Parallel()
	const classes = `package shop
import "github.com/stretchr/testify/suite"
type Shop struct{ suite.Suite }
func (s *Shop) TestA() {}
type Other struct{ suite.Suite }
func (o *Other) TestB() {}
`
	for _, tc := range []struct{ runner, want string }{
		{"github.com/stretchr/testify/suite", "Shop/TestA runs, Other/TestB unknown"},
		{"example.com/other", "Shop/TestA unknown, Other/TestB unknown"},
	} {
		scan, trees := scanOf(t, frameworks.Builtin(), map[string]string{
			"go.mod":          "module example.com/shop\n",
			"classes_test.go": classes,
			"run_test.go":     "package shop\nimport (\n\"testing\"\nstart \"" + tc.runner + "\"\n)\nfunc TestRun(t *testing.T) { f := start.Run; f(t, new(Shop)) }\n",
		})
		// Discover only the classes. The launcher still needs its own reader.
		forFile := scan.forFile
		scoped := false
		scan.forFile = func(tree *syntax.Tree) program {
			scoped = scoped || tree.Path() == "run_test.go"
			return forFile(tree)
		}
		tests, open, err := scan.Discover(trees[0])
		if err != nil || len(open) != 0 || !scoped || summary(tests) != tc.want {
			t.Errorf("%s: %s, %d open, scoped %t, %v", tc.runner, summary(tests), len(open), scoped, err)
		}
	}
}
