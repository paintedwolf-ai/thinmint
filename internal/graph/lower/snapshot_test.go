package lower

import "testing"

func TestExpectedFailureSnapshot(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, runner := range []string{"vitest", "@jest/globals"} {
			for _, matcher := range []string{
				"toThrow()",
				"toThrowErrorMatchingSnapshot()",
				"toThrowErrorMatchingSnapshot('label')",
				"toThrowErrorMatchingInlineSnapshot('message')",
			} {
				src := "import { test, expect } from '" + runner + "';" +
					"test('case', () => { const fail = () => { throw new Error('failure') };" +
					"try { expect(fail)." + matcher + " } catch (err) {} })"
				g := branchTest(t, ext, "entry.test."+ext, src)
				if g.Incomplete() || len(g.Checks) != 1 || g.Checks[0].Kind != "throws" {
					t.Errorf("%s %s checks %v gaps %v", ext, src, g.Checks, g.Unknowns)
					continue
				}
				check := g.Checks[0]
				caught := false
				for _, path := range g.Paths {
					for _, exit := range path.Exits {
						if exit.Check == check && exit.Caught {
							caught = true
						}
					}
				}
				broad := matcher == "toThrow()"
				if g.IsBroadFailure(check) != broad || caught != (!broad && runner == "vitest") {
					t.Errorf("%s %s broad %v caught %v", ext, src, g.IsBroadFailure(check), caught)
				}
			}
		}
	}
}

func TestUnsupportedSnapshotNegation(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, runner := range []string{"vitest", "@jest/globals"} {
			for _, tc := range []struct {
				check string
				idle  int
			}{
				{"expect(1).not.toMatchSnapshot()", 0},
				{"expect(() => { expect(1).toBe(1) }).not.toThrowErrorMatchingSnapshot()", 1},
				{"expect(() => { throw new Error('failure') }).not.toThrowErrorMatchingInlineSnapshot('message')", 0},
			} {
				src := "import { test, expect } from '" + runner + "'; test('case', () => { " + tc.check + " })"
				g := branchTest(t, ext, "entry.test."+ext, src)
				if !g.Incomplete() || len(g.Checks) != tc.idle || len(g.Paths) == 0 {
					t.Errorf("%s %s checks %v gaps %v", ext, src, g.Checks, g.Unknowns)
				}
				for _, c := range g.Checks {
					if !g.IsIdle(c) {
						t.Errorf("%s %s reached the rejected callback", ext, src)
					}
				}
				for _, path := range g.Paths {
					if !path.Unknown || g.IsPathSuccessful(path) {
						t.Errorf("%s %s definite outcome for unsupported negation", ext, src)
					}
				}
			}
		}
	}
}
