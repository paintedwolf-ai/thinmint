package engine

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestExitContext(t *testing.T) {
	const goTest = "package p\nimport \"testing\"\nfunc TestPanic(t *testing.T) { "
	for _, tc := range []struct {
		name, file, source, kind           string
		caught, escapes, checked, expected bool
	}{
		{"handler", "test_x.py", "def test_x():\n    try:\n        raise ValueError('x')\n    except ValueError as e:\n        assert str(e) == 'x'", "throw", true, false, true, false},
		{"expected", "test_x.py", "import pytest\ndef test_x():\n    with pytest.raises(ValueError):\n        raise ValueError()", "throw", true, false, true, true},
		{"panic expected", "tests/panic.rs", "#[test]\n#[should_panic]\nfn raises(){ assert!(false); }", "throw", true, false, true, true},
		{"suppression", "test_x.py", "import contextlib\ndef test_x():\n    with contextlib.suppress(AssertionError):\n        assert False", "throw", true, false, false, false},
		{"overridden", "test_x.py", "def test_x():\n    try:\n        raise ValueError()\n    finally:\n        return", "throw", true, false, false, false},
		{"unhandled", "test_x.py", "def test_x():\n    raise ValueError()", "throw", false, true, false, false},
		{"recovery", "x_test.go", goTest + "defer func(){recover()}(); panic(42) }", "fail", true, true, false, false},
		{"panic", "x_test.go", goTest + "panic(42) }", "fail", false, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, g := traceTest(t, tc.file, tc.source+"\n")
			a.wrap(g)
			inspect := func(n *node, want query.Truth, checked bool) {
				t.Helper()
				if got := a.fact("exit_caught", []any{n}); got != want {
					t.Errorf("caught = %v, want %v", got, want)
				}
				outside := want
				if want == query.True && tc.expected {
					outside = query.False
				}
				if got := a.fact("exit_caught_outside_expectation", []any{n}); got != outside {
					t.Errorf("caught outside expectation = %v, want %v", got, outside)
				}
				if n.Incomplete["handler_checks"] != (want == query.Unknown) || (len(n.Fields["handler_checks"].([]*node)) > 0) != checked {
					t.Errorf("handler checks = %v, incomplete = %v", n.Fields["handler_checks"], n.Incomplete)
				}
			}
			var source, caught, escapes bool
			for _, e := range g.Exits {
				if e.Kind != tc.kind {
					continue
				}
				source = true
				want := query.False
				if tc.caught {
					want = query.Unknown
				}
				inspect(a.wrap(e), want, false)
			}
			for _, p := range g.Paths {
				for _, e := range p.Exits {
					if e.Kind != tc.kind {
						continue
					}
					if e.Caught {
						caught = true
						inspect(a.wrap(e), query.True, tc.checked)
					} else {
						escapes = true
						inspect(a.wrap(e), query.False, false)
					}
				}
			}
			if !source || caught != tc.caught || escapes != tc.escapes {
				t.Fatalf("source %v, caught %v, escapes %v", source, caught, escapes)
			}
		})
	}
}

func TestHandlerCheckMembership(t *testing.T) {
	const rule = `schema: thinmint.rules/v1
rules:
- id: Handler
  scope: test
  title: Handler checks a value
  claim: admits
  risk: Probe.
  advice: None.
  witness: feasible_path
  severity: low
  select:
    from: test.paths
    as: route
    where:
      exists:
        from: route.exits
        as: ex
        where:
          all:
          - fact: [exit_kind, ex, throw]
          - fact: [exit_caught, ex]
          - exists: {from: ex.handler_checks, as: c, where: {fact: [same, c, c]}}
`
	plan, err := query.Compile([]query.Source{{Name: "handler.yaml", Data: []byte(rule)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		body                string
		match, hiddenChecks bool
	}{
		{"pass", false, false},
		{"verify(x)", false, true},
		{"assert x == 3", true, false},
		{"assert x == 3\n        verify(x)", true, false},
	} {
		a, g := traceTest(t, "test_err.py", "from vendor import verify, compute\ndef test_total():\n    x=compute()\n    try:\n        assert x == 2\n    except AssertionError:\n        "+tc.body+"\n")
		r := plan.Eval("test", fields{"test": a.wrap(g)}, a.fact)
		// A separate path can have unknown exits even when the handler
		// already contains a known check.
		hidden := slices.Contains(r.Open, query.Gap{Rule: "Handler", Name: "ex.handler_checks"})
		if (len(r.Matches) > 0) != tc.match || hidden != tc.hiddenChecks {
			t.Errorf("%q: matches %d, gaps %v", tc.body, len(r.Matches), r.Open)
		}
	}
}

func TestHandlerCheckBoundaries(t *testing.T) {
	a, g := traceTest(t, "test_errors.py", `def test_errors():
    try:
        raise ValueError()
    except ValueError:
        assert 1
        try:
            raise TypeError()
        except TypeError:
            assert 2
        finally:
            assert 3
`)
	a.wrap(g)
	seen := map[int]int{}
	for _, p := range g.Paths {
		if p.Unknown {
			continue
		}
		for _, ex := range p.Exits {
			if ex.Handler == nil || ex.Implicit {
				continue
			}
			checks := a.wrap(ex).Fields["handler_checks"].([]*node)
			if len(checks) != 1 {
				t.Fatalf("exit at %d has %d handler checks", ex.Span.Line, len(checks))
			}
			seen[ex.Span.Line] = checks[0].Data.(*graph.Check).Line
		}
	}
	if seen[3] != 5 || seen[7] != 9 {
		t.Fatalf("exit lines mapped to check lines %v", seen)
	}
}
