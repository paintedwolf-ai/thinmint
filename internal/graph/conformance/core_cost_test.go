package conformance_test

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// The work for a test grows with what it holds, and not with its square or
// faster. Each shape is lowered at a size and at twice that size.
func TestCostGrowsWithTheTest(t *testing.T) {
	for name, shape := range map[string]func(n int) map[string]string{
		"py variables": func(n int) map[string]string {
			return map[string]string{"test_a.py": "def test_a():\n" + repeat(n, "    a# = make(#)\n    a#.size = 1\n") + "    assert a0\n"}
		},
		"py branches": func(n int) map[string]string {
			return map[string]string{"test_a.py": "def test_a():\n    seen = 0\n" + repeat(n, "    if flag(#):\n        seen = #\n") + "    assert seen\n"}
		},
		"py checks": func(n int) map[string]string {
			return map[string]string{"test_a.py": "def test_a():\n" + repeat(n, "    x = make(#)\n    assert x.a == #\n    assert x.b[0] == #\n")}
		},
		"py attempts": func(n int) map[string]string {
			return map[string]string{"test_a.py": "def test_a():\n    out = []\n" + repeat(n, "    try:\n        out = make(#)\n    except ValueError:\n        out = None\n") + "    assert out\n"}
		},
		"py cleanup": func(n int) map[string]string {
			return map[string]string{"test_a.py": "def test_a():\n    try:\n" + repeat(n, "        a# = make(#)\n        a#.size = 1\n") + "        assert a0\n    finally:\n        clean()\n"}
		},
		"py cleanup and checks": func(n int) map[string]string {
			return map[string]string{"test_a.py": "def test_a():\n    try:\n" + repeat(n, "        a# = make(#)\n        assert a#.size\n") + "    finally:\n        clean()\n"}
		},
		"py providers": func(n int) map[string]string {
			layer := "@pytest.fixture\ndef l#(l@, r@):\n    return l@ + r@\n\n@pytest.fixture\ndef r#(l@, r@):\n    return l@ - r@\n\n"
			b := "import pytest\n\n@pytest.fixture\ndef l0():\n    return 1\n\n@pytest.fixture\ndef r0():\n    return 2\n\n"
			for i := 1; i < n/10; i++ {
				b += strings.NewReplacer("#", fmt.Sprint(i), "@", fmt.Sprint(i-1)).Replace(layer)
			}
			return map[string]string{"test_a.py": b + fmt.Sprintf("def test_a(l%d):\n    assert l%d == 1\n", n/10-1, n/10-1)}
		},
		"py one object": func(n int) map[string]string {
			return map[string]string{"test_a.py": "def test_a():\n    a = make()\n" + repeat(n, "    if a.f#():\n        assert a.g#()\n") + "    assert a.done\n"}
		},
		"py joined doubles that other code gets": func(n int) map[string]string {
			return map[string]string{"test_a.py": "from unittest.mock import Mock\n\ndef test_a():\n    a = Mock()\n    b = Mock()\n" + repeat(n, "    if flag(#):\n        a = b\n    else:\n        b = a\n") + "    send(a, b)\n    assert a.size == 1\n"}
		},
		"py collections of themselves": func(n int) map[string]string {
			return map[string]string{"test_a.py": "def test_a():\n    a = [make()]\n" + repeat(n, "    a = [a, a]\n") + "    send([a])\n    assert a == 1\n"}
		},
		"py conditions of themselves": func(n int) map[string]string {
			return map[string]string{"test_a.py": "def test_a():\n    a = make()\n" + repeat(n, "    a = a and a\n") + "    assert a\n"}
		},
		"py members of one object": func(n int) map[string]string {
			return map[string]string{"test_a.py": "def test_a():\n    a = make()\n" + repeat(n, "    a.f#(1)\n    assert a.g#.size == #\n")}
		},
		"py helper calls": func(n int) map[string]string {
			return map[string]string{"test_a.py": "def same(a, b):\n    left = a.value\n    right = b.value\n    assert left == right\n\ndef test_a():\n" + repeat(n, "    same(make(#), make(0))\n")}
		},
		"py nested helpers": func(n int) map[string]string {
			return map[string]string{"test_a.py": "def has(a):\n    assert a\n\ndef both(a):\n    has(a.x)\n    has(a.y)\n\ndef test_a():\n" + repeat(n, "    both(make(#))\n")}
		},
		"go early failures": func(n int) map[string]string {
			return map[string]string{"go.mod": "module example.com/shop\n", "a_test.go": "package shop\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n" + repeat(n, "\ta#, err := open(#)\n\tif err != nil {\n\t\tt.Fatal(err)\n\t}\n\tdefer a#.Close()\n") + "}\n"}
		},
		"go expected calls with links that have no row": func(n int) map[string]string {
			return map[string]string{"go.mod": "module example.com/shop\n", "a_test.go": "package shop\n\nimport (\n\t\"testing\"\n\n\t\"github.com/stretchr/testify/mock\"\n)\n\nfunc TestA(t *testing.T) {\n\tm := new(mock.Mock)\n" + repeat(n/10, "\tm.On(\"Save\", #).Return(#).WaitUntil(after(#)).Run(note).Once()\n") + "\tm.AssertExpectations(t)\n}\n"}
		},
		"go variables outside the functions beside calls": func(n int) map[string]string {
			return map[string]string{"go.mod": "module example.com/shop\n", "a_test.go": "package shop\n\nimport \"testing\"\n\n" + repeat(n, "var a# int\n") + "\nfunc TestA(t *testing.T) {\n" + repeat(n, "\ta# = #\n") + repeat(n, "\tsend(#)\n") + "\tif a0 != 0 {\n\t\tt.Fatal()\n\t}\n}\n"}
		},
		"go variables outside the functions, each read after another call": func(n int) map[string]string {
			return map[string]string{"go.mod": "module example.com/shop\n", "a_test.go": "package shop\n\nimport \"testing\"\n\n" + repeat(n, "var a# int\n") + "\nfunc TestA(t *testing.T) {\n" + repeat(n, "\ta# = #\n") + repeat(n, "\tsend(#)\n\tif a# != 0 {\n\t\tt.Fatal()\n\t}\n") + "}\n"}
		},
		"go variables outside the functions, known since different calls": func(n int) map[string]string {
			return map[string]string{"go.mod": "module example.com/shop\n", "a_test.go": "package shop\n\nimport \"testing\"\n\n" + repeat(n, "var a# int\n") + "\nfunc TestA(t *testing.T) {\n" + repeat(n, "\ta# = #\n\tsend(#)\n") + repeat(n, "\tnote(a#)\n") + "}\n"}
		},
		"go function that writes many variables": func(n int) map[string]string {
			return map[string]string{"go.mod": "module example.com/shop\n", "shop.go": "package shop\n\n" + repeat(n, "var a# int\n") + "\nfunc Change() {\n" + repeat(n, "\ta# = next()\n") + "}\n", "a_test.go": "package shop\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n" + repeat(n, "\tChange()\n") + "\tif a0 != 0 {\n\t\tt.Fatal()\n\t}\n}\n"}
		},
		"go variable that is only declared, read between calls": func(n int) map[string]string {
			return map[string]string{"go.mod": "module example.com/shop\n", "a_test.go": "package shop\n\nimport \"testing\"\n\nvar limit, other int\n\nfunc TestA(t *testing.T) {\n\tother = 1\n" + repeat(n, "\tsend(#)\n\tif limit != 3 {\n\t\tt.Fatal()\n\t}\n") + "}\n"}
		},
		"py patched name, read between calls": func(n int) map[string]string {
			return map[string]string{"shop.py": "LIMIT = 3\nother = 1\n", "test_a.py": "import shop\n\ncount = 0\n\ndef test_a(monkeypatch):\n    global count\n    count = 1\n    monkeypatch.setattr(shop, 'LIMIT', 5)\n" + repeat(n, "    send(#)\n    assert shop.LIMIT == 5\n")}
		},
		"go literals": func(n int) map[string]string {
			return map[string]string{"go.mod": "module example.com/shop\n", "a_test.go": "package shop\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n" + repeat(n, "\tif got := total(func() int { return # }); got != # {\n\t\tt.Errorf(\"got %d\", got)\n\t}\n") + "}\n"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			cost := func(n int) (memory, values, edges float64) {
				files := shape(n)
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				test := lowered(t, files)
				runtime.ReadMemStats(&after)
				var depEdges int
				for _, v := range test.Values {
					depEdges += len(v.Args) + len(v.Deps)
					if v.Receiver != nil {
						depEdges++
					}
				}
				return float64(after.TotalAlloc-before.TotalAlloc) / (1 << 20), float64(len(test.Values)), float64(depEdges)
			}
			cost(20) // what is made once
			small, few, short := cost(100)
			large, many, long := cost(200)
			t.Logf("100: %.1f MiB, %.0f values and %.0f edges, 200: %.1f MiB, %.0f values and %.0f edges", small, few, short, large, many, long)
			if large > 3*small {
				t.Errorf("twice the size takes %.1f times the memory", large/small)
			}
			if many > 2.5*few {
				t.Errorf("twice the size has %.1f times the values", many/few)
			}
			if long > 2.5*short {
				t.Errorf("twice the size has %.1f times the edges", long/short)
			}
		})
	}
}

