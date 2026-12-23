package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
)

func lowerSingleForExits(t *testing.T, path, src string) *graph.Test {
	t.Helper()
	endIfWaiting(t, map[string]string{path: src})
	idx := index.New(nil, nil)
	if err := idx.Add(path, []byte(src)); err != nil {
		t.Fatalf("add %s: %v", path, err)
	}
	tests := idx.Open().Tests(path)
	if len(tests) != 1 {
		t.Fatalf("%s: expected 1 test, got %d", path, len(tests))
	}
	return tests[0]
}

func TestGraphExitsAndCatchesRepairs(t *testing.T) {
	t.Run("return inside try forks at throwing call without leaking later check", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"prod.js": "export function compute(x) { return x + 1; }\nexport function risky() { throw new Error('boom'); }\n",
			"a.test.js": `import { compute, risky } from './prod';
test('try return', () => {
  try {
    risky();
    return;
  } catch (e) {}
  expect(compute(1)).toBe(2);
});
`,
		})
		if hasRule(r, "T409") || hasRule(r, "T702") {
			t.Fatalf("expected no T409/T702 when risky() may throw into catch, got groups=%+v", r.Groups)
		}

		// 401 #1: risky(); check(); return -> exceptional path into catch MUST NOT include check().
		gt := lowerSingleForExits(t, "mid.test.js", `test('try mid check', () => {
  try {
    risky();
    expect(mid()).toBe(1);
    return;
  } catch (e) {}
  expect(after()).toBe(2);
});
`)
		if len(gt.Checks) != 2 {
			t.Fatalf("expected 2 checks, got %d", len(gt.Checks))
		}
		midCheck, afterCheck := gt.Checks[0], gt.Checks[1]
		sawHandlerWithoutMid := false
		for _, p := range gt.Paths {
			if slices.Contains(p.Checks, afterCheck) && !slices.Contains(p.Checks, midCheck) {
				sawHandlerWithoutMid = true
			}
		}
		if !sawHandlerWithoutMid {
			t.Fatalf("expected an exceptional path reaching afterCheck without midCheck, paths=%+v", gt.Paths)
		}
	})

	t.Run("return inside try with rethrowing catch still reports T409", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"prod.js": "export function compute(x) { return x + 1; }\nexport function risky() { throw new Error('boom'); }\n",
			"a.test.js": `import { compute, risky } from './prod';
test('try return rethrow', () => {
  try {
    risky();
    return;
  } catch (e) {
    throw e;
  }
  expect(compute(1)).toBe(2);
});
`,
		})
		if !hasRule(r, "T409") {
			t.Fatalf("expected T409 when catch rethrows, got groups=%+v", r.Groups)
		}
	})

	t.Run("java return inside try throwing helper vs empty non-throwing control", func(t *testing.T) {
		throwing := lossScan(t, nil, map[string]string{
			"Prod.java": `public class Prod {
  public static int compute(int x) { return x + 1; }
  public static void risky() { throw new RuntimeException("boom"); }
}
`,
			"TryReturnTest.java": `import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
class TryReturnTest {
  @Test void reachable() {
    try {
      Prod.risky();
      return;
    } catch (Throwable e) {}
    assertEquals(2, Prod.compute(1));
  }
}
`,
		})
		if hasRule(throwing, "T409") || hasRule(throwing, "T702") {
			t.Fatalf("java throwing helper: expected no T409/T702, got groups=%+v", throwing.Groups)
		}

		noop := lossScan(t, nil, map[string]string{
			"Prod.java": `public class Prod {
  public static int compute(int x) { return x + 1; }
  public static void noop() {}
}
`,
			"TryReturnNoopTest.java": `import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
class TryReturnNoopTest {
  @Test void unreachable() {
    try {
      Prod.noop();
      return;
    } catch (Throwable e) {}
    assertEquals(2, Prod.compute(1));
  }
}
`,
		})
		if !hasRule(noop, "T409") {
			t.Fatalf("java non-throwing noop control: expected T409, got groups=%+v", noop.Groups)
		}
	})

	t.Run("custom exception under except Exception preserves unknown instead of false T702", func(t *testing.T) {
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
		if hasRule(r, "T702") || hasRule(r, "T409") || hasRule(r, "T624") {
			t.Fatalf("custom exception under except Exception: expected no T702/T409/T624, got groups=%+v", r.Groups)
		}
	})

	t.Run("throwing fail inside catch-all vs rethrown control", func(t *testing.T) {
		caught := lossScan(t, nil, map[string]string{
			"Prod.java": "public class Prod { public static int compute(int x) { return x + 1; } public static void run() {} }\n",
			"FailCatchTest.java": `import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.fail;
class FailCatchTest {
  @Test void caughtFail() {
    try {
      Prod.run();
      fail("boom");
    } catch (Throwable t) {}
    assertEquals(2, Prod.compute(1));
  }
}
`,
		})
		if hasRule(caught, "T702") || hasRule(caught, "T409") {
			t.Fatalf("junit fail caught by Throwable: expected no T702/T409, got groups=%+v", caught.Groups)
		}

		// Rethrown fail makes subsequent check idle.
		gt := lowerSingleForExits(t, "FailRethrowTest.java", `import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.fail;
class FailRethrowTest {
  @Test void rethrownFail() {
    try {
      fail("boom");
    } catch (Throwable t) {
      throw t;
    }
    assertEquals(2, 2);
  }
}
`)
		if len(gt.Checks) != 1 || !gt.IsIdle(gt.Checks[0]) {
			t.Fatalf("junit fail rethrown by Throwable: expected check to be idle, checks=%d", len(gt.Checks))
		}
	})

	t.Run("multiple catch clauses are ordered and uncertain earlier catch keeps later handler uncertain", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"Prod.java": "public class Prod { public static int compute(int x) { return x + 1; } public static void risky() { throw new RuntimeException(); } }\n",
			"MultiCatchTest.java": `import java.io.IOException;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
class MultiCatchTest {
  @Test void twoClauses() {
    try {
      Prod.risky();
    } catch (IOException e) {
      int x = 1;
    } catch (RuntimeException e) {
      throw e;
    }
    assertEquals(2, Prod.compute(1));
  }
}
`,
		})
		if hasRule(r, "T409") || hasRule(r, "T702") {
			t.Fatalf("multi-catch: expected no T409/T702, got groups=%+v", r.Groups)
		}

		// 401 #1: uncertain earlier catch followed by definite Throwable must NOT produce a proven non-unknown feasible path.
		gt := lowerSingleForExits(t, "OrderedCatchTest.java", `import java.io.IOException;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
class OrderedCatchTest {
  @Test void laterCatchAfterNarrow() {
    try {
      assertEquals(1, 2);
    } catch (IOException e) {
      return;
    } catch (Throwable t) {}
  }
}
`)
		for _, p := range gt.Paths {
			if p.HasCaughtFailure() && !p.Unknown {
				t.Fatalf("uncertain earlier catch followed by Throwable must keep Unknown=true on caught path")
			}
		}
	})

	t.Run("expected_failure matches only compatible throws and detached failures do not invalidate parent", func(t *testing.T) {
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
		if hasRule(ef, "T409") || hasRule(ef, "T702") {
			t.Fatalf("post-expected_failure matching raise: expected no T409/T702, got groups=%+v", ef.Groups)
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

		// 401 #2: an exception from outside under pytest.raises(ValueError) preserves uncertainty.
		uncertain := lowerSingleForExits(t, "test_ef_custom.py", `import pytest
from elsewhere import MyErr
def test_custom():
    with pytest.raises(ValueError):
        raise MyErr("x")
    assert compute(1) == 2
`)
		hasUnknownPath := false
		for _, p := range uncertain.Paths {
			if p.Unknown {
				hasUnknownPath = true
			}
		}
		if !hasUnknownPath {
			t.Fatalf("exception from outside under pytest.raises(ValueError): expected unknown path, paths=%+v", uncertain.Paths)
		}

		// 401 #2: detached callback return or assertion failure must not invalidate parent route.
		detached := lowerSingleForExits(t, "detached.test.js", `test('detached fail isolated', () => {
  setTimeout(() => { expect(false).toBe(true); return; }, 10);
  expect(compute(1)).toBe(2);
});
`)
		if len(detached.Paths) == 0 || !detached.IsPathSuccessful(detached.Paths[0]) {
			t.Fatalf("detached callback failure must not invalidate parent route, paths=%+v", detached.Paths)
		}
	})

	t.Run("language-owned truthiness in guardValue: ruby 0/empty truthy, php '0' falsy", func(t *testing.T) {
		rb := lowerSingleForExits(t, "truthy_test.rb", `require 'minitest/autorun'
class TruthyTest < Minitest::Test
  def test_zero_and_empty_truthy
    flag = 0
    return unless flag
    s = ""
    return unless s
    assert_equal 2, work
  end
end
`)
		if len(rb.Checks) != 1 || rb.IsIdle(rb.Checks[0]) {
			t.Fatalf("ruby 0 and empty string must be truthy so check is reachable, checks=%d", len(rb.Checks))
		}

		rbFalse := lowerSingleForExits(t, "falsy_test.rb", `require 'minitest/autorun'
class FalsyTest < Minitest::Test
  def test_false_exits
    flag = false
    return unless flag
    assert_equal 2, work
  end
end
`)
		if len(rbFalse.Checks) != 1 || !rbFalse.IsIdle(rbFalse.Checks[0]) {
			t.Fatalf("ruby false control: expected check to be idle")
		}

		rbNil := lowerSingleForExits(t, "nil_test.rb", `require 'minitest/autorun'
class NilTest < Minitest::Test
  def test_nil_exits
    flag = nil
    return unless flag
    assert_equal 2, work
  end
end
`)
		if len(rbNil.Checks) != 1 || !rbNil.IsIdle(rbNil.Checks[0]) {
			t.Fatalf("ruby nil control: expected check to be idle")
		}

		// 401 #4: PHP "0" is falsy.
		phpZero := lowerSingleForExits(t, "PhpZeroTest.php", `<?php
use PHPUnit\Framework\TestCase;
class PhpZeroTest extends TestCase {
  public function testZeroStringIsFalsy(): void {
    $s = "0";
    if (!$s) {
      return;
    }
    $this->assertEquals(2, work());
  }
}
`)
		if len(phpZero.Checks) != 1 || !phpZero.IsIdle(phpZero.Checks[0]) {
			t.Fatalf("php '0' string must be falsy so check after if (!$s) return is idle")
		}
	})

	t.Run("T624 unittest.mock, ruby ::Exception vs unqualified, and recording C++ controls", func(t *testing.T) {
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

		rbRoot := lossScan(t, nil, map[string]string{
			"swallow_test.rb": `require 'minitest/autorun'
class SwallowTest < Minitest::Test
  def test_rescue_root_exception
    begin
      assert_equal 1, 2
    rescue ::Exception
    end
  end
end
`,
		})
		if !hasRule(rbRoot, "T624") {
			t.Fatalf("ruby rescue ::Exception: expected T624, got groups=%+v", rbRoot.Groups)
		}

		catch2Ctrl := lossScan(t, nil, map[string]string{
			"catch2_test.cpp": `#include <catch2/catch_test_macros.hpp>
TEST_CASE("catch2 require records failure") {
  try {
    REQUIRE(1 == 2);
  } catch (...) {}
}
`,
		})
		if hasRule(catch2Ctrl, "T624") {
			t.Fatalf("catch2 REQUIRE recording control: expected no T624, got groups=%+v", catch2Ctrl.Groups)
		}

		doctestCtrl := lossScan(t, nil, map[string]string{
			"doctest_test.cpp": `#include <doctest/doctest.h>
TEST_CASE("doctest require records failure") {
  try {
    REQUIRE(1 == 2);
  } catch (...) {}
}
`,
		})
		if hasRule(doctestCtrl, "T624") {
			t.Fatalf("doctest REQUIRE recording control: expected no T624, got groups=%+v", doctestCtrl.Groups)
		}
	})

	t.Run("T638 ignores dead and uninvoked length checks after routes are built", func(t *testing.T) {
		deadLen := lossScan(t, nil, map[string]string{
			"prod.py": "def collect(x):\n    return [x, x + 1]\n",
			"test_zip.py": `from prod import collect
def test_dead_len():
    items = collect(1)
    for got, want in zip(items, [1, 2]):
        assert got == want
    return
    assert len(items) == 2
`,
		})
		if !hasRule(deadLen, "T638") {
			t.Fatalf("T638 dead length check: expected T638, got groups=%+v", deadLen.Groups)
		}

		uninvokedLen := lossScan(t, nil, map[string]string{
			"prod.py": "def collect(x):\n    return [x, x + 1]\n",
			"test_zip.py": `from prod import collect
def test_uninvoked_len():
    items = collect(1)
    def unused():
        assert len(items) == 2
    for got, want in zip(items, [1, 2]):
        assert got == want
`,
		})
		if !hasRule(uninvokedLen, "T638") {
			t.Fatalf("T638 uninvoked length check: expected T638, got groups=%+v", uninvokedLen.Groups)
		}

		liveLen := lossScan(t, nil, map[string]string{
			"prod.py": "def collect(x):\n    return [x, x + 1]\n",
			"test_zip.py": `from prod import collect
def test_live_len():
    items = collect(1)
    assert len(items) == 2
    for got, want in zip(items, [1, 2]):
        assert got == want
`,
		})
		if hasRule(liveLen, "T638") {
			t.Fatalf("T638 live length guard control: expected no T638, got groups=%+v", liveLen.Groups)
		}
	})

	t.Run("explicit conditional failure guards, swallowed/return controls, and previously dropped blocks", func(t *testing.T) {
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
			{
				name: "js do while",
				files: map[string]string{
					"prod.js": "export function compute(x) { return x + 1; }\n",
					"do_while.test.js": `import { compute } from './prod';
test('do while', () => {
  do {
    expect(compute(1)).toBe(2);
  } while (false);
});
`,
				},
			},
			{
				name: "js labeled statement",
				files: map[string]string{
					"prod.js": "export function compute(x) { return x + 1; }\n",
					"label.test.js": `import { compute } from './prod';
test('labeled', () => {
  outer: {
    expect(compute(1)).toBe(2);
  }
});
`,
				},
			},
			{
				name: "ts return promise.then",
				files: map[string]string{
					"prod.ts": "export async function load(x: number) { return x + 1; }\n",
					"ret_then.test.ts": `import { load } from './prod';
test('ret then', () => {
  return load(1).then(v => { expect(v).toBe(2); });
});
`,
				},
			},
		}
		for _, tc := range clears {
			t.Run(tc.name, func(t *testing.T) {
				r := lossScan(t, nil, tc.files)
				if hasRule(r, "T702") {
					t.Fatalf("%s: expected no T702, got groups=%+v", tc.name, r.Groups)
				}
			})
		}

		// 401 #3 controls: swallowed conditional raise and return-before-fail must NOT promote guard to an independent check.
		for raised, want := range map[string]bool{
			"AssertionError":          true,
			"AssertionError(\"bad\")": true,
			// What this gives may be no failure that the handler takes.
			"make_error()": false,
		} {
			swallowed := lossScan(t, nil, map[string]string{
				"prod.py": "def compute(x):\n    return x + 1\n",
				"test_swallowed_guard.py": `from away import make_error
from prod import compute
def test_swallowed():
    val = compute(1)
    try:
        if val != 2:
            raise ` + raised + `
    except Exception:
        pass
`,
			})
			if got := hasRule(swallowed, "T702"); got != want {
				t.Fatalf("swallowed raise %s: must NOT promote guard to independent check: T702 = %v, want %v", raised, got, want)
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
		if !hasRule(retBeforeFail, "T702") {
			t.Fatalf("return before fail: must NOT promote guard to independent check (expected T702), got groups=%+v", retBeforeFail.Groups)
		}

		// Local callback/component throwing on a condition must NOT be promoted into an uninvoked check (T409).
		callbackThrow := lossScan(t, nil, map[string]string{
			"prod.ts": "export function runWith(fn: (n: number) => number) { return fn(1); }\n",
			"cb_throw.test.ts": `import { runWith } from './prod';
test('callback throw guard', () => {
  const transform = (n: number) => {
    if (n === 0) throw new Error('zero');
    return n + 1;
  };
  expect(runWith(transform)).toBe(2);
});
`,
		})
		if hasRule(callbackThrow, "T409") {
			t.Fatalf("callback conditional throw must NOT trigger false T409, got groups=%+v", callbackThrow.Groups)
		}
	})

	t.Run("403 unified call_throw probes: nonthrowing call, no-return mid check, unmatched finally+outer, missing/shadowed expected_failure", func(t *testing.T) {
		// 1a. Nonthrowing call followed by handler-only check: handler must NOT run.
		nonThrow := lowerSingleForExits(t, "NoThrowHandlerTest.java", `import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
class NoThrowHandlerTest {
  static void noop() {}
  @Test void handlerUnreached() {
    try {
      noop();
    } catch (Throwable t) {
      assertEquals(1, 2);
    }
  }
}
`)
		if len(nonThrow.Checks) != 1 {
			t.Fatalf("expected 1 check, got %d", len(nonThrow.Checks))
		}
		if onPath, known := nonThrow.OnModeledPath(nonThrow.Checks[0]); !known || onPath {
			t.Fatalf("nonthrowing call must not enter handler-only check (onPath=%v, known=%v)", onPath, known)
		}

		// 1b. Potentially throwing call followed by later check WITHOUT return: handler path must NOT include mid check.
		noRetMid := lowerSingleForExits(t, "no_ret_mid.test.js", `test('no return mid check', () => {
  try {
    risky();
    expect(mid()).toBe(1);
  } catch (e) {
    expect(inHandler()).toBe(2);
  }
});
`)
		if len(noRetMid.Checks) != 2 {
			t.Fatalf("expected 2 checks, got %d", len(noRetMid.Checks))
		}
		midC, handlerC := noRetMid.Checks[0], noRetMid.Checks[1]
		sawHandlerOnly := false
		for _, p := range noRetMid.Paths {
			if slices.Contains(p.Checks, handlerC) && !slices.Contains(p.Checks, midC) {
				sawHandlerOnly = true
			}
		}
		if !sawHandlerOnly {
			t.Fatalf("expected handler path reaching inHandler without mid, paths=%+v", noRetMid.Paths)
		}

		// 2. Unmatched call_throw flows through finally and outer handler.
		nested := lowerSingleForExits(t, "NestedCleanupOuterTest.java", `import java.io.IOException;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
class NestedCleanupOuterTest {
  @Test void flowsThroughFinallyToOuter() {
    try {
      try {
        risky();
      } catch (IOException e) {
      } finally {
        assertEquals(1, 1);
      }
    } catch (Throwable t) {
      assertEquals(2, 2);
    }
  }
}
`)
		if len(nested.Checks) != 2 {
			t.Fatalf("expected 2 checks, got %d", len(nested.Checks))
		}
		cleanC, outerC := nested.Checks[0], nested.Checks[1]
		sawBoth := false
		for _, p := range nested.Paths {
			if slices.Contains(p.Checks, cleanC) && slices.Contains(p.Checks, outerC) {
				sawBoth = true
				break
			}
		}
		if !sawBoth {
			t.Fatalf("unmatched call_throw must run finally cleanup and reach outer handler, paths=%+v", nested.Paths)
		}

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

		// 3b. Ambiguous call inside expected_failure allows continuation.
		ambigEF := lowerSingleForExits(t, "test_ambig_ef.py", `import pytest
def test_ambig_call():
    with pytest.raises(ValueError):
        risky()
    assert work() == 2
`)
		postAmbig := ambigEF.Checks[len(ambigEF.Checks)-1]
		if onPath, known := ambigEF.OnModeledPath(postAmbig); !known || !onPath {
			t.Fatalf("ambiguous call inside expected_failure should allow continuation (onPath=%v, known=%v)", onPath, known)
		}

		// 4. Shadowed local ValueError must preserve uncertainty rather than applying builtin match.
		shadowedEF := lowerSingleForExits(t, "test_shadowed_ef.py", `import pytest
class ValueError(Exception):
    pass
def test_shadowed():
    with pytest.raises(ValueError):
        raise ValueError("local")
    assert work() == 2
`)
		sawUncertain := false
		for _, p := range shadowedEF.Paths {
			if p.Unknown {
				sawUncertain = true
				break
			}
		}
		if !sawUncertain {
			t.Fatalf("shadowed local ValueError in expected_failure must preserve Unknown path, paths=%+v", shadowedEF.Paths)
		}
	})

	t.Run("417 distinct call-failure prefixes with and without intermediate check plus path-budget bound", func(t *testing.T) {
		hasOpName := func(ops []*graph.Operation, name string) bool {
			for _, op := range ops {
				if op != nil && op.Name == name {
					return true
				}
			}
			return false
		}

		// Without check between first() and guarded second(): both prefixes must be distinct.
		noMid := lowerSingleForExits(t, "distinct_no_mid.test.js", `test('distinct prefixes', () => {
  try {
    first();
    if (flag) {
      second();
    }
    expect(after()).toBe(1);
  } catch (e) {
    expect(inHandler()).toBe(2);
  }
});
`)
		if len(noMid.Checks) != 2 {
			t.Fatalf("expected 2 checks, got %d", len(noMid.Checks))
		}
		afterC, handlerC := noMid.Checks[0], noMid.Checks[1]
		sawFirstOnly, sawSecondWithGuard := false, false
		for _, p := range noMid.Paths {
			if !slices.Contains(p.Checks, handlerC) || slices.Contains(p.Checks, afterC) {
				continue
			}
			if hasOpName(p.Operations, "first") && !hasOpName(p.Operations, "second") && p.Guard == nil {
				sawFirstOnly = true
			}
			if hasOpName(p.Operations, "first") && hasOpName(p.Operations, "second") && p.Guard != nil && p.TookThen {
				sawSecondWithGuard = true
			}
		}
		if !sawFirstOnly || !sawSecondWithGuard {
			t.Fatalf("expected both distinct prefixes (firstOnly=%v, secondWithGuard=%v)", sawFirstOnly, sawSecondWithGuard)
		}

		// With check between first() and guarded second(): first prefix excludes between(), second includes it.
		withMid := lowerSingleForExits(t, "distinct_with_mid.test.js", `test('distinct prefixes with mid check', () => {
  try {
    first();
    expect(between()).toBe(1);
    if (flag) {
      second();
    }
  } catch (e) {
    expect(inHandler()).toBe(2);
  }
});
`)
		if len(withMid.Checks) != 2 {
			t.Fatalf("expected 2 checks, got %d", len(withMid.Checks))
		}
		betweenC, h2C := withMid.Checks[0], withMid.Checks[1]
		sawFirstWithoutBetween, sawSecondWithBetween := false, false
		for _, p := range withMid.Paths {
			if !slices.Contains(p.Checks, h2C) {
				continue
			}
			if hasOpName(p.Operations, "first") && !hasOpName(p.Operations, "second") && !slices.Contains(p.Checks, betweenC) {
				sawFirstWithoutBetween = true
			}
			if hasOpName(p.Operations, "first") && hasOpName(p.Operations, "second") && slices.Contains(p.Checks, betweenC) && p.Guard != nil && p.TookThen {
				sawSecondWithBetween = true
			}
		}
		if !sawFirstWithoutBetween || !sawSecondWithBetween {
			t.Fatalf("expected distinct prefixes around between check (firstWithout=%v, secondWith=%v)", sawFirstWithoutBetween, sawSecondWithBetween)
		}

		// Bound case: exhausting walker path slots inside try reports conservative path budget uncertainty.
		bounded := lowerSingleForExits(t, "bounded_try.test.js", `test('bounded try', () => {
  try { a1(); a2(); } catch (e) {}
  try { b1(); b2(); } catch (e) {}
  try { c1(); c2(); } catch (e) {}
  try { d1(); d2(); } catch (e) {}
  try { e1(); e2(); } catch (e) {}
  try { f1(); f2(); } catch (e) {}
  try { g1(); g2(); } catch (e) {}
  try { h1(); h2(); } catch (e) {}
  try { i1(); i2(); } catch (e) {}
  expect(done()).toBe(1);
});
`)
		if !bounded.Incomplete() || !slices.Contains(bounded.Reasons, "path budget") {
			t.Fatalf("expected path budget uncertainty when try call_throw branches exceed slots, incomplete=%v reasons=%v", bounded.Incomplete(), bounded.Reasons)
		}

		// Consecutive calls with nothing observable between them share one throwing path.
		sequence := lowerSingleForExits(t, "call_sequence.test.js", `test('call sequence', () => {
  try { a(); b(); c(); d(); e(); f(); g(); h(); i(); } catch (e) {}
  expect(done()).toBe(1);
});
`)
		if len(sequence.Paths) != 2 || slices.Contains(sequence.Reasons, "path budget") {
			t.Fatalf("expected one returning and one throwing path, got %d reasons=%v", len(sequence.Paths), sequence.Reasons)
		}
	})
}
