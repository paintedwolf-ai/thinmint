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

func TestCallbackCheckCoverage(t *testing.T) {
	const component = "const Comp=(props:{value:number})=>(<button onClick={()=>expect(props.value).toBe(2)}/>);"
	const send = "mount(<Comp value={out}/>);"
	for _, tc := range []struct {
		name, body string
		reach      int // -1 means no callback gap
		match      bool
	}{
		{"no callback", "", -1, true},
		{"construction only", component + "const el=<Comp value={out}/>;", -1, true},
		{"direct result", "expect(out).toBe(2);", -1, false},
		{"argument", component + send, 0, false},
		{"iteration", component + "for (const n of [1,2]) {" + send + "}", 0, false},
		{"capture", "const Comp=()=>(<button onClick={()=>expect(out).toBe(2)}/>);mount(<Comp/>);", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"prod.tsx": `import {hostRender} from 'external';
export function bump(n:number):number{return n+1}
export function mount(el:unknown){hostRender(el)}`,
				"app.test.tsx": `import {test,expect} from 'vitest';
import {bump,mount} from './prod';
test('binding',()=>{
    const a=1; const out=bump(a); expect(a).toBe(1);
    ` + tc.body + `
});`,
			}
			g := lowerForExits(t, "app.test.tsx", files)
			reach := -1
			for _, u := range g.Unknowns {
				if u.CallbackAt != nil {
					reach = len(u.Reach)
				}
			}
			if reach != tc.reach || g.ChecksClosed() != (tc.reach < 0) {
				t.Fatalf("callback reach=%d, closed=%v", reach, g.ChecksClosed())
			}
			if tc.name == "iteration" && (len(g.Loops) != 1 || g.Loops[0].Closed) {
				t.Fatal("expected one loop with an open check set")
			}
			r := lossScan(t, nil, files)
			requireSingleTest(t, tc.name, r, true)
			if got := hasRule(r, "T614"); got != tc.match {
				t.Fatalf("T614=%v, want %v", got, tc.match)
			}
		})
	}
}

