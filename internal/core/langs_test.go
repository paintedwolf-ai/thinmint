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
}

func TestWebChecksAndT405(t *testing.T) {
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
}
