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
		{"registration and local bang", "macro_rules! test { () => { assert!(false) }; }", "test!()", 2, false, true},
		{"local check", "macro_rules! verify { () => { assert!(false) }; }", "verify!()", 2, false, true},
		{"local pass", "macro_rules! verify { () => { assert!(true) }; }", "verify!()", 2, true, true},
		{"return", "macro_rules! early { () => { return }; }", "early!()", 1, false, false},
		{"nested return", "macro_rules! early { () => { return }; } macro_rules! outer { () => { early!() }; }", "outer!()", 1, false, false},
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
	const use = "macro_rules! run { ($e:expr) => {{ $e; }} } "
	const skip = "macro_rules! ignore { ($e:expr) => {{}} } "
	for _, tc := range []struct {
		body string
		want string
	}{
		{"set!(value)", ""},
		{"wrap!({value = 1;})", ""},
		{"exchange!()", ""},
		{use + "run!(value = 1)", ""},
		{skip + "ignore!(value = 1)", ""},
		{use + "run!(1)", "0"},
		{skip + "ignore!(1)", "0"},
		{"value = 1", "1"},
	} {
		g := branchTest(t, "rs", "tests/case.rs", "#[test]\nfn sample(){\nlet mut value = 0;\n"+tc.body+";\nassert_eq!(value, 1);\n}")
		if len(g.Checks) != 1 || len(g.Checks[0].Operands) == 0 {
			t.Fatalf("%s: missing tested value, checks %v", tc.body, g.Checks)
		}
		input := g.Checks[0].Operands[0]
		if input.Unknown != (tc.want == "") || !input.Unknown && input.Raw != tc.want {
			t.Errorf("%s: input %q, unknown %t, want %q", tc.body, input.Raw, input.Unknown, tc.want)
		}
	}
}

func TestMacroOperandOrFormatLabel(t *testing.T) {
	for _, tc := range []struct {
		call   string
		writes bool
	}{
		{"assert_eq!(x = 1, ())", true},
		{"assert_eq!((), x = 1, \"message\")", true},
		{"assert_eq!((), (), \"{x}\", x = 1)", false},
	} {
		g := branchTest(t, "rs", "tests/case.rs", "#[test]\nfn sample(){\nlet mut x = 0;\n"+tc.call+";\nassert_eq!(x, 0);\nassert!(true);\n}")
		n := len(g.Checks)
		if n < 2 || len(g.Checks[n-2].Operands) == 0 {
			t.Fatalf("%s: missing later checks", tc.call)
		}
		input := g.Checks[n-2].Operands[0]
		on, known := g.OnModeledPath(g.Checks[n-1])
		if tc.writes {
			if !input.Unknown || known {
				t.Errorf("%s: missed possible assignment", tc.call)
			}
		} else if n != 3 || input.Unknown || input.Raw != "0" || !known || !on {
			t.Errorf("%s: a format label changed the test", tc.call)
		}
	}
}

func TestMacroCanLeaveCaller(t *testing.T) {
	for _, transfer := range []string{"break", "continue", "fallible()?"} {
		g := branchTest(t, "rs", "tests/case.rs", "macro_rules! step { () => { "+transfer+" }; }\n"+
			"fn fallible() -> Result<(), ()> { Err(()) }\n"+
			"#[test] fn sample() -> Result<(), ()> { loop { step!(); assert!(true); break; } Ok(()) }")
		if len(g.Checks) != 1 {
			t.Fatalf("%s: missing assertion", transfer)
		}
		if on, known := g.OnModeledPath(g.Checks[0]); on || known {
			t.Errorf("%s: assertion reached %t known %t", transfer, on, known)
		}
	}
}

func TestLocalExpansionCanWrite(t *testing.T) {
	g := branchTest(t, "rs", "tests/case.rs", `#[test]
fn sample() {
    let mut value = 0;
    macro_rules! change { () => { value = 1 }; }
    change!();
    assert_eq!(value, 0);
    assert!(true);
}`)
	if len(g.Checks) != 2 {
		t.Fatalf("checks %v", g.Checks)
	}
	if on, known := g.OnModeledPath(g.Checks[1]); on && known {
		t.Error("a captured variable was assumed unchanged")
	}
}

