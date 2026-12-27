package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestResultAtRunner(t *testing.T) {
	const helpers = `
async function fails() { throw 3 }
async function returns() { return 3 }
async function sometimes() { if(process.env.MISSING) throw 3; return 3 }
async function delayed() { await returns(); throw 3 }
`
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, body    string
			rejects, open bool
		}{
			{"direct", "return fails()", true, false},
			{"returned alias", "const deferred = fails(); return deferred", true, false},
			{"via helper", "const run = () => fails(); return run()", true, false},
			{"fulfillment", "return returns()", false, false},
			{"mixed", "return sometimes()", false, true},
			{"suspended", "return delayed()", false, true},
			{"discarded", "fails()", false, false},
			{"detached stub", "const stub = () => fails(); stub(); return 3", false, false},
			{"catch sees no rejection", "try {return fails()} catch(e) {return 1}", true, false},
			{"catch after await", "try {return await fails()} catch(e) {return 1}", false, false},
			{"replaced by result", "try {return fails()} finally {return 1}", false, false},
			{"replaced by rejection", "try {return 1} finally {return fails()}", true, false},
			{"shadow", "const Promise = { reject() { return 1 } }; return Promise.reject()", false, false},
			{"external settlement", "return Promise.reject(3)", false, true},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				g := asyncTest(t, ext, helpers, "if (process.env.ACTIVE) {"+tc.body+"} else {return 7}")
				var rejects, open, success bool
				for _, p := range g.Paths {
					thrown := false
					for _, ex := range p.Exits {
						if ex.Kind == byThrow && !ex.Caught {
							thrown = true
						}
					}
					rejects = rejects || thrown
					open = open || p.SettlementOpen
					success = success || g.IsPathSuccessful(p)
					if p.SettlementOpen && (g.IsPathSuccessful(p) || p.HasCaughtFailure()) {
						t.Error("unresolved result credited as success or caught failure")
					}
				}
				if !success {
					t.Error("lost the independent successful branch")
				}
				if rejects != tc.rejects || open != tc.open {
					t.Errorf("rejection %t and uncertain exit %t, want %t and %t (reasons %v)", rejects, open, tc.rejects, tc.open, g.Reasons)
				}
			})
		}
	}
}

func TestSharedCheckAcrossReturn(t *testing.T) {
	for _, tc := range []struct {
		name, result string
		want         verdict
	}{
		{"known rejection", "fails()", yes},
		{"unresolved", "uncertain()", perhaps},
		{"fulfilled", "1", perhaps},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := asyncTest(t, "js", "async function fails(){throw 3} async function uncertain(){if(process.env.STOP) throw 3; return 1}",
				"if(process.env.ACTIVE) return "+tc.result+"; check(1).toBe(1)")
			if len(g.Checks) != 1 {
				t.Fatalf("got %d checks", len(g.Checks))
			}
			c := g.Checks[0]
			family := sharing{checkIn: map[*graph.Check]*graph.Test{c: g}}
			if got := family.runs(c); got != tc.want {
				t.Errorf("check available to siblings: got %v, want %v", got, tc.want)
			}
		})
	}
}
