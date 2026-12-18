package graph

import (
	"slices"
	"testing"
)

func TestTapeCallbackRoles(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "suite.test." + ext
		for _, importer := range []string{"const run=require('tape');", "import run from 'tape';"} {
			x := one(t, path, importer+`const suite=run; suite('roles', handle=>{
     const check=handle; check.plan(5)
     const value=read()
     check.equal(value,1,'message')
     handle.deepEqual(value,list,'diagnostic')
     check.ok(value,'message')
     check.notOk(value.error,'message')
     check.throws(()=>lookup(),TypeError,'diagnostic')
   })`)
			if x.Framework != "tape" || x.Incomplete() || len(x.Checks) != 5 {
				t.Fatalf("%s: %+v", path, x)
			}
			for i, kind := range []string{"equal", "equal", "truthy", "falsy", "throws"} {
				c := x.Checks[i]
				if c.Kind != kind || len(c.Operands) != []int{2, 2, 1, 1, 2}[i] {
					t.Errorf("%s: %+v", path, c)
				}
				if i < 4 && !depends(c.Operands[0], x.Checks[0].Operands[0]) {
					t.Errorf("lost dependency %s: %+v", path, c)
				}
			}
		}
		for _, tt := range []struct {
			body       string
			checks     int
			incomplete bool
		}{
			{"a.equal(1,2);a.end()", 1, false},
			{"a.plan(2);a.ok(1)", 1, true},
			{"a.plan(1)", 0, true},
			{"a.plan(1);expect(x).toBe(1)", 1, true},
			{"{const {a}=fake();a.ok(1)}a.end()", 0, true},
			{"a.end()", 0, false},
			{"a=fake();a.ok(1);a.end()", 0, true},
			{"{const a=fake();a.ok(1)}a.end()", 0, true},
			{"later(()=>a.ok(1));a.end()", 0, true},
		} {
			x := one(t, path, "const run=require('tape');run('test',a=>{"+tt.body+"})")
			if len(x.Checks) != tt.checks || x.Incomplete() != tt.incomplete {
				t.Errorf("%s %s: %+v", path, tt.body, x)
			}
		}
	}
}

func TestSettledMatcher(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "suite.test." + ext
		for _, tt := range []struct{ stmt, exit, kind string }{
			{"return check(p).rejects.toThrow(TypeError)", "rejects", "throws"},
			{"await check(p).resolves.toEqual(1)", "resolves", "equal"},
			{"return await check(p).resolves.not.toBe(1)", "resolves", "not_equal"},
			{"check(p).rejects.toThrow()", "rejects", "throws"},
			{"const ignored=check(p).resolves.toEqual(1)", "", ""},
			{"const check=other;check(p).toEqual(1)", "", ""},
			{"check(p).toMatchCustom()", "", "condition"},
		} {
			x := one(t, path, "import {expect as check} from 'vitest'; it('async',async()=>{const p=fetchValue();"+tt.stmt+"})")
			if tt.exit == "" {
				if !x.Incomplete() || tt.kind == "" && len(x.Checks) != 0 {
					t.Errorf("%s %s: %+v", path, tt.stmt, x)
				}
				continue
			}
			if len(x.Checks) != 1 || x.Incomplete() {
				t.Fatalf("%s %s: %+v", path, tt.stmt, x)
			}
			c := x.Checks[0]
			if c.Kind != tt.kind || c.Operands[0].Name != tt.exit || !depends(c.Operands[0], x.Operations[0].Results[0]) {
				t.Errorf("%s %s: %+v", path, tt.stmt, c)
			}
		}
		x := one(t, path, `import {expect as verify} from "@jest/globals";
   it('x',async()=>{const check=verify; const item=await read(); check(item.name).toEqual('x')})`)
		if len(x.Checks) != 1 || x.Incomplete() || !depends(x.Checks[0].Operands[0], x.Operations[0].Results[0]) {
			t.Errorf("%s: %+v", path, x)
		}
	}
}

