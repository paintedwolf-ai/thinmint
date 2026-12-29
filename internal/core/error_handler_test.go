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

	// Controls: raise in handler, else clause, negative message check, call after try,
	// same-file helper in try, nested function, other check outside handler.
	quiet := scanLang(t, "test_q.py", `
def local_helper():
	pass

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

	// Controls: throw in catch, check in try, call after try, negative-only check.
	quiet := scanLang(t, "q.test.ts", `
import { expect, test } from "vitest";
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

	// Controls: plain t.Fatal(err), other check using t before if, else branch.
	quiet := scanLang(t, "q_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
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

	// Controls: assert!(r.is_err()) before if let, else arm, unwrap on same value.
	quiet := scanLang(t, "q.rs", `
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
