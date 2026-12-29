package core

import "testing"

func TestT411DiscardedCheckWeb(t *testing.T) {
	// Positive: bare expect(x), expect(await x), uncalled expect(x).toBeTruthy, expect(x).not.toBeNull.
	pos := scanLang(t, "a.test.ts", `
import { expect, test } from "vitest";
test("t", async () => {
	expect(got);
	expect(await getAsync());
	expect(got).toBeTruthy;
	expect(got).not.toBeNull;
});
`, WebConfig{HasVitest: true})
	if got := countRule(pos, "T411"); got != 4 {
		t.Fatalf("expected 4 T411 findings in vitest test, got %d: %+v", got, pos.Findings)
	}

	// Positive: Jest uncalled matcher + Playwright uncalled matcher.
	jest := scanLang(t, "b.test.js", `
import { expect } from "@jest/globals";
test("j", () => {
	expect(a).toEqual;
	expect(b).resolves.toBe;
});
`, WebConfig{})
	if got := countRule(jest, "T411"); got != 2 {
		t.Fatalf("expected 2 T411 findings in jest test, got %d: %+v", got, jest.Findings)
	}

	pw := scanLang(t, "c.spec.ts", `
import { expect, test } from "@playwright/test";
test("pw", async () => {
	expect(page).toHaveLength;
	expect(page.getByText("Saved"));
});
`, WebConfig{})
	if got := countRule(pw, "T411"); got != 2 {
		t.Fatalf("expected 2 T411 findings in playwright test, got %d: %+v", got, pw.Findings)
	}

	// Control: normal completed matcher chain.
	completed := scanLang(t, "ok.test.ts", `
import { expect, test } from "vitest";
test("ok", () => {
	expect(got).toBe(1);
	expect(got).not.toBeNull();
	const e = expect(got);
	e.toBe(1);
});
`, WebConfig{HasVitest: true})
	if hasRule(completed, "T411") {
		t.Fatalf("completed/assigned expect must not trigger T411: %+v", completed.Findings)
	}

	// Control: Chai property assertions stay quiet.
	chai := scanLang(t, "chai.test.js", `
import { expect } from "chai";
it("c", () => {
	expect(x).to.be.true;
	expect(x).toBeTruthy;
});
`, WebConfig{})
	if hasRule(chai, "T411") {
		t.Fatalf("chai property assertions must stay quiet: %+v", chai.Findings)
	}

	// Control: file's own expect function or class stays quiet.
	own := scanLang(t, "own.test.js", `
function expect(x) { return x; }
it("own", () => {
	expect(x);
	expect(x).toBeTruthy;
});
class expect {}
`, WebConfig{HasJest: true})
	if hasRule(own, "T411") {
		t.Fatalf("local expect function must stay quiet: %+v", own.Findings)
	}

	// Positive: arrow callback of it/test with expression body, and braceless if body.
	arrowAndIf := scanLang(t, "arrow.test.ts", `
import { expect, it } from "vitest";
it("arrow", () => expect(y));
it("braceless", () => {
	if (cond) expect(x);
});
`, WebConfig{HasVitest: true})
	if got := countRule(arrowAndIf, "T411"); got != 2 {
		t.Fatalf("expected 2 T411 findings for arrow body and braceless if, got %d: %+v", got, arrowAndIf.Findings)
	}

	// Control: explicit return, helper arrow, and conditional expression arms stay quiet.
	returned := scanLang(t, "ret.test.ts", `
import { expect, it } from "vitest";
const helper = (y: unknown) => expect(y);
function makeExpect(y: unknown) {
	return expect(y);
}
	it("ok", () => {
		helper(1).toBe(1);
		makeExpect(2).toBe(2);
		(cond ? expect(a) : expect(b)).toBe(1);
		expect(() => { expect(x); }).toThrow();
		expect(screen.getByText("x"));
		expect(getByTestId("x"));
		expect(getAllByRole("button"));
		expect(await screen.findByText("x"));
		expect(await findAllByTestId("row"));
	});
`, WebConfig{HasVitest: true})
	if hasRule(returned, "T411") {
		t.Fatalf("returned/conditional/throwing-query expect must stay quiet: %+v", returned.Findings)
	}

	// Positive: queryBy, queryAllBy, non-Testing-Library names, and queries inside arrow functions still report.
	nonThrowing := scanLang(t, "query.test.ts", `
import { expect, it } from "vitest";
it("nonthrowing", () => {
	expect(screen.queryByText("x"));
	expect(screen.queryAllByRole("button"));
	expect(userRepo.findById(42));
	expect(cache.getByKey("k"));
	expect(() => { screen.getByText("x"); });
});
`, WebConfig{HasVitest: true})
	if got := countRule(nonThrowing, "T411"); got != 5 {
		t.Fatalf("expected 5 T411 findings for non-throwing/non-TL/deferred calls, got %d: %+v", got, nonThrowing.Findings)
	}

	// Checks inside expect(...) args (.should, assert*, expect(...).m()) throw on their own.
	nestedCheckQuiet := scanLang(t, "nested_check.test.ts", `
import { expect, it } from "vitest";
it("checks inside expect", async () => {
	expect(loadedPosts[0].should.be.eql({ id: 1, title: "About cars" }));
	expect(await loadedPosts[0].should.be.eql({ id: 1 }));
	expect(assert.ok(x));
	expect(expect(x).toBe(1));
});
`, WebConfig{HasVitest: true})
	if hasRule(nestedCheckQuiet, "T411") {
		t.Fatalf("checks inside expect(...) must not trigger T411: %+v", nestedCheckQuiet.Findings)
	}

	// Controls: plain expressions and deferred callbacks inside expect(...) stay reported.
	nestedCheckPos := scanLang(t, "nested_check_pos.test.ts", `
import { expect, it } from "vitest";
it("bare expect without nested check", () => {
	expect(idx.type === "btree");
	expect(userPhotos.length === 1);
	expect(OrmUtils.mergeDeep({}, a));
	expect(() => { loadedPosts[0].should.be.eql({ id: 1 }); });
});
`, WebConfig{HasVitest: true})
	if got := countRule(nestedCheckPos, "T411"); got != 4 {
		t.Fatalf("expected 4 T411 findings for bare expect controls, got %d: %+v", got, nestedCheckPos.Findings)
	}

	// Control: yield expect(a) is a yielded value, not a discarded statement.
	yieldQuiet := scanLang(t, "yield_expect.test.js", `
import { expect, it } from "vitest";
it("gen", function* () {
	yield expect(a);
});
`, WebConfig{HasVitest: true})
	if hasRule(yieldQuiet, "T411") {
		t.Fatalf("yield expect(a) must not trigger T411: %+v", yieldQuiet.Findings)
	}
}

