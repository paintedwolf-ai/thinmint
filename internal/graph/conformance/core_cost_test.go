package conformance_test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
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
				return float64(after.TotalAlloc-before.TotalAlloc) / (1 << 20), float64(len(test.Values)), float64(len(test.Flows))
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
	checks := strings.Repeat("    assert a.x\n    assert a.y\n", 20)
	for name, c := range map[string]struct {
		files       map[string]string
		least, most float64 // the part in functions
	}{
		"without a function":  {map[string]string{"test_a.py": "def test_a():\n    a = make()\n" + checks}, 0, 0},
		"in a function":       {map[string]string{"test_a.py": "def has(a):\n" + checks + "\ndef test_a():\n    has(make())\n"}, 0.8, 0.99},
		"in a function of it": {map[string]string{"test_a.py": "def has(a):\n" + checks + "\ndef on(a):\n    has(a)\n\ndef test_a():\n    on(make())\n"}, 0.8, 0.99},
		"half in a function":  {map[string]string{"test_a.py": "def has(a):\n" + checks + "\ndef test_a():\n    a = make()\n    has(a)\n" + checks}, 0.3, 0.7},
		"in a function that a subtest calls": {map[string]string{"go.mod": "module example.com/shop\n", "a_test.go": "package shop\n\nimport \"testing\"\n\nfunc has(t *testing.T, a *box) {\n" +
			strings.Repeat("\tif a.x != 1 {\n\t\tt.Fatal()\n\t}\n", 20) + "}\n\nfunc TestA(t *testing.T) {\n\tt.Run(\"one\", func(t *testing.T) { has(t, open()) })\n}\n"}, 0.7, 0.99},
	} {
		r, err := readCore(c.files)
		if err != nil {
			t.Fatal(err)
		}
		counted := 0
		for _, x := range r.all() {
			if x.Cost.Work == 0 {
				continue
			}
			counted++
			if part := float64(x.Cost.Entered) / float64(x.Cost.Work); part < c.least || part > c.most {
				t.Errorf("%s: %d of %d in functions", name, x.Cost.Entered, x.Cost.Work)
			}
			if len(x.Cost.Limits) > 0 {
				t.Errorf("%s: reached %q", name, x.Cost.Limits)
			}
		}
		if counted != 1 {
			t.Errorf("%s: the work is counted on %d tests", name, counted)
		}
	}
}

// A bound that a test reaches has a name, and the test is no longer complete.
func TestLimitsHaveNames(t *testing.T) {
	deep := "def f0(a):\n    assert a\n\n"
	for i := 1; i < 20; i++ {
		deep += fmt.Sprintf("def f%d(a):\n    f%d(a)\n\n", i, i-1)
	}
	for name, c := range map[string]struct{ text, limit string }{
		"deep functions": {deep + "def test_a():\n    f19(make())\n", "helper depth limit"},
		"not so deep":    {deep + "def test_a():\n    f9(make())\n", ""},
		"many calls":     {"def has(a):\n    assert a\n\ndef test_a():\n" + strings.Repeat("    has(make())\n", 600), "helper call limit"},
	} {
		x := lowered(t, map[string]string{"test_a.py": c.text})
		if got := strings.Join(x.Cost.Limits, ", "); got != c.limit {
			t.Errorf("%s: reached %q, want %q", name, got, c.limit)
		}
		if x.Incomplete() != (c.limit != "") {
			t.Errorf("%s: incomplete %v", name, x.Incomplete())
		}
	}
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
