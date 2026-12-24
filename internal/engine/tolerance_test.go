package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestToleranceOperandRoles(t *testing.T) {
	const table = `framework: metrics
surfaces: [py]
bind: [{import: metrics}]
failure: throw
throws: builtins.AssertionError
names:
  nearby: {effect: check, kind: equal, compares: [close], combines: max, subject: {argument: 0}, operands: [{tolerance: 1, unit: relative, included: true}, {expected: 2}, {tolerance: 3, unit: absolute}]}
  delta: {effect: check, kind: equal, compares: [close], subject: {argument: 0}, operands: [{expected: 1}, {tolerance: 2, unit: absolute, default: 5}]}
  strict: {effect: check, kind: equal, compares: [close], subject: {argument: 0}, operands: [{expected: 1}, {tolerance: 2, unit: absolute, included: false}]}
  twice: {effect: check, kind: equal, compares: [close], combines: max, subject: {argument: 0}, operands: [{expected: 1}, {tolerance: 2, unit: absolute}, {tolerance: 3, unit: absolute}]}
  combined: {effect: check, kind: equal, compares: [close], combines: sum, subject: {argument: 0}, operands: [{expected: 1}, {tolerance: 2, unit: absolute}, {tolerance: 3, unit: relative}]}
  untyped: {effect: check, kind: equal, subject: {argument: 0}, operands: [{expected: 1}, {tolerance: 2, unit: absolute}]}
`
	path := filepath.Join(t.TempDir(), "metrics.yaml")
	if err := os.WriteFile(path, []byte(table), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := frameworks.Extended(path)
	if err != nil {
		t.Fatal(err)
	}
	idx := index.New(nil, rows)
	if err := idx.Add("calc.py", []byte("def scale(x): return x * 2\n")); err != nil {
		t.Fatal(err)
	}
	const file = "test_scale.py"
	if err := idx.Add(file, []byte(`import metrics
from calc import scale

def test_limit():
    metrics.nearby(scale(4), 0.5, 8, 1)

def test_strict():
    metrics.strict(scale(4), 8, 4)

def test_default():
    metrics.delta(scale(4), 8)

def test_uncertain_boundary():
    metrics.delta(scale(4), 8, 4)

def test_outside():
    metrics.delta(scale(4), 8, 3)

def test_abs_only():
    metrics.nearby(scale(4), 0.25, 8, 5)

def test_tie():
    metrics.nearby(scale(4), 0.5, 8, 4)

def test_duplicate():
    metrics.twice(scale(4), 8, 1, 4)

def test_incomplete_sum():
    metrics.combined(scale(4), 8, 5)

def test_absolute():
    metrics.delta(scale(4), 8, 5)

def test_missing_mode():
    metrics.untyped(scale(4), 8, 4)

def test_exact():
    assert scale(4) == 8
`)); err != nil {
		t.Fatal(err)
	}
	tests := idx.Open().Tests(file)
	if len(tests) != 12 {
		t.Fatalf("discovered %d tests", len(tests))
	}
	for _, test := range tests {
		if len(test.Checks) != 1 {
			t.Fatalf("%s: %d checks", test.Name, len(test.Checks))
		}
		c := test.Checks[0]
		a := newArena()
		n := a.wrap(c)
		wide, equal := query.Unknown, query.Unknown
		switch test.Name {
		case "test_limit":
			wide, equal = query.True, query.False
			if len(c.Operands) != 4 || n.Fields["expected"] != a.wrap(c.Operands[1]) || observationKind(c) != "relationship" {
				t.Fatalf("approximate check: %+v", c)
			}
			for i, want := range []float64{8, 1, 0.5} {
				if v, ok := parseFloatLiteral(c.Operands[i+1]); !ok || v != want {
					t.Errorf("operand %d = %g, known %v", i+1, v, ok)
				}
			}
		case "test_absolute", "test_default", "test_abs_only", "test_tie":
			wide, equal = query.True, query.False
		case "test_strict", "test_outside":
			wide, equal = query.False, query.False
		case "test_uncertain_boundary":
			equal = query.False
		case "test_exact":
			wide, equal = query.False, query.True
		case "test_missing_mode", "test_duplicate", "test_incomplete_sum":
		default:
			t.Fatalf("unexpected test %q", test.Name)
		}
		if got := wideTolerance(test, c); got != wide {
			t.Errorf("%s: wide %v, want %v", test.Name, got, wide)
		}
		if got := a.fact("check_operator", []any{n, "equal"}); got != equal {
			t.Errorf("%s: equality %v, want %v", test.Name, got, equal)
		}
		if got := a.fact("check_operator", []any{n, "not_equal"}); got == query.True || (got == query.Unknown) != (equal == query.Unknown) {
			t.Errorf("%s: inequality %v", test.Name, got)
		}
		if _, _, ok := lower(c); ok != (equal == query.True) {
			t.Errorf("%s: exact replay %v", test.Name, ok)
		}
	}
}

func TestToleranceObservation(t *testing.T) {
	idx := index.New(nil, nil)
	if err := idx.Add("scale.py", []byte("def compute(x): return x * 2\n")); err != nil {
		t.Fatal(err)
	}
	const file = "test_scale.py"
	if err := idx.Add(file, []byte(`from scale import compute
import pytest

def test_dynamic(n):
    value = compute(4)
    assert value == pytest.approx(n, 0.5 * 0.125)

def test_conditional(ok):
    value = compute(4)
    assert value == pytest.approx(8 if ok else 7)

def test_exact():
    value = compute(4)
    assert value == 8
`)); err != nil {
		t.Fatal(err)
	}
	tests := idx.Open().Tests(file)
	if len(tests) != 3 {
		t.Fatalf("found %d tests", len(tests))
	}
	for _, test := range tests {
		a := newArena()
		a.wrap(test)
		trace := a.operationTrace(test, &Group{})
		want := "relationship"
		if test.Name == "test_exact" {
			want = "equality"
		}
		matched := false
		for _, row := range trace.Observations {
			if !row.Production || !row.Direct || row.Check == nil {
				continue
			}
			if row.Kind != want || row.Operation.Line+1 != row.Check.Line {
				t.Errorf("%s: %+v", test.Name, row)
			}
			matched = true
		}
		if !matched {
			t.Errorf("%s: missing direct %s observation: %+v", test.Name, want, trace.Observations)
		}
	}
}
