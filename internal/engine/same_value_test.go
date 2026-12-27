package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestSameValueRevision(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			check      string
			pass, fail answer
		}{
			{"expect(x).toBe(2)", number(2), number(1)},
			{"const k=2; const y=x; expect(y).toBe(k)", number(2), number(1)},
			{"expect('ab').toBe(x)", answer{"text", "ab"}, answer{"text", "xb"}},
			{"expect(x).toBe(true)", answer{"bool", "true"}, answer{"bool", "false"}},
		} {
			_, test := traceTest(t, "sample.test."+ext, "test('sample',()=>{const x=read(); "+tc.check+"})")
			if len(test.Checks) != 1 {
				t.Fatalf("%s %s: %d checks", ext, tc.check, len(test.Checks))
			}
			c := test.Checks[0]
			value, p, ok := revisionConstraint(c)
			if !ok || value.Kind != "call" || p.eval(tc.pass) != query.True || p.eval(tc.fail) != query.False || c.Kind != "identity" || c.Variant != "same_value" {
				t.Errorf("%s %s: %s/%s yielded %+v, known %v", ext, tc.check, c.Kind, c.Variant, p, ok)
			}
		}
		for _, expected := range []string{"0", "-0", "2n", "9007199254740992", "NaN", "unknown()", "{}"} {
			_, test := traceTest(t, "sample.test."+ext, "test('sample',()=>{const x=read(); expect(x).toBe("+expected+")})")
			if len(test.Checks) != 1 {
				t.Fatalf("%s %s: %d checks", ext, expected, len(test.Checks))
			}
			if _, p, ok := revisionConstraint(test.Checks[0]); ok && p.eval(number(2)) != query.Unknown {
				t.Errorf("%s %s: unsupported comparison became %+v", ext, expected, p)
			}
		}
	}
}

func TestOrdinaryIdentityDoesNotProveScalarEquality(t *testing.T) {
	c := &graph.Check{Kind: "identity", Operands: []*graph.Value{{Kind: "call"}, number(2).value()}}
	c.Operands[1].NumberKind = graph.DefaultNumber
	if _, p, ok := revisionConstraint(c); ok && p.eval(number(2)) != query.Unknown {
		t.Fatal("identity without SameValue became equality")
	}
}

func TestSameValueCandidateCategories(t *testing.T) {
	a, test := traceTest(t, "sample.test.js", "function read(){return 2}; test('sample',()=>{const x=read(); expect(x).toBe(2)})")
	c := &change{before: test}
	candidate := number(2).value()
	for _, kind := range []graph.NumberKind{graph.IntegerNumber, graph.UnknownNumber, graph.DefaultNumber} {
		candidate.NumberKind = kind
		want := query.Unknown
		if kind == graph.DefaultNumber {
			want = query.True
		}
		if got := a.replayChange(c, candidate, true); got != want {
			t.Errorf("category %v: got %v, want %v", kind, got, want)
		}
	}
}
