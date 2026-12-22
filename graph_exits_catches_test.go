package main

import (
	"testing"
)

func TestGraphExitsAndCatchesRepairs(t *testing.T) {
	t.Run("return inside try with throwing call preserves post-try check", func(t *testing.T) {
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
    } catch (RuntimeException e) {}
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
    } catch (Exception e) {}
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

	t.Run("throwing fail inside catch-all vs rethrown and uncaught controls", func(t *testing.T) {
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

		rethrown := lossScan(t, nil, map[string]string{
			"Prod.java": "public class Prod { public static int compute(int x) { return x + 1; } }\n",
			"FailRethrowTest.java": `import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.fail;
class FailRethrowTest {
  @Test void rethrownFail() {
    try {
      fail("boom");
    } catch (Throwable t) {
      throw t;
    }
    assertEquals(2, Prod.compute(1));
  }
}
`,
		})
		if !hasRule(rethrown, "T409") {
			t.Fatalf("junit fail rethrown by Throwable: expected T409, got groups=%+v", rethrown.Groups)
		}
	})

	t.Run("multiple catch clauses are exclusive branches not concatenated", func(t *testing.T) {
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

		ordered := lossScan(t, nil, map[string]string{
			"OrderedCatchTest.java": `import java.io.IOException;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
class OrderedCatchTest {
  @Test void laterCatchSwallowsAssertion() {
    try {
      assertEquals(1, 2);
    } catch (IOException e) {
      return;
    } catch (Throwable t) {}
  }
}
`,
		})
		if !hasRule(ordered, "T624") {
			t.Fatalf("multi-catch ordered: expected T624 when Throwable swallows assertion, got groups=%+v", ordered.Groups)
		}
	})

	t.Run("expected_failure and detached regions do not leak exits into main route", func(t *testing.T) {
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
			t.Fatalf("post-expected_failure check: expected no T409/T702, got groups=%+v", ef.Groups)
		}

		efWeak := lossScan(t, nil, map[string]string{
			"test_ef_weak.py": `import pytest
def test_after_raises_weak():
    with pytest.raises(ValueError):
        raise ValueError("boom")
    assert 1 == 1
`,
		})
		if !hasRule(efWeak, "T404") {
			t.Fatalf("post-expected_failure weak check: expected T404 (not suppressed), got groups=%+v", efWeak.Groups)
		}

		detached := lossScan(t, nil, map[string]string{
			"prod.js": "export function compute(x) { return x + 1; }\n",
			"detached.test.js": `import { compute } from './prod';
test('detached return does not exit test', () => {
  setTimeout(() => { return; }, 10);
  expect(compute(1)).toBe(2);
});
`,
		})
		if hasRule(detached, "T409") || hasRule(detached, "T702") {
			t.Fatalf("detached callback return: expected no T409/T702, got groups=%+v", detached.Groups)
		}
	})

	t.Run("ruby truthiness treats 0 and empty string as truthy and false/nil as falsy", func(t *testing.T) {
		zero := lossScan(t, nil, map[string]string{
			"prod.rb": "def compute(x)\n  x + 1\nend\n",
			"truthy_test.rb": `require 'minitest/autorun'
require_relative 'prod'
class TruthyTest < Minitest::Test
  def test_zero_is_truthy
    flag = 0
    return unless flag
    assert_equal 2, compute(1)
  end
  def test_empty_str_is_truthy
    s = ""
    return unless s
    assert_equal 2, compute(1)
  end
end
`,
		})
		if hasRule(zero, "T409") || hasRule(zero, "T702") {
			t.Fatalf("ruby 0 and empty string are truthy: expected no T409/T702, got groups=%+v", zero.Groups)
		}

		falsy := lossScan(t, nil, map[string]string{
			"prod.rb": "def compute(x)\n  x + 1\nend\n",
			"falsy_test.rb": `require 'minitest/autorun'
require_relative 'prod'
class FalsyTest < Minitest::Test
  def test_false_exits
    flag = false
    return unless flag
    assert_equal 2, compute(1)
  end
end
`,
		})
		if !hasRule(falsy, "T409") {
			t.Fatalf("ruby false control: expected T409, got groups=%+v", falsy.Groups)
		}

		nilCase := lossScan(t, nil, map[string]string{
			"prod.rb": "def compute(x)\n  x + 1\nend\n",
			"nil_test.rb": `require 'minitest/autorun'
require_relative 'prod'
class NilTest < Minitest::Test
  def test_nil_exits
    flag = nil
    return unless flag
    assert_equal 2, compute(1)
  end
end
`,
		})
		if !hasRule(nilCase, "T409") {
			t.Fatalf("ruby nil control: expected T409, got groups=%+v", nilCase.Groups)
		}
	})

	t.Run("T624 unittest.mock, ruby rescue Exception, and recording C++ controls", func(t *testing.T) {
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

		rbSwallow := lossScan(t, nil, map[string]string{
			"swallow_test.rb": `require 'minitest/autorun'
class SwallowTest < Minitest::Test
  def test_rescue_exception
    begin
      assert_equal 1, 2
    rescue Exception
    end
  end
end
`,
		})
		if !hasRule(rbSwallow, "T624") {
			t.Fatalf("ruby rescue Exception: expected T624, got groups=%+v", rbSwallow.Groups)
		}

		rbShadowed := lossScan(t, nil, map[string]string{
			"shadow_test.rb": `require 'minitest/autorun'
class Exception < StandardError; end
class ShadowTest < Minitest::Test
  def test_shadowed_exception
    begin
      assert_equal 1, 2
    rescue Exception
    end
  end
end
`,
		})
		if hasRule(rbShadowed, "T624") {
			t.Fatalf("ruby shadowed Exception control: expected no T624, got groups=%+v", rbShadowed.Groups)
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
    if False:
        assert len(items) == 2
    for got, want in zip(items, [1, 2]):
        assert got == want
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

	t.Run("explicit conditional failure exits and previously dropped blocks clear T702", func(t *testing.T) {
		cases := []struct {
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
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				r := lossScan(t, nil, tc.files)
				if hasRule(r, "T702") {
					t.Fatalf("%s: expected no T702, got groups=%+v", tc.name, r.Groups)
				}
			})
		}
	})
}
