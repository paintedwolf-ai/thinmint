package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

const throwEvidenceProduction = `def compute(x):
    return x + 1
def opaque():
    return external(1)
def index(d):
    return d['k']
def divide(a):
    return 1 / a
def attribute(o):
    return o.name
def add(a):
    return a + 1
def constant():
    return 1
def empty():
    pass
`

// A summary that omits an unresolved callee or an implicit exception does not
// prove that a call returns. Only a body with no throwing syntax does.
func TestCallCompletionNeedsProof(t *testing.T) {
	for _, tc := range []struct {
		name, stmt string
		returns    bool
	}{
		{"unresolved callee inside production", "opaque()", false},
		{"unresolved callee inside a local helper", "local()", false},
		{"decorated local helper", "wrapped()", false},
		{"production indexing", "index(d)", false},
		{"production division", "divide(a)", false},
		{"production attribute access", "attribute(o)", false},
		{"production dynamic arithmetic", "add(a)", false},
		{"inline indexing", "x = d['k']", false},
		{"inline division", "1 / a", false},
		{"inline attribute access", "o.name", false},
		{"inline iteration", "for _ in o: pass", false},
		{"inline deletion", "del d['k']", false},
		{"inline import", "import missing", false},
		{"constant helper", "constant()", true},
		{"empty helper", "empty()", true},
		{"literal binding", "x = 1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			header := "import pytest\nfrom inputs import a, d, o, decorate, elsewhere\nfrom prod import compute, opaque, index, divide, attribute, add, constant, empty\ndef local():\n    return elsewhere(1)\n@decorate\ndef wrapped():\n    return 1\n"
			tried := lossScan(t, nil, map[string]string{"prod.py": throwEvidenceProduction, "test_a.py": header +
				"def test_a():\n    try:\n        " + tc.stmt + "\n        return\n    except Exception:\n        pass\n    assert compute(1) == 2\n"})
			requireSingleTest(t, tc.name, tried, true)
			if got := hasRule(tried, "T409") && hasRule(tried, "T702"); got != tc.returns {
				t.Errorf("check after a returning try: reported unreachable=%v, want %v", got, tc.returns)
			}
			if !tc.returns && (hasRule(tried, "T409") || hasRule(tried, "T702")) {
				t.Error("an unproven call supported a certain finding")
			}
			raises := lowerSingleForExits(t, "test_b.py", throwEvidenceProduction+strings.Replace(header, "from prod import compute, opaque, index, divide, attribute, add, constant, empty\n", "", 1)+
				"def test_b():\n    with pytest.raises(ValueError):\n        y = 1\n        "+tc.stmt+"\n    assert compute(1) == 2\n")
			after := raises.Checks[len(raises.Checks)-1]
			if after.Kind != "equal" {
				t.Fatalf("missing equality after the block: %+v", raises.Checks)
			}
			onPath, known := raises.OnModeledPath(after)
			if missing := known && !onPath; missing != tc.returns {
				t.Errorf("block without a proven exception: missing failure=%v, want %v", missing, tc.returns)
			}
		})
	}
}

func TestExpectedFailureContracts(t *testing.T) {
	for _, tc := range []struct {
		name, manager, raised string
		reached, known        bool
	}{
		{"subclass", "pytest.raises(OSError)", "BrokenPipeError()", true, true},
		{"alias catches canonical", "pytest.raises(IOError)", "OSError()", true, true},
		{"canonical catches alias", "pytest.raises(OSError)", "IOError()", true, true},
		{"errno selects a subclass", "pytest.raises(FileNotFoundError)", "OSError(2, 'x')", false, false},
		{"unrelated", "pytest.raises(ValueError)", "KeyError('x')", false, true},
		{"tuple member", "pytest.raises((KeyError, ValueError))", "ValueError('x')", true, true},
		{"tuple without member", "pytest.raises((KeyError, TypeError))", "ValueError('x')", false, true},
		{"tuple with resolved local type", "pytest.raises((KeyError, Local))", "ValueError('x')", false, true},
		{"tuple with unresolved type", "pytest.raises((KeyError, ExternalErr))", "ValueError('x')", false, false},
		{"message filter", "pytest.raises(ValueError, match='y')", "ValueError('x')", false, false},
		{"system exit under Exception", "pytest.raises(Exception)", "SystemExit()", false, true},
		{"system exit by name", "pytest.raises(SystemExit)", "SystemExit()", true, true},
		{"warning manager", "pytest.warns(UserWarning)", "ValueError('x')", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := lowerSingleForExits(t, "test_a.py", "import pytest\nclass Local(Exception):\n    pass\ndef test_a():\n    with "+tc.manager+":\n        raise "+tc.raised+"\n    assert work() == 2\n")
			onPath, known := g.OnModeledPath(g.Checks[len(g.Checks)-1])
			if onPath != tc.reached || known != tc.known {
				t.Errorf("check after the block: reached=%v known=%v, want %v %v", onPath, known, tc.reached, tc.known)
			}
		})
	}
	t.Run("shadowed local alias does not match canonical", func(t *testing.T) {
		g := lowerSingleForExits(t, "test_a.py", "import pytest\nclass IOError(Exception):\n    pass\ndef test_a():\n    with pytest.raises(IOError):\n        raise OSError()\n    assert work() == 2\n")
		onPath, known := g.OnModeledPath(g.Checks[len(g.Checks)-1])
		if onPath || !known {
			t.Errorf("shadowed IOError must not match canonical OSError: reached=%v known=%v, want false true", onPath, known)
		}
	})
}

