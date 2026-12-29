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
	// Per 581: Go guards only make a file count as read; T405 does NOT judge their condition.
	guard := scanLang(t, "a_test.go", `package p
import "testing"
func TestGuard(t *testing.T) {
	if 1 == 1 {
		t.Fatal("boom")
	}
}
`, WebConfig{})
	assertQuietAndRead(t, guard, "T405")

	// testify assert.Equal(t, 1, 1) matches T405.
	match := scanLang(t, "a_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestConst(t *testing.T) {
	assert.Equal(t, 1, 1)
}
`, WebConfig{})
	if !hasRule(match, "T405") {
		t.Fatalf("expected T405 on testify assert.Equal(t, 1, 1), got %+v (checks=%d)", match.Findings, len(match.Checks))
	}

	// testify aliased import: assert.Equal(t, got, 1) is quiet and read.
	ctrl := scanLang(t, "a_test.go", `package p
import (
	"testing"
	asrt "github.com/stretchr/testify/require"
)
func TestComputed(t *testing.T) {
	got := compute()
	asrt.Equal(t, got, 1)
}
`, WebConfig{})
	assertQuietAndRead(t, ctrl, "T405")
	// 584.1: assert := assert.New(t) object form shifts args by 1 (condition at index 0).
	objMatch := scanLang(t, "a_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestObj(t *testing.T) {
	a := assert.New(t)
	a.Equal(1, 1)
}
`, WebConfig{})
	if !hasRule(objMatch, "T405") {
		t.Fatalf("expected T405 on assert.New(t).Equal(1, 1), got %+v (checks=%d)", objMatch.Findings, len(objMatch.Checks))
	}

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

	// 584.2: local shadowing of testify package name keeps it quiet.
	shadow := scanLang(t, "a_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestShadow(t *testing.T, assert any) {
	assert.Equal(t, 1, 1)
}
`, WebConfig{})
	if hasRule(shadow, "T405") {
		t.Fatalf("shadowed parameter assert must stay quiet, got %+v", shadow.Findings)
	}

	// 586: in-order block scoping: call BEFORE binding, INSIDE closure, and AFTER closure.
	scoped := scanLang(t, "a_test.go", `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestScoped(t *testing.T) {
	assert.Equal(t, 1, 1)
	t.Run("inner", func(t *testing.T) {
		assert := assert.New(t)
		assert.Equal(2, 2)
	})
	assert.Equal(t, 3, 3)
}
`, WebConfig{})
	if len(scoped.Findings) != 3 {
		t.Fatalf("expected 3 T405 findings (before, inside, after closure), got %d: %+v", len(scoped.Findings), scoped.Findings)
	}
}

func TestWebChecksAndT405(t *testing.T) {
	// 584.4: CommonJS require('assert') and require('chai').assert.
	cjsAssert := scanLang(t, "a.test.js", `const assert = require("assert");
test("cjs", () => {
  assert.strictEqual(1, 1);
});
`, WebConfig{})
	if !hasRule(cjsAssert, "T405") {
		t.Fatalf("expected T405 on CommonJS require('assert'), got %+v (checks=%d)", cjsAssert.Findings, len(cjsAssert.Checks))
	}
	cjsChai := scanLang(t, "a.test.js", `const assert = require("chai").assert;
test("cjs-chai", () => {
  assert.equal(1, 1);
});
`, WebConfig{})
	if !hasRule(cjsChai, "T405") {
		t.Fatalf("expected T405 on CommonJS require('chai').assert, got %+v (checks=%d)", cjsChai.Findings, len(cjsChai.Checks))
	}
	// 584.2: shadowed expect parameter stays quiet.
	shadowWeb := scanLang(t, "a.test.ts", `test("shadow", (expect) => {
  expect(1).toBe(1);
});
`, WebConfig{HasVitest: true})
	if hasRule(shadowWeb, "T405") {
		t.Fatalf("shadowed expect parameter must stay quiet, got %+v", shadowWeb.Findings)
	}
	// JS empty array is truthy (581.1).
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
  expect(1).toBe(1);
});
`, WebConfig{})
	if noCfg.Unread == nil || noCfg.Unread.Reason != ReasonNoCheckRecognized {
		t.Fatalf("expected unread without jest/vitest config, got %+v", noCfg)
	}

	// Importless expect WITH vitest config recognizes check and reports T405 on expect(1).toBe(1).
	withCfg := scanLang(t, "a.test.ts", `test("x", () => {
  expect(1).toBe(1);
});
`, WebConfig{HasVitest: true})
	if !hasRule(withCfg, "T405") {
		t.Fatalf("expected T405 with vitest config, got %+v (checks=%d)", withCfg.Findings, len(withCfg.Checks))
	}

	// Computed comparison under vitest config is quiet and read.
	ctrl := scanLang(t, "a.test.tsx", `test("x", () => {
  expect(compute()).toBe(1);
});
`, WebConfig{HasVitest: true})
	assertQuietAndRead(t, ctrl, "T405")

	// 583: mixed kinds (expect(true).toBe(1)) must be quiet and read.
	mixed := scanLang(t, "a.test.js", `import { expect } from "vitest";
test("mixed", () => {
  expect(true).toBe(1);
});
`, WebConfig{})
	assertQuietAndRead(t, mixed, "T405")

	// Ternary: `x ? a : 4` matches, `x ? a : true` is quiet (581.2).
	ternMatch := scanLang(t, "a.test.js", `import { expect } from "vitest";
test("t", () => {
  expect(cond ? a === b : 4).toBeTruthy();
});
`, WebConfig{})
	if !hasRule(ternMatch, "T405") {
		t.Fatalf("expected T405 on ternary else 4, got %+v (checks=%d)", ternMatch.Findings, len(ternMatch.Checks))
	}
	ternQuiet := scanLang(t, "a.test.js", `import { expect } from "vitest";
test("t", () => {
  expect(cond ? a === b : true).toBeTruthy();
});
`, WebConfig{})
	assertQuietAndRead(t, ternQuiet, "T405")
}

func TestRustChecksAndT405(t *testing.T) {
	match := scanLang(t, "tests/a.rs", `#[test]
fn const_eq() {
    assert_eq!(1, 1);
}
`, WebConfig{})
	if !hasRule(match, "T405") {
		t.Fatalf("expected T405 on assert_eq!(1, 1), got %+v (checks=%d)", match.Findings, len(match.Checks))
	}

	ctrl := scanLang(t, "tests/a.rs", `#[test]
fn computed_eq() {
    assert_eq!(compute(), 1);
}
`, WebConfig{})
	assertQuietAndRead(t, ctrl, "T405")

	// 588.1: assertion in product code (src/lib.rs) is NOT judged;
	// assertion inside #[cfg(test)] mod tests or #[test] fn IS judged.
	prod := scanLang(t, "src/lib.rs", `pub fn run() {
    assert_eq!(1, 1);
}
`, WebConfig{})
	if len(prod.Checks) != 0 || hasRule(prod, "T405") {
		t.Fatalf("product assert! in src/lib.rs must not be judged (588.1), got checks=%d findings=%+v", len(prod.Checks), prod.Findings)
	}
	modTest := scanLang(t, "src/lib.rs", `pub fn run() {}
#[cfg(test)]
mod tests {
    #[test]
    fn bad() {
        assert_eq!(1, 1);
    }
}
`, WebConfig{})
	if !hasRule(modTest, "T405") {
		t.Fatalf("expected T405 inside #[cfg(test)] mod tests in src/lib.rs (588.1), got %+v (checks=%d)", modTest.Findings, len(modTest.Checks))
	}
}
