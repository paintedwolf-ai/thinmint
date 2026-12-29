package core

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

func scanLang(t *testing.T, name, src string, webCfg WebConfig) FileResult {
	t.Helper()
	surf, ok := language.ForPath(name)
	if !ok {
		t.Fatalf("no surface for %s", name)
	}
	plan, err := DefaultPlan()
	if err != nil {
		t.Fatalf("DefaultPlan: %v", err)
	}
	return ScanBytesWithConfig(plan, name, surf, []byte(src), webCfg)
}

func TestGoChecksAndT405(t *testing.T) {
	// Go guards only make a file count as read; T405 does NOT judge their condition.
	guard := scanLang(t, "a_test.go", `package p
import "testing"
func TestGuard(t *testing.T) {
	if 1 == 1 {
		t.Fatal("boom")
	}
}
`, WebConfig{})
	assertQuietAndRead(t, guard, "T405")

	// Testify literal Equal(t, 1, 1) is now quiet and read.
	litEq := scanLang(t, "a_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestConst(t *testing.T) {
	assert.Equal(t, 1, 1)
}
`, WebConfig{})
	assertQuietAndRead(t, litEq, "T405")

	// testify aliased import: x || true matches T405.
	aliasMatch := scanLang(t, "a_test.go", `package p
import (
	"testing"
	asrt "github.com/stretchr/testify/require"
)
func TestOrTrue(t *testing.T) {
	ok := compute()
	asrt.True(t, ok || true)
}
`, WebConfig{})
	if !hasRule(aliasMatch, "T405") {
		t.Fatalf("expected T405 on testify True(t, ok || true), got %+v (checks=%d)", aliasMatch.Findings, len(aliasMatch.Checks))
	}

	// assert := assert.New(t) object form shifts args by 1 (condition at index 0).
	objMsgQuiet := scanLang(t, "a_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestObjMsg(t *testing.T) {
	assert := assert.New(t)
	ok := compute()
	assert.True(ok, "case %d", 1)
}
`, WebConfig{})
	assertQuietAndRead(t, objMsgQuiet, "T405")

	// Local shadowing of testify package name keeps it quiet.
	shadow := scanLang(t, "a_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestShadow(t *testing.T, assert any) {
	assert.True(t, ok || true)
}
`, WebConfig{})
	if hasRule(shadow, "T405") {
		t.Fatalf("shadowed parameter assert must stay quiet, got %+v", shadow.Findings)
	}

	// In-order block scoping: call BEFORE binding, INSIDE closure, and AFTER closure.
	scoped := scanLang(t, "a_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestScoped(t *testing.T) {
	ok := compute()
	assert.True(t, ok || true)
	t.Run("inner", func(t *testing.T) {
		assert := assert.New(t)
		assert.True(ok || true)
	})
	assert.True(t, ok || true)
}
`, WebConfig{})
	if len(scoped.Findings) != 3 {
		t.Fatalf("expected 3 T405 findings (before, inside, after closure), got %d: %+v", len(scoped.Findings), scoped.Findings)
	}
}