// T702 says a test can fail only when a call throws. A failure statement that
// some path reaches contradicts that, wherever it is written.
func TestExecutionOnlyRespectsExplicitFailure(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		reported   bool
	}{
		{"last arm raises", "def test_a():\n    v = compute(1)\n    if v == 2:\n        x = 1\n    elif v == 3:\n        x = 2\n    else:\n        raise AssertionError\n", false},
		{"middle arm fails", "def test_a():\n    v = compute(1)\n    if v == 2:\n        pass\n    elif v == 3:\n        pytest.fail('bad')\n", false},
		{"helper raises", "def verify(v):\n    if v != 2:\n        raise AssertionError\ndef test_a():\n    verify(compute(1))\n", false},
		{"helper calls fail", "def verify(v):\n    if v != 2:\n        pytest.fail('bad')\ndef test_a():\n    verify(compute(1))\n", false},
		{"helper swallows its failure", "def verify(v):\n    try:\n        if v is None:\n            raise AssertionError\n    except Exception:\n        pass\ndef test_a():\n    verify(compute(1))\n", true},
		{"helper swallows its failure, unresolved constructor", "def verify(v):\n    try:\n        if v is None:\n            raise UnknownError('bad')\n    except Exception:\n        pass\ndef test_a():\n    verify(compute(1))\n", false},
		{"generator helper never runs", "def verify(v):\n    if v != 2:\n        raise AssertionError\n    yield v\ndef test_a():\n    verify(compute(1))\n", true},
		{"generator helper never runs, unresolved constructor", "def verify(v):\n    if v != 2:\n        raise UnknownError('bad')\n    yield v\ndef test_a():\n    verify(compute(1))\n", true},
		{"finally discards the failure", "def test_a():\n    v = compute(1)\n    try:\n        if v != 2:\n            raise AssertionError\n    finally:\n        return\n", true},
		{"finally discards the failure, unresolved constructor", "def test_a():\n    v = compute(1)\n    try:\n        if v != 2:\n            raise UnknownError('bad')\n    finally:\n        return\n", false},
		{"finally keeps the failure", "def test_a():\n    v = compute(1)\n    try:\n        if v != 2:\n            raise AssertionError\n    finally:\n        x = 1\n", false},
		{"no failure statement", "def test_a():\n    v = compute(1)\n    if v == 2:\n        x = 1\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := lossScan(t, nil, map[string]string{
				"prod.py":   "def compute(x):\n    return x + 1\n",
				"test_a.py": "import pytest\nfrom prod import compute\n" + tc.body,
			})
			if got := hasRule(r, "T702"); got != tc.reported {
				t.Errorf("T702 reported=%v, want %v", got, tc.reported)
			}
		})
	}
}

func TestT638IgnoresUnreachableEquality(t *testing.T) {
	loop := "    for got, want in zip(items, [1, 2]):\n        assert got == want\n"
	for _, tc := range []struct {
		name, body string
		reported   bool
	}{
		{"live", loop + "    assert items == [1, 2]\n", false},
		{"dead", loop + "    return\n    assert items == [1, 2]\n", true},
		{"uninvoked", "    def unused():\n        assert items == [1, 2]\n" + loop, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := lossScan(t, nil, map[string]string{
				"prod.py":     "def collect(x):\n    return [x, x + 1]\n",
				"test_zip.py": "from prod import collect\ndef test_zip():\n    items = collect(1)\n" + tc.body,
			})
			if got := hasRule(r, "T638"); got != tc.reported {
				t.Errorf("T638 reported=%v, want %v", got, tc.reported)
			}
		})
	}
}

