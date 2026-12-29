package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

const overwrittenGate = `schema: thinmint.rules/v1
rules:
  - id: LOST
    title: Lost result
    severity: high
    claim: cannot_fail
    gate: true
    scope: test
    about: checks
    select:
      from: test.operations
      as: item
      where:
        all:
          - fact: [production, item]
          - call: [effect.killed, test, item]
    witness: effect_trace
    risk: The operation result was overwritten.
    advice: Check the original result.
`

func TestAcknowledgedOperationInputs(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	for _, lang := range []struct{ file, lib, body, header, stmt, end string }{
		{"test_setup.py", "lib.py", "def bump(n): return n+1\n", "from lib import bump\n\ndef test_setup():\n", "    %[1]c = bump(%[2]c)\n    %[1]c = 2\n    assert %[1]c == 2\n", ""},
		{"setup_test.go", "lib.go", "package p\nfunc bump(n int) int {return n+1}\n", "package p\nimport \"testing\"\nfunc TestSetup(t *testing.T) {\n", "    %[1]c := bump(%[2]c)\n    %[1]c = 2\n    if %[1]c != 2 {t.Fatal()}\n", "}\n"},
	} {
		t.Run(lang.file, func(t *testing.T) {
			t.Parallel()
			render := func(blocks ...string) string { return lang.header + strings.Join(blocks, "") + lang.end }
			first := fmt.Sprintf(lang.stmt, 'x', '1')
			second := fmt.Sprintf(lang.stmt, 'y', '9')
			added := fmt.Sprintf(lang.stmt, 'z', '7')
			same := fmt.Sprintf(lang.stmt, 'y', '1')
			dir := initGitFixture(t, map[string]string{lang.file: render(first, second), lang.lib: lang.body, "policy.yaml": overwrittenGate})
			scan := func(args ...string) engine.Report {
				t.Helper()
				code, out, stderr := runBinary(t, bin, dir, append([]string{"scan", "--format", "json", "--rules-file", "policy.yaml"}, args...)...)
				if code != 0 {
					t.Fatalf("scan failed (%d): %s", code, stderr)
				}
				return decodeGateReport(t, out)
			}
			ids := func() map[int]string {
				out := map[int]string{}
				for _, g := range scan().Groups {
					for _, f := range g.Findings {
						out[f.Span.Line] = f.ID
					}
				}
				return out
			}
			acknowledge := func(id string) {
				writeGateFiles(t, dir, map[string]string{"ack.yaml": "schema: thinmint.ack/v1\nacknowledged:\n  - id: " + id + "\n    reason: deliberate\n"})
			}
			base := ids()
			if len(base) != 2 || base[4] == "" || base[7] == "" || base[4] == base[7] {
				t.Fatalf("expected distinct operations, got %v", base)
			}
			acknowledge(base[4])
			for _, tc := range []struct {
				source           string
				ack, other, exit int
			}{
				{render(second), 0, 4, 0},
				{render(added, first, second), 7, 10, 1},
				{render(second, first), 7, 4, 0},
				{render(added, second), 0, 7, 1},
			} {
				writeGateFiles(t, dir, map[string]string{lang.file: tc.source})
				got := ids()
				if got[tc.other] != base[7] {
					t.Errorf("%s: surviving operation changed identity: %v, base %v", tc.source, got, base)
				}
				rep := scan("--acknowledged", "ack.yaml")
				if tc.ack == 0 && len(rep.Acknowledged) != 0 || tc.ack > 0 && (len(rep.Acknowledged) != 1 || rep.Acknowledged[0].Span.Line != tc.ack) {
					t.Errorf("%s: acknowledgement moved: %v", tc.source, rep.Acknowledged)
				}
				code, out, err := runBinary(t, bin, dir, "scan", "--rules-file", "policy.yaml", "--gate", "--acknowledged", "ack.yaml", "--changed", "HEAD")
				if code != tc.exit {
					t.Errorf("%s: gate exit %d, want %d: %s %s", tc.source, code, tc.exit, out, err)
				}
			}
			// Both calls now take the same input but write distinct locals.
			writeGateFiles(t, dir, map[string]string{lang.file: render(first, same)})
			repeated := ids()
			if len(repeated) != 2 || repeated[4] == repeated[7] || repeated[4] == base[4] {
				t.Fatalf("ambiguous identities: %v", repeated)
			}
			acknowledge(repeated[4])
			for _, tc := range []struct {
				source string
				want   int
			}{{"\n" + render(first, same), 1}, {render(same, first), 0}, {render(same), 0}} {
				writeGateFiles(t, dir, map[string]string{lang.file: tc.source})
				if got := scan("--acknowledged", "ack.yaml").Acknowledged; len(got) != tc.want {
					t.Errorf("acknowledgements %v, want %d for %s", got, tc.want, tc.source)
				}
			}
			// A small repeated expression expands past the operand comparison budget.
			expanded := func(n rune, copies int) string {
				seed, _, _ := strings.Cut(fmt.Sprintf(lang.stmt, 'x', n), "\n")
				return render(seed+"\n", strings.Repeat("    x = x + x\n", copies), fmt.Sprintf(lang.stmt, 'y', 'x'))
			}
			for _, tc := range []struct{ old, now int }{{13, 13}, {1, 13}, {13, 1}} {
				writeGateFiles(t, dir, map[string]string{lang.file: expanded('1', tc.old)})
				old := ids()[5+tc.old]
				if old == "" {
					t.Fatal("missing overwritten call on expanded input")
				}
				runGit(t, dir, "add", lang.file)
				runGit(t, dir, "commit", "-qm", "expanded")
				acknowledge(old)
				writeGateFiles(t, dir, map[string]string{lang.file: expanded('7', tc.now)})
				code, out, stderr := runBinary(t, bin, dir, "scan", "--format", "json", "--rules-file", "policy.yaml", "--acknowledged", "ack.yaml", "--changed", "HEAD", "--gate")
				if code != 2 || !strings.Contains(stderr, "base comparison incomplete") {
					t.Fatalf("expansion %d → %d: exit %d, want 2 with reason: %s", tc.old, tc.now, code, stderr)
				}
				rep := decodeGateReport(t, out)
				ambiguous := false
				for _, g := range rep.Groups {
					for _, f := range g.Findings {
						if f.Span.Line == 5+tc.now && f.ID != old {
							ambiguous = f.BaseUnknown
						}
					}
				}
				if !ambiguous || len(rep.Resolved) > 0 || len(rep.Acknowledged) > 0 {
					t.Errorf("expansion %d → %d: ambiguous=%v, resolved=%v, acknowledged=%v", tc.old, tc.now, ambiguous, rep.Resolved, rep.Acknowledged)
				}
			}

		})
	}
}

