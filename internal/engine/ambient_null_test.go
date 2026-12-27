package engine

import "testing"

func TestDistinctNullComparisons(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		_, g := traceTest(t, "sample.test."+ext, `test("availability",()=>{const x=read(); expect(x).not.toBe(null); expect(x).not.toBe(undefined)})`)
		if len(g.Checks) != 2 || g.Checks[0].Kind != "present" || g.Checks[1].Kind != "present" || revisionCheckKey(g.Checks[0]) == revisionCheckKey(g.Checks[1]) {
			t.Errorf("%s: expected two distinct presence checks, got %+v", ext, g.Checks)
		}
	}
}