func TestHandedCheckOperands(t *testing.T) {
	const source = `schema: thinmint.rules/v1
rules:
  - id: ONE_SUBJECT
    title: Every check uses the same subject
    severity: low
    claim: cannot_fail
    scope: test
    select:
      from: test.checks
      as: item
      where:
        all:
          - complete: test
          - every:
              from: test.checks
              as: other
              where: {fact: [same, item.subject, other.subject]}
    witness: source_span
    risk: A distinct subject may not be tested.
    advice: Review the checks.
`
	plan, err := query.Compile([]query.Source{{Name: "check.yaml", Data: []byte(source)}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		body, send string
		coverage   graph.CheckCoverage
		want       query.Truth
	}{
		{"assert x == 1", "1", graph.KnownChecks, query.True},
		{"assert x == 1", "verify", graph.KnownSites, query.Unknown},
		{"assert True", "verify", graph.KnownChecks, query.True},
		{"assert x == 1\n    if x != 1: assert False", "verify", graph.OpenChecks, query.False},
		{"if x == 1: assert x == 1", "verify", graph.OpenChecks, query.Unknown},
	} {
		t.Run(tc.body+"/"+tc.send, func(t *testing.T) {
			files := map[string]string{
				"lib.py": "import vendor\ndef keep(cb): vendor.track(cb)\n",
				"test_lib.py": "from lib import keep\ndef verify(x):\n    " + tc.body +
					"\ndef test_job():\n    verify(1)\n    keep(" + tc.send + ")\n",
			}
			if got := lowerForExits(t, "test_lib.py", files).CheckCoverage(); got != tc.coverage {
				t.Fatalf("coverage=%v want %v", got, tc.coverage)
			}
			stageFixture(t, nil, files)
			why, err := engine.ExplainRule(plan, engine.Options{Severity: "low", Workers: 1}, "ONE_SUBJECT", "test_lib.py::test_job")
			if err != nil || len(why.Bindings) == 0 {
				t.Fatalf("missing check: %v, %+v", err, why)
			}
			b := why.Bindings[0]
			if b.Truth != tc.want {
				t.Errorf("want %v, got %+v", tc.want, b)
			}
			if tc.want == query.Unknown && (len(b.Blocking) == 0 || b.Blocking[0].Span.Line != 2) {
				t.Errorf("missing callback uncertainty: %+v", b)
			}
		})
	}
}

func TestSkipWithCallback(t *testing.T) {
	files := func(run, check string) map[string]string {
		return map[string]string{
			"prod.tsx": "import {hostRender} from 'external'; export function mount(el:unknown){hostRender(el)}",
			"app.test.tsx": `import {test,expect} from 'vitest';
import {mount} from './prod';
` + run + `('binding',()=>{
    const a=1;
    ` + check + `
    const Comp=(props:{value:number})=>(<button onClick={()=>expect(props.value).toBe(2)}/>);
    mount(<Comp value={a}/>);
});`,
		}
	}
	const check = "expect(a).toBe(1);"
	for _, tc := range []struct {
		run, old, now string
		skip          bool
	}{
		{"test.skip", check, check, true},
		{"test.skip", "", "", false},
		{"test", check, "", false},
	} {
		t.Run(tc.run+"/"+tc.old, func(t *testing.T) {
			r := scanRevisions(t, files("test", tc.old), files(tc.run, tc.now), "T501", "T502", "T503", "T504", "T651", "T652", "T654")
			if hasRule(r, "T503") != tc.skip || len(r.Groups) > 1 || len(r.Groups) == 1 && (!tc.skip || len(r.Groups[0].Findings) != 1) {
				t.Fatalf("skip=%t, findings=%+v", tc.skip, r.Groups)
			}
		})
	}
}

func TestCallbackCheckRemoval(t *testing.T) {
	for _, tc := range []struct {
		check, send string
		removed     bool
	}{
		{"True", "1", true},
		{"True", "verify", true},
		{"x == 1", "verify", false},
		{"x == 1", "1", true},
	} {
		t.Run(tc.check+"/"+tc.send, func(t *testing.T) {
			files := func(second string) map[string]string {
				return map[string]string{
					"lib.py": "import vendor\ndef keep(cb): vendor.track(cb)\ndef bump(x): return x+1\n",
					"test_lib.py": "from lib import bump, keep\ndef verify(x): assert " + tc.check +
						"\ndef test_case():\n    assert bump(1) == 2\n" + second +
						"    verify(1)\n    keep(" + tc.send + ")\n",
				}
			}
			r := scanRevisions(t, files("    assert bump(2) == 3\n"), files(""), "T504")
			if hasRule(r, "T504") != tc.removed {
				t.Fatalf("removed=%t, findings=%+v", tc.removed, r.Groups)
			}
		})
	}
}

func TestIndirectCallback(t *testing.T) {
	for _, tc := range []struct {
		body            string
		possible, where bool
	}{
		{"keep(obj.verify)", true, true},
		{"keep(obj)", true, true},
		{"keep([obj])", true, true},
		{"keep(1)", false, false},
		{"pass", false, false},
		{"def check(x): assert x != 0\n    box = [check]", false, false},
		{"def check(x): assert x != 0\n    vendor.track(check)", true, false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			g := lowerForExits(t, "test_items.py", map[string]string{
				"prod.py": "import vendor\ndef keep(cb): vendor.track(cb)\n",
				"test_items.py": "from prod import keep\nimport vendor\nclass Rules:\n    def verify(self,item): assert item!=0\n" +
					"def test_job():\n    obj=Rules()\n    " + tc.body + "\n",
			})
			if g.ChecksClosed() == tc.possible || len(g.Paths) != 1 {
				t.Fatalf("closed=%t paths=%d", g.ChecksClosed(), len(g.Paths))
			}
			p := g.Paths[0]
			if empty, known := g.ChecksNothingOn(p); known == tc.possible || empty != known {
				t.Errorf("unchecked=%t known=%t", empty, known)
			}
			found := false
			for _, u := range g.Unknowns {
				if u.Callback == graph.NoCallback {
					continue
				}
				found = true
				op, hidden := u.HiddenCheck()
				if !hidden || len(u.Reach) != 0 || (op != nil) != tc.where || op != nil && (op.Line != 7 || !slices.Contains(p.Operations, op)) {
					t.Errorf("unexpected callback gap: %+v", u)
				}
			}
			if found != tc.possible {
				t.Errorf("callback present=%t, want %t", found, tc.possible)
			}
		})
	}
}

