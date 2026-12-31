package core

import "testing"

func TestT410ErrorHandlerPython(t *testing.T) {
	// Positive: except checks e, nothing else checks, no call after try.
	pos := scanLang(t, "test_a.py", `
def test_bad():
	try:
		ext_call()
	except ValueError as e:
		assert "boom" in str(e)
`, WebConfig{})
	if got := countRule(pos, "T410"); got != 1 {
		t.Fatalf("expected 1 T410 finding in python test, got %d: %+v", got, pos.Findings)
	}

	// Positive: `return` in a handler is not a failure, so the handler still reports.
	ret := scanLang(t, "test_ret.py", `
def test_ret():
	try:
		ext_call()
	except ValueError as e:
		assert "boom" in str(e)
		return
`, WebConfig{})
	if got := countRule(ret, "T410"); got != 1 {
		t.Fatalf("expected 1 T410 finding when handler only returns, got %d: %+v", got, ret.Findings)
	}

	// Positive: multiple handlers in the same test each get a finding.
	multi := scanLang(t, "test_m.py", `
def test_multi():
	try:
		ext_call()
	except ValueError as e:
		assert "a" in str(e)
	except KeyError as k:
		assert "b" in str(k)
`, WebConfig{})
	if got := countRule(multi, "T410"); got != 2 {
		t.Fatalf("expected 2 T410 findings for 2 handlers, got %d: %+v", got, multi.Findings)
	}

	// Positive: try nested in outer try whose finally only assigns.
	finAssign := scanLang(t, "test_fin_assign.py", `
def test_fin_assign():
	try:
		try:
			ext_call()
		except ValueError as e:
			assert "boom" in str(e)
	finally:
		cleaned = True
`, WebConfig{})
	if got := countRule(finAssign, "T410"); got != 1 {
		t.Fatalf("expected 1 T410 finding when outer finally only assigns, got %d: %+v", got, finAssign.Findings)
	}

	// Controls: raise in handler, else clause, negative message check, call after try,
	// same-file helper in try, nested function, other check outside handler,
	// hypothesis @given, while True, bare/negative error checks.
	quiet := scanLang(t, "test_q.py", `
import pytest
import unittest
from hypothesis import given, strategies as st

def local_helper():
	pass

@pytest.mark.xfail
def test_xfail():
	try:
		ext_call()
	except ValueError as e:
		assert "boom" in str(e)

def test_other_assert_lib():
	m.assert_called_once()
	try:
		ext_call()
	except ValueError as e:
		assert "boom" in str(e)

@given(st.text())
def test_hypothesis_given(s):
	try:
		ext_call(s)
	except ValueError as e:
		assert "boom" in str(e)

def test_while_true():
	while True:
		try:
			ext_call()
		except ValueError as e:
			assert "boom" in str(e)
			break

def test_pytest_fail():
	try:
		ext_call()
	except ValueError as e:
		pytest.fail(f"unexpected: {e}")

def test_pytest_raises_call_form():
	pytest.raises(TypeError, ext_call, x="bad")
	try:
		ext_call()
	except ValueError as e:
		assert "boom" in str(e)

def test_pytest_warns_call_form():
	pytest.warns(UserWarning, ext_call)
	try:
		ext_call()
	except ValueError as e:
		assert "boom" in str(e)

def test_pytest_fail_in_try():
	try:
		ext_call()
		pytest.fail("expected error")
	except ValueError as e:
		assert "boom" in str(e)

def test_assert_not_equal():
	try:
		ext_call()
	except ValueError as e:
		self.assertNotEqual(str(e), "other")

def test_bare_assert():
	try:
		ext_call()
	except ValueError as e:
		assert e

def test_assert_is_none():
	try:
		ext_call()
	except ValueError as e:
		assert e is None

def test_assert_not_e():
	try:
		ext_call()
	except ValueError as e:
		assert not e

class MyTest(unittest.TestCase):
	@unittest.expectedFailure
	def test_expected_failure(self):
		try:
			ext_call()
		except ValueError as e:
			assert "boom" in str(e)

	def test_unittest_fail(self):
		try:
			ext_call()
		except ValueError as e:
			self.fail(f"unexpected: {e}")

	def test_unittest_none(self):
		try:
			ext_call()
		except ValueError as e:
			self.assertIsNone(e)

	def test_unittest_false(self):
		try:
			ext_call()
		except ValueError as e:
			self.assertFalse(e)

	def test_unittest_true_msg(self):
		try:
			ext_call()
		except ValueError as e:
			self.assertTrue(False, f"{e}")

def test_raises():
	try:
		ext_call()
	except ValueError as e:
		assert "boom" in str(e)
		raise

def test_else():
	try:
		ext_call()
	except ValueError as e:
		assert "boom" in str(e)
	else:
		assert False

def test_neg_only():
	try:
		ext_call()
	except ValueError as e:
		assert "secret" not in str(e)

def test_msg_only():
	try:
		ext_call()
	except Exception as e:
		assert False, f"should not raise {e}"

def test_finally_call():
	try:
		ext_call()
	except ValueError as e:
		assert "boom" in str(e)
	finally:
		cleanup_check()

def test_try_raises():
	try:
		raise RuntimeError("boom")
	except RuntimeError as e:
		assert "boom" in str(e)

def test_call_after():
	try:
		ext_call()
	except ValueError as e:
		assert "boom" in str(e)
	verify_result()

def test_local_in_try():
	try:
		local_helper()
	except ValueError as e:
		assert "boom" in str(e)

def test_local_before_try():
	local_helper()
	try:
		ext_call()
	except ValueError as e:
		assert "boom" in str(e)

def test_nested():
	def inner():
		try:
			ext_call()
		except ValueError as e:
			assert "boom" in str(e)
	inner()

def test_other_check():
	got = ext_call()
	assert got is not None
	try:
		ext_call2()
	except ValueError as e:
		assert "boom" in str(e)
`, WebConfig{})
	if hasRule(quiet, "T410") {
		t.Fatalf("python quiet controls must not trigger T410: %+v", quiet.Findings)
	}
}

