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
	repeat := func(n int, line string) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(strings.ReplaceAll(line, "#", fmt.Sprint(i)))
		}
		return b.String()
	}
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

// Rules ask of each value what each unknown reaches. Only the asking may grow with
// the square, not the walks behind it.
func TestReachIsWalkedOnceForAllWhoAsk(t *testing.T) {
	for name, shape := range map[string]func(n int) map[string]string{
		"py": func(n int) map[string]string {
			return map[string]string{"test_a.py": "import far\n\ndef test_a():\n    a = far.make()\n" + strings.Repeat("    a = far.change(a)\n    assert a.size == 1\n", n)}
		},
		"go": func(n int) map[string]string {
			return map[string]string{"go.mod": "module example.com/shop\n", "a_test.go": "package shop\n\nimport (\n\t\"testing\"\n\n\t\"example.com/far\"\n)\n\nfunc TestA(t *testing.T) {\n\ta := far.Make()\n" + strings.Repeat("\ta = far.Change(a)\n\tif a.Size != 1 {\n\t\tt.Fatal()\n\t}\n", n) + "}\n"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			cost := func(n int) float64 {
				x := lowered(t, shape(n))
				if len(x.Unknowns) < n || len(x.Checks) < n {
					t.Fatalf("%d unknowns and %d checks, want %d of each", len(x.Unknowns), len(x.Checks), n)
				}
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				for range 20 {
					for _, c := range x.Checks {
						for _, v := range c.Operands {
							x.Supports(v)
							x.Touched(v)
							for _, u := range x.Unknowns {
								u.Reaches(v)
							}
						}
					}
				}
				runtime.ReadMemStats(&after)
				return float64(after.TotalAlloc-before.TotalAlloc) / (1 << 20)
			}
			small, large := cost(50), cost(100)
			t.Logf("50: %.2f MiB, 100: %.2f MiB", small, large)
			// Each value is walked once, and has twice as much behind it.
			if large > 6*small || large > 40 {
				t.Errorf("asking about twice the size takes %.1f times the memory, %.0f MiB", large/small, large)
			}
		})
	}
}
