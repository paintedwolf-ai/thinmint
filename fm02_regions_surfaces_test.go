package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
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
      call: [check.reachable, test, item]
  witness: source_span
  risk: probe
  advice: probe
- id: P_UNREACHABLE
  title: Probe unreachable check
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      not:
        call: [check.reachable, test, item]
  witness: source_span
  risk: probe
  advice: probe
- id: P_ON_SUCCESSFUL_PATH
  title: Probe check executed on a modeled successful path
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      exists:
        from: test.paths
        as: route
        where:
          all:
          - call: [path.successful, test, route]
          - fact: [contains, route.checks, item]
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

// TestFM02CaughtExitReachability verifies that a throw/raise inside a try
// region only makes subsequent checks inside that try region idle (T409 /
// check.after_exit), and does NOT falsely mark live checks after a caught
// try/except (or try/catch) handler as unreachable, across Python and JS/TS.
func TestFM02CaughtExitReachability(t *testing.T) {
	probeDir := t.TempDir()
	probePath := filepath.Join(probeDir, "probe.yaml")
	if err := os.WriteFile(probePath, []byte(fm02ReachabilityProbeRules), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name              string
		path              string
		liveAfterCatch    string
		deadInsideTry     string
		uncondReturn      string
		opaqueHandlerCtrl string
	}{
		{
			name: "python",
			path: "test_caught_exit.py",
			liveAfterCatch: `def test_live_after_catch():
    x = 1
    try:
        raise ValueError("boom")
    except Exception:
        pass
    assert x == 1
`,
			deadInsideTry: `def test_dead_inside_try():
    x = 1
    try:
        raise ValueError("boom")
        assert x == 1
    except Exception:
        pass
`,
			uncondReturn: `def test_uncond_return():
    x = 1
    return
    assert x == 1
`,
			opaqueHandlerCtrl: `def test_opaque_handler():
    x = 1
    try:
        raise ValueError("boom")
    except ValueError as err:
        handle(err)
    assert x == 1
`,
		},
		{
			name: "js",
			path: "caught_exit.test.js",
			liveAfterCatch: `test('live after catch', () => {
  const x = 1;
  try {
    throw new Error('boom');
  } catch (e) {
  }
  expect(x).toBe(1);
});
`,
			deadInsideTry: `test('dead inside try', () => {
  const x = 1;
  try {
    throw new Error('boom');
    expect(x).toBe(1);
  } catch (e) {
  }
});
`,
			uncondReturn: `test('uncond return', () => {
  const x = 1;
  return;
  expect(x).toBe(1);
});
`,
			opaqueHandlerCtrl: `test('opaque handler', () => {
  const x = 1;
  try {
    throw new Error('boom');
  } catch (e) {
    handle(e);
  }
  expect(x).toBe(1);
});
`,
		},
		{
			name: "ts",
			path: "caught_exit.test.ts",
			liveAfterCatch: `test('live after catch', () => {
  const x: number = 1;
  try {
    throw new Error('boom');
  } catch (e) {
  }
  expect(x).toBe(1);
});
`,
			deadInsideTry: `test('dead inside try', () => {
  const x: number = 1;
  try {
    throw new Error('boom');
    expect(x).toBe(1);
  } catch (e) {
  }
});
`,
			uncondReturn: `test('uncond return', () => {
  const x: number = 1;
  return;
  expect(x).toBe(1);
});
`,
			opaqueHandlerCtrl: `test('opaque handler', () => {
  const x: number = 1;
  try {
    throw new Error('boom');
  } catch (e) {
    handle(e);
  }
  expect(x).toBe(1);
});
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 1. Live assertion after caught try/except -> discovered, executes on
			// successful path, reachable == true, NO T409 and NO P_AFTER_EXIT.
			liveRep, liveProbe := scanWithProbe(t, probePath, map[string]string{tc.path: tc.liveAfterCatch})
			requireSingleTest(t, tc.name+"/live_after_catch", liveRep, true)
			if !hasRule(liveProbe, "P_ON_SUCCESSFUL_PATH") {
				t.Errorf("%s live_after_catch: expected check to execute on modeled successful path", tc.name)
			}
			if !hasRule(liveProbe, "P_REACHABLE") {
				t.Errorf("%s live_after_catch: expected reachable=true for live check after caught try", tc.name)
			}
			if hasRule(liveRep, "T409") || hasRule(liveProbe, "P_AFTER_EXIT") {
				t.Errorf("%s live_after_catch: must not fire T409 or P_AFTER_EXIT (groups=%+v)", tc.name, liveRep.Groups)
			}

			// 2. Dead assertion immediately after throw/raise inside try -> T409 & P_AFTER_EXIT, NOT reachable.
			deadRep, deadProbe := scanWithProbe(t, probePath, map[string]string{tc.path: tc.deadInsideTry})
			requireSingleTest(t, tc.name+"/dead_inside_try", deadRep, true)
			if !hasRule(deadRep, "T409") {
				t.Errorf("%s dead_inside_try: expected T409, got %+v", tc.name, deadRep.Groups)
			}
			if !hasRule(deadProbe, "P_AFTER_EXIT") {
				t.Errorf("%s dead_inside_try: expected P_AFTER_EXIT", tc.name)
			}
			if hasRule(deadProbe, "P_REACHABLE") {
				t.Errorf("%s dead_inside_try: dead check inside try must not be reachable", tc.name)
			}

			// 3. Unconditional return -> T409 & P_AFTER_EXIT.
			retRep, retProbe := scanWithProbe(t, probePath, map[string]string{tc.path: tc.uncondReturn})
			requireSingleTest(t, tc.name+"/uncond_return", retRep, true)
			if !hasRule(retRep, "T409") || !hasRule(retProbe, "P_AFTER_EXIT") {
				t.Errorf("%s uncond_return: expected T409 and P_AFTER_EXIT", tc.name)
			}

			// 4. Opaque handler control -> uncertainty preserved (Unresolved=true) and no T409.
			opRep, _ := scanWithProbe(t, probePath, map[string]string{tc.path: tc.opaqueHandlerCtrl})
			d := requireSingleTest(t, tc.name+"/opaque_handler", opRep, true)
			if !d.Unresolved {
				t.Errorf("%s opaque_handler: expected Unresolved=true, got stage=%s causes=%+v", tc.name, d.Stage, d.Causes)
			}
			if hasRule(opRep, "T409") {
				t.Errorf("%s opaque_handler: must not fire T409", tc.name)
			}
		})
	}

	// Isolated narrow Python catch (identical `pass` body to broad `except Exception: pass`,
	// no opaque call): path is Unknown with an attributable ConstructExtent reason and site
	// on the scan report, so neither P_REACHABLE nor P_UNREACHABLE fires, P_ON_SUCCESSFUL_PATH
	// does not fire, and T409 clears — contrasted with the broad catch control which is complete.
	t.Run("python/narrow_catch_pass_unknown", func(t *testing.T) {
		broadSrc := `def test_broad_catch_pass():
    x = 1
    try:
        raise ValueError("boom")
    except Exception:
        pass
    assert x == 1
`
		bRep, bProbe := scanWithProbe(t, probePath, map[string]string{"test_broad.py": broadSrc})
		bd := requireSingleTest(t, "python/broad_catch_pass", bRep, true)
		if bd.Unresolved || len(bd.Causes) != 0 {
			t.Errorf("broad catch pass control: expected complete test (Unresolved=false, no causes), got Unresolved=%v causes=%+v", bd.Unresolved, bd.Causes)
		}
		if !hasRule(bProbe, "P_ON_SUCCESSFUL_PATH") || !hasRule(bProbe, "P_REACHABLE") || hasRule(bRep, "T409") {
			t.Errorf("broad catch pass control: expected P_ON_SUCCESSFUL_PATH and P_REACHABLE without T409")
		}

		narrowSrc := `def test_narrow_catch_pass():
    x = 1
    try:
        raise ValueError("boom")
    except ValueError:
        pass
    assert x == 1
`
		nRep, nProbe := scanWithProbe(t, probePath, map[string]string{"test_narrow.py": narrowSrc})
		nd := requireSingleTest(t, "python/narrow_catch_pass", nRep, true)
		if !nd.Unresolved {
			t.Errorf("narrow catch pass: expected Unresolved=true in scan diagnostics, got stage=%s causes=%+v", nd.Stage, nd.Causes)
		}
		hasAttrCause := false
		for _, c := range nd.Causes {
			if c.Reason == "narrow exception handler" && c.Site.Path == "test_narrow.py" && c.Site.Line == 3 {
				hasAttrCause = true
				break
			}
		}
		if !hasAttrCause {
			t.Errorf("narrow catch pass: expected attributable cause 'narrow exception handler' at test_narrow.py:3, got causes=%+v", nd.Causes)
		}
		if nRep.Run.Unknowns.Causes["narrow exception handler"] == 0 || nRep.Run.Unknowns.Extents["construct"] == 0 {
			t.Errorf("narrow catch pass: expected scan summary Unknowns to record construct / narrow exception handler, got %+v", nRep.Run.Unknowns)
		}
		if hasRule(nRep, "T409") {
			t.Errorf("narrow catch pass: must not fire T409")
		}
		if hasRule(nProbe, "P_ON_SUCCESSFUL_PATH") {
			t.Errorf("narrow catch pass: unknown path must not satisfy P_ON_SUCCESSFUL_PATH")
		}
		if hasRule(nProbe, "P_REACHABLE") || hasRule(nProbe, "P_UNREACHABLE") {
			t.Errorf("narrow catch pass: reachability must stay unknown (neither P_REACHABLE nor P_UNREACHABLE)")
		}
	})

	// Check BEFORE a later construct unknown remains reachable (must not be tainted
	// retroactively by a subsequent narrow catch on the same path).
	t.Run("python/check_before_narrow_catch_stays_reachable", func(t *testing.T) {
		src := `def test_before_narrow():
    x = 1
    assert x == 1
    try:
        raise ValueError("boom")
    except ValueError:
        pass
`
		rep, probe := scanWithProbe(t, probePath, map[string]string{"test_before_narrow.py": src})
		requireSingleTest(t, "python/before_narrow", rep, true)
		if !hasRule(probe, "P_REACHABLE") {
			t.Errorf("check before narrow catch: expected P_REACHABLE")
		}
		if hasRule(rep, "T409") || hasRule(probe, "P_UNREACHABLE") {
			t.Errorf("check before narrow catch: must not fire T409 or P_UNREACHABLE")
		}
	})

	// Nonfatal failure (t.Error) does not terminate execution; subsequent check stays reachable.
	t.Run("go/nonfatal_error_keeps_following_check_reachable", func(t *testing.T) {
		src := "package p\nimport \"testing\"\nfunc TestNonfatal(t *testing.T) {\n\tx := f(1)\n\tif x != 1 {\n\t\tt.Error(\"bad\")\n\t}\n\tif x != 2 {\n\t\tt.Fatal(\"worse\")\n\t}\n}\n"
		rep, probe := scanWithProbe(t, probePath, map[string]string{"nonfatal_test.go": src})
		requireSingleTest(t, "go/nonfatal", rep, true)
		if !hasRule(probe, "P_REACHABLE") {
			t.Errorf("go nonfatal: expected P_REACHABLE")
		}
		if hasRule(rep, "T409") || hasRule(probe, "P_UNREACHABLE") {
			t.Errorf("go nonfatal: must not fire T409 or P_UNREACHABLE")
		}
	})

	// PHP try { call(); self::fail(); } catch (\Error $e) { self::assertSame(...); }:
	// fail() inside try must not mark the handler check unreachable or trigger T702.
	t.Run("php/handler_check_after_try_fail_stays_reachable", func(t *testing.T) {
		src := `<?php
use PHPUnit\Framework\TestCase;
class TryFailTest extends TestCase {
    public function testPropagates(): void {
        try {
            runCall();
            self::fail('Expected error');
        } catch (\Throwable $e) {
            self::assertSame('boom', $e->getMessage());
        }
    }
}
`
		rep, probe := scanWithProbe(t, probePath, map[string]string{"TryFailTest.php": src})
		requireSingleTest(t, "php/try_fail_handler", rep, true)
		if !hasRule(probe, "P_REACHABLE") {
			t.Errorf("php try/fail handler: expected P_REACHABLE")
		}
		if hasRule(rep, "T409") || hasRule(rep, "T702") || hasRule(probe, "P_UNREACHABLE") {
			t.Errorf("php try/fail handler: must not fire T409/T702/P_UNREACHABLE (groups=%+v)", rep.Groups)
		}
	})

	// Dynamic @pytest.mark.parametrize (DeclarationExtent) with @pytest.mark.xfail
	// keeps straight-line checks reachable so T637 is preserved.
	t.Run("python/dynamic_parametrize_xfail_keeps_reachable_T637", func(t *testing.T) {
		src := `import pytest
@pytest.mark.xfail
@pytest.mark.parametrize("n", make_sizes())
def test_dynamic_xfail(n):
    assert f(n) == 1
`
		rep, probe := scanWithProbe(t, probePath, map[string]string{"test_dyn_xfail.py": src})
		requireSingleTest(t, "python/dyn_xfail", rep, true)
		if !hasRule(probe, "P_REACHABLE") {
			t.Errorf("dynamic parametrize xfail: expected P_REACHABLE")
		}
		if !hasRule(rep, "T637") {
			t.Errorf("dynamic parametrize xfail: expected T637, got %+v", rep.Groups)
		}
	})

	// Path/route budget exhaustion (>255 paths via 9 sequential branches) compromises
	// body control-flow proof: reachability MUST stay Unknown (neither P_REACHABLE nor
	// P_UNREACHABLE fires, and T637/T409 stay withheld).
	t.Run("python/path_budget_exhaustion_preserves_unknown", func(t *testing.T) {
		src := `import pytest
@pytest.mark.xfail
def test_path_budget(a, b, c, d, e, f, g, h, i):
    x = 0
    if a: x = 1
    if b: x = 2
    if c: x = 3
    if d: x = 4
    if e: x = 5
    if f: x = 6
    if g: x = 7
    if h: x = 8
    if i: x = 9
    assert x == 1
`
		rep, probe := scanWithProbe(t, probePath, map[string]string{"test_budget.py": src})
		d := requireSingleTest(t, "python/path_budget", rep, true)
		if !d.Unresolved {
			t.Errorf("path budget: expected Unresolved=true, got stage=%s causes=%+v", d.Stage, d.Causes)
		}
		if hasRule(probe, "P_REACHABLE") || hasRule(probe, "P_UNREACHABLE") {
			t.Errorf("path budget: reachability must stay unknown (neither P_REACHABLE nor P_UNREACHABLE)")
		}
		if hasRule(rep, "T409") || hasRule(rep, "T637") {
			t.Errorf("path budget: must not fire T409 or T637 when path budget is exhausted (groups=%+v)", rep.Groups)
		}
	})

	// Parse loss inside a test compromises body control-flow modeling: reachability
	// MUST stay Unknown (no P_REACHABLE, no P_UNREACHABLE, no T409/T637).
	t.Run("python/parse_loss_preserves_unknown", func(t *testing.T) {
		src := `import pytest
@pytest.mark.xfail
def test_parse_loss():
    x = (1 +
    assert x == 1
`
		rep, probe := scanWithProbe(t, probePath, map[string]string{"test_loss.py": src})
		d := requireSingleTest(t, "python/parse_loss", rep, false)
		if !d.Unresolved {
			t.Errorf("parse loss: expected Unresolved=true, got stage=%s causes=%+v", d.Stage, d.Causes)
		}
		if hasRule(probe, "P_REACHABLE") || hasRule(probe, "P_UNREACHABLE") {
			t.Errorf("parse loss: reachability must stay unknown")
		}
		if hasRule(rep, "T409") || hasRule(rep, "T637") {
			t.Errorf("parse loss: must not fire T409 or T637")
		}
	})
}

// TestFM02NestedRegionAncestryAgreement verifies that ancestor-walking
// region_encloses keeps YAML predicates (check.in_uninvoked_region,
// check.in_handler_or_cleanup, check.idle, check.reachable) and graph.Test.IsIdle
// in exact agreement for nested regions (branch inside uninvoked callback, and
// branch inside handler/cleanup after a try exit, including when no path visits
// the nested handler check).
func TestFM02NestedRegionAncestryAgreement(t *testing.T) {
	probeDir := t.TempDir()
	probePath := filepath.Join(probeDir, "probe.yaml")
	if err := os.WriteFile(probePath, []byte(fm02ReachabilityProbeRules), 0o600); err != nil {
		t.Fatal(err)
	}

	buildSingleGraphTest := func(t *testing.T, name string, files map[string]string) *graph.Test {
		t.Helper()
		idx := &graph.Index{Frameworks: frameworks.Builtin()}
		tracked := map[string]bool{}
		for rel, content := range files {
			if err := idx.Add(rel, []byte(content)); err != nil {
				t.Fatal(err)
			}
			tracked[rel] = true
		}
		lower := idx.Lowerer(tracked)
		var tests []*graph.Test
		for rel := range files {
			tests = append(tests, lower(rel)...)
		}
		if len(tests) != 1 {
			t.Fatalf("%s: expected 1 graph test, got %d", name, len(tests))
		}
		return tests[0]
	}

	// 1. Check nested in a branch within an uninvoked callback vs invoked & opaque controls.
	t.Run("nested_branch_in_uninvoked_callback", func(t *testing.T) {
		posFiles := map[string]string{
			"test_uninv_nested.py": `def test_uninv_nested(flag):
    x = f(1)
    def never_called():
        if flag:
            assert x == 3
`,
		}
		rep, probe := scanWithProbe(t, probePath, posFiles)
		requireSingleTest(t, "uninv_nested/pos", rep, true)
		gt := buildSingleGraphTest(t, "uninv_nested/pos", posFiles)
		var directReg *graph.Region
		for _, r := range gt.Regions {
			for _, rc := range r.Checks {
				if rc == gt.Checks[0] {
					directReg = r
				}
			}
		}
		if directReg == nil || directReg.Kind != "branch" || directReg.Parent == nil || directReg.Parent.Kind != "uninvoked" {
			t.Fatalf("uninv_nested/pos: expected check nested in branch under uninvoked, got direct=%+v", directReg)
		}
		if !gt.IsIdle(gt.Checks[0]) {
			t.Errorf("uninv_nested/pos: expected graph.Test.IsIdle=true")
		}
		if !hasRule(rep, "T409") || !hasRule(probe, "P_UNREACHABLE") || hasRule(probe, "P_REACHABLE") {
			t.Errorf("uninv_nested/pos: expected T409 and P_UNREACHABLE (not P_REACHABLE), groups=%+v", rep.Groups)
		}

		// Control: invoked helper clears T409 and agrees with IsIdle=false.
		invFiles := map[string]string{
			"test_inv_nested.py": `def verify(flag, x):
    if flag:
        assert x == 3

def test_inv_nested(flag):
    x = f(1)
    verify(flag, x)
`,
		}
		invRep, invProbe := scanWithProbe(t, probePath, invFiles)
		requireSingleTest(t, "uninv_nested/invoked", invRep, true)
		invGT := buildSingleGraphTest(t, "uninv_nested/invoked", invFiles)
		if invGT.IsIdle(invGT.Checks[0]) {
			t.Errorf("uninv_nested/invoked: expected graph.Test.IsIdle=false")
		}
		if hasRule(invRep, "T409") || hasRule(invProbe, "P_UNREACHABLE") || !hasRule(invProbe, "P_REACHABLE") {
			t.Errorf("uninv_nested/invoked: expected P_REACHABLE and no T409/P_UNREACHABLE")
		}

		// Control: callback passed to opaque runner preserves unknown and agrees with IsIdle=false.
		opFiles := map[string]string{
			"test_op_nested.py": `def test_op_nested(flag):
    x = f(1)
    def verify():
        if flag:
            assert x == 3
    with_runner(verify)
`,
		}
		opRep, _ := scanWithProbe(t, probePath, opFiles)
		d := requireSingleTest(t, "uninv_nested/opaque", opRep, false)
		opGT := buildSingleGraphTest(t, "uninv_nested/opaque", opFiles)
		if len(opGT.Checks) > 0 && opGT.IsIdle(opGT.Checks[0]) {
			t.Errorf("uninv_nested/opaque: expected graph.Test.IsIdle=false")
		}
		if !d.Unresolved || hasRule(opRep, "T409") {
			t.Errorf("uninv_nested/opaque: expected Unresolved=true and no T409")
		}
	})

	// 2. Check nested in a branch inside a handler after a try fail() exit (no modeled path
	// visits the handler check) vs dead check outside try/finally return.
	t.Run("nested_branch_in_handler_and_cleanup_after_try_exit", func(t *testing.T) {
		handlerFiles := map[string]string{
			"NestedHandlerTest.php": `<?php
use PHPUnit\Framework\TestCase;
class NestedHandlerTest extends TestCase {
    public function testNestedHandler(bool $flag): void {
        try {
            runCall();
            self::fail('Expected error');
        } catch (\Throwable $e) {
            if ($flag) {
                self::assertSame('boom', $e->getMessage());
            }
        }
    }
}
`,
		}
		hRep, hProbe := scanWithProbe(t, probePath, handlerFiles)
		requireSingleTest(t, "nested_handler", hRep, true)
		hGT := buildSingleGraphTest(t, "nested_handler", handlerFiles)
		if hGT.IsIdle(hGT.Checks[0]) {
			t.Errorf("nested_handler: expected graph.Test.IsIdle=false")
		}
		if !hasRule(hProbe, "P_REACHABLE") || hasRule(hProbe, "P_UNREACHABLE") || hasRule(hRep, "T409") || hasRule(hRep, "T702") {
			t.Errorf("nested_handler: expected P_REACHABLE and no T409/T702/P_UNREACHABLE (groups=%+v)", hRep.Groups)
		}

		// Cleanup nested branch after unconditional return in try stays reachable, while check outside is idle.
		cleanupFiles := map[string]string{
			"test_nested_cleanup.py": `def test_nested_cleanup(flag):
    x = 1
    try:
        return
    finally:
        if flag:
            assert x == 1
    assert x == 2
`,
		}
		cRep, cProbe := scanWithProbe(t, probePath, cleanupFiles)
		requireSingleTest(t, "nested_cleanup", cRep, true)
		cGT := buildSingleGraphTest(t, "nested_cleanup", cleanupFiles)
		if len(cGT.Checks) != 2 {
			t.Fatalf("nested_cleanup: expected 2 checks, got %d", len(cGT.Checks))
		}
		if cGT.IsIdle(cGT.Checks[0]) {
			t.Errorf("nested_cleanup: check nested in finally branch must not be idle")
		}
		if !cGT.IsIdle(cGT.Checks[1]) {
			t.Errorf("nested_cleanup: dead check outside try/finally return must be idle")
		}
		if !hasRule(cProbe, "P_REACHABLE") || !hasRule(cProbe, "P_UNREACHABLE") || !hasRule(cRep, "T409") {
			t.Errorf("nested_cleanup: expected P_REACHABLE (finally), P_UNREACHABLE & T409 (outside)")
		}
	})
}

// TestFM02TryReturnFinallyReachability verifies try/finally return reachability
// against modeled path membership across Python and JS/TS:
//  1. Unconditional return inside try + continuing finally + dead check outside -> T409 / unreachable on outside check, reachable on finally check.
//  2. Conditional return inside try + continuing finally + live check outside -> reachable, no T409.
//  3. Live check inside finally after unconditional return in try -> reachable, no T409.
//  4. Incomplete path before post-try check -> reachability stays unknown, no T409.
func TestFM02TryReturnFinallyReachability(t *testing.T) {
	probeDir := t.TempDir()
	probePath := filepath.Join(probeDir, "probe.yaml")
	if err := os.WriteFile(probePath, []byte(fm02ReachabilityProbeRules), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name               string
		path               string
		uncondDeadOutside  string
		condLiveOutside    string
		liveOnlyInFinally  string
		incompletePathCtrl string
	}{
		{
			name: "python",
			path: "test_try_ret.py",
			uncondDeadOutside: `def test_try_ret_dead():
    x = 1
    try:
        return
    finally:
        assert x == 1
    assert x == 2
`,
			condLiveOutside: `def test_try_cond_live(flag):
    x = 1
    try:
        if flag:
            return
    finally:
        assert x == 1
    assert x == 2
`,
			liveOnlyInFinally: `def test_try_ret_finally_live():
    x = 1
    try:
        return
    finally:
        assert x == 1
`,
			incompletePathCtrl: `def test_try_incomplete():
    x = 1
    try:
        raise ValueError("boom")
    except ValueError:
        pass
    finally:
        y = x
    assert y == 1
`,
		},
		{
			name: "js",
			path: "try_ret.test.js",
			uncondDeadOutside: `test('try ret dead', () => {
  const x = 1;
  try {
    return;
  } finally {
    expect(x).toBe(1);
  }
  expect(x).toBe(2);
});
`,
			condLiveOutside: `test('try cond live', () => {
  const x = 1;
  try {
    if (ready()) {
      return;
    }
  } finally {
    expect(x).toBe(1);
  }
  expect(x).toBe(2);
});
`,
			liveOnlyInFinally: `test('try ret finally live', () => {
  const x = 1;
  try {
    return;
  } finally {
    expect(x).toBe(1);
  }
});
`,
			incompletePathCtrl: `test('try incomplete', () => {
  const x = 1;
  for (const item of items) {
    if (item) {
      return;
    }
  }
  expect(x).toBe(1);
});
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 1. Unconditional return in try + continuing finally + dead check outside -> T409 & P_UNREACHABLE on outside check, P_REACHABLE on finally check.
			deadRep, deadProbe := scanWithProbe(t, probePath, map[string]string{tc.path: tc.uncondDeadOutside})
			requireSingleTest(t, tc.name+"/uncond_dead_outside", deadRep, true)
			if !hasRule(deadRep, "T409") {
				t.Errorf("%s uncond_dead_outside: expected T409 for dead check after try/finally return, got %+v", tc.name, deadRep.Groups)
			}
			if !hasRule(deadProbe, "P_UNREACHABLE") {
				t.Errorf("%s uncond_dead_outside: expected P_UNREACHABLE for dead outside check", tc.name)
			}
			if !hasRule(deadProbe, "P_REACHABLE") {
				t.Errorf("%s uncond_dead_outside: expected P_REACHABLE for live finally check", tc.name)
			}

			// 2. Conditional return in try + continuing finally + live check outside -> reachable, no T409.
			condRep, condProbe := scanWithProbe(t, probePath, map[string]string{tc.path: tc.condLiveOutside})
			requireSingleTest(t, tc.name+"/cond_live_outside", condRep, true)
			if hasRule(condRep, "T409") || hasRule(condProbe, "P_UNREACHABLE") {
				t.Errorf("%s cond_live_outside: must not fire T409 or P_UNREACHABLE", tc.name)
			}
			if !hasRule(condProbe, "P_REACHABLE") {
				t.Errorf("%s cond_live_outside: expected P_REACHABLE", tc.name)
			}

			// 3. Live check inside finally after unconditional return in try -> reachable, no T409.
			finRep, finProbe := scanWithProbe(t, probePath, map[string]string{tc.path: tc.liveOnlyInFinally})
			requireSingleTest(t, tc.name+"/live_only_in_finally", finRep, true)
			if hasRule(finRep, "T409") || hasRule(finProbe, "P_UNREACHABLE") {
				t.Errorf("%s live_only_in_finally: must not fire T409 or P_UNREACHABLE", tc.name)
			}
			if !hasRule(finProbe, "P_REACHABLE") {
				t.Errorf("%s live_only_in_finally: expected P_REACHABLE", tc.name)
			}

			// 4. Incomplete path control -> no T409 and no P_UNREACHABLE.
			incRep, incProbe := scanWithProbe(t, probePath, map[string]string{tc.path: tc.incompletePathCtrl})
			requireSingleTest(t, tc.name+"/incomplete_path", incRep, true)
			if hasRule(incRep, "T409") || hasRule(incProbe, "P_UNREACHABLE") {
				t.Errorf("%s incomplete_path: must preserve unknown and not fire T409 or P_UNREACHABLE", tc.name)
			}
		})
	}
}

