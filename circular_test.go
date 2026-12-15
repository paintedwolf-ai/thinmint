package main

import (
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"testing"
)

func circularPairs() []rulePair {
	const rust = `const IDS:[i32;2]=[2,3];
fn selected(n:i32)->bool{IDS.contains(&n)}
#[test] fn marks(){for key in `
	const end = ` {assert!(selected(key));}}`
	const py = "def test_items():\n    source=[2,3]\n    expected=[2,3]\n    for key in source:\n        assert key in "
	return []rulePair{
		{"T660", "items.rs", "", rust + "IDS" + end, rust + "[2,3]" + end},
		{"T661", "test_items.py", "", py + "source\n", py + "expected\n"},
	}
}

// Two registries have identical contents. Only declaration identity, the
// specific lookup argument and the polarity of the other checks matter.
func TestMembershipEvidenceAndIndependentControls(t *testing.T) {
	files := map[string]string{
		"registry.ts": `export const ids=["x","y"];
export const others=["x","y"];
export function member(key:string){return ids.includes(key)}`,
		"example.test.ts": `import {ids as keys,others,member} from "./registry"
test("own",()=>{for(const x of keys){expect(member(x)).toBe(true)}})
test("other",()=>{for(const x of others){expect(member(x)).toBe(true)}})
test("constant",()=>{for(const x of keys){expect(member("x")).toBe(true)}})
test("independent",()=>{for(const x of keys){expect(member(x)).toBe(true)} expect(member("z")).toBe(false)})
test("shadow",()=>{const keys=["x"];for(const x of keys){expect(member(x)).toBe(true)}})
test("direct",()=>{const keys=["x"];for(const x of keys){expect(keys).toContain(x)}})
test("index",()=>{const keys=["x"];for(const x in keys){expect(keys).toContain(x)}})`,
	}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, engine.Options{Severity: "low", Workers: 1, Rules: []string{"T660", "T661"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Inventory) != 7 || len(r.Groups) != 2 {
		t.Fatalf("unexpected membership populations: %d, %+v", len(r.Inventory), r.Groups)
	}
	want := map[string]string{"own": "T660", "direct": "T661"}
	for _, g := range r.Groups {
		if len(g.Findings) != 1 || want[g.Test] != g.Findings[0].Rule.ID {
			t.Fatalf("incorrectly inferred membership: %+v", g)
		}
		delete(want, g.Test)
		if g.Test == "own" {
			lines := map[int]bool{}
			for _, s := range g.Findings[0].Related {
				if s.Path == "registry.ts" {
					lines[s.Line] = true
				}
			}
			if !lines[1] || !lines[3] || lines[2] {
				t.Fatalf("wrong declaration or lookup: %v", lines)
			}
		}
	}
}