func TestCalleeMoves(t *testing.T) {
	const source = "package shop\nfunc bump(n int) int { return n+1 }\n"
	const start = "package shop\nimport \"testing\"\nfunc TestSetup(t *testing.T){\n"
	const call = "x := bump(1)\nx = 2\nif x!=2 {t.Fatal()}\n"
	const body = start + call + "}\n"
	const twice = start + call + "y := bump(1)\ny = 2\nif y!=2 {t.Fatal()}\n}\n"
	files := func(dir, library, test, text string) map[string]string {
		return map[string]string{dir + library: source, dir + test: text}
	}
	for _, tc := range []struct {
		name, dir, library, test, before, after string
		gates, resolved                         int
	}{
		{"callee", "", "math.go", "setup_test.go", body, body, 0, 0},
		{"caller", "", "lib.go", "shop_test.go", body, body, 0, 0},
		{"directory", "shop/", "lib.go", "setup_test.go", body, body, 0, 0},
		{"delimiter", "", "lib#2.go", "setup_test.go", body, body, 0, 0},
		{"extra call", "", "math.go", "setup_test.go", body, twice, 1, 0},
		{"removed call", "", "math.go", "setup_test.go", twice, body, 0, 1},
		{"different input", "", "math.go", "setup_test.go", body, strings.Replace(body, "bump(1)", "bump(7)", 1), 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := identityRepoWithPolicy(t, files("", "lib.go", "setup_test.go", tc.before), overwrittenGate)
			old := findingIDs(repo.scan(engine.Options{}), "LOST")
			repo.replace(files(tc.dir, tc.library, tc.test, tc.after))
			ids := findingIDs(repo.scan(engine.Options{}), "LOST")
			r := repo.scan(engine.Options{Base: "HEAD"})
			if len(old) == 0 || len(ids) == 0 || !slices.Equal(ids, findingIDs(r, "LOST")) || slices.Contains(ids, old[0]) {
				t.Fatalf("public IDs old=%v full=%v changed=%v", old, ids, findingIDs(r, "LOST"))
			}
			if len(r.GateFindings(true)) != tc.gates || len(r.Resolved) != tc.resolved || r.Run.Unresolved != 0 {
				t.Fatalf("gated %v resolved %v unresolved %d", r.GateFindings(true), r.Resolved, r.Run.Unresolved)
			}
			for _, f := range r.Resolved {
				if !slices.Contains(old, f.ID) {
					t.Fatalf("resolved ID %v absent from %v", f.ID, old)
				}
			}
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if f.BaseUnknown {
						t.Fatalf("undecided operation %v", f.ID)
					}
				}
			}
			if direct := repo.scan(engine.Options{Base: "HEAD", Direct: true}); (direct.Run.Tests > 0) != (tc.before != tc.after) {
				t.Fatalf("direct selected %d tests", direct.Run.Tests)
			}
			ack := repo.scan(engine.Options{Base: "HEAD", Acknowledgements: map[string]string{old[0]: "intentional"}})
			if len(ack.Acknowledged) != 0 || len(ack.GateFindings(true)) != tc.gates {
				t.Fatalf("acknowledgement transferred: %+v", ack.Acknowledged)
			}
		})
	}
}

