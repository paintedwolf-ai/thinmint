package lower

import "testing"

func TestBlockResultAndEffects(t *testing.T) {
	for _, tc := range []struct {
		body  string
		yield bool
	}{
		{"{ x = 4; 7 }", true},
		{"{ x = 4; 7; /* ignored */ }", false},
		{"{ x = 4; { 7; } }", false},
		{"{ x = 4; { 7 }; }", false},
		{"{ x = 4; let _n = 7; }", false},
		{"{ x = 4; return 7; }", true},
	} {
		t.Run(tc.body, func(t *testing.T) {
			g := branchTest(t, "rs", "tests/demo.rs", `#[test] fn demo(){
 let mut x = 0;
 let mut f = || `+tc.body+`;
 let got = f();
 assert_eq!(x, 4);
 assert_eq!(got, got);
}`)
			if len(g.Checks) != 2 || len(g.Checks[0].Operands) != 2 || len(g.Checks[1].Operands) != 2 {
				t.Fatalf("checks %v, reasons %v", g.Checks, g.Reasons)
			}
			if v := g.Checks[0].Operands[0]; v.Unknown || v.Raw != "4" {
				t.Errorf("lost write: %v", v)
			}
			if v := g.Checks[1].Operands[0]; (v.Raw == "7" && !v.Unknown) != tc.yield {
				t.Errorf("result %v, want 7 returned %t", v, tc.yield)
			}
		})
	}
}

func TestCallSummaryRespectsResult(t *testing.T) {
	for _, tc := range []struct {
		helper string
		yield  bool
	}{
		{"fn number() -> i32 { 8 /* result */ }", true},
		{"fn number() { 8; /* discarded */ }", false},
		{"fn number() -> i32 { return 8; }", true},
	} {
		t.Run(tc.helper, func(t *testing.T) {
			g := branchTest(t, "rs", "src/lib.rs", tc.helper+"\n#[test] fn demo(){ number(); }")
			if len(g.Operations) != 1 || len(g.Unknowns) != 0 {
				t.Fatalf("operations %v, reasons %v", g.Operations, g.Reasons)
			}
			if v := g.Operations[0].Returned; (v != nil && v.Raw == "8") != tc.yield {
				t.Errorf("returned %v, want 8 returned %t", v, tc.yield)
			}
		})
	}
}
