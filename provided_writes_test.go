package main

import "testing"

func TestSuppliedReceiverWrites(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, setup string
			open        bool
		}{
			{"original", "", false},
			{"direct", "Test.prototype.ok = fail", true},
			{"alias", "const a = Test.prototype; const p = a; p.ok = fail", true},
			{"type alias", "const A = Test; A.prototype.ok = fail", true},
			{"sibling", "Test.prototype.equal = fail", false},
			{"other owner", "class Other {}; Other.prototype.ok = fail", false},
			{"supplied name", "Test.ok = fail", true},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				src := `import test, { Test } from "tape"
function fail() { throw Error() }
` + tc.setup + `
test("read", t => {
  t.ok(true)
  t.end()
})`
				d := lowerSingleTest(t, "read.test."+ext, src)
				ok, end := false, false
				for _, c := range d.Checks {
					ok = ok || c.Line == 5
					end = end || c.Line == 6
				}
				if !end || ok == tc.open || d.ChecksClosed() == tc.open {
					t.Errorf("ok=%t end=%t closed=%t, want only ok uncertain=%t", ok, end, d.ChecksClosed(), tc.open)
				}
			})
		}
	}
}
