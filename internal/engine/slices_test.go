package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestSliceIdentityAndUncertainty(t *testing.T) {
	for path, source := range map[string]string{
		"calc_test.go":  "package calc; import \"testing\"\nfunc TestX(t *testing.T){a:=input(2); b:=a; if b!=expected(3){t.Fatal()}}",
		"test_calc.py":  "def test_x():\n    a=input(2)\n    b=a\n    assert b==expected(3)\n",
		"calc.test.js":  "test('x',()=>{ const a=input(2);const b=a;expect(b).toBe(expected(3)) })",
		"calc.test.ts":  "test('x',()=>{ const a=input(2);const b=a;expect(b).toBe(expected(3)) })",
		"calc.test.tsx": "test('x',()=>{ const a=input(2);const b=a;expect(b).toBe(expected(3)) })",
		"calc.rs":       "#[test] fn x(){let a=input(2);let b=a;assert_eq!(b,expected(3));}",
	} {
		t.Run(path, func(t *testing.T) {
			idx := index.New(nil, nil)
			if err := idx.Add(path, []byte(source)); err != nil {
				t.Fatal(err)
			}
			open := idx.Open()

			tests, readErr := open.Tests(path, graph.FileLimit)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(tests) != 1 || len(tests[0].Checks) != 1 {
				t.Fatalf("declarations: %+v", tests)
			}
			c := tests[0].Checks[0]
			a := newArena()
			n := a.wrap(c)
			slice := n.Fields["slice"].(*node)
			got := slice.Fields["operations"].([]*node)
			want := []string{"input", "expected"}
			if len(got) != len(want) || !slice.Incomplete["operations"] {
				t.Fatalf("calls=%d, partial=%v", len(got), slice.Incomplete)
			}
			for i, name := range want {
				op := got[i].Data.(*graph.Operation)
				if op.Name != name || a.wrap(op) != got[i] {
					t.Errorf("unexpected origin %s", op.Name)
				}
			}
		})
	}
}

func TestSliceBoundsAndCycles(t *testing.T) {
	a := newArena()
	x := &graph.Value{Kind: "join", Unknown: true}
	x.Deps = []*graph.Value{x, x}
	s := a.project(&graph.Check{}, []*graph.Value{x})
	if len(s.Fields["values"].([]*node)) != 1 || len(s.Fields["operations"].([]*node)) != 0 || !s.Incomplete["operations"] {
		t.Fatal("unknown cycle lost")
	}
	roots := make([]*graph.Value, 4097)
	for i := range roots {
		roots[i] = &graph.Value{Kind: "number", Raw: "1"}
	}
	s = a.project(&graph.Check{}, roots)
	if !a.sliceLimit || !s.Incomplete["leaves"] || !s.Incomplete["operations"] {
		t.Fatal("truncated graph treated as complete")
	}
}

// A call before a replacement starts cannot reach it through the patched
// binding. An opaque call afterward can, but need not, invoke it.
func TestCallRecord(t *testing.T) {
	const setup = `import pytest
from unittest.mock import Mock, patch
from vendor import dispatch
def persist(n): return n

@pytest.fixture(autouse=True)
def prepare():
    dispatch()

def test_save(mocker):
    `
	const check = `
    save.assert_called_once()
    assert save.call_args.args[0] == 3
`
	for _, tc := range []struct {
		name, body   string
		opaque       query.Truth
		bodyDispatch bool
	}{
		{"fixture before patch", "save = mocker.patch('test_save.persist')\n    save(3)", query.False, false},
		{"opaque call", "save = mocker.patch('test_save.persist')\n    dispatch()\n    save(3)", query.Unknown, true},
		{"delayed start", "p = patch('test_save.persist')\n    dispatch()\n    save = p.start()\n    save(3)", query.False, true},
		{"already called", "save = Mock()\n    save(3)\n    mocker.patch('test_save.persist', new=save)", query.False, false},
		{"passed to vendor", "save = Mock()\n    save(3)\n    dispatch(save)\n    mocker.patch('test_save.persist', new=save)", query.Unknown, true},
		{"restarted", "p = patch('test_save.persist')\n    p.start()\n    p.stop()\n    save = p.start()\n    save(3)", query.False, false},
		{"context", "with patch('test_save.persist') as save:\n        save(3)", query.False, false},
		{"stopped", "p = patch('test_save.persist')\n    save = p.start()\n    save(3)\n    p.stop()\n    dispatch()", query.Unknown, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, g := traceTest(t, "test_save.py", setup+tc.body+check)
			if len(g.Checks) != 2 {
				t.Fatalf("got %d checks", len(g.Checks))
			}
			var explicit, fixture, bodyOp bool
			for _, op := range g.Operations {
				want := tc.opaque
				switch op.Name {
				case "dispatch":
					if op.Line == 8 {
						fixture = true
					} else {
						bodyOp = true
					}
				case "save":
					explicit, want = true, query.True
				default:
					continue
				}
				for _, c := range g.Checks {
					if got := a.depends(c.Operands[0], op.Results[0]); got != want {
						t.Errorf("check %d dependence on %s at %d = %v, want %v", c.Line, op.Name, op.Line, got, want)
					}
				}
				links := a.insights(g)[op].observations
				if want == query.True && len(links) != 2 || want != query.True && len(links) != 0 {
					t.Errorf("%s at %d: %d links", op.Name, op.Line, len(links))
				}
			}
			if !explicit || !fixture || bodyOp != tc.bodyDispatch {
				t.Fatalf("explicit=%t fixture=%t bodyDispatch=%t (want %t)", explicit, fixture, bodyOp, tc.bodyDispatch)
			}
		})
	}
}

func TestCallRecordReset(t *testing.T) {
	for _, reset := range []string{"save.reset_mock()", "if flag: save.reset_mock()", "other.reset_mock()"} {
		a, g := traceTest(t, "test_store.py", `from unittest.mock import Mock
from remote import flag
def test_store():
    save, other = Mock(), Mock()
    save(1)
    `+reset+`
    save(2)
    assert save.call_count == 1
`)
		if len(g.Checks) != 1 {
			t.Fatalf("%s: got %d checks", reset, len(g.Checks))
		}
		n := 0
		for _, op := range g.Operations {
			if op.Name != "save" {
				continue
			}
			want := query.True
			if n == 0 && reset != "other.reset_mock()" {
				want = query.Unknown
			}
			got := a.depends(g.Checks[0].Operands[0], op.Results[0])
			linked := len(a.insights(g)[op].observations) > 0
			if got != want || linked != (want == query.True) {
				t.Errorf("%s: call %d dependency=%v linked=%t, want %v", reset, n, got, linked, want)
			}
			n++
		}
		if n != 2 {
			t.Errorf("%s: got %d calls", reset, n)
		}
	}
}