func TestRenderedBinding(t *testing.T) {
	prefix := `import {render as mount, screen as dom} from "@testing-library/react";`
	x := one(t, "suite.test.tsx", prefix+`it('view',()=>{
   mount(<List/>)
   const rows=dom.getAllByRole('row')
   expect(rows).toHaveLength(2)
   expect(rows[0].textContent).toBe('first')
 })`)
	if x.Incomplete() || len(x.Checks) != 2 || len(x.Operations) < 2 {
		t.Fatal(x)
	}
	count, payload := x.Checks[0], x.Checks[1]
	if count.Kind != "length" || payload.Kind != "equal" || payload.Operands[0].Name != "textContent" || !depends(payload.Operands[0], count.Operands[0]) || !depends(count.Operands[0], x.Operations[0].Results[0]) {
		t.Fatal(count, payload)
	}
	y := one(t, "suite.test.tsx", prefix+`it('view',()=>{const view=mount(<List/>);view.rerender(<Other/>);expect(view.getAllByRole('row')).toHaveLength(2)})`)
	z := one(t, "suite.test.tsx", prefix+`it('view',()=>{mount(<List/>);mount(<Other/>);expect(dom.getAllByRole('row')).toHaveLength(2)})`)
	if !z.Incomplete() {
		t.Fatal(z)
	}
	if !y.Incomplete() {
		t.Fatal(y)
	}
}

func TestWebSuiteHookScope(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "hooks.test." + ext
		// Positive: beforeEach assigns a value traced by the contained test;
		// sibling suite does not inherit it.
		xs := tests(t, map[string]string{path: `
describe("a", () => {
  let x;
  beforeEach(() => { x = make(); });
  it("inside", () => { expect(x).toBe(1); });
});
describe("b", () => {
  let x;
  it("other", () => { expect(x).toBe(1); });
});`})
		if len(xs) != 2 {
			t.Fatalf("%s: got %d tests", path, len(xs))
		}
		for _, x := range xs {
			if x.Widest() >= ConstructExtent {
				t.Fatalf("%s %s: unexpected construct unknown: %v", path, x.Name, x.Reasons)
			}
			if len(x.Checks) != 1 || x.Checks[0].Kind != "equal" {
				t.Fatalf("%s %s: checks %+v", path, x.Name, x.Checks)
			}
			subject := x.Checks[0].Operands[0]
			if x.Name == "inside" {
				if subject.Origin == nil || subject.Origin.Name != "make" || !x.Supports(subject) {
					t.Fatalf("%s inside: expected subject from make(), got %+v (unknowns %v)", path, subject, x.Reasons)
				}
			} else {
				if subject.Origin != nil {
					t.Fatalf("%s other: sibling inherited hook origin %+v", path, subject.Origin)
				}
			}
		}

		// Registration order across nested suites:
		// outer beforeAll -> outer beforeEach -> inner beforeEach -> test -> inner afterEach -> outer afterEach -> outer afterAll.
		ordered := one(t, path, `
import { beforeAll, beforeEach, afterEach, afterAll, expect, test, describe } from "vitest";
describe("outer", () => {
  beforeAll(() => { step1(); });
  beforeEach(() => { step2(); });
  afterEach(() => { step5(); });
  afterAll(() => { step6(); });
  describe("inner", () => {
    beforeEach(() => { step3(); });
    afterEach(() => { step4(); });
    test("order", () => {
      const got = work();
      expect(got).toBe(1);
    });
  });
});`)
		if ordered.Widest() >= ConstructExtent || len(ordered.Paths) != 1 {
			t.Fatalf("%s order: widest=%v paths=%d reasons=%v", path, ordered.Widest(), len(ordered.Paths), ordered.Reasons)
		}
		var names []string
		for _, op := range ordered.Paths[0].Operations {
			names = append(names, op.Name)
		}
		want := []string{"step1", "step2", "step3", "work", "step4", "step5", "step6"}
		if !slices.Equal(names, want) {
			t.Fatalf("%s order: got %v, want %v", path, names, want)
		}

		// Countercase: conditional hook stays a construct unknown and does not bind x.
		cond := one(t, path, `
describe("c", () => {
  let x;
  if (flag) {
    beforeEach(() => { x = make(); });
  }
  it("t", () => { expect(x).toBe(1); });
});`)
		if cond.Widest() != ConstructExtent || !slices.Contains(cond.Reasons, "fixture hook") {
			t.Fatalf("%s conditional: expected construct unknown fixture hook, got %v (%v)", path, cond.Widest(), cond.Reasons)
		}
		if len(cond.Checks) != 1 || cond.Checks[0].Operands[0].Origin != nil {
			t.Fatalf("%s conditional: expected unbound subject, got %+v", path, cond.Checks)
		}

		// Countercase: hook in a helper file leaves x unbound in the test file.
		helperTests := tests(t, map[string]string{
			"helper." + ext: `export function register() { beforeEach(() => { x = make(); }); }`,
			path:            `import { register } from "./helper"; describe("h", () => { let x; register(); it("t", () => { expect(x).toBe(1); }); });`,
		})
		if len(helperTests) != 1 || len(helperTests[0].Checks) != 1 || helperTests[0].Checks[0].Operands[0].Origin != nil {
			t.Fatalf("%s helper file: expected unbound x, got %+v", path, helperTests)
		}

		// Countercase: hook awaiting an opaque call that takes x reaches x.
		opaque := one(t, path, `
describe("o", () => {
  let x;
  beforeEach(async () => { await init(x); });
  it("t", () => { expect(x).toBe(1); });
});`)
		if len(opaque.Checks) != 1 || !opaque.Reached(opaque.Checks[0].Operands[0]) || opaque.Supports(opaque.Checks[0].Operands[0]) {
			t.Fatalf("%s opaque hook: expected x reached by init(x), got unknowns=%v", path, opaque.Reasons)
		}
	}
}