func TestT410ErrorHandlerWeb(t *testing.T) {
	// Positive: catch checks caught error, nothing else checks.
	pos := scanLang(t, "a.test.ts", `
import { expect, test } from "vitest";
test("bad", () => {
	try {
		extCall();
	} catch (e) {
		expect(e.message).toContain("boom");
	}
});
`, WebConfig{HasVitest: true})
	if got := countRule(pos, "T410"); got != 1 {
		t.Fatalf("expected 1 T410 finding in ts test, got %d: %+v", got, pos.Findings)
	}

	// Positive: test.each parameter read as a value (not called) still reports.
	eachPos := scanLang(t, "each.test.ts", `
import { expect, test } from "vitest";
test.each([["a", "bad"]])("x", (input, msg) => {
	try {
		load(input);
	} catch (e) {
		expect(e.message).toBe(msg);
	}
});
`, WebConfig{HasVitest: true})
	if got := countRule(eachPos, "T410"); got != 1 {
		t.Fatalf("expected 1 T410 finding for test.each value param, got %d: %+v", got, eachPos.Findings)
	}

	// Control: .tsx callback parameter called in handler stays quiet.
	tsxQuiet := scanLang(t, "cb.test.tsx", `
import { expect, test } from "vitest";
test("cb tsx", (finish) => {
	try {
		load("x");
	} catch (e) {
		expect(e.message).toBe("bad");
		finish();
	}
});
`, WebConfig{HasVitest: true})
	if hasRule(tsxQuiet, "T410") {
		t.Fatalf("tsx callback-in-handler control must not trigger T410: %+v", tsxQuiet.Findings)
	}

	// Positive: node/chai assert with content check on caught error.
	posAssert := scanLang(t, "b.test.ts", `
import assert from "node:assert";
import { test } from "vitest";
test("bad assert", () => {
	try {
		extCall();
	} catch (e) {
		assert.match(e.message, /boom/);
	}
});
`, WebConfig{HasVitest: true})
	if got := countRule(posAssert, "T410"); got != 1 {
		t.Fatalf("expected 1 T410 finding for assert.match in catch, got %d: %+v", got, posAssert.Findings)
	}

	// Controls: throw in catch, check in try, call after try, negative-only check,
	// while (true), fast-check, non-content assert/expect checks.
	quiet := scanLang(t, "q.test.ts", `
import assert from "node:assert";
import { expect, test } from "vitest";
test("expectAssertions", () => {
	expect.assertions(1);
	try {
		extCall();
	} catch (e) {
		expect(e.message).toContain("boom");
	}
});
test("expectHasAssertions", () => {
	expect.hasAssertions();
	try {
		extCall();
	} catch (e) {
		expect(e.message).toContain("boom");
	}
});
test("tPlan", (t) => {
	t.plan(1);
	try {
		extCall();
	} catch (e) {
		expect(e.message).toContain("boom");
	}
});
test("callbackInHandler", (finish) => {
	try {
		load("x");
	} catch (e) {
		expect(e.message).toBe("bad");
		finish();
	}
});
test("sinonAssert", () => {
	sinon.assert.called(spy);
	try {
		extCall();
	} catch (e) {
		expect(e.message).toContain("boom");
	}
});
test("shouldChain", () => {
	val.should.equal(1);
	try {
		extCall();
	} catch (e) {
		expect(e.message).toContain("boom");
	}
});
test("expectNotToBeNull", () => {
	expect(ready()).not.toBeNull();
	try {
		extCall();
	} catch (e) {
		expect(e.message).toContain("boom");
	}
});
test("expectResolvesToBe", async () => {
	await expect(extCall()).resolves.toBe(1);
	try {
		extCall2();
	} catch (e) {
		expect(e.message).toContain("boom");
	}
});
test("chaiExpectChain", () => {
	expect(val).to.equal(1);
	try {
		extCall();
	} catch (e) {
		expect(e.message).toContain("boom");
	}
});
test("expectRejectsToThrow", async () => {
	await expect(extCall()).rejects.toThrow("boom");
	try {
		extCall2();
	} catch (e) {
		expect(e.message).toContain("boom");
	}
});
test("expectFailInTry", () => {
	try {
		compile();
		expect.fail("Expected an error");
	} catch (e) {
		expect(e.toString()).toContain("bar.svelte");
	}
});
test("expectUnreachableInTry", () => {
	try {
		compile();
		expect.unreachable("Expected an error");
	} catch (e) {
		expect(e.toString()).toContain("bar.svelte");
	}
});
test("doneFailInTry", () => {
	try {
		compile();
		done.fail("Expected an error");
	} catch (e) {
		expect(e.toString()).toContain("bar.svelte");
	}
});
test("bareFailInTry", () => {
	try {
		compile();
		fail("Expected an error");
	} catch (e) {
		expect(e.toString()).toContain("bar.svelte");
	}
});
test("whileTrue", () => {
	while (true) {
		try {
			extCall();
		} catch (e) {
			expect(e.message).toContain("boom");
			break;
		}
	}
});
test("fastCheck", () => {
	fc.assert(fc.property(fc.string(), (s) => {
		try {
			extCall(s);
		} catch (e) {
			expect(e.message).toContain("boom");
		}
	}));
});
test("truthy", () => {
	try {
		extCall();
	} catch (e) {
		expect(e).toBeTruthy();
	}
});
test("assertOkBare", () => {
	try {
		extCall();
	} catch (e) {
		assert.ok(e);
	}
});
test("assertFail", () => {
	try {
		extCall();
	} catch (e) {
		assert.fail(e);
	}
});
test("assertIfError", () => {
	try {
		extCall();
	} catch (e) {
		assert.ifError(e);
	}
});
test("assertIsNull", () => {
	try {
		extCall();
	} catch (e) {
		assert.isNull(e);
	}
});
test("throw", () => {
	try {
		extCall();
	} catch (e) {
		expect(e.message).toContain("boom");
		throw e;
	}
});
test("trycheck", () => {
	try {
		expect(true).toBeFalsy();
	} catch (e) {
		expect(e.message).toContain("boom");
	}
});
test("after", () => {
	try {
		extCall();
	} catch (e) {
		expect(e.message).toContain("boom");
	}
	assertFailed();
});
test("neg", () => {
	try {
		extCall();
	} catch (e) {
		expect(e.message).not.toContain("secret");
	}
});
test("noerr", () => {
	try {
		extCall();
	} catch (e) {
		expect(e).toBeUndefined();
	}
});
test("nullerr", () => {
	try {
		extCall();
	} catch (e) {
		expect(e).toBeNull();
	}
});
test("falsyerr", () => {
	try {
		extCall();
	} catch (e) {
		expect(e).toBeFalsy();
	}
});
`, WebConfig{HasVitest: true})
	if hasRule(quiet, "T410") {
		t.Fatalf("js/ts quiet controls must not trigger T410: %+v", quiet.Findings)
	}

	// Separate file WITHOUT `import assert` so unresolved assert controls are real.
	unresolved := scanLang(t, "u.test.ts", `
import { expect, test } from "vitest";
test("unresolvedAssertFail", () => {
	try {
		shallow();
		assert.fail();
	} catch (e) {
		expect(e.message).toContain("boom");
	}
});
test("unresolvedBareAssert", () => {
	assert(ready());
	try {
		extCall();
	} catch (e) {
		expect(e.message).toContain("boom");
	}
});
`, WebConfig{HasVitest: true})
	if hasRule(unresolved, "T410") {
		t.Fatalf("unresolved assert controls must not trigger T410: %+v", unresolved.Findings)
	}
}

