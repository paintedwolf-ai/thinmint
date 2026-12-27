package lower

import "testing"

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
					success = success || !p.Unknown && !p.SettlementOpen && !thrown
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