func TestChaiAssertionsAndExpectChains(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "chai.test." + ext
		for _, imp := range []string{
			`import { assert, expect } from "chai";`,
			`const { assert, expect } = require("chai");`,
		} {
			x := one(t, path, imp+`
it("chai", () => {
  const got = compute();
  assert.equal(got, 1);
  assert.strictEqual(got, 1);
  assert.deepEqual(got, { a: 1 });
  assert.notEqual(got, 2);
  assert.isTrue(got);
  assert.isFalse(got);
  assert.isNull(got);
  assert.isNotNull(got);
  assert.isUndefined(got);
  assert.isDefined(got);
  assert.isOk(got);
  assert.isNotOk(got);
  assert.include(got, "a");
  assert.notInclude(got, "b");
  assert.match(got, /a/);
  assert.notMatch(got, /b/);
  assert.lengthOf(got, 3);
  assert.sameMembers(got, [1, 2]);
  assert.sameDeepMembers(got, [{ a: 1 }]);
  assert.includeMembers(got, [1]);
  assert.property(got, "a");
  assert.notProperty(got, "b");
  assert.propertyVal(got, "a", 1);
  assert.isArray(got);
  assert.isObject(got);
  assert.isString(got);
  assert.isNumber(got);
  assert.isBoolean(got);
  assert.isFunction(got);
  assert.instanceOf(got, Error);
  assert.isAbove(got, 0);
  assert.isAtLeast(got, 1);
  assert.isBelow(got, 10);
  assert.isAtMost(got, 9);
  assert.closeTo(got, 1, 0.1);
  assert.throws(() => boom());
  assert.doesNotThrow(() => safe());
  expect(got).to.equal(1);
  expect(got).to.not.deep.equal(2);
  expect(got).to.be.above(0);
  expect(got).to.be.at.least(1);
  expect(got).to.have.lengthOf(3);
  expect(got).to.include("a");
  expect(got).to.have.members([1, 2]);
  expect(got).to.include.members([1]);
  expect(got).to.have.property("a", 1);
});`)
			if x.Incomplete() {
				t.Fatalf("%s (%s): unexpected unknowns %v", path, imp, x.Reasons)
			}
			if len(x.Checks) != 46 {
				t.Fatalf("%s (%s): got %d checks, want 46", path, imp, len(x.Checks))
			}
		}

		// Control: unbound local assert / expect do not bind to chai.
		unbound := one(t, path, `
const assert = localAssert();
const expect = localExpect();
it("unbound", () => {
  const got = compute();
  assert.sameMembers(got, [1, 2]);
  expect(got).to.equal(1);
});`)
		if !unbound.Incomplete() {
			t.Fatalf("%s unbound: expected incomplete, got checks %+v", path, unbound.Checks)
		}
		for _, c := range unbound.Checks {
			if c.Kind == "equal" {
				t.Fatalf("%s unbound: local assert/expect bound as chai equal check: %+v", path, c)
			}
		}
	}
}