func TestT410ErrorHandlerGo(t *testing.T) {
	// Positive: if err != nil checks err content, nothing else checks.
	pos := scanLang(t, "a_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestBad(t *testing.T) {
	if err := validateVersion(v); err != nil {
		assert.ErrorIs(t, err, wantErr)
	}
}
`, WebConfig{})
	if got := countRule(pos, "T410"); got != 1 {
		t.Fatalf("expected 1 T410 finding in go test, got %d: %+v", got, pos.Findings)
	}

	// Positive: plain Go without testify (inner if checking err with t.Fatalf).
	posStd := scanLang(t, "std_test.go", `package p
import (
	"strings"
	"testing"
)
func TestPlainGo(t *testing.T) {
	if err := doWork(); err != nil {
		if !strings.Contains(err.Error(), "bad") {
			t.Fatalf("unexpected error: %v", err)
		}
	}
}
`, WebConfig{})
	if got := countRule(posStd, "T410"); got != 1 {
		t.Fatalf("expected 1 T410 finding in plain Go test, got %d: %+v", got, posStd.Findings)
	}

	// Positive: t.Run subtest literal.
	posRun := scanLang(t, "run_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestOuter(t *testing.T) {
	t.Run("sub", func(t *testing.T) {
		if err := validateVersion(v); err != nil {
			assert.ErrorIs(t, err, wantErr)
		}
	})
}
`, WebConfig{})
	if got := countRule(posRun, "T410"); got != 1 {
		t.Fatalf("expected 1 T410 finding in t.Run subtest, got %d: %+v", got, posRun.Findings)
	}

	// Controls: plain t.Fatal(err), other check using t before if, else branch,
	// helper with *testing.T, f.Fuzz, unconditional for {}, bare assert.True(t, err).
	quiet := scanLang(t, "q_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func helperWithT(t *testing.T) {
	if err := doWork(); err != nil {
		assert.ErrorIs(t, err, wantErr)
	}
}
func FuzzWork(f *testing.F) {
	f.Fuzz(func(t *testing.T, s string) {
		if err := doWork(s); err != nil {
			assert.ErrorIs(t, err, wantErr)
		}
	})
}
func TestTFailInTest(t *testing.T) {
	t.Fail()
	if err := doWork(); err != nil {
		assert.ErrorIs(t, err, wantErr)
	}
}
func TestForeverLoop(t *testing.T) {
	for {
		if err := doWork(); err != nil {
			assert.ErrorIs(t, err, wantErr)
			break
		}
	}
}
func TestBareTrue(t *testing.T) {
	if err := doWork(); err != nil {
		assert.True(t, err)
	}
}
func TestFatalErr(t *testing.T) {
	if err := doWork(); err != nil {
		t.Fatal(err)
	}
}
func TestFatalfErr(t *testing.T) {
	if err := doWork(); err != nil {
		t.Fatalf("failed: %v", err)
	}
}
func TestNoError(t *testing.T) {
	if err := doWork(); err != nil {
		assert.NoError(t, err)
	}
}
func TestNilError(t *testing.T) {
	if err := doWork(); err != nil {
		assert.Nil(t, err)
	}
}
func TestOtherCheck(t *testing.T) {
	assert.True(t, setup())
	if err := doWork(); err != nil {
		assert.ErrorIs(t, err, wantErr)
	}
}
func TestElse(t *testing.T) {
	if err := doWork(); err != nil {
		assert.ErrorIs(t, err, wantErr)
	} else {
		t.Fatal("expected error")
	}
}
`, WebConfig{})
	if hasRule(quiet, "T410") {
		t.Fatalf("go quiet controls must not trigger T410: %+v", quiet.Findings)
	}
}

func TestT410ErrorHandlerRust(t *testing.T) {
	// Positive: if let Err(e) checks e, nothing else checks.
	pos := scanLang(t, "a.rs", `
