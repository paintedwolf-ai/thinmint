package lower

import "testing"

func TestMacroExpansionControlsEvaluation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, before, body string
		checks             int
		reached, known     bool
	}{
		{"unknown expansion", "", "foreign::wrap!(assert_eq!(1, 2))", 1, false, false},
		{"opaque return", "", "other!(return)", 1, false, false},
		{"inside helper", "fn run() { other!(assert!(false)); }", "run()", 1, false, false},
		{"registered in helper", "fn run() { assert!(false); }", "run()", 2, false, true},
		{"ordinary arguments", "fn discard(_: ()) {}", "discard(assert!(false))", 2, false, true},
		{"local check", "macro_rules! verify { () => { assert!(false) }; }", "verify!()", 2, false, true},
		{"local pass", "macro_rules! verify { () => { assert!(true) }; }", "verify!()", 2, true, true},
		{"shadow", "macro_rules! assert_eq { ($x:expr,$y:expr) => { () }; }", "assert_eq!(1, 2)", 1, true, true},
		{"tokens may be discarded", "macro_rules! ignore { ($x:expr) => { () }; }", "ignore!(assert!(false))", 1, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := branchTest(t, "rs", "tests/case.rs", tc.before+"\n#[test]\nfn sample(){\n"+tc.body+";\nassert!(true);\n}")
			if len(g.Checks) != tc.checks {
				t.Fatalf("checks %d, reasons %v", len(g.Checks), g.Reasons)
			}
			last := g.Checks[len(g.Checks)-1]
			on, known := g.OnModeledPath(last)
			if last.Line != 5 || on != tc.reached || known != tc.known {
				t.Errorf("last check line %d reached %t known %t, reasons %v", last.Line, on, known, g.Reasons)
			}
			if !tc.known && (len(g.Exits) != 0 || len(g.Unknowns) == 0) {
				t.Errorf("unknown expansion has %d exits, %d unknowns", len(g.Exits), len(g.Unknowns))
			}
		})
	}
}

func TestExpansionMayWriteOrDiscardTokens(t *testing.T) {
	for _, body := range []string{"set!(value)", "wrap!({value = 1;})", "exchange!()"} {
		g := branchTest(t, "rs", "tests/case.rs", "#[test]\nfn sample(){\nlet mut value = 0;\n"+body+";\nassert_eq!(value, 1);\n}")
		if len(g.Checks) != 1 || len(g.Checks[0].Operands) == 0 || !g.Checks[0].Operands[0].Unknown {
			t.Errorf("%s: expected an uncertain input after expansion, checks %v", body, g.Checks)
		}
	}
}