func TestSnapshotsPartialMatchersAndConsole(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "matchers.test." + ext

		// Inline snapshot with literal -> exact equal check with known expected.
		inline := one(t, path, `
import { expect, test } from "vitest";
test("inline", () => {
  const got = render();
  expect(got).toMatchInlineSnapshot('"ok"');
  expect(() => fail()).toThrowErrorMatchingInlineSnapshot('"boom"');
});`)
		if inline.Incomplete() || len(inline.Checks) != 2 {
			t.Fatalf("%s inline: incomplete=%v checks=%d reasons=%v", path, inline.Incomplete(), len(inline.Checks), inline.Reasons)
		}
		for _, c := range inline.Checks {
			if c.Kind != "equal" || len(c.Operands) != 2 || c.Operands[1].Unknown || c.Operands[1].Kind != "text" {
				t.Fatalf("%s inline: expected exact text equal, got %+v (want %+v)", path, c, c.Operands)
			}
		}

		// File-backed snapshot and missing/non-literal inline snapshot -> equal check with unknown expected, NOT unmodeled.
		fileSnap := one(t, path, `
import { expect, test } from "vitest";
test("snap", () => {
  const got = render();
  expect(got).toMatchSnapshot();
  expect(got).toMatchSnapshot("named");
  expect(() => fail()).toThrowErrorMatchingSnapshot();
  expect(got).toMatchInlineSnapshot();
  expect(got).toMatchInlineSnapshot(expectedVar);
});`)
		if fileSnap.Incomplete() || len(fileSnap.Checks) != 5 {
			t.Fatalf("%s fileSnap: incomplete=%v checks=%d reasons=%v", path, fileSnap.Incomplete(), len(fileSnap.Checks), fileSnap.Reasons)
		}
		for _, c := range fileSnap.Checks {
			if c.Kind != "equal" || len(c.Operands) != 2 || !c.Operands[1].Unknown {
				t.Fatalf("%s fileSnap: expected unknown expected operand, got %+v", path, c.Operands)
			}
		}

		// Partial-structure matchers: toMatchObject and toHaveProperty.
		partial := one(t, path, `
import { expect, test } from "vitest";
test("partial", () => {
  const got = load();
  expect(got).toMatchObject({ a: 1 });
  expect(got).toHaveProperty("a");
  expect(got).toHaveProperty("a", 1);
  expect(got).not.toMatchObject({ b: 2 });
  expect(got).not.toHaveProperty("b");
});`)
		if partial.Incomplete() || len(partial.Checks) != 5 {
			t.Fatalf("%s partial: incomplete=%v checks=%d reasons=%v", path, partial.Incomplete(), len(partial.Checks), partial.Reasons)
		}
		wantVariants := []string{"object", "property", "property", "negated", "negated"}
		for i, c := range partial.Checks {
			if c.Kind != "subset" || c.Variant != wantVariants[i] {
				t.Fatalf("%s partial[%d]: got kind=%q variant=%q, want subset/%q", path, i, c.Kind, c.Variant, wantVariants[i])
			}
		}

		// console methods have effect: output and leave got unreached.
		logged := one(t, path, `
import { expect, test } from "vitest";
test("log", () => {
  const got = compute();
  console.log(got);
  console.info(got);
  console.warn(got);
  console.error(got);
  console.debug(got);
  console.trace(got);
  expect(got).toBe(1);
});`)
		if logged.Incomplete() || len(logged.Checks) != 1 || logged.Reached(logged.Checks[0].Operands[0]) || !logged.Supports(logged.Checks[0].Operands[0]) {
			t.Fatalf("%s console: expected got unreached, unknowns=%v", path, logged.Reasons)
		}

		// Countercase: shadowed console reaches got.
		shadowed := one(t, path, `
import { expect, test } from "vitest";
test("shadowed", () => {
  const console = spy();
  const got = compute();
  console.log(got);
  expect(got).toBe(1);
});`)
		if len(shadowed.Checks) != 1 || !shadowed.Reached(shadowed.Checks[0].Operands[0]) {
			t.Fatalf("%s shadowed console: expected got reached, unknowns=%v", path, shadowed.Reasons)
		}
	}
}

