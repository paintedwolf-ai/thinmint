package graph

import (
	"slices"
	"testing"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func TestSwiftXCTestAndSwiftTestingSameRoles(t *testing.T) {
	cases := []struct {
		name string
		fw   string
		src  string
	}{
		{
			name: "xctest equal",
			fw:   "xctest",
			src: `import XCTest
final class CalcTests: XCTestCase {
  func testCheck() {
    XCTAssertEqual(f(1), 3)
  }
}`,
		},
		{
			name: "xctest equal with message",
			fw:   "xctest",
			src: `import XCTest
final class CalcTests: XCTestCase {
  func testCheck() {
    XCTAssertEqual(f(1), 3, "mismatch")
  }
}`,
		},
		{
			name: "xctest equal with accuracy label",
			fw:   "xctest",
			src: `import XCTest
final class CalcTests: XCTestCase {
  func testCheck() {
    XCTAssertEqual(f(1), 3, accuracy: 0.01)
  }
}`,
		},
		{
			name: "xctest module qualified",
			fw:   "xctest",
			src: `import XCTest
final class CalcTests: XCTestCase {
  func testCheck() {
    XCTest.XCTAssertEqual(f(1), 3)
  }
}`,
		},
		{
			name: "swift testing expect",
			fw:   "swift-testing",
			src: `import Testing
@Test func check() {
  #expect(f(1) == 3)
}`,
		},
		{
			name: "swift testing expect with comment and sourceLocation",
			fw:   "swift-testing",
			src: `import Testing
@Test func check() {
  #expect(f(1) == 3, "mismatch", sourceLocation: loc)
}`,
		},
		{
			name: "swift testing require",
			fw:   "swift-testing",
			src: `import Testing
@Test func check() throws {
  try #require(f(1) == 3)
}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tests := withTables(t, fw.Builtin(), map[string]string{"CalcTests.swift": tc.src})
			if len(tests) != 1 {
				t.Fatalf("got %d tests, want 1", len(tests))
			}
			x := tests[0]
			if x.Framework != tc.fw {
				t.Errorf("framework = %q, want %q", x.Framework, tc.fw)
			}
			if len(x.Checks) != 1 {
				t.Fatalf("checks = %+v, want 1", x.Checks)
			}
			c := x.Checks[0]
			if c.Kind != "equal" || len(c.Operands) != 2 {
				t.Fatalf("check = %+v, want equal with 2 operands", c)
			}
			if c.Operands[0].Name != "f" || c.Operands[1].Raw != "3" {
				t.Errorf("operands = (%s, %s), want actual=f expected=3", c.Operands[0].Name, c.Operands[1].Raw)
			}
		})
	}
}

func TestSwiftFatalityRequireVsExpect(t *testing.T) {
	t.Run("require is fatal and expect is nonfatal", func(t *testing.T) {
		src := `import Testing
@Test func flags() throws {
  #expect(f(1) == 3)
  try #require(g(2) == 4)
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"FatalTests.swift": src})
		if len(tests) != 1 || len(tests[0].Checks) != 2 {
			t.Fatalf("got tests=%d checks=%+v", len(tests), tests[0].Checks)
		}
		if tests[0].Checks[0].Fatal {
			t.Errorf("#expect must be nonfatal, got Fatal=true")
		}
		if !tests[0].Checks[1].Fatal {
			t.Errorf("#require must be fatal, got Fatal=false")
		}
	})

	t.Run("fatal require stops execution before unreachable check", func(t *testing.T) {
		pos := `import Testing
@Test func stop() throws {
  try #require(false)
  #expect(f(1) == 3)
}`
		ctrl := `import Testing
@Test func cont() throws {
  if false {
    try #require(false)
  }
  #expect(f(1) == 3)
}`
		posTests := withTables(t, fw.Builtin(), map[string]string{"StopTests.swift": pos})
		if hasPathWithEqualCheck(posTests) {
			t.Errorf("unreachable #expect after fatal #require(false) should not appear on any path")
		}
		ctrlTests := withTables(t, fw.Builtin(), map[string]string{"StopTests.swift": ctrl})
		if !hasPathWithEqualCheck(ctrlTests) {
			t.Errorf("reachable #expect in control should appear on a path")
		}
	})

	t.Run("xctest XCTFail is nonfatal", func(t *testing.T) {
		src := `import XCTest
final class NonfatalTests: XCTestCase {
  func testContinue() {
    XCTFail("first")
    XCTAssertEqual(f(1), 3)
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"NonfatalTests.swift": src})
		if !hasPathWithEqualCheck(tests) {
			t.Errorf("XCTFail is nonfatal; subsequent XCTAssertEqual should remain reachable")
		}
	})
}

func TestSwiftUnwrapAndThrowsChecks(t *testing.T) {
	t.Run("let try #require unwraps and propagates value", func(t *testing.T) {
		src := `import Testing
@Test func unwrap() throws {
  let v = try #require(f(1))
  #expect(v == 3)
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"UnwrapTests.swift": src})
		if len(tests) != 1 || len(tests[0].Checks) != 2 {
			t.Fatalf("got tests=%d checks=%+v, want 2 checks", len(tests), tests[0].Checks)
		}
		if tests[0].Checks[0].Kind != "present" || !tests[0].Checks[0].Fatal {
			t.Errorf("first check = %+v, want fatal present", tests[0].Checks[0])
		}
		if !hasEqualCallLiteral(tests, "f", "3") {
			t.Errorf("unwrapped binding did not propagate f(1) to #expect(v == 3)")
		}
	})

	t.Run("let try XCTUnwrap unwraps and propagates value", func(t *testing.T) {
		src := `import XCTest
final class UnwrapTests: XCTestCase {
  func testUnwrap() throws {
    let v = try XCTUnwrap(f(1))
    XCTAssertEqual(v, 3)
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"UnwrapTests.swift": src})
		if len(tests) != 1 || len(tests[0].Checks) != 2 {
			t.Fatalf("got tests=%d checks=%+v, want 2 checks", len(tests), tests[0].Checks)
		}
		if tests[0].Checks[0].Kind != "present" || !tests[0].Checks[0].Fatal {
			t.Errorf("first check = %+v, want fatal present", tests[0].Checks[0])
		}
		if !hasEqualCallLiteral(tests, "f", "3") {
			t.Errorf("XCTUnwrap binding did not propagate f(1)")
		}
	})

	t.Run("expect throws and XCTAssertThrowsError", func(t *testing.T) {
		src := `import Testing
@Test func throwsCheck() {
  #expect(throws: MyError.self) {
    try boom()
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"ThrowsTests.swift": src})
		if len(tests) != 1 || len(tests[0].Checks) != 1 || tests[0].Checks[0].Kind != "throws" {
			t.Fatalf("got checks=%+v, want throws", tests[0].Checks)
		}

		xcSrc := `import XCTest
final class XCThrowsTests: XCTestCase {
  func testThrows() {
    XCTAssertThrowsError(try boom())
  }
}`
		xcTests := withTables(t, fw.Builtin(), map[string]string{"XCThrowsTests.swift": xcSrc})
		if len(xcTests) != 1 || len(xcTests[0].Checks) != 1 || xcTests[0].Checks[0].Kind != "throws" {
			t.Fatalf("got xc checks=%+v, want throws", xcTests[0].Checks)
		}
	})
}