func TestT411DiscardedCheckPython(t *testing.T) {
	// Positive: is / is not, len(...), pytest.approx(...).
	pos := scanLang(t, "test_a.py", `
import pytest
def test_bad():
	x is None
	x is not None
	len(items) == 3
	len(xs) >= 0
	y == pytest.approx(1.0)
`, WebConfig{})
	if got := countRule(pos, "T411"); got != 5 {
		t.Fatalf("expected 5 T411 findings in python test, got %d: %+v", got, pos.Findings)
	}

	// Controls: plain == literal, inside with/try, assert, non-test fn, shadowed len,
	// comprehension as call argument.
	quiet := scanLang(t, "test_q.py", `
import pytest
def helper():
	x is None
def test_ok():
	assert x is None
	assert len(items) == 3
	col == "foo"
	print([len(x) >= 0 for x in xs])
	with pytest.raises(ValueError):
		x is None
		len(items) == 0
	try:
		x is not None
	except Exception:
		pass
def test_shadow_len(len):
	len(items) == 3
def test_cond_expr():
	ok = (len(items) == 1) if cond else (len(other) == 2)
`, WebConfig{})
	if hasRule(quiet, "T411") {
		t.Fatalf("python quiet controls must not trigger T411: %+v", quiet.Findings)
	}
}

