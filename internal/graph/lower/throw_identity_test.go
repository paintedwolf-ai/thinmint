package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

func TestSharedThrowEvidence(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, setup := range []string{"", "import { test, expect } from 'vitest';", "import { test, expect } from '@jest/globals';"} {
			g := branchTest(t, ext, "entry.test."+ext, setup+"test('sample', () => { try { expect(1).toBe(2) } catch(e) { expect(3).toBe(3) } })")
			if g.Incomplete() || len(g.Checks) != 2 {
				t.Errorf("%s %s checks %d gaps %+v", ext, setup, len(g.Checks), g.Unknowns)
				continue
			}
			for _, c := range g.Checks {
				if !c.Fatal || c.Kind != "identity" || len(c.Operands) != 2 {
					t.Errorf("%s %s check %+v", ext, setup, c)
				}
			}
			caught := false
			for _, p := range g.Paths {
				for _, e := range p.Exits {
					if e.Check == g.Checks[0] && e.Caught {
						caught = true
					}
				}
			}
			if !caught {
				t.Errorf("%s %s no caught failure", ext, setup)
			}
		}
		g := branchTest(t, ext, "entry.test."+ext, "test('sample', () => { expect(1).toMatchSnapshot() })")
		if !g.Incomplete() {
			t.Errorf("%s: disagreement about whether the check throws must stay open", ext)
		}
	}
}

func TestThrowTypeRemainsUnknown(t *testing.T) {
	k := kinds{rules: &language.Rules{}}
	step := checks.Step{Row: &frameworks.CheckRow{Effect: "check", Failure: "throw"}, Unknown: []string{"throws"}}
	in := checks.Expression{Steps: []checks.Step{step}}
	out := new(state).judged(in).Steps[0]
	f := raised(out.Row.Throws)
	if open(out) || k.accepts(nil, f) != yes || k.acceptsNamed([]string{"custom.Error"}, nil, f) != perhaps || !open(in.Steps[0]) {
		t.Fatalf("step %+v, failure %+v", out, f)
	}
}