#[test]
fn bad() {
	if let Err(e) = f() {
		assert!(e.to_string().contains("boom"));
	}
}
`, WebConfig{})
	if got := countRule(pos, "T410"); got != 1 {
		t.Fatalf("expected 1 T410 finding in rust test, got %d: %+v", got, pos.Findings)
	}

	// Controls: assert!(r.is_err()) before if let, else arm, unwrap on same value,
	// unwrap in if-let scrutinee, loop {}, proptest!, #[quickcheck], bare assert!(e).
	quiet := scanLang(t, "q.rs", `
#[test]
fn loop_forever() {
	loop {
		if let Err(e) = f() {
			assert!(e.to_string().contains("boom"));
			break;
		}
	}
}
#[test]
fn unwrap_in_scrutinee() {
	if let Err(e) = f().unwrap() {
		assert!(e.to_string().contains("boom"));
	}
}
#[test]
fn bare_assert_err() {
	if let Err(e) = f() {
		assert!(e);
	}
}
proptest! {
	#[test]
	fn prop_test() {
		if let Err(e) = f() {
			assert!(e.to_string().contains("boom"));
		}
	}
}
#[quickcheck]
fn qc_test() {
	if let Err(e) = f() {
		assert!(e.to_string().contains("boom"));
	}
}
#[test]
fn is_err_first() {
	let r = f();
	assert!(r.is_err());
	if let Err(e) = r {
		assert!(e.to_string().contains("boom"));
	}
}
#[test]
fn with_else() {
	if let Err(e) = f() {
		assert!(e.to_string().contains("boom"));
	} else {
		panic!("expected error");
	}
}
#[test]
fn msg_only() {
	if let Err(e) = f() {
		assert!(false, "{e}");
	}
}
#[test]
fn panic_only() {
	if let Err(e) = f() {
		panic!("{e}");
	}
}
`, WebConfig{})
	if hasRule(quiet, "T410") {
		t.Fatalf("rust quiet controls must not trigger T410: %+v", quiet.Findings)
	}
}

func TestT410HelperVisibilityAllLanguages(t *testing.T) {
	cases := []struct {
		name      string
		file      string
		src       string
		wantCount int
	}{
		{
			name: "py_nested_in_other_fn_does_not_suppress",
			file: "test_vis.py",
			src: `def other():
    def helper():
        return 1