func TestCalleeTransferDirection(t *testing.T) {
	const caller = "from lib import bump\ndef test_setup():\n    x=bump(1)\n    x=2\n    assert x==2\n"
	const first = "def bump(n):return n+1\n"
	const second = "def bump(n):return n+2\n"
	files := func(lib, other, source string) map[string]string {
		out := map[string]string{"test_setup.py": strings.Replace(caller, "from lib", "from "+source, 1)}
		if lib != "" {
			out["lib.py"] = lib
		}
		if other != "" {
			out["other.py"] = other
		}
		return out
	}
	for _, tc := range []struct {
		name, peer, lib, other, source string
		new                            bool
	}{
		{"follow move", "", "", first, "other", false},
		{"follow exchange", second, second, first, "other", false},
		{"follow copy", "", first, first, "other", true},
		{"switch import", second, first, second, "other", true},
		{"same claim across exchange", second, second, first, "lib", false},
		{"same claim at occupied destination", second, second, "", "lib", false},
		{"edit in place", "", second, "", "lib", false},
		{"change arity", "", "def bump(n,k=1):return n+k\n", "", "lib", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := identityRepoWithPolicy(t, files(first, tc.peer, "lib"), overwrittenGate)
			old := findingIDs(repo.scan(engine.Options{}), "LOST")
			if len(old) != 1 {
				t.Fatalf("expected one base operation, got %v", old)
			}
			repo.replace(files(tc.lib, tc.other, tc.source))
			r := repo.scan(engine.Options{Base: "HEAD"})
			if len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 || r.Groups[0].Findings[0].BaseUnknown || (len(r.GateFindings(true)) == 1) != tc.new || (len(r.Resolved) == 1) != tc.new {
				t.Fatalf("gates=%v resolved=%v groups=%v", r.GateFindings(true), r.Resolved, r.Groups)
			}
			id := r.Groups[0].Findings[0].ID
			ack := repo.scan(engine.Options{Base: "HEAD", Acknowledgements: map[string]string{old[0]: "covered"}})
			if (len(ack.Acknowledged) > 0) != (old[0] == id) || (len(r.Resolved) > 0 && r.Resolved[0].ID == id) {
				t.Fatalf("identity %v -> %v acknowledged=%v resolved=%v", old, id, ack.Acknowledged, r.Resolved)
			}
		})
	}
}

