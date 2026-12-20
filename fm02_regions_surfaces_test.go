package main

import (
	"testing"
)

// TestFM02RegionsExitsAcrossSurfaces verifies unconditional return (T409 via
// check.after_exit), conditional bypass (T622 via path.conditional +
// path.unchecked_success + path.checked_success), conditional early return
// (clears T409 because exit is conditional and clears T622 via path.early_return),
// and unresolved callbacks (clears T409) through full production rule selection
// across all 13 registered language surfaces.
func TestFM02RegionsExitsAcrossSurfaces(t *testing.T) {
	type surfaceCase struct {
		surface          string
		path             string
		uncondReturnPos  string
		uncondReturnCtrl string
		condBypassPos    string
		condBypassCtrl   string
		condExitCtrl     string
		unresolvedCbCtrl string
	}

	surfaces := []surfaceCase{
		{
			surface:          "go",
			path:             "regions_test.go",
			uncondReturnPos:  "package p\nimport \"testing\"\nfunc TestRet(t *testing.T) { x := f(1); return; if x != 3 { t.Fatal() } }\n",
			uncondReturnCtrl: "package p\nimport \"testing\"\nfunc TestRet(t *testing.T) { x := f(1); if x != 3 { t.Fatal() } }\n",
			condBypassPos:    "package p\nimport \"testing\"\nfunc TestBypass(t *testing.T) { x := f(1); if ready() { if x != 3 { t.Fatal() } } }\n",
			condBypassCtrl:   "package p\nimport \"testing\"\nfunc TestBypass(t *testing.T) { x := f(1); if ready() { if x != 3 { t.Fatal() } } else { if x != 4 { t.Fatal() } } }\n",
			condExitCtrl:     "package p\nimport \"testing\"\nfunc TestCond(t *testing.T) { x := f(1); if ready() { return }; if x != 3 { t.Fatal() } }\n",
			unresolvedCbCtrl: "package p\nimport \"testing\"\nfunc TestCb(t *testing.T) { withRunner(func() { if f(1) != 3 { t.Fatal() } }) }\n",
		},
		{
			surface:          "py",
			path:             "test_regions.py",
			uncondReturnPos:  "def test_ret():\n    x = f(1)\n    return\n    assert x == 3\n",
			uncondReturnCtrl: "def test_ret():\n    x = f(1)\n    assert x == 3\n",
			condBypassPos:    "def test_bypass():\n    x = f(1)\n    if ready():\n        assert x == 3\n",
			condBypassCtrl:   "def test_bypass():\n    x = f(1)\n    if ready():\n        assert x == 3\n    else:\n        assert x == 4\n",
			condExitCtrl:     "def test_cond():\n    x = f(1)\n    if ready():\n        return\n    assert x == 3\n",
			unresolvedCbCtrl: "def test_cb():\n    def verify():\n        assert f(1) == 3\n    with_runner(verify)\n",
		},
		{
			surface:          "js",
			path:             "regions.test.js",
			uncondReturnPos:  "test('ret', () => { const x = f(1); return; expect(x).toBe(3); });\n",
			uncondReturnCtrl: "test('ret', () => { const x = f(1); expect(x).toBe(3); });\n",
			condBypassPos:    "test('bypass', () => { const x = f(1); if (ready()) { expect(x).toBe(3); } });\n",
			condBypassCtrl:   "test('bypass', () => { const x = f(1); if (ready()) { expect(x).toBe(3); } else { expect(x).toBe(4); } });\n",
			condExitCtrl:     "test('cond', () => { const x = f(1); if (ready()) { return; } expect(x).toBe(3); });\n",
			unresolvedCbCtrl: "test('cb', () => { withRunner(() => { expect(f(1)).toBe(3); }); });\n",
		},
		{
			surface:          "ts",
			path:             "regions.test.ts",
			uncondReturnPos:  "test('ret', () => { const x: number = f(1); return; expect(x).toBe(3); });\n",
			uncondReturnCtrl: "test('ret', () => { const x: number = f(1); expect(x).toBe(3); });\n",
			condBypassPos:    "test('bypass', () => { const x: number = f(1); if (ready()) { expect(x).toBe(3); } });\n",
			condBypassCtrl:   "test('bypass', () => { const x: number = f(1); if (ready()) { expect(x).toBe(3); } else { expect(x).toBe(4); } });\n",
			condExitCtrl:     "test('cond', () => { const x: number = f(1); if (ready()) { return; } expect(x).toBe(3); });\n",
			unresolvedCbCtrl: "test('cb', () => { withRunner(() => { expect(f(1)).toBe(3); }); });\n",
		},
		{
			surface:          "tsx",
			path:             "regions.test.tsx",
			uncondReturnPos:  "test('ret', () => { const x: number = f(1); return; expect(x).toBe(3); });\n",
			uncondReturnCtrl: "test('ret', () => { const x: number = f(1); expect(x).toBe(3); });\n",
			condBypassPos:    "test('bypass', () => { const x: number = f(1); if (ready()) { expect(x).toBe(3); } });\n",
			condBypassCtrl:   "test('bypass', () => { const x: number = f(1); if (ready()) { expect(x).toBe(3); } else { expect(x).toBe(4); } });\n",
			condExitCtrl:     "test('cond', () => { const x: number = f(1); if (ready()) { return; } expect(x).toBe(3); });\n",
			unresolvedCbCtrl: "test('cb', () => { withRunner(() => { expect(f(1)).toBe(3); }); });\n",
		},
		{
			surface:          "rs",
			path:             "regions_test.rs",
			uncondReturnPos:  "#[test]\nfn ret() { let x = f(1); return; assert_eq!(x, 3); }\n",
			uncondReturnCtrl: "#[test]\nfn ret() { let x = f(1); assert_eq!(x, 3); }\n",
			condBypassPos:    "#[test]\nfn bypass() { let x = f(1); if ready() { assert_eq!(x, 3); } }\n",
			condBypassCtrl:   "#[test]\nfn bypass() { let x = f(1); if ready() { assert_eq!(x, 3); } else { assert_eq!(x, 4); } }\n",
			condExitCtrl:     "#[test]\nfn cond() { let x = f(1); if ready() { return; } assert_eq!(x, 3); }\n",
			unresolvedCbCtrl: "#[test]\nfn cb() { with_runner(|| { assert_eq!(f(1), 3); }); }\n",
		},
		{
			surface:          "java",
			path:             "RegionsTest.java",
			uncondReturnPos:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RegionsTest {\n  @Test void ret() { int x = f(1); return; assertEquals(3, x); }\n}\n",
			uncondReturnCtrl: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RegionsTest {\n  @Test void ret() { int x = f(1); assertEquals(3, x); }\n}\n",
			condBypassPos:    "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RegionsTest {\n  @Test void bypass() { int x = f(1); if (ready()) { assertEquals(3, x); } }\n}\n",
			condBypassCtrl:   "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RegionsTest {\n  @Test void bypass() { int x = f(1); if (ready()) { assertEquals(3, x); } else { assertEquals(4, x); } }\n}\n",
			condExitCtrl:     "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RegionsTest {\n  @Test void cond() { int x = f(1); if (ready()) { return; } assertEquals(3, x); }\n}\n",
			unresolvedCbCtrl: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RegionsTest {\n  @Test void cb() { withRunner(() -> { assertEquals(3, f(1)); }); }\n}\n",
		},
		{
			surface:          "kt",
			path:             "RegionsTest.kt",
			uncondReturnPos:  "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass RegionsTest {\n  @Test fun ret() { val x = f(1); return; assertEquals(3, x) }\n}\n",
			uncondReturnCtrl: "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass RegionsTest {\n  @Test fun ret() { val x = f(1); assertEquals(3, x) }\n}\n",
			condBypassPos:    "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass RegionsTest {\n  @Test fun bypass() { val x = f(1); if (ready()) { assertEquals(3, x) } }\n}\n",
			condBypassCtrl:   "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass RegionsTest {\n  @Test fun bypass() { val x = f(1); if (ready()) { assertEquals(3, x) } else { assertEquals(4, x) } }\n}\n",
			condExitCtrl:     "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass RegionsTest {\n  @Test fun cond() { val x = f(1); if (ready()) { return }; assertEquals(3, x) }\n}\n",
			unresolvedCbCtrl: "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass RegionsTest {\n  @Test fun cb() { withRunner { assertEquals(3, f(1)) } }\n}\n",
		},
		{
			surface:          "cs",
			path:             "RegionsTests.cs",
			uncondReturnPos:  "using Xunit;\npublic class RegionsTests {\n  [Fact] public void Ret() { var x = f(1); return; Assert.Equal(3, x); }\n}\n",
			uncondReturnCtrl: "using Xunit;\npublic class RegionsTests {\n  [Fact] public void Ret() { var x = f(1); Assert.Equal(3, x); }\n}\n",
			condBypassPos:    "using Xunit;\npublic class RegionsTests {\n  [Fact] public void Bypass() { var x = f(1); if (ready()) { Assert.Equal(3, x); } }\n}\n",
			condBypassCtrl:   "using Xunit;\npublic class RegionsTests {\n  [Fact] public void Bypass() { var x = f(1); if (ready()) { Assert.Equal(3, x); } else { Assert.Equal(4, x); } }\n}\n",
			condExitCtrl:     "using Xunit;\npublic class RegionsTests {\n  [Fact] public void Cond() { var x = f(1); if (ready()) { return; } Assert.Equal(3, x); }\n}\n",
			unresolvedCbCtrl: "using Xunit;\npublic class RegionsTests {\n  [Fact] public void Cb() { withRunner(() => { Assert.Equal(3, f(1)); }); }\n}\n",
		},
		{
			surface:          "cpp",
			path:             "regions_test.cc",
			uncondReturnPos:  "#include <gtest/gtest.h>\nTEST(Regions, Ret) { int x = f(1); return; EXPECT_EQ(x, 3); }\n",
			uncondReturnCtrl: "#include <gtest/gtest.h>\nTEST(Regions, Ret) { int x = f(1); EXPECT_EQ(x, 3); }\n",
			condBypassPos:    "#include <gtest/gtest.h>\nTEST(Regions, Bypass) { int x = f(1); if (ready()) { EXPECT_EQ(x, 3); } }\n",
			condBypassCtrl:   "#include <gtest/gtest.h>\nTEST(Regions, Bypass) { int x = f(1); if (ready()) { EXPECT_EQ(x, 3); } else { EXPECT_EQ(x, 4); } }\n",
			condExitCtrl:     "#include <gtest/gtest.h>\nTEST(Regions, Cond) { int x = f(1); if (ready()) { return; } EXPECT_EQ(x, 3); }\n",
			unresolvedCbCtrl: "#include <gtest/gtest.h>\nTEST(Regions, Cb) { with_runner([&]() { EXPECT_EQ(f(1), 3); }); }\n",
		},
		{
			surface:          "php",
			path:             "RegionsTest.php",
			uncondReturnPos:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass RegionsTest extends TestCase {\n  public function testRet(): void { $x = f(1); return; $this->assertEquals(3, $x); }\n}\n",
			uncondReturnCtrl: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass RegionsTest extends TestCase {\n  public function testRet(): void { $x = f(1); $this->assertEquals(3, $x); }\n}\n",
			condBypassPos:    "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass RegionsTest extends TestCase {\n  public function testBypass(): void { $x = f(1); if (ready()) { $this->assertEquals(3, $x); } }\n}\n",
			condBypassCtrl:   "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass RegionsTest extends TestCase {\n  public function testBypass(): void { $x = f(1); if (ready()) { $this->assertEquals(3, $x); } else { $this->assertEquals(4, $x); } }\n}\n",
			condExitCtrl:     "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass RegionsTest extends TestCase {\n  public function testCond(): void { $x = f(1); if (ready()) { return; } $this->assertEquals(3, $x); }\n}\n",
			unresolvedCbCtrl: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass RegionsTest extends TestCase {\n  public function testCb(): void { with_runner(function () { $this->assertEquals(3, f(1)); }); }\n}\n",
		},
		{
			surface:          "rb",
			path:             "regions_spec.rb",
			uncondReturnPos:  "RSpec.describe 'regions' do\n  it 'ret' do\n    x = f(1)\n    return\n    expect(x).to eq(3)\n  end\nend\n",
			uncondReturnCtrl: "RSpec.describe 'regions' do\n  it 'ret' do\n    x = f(1)\n    expect(x).to eq(3)\n  end\nend\n",
			condBypassPos:    "RSpec.describe 'regions' do\n  it 'bypass' do\n    x = f(1)\n    if ready()\n      expect(x).to eq(3)\n    end\n  end\nend\n",
			condBypassCtrl:   "RSpec.describe 'regions' do\n  it 'bypass' do\n    x = f(1)\n    if ready()\n      expect(x).to eq(3)\n    else\n      expect(x).to eq(4)\n    end\n  end\nend\n",
			condExitCtrl:     "RSpec.describe 'regions' do\n  it 'cond' do\n    x = f(1)\n    if ready()\n      return\n    end\n    expect(x).to eq(3)\n  end\nend\n",
			unresolvedCbCtrl: "RSpec.describe 'regions' do\n  it 'cb' do\n    with_runner { expect(f(1)).to eq(3) }\n  end\nend\n",
		},
		{
			surface:          "swift",
			path:             "RegionsTests.swift",
			uncondReturnPos:  "import XCTest\nfinal class RegionsTests: XCTestCase {\n  func testRet() { let x = f(1); return; XCTAssertEqual(x, 3) }\n}\n",
			uncondReturnCtrl: "import XCTest\nfinal class RegionsTests: XCTestCase {\n  func testRet() { let x = f(1); XCTAssertEqual(x, 3) }\n}\n",
			condBypassPos:    "import XCTest\nfinal class RegionsTests: XCTestCase {\n  func testBypass() { let x = f(1); if ready() { XCTAssertEqual(x, 3) } }\n}\n",
			condBypassCtrl:   "import XCTest\nfinal class RegionsTests: XCTestCase {\n  func testBypass() { let x = f(1); if ready() { XCTAssertEqual(x, 3) } else { XCTAssertEqual(x, 4) } }\n}\n",
			condExitCtrl:     "import XCTest\nfinal class RegionsTests: XCTestCase {\n  func testCond() { let x = f(1); if ready() { return }; XCTAssertEqual(x, 3) }\n}\n",
			unresolvedCbCtrl: "import XCTest\nfinal class RegionsTests: XCTestCase {\n  func testCb() { withRunner { XCTAssertEqual(f(1), 3) } }\n}\n",
		},
	}

	if len(surfaces) != 13 {
		t.Fatalf("expected 13 surfaces, got %d", len(surfaces))
	}

	for _, sc := range surfaces {
		sc := sc
		t.Run(sc.surface, func(t *testing.T) {
			// 1. Unconditional return before check -> T409; control clears.
			rPos := lossScan(t, nil, map[string]string{sc.path: sc.uncondReturnPos})
			if !hasRule(rPos, "T409") {
				t.Errorf("%s unconditional return: expected T409, got %+v", sc.surface, rPos.Groups)
			}
			rCtrl := lossScan(t, nil, map[string]string{sc.path: sc.uncondReturnCtrl})
			if hasRule(rCtrl, "T409") {
				t.Errorf("%s unconditional return control: unexpected T409", sc.surface)
			}

			// 2. Conditional bypass (no early return) -> T622; both-branch control clears.
			bPos := lossScan(t, nil, map[string]string{sc.path: sc.condBypassPos})
			if !hasRule(bPos, "T622") {
				t.Errorf("%s conditional bypass: expected T622, got %+v", sc.surface, bPos.Groups)
			}
			bCtrl := lossScan(t, nil, map[string]string{sc.path: sc.condBypassCtrl})
			if hasRule(bCtrl, "T622") {
				t.Errorf("%s conditional bypass control: unexpected T622", sc.surface)
			}

			// 3. Conditional early return -> clears T409 (not unconditional) and T622 (early_return).
			cCtrl := lossScan(t, nil, map[string]string{sc.path: sc.condExitCtrl})
			if hasRule(cCtrl, "T409") {
				t.Errorf("%s conditional early return: must not fire T409", sc.surface)
			}
			if hasRule(cCtrl, "T622") {
				t.Errorf("%s conditional early return: must not fire T622", sc.surface)
			}

			// 4. Unresolved callback passed to opaque helper -> must NOT fire T409.
			cbCtrl := lossScan(t, nil, map[string]string{sc.path: sc.unresolvedCbCtrl})
			if hasRule(cbCtrl, "T409") {
				t.Errorf("%s unresolved callback control: unexpected T409", sc.surface)
			}
		})
	}
}
