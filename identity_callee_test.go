package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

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
		{"switch by exchange", second, second, first, "lib", true},
		{"displaced", second, second, "", "lib", true},
		{"edit in place", "", second, "", "lib", false},
		{"change arity", "", "def bump(n,k=1):return n+k\n", "", "lib", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := identityRepoWithPolicy(t, files(first, tc.peer, "lib"), overwrittenGate)
			repo.replace(files(tc.lib, tc.other, tc.source))
			r := repo.scan(engine.Options{Base: "HEAD"})
			if len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 || r.Groups[0].Findings[0].BaseUnknown || (len(r.GateFindings(true)) == 1) != tc.new || (len(r.Resolved) == 1) != tc.new {
				t.Fatalf("gates=%v resolved=%v groups=%v", r.GateFindings(true), r.Resolved, r.Groups)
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