func TestCalleeExchangeMultiplicity(t *testing.T) {
	files := func(calls string, swap bool) map[string]string {
		a, b := "def bump(n):return n+1\n", "def bump(n):return n+2\n"
		if swap {
			a, b = b, a
		}
		test := "from test_first import first\nfrom test_second import second\ndef test_calls():\n"
		for _, name := range calls {
			if name == 'a' {
				test += "    first()\n"
			} else {
				test += "    second()\n"
			}
		}
		const body = "():\n    x=bump(1)\n    x=2\n    assert x==2\n"
		return map[string]string{
			"a.py": a, "b.py": b,
			"test_first.py":  "from a import bump\ndef first" + body,
			"test_second.py": "from b import bump\ndef second" + body,
			"test_calls.py":  test,
		}
	}
	for _, tc := range []struct {
		before, after   string
		gates, resolved int
	}{
		{"a", "bba", 2, 0},
		{"bba", "a", 0, 2},
		{"aa", "ba", 0, 0},
		{"ba", "aa", 0, 0},
	} {
		t.Run(tc.before+" to "+tc.after, func(t *testing.T) {
			repo := identityRepoWithPolicy(t, files(tc.before, false), overwrittenGate)
			old := findingIDs(repo.scan(engine.Options{}), "LOST")
			if len(old) != len(tc.before) {
				t.Fatalf("base claims %v", old)
			}
			repo.replace(files(tc.after, true))
			for _, direct := range []bool{false, true} {
				r := repo.scan(engine.Options{Base: "HEAD", Direct: direct})
				current := findingIDs(r, "LOST")
				gates := r.GateFindings(true)
				if len(current) != len(tc.after) || len(gates) != tc.gates || len(r.Resolved) != tc.resolved || r.Run.Unresolved != 0 {
					t.Fatalf("direct=%t claims=%v gates=%v resolved=%v unresolved=%d", direct, current, gates, r.Resolved, r.Run.Unresolved)
				}
				for _, f := range gates {
					if slices.Contains(old, f.ID) || f.Span.Path != "test_second.py" {
						t.Errorf("existing claim gated %v", f)
					}
				}
				for _, f := range r.Resolved {
					if slices.Contains(current, f.ID) || !slices.Contains(old, f.ID) || f.Span.Path != "test_second.py" {
						t.Errorf("wrong residual %v", f)
					}
				}
			}
		})
	}
}

func TestUncertainMovedOperation(t *testing.T) {
	const rule = `schema: thinmint.rules/v1
rules:
- id: NUMBER
  title: Overwritten numeric input
  severity: high
  claim: cannot_fail
  gate: true
  scope: test
  about: checks
  select:
    from: test.operations
    as: item
    where:
      all:
      - fact: [production, item]
      - call: [effect.killed, test, item]
      - exists: {from: item.arguments, as: value, where: {fact: [number, value]}}
  witness: effect_trace
  risk: An answer for a number is overwritten without checking it.
  advice: Check the answer before overwriting it.
`
	files := func(module, input string) map[string]string {
		return map[string]string{
			module + ".py":  "def bump(n):return n\n",
			"test_setup.py": "from " + module + " import bump\ndef test_setup():\n    x=bump(" + input + ")\n    x=2\n    assert x==2\n",
		}
	}
	for _, input := range []string{"external()", "'text'"} {
		t.Run(input, func(t *testing.T) {
			repo := identityRepoWithPolicy(t, files("lib", input), rule)
			repo.replace(files("other", "7"))
			r := repo.scan(engine.Options{Base: "HEAD"})
			unknown := input == "external()"
			if len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 || r.Groups[0].Findings[0].BaseUnknown != unknown || (len(r.GateFindings(true)) > 0) == unknown {
				t.Fatalf("input=%v gates=%v groups=%v", input, r.GateFindings(true), r.Groups)
			}
		})
	}
}

func TestCalleeUnkeyedInputs(t *testing.T) {
	const decl = "package shop\nfunc bump(n int) int { return n+1 }\n"
	files := func(library, seed string) map[string]string {
		test := "package shop\nimport \"testing\"\nfunc TestSetup(t *testing.T){\nx:=bump(" + seed + ")\n" + strings.Repeat("x=x+x\n", 13) + "y:=bump(x)\ny=2\nif y!=2{t.Fatal()}\n}\n"
		return map[string]string{library: decl, "setup_test.go": test}
	}
	repo := identityRepoWithPolicy(t, files("lib.go", "1"), overwrittenGate)
	for _, seed := range []string{"1", "7"} {
		repo.replace(files("math.go", seed))
		full := findingIDs(repo.scan(engine.Options{}), "LOST")
		changed := repo.scan(engine.Options{Base: "HEAD"})
		if len(full) != 1 || !slices.Equal(full, findingIDs(changed, "LOST")) || len(changed.Resolved) != 0 || len(changed.GateFindings(true)) != 0 || changed.Groups[0].Findings[0].BaseUnknown != (seed != "1") {
			t.Fatalf("seed %s: full %v changed %v resolved %v", seed, full, changed.Groups, changed.Resolved)
		}
	}
}