func TestWebChecksAndT405(t *testing.T) {
	// CommonJS require('assert') and require('chai').assert.
	cjsAssert := scanLang(t, "a.test.js", `const assert = require("assert");
test("cjs", () => {
  assert.ok(x ? a : 4);
});
`, WebConfig{})
	if !hasRule(cjsAssert, "T405") {
		t.Fatalf("expected T405 on CommonJS require('assert'), got %+v (checks=%d)", cjsAssert.Findings, len(cjsAssert.Checks))
	}
	// chai assert.isTrue requires strict === true, NOT truthiness; quiet and read.
	cjsChai := scanLang(t, "a.test.js", `const assert = require("chai").assert;
test("cjs-chai", () => {
  assert.isTrue(x ? a : 4);
});
`, WebConfig{})
	assertQuietAndRead(t, cjsChai, "T405")
	// Shadowed expect parameter stays quiet.
	shadowWeb := scanLang(t, "a.test.ts", `test("shadow", (expect) => {
  expect(x ? a : 4).toBeTruthy();
});
`, WebConfig{HasVitest: true})
	if hasRule(shadowWeb, "T405") {
		t.Fatalf("shadowed expect parameter must stay quiet, got %+v", shadowWeb.Findings)
	}

	// JS empty array is truthy.
	jsEmptyArr := scanLang(t, "a.test.js", `import assert from "node:assert";
test("arr", () => {
  assert.ok([]);
});
`, WebConfig{})
	if !hasRule(jsEmptyArr, "T405") {
		t.Fatalf("expected T405 on JS assert.ok([]), got %+v (checks=%d)", jsEmptyArr.Findings, len(jsEmptyArr.Checks))
	}

	// Importless expect WITHOUT config must be unread (no guessing).
	noCfg := scanLang(t, "a.test.ts", `test("x", () => {
  expect(x ? a : 4).toBeTruthy();
});
`, WebConfig{})
	if noCfg.Unread == nil || noCfg.Unread.Reason != ReasonNoCheckRecognized {
		t.Fatalf("expected unread without jest/vitest config, got %+v", noCfg)
	}

	// Importless expect WITH vitest config recognizes check and reports T405 with reason.
	withCfg := scanLang(t, "a.test.ts", `test("x", () => {
  expect(x ? a : 4).toBeTruthy();
});
`, WebConfig{HasVitest: true})
	if !hasRule(withCfg, "T405") || withCfg.Findings[0].Reason == "" {
		t.Fatalf("expected T405 with reason under vitest config, got %+v (checks=%d)", withCfg.Findings, len(withCfg.Checks))
	}

	// Computed comparison under vitest config is quiet and read.
	ctrl := scanLang(t, "a.test.tsx", `test("x", () => {
  expect(compute()).toBe(1);
});
`, WebConfig{HasVitest: true})
	assertQuietAndRead(t, ctrl, "T405")

	// Literal-to-literal comparisons are quiet and read.
	litCmp := scanLang(t, "a.test.js", `import { expect } from "vitest";
test("lit", () => {
  expect(true).toBe(true);
});
`, WebConfig{})
	assertQuietAndRead(t, litCmp, "T405")

	// Ternary: `x ? a : true` is quiet.
	ternQuiet := scanLang(t, "a.test.js", `import { expect } from "vitest";
test("t", () => {
  expect(cond ? a === b : true).toBeTruthy();
});
`, WebConfig{})
	assertQuietAndRead(t, ternQuiet, "T405")

	// Array on the left of comparison, arithmetic, index, or await stays quiet and read.
	for name, src := range map[string]string{
		"eq":    `import { expect } from "vitest"; test("t", () => { expect([1, 2] === x).toBeTruthy(); });`,
		"ne":    `import { expect } from "vitest"; test("t", () => { expect([1, 2] !== x).toBeTruthy(); });`,
		"lt":    `import { expect } from "vitest"; test("t", () => { expect([1, 2] < x).toBeTruthy(); });`,
		"in":    `import { expect } from "vitest"; test("t", () => { expect([1, 2] in x).toBeTruthy(); });`,
		"add":   `import { expect } from "vitest"; test("t", () => { expect([1, 2] + x).toBeTruthy(); });`,
		"index": `import { expect } from "vitest"; test("t", () => { expect([a, b][0]).toBeTruthy(); });`,
		"await": `import { expect } from "vitest"; test("t", async () => { expect(await f([1, 2])).toBeTruthy(); });`,
	} {
		t.Run("array_left_"+name, func(t *testing.T) {
			assertQuietAndRead(t, scanLang(t, "a.test.js", src, WebConfig{}), "T405")
		})
	}
}

