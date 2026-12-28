package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Keep the expected distinctions in the source fixture. Each file is an
// independent set of sibling cases, but they all use the same implementation.
func TestEvidenceRequiresAnUnprotectedDistinction(t *testing.T) {
	const lib = `def scale(n):
    return n*2

def label(s):
    return s+'!'

def changed(n):
    return n+offset
`
	src := map[string]string{"lib.py": lib}
	cases := []struct {
		name, code  string
		want, avoid []string
	}{
		{"state", `def test_state():
    assert changed(1)==changed(1)
def test_other():
    assert changed(1)==changed(1)
`, nil, []string{"T605"}},
		{"echo", `def test_echo():
    result=label("red")
    assert "red" in result
    assert scale(3)==6
`, []string{"T307"}, nil},
		{"guarded", `def test_echo():
    result=label("red")
    alias=result
    assert "red" in alias
    assert result=="red!"
`, nil, []string{"T307"}},
		{"independent", `def test_calls():
    x=scale(3)
    assert x==scale(3)
    assert x==6
`, nil, []string{"T605"}},
	}
	for _, c := range cases {
		src["test_"+c.name+".py"] = "from lib import scale,label,changed\n" + c.code
	}
	scanRevisions(t, src, src)
	p := bundledPlanForTests(t)
	report, err := engine.Scan(p, engine.Options{Severity: "low", Diagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := "test_" + c.name + ".py"
			var hits []string
			analyzed := slices.ContainsFunc(report.Diagnostics, func(d engine.Diagnostic) bool { return d.Declaration.Path == path })
			for _, g := range report.Groups {
				if g.Declaration.Path != path {
					continue
				}
				for _, f := range g.Findings {
					hits = append(hits, f.Rule.ID)
				}
			}
			if !analyzed {
				t.Fatal("declarations not found")
			}
			for _, id := range c.want {
				if !slices.Contains(hits, id) {
					t.Errorf("missing %s among %v", id, hits)
				}
			}
			for _, id := range c.avoid {
				if slices.Contains(hits, id) {
					t.Errorf("unsupported claim %s among %v", id, hits)
				}
			}
		})
	}
}

func TestIterationEvidenceDistinguishesCapturedAndLoadedData(t *testing.T) {
	fixtures := map[string]string{
		"typed.test.ts": `import { it, expect } from "vitest"
function fetchEmpty(): number[] { return [] }
const fixed = ["apple", "pear"]
it("fixed", () => { for (const fruit of fixed) expect(fruit).toContain("a") })
it("empty_unguarded", () => { const rows = fetchEmpty(); for (const row of rows) expect(row).toBeTruthy() })
it("empty_guarded", () => { const rows = fetchEmpty(); expect(rows.length).toBeGreaterThan(0); for (const row of rows) expect(row).toBeTruthy() })
it("external", () => { const rows = JSON.parse(read()) as {id: string}[]; for (const item of rows) expect(item.id).toBe("a") })
it("guarded", () => { const rows = JSON.parse(read()) as {id: string}[]; expect(rows.length).toBeGreaterThan(0); for (const item of rows) expect(item.id).toBe("a") })`,
	}
	scanRevisions(t, fixtures, fixtures)
	p := bundledPlanForTests(t)
	report, err := engine.Scan(p, engine.Options{Rules: []string{"T621"}, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if report.Run.Tests != 5 {
		t.Fatalf("expected five TypeScript tests, got tests=%d groups=%+v", report.Run.Tests, report.Groups)
	}
	requireAnalyzedSurfaces(t, report.Run.Languages, "ts")

	flagged := map[string]bool{}
	for _, g := range report.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T621" {
				flagged[g.Test] = true
			}
		}
	}
	if !flagged["empty_unguarded"] {
		t.Errorf("expected T621 on empty_unguarded, got flagged=%v", flagged)
	}
	if flagged["external"] {
		t.Errorf("unexpected T621 on external dynamic read() case (flagged=%v)", flagged)
	}
	extExplain, err := engine.ExplainRule(p, engine.Options{Rules: []string{"T621"}, Severity: "low"}, "T621", "typed.test.ts::external")
	if err != nil {
		t.Fatalf("ExplainRule(T621, typed.test.ts::external): %v", err)
	}
	extHasOpen := slices.ContainsFunc(extExplain.Bindings, func(b engine.WhyNotBinding) bool {
		return b.Truth == query.Unknown || (b.Truth == query.True && !b.Emitted && b.WithheldReason != "")
	})
	if !extHasOpen {
		t.Errorf("expected per-case open T621 obligation for typed.test.ts::external, got bindings=%+v", extExplain.Bindings)
	}
	for _, clear := range []string{"fixed", "empty_guarded", "guarded"} {
		if flagged[clear] {
			t.Errorf("unexpected T621 on control %q (flagged=%v)", clear, flagged)
		}
	}
}

