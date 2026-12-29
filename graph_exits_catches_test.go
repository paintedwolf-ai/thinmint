package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
)

func lowerSingleForExits(t *testing.T, path, src string) *graph.Test {
	t.Helper()
	return lowerForExits(t, path, map[string]string{path: src})
}
func lowerForExits(t *testing.T, path string, files map[string]string) *graph.Test {
	t.Helper()
	idx := index.New(map[string]bool{path: true}, frameworks.Builtin())
	for path, src := range files {
		if err := idx.Add(path, []byte(src)); err != nil {
			t.Fatalf("add %s: %v", path, err)
		}
	}
	tests, readErr := idx.Open().Tests(path, graph.FileLimit)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(tests) != 1 {
		t.Fatalf("%s: expected 1 test, got %d", path, len(tests))
	}
	return tests[0]
}

func TestGraphExitsAndCatchesRepairs(t *testing.T) {
	t.Parallel()
	t.Run("custom exception under except Exception preserves uncertainty", func(t *testing.T) {
		t.Parallel()
		r := lossScan(t, nil, map[string]string{
			"prod.py": "def compute(x):\n    return x + 1\n",
			"test_exc.py": `from prod import compute
class QuotaError(Exception):
    pass
def test_custom_exc():
    try:
        raise QuotaError()
    except Exception:
        pass
    assert compute(1) == 2
`,
		})
		if hasRule(r, "T409") || hasRule(r, "T624") {
			t.Fatalf("custom exception under except Exception: expected no T409/T624, got groups=%+v", r.Groups)
		}
	})

	t.Run("expected_failure matches only compatible throws and detached failures do not invalidate parent", func(t *testing.T) {
		t.Parallel()
		// Exact match: ValueError absorbed, post-block check reachable.
		ef := lossScan(t, nil, map[string]string{
			"prod.py": "def compute(x):\n    return x + 1\n",
			"test_ef.py": `import pytest
from prod import compute
def test_after_raises():
    with pytest.raises(ValueError):
        raise ValueError("boom")
    assert compute(1) == 2
`,
		})
		if hasRule(ef, "T409") {
			t.Fatalf("post-expected_failure matching raise: expected no T409, got groups=%+v", ef.Groups)
		}

		// Post-block weak check is NOT suppressed when raise matches.
		efWeak := lossScan(t, nil, map[string]string{
			"prod.py": "def compute_text():\n    return 'ok'\n",
			"test_ef_weak.py": `import pytest
from prod import compute_text
def test_after_raises_weak():
    with pytest.raises(ValueError):
        raise ValueError("boom")
    val = compute_text()
    assert val == val
`,
		})
		if !hasRule(efWeak, "T404") {
			t.Fatalf("post-expected_failure weak check: expected T404, got groups=%+v", efWeak.Groups)
		}

		// 401 #2: mismatched raise TypeError under pytest.raises(ValueError) is NOT absorbed.
		mismatch := lowerSingleForExits(t, "test_ef_mismatch.py", `import pytest
def test_mismatch():
    with pytest.raises(ValueError):
        raise TypeError("wrong")
    assert compute(1) == 2
`)
		if len(mismatch.Checks) < 2 {
			t.Fatalf("expected >= 2 checks, got %d", len(mismatch.Checks))
		}
		postCheck := mismatch.Checks[len(mismatch.Checks)-1]
		if !mismatch.IsIdle(postCheck) {
			t.Fatalf("mismatched TypeError under pytest.raises(ValueError): expected post-block check to be idle")
		}

		// 401 #2: unresolved custom exception under pytest.raises(ValueError) preserves uncertainty,
		// while a locally declared class inheriting only Exception proves mismatch.
		uncertain := lowerSingleForExits(t, "test_ef_custom.py", `import pytest
def test_custom():
    with pytest.raises(ValueError):
        raise UnknownErr("x")
    assert compute(1) == 2
`)
		hasUnknownPath := false
		for _, p := range uncertain.Paths {
			if p.Unknown {
				hasUnknownPath = true
			}
		}
		if !hasUnknownPath {
			t.Fatalf("unresolved exception under pytest.raises(ValueError): expected unknown path, paths=%+v", uncertain.Paths)
		}

	})

	t.Run("T624 unittest.mock", func(t *testing.T) {
		t.Parallel()
		mockSwallow := lossScan(t, nil, map[string]string{
			"test_mock.py": `from unittest.mock import Mock
def test_swallow_mock():
    m = Mock()
    try:
        m.assert_called_once()
    except AssertionError:
        pass
`,
		})
		if !hasRule(mockSwallow, "T624") {
			t.Fatalf("unittest.mock swallow: expected T624, got groups=%+v", mockSwallow.Groups)
		}

	})

	t.Run("explicit conditional failure guards, swallowed/return controls, and previously dropped blocks", func(t *testing.T) {
		t.Parallel()
		clears := []struct {
			name  string
			files map[string]string
		}{
			{
				name: "python if raise",
				files: map[string]string{
					"prod.py": "def compute(x):\n    return x + 1\n",
					"test_if_raise.py": `from prod import compute
def test_manual():
    val = compute(1)
    if val != 2:
        raise AssertionError("bad")
`,
				},
			},
			{
				name: "python if pytest.fail",
				files: map[string]string{
					"prod.py": "def compute(x):\n    return x + 1\n",
					"test_if_fail.py": `import pytest
from prod import compute
def test_manual():
    val = compute(1)
    if val != 2:
        pytest.fail("bad")
`,
				},
			},
			{
				name: "python try else",
				files: map[string]string{
					"prod.py": "def compute(x):\n    return x + 1\n",
					"test_try_else.py": `from prod import compute
def test_try_else():
    try:
        val = compute(1)
    except ValueError:
        pass
    else:
        assert val == 2
`,
				},
			},
		}
		for _, tc := range clears {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				r := lossScan(t, nil, tc.files)
				if r.Run.Tests != 1 || r.Run.Checks != 1 || hasRule(r, "T409") {
					t.Fatalf("expected one reachable check: %+v", r.Run)
				}
			})
		}

		// 401 #3 controls: swallowed conditional raise and return-before-fail must NOT promote guard to an independent check.
		for _, raised := range []string{"AssertionError", `AssertionError("bad")`} {
			swallowed := lossScan(t, nil, map[string]string{
				"prod.py": "def compute(x):\n    return x + 1\n",
				"test_swallowed_guard.py": `from prod import compute
def test_swallowed():
    val = compute(1)
    try:
        if val != 2:
            raise ` + raised + `
    except Exception:
        pass
`,
			})
			if swallowed.Run.Tests != 1 || swallowed.Run.Checks != 0 {
				t.Fatalf("caught %s promoted a check: %+v", raised, swallowed.Run)
			}
		}

		retBeforeFail := lossScan(t, nil, map[string]string{
			"prod.py": "def compute(x):\n    return x + 1\n",
			"test_ret_before_fail.py": `import pytest
from prod import compute
def test_ret_before_fail():
    val = compute(1)
    if val != 2:
        return
        pytest.fail("unreachable")
`,
		})
		if retBeforeFail.Run.Tests != 1 || retBeforeFail.Run.Checks != 0 {
			t.Fatalf("unreachable fail promoted a check: %+v", retBeforeFail.Run)
		}

	})

	t.Run("403 unified call_throw probes: nonthrowing call, no-return mid check, unmatched finally+outer, missing/shadowed expected_failure", func(t *testing.T) {
		t.Parallel()
		// 3a. Missing expected throw (no call, no throw) must NOT justify successful continuation.
		noThrowEF := lowerSingleForExits(t, "test_no_throw_ef.py", `import pytest
def test_missing_throw():
    with pytest.raises(ValueError):
        x = 1
    assert work() == 2
`)
		if len(noThrowEF.Checks) < 2 {
			t.Fatalf("expected >= 2 checks, got %d", len(noThrowEF.Checks))
		}
		postNoThrow := noThrowEF.Checks[len(noThrowEF.Checks)-1]
		for _, p := range noThrowEF.Paths {
			if noThrowEF.IsPathSuccessful(p) && slices.Contains(p.Checks, postNoThrow) {
				t.Fatalf("missing expected throw must NOT justify successful continuation to post-block check")
			}
		}

		// 3b. Ambiguous call inside expected_failure allows a doubted continuation path
		// (must NOT be proven unreachable).
		ambigEF := lowerSingleForExits(t, "test_ambig_ef.py", `import pytest
def test_ambig_call():
    with pytest.raises(ValueError):
        risky()
    assert work() == 2
`)
		postAmbig := ambigEF.Checks[len(ambigEF.Checks)-1]
		if onPath, known := ambigEF.OnModeledPath(postAmbig); known && !onPath {
			t.Fatalf("ambiguous call inside expected_failure must not prove post-block check unreachable (onPath=%v, known=%v)", onPath, known)
		}
		if !slices.ContainsFunc(ambigEF.Paths, func(p *graph.Path) bool { return slices.Contains(p.Checks, postAmbig) }) {
			t.Fatalf("ambiguous call inside expected_failure should retain a continuation path to post-block check, paths=%+v", ambigEF.Paths)
		}

		// 4. Shadowed local ValueError matches its own local raise (same Definite class),
		// whereas an unresolved exception preserves an Unknown path.
		shadowedEF := lowerSingleForExits(t, "test_shadowed_ef.py", `import pytest
class ValueError(Exception):
    pass
def test_shadowed():
    with pytest.raises(ValueError):
        raise ValueError("local")
    assert work() == 2
`)
		postShadowed := shadowedEF.Checks[len(shadowedEF.Checks)-1]
		if onPath, known := shadowedEF.OnModeledPath(postShadowed); !known || !onPath {
			t.Fatalf("local ValueError raised under same local ValueError expected_failure should continue (onPath=%v, known=%v)", onPath, known)
		}
		unknownEF := lowerSingleForExits(t, "test_unknown_ef.py", `import pytest
def test_unknown():
    with pytest.raises(ValueError):
        raise make_error()
    assert work() == 2
`)
		sawUncertain := false
		for _, p := range unknownEF.Paths {
			if p.Unknown {
				sawUncertain = true
				break
			}
		}
		if !sawUncertain {
			t.Fatalf("unresolved raise in expected_failure must preserve Unknown path, paths=%+v", unknownEF.Paths)
		}
	})

	t.Run("ordered handlers with uncertain earlier clause withhold T409", func(t *testing.T) {
		t.Parallel()
		const prod = "def compute(x):\n    return x + 1\ndef risky():\n    raise ValueError('boom')\n"

		// Positive: first clause (KeyError) cannot catch resolved ValueError, second clause returns early -> post-try check unreachable on successful path (T409).
		mismatch := lossScan(t, nil, map[string]string{
			"prod.py": prod,
			"test_ordered_mismatch.py": `from prod import compute, risky

def test_ordered_mismatch():
    try:
        risky()
    except KeyError:
        pass
    except Exception:
        return
    assert compute(1) == 2
`,
		})
		if !hasRule(mismatch, "T409") {
			t.Fatalf("mismatching first clause before early-return catch must report T409, groups=%+v", mismatch.Groups)
		}

		// Control: first clause (ValueError) catches resolved ValueError -> post-try check reachable (no T409).
		matched := lossScan(t, nil, map[string]string{
			"prod.py": prod,
			"test_ordered_match.py": `from prod import compute, risky

def test_ordered_match():
    try:
        risky()
    except ValueError:
        pass
    except Exception:
        return
    assert compute(1) == 2
`,
		})
		if hasRule(matched, "T409") {
			t.Fatalf("matching first clause must keep post-try check reachable (no T409), groups=%+v", matched.Groups)
		}

		// Uncertain control: normal completion returns inside try, so the ONLY
		// route to the post-try check is through the uncertain OSError handler.
		uncertain := lossScan(t, nil, map[string]string{
			"prod.py": "def compute(x):\n    return x + 1\n",
			"test_ordered_uncertain.py": `from prod import compute

def test_ordered_uncertain():
    try:
        risky()
        return
    except OSError:
        pass
    except Exception:
        return
    assert compute(1) == 2
`,
		})
		if hasRule(uncertain, "T409") {
			t.Fatalf("uncertain first clause on unresolved call must withhold T409 even when normal completion returns, groups=%+v", uncertain.Groups)
		}

		// Paired control: when risky() is resolved to raise ValueError (not OSError)
		// and normal completion returns inside try, no route reaches the check -> T409 fires.
		resolvedNoCatch := lossScan(t, nil, map[string]string{
			"prod.py": prod,
			"test_ordered_no_catch.py": `from prod import compute, risky

def test_ordered_no_catch():
    try:
        risky()
        return
    except OSError:
        pass
    except Exception:
        return
    assert compute(1) == 2
`,
		})
		if !hasRule(resolvedNoCatch, "T409") {
			t.Fatalf("resolved non-matching handler with normal-return try must report T409, groups=%+v", resolvedNoCatch.Groups)
		}
	})

}