// What a test cost says how much of the work was in functions that it calls,
// however deep they are, and counts a test that it starts once.
func TestCostOfATest(t *testing.T) {
	singleCost := func(name string, files map[string]string) graph.Cost {
		t.Helper()
		r, err := readCore(files)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var got graph.Cost
		counted := 0
		for _, x := range r.all() {
			if x.Cost.Work == 0 {
				if x.Cost.Entered != 0 {
					t.Errorf("%s: uncounted test %s has entered work %d", name, x.Name, x.Cost.Entered)
				}
				continue
			}
			counted++
			got = x.Cost
			if len(x.Cost.Limits) > 0 {
				t.Errorf("%s: reached %q", name, x.Cost.Limits)
			}
		}
		if counted != 1 {
			t.Fatalf("%s: the work is counted on %d tests, want 1", name, counted)
		}
		return got
	}

	checks := func(obj, prefix string, n int) string {
		return repeat(n, fmt.Sprintf("    assert %s.%s#\n", obj, prefix))
	}

	direct := singleCost("without a function", map[string]string{
		"test_a.py": "def test_a():\n    a = make()\n" + checks("a", "x", 10),
	})
	if direct.Work <= 0 || direct.Entered != 0 {
		t.Errorf("without a function: got %+v, want Work > 0 and Entered == 0", direct)
	}

	inHelper10 := singleCost("in a function (10)", map[string]string{
		"test_a.py": "def has(a):\n" + checks("a", "x", 10) + "\ndef test_a():\n    has(make())\n",
	})
	inHelper20 := singleCost("in a function (20)", map[string]string{
		"test_a.py": "def has(a):\n" + checks("a", "x", 20) + "\ndef test_a():\n    has(make())\n",
	})
	if inHelper10.Entered <= 0 || inHelper10.Entered >= inHelper10.Work {
		t.Errorf("in a function (10): got %+v, want 0 < Entered < Work", inHelper10)
	}
	if inHelper20.Entered <= inHelper10.Entered {
		t.Errorf("doubling helper work did not increase Entered: 10=%+v, 20=%+v", inHelper10, inHelper20)
	}
	if outer10, outer20 := inHelper10.Work-inHelper10.Entered, inHelper20.Work-inHelper20.Entered; outer10 != outer20 {
		t.Errorf("helper growth changed outer work: 10=%d, 20=%d", outer10, outer20)
	}

	nested := singleCost("in a function of it", map[string]string{
		"test_a.py": "def has(a):\n" + checks("a", "x", 10) + "\ndef on(a):\n    has(a)\n\ndef test_a():\n    on(make())\n",
	})
	if nested.Entered <= inHelper10.Entered || nested.Entered >= 2*inHelper10.Entered {
		t.Errorf("nested helper work should include wrapper without double-counting: nested=%+v, single=%+v", nested, inHelper10)
	}
	if nestedOuter, singleOuter := nested.Work-nested.Entered, inHelper10.Work-inHelper10.Entered; nestedOuter != singleOuter {
		t.Errorf("nested helper changed outer work: nested=%d, single=%d", nestedOuter, singleOuter)
	}

	split := singleCost("split between test and helper", map[string]string{
		"test_a.py": "def has(a):\n" + checks("a", "x", 10) + "\ndef test_a():\n    b = make()\n    has(make())\n" + checks("b", "y", 10),
	})
	if split.Entered != inHelper10.Entered {
		t.Errorf("independent work in test changed helper Entered: split=%+v, helper=%+v", split, inHelper10)
	}
	if splitOuter, helperOuter := split.Work-split.Entered, inHelper10.Work-inHelper10.Entered; splitOuter <= helperOuter {
		t.Errorf("independent work in test did not increase outer work: split=%d, helper=%d", splitOuter, helperOuter)
	}

	goSubtest := func(n int) graph.Cost {
		return singleCost(fmt.Sprintf("go subtest (%d)", n), map[string]string{
			"go.mod": "module example.com/shop\n",
			"a_test.go": "package shop\n\nimport \"testing\"\n\nfunc has(t *testing.T, a *box) {\n" +
				repeat(n, "\tif a.x# != 1 {\n\t\tt.Fatal()\n\t}\n") +
				"}\n\nfunc TestA(t *testing.T) {\n\tt.Run(\"one\", func(t *testing.T) { has(t, open()) })\n}\n",
		})
	}
	sub10, sub20 := goSubtest(10), goSubtest(20)
	if sub10.Entered <= 0 || sub10.Entered >= sub10.Work {
		t.Errorf("go subtest (10): got %+v, want 0 < Entered < Work", sub10)
	}
	if sub20.Entered <= sub10.Entered {
		t.Errorf("doubling go subtest helper work did not increase Entered: 10=%+v, 20=%+v", sub10, sub20)
	}
	if outer10, outer20 := sub10.Work-sub10.Entered, sub20.Work-sub20.Entered; outer10 != outer20 {
		t.Errorf("go subtest helper growth changed outer work: 10=%d, 20=%d", outer10, outer20)
	}
}