def test_x():
    try:
        helper()
    except ValueError as e:
        assert "boom" in str(e)
`,
			wantCount: 1,
		},
		{
			name: "py_top_level_helper_suppresses",
			file: "test_vis.py",
			src: `def helper():
    return 1

def test_x():
    try:
        helper()
    except ValueError as e:
        assert "boom" in str(e)
`,
			wantCount: 0,
		},
		{
			name: "py_self_method_stays_quiet",
			file: "test_vis.py",
			src: `class TestCase:
    def helper(self):
        return 1

    def test_x(self):
        try:
            self.helper()
        except ValueError as e:
            assert "boom" in str(e)
`,
			wantCount: 0,
		},
		{
			name: "go_nested_in_other_fn_does_not_suppress",
			file: "vis_test.go",
			src: `package p

import (
	"testing"
	"github.com/stretchr/testify/assert"
)

func other() {
	helper := func() error { return nil }
	_ = helper
}

func TestX(t *testing.T) {
	err := helper()
	if err != nil {
		assert.Equal(t, "boom", err.Error())
	}
}
`,
			wantCount: 1,
		},
		{
			name: "go_top_level_helper_suppresses",
			file: "vis_test.go",
			src: `package p

import (
	"testing"
	"github.com/stretchr/testify/assert"
)

func helper() error { return nil }

func TestX(t *testing.T) {
	err := helper()
	if err != nil {
		assert.Equal(t, "boom", err.Error())
	}
}
`,
			wantCount: 0,
		},
		{
			name: "js_nested_in_other_fn_does_not_suppress",
			file: "vis.test.js",
			src: `import { expect, test } from "vitest";

function other() {
  function helper() { return 1; }
  return helper;
}

test("x", () => {
  try {
    helper();
  } catch (e) {
    expect(e.message).toBe("boom");
  }
});
`,
			wantCount: 1,
		},
		{
			name: "js_describe_helper_suppresses",
			file: "vis.test.js",
			src: `import { describe, expect, test } from "vitest";

describe("s", () => {
  const helper = () => 1;
  test("x", () => {
    try {
      helper();
    } catch (e) {
      expect(e.message).toBe("boom");
    }
  });
});
`,
			wantCount: 0,
		},
		{
			name: "js_this_method_stays_quiet",
			file: "vis.test.js",
			src: `import { expect, test } from "vitest";

test("x", () => {
  try {
    this.helper();
  } catch (e) {
    expect(e.message).toBe("boom");
  }
});
`,
			wantCount: 0,
		},
		{
			name: "rs_nested_in_other_fn_does_not_suppress",
			file: "vis.rs",
			src: `fn other() {
    fn helper() -> Result<(), String> { Ok(()) }
    let _ = helper();
}

#[test]
fn x() {
    if let Err(e) = helper() {
        assert!(e.contains("boom"));
    }
}
`,
			wantCount: 1,
		},
		{
			name: "rs_mod_helper_suppresses",
			file: "vis.rs",
			src: `#[cfg(test)]
mod tests {
    fn helper() -> Result<(), String> { Ok(()) }

    #[test]
    fn x() {
        if let Err(e) = helper() {
            assert!(e.contains("boom"));
        }
    }
}
`,
			wantCount: 0,
		},
		{
			name: "py_if_block_def_suppresses",
			file: "test_vis.py",
			src: `if True:
    def helper():
        return 1

def test_x():
    try:
        helper()
    except ValueError as e:
        assert "boom" in str(e)
`,
			wantCount: 0,
		},
		{
			name: "py_try_except_def_suppresses",
			file: "test_vis.py",
			src: `try:
    from mod import helper
except ImportError:
    def helper():
        return 1

def test_x():
    try:
        helper()
    except ValueError as e:
        assert "boom" in str(e)
`,
			wantCount: 0,
		},
		{
			name: "py_global_assignment_suppresses",
			file: "test_vis.py",
			src: `run = None

def setup():
    global run
    run = lambda: 1

def test_x():
    try:
        run()
    except ValueError as e:
        assert "boom" in str(e)
`,
			wantCount: 0,
		},
		{
			name: "py_nonlocal_assignment_suppresses",
			file: "test_vis.py",
			src: `def outer():
    run = None
    def setup():
        nonlocal run
        run = lambda: 1

def test_x():
    try:
        run()
    except ValueError as e:
        assert "boom" in str(e)
`,
			wantCount: 0,
		},
		{
			name: "js_let_assigned_in_beforeEach_suppresses",
			file: "vis.test.js",
			src: `import { beforeEach, expect, test } from "vitest";

let run;
beforeEach(() => {
  run = () => 1;
});