func TestT411DiscardedCheckGo(t *testing.T) {
	// Positive: reflect.DeepEqual, cmp.Equal (2 args), cmp.Diff (2 args), assert.ObjectsAreEqual(Values).
	pos := scanLang(t, "a_test.go", `package p
import (
	"reflect"
	"testing"
	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/assert"
)
func TestBad(t *testing.T) {
	reflect.DeepEqual(a, b)
	cmp.Equal(a, b)
	cmp.Diff(a, b)
	assert.ObjectsAreEqual(a, b)
	assert.ObjectsAreEqualValues(a, b)
}
`, WebConfig{})
	if got := countRule(pos, "T411"); got != 5 {
		t.Fatalf("expected 5 T411 findings in go test, got %d: %+v", got, pos.Findings)
	}

	// Controls: cmp with option arg, assigned result, errors.As, shadowed reflect.
	quiet := scanLang(t, "q_test.go", `package p
import (
	"errors"
	"reflect"
	"testing"
	"github.com/google/go-cmp/cmp"
)
func TestOK(t *testing.T) {
	if !reflect.DeepEqual(a, b) {
		t.Fatal("mismatch")
	}
	cmp.Equal(a, b, cmp.Reporter(r))
	cmp.Diff(a, b, opt)
	errors.As(err, &target)
	reflect := custom{}
	reflect.DeepEqual(a, b)
}
func BenchmarkEqual(b *testing.B) {
	for i := 0; i < b.N; i++ {
		cmp.Equal(x, y)
	}
}
func helperNoT() {
	cmp.Equal(a, b)
}
func TestPanicsAndRecover(t *testing.T) {
	assert.Panics(t, func() {
		cmp.Equal(a, b)
	})
	defer func() { _ = recover() }()
	cmp.Equal(a, b)
}
`, WebConfig{})
	if hasRule(quiet, "T411") {
		t.Fatalf("go quiet controls must not trigger T411: %+v", quiet.Findings)
	}
}

func TestT411DiscardedCheckRust(t *testing.T) {
	// Positive: matches!(...); statement in test.
	pos := scanLang(t, "a.rs", `
#[test]
fn bad() {
	matches!(got, Ok(_));
}
`, WebConfig{})
	if got := countRule(pos, "T411"); got != 1 {
		t.Fatalf("expected 1 T411 finding in rust test, got %d: %+v", got, pos.Findings)
	}

	// Control: trailing matches!(...) without semicolon is a return value.
	tail := scanLang(t, "tail.rs", `
#[test]
fn ok() {
	let f = || {
		matches!(got, Ok(_))
	};
	assert!(f());
}
`, WebConfig{})
	if hasRule(tail, "T411") {
		t.Fatalf("trailing matches! without semicolon must stay quiet: %+v", tail.Findings)
	}

	// Control: file defines its own macro_rules! matches.
	ownMacro := scanLang(t, "own.rs", `
macro_rules! matches {
	($x:expr) => { $x };
}
#[test]
fn ok() {
	matches!(got);
}
`, WebConfig{})
	if hasRule(ownMacro, "T411") {
		t.Fatalf("custom macro_rules! matches must stay quiet: %+v", ownMacro.Findings)
	}

	// Control: file imports matches.
	impMacro := scanLang(t, "imp.rs", `
use mylib::matches;
#[test]
fn ok() {
	matches!(got, Ok(_));
}
`, WebConfig{})
	if hasRule(impMacro, "T411") {
		t.Fatalf("imported matches macro must stay quiet: %+v", impMacro.Findings)
	}

	// Control: qualified my_crate::matches! stays quiet; std::matches! and core::matches! report.
	// Also #[should_panic] and #[bench] stay quiet.
	qual := scanLang(t, "qual.rs", `
#[test]
fn q() {
	let ok = if c { matches!(a, P) } else { matches!(b, P) };
	assert!(ok);
	my_crate::matches!(got, Ok(_));
	std::matches!(got, Ok(_));
	core::matches!(got, Ok(_));
}
#[test]
#[should_panic]
fn sp() {
	matches!(got, Ok(_));
}
#[bench]
fn b() {
	matches!(got, Ok(_));
}
`, WebConfig{})
	if got := countRule(qual, "T411"); got != 2 {
		t.Fatalf("expected 2 T411 findings (std:: and core:: only), got %d: %+v", got, qual.Findings)
	}
}

func TestUnreadCheckSuppressesAllRules(t *testing.T) {
	// Broken syntax inside the same function suppresses T405, T409, and T411 uniformly.
	pyLoss := scanLang(t, "test_loss.py", `
import pytest
def test_broken():
	assert x or True
	x is None
	with pytest.raises(ValueError) as exc:
		boom()
		assert "msg" in str(exc)
	def (
`, WebConfig{})
	if len(pyLoss.Findings) != 0 {
		t.Fatalf("parse loss in function must suppress all rule findings, got: %+v", pyLoss.Findings)
	}
	if pyLoss.Unread == nil {
		t.Fatalf("expected parse loss to be reported as Unread")
	}
}

func countRule(r FileResult, ruleID string) int {
	n := 0
	for _, f := range r.Findings {
		if f.RuleID == ruleID {
			n++
		}
	}
	return n
}