// A bound that a test reaches has a name, and the test is no longer complete.
func TestLimitsHaveNames(t *testing.T) {
	deep := "def f0(a):\n    assert a\n\n"
	for i := 1; i < 20; i++ {
		deep += fmt.Sprintf("def f%d(a):\n    f%d(a)\n\n", i, i-1)
	}
	for name, c := range map[string]struct {
		text       string
		limit      string
		incomplete bool
	}{
		"deep functions":                   {deep + "def test_a():\n    f19(1)\n", "helper depth limit", true},
		"not so deep":                      {deep + "def test_a():\n    f9(1)\n", "", false},
		"not so deep with unresolved call": {deep + "def test_a():\n    f9(make())\n", "", true},
		"unreachable deep functions":       {deep + "def test_a():\n    if False:\n        f19(1)\n    assert 1 == 1\n", "", false},
		"many calls":                       {"def has(a):\n    assert a\n\ndef test_a():\n" + strings.Repeat("    has(1)\n", 600), "helper call limit", true},
	} {
		x := lowered(t, map[string]string{"test_a.py": c.text})
		if got := strings.Join(x.Cost.Limits, ", "); got != c.limit {
			t.Errorf("%s: reached %q, want %q", name, got, c.limit)
		}
		if x.Incomplete() != c.incomplete {
			t.Errorf("%s: incomplete %v, want %v (reasons: %v)", name, x.Incomplete(), c.incomplete, x.Reasons)
		}
	}

	// Reusing cached helper summaries at different call depths in one file still
	// reports the named limit on deep callers and keeps shallow callers clean.
	for name, body := range map[string]string{
		"shallow then deep":  deep + "def test_shallow():\n    f9(1)\n\ndef test_deep():\n    f19(1)\n",
		"deep then shallow":  deep + "def test_deep():\n    f19(1)\n\ndef test_shallow():\n    f9(1)\n",
		"deep reused deeper": deep + "def wrap(a):\n    f19(a)\n\ndef test_shallow():\n    f9(1)\n\ndef test_deep():\n    wrap(1)\n",
	} {
		r, err := readCore(map[string]string{"test_a.py": body})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		byName := map[string]*graph.Test{}
		for _, x := range r.all() {
			byName[x.Name] = x
		}
		shallow, deepTest := byName["test_shallow"], byName["test_deep"]
		if shallow == nil || deepTest == nil {
			t.Fatalf("%s: missing expected tests in %v", name, byName)
		}
		if len(shallow.Cost.Limits) != 0 || shallow.Incomplete() {
			t.Errorf("%s: test_shallow got limits=%q incomplete=%v, want none and false", name, shallow.Cost.Limits, shallow.Incomplete())
		}
		if got := strings.Join(deepTest.Cost.Limits, ", "); got != "helper depth limit" || !deepTest.Incomplete() {
			t.Errorf("%s: test_deep got limits=%q incomplete=%v, want helper depth limit and true", name, got, deepTest.Incomplete())
		}
	}

	// Pure (checkless) helper chains on cold and warm summary caches:
	// - a 20-deep pure chain resolves via summary once within maxDepth without hitting the limit;
	// - a 36-deep pure chain (> 2*maxDepth) hits the named limit in either order.
	pure := func(n int) string {
		b := "def p0(a):\n    return a\n\n"
		for i := 1; i < n; i++ {
			b += fmt.Sprintf("def p%d(a):\n    return p%d(a)\n\n", i, i-1)
		}
		return b
	}
	for name, c := range map[string]struct {
		text       string
		wantLimits map[string]string
	}{
		"pure 20-deep cold": {
			pure(20) + "def test_a():\n    assert p19(1) == 1\n",
			map[string]string{"test_a": ""},
		},
		"pure 20-deep warm": {
			pure(20) + "def test_shallow():\n    assert p9(1) == 1\n\ndef test_deep():\n    assert p19(1) == 1\n",
			map[string]string{"test_shallow": "", "test_deep": ""},
		},
		"pure 36-deep cold": {
			pure(36) + "def test_deep():\n    assert p35(1) == 1\n",
			map[string]string{"test_deep": "helper depth limit"},
		},
		"pure 36-deep warm after shallow": {
			pure(36) + "def test_shallow():\n    assert p15(1) == 1\n\ndef test_deep():\n    assert p35(1) == 1\n",
			map[string]string{"test_shallow": "", "test_deep": "helper depth limit"},
		},
		"pure 36-deep before shallow": {
			pure(36) + "def test_deep():\n    assert p35(1) == 1\n\ndef test_shallow():\n    assert p15(1) == 1\n",
			map[string]string{"test_shallow": "", "test_deep": "helper depth limit"},
		},
	} {
		r, err := readCore(map[string]string{"test_a.py": c.text})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		seen := make(map[string]bool, len(c.wantLimits))
		for _, x := range r.all() {
			want, ok := c.wantLimits[x.Name]
			if !ok {
				t.Errorf("%s: unexpected discovered test %q", name, x.Name)
				continue
			}
			seen[x.Name] = true
			if got := strings.Join(x.Cost.Limits, ", "); got != want {
				t.Errorf("%s/%s: reached %q, want %q", name, x.Name, got, want)
			}
			if x.Incomplete() != (want != "") {
				t.Errorf("%s/%s: incomplete %v, want %v", name, x.Name, x.Incomplete(), want != "")
			}
		}
		for wantName := range c.wantLimits {
			if !seen[wantName] {
				t.Errorf("%s: expected test %q was not discovered", name, wantName)
			}
		}
	}
}

