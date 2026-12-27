package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestFailurePolarity(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			body, matcher string
			passes        bool
		}{
			{"return 1", "not.toThrow()", true},
			{"return 1", "toThrow()", false},
			{"throw 1", "not.toThrow()", false},
			{"throw 1", "toThrow()", true},
			{"return 1", "not.toThrow(TypeError)", true},
			{"throw new TypeError()", "not.toThrow(TypeError)", false},
			{"throw new RangeError()", "not.toThrow(TypeError)", true},
			{"expect(1).toStrictEqual(2)", "not.toThrow()", false},
		} {
			g := branchTest(t, ext, "check.test."+ext, "test('result', () => { expect(() => { "+tc.body+" })."+tc.matcher+" })")
			if len(g.Paths) == 0 || len(g.Checks) == 0 {
				t.Fatal("missing check or outcome")
			}
			for _, p := range g.Paths {
				if p.Unknown || g.IsPathSuccessful(p) != tc.passes {
					t.Errorf("%s %s %s: wanted success %v, got %+v", ext, tc.body, tc.matcher, tc.passes, p)
				}
			}
		}
	}
}

func TestNegatedFailureScope(t *testing.T) {
	for _, matcher := range []string{"toThrow()", "toThrow(TypeError)"} {
		g := branchTest(t, "js", "check.test.js", `
function read(n) { if (n < 0) throw new TypeError(); return n }
function store(n) { if (n > 9) throw new RangeError(); return n }
test('save', () => { expect(() => store(read(process.env.N))).not.`+matcher+` })`)
		if len(g.Checks) != 1 || g.Checks[0].IsRootFailure() {
			t.Fatalf("%s: expected a single check rejecting a failure", matcher)
		}
		for _, op := range g.Operations {
			if ok, known := graph.OperationCompatibleFailure(op, g.Checks[0]); known && ok {
				t.Errorf("%s: %s credited as a compatible failure", matcher, op.Name)
			}
		}
	}
}

func TestUncertainFailureMatch(t *testing.T) {
	for _, expr := range []string{
		"expect(() => { throw opaque() }).not.toThrow(TypeError)",
		"expect(() => { throw new Error(opaque()) }).not.toThrow('reason')",
	} {
		g := branchTest(t, "js", "check.test.js", "test('failure', () => { "+expr+" })")
		var open bool
		for _, p := range g.Paths {
			open = open || p.Unknown
			if g.IsPathSuccessful(p) {
				t.Errorf("%s: unknown match treated as a pass", expr)
			}
		}
		if !open {
			t.Errorf("%s: no uncertain path", expr)
		}
	}
}