func TestRepeatedExpansionAndLaterWrites(t *testing.T) {
	g := branchTest(t, "rs", "tests/case.rs", `#[test]
fn sample() {
    let mut value = 0;
    first!();
    value = 1;
    let mut other = 0;
    second!();
    assert_eq!(value, 1);
    assert_eq!(other, 0);
    value = 2;
    assert_eq!(value, 2);
}`)
	if len(g.Checks) != 3 {
		t.Fatalf("checks %v", g.Checks)
	}
	for i, c := range g.Checks {
		if len(c.Operands) == 0 || c.Operands[0].Unknown != (i != 2) {
			t.Errorf("check on line %d lost the order of writes", c.Line)
		}
	}
}

func TestExpansionGlobalStorage(t *testing.T) {
	g := branchTest(t, "rs", "tests/case.rs", `const LIMIT: i32 = 8;
static mut COUNT: i32 = 0;
#[test]
fn sample() {
    unsafe {
        COUNT = 1;
        assert_eq!(LIMIT, 8);
        foreign!();
        assert_eq!(LIMIT, 8);
        assert_eq!(COUNT, 1);
        COUNT = 2;
        assert_eq!(COUNT, 2);
    }
}`)
	if len(g.Checks) != 4 {
		t.Fatalf("checks %d, reasons %v", len(g.Checks), g.Reasons)
	}
	for i, c := range g.Checks {
		if len(c.Operands) == 0 || c.Operands[0].Unknown != (i == 2) {
			t.Errorf("check on line %d lost the distinction between constants and mutable storage", c.Line)
		}
	}
}

func TestExpansionReachesAliasedStorage(t *testing.T) {
	g := branchTest(t, "rs", "tests/case.rs", `#[test]
fn sample() {
    let mut value = 1;
    let alias = &mut value;
    assert_eq!(*alias, 1);
    foreign!(alias);
    assert_eq!(value, 1);
}`)
	if len(g.Checks) != 2 {
		t.Fatalf("checks %d, reasons %v", len(g.Checks), g.Reasons)
	}
	for i, c := range g.Checks {
		if len(c.Operands) == 0 || c.Operands[0].Unknown != (i == 1) {
			t.Errorf("check on line %d lost the effect of an escape", c.Line)
		}
	}
}

func TestExpansionMayWriteSharedStorage(t *testing.T) {
	g := branchTest(t, "rs", "tests/case.rs", `static LIMIT: i32 = 8;
static mut COUNT: i32 = 0;
#[test]
fn sample() {
    unsafe {
        assert_eq!(COUNT, 0);
        assert_eq!(LIMIT, 8);
        foreign!(COUNT);
        assert_eq!(COUNT, 0);
        assert_eq!(LIMIT, 8);
    }
}`)
	if len(g.Checks) != 4 {
		t.Fatalf("checks %d, reasons %v", len(g.Checks), g.Reasons)
	}
	for i, c := range g.Checks {
		if len(c.Operands) == 0 || c.Operands[0].Unknown != (i == 2) {
			t.Errorf("check on line %d lost the distinction between mutable and immutable storage", c.Line)
		}
	}
}

func TestTextualAssertionScope(t *testing.T) {
	const helpers = "mod helpers { macro_rules! assert_eq { ($a:expr, $b:expr) => {} } }\n"
	const body = "mod tests { #[test] fn check() {\nassert_eq!(1, 1);\nstd::assert_eq!(2, 2);\n} }"
	for _, c := range []struct {
		name, prefix string
		shadow       bool
	}{
		{"private", "", false},
		{"extended", "#[macro_use] ", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := branchTest(t, "rs", "src/lib.rs", c.prefix+helpers+body)
			if len(g.Checks) == 0 || g.Checks[len(g.Checks)-1].Line != 4 {
				t.Fatal("missing qualified assertion")
			}
			if c.shadow {
				if len(g.Checks) != 1 || len(g.Unknowns) == 0 {
					t.Errorf("shadowed invocation: %d checks, %v", len(g.Checks), g.Reasons)
				}
			} else if len(g.Checks) != 2 || g.Checks[0].Line != 3 || len(g.Unknowns) != 0 {
				t.Errorf("unshadowed invocation: %d checks, %v", len(g.Checks), g.Reasons)
			}
		})
	}
}
