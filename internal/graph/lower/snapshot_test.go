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

func TestNegatedFailureSnapshot(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, runner := range []string{"vitest", "@jest/globals"} {
			src := "import { test, expect } from '" + runner + "';" +
				"test('case', () => { expect(() => { throw new Error('failure') }).not.toThrowErrorMatchingSnapshot() })"
			g := branchTest(t, ext, "entry.test."+ext, src)
			open := false
			for _, path := range g.Paths {
				open = open || path.Unknown
				if g.IsPathSuccessful(path) {
					t.Errorf("%s %s unknown snapshot treated as a pass", ext, runner)
				}
			}
			if !open {
				t.Errorf("%s %s no uncertain outcome", ext, runner)
			}
		}
	}
}