func TestSwiftSetupScopeAndRows(t *testing.T) {
	t.Run("xctest setUpWithError and local base inheritance", func(t *testing.T) {
		src := `import XCTest
class BaseTests: XCTestCase {
  var val: Int = 0
  override func setUpWithError() throws {
    self.val = f(1)
  }
}
final class ChildTests: BaseTests {
  func testReads() {
    XCTAssertEqual(val, 3)
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"BaseTests.swift": src})
		if len(tests) != 1 || !hasEqualCallLiteral(tests, "f", "3") {
			t.Fatalf("expected setup value flow from local base class, got tests=%d", len(tests))
		}
	})

	t.Run("swift testing suite init setup", func(t *testing.T) {
		src := `import Testing
@Suite struct SuiteTests {
  let val: Int
  init() {
    self.val = f(1)
  }
  @Test func reads() {
    #expect(val == 3)
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"SuiteTests.swift": src})
		if len(tests) != 1 || !hasEqualCallLiteral(tests, "f", "3") {
			t.Fatalf("expected init() setup value flow, got tests=%d", len(tests))
		}
	})

	t.Run("untracked superclass records inherited setup unknown", func(t *testing.T) {
		src := `import XCTest
final class DerivedTests: ExternalBaseTestCase {
  func testSomething() {
    XCTAssertEqual(f(1), 3)
  }
}`
		// ExternalBaseTestCase is not known to inherit XCTestCase unless @Test is used;
		// test with @Test on a class with an untracked superclass.
		src2 := `import Testing
final class DerivedTests: ExternalBase {
  @Test func something() {
    #expect(f(1) == 3)
  }
}`
		_ = src
		tests := withTables(t, fw.Builtin(), map[string]string{"DerivedTests.swift": src2})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		if !swiftHasUnknown(tests[0], "inherited setup") {
			t.Errorf("expected inherited setup unknown, got %+v", tests[0].Unknowns)
		}
	})

	t.Run("declared rows literal vs dynamic control", func(t *testing.T) {
		lit := `import Testing
@Test(arguments: [1, 2])
func single(x: Int) {
  #expect(f(x) == x)
}`
		litTests := withTables(t, fw.Builtin(), map[string]string{"RowsTests.swift": lit})
		if len(litTests) != 2 {
			t.Fatalf("got %d row tests, want 2", len(litTests))
		}

		dyn := `import Testing
@Test(arguments: dynamicInputs)
func dynamicRows(x: Int) {
  #expect(f(x) == 3)
}`
		dynTests := withTables(t, fw.Builtin(), map[string]string{"RowsTests.swift": dyn})
		if len(dynTests) != 1 || !swiftHasUnknown(dynTests[0], "unsupported declaration") {
			t.Errorf("expected unsupported declaration unknown for dynamic arguments, got tests=%d unknowns=%+v", len(dynTests), dynTests[0].Unknowns)
		}
	})
}

