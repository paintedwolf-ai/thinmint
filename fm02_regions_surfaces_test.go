package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

const fm02ReachabilityProbeRules = `schema: thinmint.rules/v1
rules:
- id: P_AFTER_EXIT
  title: Probe check after exit
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      call: [check.after_exit, test, item]
  witness: source_span
  risk: probe
  advice: probe
- id: P_REACHABLE
  title: Probe reachable check
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      fact: [reachable, item]
  witness: source_span
  risk: probe
  advice: probe
- id: P_COND_REACHABLE
  title: Probe conditional exit leaves check reachable on continuing path
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      all:
      - exists:
          from: test.paths
          as: early
          where:
            all:
            - call: [path.early_return, early]
            - call: [path.conditional, early]
            - call: [path.successful, test, early]
      - exists:
          from: test.paths
          as: cont
          where:
            all:
            - call: [path.successful, test, cont]
            - fact: [contains, cont.checks, item]
  witness: source_span
  risk: probe
  advice: probe
`

func scanWithProbe(t *testing.T, probePath string, files map[string]string) (*engine.Report, *engine.Report) {
	t.Helper()
	scanRevisions(t, map[string]string{"README": "fixture\n"}, files)
	bundledPlan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	probePlan, err := compile(probePath, false)
	if err != nil {
		t.Fatal(err)
	}
	opts := engine.Options{Diagnostics: true, Severity: "low", Workers: 1}
	bundledRep, err := engine.Scan(bundledPlan, opts)
	if err != nil {
		t.Fatal(err)
	}
	probeRep, err := engine.Scan(probePlan, opts)
	if err != nil {
		t.Fatal(err)
	}
	return bundledRep, probeRep
}

func requireSingleTest(t *testing.T, label string, rep *engine.Report, wantChecks bool) engine.Diagnostic {
	t.Helper()
	if len(rep.Diagnostics) != 1 {
		t.Fatalf("%s: expected 1 discovered test declaration, got %d (%+v)", label, len(rep.Diagnostics), rep.Diagnostics)
	}
	d := rep.Diagnostics[0]
	if wantChecks && d.Checks < 1 {
		t.Fatalf("%s: expected >=1 modeled check, got %d (stage=%s causes=%+v)", label, d.Checks, d.Stage, d.Causes)
	}
	return d
}