func TestRustChecksAndT405(t *testing.T) {
	match := scanLang(t, "tests/a.rs", `#[test]
fn or_true() {
    assert!(compute() || true);
}
`, WebConfig{})
	if !hasRule(match, "T405") {
		t.Fatalf("expected T405 on assert!(compute() || true), got %+v (checks=%d)", match.Findings, len(match.Checks))
	}

	ctrl := scanLang(t, "tests/a.rs", `#[test]
fn computed_eq() {
    assert_eq!(compute(), 1);
}
`, WebConfig{})
	assertQuietAndRead(t, ctrl, "T405")

	// Assertion in product code (src/lib.rs) is NOT judged;
	// assertion inside #[cfg(test)] mod tests IS judged;
	// #[cfg(not(test))] and #[cfg(feature = "test")] are NOT test modules.
	prod := scanLang(t, "src/lib.rs", `pub fn run() {
    assert!(compute() || true);
}
`, WebConfig{})
	if len(prod.Checks) != 0 || hasRule(prod, "T405") {
		t.Fatalf("product assert! in src/lib.rs must not be judged, got checks=%d findings=%+v", len(prod.Checks), prod.Findings)
	}
	notTest := scanLang(t, "src/lib.rs", `#[cfg(not(test))]
mod prod {
    pub fn run() {
        assert!(compute() || true);
    }
}
`, WebConfig{})
	if len(notTest.Checks) != 0 || hasRule(notTest, "T405") {
		t.Fatalf("#[cfg(not(test))] must not be treated as a test module, got checks=%d findings=%+v", len(notTest.Checks), notTest.Findings)
	}
	featureTest := scanLang(t, "src/lib.rs", `#[cfg(feature = "test")]
mod feat {
    pub fn run() {
        assert!(compute() || true);
    }
}
`, WebConfig{})
	if len(featureTest.Checks) != 0 || hasRule(featureTest, "T405") {
		t.Fatalf("#[cfg(feature = \"test\")] must not be treated as a test module, got checks=%d findings=%+v", len(featureTest.Checks), featureTest.Findings)
	}
	modTest := scanLang(t, "src/lib.rs", `pub fn run() {}
#[cfg(test)]
mod tests {
    #[test]
    fn bad() {
        assert!(compute() || true);
    }
}
`, WebConfig{})
	if !hasRule(modTest, "T405") {
		t.Fatalf("expected T405 inside #[cfg(test)] mod tests in src/lib.rs, got %+v (checks=%d)", modTest.Findings, len(modTest.Checks))
	}
}

func TestLossSuppressedAcrossLanguages(t *testing.T) {
	// JS: syntax loss inside a test callback suppresses T405; clean callback still matches.
	jsBroken := scanLang(t, "a.test.js", `import assert from "node:assert";
test("broken", () => {
  const x = (;
  assert.ok(compute() || true);
});
`, WebConfig{})
	if hasRule(jsBroken, "T405") {
		t.Fatalf("expected JS function with parse loss to suppress T405, got %+v", jsBroken.Findings)
	}
	jsClean := scanLang(t, "a.test.js", `import assert from "node:assert";
test("clean", () => {
  assert.ok(compute() || true);
});
`, WebConfig{})
	if !hasRule(jsClean, "T405") {
		t.Fatalf("expected clean JS test to match T405, got %+v", jsClean.Findings)
	}

	// Go: syntax loss inside a test function suppresses T405; clean function still matches.
	goBroken := scanLang(t, "a_test.go", `package p
import (
  "testing"
  "github.com/stretchr/testify/assert"
)
func TestBroken(t *testing.T) {
  x := (
  assert.True(t, compute() || true)
}
`, WebConfig{})
	if hasRule(goBroken, "T405") {
		t.Fatalf("expected Go function with parse loss to suppress T405, got %+v", goBroken.Findings)
	}
	goClean := scanLang(t, "a_test.go", `package p
import (
  "testing"
  "github.com/stretchr/testify/assert"
)
func TestClean(t *testing.T) {
  assert.True(t, compute() || true)
}
`, WebConfig{})
	if !hasRule(goClean, "T405") {
		t.Fatalf("expected clean Go test to match T405, got %+v", goClean.Findings)
	}

	// Rust: syntax loss inside a test function suppresses T405; clean function still matches.
	rsBroken := scanLang(t, "tests/a.rs", `#[test]
fn broken() {
  let x = (;
  assert!(compute() || true);
}
`, WebConfig{})
	if hasRule(rsBroken, "T405") {
		t.Fatalf("expected Rust function with parse loss to suppress T405, got %+v", rsBroken.Findings)
	}
	rsClean := scanLang(t, "tests/a.rs", `#[test]
fn clean() {
  assert!(compute() || true);
}
`, WebConfig{})
	if !hasRule(rsClean, "T405") {
		t.Fatalf("expected clean Rust test to match T405, got %+v", rsClean.Findings)
	}
}