// Repeated helpers with an unresolved handler merge indistinguishable
// uncertain routes while keeping a concrete normal path, shared guards, and
// distinct handler behavior intact without hitting the path limit.
func TestOpaqueRoutesMergeWithoutLosingUncertainty(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fallback string
	}{
		{"fallback_call", "fallback()"},
		{"fallback_none", "None"},
	} {
		t.Run(tc.name+"_concrete_and_uncertain_survive_without_path_limit", func(t *testing.T) {
			calls := ""
			for range 12 {
				calls += "    load(source())\n"
			}
			g := lowerSingleForExits(t, "test_a.py", "def load(v):\n    try:\n        found = v.entry\n    except Missing:\n        found = "+tc.fallback+"\n    assert found == 1\ndef test_a():\n"+calls+"    assert done() == 1\n")
			if len(g.Cost.Limits) > 0 || slices.Contains(g.Reasons, "path limit") {
				t.Fatalf("equivalent uncertain routes hit a limit: limits=%v reasons=%v", g.Cost.Limits, g.Reasons)
			}
			var finalCheck *graph.Check
			for _, c := range g.Checks {
				if strings.Contains(c.Expr, "done()") {
					if finalCheck != nil {
						t.Fatalf("expected single done() check, found multiple")
					}
					finalCheck = c
				}
			}
			if finalCheck == nil {
				t.Fatalf("missing final done() check in %+v", g.Checks)
			}
			certain, uncertain, concreteReachesFinal := 0, 0, false
			for _, p := range g.Paths {
				if p.Unknown || p.MayCatch {
					uncertain++
				} else {
					certain++
					if slices.Contains(p.Checks, finalCheck) {
						concreteReachesFinal = true
					}
				}
			}
			if certain == 0 || uncertain == 0 {
				t.Fatalf("want both concrete and uncertain paths, got total=%d certain=%d uncertain=%d", len(g.Paths), certain, uncertain)
			}
			if !concreteReachesFinal {
				t.Fatalf("concrete normal path must reach final done() check %v", finalCheck.Span)
			}
			if _, known := g.AllPathsExitBefore(finalCheck); known {
				t.Error("uncertain handler routes must keep path-universal answers unknown")
			}
		})
	}

	t.Run("distinct handler checks are not over-merged", func(t *testing.T) {
		src := `def load_a(v):
    try:
        found = v.entry
    except Missing:
        assert fallback_a() == 1
        found = fallback()
    assert found == 1
def load_b(v):
    try:
        found = v.entry
    except Missing:
        assert fallback_b() == 1
        found = fallback()
    assert found == 1
def test_distinct():
    load_a(source())
    load_b(source())
    assert done() == 1
`
		g := lowerSingleForExits(t, "test_distinct.py", src)
		if len(g.Cost.Limits) > 0 {
			t.Fatalf("unexpected limits: %v", g.Cost.Limits)
		}
		var checkA, checkB *graph.Check
		for _, c := range g.Checks {
			if strings.Contains(c.Expr, "fallback_a") {
				checkA = c
			}
			if strings.Contains(c.Expr, "fallback_b") {
				checkB = c
			}
		}
		if checkA == nil || checkB == nil {
			t.Fatalf("missing handler checks: checkA=%v checkB=%v", checkA, checkB)
		}
		onlyA, onlyB := false, false
		for _, p := range g.Paths {
			hasA, hasB := slices.Contains(p.Checks, checkA), slices.Contains(p.Checks, checkB)
			if hasA && !hasB {
				onlyA = true
			}
			if hasB && !hasA {
				onlyB = true
			}
		}
		if !onlyA || !onlyB {
			t.Fatalf("distinct uncertain handler routes must stay separate: onlyA=%v onlyB=%v paths=%d", onlyA, onlyB, len(g.Paths))
		}
	})

	t.Run("shared guard preserved across merged uncertain routes", func(t *testing.T) {
		src := `def touch(v):
    try:
        found = v.entry
    except Missing:
        found = fallback()
    return found
def test_guard(flag, other):
    if flag:
        touch(source())
        if other:
            touch(source())
        if not flag:
            assert unreachable() == 1
    assert done() == 1
`
		g := lowerSingleForExits(t, "test_guard.py", src)
		if len(g.Cost.Limits) > 0 {
			t.Fatalf("unexpected limits: %v", g.Cost.Limits)
		}
		for _, p := range g.Paths {
			for _, c := range p.Checks {
				if strings.Contains(c.Expr, "unreachable") {
					t.Fatalf("shared guard flag was lost during opaque merge; reached %q on path %+v", c.Expr, p)
				}
			}
		}
	})
}