func TestAcknowledgedLoopInputs(t *testing.T) {
	t.Parallel()
	const lib = `import sys
def fetch(): return sys.argv[1:]
def search(): return sys.argv[2:]
def items(): return ["a", "b"]
def labels(): return ["b", "a"]
COLORS = {"a":"red","b":"blue"}
def pick(k): return COLORS[k]
`
	render := func(changed bool) string {
		src := "from lib import fetch,search,items,labels,pick\n\n"
		get, keys := "fetch", "items"
		if changed {
			get, keys = "search", "labels"
		}
		return src + "def test_items():\n    rows = " + get + "()\n    for row in rows:\n        assert row\n\ndef test_pick():\n    for key in " + keys + "():\n        value = pick(key)\n        assert value in ['red', 'blue']\n"
	}
	dir := initGitFixture(t, map[string]string{"lib.py": lib, "test_flow.py": render(false)})
	scan := binaryScanner(t, buildThinmintBinary(t))
	var skip strings.Builder
	skip.WriteString("schema: thinmint.ack/v1\nacknowledged:\n")
	args := []string{"--rule", "T309", "--rule", "T621"}
	ids := map[string]string{}
	for _, g := range scan(dir, args...).Groups {
		for _, f := range g.Findings {
			ids[f.Rule.ID] = f.ID
			fmt.Fprintf(&skip, "  - id: %s\n    reason: deliberate\n", f.ID)
		}
	}
	if ids["T309"] == "" || ids["T621"] == "" {
		t.Fatalf("missing loop or zero-iteration path: %v", ids)
	}
	writeGateFiles(t, dir, map[string]string{"ack.yaml": skip.String()})
	args = append(args, "--acknowledged", "ack.yaml")
	if got := scan(dir, args...).Acknowledged; len(got) != 2 {
		t.Fatalf("expected two acknowledged subjects, got %v", got)
	}
	writeGateFiles(t, dir, map[string]string{"test_flow.py": render(true)})
	rep := scan(dir, args...)
	if len(rep.Acknowledged) != 0 {
		t.Errorf("acknowledged changed loop source: %v", rep.Acknowledged)
	}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			delete(ids, f.Rule.ID)
		}
	}
	if len(ids) != 0 {
		t.Errorf("changed subjects not visible: %v", ids)
	}
}

func TestAcknowledgedMultiplicity(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	for _, lang := range []struct{ path, header, stmt, edit, end string }{
		{"test_dup.py", "def test_dup():\n", "    assert True\n", "    n = 1\n", ""},
		{"dup_test.go", "package p\nimport \"testing\"\nfunc TestDup(t *testing.T){\n", "    if !true { t.Fatal() }\n", "    _ = 1\n", "}\n"},
	} {
		t.Run(lang.path, func(t *testing.T) {
			t.Parallel()
			repo, rules := gateRepository(t, map[string]string{lang.path: lang.header + strings.Repeat(lang.stmt, 2) + lang.end})
			for _, tc := range []struct{ count, exit, resolved int }{{2, 0, 0}, {3, 1, 0}, {1, 0, 1}} {
				writeGateFiles(t, repo, map[string]string{lang.path: lang.header + lang.edit + strings.Repeat(lang.stmt, tc.count) + lang.end})
				code, out, stderr := runBinary(t, bin, repo, "scan", "--rules-file", rules, "--format", "json", "--gate", "--changed", "HEAD")
				rep := decodeGateReport(t, out)
				if got := len(gateFindingPaths(rep)); got != tc.count || code != tc.exit || len(rep.Resolved) != tc.resolved {
					t.Errorf("2 -> %d: %d findings, exit %d, %d resolved: %s", tc.count, got, code, len(rep.Resolved), stderr)
				}
			}
		})
	}
}