func TestWebPatternShadowingAndVitestException(t *testing.T) {
	// `const { assert } = helpers()` shadows imported `assert` -> quiet.
	destructured := scanLang(t, "a.test.js", `import assert from "node:assert";
test("shadow", () => {
  const { assert } = helpers();
  assert.ok(compute() || true);
});
`, WebConfig{})
	if hasRule(destructured, "T405") {
		t.Fatalf("destructured const { assert } must shadow imported assert, got %+v", destructured.Findings)
	}

	// Non-test callback parameter `({ expect }) => ...` shadows expect -> quiet.
	helperCb := scanLang(t, "a.test.js", `const fn = ({ expect }) => {
  expect(compute() || true).toBeTruthy();
};
`, WebConfig{HasVitest: true})
	if hasRule(helperCb, "T405") {
		t.Fatalf("non-test callback ({ expect }) must shadow expect, got %+v", helperCb.Findings)
	}

	// Vitest `test("x", ({ expect }) => ...)` keeps the real Vitest expect -> found.
	vitestExpect := scanLang(t, "a.test.js", `test("x", ({ expect }) => {
  expect(compute() || true).toBeTruthy();
});
`, WebConfig{HasVitest: true})
	if !hasRule(vitestExpect, "T405") {
		t.Fatalf("vitest test callback ({ expect }) must keep Vitest expect and report T405, got %+v (checks=%d)", vitestExpect.Findings, len(vitestExpect.Checks))
	}

	// Vitest renamed `test("x", ({ expect: e }) => ...)` keeps Vitest expect -> found.
	vitestRenamed := scanLang(t, "a.test.js", `test("x", ({ expect: e }) => {
  e(compute() || true).toBeTruthy();
});
`, WebConfig{HasVitest: true})
	if !hasRule(vitestRenamed, "T405") {
		t.Fatalf("vitest test callback ({ expect: e }) must keep Vitest expect and report T405, got %+v (checks=%d)", vitestRenamed.Findings, len(vitestRenamed.Checks))
	}

	// Jest (not Vitest) `test("x", ({ expect }) => ...)` shadows expect -> quiet.
	jestExpect := scanLang(t, "a.test.js", `test("x", ({ expect }) => {
  expect(compute() || true).toBeTruthy();
});
`, WebConfig{HasJest: true})
	if hasRule(jestExpect, "T405") {
		t.Fatalf("jest test callback ({ expect }) must shadow expect, got %+v", jestExpect.Findings)
	}

	// Spread argument is not a positional condition -> quiet.
	spreadArg := scanLang(t, "a.test.js", `import assert from "node:assert";
test("spread", () => {
  assert.ok(...[0, "x"]);
});
`, WebConfig{})
	assertQuietAndRead(t, spreadArg, "T405")

	// Spread-only array literal is not proven non-empty -> quiet.
	spreadArr := scanLang(t, "a.test.js", `import assert from "node:assert";
test("spread_arr", (xs) => {
  assert.ok([...xs]);
});
`, WebConfig{})
	assertQuietAndRead(t, spreadArr, "T405")
}