// TestFM02LateQualifyingCheckWithManyIrrelevantChecks verifies that cheap
// necessary shape checks and direct Check.regions traversal prevent irrelevant
// checks from exhausting the tuple budget before a late qualifying check is
// reached, paired with single-variable controls verified via structured
// ExplainRule traces (BudgetExhausted and decisive late binding).
func TestFM02LateQualifyingCheckWithManyIrrelevantChecks(t *testing.T) {
	var prefix strings.Builder
	prefix.WriteString("import pytest\nfrom helpers import step_a, step_b\n\ndef test_late_check(flag):\n    x = compute(1)\n")
	for i := 0; i < 60; i++ {
		prefix.WriteString("    if flag:\n        assert x == 1\n")
	}

	posSrc := prefix.String() + "    with pytest.raises(Exception):\n        step_a()\n        step_b()\n"
	// Single-variable control A: change ONLY exception type (Exception -> ValueError), keeping both calls.
	narrowExcSrc := prefix.String() + "    with pytest.raises(ValueError):\n        step_a()\n        step_b()\n"
	// Single-variable control B: change ONLY call count (2 calls -> 1 call), keeping broad Exception.
	singleCallSrc := prefix.String() + "    with pytest.raises(Exception):\n        step_a()\n"

	scanAndExplain := func(name, src, ruleID string) (*engine.Report, *engine.WhyNotReport) {
		t.Helper()
		scanRevisions(t, map[string]string{"README": "fixture\n"}, map[string]string{
			"helpers.py":   "def step_a(x=0):\n    if x:\n        raise ValueError('a')\ndef step_b(x=0):\n    if x:\n        raise ValueError('b')\n",
			"test_late.py": src,
		})
		plan, err := compile("", false)
		if err != nil {
			t.Fatal(err)
		}
		opts := engine.Options{
			Severity:    "low",
			Workers:     1,
			Diagnostics: true,
			Frameworks:  frameworks.Builtin(),
		}
		rep, err := engine.Scan(plan, opts)
		if err != nil {
			t.Fatalf("%s scan: %v", name, err)
		}
		why, err := engine.ExplainRule(plan, opts, ruleID, "test_late.py::test_late_check")
		if err != nil {
			t.Fatalf("%s explain %s: %v", name, ruleID, err)
		}
		return rep, why
	}

	// Positive: late T626 fires with no budget exhaustion and all 61 checks evaluated.
	posRep, posWhy := scanAndExplain("late_pos", posSrc, "T626")
	requireSingleTest(t, "late_pos", posRep, true)
	if posWhy.BudgetExhausted {
		t.Errorf("late_pos: expected BudgetExhausted=false for T626")
	}
	if len(posWhy.Bindings) != 61 {
		t.Fatalf("late_pos: expected 61 evaluated bindings (60 irrelevant + 1 late), got %d", len(posWhy.Bindings))
	}
	lastPos := posWhy.Bindings[len(posWhy.Bindings)-1]
	if lastPos.BudgetExhausted || lastPos.Truth != query.True {
		t.Errorf("late_pos: expected late binding Truth=True without budget exhaustion, got %+v", lastPos)
	}
	if !hasRule(posRep, "T626") {
		t.Errorf("late_pos: expected late qualifying T626 finding")
	}

	// Control A: narrow exception type only -> T626 clears on decisive broad_failure,
	// while T627 still fires on the same late check (proving it was reached).
	narrowRep, narrowWhy := scanAndExplain("late_narrow_exc", narrowExcSrc, "T626")
	requireSingleTest(t, "late_narrow_exc", narrowRep, true)
	if narrowWhy.BudgetExhausted {
		t.Errorf("late_narrow_exc: expected BudgetExhausted=false for T626")
	}
	if len(narrowWhy.Bindings) != 61 {
		t.Fatalf("late_narrow_exc: expected 61 evaluated bindings, got %d", len(narrowWhy.Bindings))
	}
	lastNarrow := narrowWhy.Bindings[len(narrowWhy.Bindings)-1]
	if lastNarrow.BudgetExhausted || lastNarrow.Truth != query.False || lastNarrow.Decisive == nil || lastNarrow.Decisive.Op != "root_failure" {
		t.Errorf("late_narrow_exc: expected late binding Truth=False with decisive root_failure, got %+v", lastNarrow)
	}
	if hasRule(narrowRep, "T626") || !hasRule(narrowRep, "T627") {
		t.Errorf("late_narrow_exc: expected T626 clear and T627 match on late check")
	}

	// Control B: single call only -> T626 clears on decisive competing_failure.
	singleRep, singleWhy := scanAndExplain("late_single_call", singleCallSrc, "T626")
	requireSingleTest(t, "late_single_call", singleRep, true)
	if singleWhy.BudgetExhausted {
		t.Errorf("late_single_call: expected BudgetExhausted=false for T626")
	}
	if len(singleWhy.Bindings) != 61 {
		t.Fatalf("late_single_call: expected 61 evaluated bindings, got %d", len(singleWhy.Bindings))
	}
	lastSingle := singleWhy.Bindings[len(singleWhy.Bindings)-1]
	if lastSingle.BudgetExhausted || lastSingle.Truth != query.False || lastSingle.Decisive == nil || lastSingle.Decisive.Op != "exists" {
		t.Errorf("late_single_call: expected late binding Truth=False with decisive exists, got %+v", lastSingle)
	}
	if hasRule(singleRep, "T626") || hasRule(singleRep, "T627") {
		t.Errorf("late_single_call: expected both T626 and T627 to clear")
	}
}
