package main

import (
	"fmt"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestEmptyLoopWithCallback(t *testing.T) {
	for _, s := range []struct {
		file, test, prod, runner, check, noop, unused, early string
	}{
		{"test_items.py", `from prod import fetch, each
def test_items():
    for x in fetch():
        assert x == 3
    def on_item(item):
        %s
    %seach(on_item)
`, "prod.py", "import sys\ndef fetch(): return sys.argv[1:]\ndef each(cb): %s\n", "assert item > 1", "return item", "pass", "if fetch(): return\n    "},
		{"items_test.go", `package p
import "testing"
func TestItems(t *testing.T) {
    for _, row := range fetch() {
        if row != "a" { t.Fatal() }
    }
    check := func(i int) { %s }
    %seach(check)
}
`, "prod.go", "package p\nimport \"os\"\nfunc fetch() []string { return os.Args[1:] }\nfunc each(cb func(int)){%s}", "if i<2 { t.Error(i) }", "_ = i", "", "if testing.Short() { return }; "},
	} {
		for _, tc := range []struct {
			name, run, body string
			empty           bool
		}{
			{"checks supplied input", "cb(1)", s.check, false},
			{"does not check", "cb(1)", s.noop, true},
			{"does not invoke", s.unused, s.check, true},
		} {
			t.Run(s.file+"/"+tc.name, func(t *testing.T) {
				files := map[string]string{s.prod: fmt.Sprintf(s.runner, tc.run), s.file: fmt.Sprintf(s.test, tc.body, "")}
				r := lossScan(t, nil, files)
				requireSingleTest(t, tc.name, r, true)
				if got := hasRule(r, "T621"); got != tc.empty {
					t.Fatalf("T621=%v, want %v", got, tc.empty)
				}
			})
		}
		t.Run(s.file+"/separate return", func(t *testing.T) {
			g := lowerForExits(t, s.file, map[string]string{s.prod: fmt.Sprintf(s.runner, "cb(1)"), s.file: fmt.Sprintf(s.test, s.check, s.early)})
			var bypass, open bool
			for _, p := range g.Paths {
				if len(p.Checks) != 0 {
					continue
				}
				empty, known := g.ChecksNothingOn(p)
				if slices.ContainsFunc(p.Operations, func(op *graph.Operation) bool { return op.Name == "each" }) {
					open = open || !known
				} else {
					bypass = bypass || known && empty
				}
			}
			if !open || !bypass {
				t.Fatalf("open callback path=%v, unchecked return=%v", open, bypass)
			}
		})
	}
}

func TestDeclaredCallbackReceivesInput(t *testing.T) {
	for _, def := range []struct{ source, name string }{
		{"def check(item): assert item != 0\n", "check"},
		{"class Rules:\n    def verify(self,item): assert item != 0\n", "Rules().verify"},
	} {
		for _, tc := range []struct {
			body  string
			empty bool
		}{{"cb(0)", false}, {"pass", true}} {
			rep := lossScan(t, nil, map[string]string{
				"prod.py":       "import sys\ndef fetch(): return sys.argv[1:]\ndef each(cb): " + tc.body + "\n",
				"test_items.py": "from prod import fetch,each\n" + def.source + "def test_items():\n    for x in fetch(): assert x == 3\n    alias=" + def.name + "\n    each(alias)\n",
			})
			requireSingleTest(t, tc.body, rep, true)
			if got := hasRule(rep, "T621"); got != tc.empty {
				t.Errorf("%s with %s: T621=%v, want %v", def.name, tc.body, got, tc.empty)
			}
		}
	}
}

func TestCallbackAndResultGaps(t *testing.T) {
	for _, tc := range []struct {
		name, importLine, argument, assertion string
		open                                  bool
	}{
		{"argument", "from prod import each", "item > 0", "result is not None", true},
		{"capture", "from prod import each", "item > len(values)", "result is not None", true},
		{"external", "from unknown import each", "item > 0", "result is not None", true},
		{"specific", "from prod import each", "item > 0", "result == 2", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := lossScan(t, nil, map[string]string{
				"prod.py":        "def each(cb):\n    cb(1)\n    return 2\n",
				"test_sample.py": tc.importLine + "\nimport sys\ndef test_sample():\n    values=sys.argv\n    def check(item): assert " + tc.argument + "\n    result=each(check)\n    assert " + tc.assertion + "\n",
			})
			requireSingleTest(t, tc.name, rep, true)
			if hasRule(rep, "T703") {
				t.Fatal("unproven shape-only observation")
			}
			e, err := engine.ExplainRule(bundledPlanForTests(t), engine.Options{Severity: "low", Workers: 1}, "T703", "test_sample.py::test_sample")
			if err != nil {
				t.Fatal(err)
			}
			sites := map[int]int{}
			for _, u := range e.Unknowns {
				sites[u.Span.Line]++
			}
			if sites[5] != 1 || sites[6] != 1 {
				t.Errorf("callback and call gaps: %+v", e.Unknowns)
			}
			blocked := false
			for _, b := range e.Bindings {
				if b.Truth == query.Unknown && slices.ContainsFunc(b.Blocking, func(u engine.UnknownEntry) bool { return u.Span.Line == 6 }) {
					blocked = true
				}
			}
			if len(e.Bindings) == 0 || blocked != tc.open {
				t.Errorf("expected call blocking=%v, bindings=%+v", tc.open, e.Bindings)
			}
		})
	}
}