func TestSwiftStopBoundaries(t *testing.T) {
	t.Run("throws test whose thrown error is the only signal", func(t *testing.T) {
		pos := `import XCTest
final class ThrowsOnlyTests: XCTestCase {
  func testNoThrow() throws {
    _ = try risky()
  }
}`
		ctrl := `import XCTest
final class ThrowsOnlyTests: XCTestCase {
  func testWithCheck() throws {
    let v = try risky()
    XCTAssertEqual(v, 3)
  }
}`
		posTests := withTables(t, fw.Builtin(), map[string]string{"ThrowsOnlyTests.swift": pos})
		if len(posTests) != 1 || !swiftHasUnknown(posTests[0], "throws test without explicit check") {
			t.Fatalf("expected throws-only test to stay unresolved, got %+v", posTests[0].Unknowns)
		}
		ctrlTests := withTables(t, fw.Builtin(), map[string]string{"ThrowsOnlyTests.swift": ctrl})
		if len(ctrlTests) != 1 || swiftHasUnknown(ctrlTests[0], "throws test without explicit check") {
			t.Fatalf("throws test with explicit check should not emit throws-only unknown, got %+v", ctrlTests[0].Unknowns)
		}
	})

	t.Run("async sequence with opaque producer", func(t *testing.T) {
		pos := `import Testing
@Test func streamCheck() async {
  for await item in opaqueStream {
    #expect(item > 0)
  }
}`
		ctrl := `import Testing
@Test func syncCheck() {
  for item in items {
    #expect(item > 0)
  }
}`
		posTests := withTables(t, fw.Builtin(), map[string]string{"AsyncTests.swift": pos})
		if len(posTests) != 1 || !swiftHasUnknown(posTests[0], "async sequence") {
			t.Fatalf("expected async sequence unknown, got %+v", posTests[0].Unknowns)
		}
		ctrlTests := withTables(t, fw.Builtin(), map[string]string{"AsyncTests.swift": ctrl})
		if len(ctrlTests) != 1 || swiftHasUnknown(ctrlTests[0], "async sequence") {
			t.Fatalf("sync loop should not emit async sequence unknown, got %+v", ctrlTests[0].Unknowns)
		}
	})

	t.Run("user macro stays unresolved", func(t *testing.T) {
		pos := `import Testing
@Test func macroCheck() {
  #customVerify(f(1) == 3)
}`
		ctrl := `import Testing
@Test func builtinCheck() {
  #expect(f(1) == 3)
}`
		posTests := withTables(t, fw.Builtin(), map[string]string{"MacroTests.swift": pos})
		if len(posTests) != 1 || !swiftHasUnknown(posTests[0], "macro expansion") {
			t.Fatalf("expected macro expansion unknown for user macro, got %+v", posTests[0].Unknowns)
		}
		ctrlTests := withTables(t, fw.Builtin(), map[string]string{"MacroTests.swift": ctrl})
		if len(ctrlTests) != 1 || swiftHasUnknown(ctrlTests[0], "macro expansion") {
			t.Fatalf("bound #expect should not emit macro expansion unknown, got %+v", ctrlTests[0].Unknowns)
		}
	})

	t.Run("unlisted call reaches arguments while other claims stand", func(t *testing.T) {
		src := `import Testing
@Test func mixed() {
  let a = f(1)
  let b = g(2)
  customCheck(a)
  #expect(b == 3)
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"MixedTests.swift": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		if !hasEqualCallLiteral(tests, "g", "3") {
			t.Errorf("claim about g(2) == 3 should stand alongside unlisted customCheck(a)")
		}
	})
}

func TestSwiftCommonControls(t *testing.T) {
	t.Run("wrong or missing import does not bind", func(t *testing.T) {
		src := `import OtherTesting
@Test func notBound() {
  #expect(f(1) == 3)
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"WrongImportTests.swift": src})
		if len(tests) != 0 {
			t.Errorf("unimported Testing should not discover @Test, got %d tests", len(tests))
		}
	})

	t.Run("unrelated class and shadowed method", func(t *testing.T) {
		src := `import XCTest
class PlainClass {
  func testNotXCTest() { XCTAssertEqual(f(1), 3) }
}
final class ShadowTests: XCTestCase {
  func XCTAssertEqual(_ a: Int, _ b: Int) {}
  func testShadowed() {
    XCTAssertEqual(f(1), 3)
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"ShadowTests.swift": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1 (only ShadowTests.testShadowed)", len(tests))
		}
		if len(tests[0].Checks) != 0 {
			t.Errorf("local XCTAssertEqual method should shadow XCTest.XCTAssertEqual, got checks=%+v", tests[0].Checks)
		}
	})

	t.Run("shadowed Test type and shadowed XCTest variable", func(t *testing.T) {
		src := `import Testing
struct Test {}
@Test func shadowedAttr() { #expect(f(1) == 3) }`
		tests := withTables(t, fw.Builtin(), map[string]string{"ShadowAttrTests.swift": src})
		if len(tests) != 0 {
			t.Errorf("local struct Test should shadow @Test, got %d tests", len(tests))
		}

		src2 := `import XCTest
final class ShadowModTests: XCTestCase {
  func testShadowVar() {
    let XCTest = makeHelper()
    XCTest.XCTAssertEqual(f(1), 3)
  }
}`
		tests2 := withTables(t, fw.Builtin(), map[string]string{"ShadowModTests.swift": src2})
		if len(tests2) != 1 || len(tests2[0].Checks) != 0 {
			t.Errorf("local variable XCTest should shadow XCTest.XCTAssertEqual, got checks=%+v", tests2[0].Checks)
		}
	})

	t.Run("message-only argument is not equal check", func(t *testing.T) {
		src := `import XCTest
final class MsgOnlyTests: XCTestCase {
  func testMsgOnly() {
    XCTAssertEqual("only message")
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"MsgOnlyTests.swift": src})
		if len(tests) != 1 || len(tests[0].Checks) != 1 {
			t.Fatalf("got tests=%d checks=%+v", len(tests), tests[0].Checks)
		}
		if tests[0].Checks[0].Kind == "equal" {
			t.Errorf("single-argument XCTAssertEqual must not lower as equal")
		}
	})

	t.Run("skipped tests via disabled trait and XCTSkipIf", func(t *testing.T) {
		src := `import Testing
@Suite(.disabled("wip")) struct SkippedSuite {
  @Test func a() { #expect(f(1) == 3) }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"SkipTests.swift": src})
		if len(tests) != 1 || !tests[0].Skipped {
			t.Errorf("expected suite-level .disabled to mark test skipped")
		}

		xcSrc := `import XCTest
final class XCSkipTests: XCTestCase {
  func testSkip() throws {
    try XCTSkipIf(cond)
    XCTAssertEqual(f(1), 3)
  }
}`
		xcTests := withTables(t, fw.Builtin(), map[string]string{"XCSkipTests.swift": xcSrc})
		if len(xcTests) != 1 || !xcTests[0].Skipped {
			t.Errorf("expected XCTSkipIf to mark test skipped")
		}
	})

	t.Run("wrapper that swaps or drops arguments", func(t *testing.T) {
		src := `import XCTest
final class WrapperTests: XCTestCase {
  func assertSwapped(_ a: Int, _ b: Int) {
    XCTAssertEqual(b, a)
  }
  func assertDrops(_ a: Int, _ b: Int) {
    XCTAssertEqual(a, a)
  }
  func testSwapped() {
    assertSwapped(3, f(1))
  }
  func testDropped() {
    assertDrops(3, f(1))
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"WrapperTests.swift": src})
		if len(tests) != 2 {
			t.Fatalf("got %d tests, want 2", len(tests))
		}
		var swapped, dropped *Test
		for _, x := range tests {
			switch x.Name {
			case "WrapperTests.testSwapped":
				swapped = x
			case "WrapperTests.testDropped":
				dropped = x
			}
		}
		if swapped == nil || !hasEqualCallLiteral([]*Test{swapped}, "f", "3") {
			t.Errorf("swapped wrapper should bind actual=f(1), expected=3")
		}
		if dropped == nil || hasEqualCallLiteral([]*Test{dropped}, "f", "3") {
			t.Errorf("dropped wrapper should NOT bind f(1) == 3")
		}
	})
}

func swiftHasUnknown(x *Test, reason string) bool {
	return slices.ContainsFunc(x.Unknowns, func(u *Unknown) bool {
		return u.Reason == reason
	})
}