// Final merge in finish drops dead path-local choices while preserving histories,
// skip verdicts, divergent and caught exits, assumptions, and unresolved branches.
func TestFinalMergePreservesFacts(t *testing.T) {
	t.Run("divergent branch preserves guard and checks", func(t *testing.T) {
		x := lowered(t, map[string]string{"test_a.py": "def test_a():\n    x = make()\n    if x == 1:\n        y = 1\n        assert y == 1\n    else:\n        y = 2\n"})
		if len(x.Paths) != 2 {
			t.Fatalf("got %d paths, want 2", len(x.Paths))
		}
		var sawThen, sawElse bool
		for _, p := range x.Paths {
			if p.Guard == nil {
				t.Errorf("expected path Guard to be preserved, got nil")
			}
			if p.TookThen && len(p.Checks) == 1 {
				sawThen = true
			}
			if !p.TookThen && len(p.Checks) == 0 {
				sawElse = true
			}
		}
		if !sawThen || !sawElse {
			t.Errorf("missing expected branch paths: sawThen=%v sawElse=%v", sawThen, sawElse)
		}
	})

	t.Run("skip decisions", func(t *testing.T) {
		always := lowered(t, map[string]string{"test_a.py": "import pytest\n\ndef test_a():\n    x = make()\n    if x:\n        pytest.skip('a')\n    else:\n        pytest.skip('b')\n"})
		if !always.Skipped || always.MaySkip {
			t.Errorf("all-skip test: Skipped=%v MaySkip=%v, want true false", always.Skipped, always.MaySkip)
		}
		maybe := lowered(t, map[string]string{"test_a.py": "import pytest\n\ndef test_a():\n    x = make()\n    if x:\n        pytest.skip('a')\n    assert x == 1\n"})
		if maybe.Skipped || !maybe.MaySkip {
			t.Errorf("conditional-skip test: Skipped=%v MaySkip=%v, want false true", maybe.Skipped, maybe.MaySkip)
		}
	})

	t.Run("divergent and caught exits", func(t *testing.T) {
		x := lowered(t, map[string]string{"test_a.py": "def test_a():\n    x = make()\n    if x:\n        return\n    try:\n        raise ValueError('boom')\n    except ValueError:\n        assert x == 0\n"})
		var sawReturn, sawCaught bool
		for _, p := range x.Paths {
			if p.HasExit("return") && !p.HasCaughtFailure() {
				sawReturn = true
			}
			if p.HasCaughtFailure() && len(p.Checks) == 1 {
				sawCaught = true
			}
		}
		if !sawReturn || !sawCaught {
			t.Errorf("missing expected exits: sawReturn=%v sawCaught=%v", sawReturn, sawCaught)
		}
	})

	t.Run("assumptions on unresolved call", func(t *testing.T) {
		x := lowered(t, map[string]string{"test_a.py": "def test_a():\n    x = make()\n    if x:\n        assert x == 1\n"})
		for i, p := range x.Paths {
			if !slices.ContainsFunc(p.Assumptions, func(op *graph.Operation) bool { return op.Name == "make" }) {
				t.Errorf("path %d missing assumption for unresolved call make()", i)
			}
		}
	})

	t.Run("unresolved branch preserves Unknown", func(t *testing.T) {
		x := lowered(t, map[string]string{"test_a.py": "def test_a():\n    x = make()\n    try:\n        if x:\n            raise ValueError('boom')\n        assert x == 0\n    except UnknownError:\n        assert x == 1\n"})
		var sawKnown, sawUnknown bool
		for _, p := range x.Paths {
			if p.Unknown {
				sawUnknown = true
			} else {
				sawKnown = true
			}
		}
		if !sawKnown || !sawUnknown {
			t.Errorf("expected both known and unknown paths to survive final merge: sawKnown=%v sawUnknown=%v (paths=%d)", sawKnown, sawUnknown, len(x.Paths))
		}
	})

	t.Run("early returns with live locals grow linearly", func(t *testing.T) {
		shape := func(n int) map[string]string {
			return map[string]string{
				"test_a.py": "from shop import price\n\ndef test_a():\n" +
					repeat(n, "    c# = price(#)\n    if c#:\n        return\n") +
					"    assert c0 == 0\n",
			}
		}
		small := lowered(t, shape(100)).Cost.Work
		large := lowered(t, shape(200)).Cost.Work
		if float64(large) > 2.5*float64(small) || large > 3_000_000 {
			t.Errorf("early returns grew superlinearly: 100=%d, 200=%d (ratio %.2f)", small, large, float64(large)/float64(small))
		}
	})
}