func TestRepeatedCallRequiresMatchingArguments(t *testing.T) {
	files := map[string]string{
		"lib.go": `package p
func price(net, gross int) int {return net*2+gross}`,
		"lib_test.go": `package p
import "testing"
func TestSame(t *testing.T){if price(10,0)!=price(10,0){t.Fatal()}}
func TestOther(t *testing.T){if price(10,0)!=price(0,10){t.Fatal()}}`,
		"lib.py": `def price(net=0, gross=0): return net*2+gross
def fare(net=0, gross=0): return net+gross`,
		"test_lib.py": `from lib import price, fare
def test_same(): assert price(net=10)==price(net=10)
def test_other(): assert price(net=10)==price(gross=10)
def test_equal_result(): assert fare(net=10)==fare(gross=10)
def test_swapped(): assert price(net=1,gross=2)==price(gross=1,net=2)
def test_positional(): assert price(10)==price(10)
def test_mixed(): assert price(10)==price(gross=10)
def test_different_value(): assert price(net=10)==price(net=11)
`,
	}
	r := scanRevisions(t, map[string]string{"README": "base"}, files, "T605")
	want := map[string]bool{"TestSame": true, "test_same": true, "test_positional": true}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if !want[g.Test] {
				t.Errorf("unexpected repeated call in %s: %s", g.Test, f.Evidence)
			}
			delete(want, g.Test)
		}
	}
	if r.Run.Tests != 9 || len(want) != 0 {
		t.Errorf("read %d tests, missing repeated calls %v", r.Run.Tests, want)
	}
}

func TestRevisionRequiresMatchingArguments(t *testing.T) {
	files := func(edited bool) map[string]string {
		tests := "from lib import fare, amount, choose, double, total\n"
		for _, tc := range []struct{ name, before, after string }{
			{"same", "fare(net=10)==10", "fare(net=10)==fare(net=10)"},
			{"changed", "fare(net=10)==10", "fare(net=10)==fare(gross=10)"},
			{"shared", "choose(net=v)==10", "choose(net=v)==choose(net=v)"},
			{"shared_changed", "choose(net=v)==10", "choose(net=v)==choose(gross=v)"},
			{"replaced", "fare(net=10)==10", "fare(gross=10)==fare(gross=10)"},
			{"weaker", "fare(net=10)==10", "fare(net=10)>0"},
			{"other", "fare(net=10)==10", "fare(gross=10)>0"},
			{"nested", "double(fare(net=10))==20", "double(fare(net=10))>0"},
			{"nested_other", "double(fare(net=10))==20", "double(fare(gross=10))>0"},
			{"positional", "double(total(1,2))==6", "double(total(1,2))>0"},
			{"spread", "double(total(*[1,2]))==6", "double(total(*[1,2]))>0"},
		} {
			check := tc.before
			if edited {
				check = tc.after
			}
			tests += "def test_" + tc.name + "():\n    v=amount(10)\n    assert " + check + "\n"
		}
		return map[string]string{
			"lib.py": `def fare(net=0,gross=0): return net+gross
def amount(n): return n
def choose(net=10,gross=10): return net
def double(n): return n*2
def total(*items): return items[0]+items[1]
`,
			"test_lib.py": tests,
		}
	}
	r := scanRevisions(t, files(false), files(true), "T651", "T501")
	want := map[string]string{"test_same": "T651", "test_shared": "T651", "test_weaker": "T501", "test_nested": "T501", "test_positional": "T501"}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if want[g.Test] != f.Rule.ID {
				t.Errorf("%s: unexpected %s %s", g.Test, f.Rule.ID, f.Evidence)
			}
			delete(want, g.Test)
		}
	}
	if r.Run.Tests != 11 || len(want) > 0 {
		t.Fatalf("read %d tests, missing claims %v", r.Run.Tests, want)
	}
}
