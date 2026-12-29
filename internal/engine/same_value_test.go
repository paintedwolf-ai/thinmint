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

func TestSameValueRevisionWitness(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		trace := func(check string) *graph.Test {
			_, test := traceTest(t, "sample.test."+ext, "function read(n){return n+1}; test('sample',()=>{const x=read(1); const y=x; expect(y)."+check+"})")
			return test
		}
		for _, tc := range []struct{ before, after, witness string }{
			{"toBe(2)", "toBeTruthy()", "1"},
			{"toBe(2)", "toBeGreaterThan(0)", "1"},
			{"toBeGreaterThan(1)", "toBeGreaterThanOrEqual(1)", "1"},
			{"toBeLessThan(3)", "toBeLessThanOrEqual(3)", "3"},
		} {
			exact, weak := trace(tc.before), trace(tc.after)
			a := newArena()
			c, known := a.delta(exact, weak)
			if !known || c == nil || len(c.alternatives) != 1 {
				t.Fatalf("%s %s to %s: missing witness: %+v", ext, tc.before, tc.after, c)
			}
			x := c.alternatives[0]
			if x.Raw != tc.witness || a.replayChange(c, x, true) != query.False || a.replayChange(c, x, false) != query.True {
				t.Errorf("%s: invalid witness: %+v", ext, x)
			}
			if reverse, ok := a.delta(weak, exact); !ok || reverse == nil || len(reverse.alternatives) > 0 || reverse.uncertainValues {
				t.Errorf("%s: lost distinction on strengthening: %+v", ext, reverse)
			}
		}

		// Greater than 1 admits 1.5, at least 2 does not. Integer samples agree.
		c, known := newArena().delta(trace("toBeGreaterThan(1)"), trace("toBeGreaterThanOrEqual(2)"))
		if !known || c == nil || !c.uncertainValues || len(c.alternatives) != 0 {
			t.Errorf("%s: assumed integer domain: %+v", ext, c)
		}
	}
}

func TestOrderingBoundRevisionWitness(t *testing.T) {
	cases := []struct {
		name           string
		path           string
		before, after  string
		wantWitnessRaw string
	}{
		{
			name:           "go_testify_func",
			path:           "order_test.go",
			before:         "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc read(n int) int { return n + 1 }\nfunc TestOrder(t *testing.T) { assert.Greater(t, read(1), 1) }\n",
			after:          "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc read(n int) int { return n + 1 }\nfunc TestOrder(t *testing.T) { assert.GreaterOrEqual(t, read(1), 1) }\n",
			wantWitnessRaw: "1",
		},
		{
			name:           "go_testify_method",
			path:           "order_test.go",
			before:         "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc read(n int) int { return n + 1 }\nfunc TestOrder(t *testing.T) { a := assert.New(t); a.Greater(read(1), 1) }\n",
			after:          "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc read(n int) int { return n + 1 }\nfunc TestOrder(t *testing.T) { a := assert.New(t); a.GreaterOrEqual(read(1), 1) }\n",
			wantWitnessRaw: "1",
		},
		{
			name:           "py_unittest_with_msg",
			path:           "test_order.py",
			before:         "import unittest\ndef read(n):\n    return n + 1\nclass TestOrder(unittest.TestCase):\n    def test_order(self):\n        self.assertGreater(read(1), 1, 'gt')\n",
			after:          "import unittest\ndef read(n):\n    return n + 1\nclass TestOrder(unittest.TestCase):\n    def test_order(self):\n        self.assertGreaterOrEqual(read(1), 1, 'ge')\n",
			wantWitnessRaw: "1",
		},
		{
			name:           "js_chai_assert_with_msg",
			path:           "order.test.js",
			before:         "import { assert } from 'chai'; function read(n) { return n + 1; } test('order', () => { assert.isAbove(read(1), 1, 'gt'); });\n",
			after:          "import { assert } from 'chai'; function read(n) { return n + 1; } test('order', () => { assert.isAtLeast(read(1), 1, 'ge'); });\n",
			wantWitnessRaw: "1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, before := traceTest(t, tc.path, tc.before)
			_, after := traceTest(t, tc.path, tc.after)
			a := newArena()
			c, known := a.delta(before, after)
			if !known || c == nil || len(c.alternatives) != 1 {
				t.Fatalf("weakened bound missing witness: known=%v change=%+v", known, c)
			}
			x := c.alternatives[0]
			if x.Raw != tc.wantWitnessRaw || a.replayChange(c, x, true) != query.False || a.replayChange(c, x, false) != query.True {
				t.Errorf("invalid witness: %+v", x)
			}
			if reverse, ok := a.delta(after, before); !ok || reverse == nil || len(reverse.alternatives) > 0 || reverse.uncertainValues {
				t.Errorf("strengthened bound should clear: known=%v change=%+v", ok, reverse)
			}
		})
	}
}

func TestRevisionUnsupportedBounds(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct{ result, check string }{
			{"x+1", "toBeGreaterThan(0n)"},
			{"x+1", "toBeGreaterThan(0.5)"},
			{"x+1", "toBeGreaterThan(NaN)"},
			{"x+1", "toBeGreaterThan(9007199254740992)"},
			{"x+1", "not.toBeGreaterThan(0)"},
			{"1n", "toBeGreaterThan(0)"},
			{"NaN", "toBeGreaterThan(0)"},
			{"'1'", "toBeGreaterThan(0)"},
		} {
			_, test := traceTest(t, "sample.test."+ext, "function read(x){return "+tc.result+"};test('sample',()=>{expect(read(1))."+tc.check+"})")
			if _, p, ok := revisionConstraint(test.Checks[0]); ok && p.eval(number(1)) != query.Unknown {
				t.Errorf("%s %s %s: unsupported bound %+v", ext, tc.result, tc.check, p)
			}
		}
	}
}

func TestSameValueLiteralReplay(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			check, input string
			want         query.Truth
		}{
			{"expect(x).toBe(2)", "0", query.False},
			{"expect(x).toBe(2)", "2", query.True},
			{"expect(x).toBe(2)", "2n", query.False},
			{"expect(x).toBe(2)", "'2'", query.False},
			{"expect(x).toBe(0)", "-0", query.Unknown},
			{"expect(x).toBe(2n)", "2", query.Unknown},
			{"expect(x).not.toBe(2)", "2", query.Unknown},
			{"expect(2).toBe(x)", "2", query.Unknown},
		} {
			src := "test('case',()=>{const x=read();" + tc.check + ";expect(x).toBe(" + tc.input + ")})"
			a, d := traceTest(t, "sample.test."+ext, src)
			if len(d.Checks) != 2 || len(d.Checks[1].Operands) != 2 {
				t.Fatalf("%s: missing checks in %s", ext, src)
			}
			if got := a.fact("accepts_literal", []any{a.wrap(d.Checks[0]), a.wrap(d.Checks[1].Operands[1])}); got != tc.want {
				t.Errorf("%s: %s on %s = %v, want %v", ext, tc.check, tc.input, got, tc.want)
			}
		}
	}
}