test("x", () => {
  try {
    run();
  } catch (e) {
    expect(e.message).toBe("boom");
  }
});
`,
			wantCount: 0,
		},
		{
			name: "js_export_function_suppresses",
			file: "vis.test.js",
			src: `import { expect, test } from "vitest";

export function helper() { return 1; }

test("x", () => {
  try {
    helper();
  } catch (e) {
    expect(e.message).toBe("boom");
  }
});
`,
			wantCount: 0,
		},
		{
			name: "js_export_const_arrow_suppresses",
			file: "vis.test.js",
			src: `import { expect, test } from "vitest";

export const helper = () => 1;

test("x", () => {
  try {
    helper();
  } catch (e) {
    expect(e.message).toBe("boom");
  }
});
`,
			wantCount: 0,
		},
		{
			name: "go_pkg_var_assignment_suppresses",
			file: "vis_test.go",
			src: `package p

import (
	"testing"
	"github.com/stretchr/testify/assert"
)

var run func() error

func setup() {
	run = func() error { return nil }
}

func TestX(t *testing.T) {
	err := run()
	if err != nil {
		assert.Equal(t, "boom", err.Error())
	}
}
`,
			wantCount: 0,
		},
		{
			name: "rs_use_helpers_mod_fn_suppresses",
			file: "vis.rs",
			src: `mod helpers {
    pub fn h() -> Result<(), String> { Ok(()) }
}

use helpers::h;

#[test]
fn x() {
    if let Err(e) = h() {
        assert!(e.contains("boom"));
    }
}
`,
			wantCount: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := scanLang(t, tc.file, tc.src, WebConfig{HasVitest: true})
			if got := countRule(res, "T410"); got != tc.wantCount {
				t.Fatalf("T410 findings = %d, want %d (all=%+v)", got, tc.wantCount, res.Findings)
			}
		})
	}
}

func TestT410HandlerAlwaysFailsAllLanguages(t *testing.T) {
	// Go: TestRegisterMany (quiet), early return before t.Errorf (reported), t.Fatal inside if (reported).
	goQuiet := scanAllowFile(t, "fail_quiet_test.go", `package p

import (
	"errors"
	"testing"
	"github.com/stretchr/testify/assert"
)

func TestRegisterMany(t *testing.T) {
	for i := range 10 {
		if err := register(i); err != nil {
			var dup *DuplicateError
			if !errors.As(err, &dup) {
				t.Fatal(err)
			}
			t.Errorf("unexpected duplicate: %v", dup)
		}
	}
}

func TestTB(t *testing.TB) {
	if err := run(); err != nil {
		assert.ErrorIs(t, err, errBoom)
		t.Fatalf("boom: %v", err)
	}
}

func TestTestifyFail(t *testing.T) {
	if err := run(); err != nil {
		assert.ErrorContains(t, err, "boom")
		assert.FailNow(t, "unexpected error")
	}
}

func TestPanic(t *testing.T) {
	if err := run(); err != nil {
		assert.ErrorContains(t, err, "boom")
		panic(err)
	}
}
`)
	if hasRule(goQuiet, "T410") {
		t.Fatalf("go always-failing handlers must be quiet: %+v", goQuiet.Findings)
	}

	goReport := scanAllowFile(t, "fail_report_test.go", `package p

import (
	"errors"
	"io/fs"
	"testing"
	"github.com/stretchr/testify/assert"
)

func TestEarlyReturn(t *testing.T) {
	if err := load("missing"); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		assert.ErrorContains(t, err, "bad")
		t.Errorf("wrong error: %v", err)
	}
}

func TestFailInIf(t *testing.T) {
	if err := load("missing"); err != nil {
		if assert.ErrorContains(t, err, "x") {
			t.Fatal(err)
		}
	}
}

func TestBreakBeforeFail(t *testing.T) {
	for range 3 {
		if err := load("missing"); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				break
			}
			assert.ErrorContains(t, err, "bad")
			t.Errorf("wrong error: %v", err)
		}
	}
}
`)
	gotGo := map[string]int{}
	for _, f := range goReport.Findings {
		if f.RuleID == "T410" {
			gotGo[f.Function]++
		}
	}
	for _, fn := range []string{"TestEarlyReturn", "TestFailInIf", "TestBreakBeforeFail"} {
		if gotGo[fn] != 1 {
			t.Errorf("go %s expected 1 T410 finding, got %d (findings=%+v)", fn, gotGo[fn], goReport.Findings)
		}
	}

	// Python: pytest.fail / self.fail direct (quiet) vs early return / inside if (reported).
	pyRes := scanAllowFile(t, "test_py_fail.py", `import pytest
import unittest

def test_direct_fail():
    try:
        ext()
    except ValueError as e:
        assert "bad" in str(e)
        pytest.fail("unexpected")

def test_early_return():
    try:
        ext()
    except ValueError as e:
        if "ok" in str(e):
            return
        assert "bad" in str(e)
        pytest.fail("unexpected")

