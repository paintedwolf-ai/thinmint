package lifecycle

import (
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
			scan := newScan(prog, set, nil)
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

// TestMarkReaderIsolation verifies that computing sight.marksReadBy uses a
// fresh local reader without mutating any caller's e.relied and produces
// symmetric results regardless of which file triggers it first.
func TestMarkReaderIsolation(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"conftest.py": "MARK = 'slow'\n\ndef pytest_runtest_setup(item):\n    return item.get_closest_marker(MARK)\n",
		"test_a.py":   "import pytest\n\n@pytest.mark.slow\ndef test_a():\n    pass\n",
		"test_b.py":   "import pytest\n\n@pytest.mark.slow\ndef test_b():\n    pass\n",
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
	scan := newScan(prog, frameworks.Builtin(), nil)

	// Neither the first nor second caller's reader.relied should be mutated by markReads.
	for i, name := range []string{"test_a.py", "test_b.py"} {
		r := scan.newReader()
		p := newProject(scan, r.constantText)
		reads := p.markReads(trees[name], "pytest")
		if !slices.Contains(reads.names, "slow") {
			t.Fatalf("caller %d (%s): expected 'slow' in markReads, got %+v", i, name, reads)
		}
		if len(r.relied) != 0 {
			t.Errorf("caller %d (%s): markReads mutated caller reader.relied: %v", i, name, r.relied)
		}
	}

	// Symmetric full discovery in both orders.
	runOrder := func(first, second string) (string, string, int, int) {
		s := newScan(prog, frameworks.Builtin(), nil)
		t1, _, err1 := s.Discover(trees[first])
		t2, _, err2 := s.Discover(trees[second])
		if err1 != nil || err2 != nil {
			t.Fatalf("discover failed: %v / %v", err1, err2)
		}
		return summary(t1), summary(t2), len(t1[0].Assumed), len(t2[0].Assumed)
	}
	a1, b1, na1, nb1 := runOrder("test_a.py", "test_b.py")
	b2, a2, nb2, na2 := runOrder("test_b.py", "test_a.py")
	if a1 != a2 || b1 != b2 || na1 != na2 || nb1 != nb2 {
		t.Errorf("asymmetric discovery: forward=(%q/%d, %q/%d) reverse=(%q/%d, %q/%d)",
			a1, na1, b1, nb1, a2, na2, b2, nb2)
	}
	if a1 != "test_a unknown" || b1 != "test_b unknown" {
		t.Errorf("unexpected verdicts: a=%q b=%q", a1, b1)
	}
}

// TestScanConcurrentDiscovery exercises concurrent Scan.Discover across files
// sharing sight.launches and sight.marksReadBy under -race.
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
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for _, tree := range trees {
				tests, _, err := scan.Discover(tree)
				if err != nil {
					t.Errorf("%s: %v", tree.Path(), err)
					return
				}
				if w, ok := want[tree.Path()]; ok {
					if got := summary(tests); got != w {
						t.Errorf("%s: got %q, want %q", tree.Path(), got, w)
					}
				}
			}
		}()
	}
	close(start)
	wg.Wait()
}

type panickingProgram struct {
	*double
	panicOnVisible bool
}

func (p *panickingProgram) Visible(surface string) []*syntax.Tree {
	if p.panicOnVisible {
		panic("boom visible")
	}
	return p.double.Visible(surface)
}

func (p *panickingProgram) Identity(n syntax.Node) resolve.Identity {
	if !p.panicOnVisible && n.Tree().Path() == "runner.py" {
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
	scan := newScan(prog, set, nil)
	if _, _, err := scan.Discover(suiteA); err == nil {
		t.Fatal("first discover: expected error from cached panic")
	}
	if _, _, err := scan.Discover(suiteB); err == nil {
		t.Fatal("second discover: expected error from cached panic, got nil")
	}
}