func TestExpectTypeOfHasNoRuntimeEffect(t *testing.T) {
	for _, ext := range []string{"ts", "tsx"} {
		path := "types.test." + ext
		for _, pkg := range []string{"vitest", "expect-type"} {
			x := one(t, path, `
import { expectTypeOf } from "`+pkg+`";
import { expect, test } from "vitest";
test("types", () => {
  const got = parse("hello");
  expectTypeOf(got).toEqualTypeOf<string>();
  expectTypeOf<typeof got>().toEqualTypeOf<string>();
  expectTypeOf(got).not.toBeAny();
  expect(got).toBe("hello");
});`)
			if x.Incomplete() || len(x.Checks) != 4 || x.Reached(x.Checks[3].Operands[0]) {
				t.Fatalf("%s (%s): unexpected unknowns=%v checks=%d", path, pkg, x.Reasons, len(x.Checks))
			}
		}

		// Countercase: unbound expectTypeOf stays an unknown call.
		unbound := one(t, path, `
import { expect, test } from "vitest";
test("unbound", () => {
  const got = parse("hello");
  expectTypeOf(got).toEqualTypeOf();
  expect(got).toBe("hello");
});`)
		if !unbound.Incomplete() || len(unbound.Checks) != 1 {
			t.Fatalf("%s unbound expectTypeOf: expected incomplete, unknowns=%v", path, unbound.Reasons)
		}
		unboundDirect := one(t, path, `
import { expect, test } from "vitest";
test("unbound-direct", () => {
  const got = parse("hello");
  expectTypeOf(got);
  expect(got).toBe("hello");
});`)
		if !unboundDirect.Incomplete() || len(unboundDirect.Checks) != 1 || !unboundDirect.Reached(unboundDirect.Checks[0].Operands[0]) {
			t.Fatalf("%s unbound direct expectTypeOf: expected got reached, unknowns=%v", path, unboundDirect.Reasons)
		}
	}
}

func TestChaiAndInlineSnapshotMatchers(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "matchers.test." + ext
		for _, tc := range []struct {
			name, src, kind string
			operands        int
			incomplete      bool
		}{
			{"chai isOk", `import {assert} from "chai"; test("a",()=>{assert.isOk(value())})`, "truthy", 1, false},
			{"chai isNotOk", `import {assert} from "chai"; test("a",()=>{assert.isNotOk(value())})`, "falsy", 1, false},
			{"chai sameMembers", `import {assert} from "chai"; test("a",()=>{assert.sameMembers(value(), [1, 2])})`, "equal", 2, false},
			{"chai lengthOf", `import {assert} from "chai"; test("a",()=>{assert.lengthOf(value(), 3)})`, "length", 2, false},
			{"chai include", `import {assert} from "chai"; test("a",()=>{assert.include(value(), "x")})`, "contains", 2, false},
			{"chai notInclude", `import {assert} from "chai"; test("a",()=>{assert.notInclude(value(), "x")})`, "excludes", 2, false},
			{"chai imported alias", `import {assert as check} from "chai"; test("a",()=>{check.deepEqual(value(), {a:1})})`, "equal", 2, false},
			{"chai required", `const check = require("chai").assert; test("a",()=>{check.isTrue(value())})`, "equal", 2, false},
			{"node assert default", `import check from "node:assert/strict"; test("a",()=>{check.strictEqual(value(), 1)})`, "equal", 2, false},
			{"user-defined assert shadowed", `const assert = { isOk(x) { return x; } }; test("a",()=>{assert.isOk(value())})`, "", 0, true},
			{"local assert shadowed", `test("a",()=>{const assert = custom(); assert.sameMembers(value(), [1])})`, "", 0, true},
			{"inline snapshot 1-arg", `test("a",()=>{expect(value()).toMatchInlineSnapshot(` + "`\"ok\"`" + `)})`, "equal", 2, false},
			{"inline snapshot 0-arg", `test("a",()=>{expect(value()).toMatchInlineSnapshot()})`, "equal", 2, false},
			{"throw inline snapshot", `test("a",()=>{expect(()=>value()).toThrowErrorMatchingInlineSnapshot(` + "`\"boom\"`" + `)})`, "equal", 2, false},
			{"nth called with", `test("a",()=>{expect(fn).toHaveBeenNthCalledWith(1, "a")})`, "interaction", 3, false},
			{"last called with", `test("a",()=>{expect(fn).toHaveBeenLastCalledWith("a")})`, "interaction", 2, false},
			{"called exactly once with", `test("a",()=>{expect(fn).toHaveBeenCalledExactlyOnceWith("a")})`, "interaction", 2, false},
			{"toBeTypeOf", `test("a",()=>{expect(value()).toBeTypeOf("string")})`, "type", 2, false},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				u := one(t, path, tc.src)
				if u.Incomplete() != tc.incomplete {
					t.Errorf("incomplete=%t, want %t (reasons: %v)", u.Incomplete(), tc.incomplete, u.Reasons)
				}
				if tc.kind == "" {
					if len(u.Checks) != 0 {
						t.Errorf("expected no checks, got %+v", u.Checks)
					}
					return
				}
				if len(u.Checks) != 1 || u.Checks[0].Kind != tc.kind || len(u.Checks[0].Operands) != tc.operands {
					t.Errorf("got checks %+v, want kind=%q operands=%d", u.Checks, tc.kind, tc.operands)
				}
			})
		}
	}
}
