package index

import (
	"context"
	"fmt"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// lines repeats a text for i from 0 to n-1. Each %d is i, and each %[2]d the
// number after it.
func lines(n int, text string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, text, i, i+1)
	}
	return b.String()
}

// Source in which the same thing is reached on two ways at every level doubles
// the work with each level, unless its answer is kept.
var shapes = map[string]struct {
	n      int // the levels of the small one, and half of those of the large
	test   string
	source func(n int) files
}{
	"py conditions in a row": {40, "test_a.py", func(n int) files {
		return files{"test_a.py": "def test_a(x):\n    y = 0\n" + lines(n, "    if x == %[1]d:\n        y = %[2]d\n") + "    assert y == 0\n"}
	}},
	"py functions that call the next one twice": {8, "test_a.py", func(n int) files {
		return files{"test_a.py": lines(n, "def f%[1]d(x):\n    return f%[2]d(x) + f%[2]d(x)\n\n") + fmt.Sprintf("def f%d(x):\n    return x\n\ndef test_a():\n    assert f0(1) == 1\n", n)}
	}},
	"py functions that all call each other": {4, "test_a.py", func(n int) files {
		calls := lines(n, "    f%[1]d(x)\n")
		return files{"test_a.py": strings.ReplaceAll(lines(n, "def f%[1]d(x):\nCALLS\n"), "CALLS\n", calls) + "def test_a():\n    f0(1)\n    assert g() == 1\n"}
	}},
	"py modules that import all from each other": {4, "test_a.py", func(n int) files {
		out := files{"test_a.py": "from m0 import *\n\ndef test_a():\n    assert missing() == 1\n"}
		for i := range n {
			out[fmt.Sprintf("m%d.py", i)] = lines(n, "from m%[1]d import *\n") + fmt.Sprintf("x%d = 1\n", i)
		}
		return out
	}},
	"py constants made of the one before": {8, "test_a.py", func(n int) files {
		return files{"test_a.py": "K0 = [1]\n" + lines(n, "K%[2]d = [K%[1]d, K%[1]d]\n") + fmt.Sprintf("\ndef test_a():\n    assert f() == K%d\n", n)}
	}},
	"py fixtures that need two others": {8, "test_a.py", func(n int) files {
		return files{"test_a.py": "import pytest\n\n" + lines(n, "@pytest.fixture\ndef a%[1]d(a%[2]d, b%[2]d):\n    return 1\n\n@pytest.fixture\ndef b%[1]d(a%[2]d, b%[2]d):\n    return 1\n\n") + "def test_a(a0):\n    assert a0 == 1\n"}
	}},
	"py parameters that multiply": {5, "test_a.py", func(n int) files {
		return files{"test_a.py": "import pytest\n\n" + lines(n, "@pytest.mark.parametrize('p%[1]d', [1, %[2]d])\n") + "def test_a(" + lines(n, "p%[1]d, ") + "):\n    assert f(p0) == 1\n"}
	}},
	"py classes with two bases each": {8, "test_a.py", func(n int) files {
		return files{"test_a.py": "class A0:\n    x = 1\n\nclass B0:\n    x = 1\n\n" + lines(n, "class A%[2]d(A%[1]d, B%[1]d):\n    pass\n\nclass B%[2]d(A%[1]d, B%[1]d):\n    pass\n\n") + fmt.Sprintf("def test_a():\n    assert A%d().missing == 1\n", n)}
	}},
	"py values made of the one before": {8, "test_a.py", func(n int) files {
		return files{"test_a.py": "def test_a():\n    v0 = f()\n" + lines(n, "    v%[2]d = v%[1]d + v%[1]d\n") + fmt.Sprintf("    assert v%d == 1\n", n)}
	}},
	"py loops inside each other": {5, "test_a.py", func(n int) files {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "%sfor i%d in xs:\n", strings.Repeat("    ", i+1), i)
		}
		return files{"test_a.py": "def test_a(xs):\n" + b.String() + strings.Repeat("    ", n+1) + "assert f(i0) == 1\n"}
	}},
	"go conditions in a row": {40, "a_test.go", func(n int) files {
		return files{"go.mod": goMod, "a_test.go": "package shop\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\ty, x := 0, f()\n" + lines(n, "\tif x == %[1]d {\n\t\ty = %[2]d\n\t}\n") + "\tif y != 0 {\n\t\tt.Fatal(y)\n\t}\n}\n"}
	}},
	"go functions that call the next one twice": {8, "a_test.go", func(n int) files {
		return files{"go.mod": goMod, "a_test.go": "package shop\n\nimport \"testing\"\n\n" + lines(n, "func f%[1]d(x int) int { return f%[2]d(x) + f%[2]d(x) }\n") + fmt.Sprintf("func f%d(x int) int { return x }\n\nfunc TestA(t *testing.T) {\n\tif f0(1) != 1 {\n\t\tt.Fatal()\n\t}\n}\n", n)}
	}},
	"go structs that embed two others": {8, "a_test.go", func(n int) files {
		return files{"go.mod": goMod, "a_test.go": "package shop\n\nimport \"testing\"\n\n" + lines(n, "type A%[1]d struct {\n\tA%[2]d\n\tB%[2]d\n}\n\ntype B%[1]d struct {\n\tA%[2]d\n\tB%[2]d\n}\n\n") + "func TestA(t *testing.T) {\n\tvar a A0\n\tif a.Missing != 1 {\n\t\tt.Fatal()\n\t}\n}\n"}
	}},
	"go calls that can fail": {40, "a_test.go", func(n int) files {
		return files{"go.mod": goMod, "a_test.go": "package shop\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n" + lines(n, "\tif err := f%[1]d(); err != nil {\n\t\tt.Fatal(err)\n\t}\n") + "}\n"}
	}},
}

// workOn returns the bytes that lowering a test allocates, which say how much
// was done and hardly vary from run to run.
func workOn(t *testing.T, fs files, name string) uint64 {
	t.Helper()
	x := revision(t, fs, nil, nil)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	tests, readErr := x.Open().Tests(name, graph.FileLimit)
	if readErr != nil {
		t.Fatal(readErr)
	}
	runtime.ReadMemStats(&after)
	if len(tests) == 0 {
		t.Fatal("no test was found")
	}
	return after.TotalAlloc - before.TotalAlloc
}

// TestWorkGrowsWithTheSource measures each shape in a process of its own, which
// can be stopped when the work runs away.
func TestWorkGrowsWithTheSource(t *testing.T) {
	const variable = "THINMINT_WORK_SHAPE"
	if name := os.Getenv(variable); name != "" {
		s := shapes[name]
		workOn(t, s.source(s.n), s.test) // what is made once
		small, large := workOn(t, s.source(s.n), s.test), workOn(t, s.source(2*s.n), s.test)
		if large > 5*small {
			t.Errorf("%d levels take %d KB, and %d levels %.1f times as much", s.n, small>>10, 2*s.n, float64(large)/float64(small))
		}
		return
	}
	for name := range shapes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, stop := context.WithTimeout(context.Background(), time.Minute)
			defer stop()
			run := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkGrowsWithTheSource$")
			run.Env = append(os.Environ(), variable+"="+name)
			out, err := run.CombinedOutput()
			switch {
			case ctx.Err() != nil:
				t.Error("the work did not end within a minute")
			case err != nil:
				t.Errorf("%v\n%.2000s", err, out)
			}
		})
	}
}