def test_fail_in_if():
    try:
        ext()
    except ValueError as e:
        assert "bad" in str(e)
        if "bad" in str(e):
            pytest.fail("unexpected")

class MyTest(unittest.TestCase):
    def test_self_fail(self):
        try:
            ext()
        except ValueError as e:
            self.assertIn("bad", str(e))
            self.fail("unexpected")
`)
	gotPy := map[string]int{}
	for _, f := range pyRes.Findings {
		if f.RuleID == "T410" {
			gotPy[f.Function]++
		}
	}
	if gotPy["test_direct_fail"] != 0 || gotPy["test_self_fail"] != 0 {
		t.Errorf("python direct fail must be quiet: %+v", gotPy)
	}
	if gotPy["test_early_return"] != 1 || gotPy["test_fail_in_if"] != 1 {
		t.Errorf("python early return / fail-in-if must report: %+v", gotPy)
	}

	// JS/TS: assert.fail / expect.fail / expect.unreachable direct (quiet) vs early return / inside if (reported).
	jsRes := scanAllowFile(t, "fail.test.js", `import assert from "node:assert";
import { expect, test } from "vitest";

test("direct_assert_fail", () => {
  try {
    ext();
  } catch (e) {
    assert.match(e.message, /bad/);
    assert.fail("unexpected");
  }
});

test("direct_expect_unreachable", () => {
  try {
    ext();
  } catch (e) {
    expect(e.message).toContain("bad");
    expect.unreachable("unexpected");
  }
});

test("early_return", () => {
  try {
    ext();
  } catch (e) {
    if (e.code === "ENOENT") return;
    assert.match(e.message, /bad/);
    assert.fail("unexpected");
  }
});

test("fail_in_if", () => {
  try {
    ext();
  } catch (e) {
    expect(e.message).toContain("bad");
    if (e.message.includes("bad")) {
      expect.fail("unexpected");
    }
  }
});
`)
	if len(jsRes.Findings) != 2 {
		t.Errorf("js expected 2 T410 findings (early_return, fail_in_if), got %d: %+v", len(jsRes.Findings), jsRes.Findings)
	}

	// Rust: panic!/unreachable!/todo!/unimplemented! direct (quiet) vs early return / inside if (reported).
	rsRes := scanAllowFile(t, "fail.rs", `#[cfg(test)]
mod tests {
    #[test]
    fn direct_panic() {
        if let Err(e) = ext() {
            assert_eq!(e, "bad");
            panic!("unexpected");
        }
    }

    #[test]
    fn direct_unimplemented() {
        if let Err(e) = ext() {
            assert_eq!(e, "bad");
            unimplemented!();
        }
    }

    #[test]
    fn early_return() {
        if let Err(e) = ext() {
            if e == "ok" {
                return;
            }
            assert_eq!(e, "bad");
            panic!("unexpected");
        }
    }

    #[test]
    fn panic_in_if() {
        if let Err(e) = ext() {
            assert_eq!(e, "bad");
            if e == "bad" {
                panic!("unexpected");
            }
        }
    }
}
`)
	gotRs := map[string]int{}
	for _, f := range rsRes.Findings {
		if f.RuleID == "T410" {
			gotRs[f.Function]++
		}
	}
	if gotRs["direct_panic"] != 0 || gotRs["direct_unimplemented"] != 0 {
		t.Errorf("rust direct fail must be quiet: %+v", gotRs)
	}
	if gotRs["early_return"] != 1 || gotRs["panic_in_if"] != 1 {
		t.Errorf("rust early return / fail-in-if must report: %+v", gotRs)
	}
}

func TestT410InnerBreakAndConstantFalseChecks(t *testing.T) {
	// Point 1: inner loop/switch/select break & continue stay quiet; outer loop break & labeled break report.
	goLoop := scanAllowFile(t, "inner_break_test.go", `package p

import (
	"errors"
	"testing"
	"github.com/stretchr/testify/assert"
)

func TestInnerBreak(t *testing.T) {
	if err := run(); err != nil {
		found := false
		for _, k := range known {
			if errors.Is(err, k) {
				found = true
				break
			}
		}
		assert.ErrorContains(t, err, "bad")
		t.Errorf("found=%v: %v", found, err)
	}
}

func TestInnerContinue(t *testing.T) {
	if err := run(); err != nil {
		for _, k := range known {
			if errors.Is(err, k) {
				continue
			}
		}
		assert.ErrorContains(t, err, "bad")
		t.Errorf("unexpected: %v", err)
	}
}

func TestInnerSwitchBreak(t *testing.T) {
	if err := run(); err != nil {
		switch err.Error() {
		case "a":
			break
		}
		assert.ErrorContains(t, err, "bad")
		t.Errorf("unexpected: %v", err)
	}
}