// TestFM02RegionsExitsAcrossSurfaces verifies the FM02 reachability contract
// across all 13 registered language surfaces using production selection:
//  1. Declaration discovery and modeled checks are asserted explicitly.
//  2. Unconditional return before a check triggers T409 and check.after_exit
//     (not reachable); a control without return clears T409 and is reachable.
//  3. Conditional early return leaves the check reachable on the continuing
//     path (verified via an inert probe over path.early_return,
//     path.conditional, and path.successful) and clears T409.
//  4. An opaque callback runner preserves unresolved/unknown status and clears
//     T409 without silent misclassification.
func TestFM02RegionsExitsAcrossSurfaces(t *testing.T) {
	probeDir := t.TempDir()
	probePath := filepath.Join(probeDir, "probe.yaml")
	if err := os.WriteFile(probePath, []byte(fm02ReachabilityProbeRules), 0o600); err != nil {
		t.Fatal(err)
	}

	type surfaceCase struct {
		surface          string
		path             string
		uncondReturnPos  string
		uncondReturnCtrl string
		condExitCase     string
		opaqueCbCase     string
	}

	surfaces := []surfaceCase{
		{
			surface:          "go",
			path:             "regions_test.go",
			uncondReturnPos:  "package p\nimport \"testing\"\nfunc TestRet(t *testing.T) { x := f(1); return; if x != 3 { t.Fatal() } }\n",
			uncondReturnCtrl: "package p\nimport \"testing\"\nfunc TestRet(t *testing.T) { x := f(1); if x != 3 { t.Fatal() } }\n",
			condExitCase:     "package p\nimport \"testing\"\nfunc TestCond(t *testing.T) { x := f(1); if ready() { return }; if x != 3 { t.Fatal() } }\n",
			opaqueCbCase:     "package p\nimport \"testing\"\nfunc TestCb(t *testing.T) { withRunner(func() { if f(1) != 3 { t.Fatal() } }) }\n",
		},
		{
			surface:          "py",
			path:             "test_regions.py",
			uncondReturnPos:  "def test_ret():\n    x = f(1)\n    return\n    assert x == 3\n",
			uncondReturnCtrl: "def test_ret():\n    x = f(1)\n    assert x == 3\n",
			condExitCase:     "def test_cond():\n    x = f(1)\n    if ready():\n        return\n    assert x == 3\n",
			opaqueCbCase:     "def test_cb():\n    def verify():\n        assert f(1) == 3\n    with_runner(verify)\n",
		},
		{
			surface:          "js",
			path:             "regions.test.js",
			uncondReturnPos:  "test('ret', () => { const x = f(1); return; expect(x).toBe(3); });\n",
			uncondReturnCtrl: "test('ret', () => { const x = f(1); expect(x).toBe(3); });\n",
			condExitCase:     "test('cond', () => { const x = f(1); if (ready()) { return; } expect(x).toBe(3); });\n",
			opaqueCbCase:     "test('cb', () => { withRunner(() => { expect(f(1)).toBe(3); }); });\n",
		},
		{
			surface:          "ts",
			path:             "regions.test.ts",
			uncondReturnPos:  "test('ret', () => { const x: number = f(1); return; expect(x).toBe(3); });\n",
			uncondReturnCtrl: "test('ret', () => { const x: number = f(1); expect(x).toBe(3); });\n",
			condExitCase:     "test('cond', () => { const x: number = f(1); if (ready()) { return; } expect(x).toBe(3); });\n",
			opaqueCbCase:     "test('cb', () => { withRunner(() => { expect(f(1)).toBe(3); }); });\n",
		},
		{
			surface:          "tsx",
			path:             "regions.test.tsx",
			uncondReturnPos:  "test('ret', () => { const x: number = f(1); return; expect(x).toBe(3); });\n",
			uncondReturnCtrl: "test('ret', () => { const x: number = f(1); expect(x).toBe(3); });\n",
			condExitCase:     "test('cond', () => { const x: number = f(1); if (ready()) { return; } expect(x).toBe(3); });\n",
			opaqueCbCase:     "test('cb', () => { withRunner(() => { expect(f(1)).toBe(3); }); });\n",
		},
		{
			surface:          "rs",
			path:             "regions_test.rs",
			uncondReturnPos:  "#[test]\nfn ret() { let x = f(1); return; assert_eq!(x, 3); }\n",
			uncondReturnCtrl: "#[test]\nfn ret() { let x = f(1); assert_eq!(x, 3); }\n",
			condExitCase:     "#[test]\nfn cond() { let x = f(1); if ready() { return; } assert_eq!(x, 3); }\n",
			opaqueCbCase:     "#[test]\nfn cb() { with_runner(|| { assert_eq!(f(1), 3); }); }\n",
		},
		{
			surface:          "java",
			path:             "RegionsTest.java",
			uncondReturnPos:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RegionsTest {\n  @Test void ret() { int x = f(1); return; assertEquals(3, x); }\n}\n",
			uncondReturnCtrl: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RegionsTest {\n  @Test void ret() { int x = f(1); assertEquals(3, x); }\n}\n",
			condExitCase:     "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RegionsTest {\n  @Test void cond() { int x = f(1); if (ready()) { return; } assertEquals(3, x); }\n}\n",
			opaqueCbCase:     "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RegionsTest {\n  @Test void cb() { withRunner(() -> { assertEquals(3, f(1)); }); }\n}\n",
		},
		{
			surface:          "kt",
			path:             "RegionsTest.kt",
			uncondReturnPos:  "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass RegionsTest {\n  @Test fun ret() { val x = f(1); return; assertEquals(3, x) }\n}\n",
			uncondReturnCtrl: "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass RegionsTest {\n  @Test fun ret() { val x = f(1); assertEquals(3, x) }\n}\n",
			condExitCase:     "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass RegionsTest {\n  @Test fun cond() { val x = f(1); if (ready()) { return }; assertEquals(3, x) }\n}\n",
			opaqueCbCase:     "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass RegionsTest {\n  @Test fun cb() { withRunner { assertEquals(3, f(1)) } }\n}\n",
		},
		{
			surface:          "cs",
			path:             "RegionsTests.cs",
			uncondReturnPos:  "using Xunit;\npublic class RegionsTests {\n  [Fact] public void Ret() { var x = f(1); return; Assert.Equal(3, x); }\n}\n",
			uncondReturnCtrl: "using Xunit;\npublic class RegionsTests {\n  [Fact] public void Ret() { var x = f(1); Assert.Equal(3, x); }\n}\n",
			condExitCase:     "using Xunit;\npublic class RegionsTests {\n  [Fact] public void Cond() { var x = f(1); if (ready()) { return; } Assert.Equal(3, x); }\n}\n",
			opaqueCbCase:     "using Xunit;\npublic class RegionsTests {\n  [Fact] public void Cb() { withRunner(() => { Assert.Equal(3, f(1)); }); }\n}\n",
		},
		{
			surface:          "cpp",
			path:             "regions_test.cc",
			uncondReturnPos:  "#include <gtest/gtest.h>\nTEST(Regions, Ret) { int x = f(1); return; EXPECT_EQ(x, 3); }\n",
			uncondReturnCtrl: "#include <gtest/gtest.h>\nTEST(Regions, Ret) { int x = f(1); EXPECT_EQ(x, 3); }\n",
			condExitCase:     "#include <gtest/gtest.h>\nTEST(Regions, Cond) { int x = f(1); if (ready()) { return; } EXPECT_EQ(x, 3); }\n",
			opaqueCbCase:     "#include <gtest/gtest.h>\nTEST(Regions, Cb) { with_runner([&]() { EXPECT_EQ(f(1), 3); }); }\n",
		},
		{
			surface:          "php",
			path:             "RegionsTest.php",
			uncondReturnPos:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass RegionsTest extends TestCase {\n  public function testRet(): void { $x = f(1); return; $this->assertEquals(3, $x); }\n}\n",
			uncondReturnCtrl: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass RegionsTest extends TestCase {\n  public function testRet(): void { $x = f(1); $this->assertEquals(3, $x); }\n}\n",
			condExitCase:     "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass RegionsTest extends TestCase {\n  public function testCond(): void { $x = f(1); if (ready()) { return; } $this->assertEquals(3, $x); }\n}\n",
			opaqueCbCase:     "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass RegionsTest extends TestCase {\n  public function testCb(): void { with_runner(function () { $this->assertEquals(3, f(1)); }); }\n}\n",
		},
		{
			surface:          "rb",
			path:             "regions_spec.rb",
			uncondReturnPos:  "RSpec.describe 'regions' do\n  it 'ret' do\n    x = f(1)\n    return\n    expect(x).to eq(3)\n  end\nend\n",
			uncondReturnCtrl: "RSpec.describe 'regions' do\n  it 'ret' do\n    x = f(1)\n    expect(x).to eq(3)\n  end\nend\n",
			condExitCase:     "RSpec.describe 'regions' do\n  it 'cond' do\n    x = f(1)\n    if ready()\n      return\n    end\n    expect(x).to eq(3)\n  end\nend\n",
			opaqueCbCase:     "RSpec.describe 'regions' do\n  it 'cb' do\n    with_runner { expect(f(1)).to eq(3) }\n  end\nend\n",
		},
		{
			surface:          "swift",
			path:             "RegionsTests.swift",
			uncondReturnPos:  "import XCTest\nfinal class RegionsTests: XCTestCase {\n  func testRet() { let x = f(1); return; XCTAssertEqual(x, 3) }\n}\n",
			uncondReturnCtrl: "import XCTest\nfinal class RegionsTests: XCTestCase {\n  func testRet() { let x = f(1); XCTAssertEqual(x, 3) }\n}\n",
			condExitCase:     "import XCTest\nfinal class RegionsTests: XCTestCase {\n  func testCond() { let x = f(1); if ready() { return }; XCTAssertEqual(x, 3) }\n}\n",
			opaqueCbCase:     "import XCTest\nfinal class RegionsTests: XCTestCase {\n  func testCb() { withRunner { XCTAssertEqual(f(1), 3) } }\n}\n",
		},
	}

	if len(surfaces) != 13 {
		t.Fatalf("expected 13 surfaces, got %d", len(surfaces))
	}

	for _, sc := range surfaces {
		sc := sc
		t.Run(sc.surface, func(t *testing.T) {
			// 1. Unconditional return before check -> T409 & P_AFTER_EXIT fire, P_REACHABLE clears.
			rPos, pPos := scanWithProbe(t, probePath, map[string]string{sc.path: sc.uncondReturnPos})
			requireSingleTest(t, sc.surface+"/uncond_pos", rPos, true)
			if !hasRule(rPos, "T409") {
				t.Errorf("%s unconditional return: expected T409, got %+v", sc.surface, rPos.Groups)
			}
			if !hasRule(pPos, "P_AFTER_EXIT") {
				t.Errorf("%s unconditional return: expected P_AFTER_EXIT probe match", sc.surface)
			}
			if hasRule(pPos, "P_REACHABLE") {
				t.Errorf("%s unconditional return: post-return check must not be reachable", sc.surface)
			}

			// Control: check without return -> T409 & P_AFTER_EXIT clear, P_REACHABLE fires.
			rCtrl, pCtrl := scanWithProbe(t, probePath, map[string]string{sc.path: sc.uncondReturnCtrl})
			requireSingleTest(t, sc.surface+"/uncond_ctrl", rCtrl, true)
			if hasRule(rCtrl, "T409") || hasRule(pCtrl, "P_AFTER_EXIT") {
				t.Errorf("%s unconditional return control: unexpected T409/P_AFTER_EXIT", sc.surface)
			}
			if !hasRule(pCtrl, "P_REACHABLE") {
				t.Errorf("%s unconditional return control: expected P_REACHABLE", sc.surface)
			}

			// 2. Conditional exit -> check remains reachable on continuing path (P_COND_REACHABLE & P_REACHABLE)
			// while T409 and P_AFTER_EXIT clear.
			cRep, cProbe := scanWithProbe(t, probePath, map[string]string{sc.path: sc.condExitCase})
			requireSingleTest(t, sc.surface+"/cond_exit", cRep, true)
			if !hasRule(cProbe, "P_COND_REACHABLE") {
				t.Errorf("%s conditional exit: expected P_COND_REACHABLE (early_return + conditional + continuing check)", sc.surface)
			}
			if !hasRule(cProbe, "P_REACHABLE") {
				t.Errorf("%s conditional exit: expected P_REACHABLE for continuing check", sc.surface)
			}
			if hasRule(cRep, "T409") || hasRule(cProbe, "P_AFTER_EXIT") {
				t.Errorf("%s conditional exit: must not fire T409 or P_AFTER_EXIT", sc.surface)
			}

			// 3. Opaque callback runner -> declaration discovered, unresolved/unknown preserved, T409 clears.
			cbRep, _ := scanWithProbe(t, probePath, map[string]string{sc.path: sc.opaqueCbCase})
			d := requireSingleTest(t, sc.surface+"/opaque_cb", cbRep, false)
			if !d.Unresolved {
				t.Errorf("%s opaque callback: expected Unresolved=true (unknown preserved), got stage=%s causes=%+v", sc.surface, d.Stage, d.Causes)
			}
			if hasRule(cbRep, "T409") {
				t.Errorf("%s opaque callback: must not fire T409", sc.surface)
			}
		})
	}
}

// TestFM02EarlyReturnT623Parity verifies genuine T623 guard/checked-alternative
// early-return parity using the migrated path.early_return, path.successful,
// and path.checked_alternative predicates.
func TestFM02EarlyReturnT623Parity(t *testing.T) {
	pos := lossScan(t, nil, map[string]string{
		"prod.py":       "def compute(x):\n    return x + 1\n",
		"test_early.py": "from prod import compute\ndef test_guard_returns():\n    val = compute(1)\n    if val == 0:\n        return\n    assert val == 2\n",
	})
	requireSingleTest(t, "T623/pos", pos, true)
	if !hasRule(pos, "T623") {
		t.Fatalf("T623 positive: expected T623, got %+v", pos.Groups)
	}

	ctrl := lossScan(t, nil, map[string]string{
		"prod.py":       "def compute(x):\n    return x + 1\n",
		"test_early.py": "from prod import compute\ndef test_no_early_return():\n    val = compute(1)\n    assert val == 2\n",
	})
	requireSingleTest(t, "T623/ctrl", ctrl, true)
	if hasRule(ctrl, "T623") {
		t.Fatalf("T623 control: unexpected T623")
	}
}