func TestGoCheckRecognitionControls(t *testing.T) {
	// Chained `assert.New(t).True(...)` is recognized and judged.
	chained := scanLang(t, "a_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestChained(t *testing.T) {
	assert.New(t).True(compute() || true)
}
`, WebConfig{})
	if len(chained.Checks) != 1 || !hasRule(chained, "T405") {
		t.Fatalf("expected 1 check and T405 on assert.New(t).True(compute() || true), got checks=%d findings=%+v", len(chained.Checks), chained.Findings)
	}

	// `assert.New(t)` alone is NOT a check.
	newOnly := scanLang(t, "a_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestNewOnly(t *testing.T) {
	_ = assert.New(t)
}
`, WebConfig{})
	if len(newOnly.Checks) != 0 {
		t.Fatalf("assert.New(t) alone must not count as a check, got %d checks: %+v", len(newOnly.Checks), newOnly.Checks)
	}

	// Guard in `else` branch counts as read.
	elseGuard := scanLang(t, "a_test.go", `package p
import "testing"
func TestElse(t *testing.T) {
	if ok() {
		return
	} else {
		t.Fatal("failed")
	}
}
`, WebConfig{})
	assertQuietAndRead(t, elseGuard, "T405")

	// `"testing"` imported under an alias counts as read.
	aliasedTesting := scanLang(t, "a_test.go", `package p
import tpkg "testing"
func TestAliased(t *tpkg.T) {
	if bad() {
		t.Fatalf("bad")
	}
}
`, WebConfig{})
	assertQuietAndRead(t, aliasedTesting, "T405")

	// Shadowed `t` in nested closure does NOT count as a testing guard.
	shadowedTParam := scanLang(t, "a_test.go", `package p
import "testing"
func TestShadowed(t *testing.T) {
	fn := func(t myFakeT) {
		if bad() {
			t.Fatal("not testing.T")
		}
	}
	fn(myFakeT{})
}
`, WebConfig{})
	if len(shadowedTParam.Checks) != 0 {
		t.Fatalf("shadowed t parameter must not count as a testing guard, got %d checks: %+v", len(shadowedTParam.Checks), shadowedTParam.Checks)
	}

	// `if assert := custom(); true { ... }` shadows assert inside the if, restored after.
	ifHeadShadow := scanLang(t, "a_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestIfHead(t *testing.T) {
	if assert := custom(); true {
		assert.True(t, compute() || true)
	}
	assert.True(t, compute() || true)
}
`, WebConfig{})
	if len(ifHeadShadow.Checks) != 1 || len(ifHeadShadow.Findings) != 1 {
		t.Fatalf("expected 1 check/finding after if-head shadow (not inside), got checks=%d findings=%+v", len(ifHeadShadow.Checks), ifHeadShadow.Findings)
	}

	// `for _, assert := range xs { ... }` shadows assert inside the loop, restored after.
	forHeadShadow := scanLang(t, "a_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestForHead(t *testing.T) {
	for _, assert := range xs {
		assert.True(t, compute() || true)
	}
	assert.True(t, compute() || true)
}
`, WebConfig{})
	if len(forHeadShadow.Checks) != 1 || len(forHeadShadow.Findings) != 1 {
		t.Fatalf("expected 1 check/finding after for-head shadow (not inside), got checks=%d findings=%+v", len(forHeadShadow.Checks), forHeadShadow.Findings)
	}

	// Shadowing `t` in `if` and `for` headers clears the testing guard inside, restores after.
	tHeadShadow := scanLang(t, "a_test.go", `package p
import "testing"
func TestTHead(t *testing.T) {
	if t := custom(); true {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, t := range xs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}
`, WebConfig{})
	if len(tHeadShadow.Checks) != 1 {
		t.Fatalf("expected 1 testing guard after if/for t-shadowing (not inside), got checks=%d: %+v", len(tHeadShadow.Checks), tHeadShadow.Checks)
	}
}