// repeat writes a text once for each number, which takes the place of #.
func repeat(n int, text string) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(strings.ReplaceAll(text, "#", fmt.Sprint(i)))
	}
	return b.String()
}

// Twice the source is at most about twice the work, and none of these comes near
// the bound on the work of a test.
func TestWorkGrowsWithTheSource(t *testing.T) {
	branch := func(text string) func(int) string {
		return func(n int) string {
			return "from shop import price, note\n\ndef test_a():\n    x = price(1)\n" + repeat(n, text) + "    assert x.z == 1\n"
		}
	}
	for name, shape := range map[string]func(n int) string{
		"calls in a row":         branch("    y# = price(#)\n"),
		"branch on a member":     branch("    if x.c#:\n        note(#)\n"),
		"branch on a call":       branch("    c# = price(#)\n    if c#:\n        note(#)\n"),
		"branch with a check":    branch("    if x.c#:\n        assert x.d#\n"),
		"two members in a check": branch("    assert x.c# and x.d#\n"),
		"choice of a value":      branch("    y# = 1 if x.c# else 2\n"),
	} {
		cost := func(n int) int { return lowered(t, map[string]string{"test_a.py": shape(n)}).Cost.Work }
		small, large := cost(100), cost(200)
		if float64(large) > 2.5*float64(small) || large > 3_000_000 {
			t.Errorf("%s: %d for 100 and %d for 200", name, small, large)
		}
	}
	// Functions that all call each other end by a bound with a name.
	for _, g := range []int{6, 10, 20} {
		text := ""
		for i := range g {
			text += fmt.Sprintf("def f%d(x):\n    assert x.a%d\n", i, i)
			for j := range g {
				if j != i {
					text += fmt.Sprintf("    if x.c%d:\n        f%d(x.b%d)\n", j, j, j)
				}
			}
			text += "\n"
		}
		x := lowered(t, map[string]string{"test_a.py": text + "def test_a():\n    f0(make())\n"})
		if x.Cost.Work > 3_000_000 || len(x.Cost.Limits) == 0 || !x.Incomplete() {
			t.Errorf("%d functions that call each other: %+v, incomplete %v", g, x.Cost, x.Incomplete())
		}
	}
}