func TestInnerSelectBreak(t *testing.T) {
	if err := run(); err != nil {
		select {
		default:
			break
		}
		assert.ErrorContains(t, err, "bad")
		t.Errorf("unexpected: %v", err)
	}
}

func TestInnerSwitchNoSubjectBreak(t *testing.T) {
	if err := run(); err != nil {
		switch {
		case err.Error() == "a":
			break
		}
		assert.ErrorContains(t, err, "bad")
		t.Errorf("unexpected: %v", err)
	}
}

func TestLabeledBreakInHandler(t *testing.T) {
	if err := run(); err != nil {
	inner:
		for range 3 {
			for range 2 {
				break inner
			}
		}
		assert.ErrorContains(t, err, "bad")
		t.Errorf("unexpected: %v", err)
	}
}

func TestNoErrorDirect(t *testing.T) {
	if err := run(); err != nil {
		assert.NoError(t, err)
	}
}

func TestNoErrorInIf(t *testing.T) {
	if err := run(); err != nil {
		if assert.ErrorContains(t, err, "bad") {
			assert.NoError(t, err)
		}
	}
}

func TestTrueFalseDirect(t *testing.T) {
	if err := run(); err != nil {
		assert.ErrorContains(t, err, "bad")
		assert.True(t, false)
	}
}
`)
	gotGo := map[string]int{}
	for _, f := range goLoop.Findings {
		if f.RuleID == "T410" {
			gotGo[f.Function]++
		}
	}
	for _, quietFn := range []string{"TestInnerBreak", "TestInnerContinue", "TestInnerSwitchBreak", "TestInnerSwitchNoSubjectBreak", "TestInnerSelectBreak", "TestLabeledBreakInHandler", "TestNoErrorDirect", "TestTrueFalseDirect"} {
		if gotGo[quietFn] != 0 {
			t.Errorf("go %s must be quiet, got %d (findings=%+v)", quietFn, gotGo[quietFn], goLoop.Findings)
		}
	}
	for _, repFn := range []string{"TestNoErrorInIf"} {
		if gotGo[repFn] != 1 {
			t.Errorf("go %s must report 1 T410, got %d (findings=%+v)", repFn, gotGo[repFn], goLoop.Findings)
		}
	}

	// Python: assert False, assert e is None direct (quiet) vs inside if (reported).
	pyRes := scanAllowFile(t, "test_py_false.py", `def test_assert_false():
    try:
        ext()
    except ValueError as e:
        assert "bad" in str(e)
        assert False

def test_assert_is_none():
    try:
        ext()
    except ValueError as e:
        assert "bad" in str(e)
        assert e is None

def test_assert_false_in_if():
    try:
        ext()
    except ValueError as e:
        assert "bad" in str(e)
        if True:
            assert False
`)
	gotPy := map[string]int{}
	for _, f := range pyRes.Findings {
		if f.RuleID == "T410" {
			gotPy[f.Function]++
		}
	}
	if gotPy["test_assert_false"] != 0 || gotPy["test_assert_is_none"] != 0 || gotPy["test_assert_false_in_if"] != 1 {
		t.Errorf("python constant-false/is-none counts unexpected: %+v", gotPy)
	}

	// JS: expect(true).toBe(false), assert.ifError(e) direct (quiet) vs inside if (reported).
	jsRes := scanAllowFile(t, "false.test.js", `import assert from "node:assert";
import { expect, test } from "vitest";

test("expect_true_false", () => {
  try {
    ext();
  } catch (e) {
    expect(e.message).toContain("bad");
    expect(true).toBe(false);
  }
});

test("if_error_direct", () => {
  try {
    ext();
  } catch (e) {
    assert.match(e.message, /bad/);
    assert.ifError(e);
  }
});

test("if_error_in_if", () => {
  try {
    ext();
  } catch (e) {
    assert.match(e.message, /bad/);
    if (e.code) {
      assert.ifError(e);
    }
  }
});
`)
	if len(jsRes.Findings) != 1 {
		t.Errorf("js expected 1 T410 (if_error_in_if), got %d: %+v", len(jsRes.Findings), jsRes.Findings)
	}

	// Rust: assert!(false) direct (quiet) vs inside if (reported).
	rsRes := scanAllowFile(t, "false.rs", `#[cfg(test)]
mod tests {
    #[test]
    fn assert_false_direct() {
        if let Err(e) = ext() {
            assert_eq!(e, "bad");
            assert!(false);
        }
    }

    #[test]
    fn assert_false_in_if() {
        if let Err(e) = ext() {
            assert_eq!(e, "bad");
            if e == "bad" {
                assert!(false);
            }
        }
    }
}
`)
	gotRs := map[string]int{}
	for _, f := range rsRes.Findings {
		if f.RuleID == "T410" {
			gotRs[f.Function]++
		}
	}
	if gotRs["assert_false_direct"] != 0 || gotRs["assert_false_in_if"] != 1 {
		t.Errorf("rust assert!(false) counts unexpected: %+v", gotRs)
	}
}
