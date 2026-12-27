package lower

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestLiteralListLeavesLaterPatternReachable(t *testing.T) {
	digits := strings.Repeat("0,1,", 1500)
	for _, prefix := range []string{"vec!", ""} {
		for _, want := range []string{"1", "2"} {
			src := "fn fixture(){ let _ = " + prefix + "[" + digits + "]; }\n" +
				"#[test] fn verify(){ assert!(matches!(1, " + want + ")); assert!(false); }"
			g := branchTest(t, "rs", "tests/case.rs", src)
			last := lastPatternCheck(t, g)
			on, known := g.OnModeledPath(last)
			if !known || on != (want == "1") || src[last.Start:last.End] != "assert!(false)" {
				t.Errorf("%s list, pattern %s: reached %t known %t at %+v", prefix, want, on, known, last.Span)
			}
		}
	}
}

func TestPatternContinuation(t *testing.T) {
	for _, tc := range []struct {
		name, first    string
		reached, known bool
	}{
		{"mismatch", "assert_matches::assert_matches!(1, 2)", false, true},
		{"match", "assert_matches::assert_matches!(1, 1)", true, true},
		{"boolean", "assert_matches::assert_matches!(true, false)", false, true},
		{"through_comparison", "assert!(matches!(1, 2))", false, true},
		{"through_negation", "assert!(!matches!(1, 2))", true, true},
		{"guard", "assert_matches::assert_matches!(1, n if check(n))", false, false},
		{"unknown_subject", "assert_matches::assert_matches!(next(), 2)", false, false},
		{"default_test_profile", "assert_matches::debug_assert_matches!(1, 2)", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := branchTest(t, "rs", "tests/case.rs", "#[test]\nfn verify(){\n"+tc.first+";\nassert!(false);\n}")
			on, known := g.OnModeledPath(lastPatternCheck(t, g))
			if on != tc.reached || known != tc.known {
				t.Fatalf("later assertion reached %t, known %t", on, known)
			}
		})
	}
}

func TestPatternIsNotAnInvocation(t *testing.T) {
	g := branchTest(t, "rs", "tests/case.rs", `struct Some(i32);
#[test]
fn verify() {
    assert_matches::assert_matches!(Some(1),
        Some(_));
    assert!(false);
}`)
	for _, op := range g.Operations {
		if op.Line == 5 {
			t.Fatalf("pattern executed as %s at %+v", op.Name, op.Span)
		}
	}
	if _, known := g.OnModeledPath(lastPatternCheck(t, g)); known {
		t.Error("assumed an unresolved pattern accepted the subject")
	}
}

func lastPatternCheck(t *testing.T, g *graph.Test) *graph.Check {
	t.Helper()
	if len(g.Checks) < 2 {
		t.Fatalf("checks %+v", g.Checks)
	}
	return g.Checks[len(g.Checks)-1]
}

func TestPatternFailureCanSatisfyExpectedPanic(t *testing.T) {
	for _, first := range []string{"assert_matches::assert_matches!(1, 2)", "assert!(matches!(1, 2))", "assert_eq!(1, 2)"} {
		g := branchTest(t, "rs", "tests/case.rs", "#[test]\n#[should_panic]\nfn verify(){\n"+first+";\nassert!(false);\n}")
		last := lastPatternCheck(t, g)
		on, known := g.OnModeledPath(last)
		if on || !known || len(g.Paths) != 1 || !g.Paths[0].HasCaughtFailure() {
			t.Errorf("%s: later check reached %t known %t, paths %v", first, on, known, g.Paths)
		}
	}
}
