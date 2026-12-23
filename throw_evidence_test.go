package main

import (
	"slices"
	"strings"
	"testing"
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
			header := "import pytest\nfrom prod import compute, opaque, index, divide, attribute, add, constant, empty\ndef local():\n    return elsewhere(1)\n@decorate\ndef wrapped():\n    return 1\n"
			if tc.returns {
				bare := lossScan(t, nil, map[string]string{"prod.py": throwEvidenceProduction, "test_a.py": header +
					"def test_a(d, a, o):\n    try:\n        " + tc.stmt + "\n        return\n    except Exception:\n        pass\n    assert compute(1) == 2\n"})
				staysOpen(t, bare, "T409")
			}
			for _, name := range []string{"d", "a", "o"} {
				header += "@pytest.fixture\ndef " + name + "():\n    return away." + name + "\n"
			}
			header = "import away\n" + header
			tried := lossScan(t, nil, map[string]string{"prod.py": throwEvidenceProduction, "test_a.py": header +
				"def test_a(d, a, o):\n    try:\n        " + tc.stmt + "\n        return\n    except Exception:\n        pass\n    assert compute(1) == 2\n"})
			if got := hasRule(tried, "T409") && hasRule(tried, "T702"); got != tc.returns {
				t.Errorf("check after a returning try: reported unreachable=%v, want %v", got, tc.returns)
			}
			if !tc.returns && (hasRule(tried, "T409") || hasRule(tried, "T702")) {
				t.Error("an unproven call supported a certain finding")
			}
			raises := lowerSingleForExits(t, "test_b.py", throwEvidenceProduction+strings.Replace(header, "from prod import compute, opaque, index, divide, attribute, add, constant, empty\n", "", 1)+
				"def test_b(d, a, o):\n    with pytest.raises(ValueError):\n        y = 1\n        "+tc.stmt+"\n    assert compute(1) == 2\n")
			after := raises.Checks[len(raises.Checks)-1]
			onPath, known := raises.OnModeledPath(after)
			if missing := known && !onPath; missing != tc.returns {
				t.Errorf("block without a proven exception: missing failure=%v, want %v", missing, tc.returns)
			}
		})
	}
}

// Other languages reach the same decision through their own syntax.
func TestImplicitThrowAcrossSurfaces(t *testing.T) {
	js := func(ext, stmt string) map[string]string {
		return map[string]string{
			"prod." + ext:   "export function compute(x) { return x + 1; }\nexport function noop() {}\nexport function field(o) { return o.a.b; }\n",
			"a.test." + ext: "import { compute, noop, field } from './prod';\ntest('a', () => {\n  const o = compute(1);\n  try { " + stmt + " return; } catch (e) {}\n  expect(compute(1)).toBe(2);\n});\n",
		}
	}
	java := func(stmt string) map[string]string {
		return map[string]string{
			"Prod.java":  "public class Prod { public static int compute(int x) { return x + 1; } public static void noop() {} public static int first(int[] a) { return a[0]; } }\n",
			"ATest.java": "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass ATest {\n  @Test void a() {\n    int[] arr = new int[0];\n    try { " + stmt + " return; } catch (Throwable e) {}\n    assertEquals(2, Prod.compute(1));\n  }\n}\n",
		}
	}
	for _, tc := range []struct {
		name    string
		files   map[string]string
		returns bool
	}{
		{"js member chain", js("js", "o.a.b;"), false},
		{"js constructor", js("js", "new Missing();"), false},
		{"js production member chain", js("js", "field(o);"), false},
		{"js empty function", js("js", "noop();"), true},
		{"ts await", js("ts", "const p = 1; p.q;"), false},
		{"ts empty function", js("ts", "noop();"), true},
		{"java indexing", java("int x = arr[0];"), false},
		{"java production indexing", java("Prod.first(arr);"), false},
		{"java empty method", java("Prod.noop();"), true},
		{"java literal", java("int x = 1;"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := lossScan(t, nil, tc.files)
			if got := hasRule(r, "T409"); got != tc.returns {
				t.Errorf("later check reported unreachable=%v, want %v", got, tc.returns)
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
		{"alias", "pytest.raises(IOError)", "OSError()", true, true},
		{"errno selects a subclass", "pytest.raises(FileNotFoundError)", "OSError(2, 'x')", true, true},
		{"unrelated", "pytest.raises(ValueError)", "KeyError('x')", false, true},
		{"tuple member", "pytest.raises((KeyError, ValueError))", "ValueError('x')", true, true},
		{"tuple without member", "pytest.raises((KeyError, TypeError))", "ValueError('x')", false, true},
		{"tuple with local type", "pytest.raises((KeyError, Local))", "ValueError('x')", false, true},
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
		{"helper swallows its failure, with a message", "def verify(v):\n    try:\n        if v is None:\n            raise AssertionError('bad')\n    except Exception:\n        pass\ndef test_a():\n    verify(compute(1))\n", true},
		{"helper lets its failure out, with a message", "def verify(v):\n    try:\n        if v is None:\n            raise AssertionError('bad')\n    except KeyError:\n        pass\ndef test_a():\n    verify(compute(1))\n", false},
		{"generator helper never runs", "def verify(v):\n    if v != 2:\n        raise AssertionError\n    yield v\ndef test_a():\n    verify(compute(1))\n", true},
		{"generator helper never runs, with a message", "def verify(v):\n    if v != 2:\n        raise AssertionError('bad')\n    yield v\ndef test_a():\n    verify(compute(1))\n", true},
		{"helper runs, with a message", "def verify(v):\n    if v != 2:\n        raise AssertionError('bad')\ndef test_a():\n    verify(compute(1))\n", false},
		{"finally discards the failure", "def test_a():\n    v = compute(1)\n    try:\n        if v != 2:\n            raise AssertionError\n    finally:\n        return\n", true},
		{"finally discards the failure, with a message", "def test_a():\n    v = compute(1)\n    try:\n        if v != 2:\n            raise AssertionError('bad')\n    finally:\n        return\n", true},
		{"finally keeps the failure, with a message", "def test_a():\n    v = compute(1)\n    try:\n        if v != 2:\n            raise AssertionError('bad')\n    finally:\n        x = 1\n", false},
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

// Repeated helpers with an unresolved handler keep one uncertain route per
// distinct set of recorded checks instead of doubling at every call.
func TestOpaqueRoutesMergeWithoutLosingUncertainty(t *testing.T) {
	calls := ""
	for range 12 {
		calls += "    load(source())\n"
	}
	g := lowerSingleForExits(t, "test_a.py", "class Missing(Exception):\n    pass\ndef load(v):\n    try:\n        found = v.entry\n    except Missing:\n        found = None\n    assert found == 1\ndef test_a():\n"+calls+"    assert done() == 1\n")
	if slices.Contains(g.Reasons, "path budget") {
		t.Fatalf("equivalent uncertain routes exhausted the path budget")
	}
	certain, uncertain := 0, 0
	for _, p := range g.Paths {
		if p.Unknown {
			uncertain++
		} else {
			certain++
		}
	}
	if certain != 1 || uncertain == 0 {
		t.Errorf("want one certain route and retained uncertainty, got certain=%d uncertain=%d", certain, uncertain)
	}
	last := g.Checks[len(g.Checks)-1]
	if _, known := g.AllPathsExitBefore(last); known {
		t.Error("uncertain handler routes must keep path-universal answers unknown")
	}
}