func TestStoredCallbackRead(t *testing.T) {
	for _, tc := range []struct {
		call string
		open bool
	}{
		{"register()", true},
		{"dispatch()", true},
		{"discard()", false},
		{"if testing.Verbose() { kept = idle }; register()", true},
		{"visit(kept)", true},
		{"other()", false},
		{"kept = idle; register()", false},
		{"", false},
	} {
		t.Run(tc.call, func(t *testing.T) {
			files := map[string]string{
				"go.mod": "module shop\n\ngo 1.24\n",
				"shop.go": `package shop
var kept func(int)
var unrelated = idle
func idle(int) {}
func bump(n int) int { return n+1 }
func register() { visit(kept) }
func dispatch() { register() }
func discard() { _ = kept; other() }
func other() { visit(unrelated) }
func visit(f func(int)) { f(bump(1)) }
`,
				"shop_test.go": `package shop
import "testing"
func TestRun(t *testing.T) {
    kept = func(n int) { if n != 2 { t.Error(n) } }
    if testing.Short() { return }
    ` + tc.call + `
}
`,
			}
			g := lowerForExits(t, "shop_test.go", files)
			if g.ChecksClosed() == tc.open {
				t.Errorf("closed=%t", g.ChecksClosed())
			}
			var bypass, open bool
			for _, p := range g.Paths {
				empty, known := g.ChecksNothingOn(p)
				bypass = bypass || empty && known
				open = open || !known
			}
			if !bypass || open != tc.open {
				t.Fatalf("unchecked early return=%t, uncertain check=%t", bypass, open)
			}
		})
	}
}

func TestCallbackReadThroughContainer(t *testing.T) {
	for _, local := range []string{"", "unused = lambda: 0\n    ", "def verify(x): assert x != 0\n    "} {
		for _, tc := range []struct {
			call string
			open bool
		}{
			{"prod.visit()", true},
			{"prod.take([verify])", true},
			{"prod.other()", false},
		} {
			files := map[string]string{
				"prod.py": "kept=None\ndef visit(): kept[0](0)\ndef take(cb): cb[0](0)\ndef other(): pass\n",
				"test_prod.py": "import prod\ndef verify(x): assert x != 0\ndef test_job():\n    " + local +
					"prod.kept=[verify]\n    " + tc.call + "\n",
			}
			g := lowerForExits(t, "test_prod.py", files)
			if g.ChecksClosed() == tc.open || len(g.Paths) != 1 {
				t.Fatalf("%q %s closed=%t paths=%d", local, tc.call, g.ChecksClosed(), len(g.Paths))
			}
			p := g.Paths[0]
			empty, known := g.ChecksNothingOn(p)
			found := slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool {
				op, hidden := u.HiddenCheck()
				return hidden && op != nil && slices.Contains(p.Operations, op)
			})
			if found != tc.open || known == tc.open || empty != known {
				t.Errorf("%q %s callback=%t unchecked=%t known=%t", local, tc.call, found, empty, known)
			}
		}
	}
}

func TestIndependentCheckAfterEmptyLoop(t *testing.T) {
	for _, tc := range []struct {
		body      string
		unchecked bool
	}{
		{"dispatch()", false},
		{"kept = idle; dispatch()", true},
		{"separate()", true},
		// A callback can be reached through one member. The summary does
		// not identify the member, even when a sibling holds a no-op.
		{"box.cb = kept; field()", false},
		{"box.cb = kept; sibling()", false},
		{"box.cb = kept; box.cb = idle; sibling()", true},
	} {
		t.Run(tc.body, func(t *testing.T) {
			files := map[string]string{
				"go.mod": "module shop\n\ngo 1.24\n",
				"shop.go": `package shop
import "os"
var kept func(int)
type holder struct { cb, other func(int) }
var box holder
func idle(int) {}
func fetch() []string { return os.Args[1:] }
func bump(n int) int { return n+1 }
func visit(f func(int)) { f(bump(1)) }
func register() { visit(kept) }
func dispatch() { register() }
func field() { visit(box.cb) }
func sibling() { visit(box.other) }
func separate() { visit(idle) }
`,
				"shop_test.go": `package shop
import "testing"
func TestRun(t *testing.T) {
    for _, x := range fetch() { if x != "a" { t.Fatal() } }
    kept = func(n int) { if n != 2 { t.Error(n) } }
    box.other = idle
    ` + tc.body + `
}
`,
			}
			r := lossScan(t, nil, files)
			requireSingleTest(t, tc.body, r, true)
			if got := hasRule(r, "T621"); got != tc.unchecked {
				t.Errorf("T621=%t, want %t", got, tc.unchecked)
			}
		})
	}
}