func TestAcknowledgedCallbackInput(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	for _, lang := range []struct{ file, lib, body, header, stmt, end, formatted string }{
		{"test_cb.py", "lib.py", "def keep(cb): return 1\n", "from lib import keep\n\ndef test_callback():\n", "    %[1]s = keep(lambda r: (%[2]s))\n    %[1]s = 2\n    assert %[1]s == 2\n", "", "\n        r # unchanged\n    "},
		{"cb_test.go", "lib.go", "package p\nfunc keep(cb func(int)int) int {return 1}\n", "package p\nimport \"testing\"\nfunc TestCallback(t *testing.T) {\n", "    %[1]s := keep(func(r int)int{return %[2]s})\n    %[1]s = 2\n    if %[1]s != 2 {t.Fatal()}\n", "}\n", "  r /* unchanged */ "},
	} {
		t.Run(lang.file, func(t *testing.T) {
			t.Parallel()
			first := fmt.Sprintf(lang.stmt, "x", "r")
			added := fmt.Sprintf(lang.stmt, "y", "r + 1")
			src := func(calls string) string { return lang.header + calls + lang.end }
			dir := initGitFixture(t, map[string]string{"policy.yaml": overwrittenGate, lang.lib: lang.body, lang.file: src(first)})
			base := gateFindingPaths(binaryScanner(t, bin)(dir, "--rules-file", "policy.yaml"))
			if len(base) != 1 {
				t.Fatalf("expected one overwritten callback, got %v", base)
			}
			for id := range base {
				writeGateFiles(t, dir, map[string]string{"ack.yaml": "schema: thinmint.ack/v1\nacknowledged:\n  - id: " + id + "\n    reason: deliberate\n"})
			}
			for _, tc := range []struct {
				calls               string
				exit, ack, resolved int
			}{
				{fmt.Sprintf(lang.stmt, "x", lang.formatted), 0, 1, 0},
				{first + added, 1, 1, 0},
				{added + first, 1, 1, 0},
				{fmt.Sprintf(lang.stmt, "x", "r + 1"), 1, 0, 1},
			} {
				writeGateFiles(t, dir, map[string]string{lang.file: src(tc.calls)})
				code, out, err := runBinary(t, bin, dir, "scan", "--format", "json", "--rules-file", "policy.yaml", "--gate", "--changed", "HEAD", "--acknowledged", "ack.yaml")
				rep := decodeGateReport(t, out)
				if code != tc.exit || len(rep.Acknowledged) != tc.ack || len(gateFindingPaths(rep)) != tc.exit || len(rep.Resolved) != tc.resolved {
					t.Errorf("callbacks %q: exit=%d, acknowledged=%v, visible=%v, resolved=%v: %s", tc.calls, code, rep.Acknowledged, gateFindingPaths(rep), rep.Resolved, err)
				}
			}
		})
	}
}

func TestAcknowledgedKeywordArguments(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	files := func(args string) map[string]string {
		return map[string]string{
			"policy.yaml": overwrittenGate,
			"lib.py":      "def fare(*items, net=0, gross=0, **options): return net + gross\n",
			"test_lib.py": "from lib import fare\n\ndef test_price():\n    items = [1, 2]\n    opts = {\"discount\": 1}\n    value = fare(" + args + ")\n    value = 3\n    assert value == 3\n",
		}
	}
	for _, tc := range []struct{ base, layout, edit string }{
		{"net=10", "net = 10", "gross=10"},
		{"net=10", "net = 10", "net=11"},
		{"*items, net=10", "*items,net=10", "*items, gross=10"},
		{"net=10, **opts", "net=10,**opts", "gross=10, **opts"},
		{"*items, opts", "*items,opts", "items, *opts"},
		{"*opts", "*opts ", "**opts"},
	} {
		t.Run(tc.edit, func(t *testing.T) {
			t.Parallel()
			dir := initGitFixture(t, files(tc.base))
			code, out, stderr := runBinary(t, bin, dir, "scan", "--rules-file", "policy.yaml", "--format", "json")
			r := decodeGateReport(t, out)
			if code != 0 || len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 {
				t.Fatalf("expected one overwritten result, exit=%d, groups=%v: %s", code, r.Groups, stderr)
			}
			id := r.Groups[0].Findings[0].ID
			writeGateFiles(t, dir, map[string]string{"ack.yaml": "schema: thinmint.ack/v1\nacknowledged:\n  - id: " + id + "\n    reason: reviewed\n"})
			for _, run := range []struct {
				args string
				exit int
			}{{tc.layout, 0}, {tc.edit, 1}} {
				writeGateFiles(t, dir, files(run.args))
				for _, extra := range [][]string{nil, {"--changed", "HEAD"}} {
					flags := []string{"scan", "--rules-file", "policy.yaml", "--gate", "--acknowledged", "ack.yaml"}
					code, out, stderr := runBinary(t, bin, dir, append(flags, extra...)...)
					if code != run.exit {
						t.Errorf("%s %v: gate exit %d, want %d: %s %s", run.args, extra, code, run.exit, out, stderr)
					}
				}
			}
		})
	}
}
