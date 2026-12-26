package conformance_test

import (
	"strings"
	"testing"
)

func TestMutationThroughRepeatedArguments(t *testing.T) {
	const setup = `import "testing"
type Pair struct{ A int }
func value() int { return 1 }
func TestState(t *testing.T) {
	s := Pair{A: value()}
`
	for _, tc := range []struct{ name, body, read, writer string }{
		{"copies", "send(s, s)", "s.A", ""},
		{"copy before address", "send(s, &s, s)", "s.A", "send"},
		{"address before copy", "send(&s, s, s)", "s.A", "send"},
		{"nested address", "send(s, []any{&s}, s)", "s.A", "send"},
		{"repeated pointer", "p := &s; send(p, p)", "s.A", "send"},
		{"saved", "a := s.A; p := &s; send(p, p)", "a", ""},
		{"read callback", "send(s, func(){ _ = s }, s)", "s.A", ""},
		{"write callback", "send(s, func(){ s.A = 3 }, s)", "s.A", "send"},
		{"later writer", "p := &s; send(p, p); s.A = value(); next(p)", "s.A", "next"},
		{"later unrelated", "p := &s; send(p, p); s.A = value(); next(&Pair{})", "s.A", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := lowered(t, golang(setup + tc.body + "; if " + tc.read + " != 1 { t.Fatal() }\n}\n"))
			if len(x.Checks) != 1 || len(x.Checks[0].Operands) != 2 || len(x.Cost.Limits) != 0 {
				t.Fatalf("checks %v, limits %v", x.Checks, x.Cost.Limits)
			}
			v := x.Checks[0].Operands[0]
			writer := ""
			if v.PossibleWriter != nil {
				writer = v.PossibleWriter.Name
			}
			if writer != tc.writer || v.Unknown != (tc.writer != "") {
				t.Fatalf("unknown %t, possible writer %q, want writer %q", v.Unknown, writer, tc.writer)
			}
			if tc.writer == "" && (v.Origin == nil || v.Origin.Name != "value") {
				t.Fatal("lost original producer")
			}
		})
	}
}

// Triple both the number of captured fields and callbacks. Rewalking every
// field for every callback adds quadratic cost outside the work budget.
func TestSharedCaptureCost(t *testing.T) {
	measure := func(n int) float64 {
		files := python("class Box:\n    pass\ndef test_box():\n    box = Box()\n" +
			repeat(n, "    box.a# = #\n") +
			"    install(" + strings.Repeat("lambda: box,", n) + ")\n" +
			strings.Repeat("    dispatch()\n", 8) + "    assert box.a0 == 0\n")
		return testing.AllocsPerRun(3, func() {
			x := lowered(t, files)
			if len(x.Checks) != 1 || len(x.Cost.Limits) != 0 || !x.Checks[0].Operands[0].Unknown {
				t.Fatalf("checks %v, limits %v", x.Checks, x.Cost.Limits)
			}
		})
	}
	small, large := measure(64), measure(192)
	t.Logf("allocations %.0f → %.0f", small, large)
	if large > 4*small {
		t.Errorf("tripling shared captures took %.1fx the allocations", large/small)
	}
}
