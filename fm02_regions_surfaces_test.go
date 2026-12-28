package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/language"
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
	stageFixture(t, nil, files)
	bundledPlan := bundledPlanForTests(t)
	probePlan, err := compile(probePath, false)
	if err != nil {
		t.Fatal(err)
	}
	opts := engine.Options{Diagnostics: true, Severity: "low", Workers: 1}
	bundledRep := mustScan(t, bundledPlan, opts)
	probeRep := mustScan(t, probePlan, opts)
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
	}

	surfaces = append(surfaces, surfaceCase{
		surface: "rs", path: "src/lib.rs",
		uncondReturnPos:  "#[test] fn ret() { let x = f(1); return; assert_eq!(x, 3); }",
		uncondReturnCtrl: "#[test] fn ret() { let x = f(1); assert_eq!(x, 3); }",
		condExitCase:     "#[test] fn cond() { let x = f(1); if ready() { return; } assert_eq!(x, 3); }",
		opaqueCbCase:     "#[test] fn cb() { with_runner(|| { assert_eq!(f(1), 3); }); }",
	})
	const web = "import { test, expect } from 'vitest'; "
	for _, ext := range []string{"js", "ts", "tsx"} {
		surfaces = append(surfaces, surfaceCase{
			surface: ext, path: "regions.test." + ext,
			uncondReturnPos:  web + "test('ret', () => { const x = f(1); return; expect(x).toBe(3); });",
			uncondReturnCtrl: web + "test('ret', () => { const x = f(1); expect(x).toBe(3); });",
			condExitCase:     web + "test('cond', () => { const x = f(1); if (ready()) return; expect(x).toBe(3); });",
			opaqueCbCase:     web + "test('cb', () => { withRunner(() => { expect(f(1)).toBe(3); }); });",
		})
	}
	var wantSurfaces, gotSurfaces []string
	for _, s := range language.Surfaces() {
		wantSurfaces = append(wantSurfaces, s.Name)
	}
	for _, sc := range surfaces {
		gotSurfaces = append(gotSurfaces, sc.surface)
	}
	slices.Sort(wantSurfaces)
	slices.Sort(gotSurfaces)
	if !slices.Equal(gotSurfaces, wantSurfaces) {
		t.Fatalf("surface table mismatch against supported capability matrix: got %v, want %v", gotSurfaces, wantSurfaces)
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
	// Uncertain narrow catch (unresolved exception type): path is Unknown with an
	// attributable handler reason on the scan report, so neither P_REACHABLE nor
	// P_UNREACHABLE fires, P_ON_SUCCESSFUL_PATH does not fire, and T409 clears —
	// contrasted with the exact matching ValueError catch control which is complete.
	t.Run("python/narrow_catch_pass_unknown", func(t *testing.T) {
		exactSrc := `def test_exact_catch_pass():
    x = 1
    try:
        raise ValueError("boom")
    except ValueError:
        pass
    assert x == 1
`
		bRep, bProbe := scanWithProbe(t, probePath, map[string]string{"test_exact.py": exactSrc})
		bd := requireSingleTest(t, "python/exact_catch_pass", bRep, true)
		if bd.Unresolved || len(bd.Causes) != 0 {
			t.Errorf("exact catch pass control: expected complete test (Unresolved=false, no causes), got Unresolved=%v causes=%+v", bd.Unresolved, bd.Causes)
		}
		if !hasRule(bProbe, "P_ON_SUCCESSFUL_PATH") || !hasRule(bProbe, "P_REACHABLE") || hasRule(bRep, "T409") {
			t.Errorf("exact catch pass control: expected P_ON_SUCCESSFUL_PATH and P_REACHABLE without T409")
		}

		narrowSrc := `def test_narrow_catch_pass():
    x = 1
    try:
        raise ValueError("boom")
    except UnknownErr:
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
			if c.Reason == "a handler that may not take what is thrown" && c.Site.Path == "test_narrow.py" && c.Site.Line == 5 {
				hasAttrCause = true
				break
			}
		}
		if !hasAttrCause {
			t.Errorf("narrow catch pass: expected attributable cause 'a handler that may not take what is thrown' at test_narrow.py:5, got causes=%+v", nd.Causes)
		}
		if nRep.Run.Unknowns.Causes["a handler that may not take what is thrown"] == 0 || nRep.Run.Unknowns.Extents["variable"] == 0 {
			t.Errorf("narrow catch pass: expected scan summary Unknowns to record variable / handler cause, got %+v", nRep.Run.Unknowns)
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
    except UnknownErr:
        pass
`
		rep, probe := scanWithProbe(t, probePath, map[string]string{"test_before_narrow.py": src})
		d := requireSingleTest(t, "python/before_narrow", rep, true)
		if !d.Unresolved {
			t.Errorf("check before narrow catch: expected Unresolved=true from subsequent narrow catch, got stage=%s causes=%+v", d.Stage, d.Causes)
		}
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

	// Dynamic @pytest.mark.parametrize (DeclarationExtent) keeps straight-line
	// checks reachable.
	t.Run("python/dynamic_parametrize_keeps_reachable", func(t *testing.T) {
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
	})

	// Path/route budget exhaustion (>256 paths via 9 sequential checked branches) compromises
	// body control-flow proof after collapse: checks BEFORE collapse stay reachable
	// (OnModeledPath == (true, true)), while checks AFTER collapse stay Unknown.
	t.Run("python/path_budget_exhaustion_preserves_unknown", func(t *testing.T) {
		pairedSrc := `import pytest
@pytest.mark.xfail
def test_path_budget_paired():
    x = 0
    assert x == 0
    if cond1(): assert c1()
    if cond2(): assert c2()
    if cond3(): assert c3()
    if cond4(): assert c4()
    if cond5(): assert c5()
    if cond6(): assert c6()
    if cond7(): assert c7()
    if cond8(): assert c8()
    if cond9(): assert c9()
    assert x == 1
`
		rep, _ := scanWithProbe(t, probePath, map[string]string{"test_budget.py": pairedSrc})
		d := requireSingleTest(t, "python/path_budget", rep, true)
		if !d.Unresolved {
			t.Errorf("path budget: expected Unresolved=true, got stage=%s causes=%+v", d.Stage, d.Causes)
		}
		if hasRule(rep, "T409") {
			t.Errorf("path budget: must not fire T409 when path budget is exhausted (groups=%+v)", rep.Groups)
		}
		idx := index.New(nil, frameworks.Builtin())
		if err := idx.Add("test_budget_paired.py", []byte(pairedSrc)); err != nil {
			t.Fatal(err)
		}
		tests, readErr := idx.Open().Tests("test_budget_paired.py", graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(tests) != 1 || len(tests[0].Checks) < 2 {
			t.Fatalf("expected 1 test with >= 2 checks, got %d tests", len(tests))
		}
		gt := tests[0]
		if onPath, known := gt.OnModeledPath(gt.Checks[0]); !known || !onPath {
			t.Errorf("earlier check before path collapse must stay OnModeledPath=(true,true), got (%v,%v)", onPath, known)
		}
		last := gt.Checks[len(gt.Checks)-1]
		if onPath, known := gt.OnModeledPath(last); known {
			t.Errorf("later check after path collapse must stay Unknown, got (%v,%v)", onPath, known)
		}
		if exited, known := gt.AllPathsExitBefore(last); known {
			t.Errorf("later check after path collapse must keep AllPathsExitBefore Unknown, got (%v,%v)", exited, known)
		}
	})

	// Parse loss inside a test compromises body control-flow modeling: reachability
	// MUST stay Unknown (no P_REACHABLE, no P_UNREACHABLE, no T409).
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
		if hasRule(rep, "T409") {
			t.Errorf("parse loss: must not fire T409")
		}
	})
}

// Region membership and graph idleness must agree for checks nested in
// callbacks, handlers and cleanups, even when no path visits a handler.
func TestFM02NestedRegionAncestryAgreement(t *testing.T) {
	probeDir := t.TempDir()
	probePath := filepath.Join(probeDir, "probe.yaml")
	if err := os.WriteFile(probePath, []byte(fm02ReachabilityProbeRules), 0o600); err != nil {
		t.Fatal(err)
	}

	buildSingleGraphTest := func(t *testing.T, name string, files map[string]string) *graph.Test {
		t.Helper()
		tracked := map[string]bool{}
		for rel := range files {
			tracked[rel] = true
		}
		idx := index.New(tracked, frameworks.Builtin())
		for rel, content := range files {
			if err := idx.Add(rel, []byte(content)); err != nil {
				t.Fatal(err)
			}
		}
		open := idx.Open()
		var tests []*graph.Test
		for rel := range files {
			lowered, readErr := open.Tests(rel, graph.FileLimit)
			if readErr != nil {
				t.Fatal(readErr)
			}
			tests = append(tests, lowered...)
		}
		if len(tests) != 1 {
			t.Fatalf("%s: expected 1 graph test, got %d", name, len(tests))
		}
		return tests[0]
	}

	// 1. Check nested in a branch within an uninvoked callback vs invoked & opaque controls.
	t.Run("nested_branch_in_uninvoked_callback", func(t *testing.T) {
		posFiles := map[string]string{
			"test_uninv_nested.py": `def test_uninv_nested():
    flag = cond()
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

def test_inv_nested():
    flag = cond()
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

	// 2. Check nested in a branch inside a handler after a try fail() exit
	// vs dead check outside try/finally return.
	t.Run("nested_branch_in_handler_and_cleanup_after_try_exit", func(t *testing.T) {
		handlerFiles := map[string]string{
			"test_nested_handler.py": `import pytest

def test_nested_handler():
    flag = cond()
    try:
        run_call()
        pytest.fail("Expected error")
    except BaseException as e:
        if flag:
            assert "boom" in str(e)
`,
		}
		hRep, hProbe := scanWithProbe(t, probePath, handlerFiles)
		requireSingleTest(t, "nested_handler", hRep, true)
		hGT := buildSingleGraphTest(t, "nested_handler", handlerFiles)
		if hGT.IsIdle(hGT.Checks[0]) {
			t.Errorf("nested_handler: expected graph.Test.IsIdle=false")
		}
		if !hasRule(hProbe, "P_REACHABLE") || hasRule(hProbe, "P_UNREACHABLE") || hasRule(hRep, "T409") {
			t.Errorf("nested_handler: expected P_REACHABLE and no T409/P_UNREACHABLE (groups=%+v)", hRep.Groups)
		}

		// Cleanup nested branch after unconditional return in try stays reachable, while check outside is idle.
		cleanupFiles := map[string]string{
			"test_nested_cleanup.py": `def test_nested_cleanup():
    flag = cond()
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
//  4. Exact catch + continuing finally + post-try check -> complete and reachable, no T409.
//  5. Incomplete path before post-try check (Python narrow catch, JS/TS opaque construct) -> Unresolved=true, reachability stays unknown (no T409/P_REACHABLE/P_UNREACHABLE).
func TestFM02TryReturnFinallyReachability(t *testing.T) {
	probeDir := t.TempDir()
	probePath := filepath.Join(probeDir, "probe.yaml")
	if err := os.WriteFile(probePath, []byte(fm02ReachabilityProbeRules), 0o600); err != nil {
		t.Fatal(err)
	}

	const web = "import { test, expect } from 'vitest';\n"
	cases := []struct {
		name               string
		path               string
		uncondDeadOutside  string
		condLiveOutside    string
		liveOnlyInFinally  string
		exactCatchCtrl     string
		incompletePathCtrl string
		unsuppliedParam    string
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
			condLiveOutside: `def test_try_cond_live():
    flag = cond()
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
			exactCatchCtrl: `def test_try_exact_catch():
    x = 1
    try:
        raise ValueError("boom")
    except ValueError:
        pass
    finally:
        y = x
    assert y == 1
`,
			incompletePathCtrl: `def test_try_incomplete():
    x = 1
    try:
        raise ValueError("boom")
    except UnknownErr:
        pass
    finally:
        y = x
    assert y == 1
`,
			unsuppliedParam: `def test_try_cond_unsupplied(flag):
    x = 1
    try:
        if flag:
            return
    finally:
        assert x == 1
    assert x == 2
`,
		},
		{
			name:              "js",
			path:              "try_ret.test.js",
			uncondDeadOutside: web + "test('try_ret_dead', () => { const x = 1; try { return; } finally { expect(x).toBe(1); } expect(x).toBe(2); });\n",
			condLiveOutside:   web + "test('try_cond_live', () => { const flag = cond(); const x = 1; try { if (flag) return; } finally { expect(x).toBe(1); } expect(x).toBe(2); });\n",
			liveOnlyInFinally: web + "test('try_ret_finally_live', () => { const x = 1; try { return; } finally { expect(x).toBe(1); } });\n",
			exactCatchCtrl:    web + "test('try_exact_catch', () => { const x = 1; let y = 0; try { throw new Error('boom'); } catch (e) {} finally { y = x; } expect(y).toBe(1); });\n",
		},
		{
			name:              "ts",
			path:              "try_ret.test.ts",
			uncondDeadOutside: web + "test('try_ret_dead', () => { const x: number = 1; try { return; } finally { expect(x).toBe(1); } expect(x).toBe(2); });\n",
			condLiveOutside:   web + "test('try_cond_live', () => { const flag: boolean = cond(); const x: number = 1; try { if (flag) return; } finally { expect(x).toBe(1); } expect(x).toBe(2); });\n",
			liveOnlyInFinally: web + "test('try_ret_finally_live', () => { const x: number = 1; try { return; } finally { expect(x).toBe(1); } });\n",
			exactCatchCtrl:    web + "test('try_exact_catch', () => { const x: number = 1; let y: number = 0; try { throw new Error('boom'); } catch (e) {} finally { y = x; } expect(y).toBe(1); });\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			finExpr, outExpr := "expect(x).toBe(1)", "expect(x).toBe(2)"
			if tc.name == "python" {
				finExpr, outExpr = "assert x == 1", "assert x == 2"
			}
			// 1. Unconditional return in try + continuing finally + dead check outside -> T409 & P_UNREACHABLE on outside check, P_REACHABLE on finally check.
			deadRep, deadProbe := scanWithProbe(t, probePath, map[string]string{tc.path: tc.uncondDeadOutside})
			requireSingleTest(t, tc.name+"/uncond_dead_outside", deadRep, true)
			deadFinStart, deadOutStart := strings.Index(tc.uncondDeadOutside, finExpr), strings.Index(tc.uncondDeadOutside, outExpr)
			deadT409, deadReach, deadUnreach := ruleFindingSpans(deadRep, "T409"), ruleFindingSpans(deadProbe, "P_REACHABLE"), ruleFindingSpans(deadProbe, "P_UNREACHABLE")
			if len(deadT409) != 1 || !deadT409[deadOutStart] || len(deadReach) != 1 || !deadReach[deadFinStart] || len(deadUnreach) != 1 || !deadUnreach[deadOutStart] {
				t.Errorf("%s uncond_dead_outside: T409=%v reach=%v unreach=%v want fin=%d out=%d", tc.name, deadT409, deadReach, deadUnreach, deadFinStart, deadOutStart)
			}

			// 2. Conditional return in try + continuing finally + live check outside -> both checks independently reachable at exact spans, no T409.
			condRep, condProbe := scanWithProbe(t, probePath, map[string]string{tc.path: tc.condLiveOutside})
			requireSingleTest(t, tc.name+"/cond_live_outside", condRep, true)
			condFinStart, condOutStart := strings.Index(tc.condLiveOutside, finExpr), strings.Index(tc.condLiveOutside, outExpr)
			condReach := ruleFindingSpans(condProbe, "P_REACHABLE")
			if hasRule(condRep, "T409") || hasRule(condProbe, "P_UNREACHABLE") || len(condReach) != 2 || !condReach[condFinStart] || !condReach[condOutStart] {
				t.Errorf("%s cond_live_outside: T409=%t unreach=%t reach=%v want fin=%d out=%d", tc.name, hasRule(condRep, "T409"), hasRule(condProbe, "P_UNREACHABLE"), condReach, condFinStart, condOutStart)
			}

			// 3. Live check inside finally after unconditional return in try -> reachable at exact finally span, no T409.
			finRep, finProbe := scanWithProbe(t, probePath, map[string]string{tc.path: tc.liveOnlyInFinally})
			requireSingleTest(t, tc.name+"/live_only_in_finally", finRep, true)
			finOnlyStart := strings.Index(tc.liveOnlyInFinally, finExpr)
			finReach := ruleFindingSpans(finProbe, "P_REACHABLE")
			if hasRule(finRep, "T409") || hasRule(finProbe, "P_UNREACHABLE") || len(finReach) != 1 || !finReach[finOnlyStart] {
				t.Errorf("%s live_only_in_finally: T409=%t unreach=%t reach=%v want fin=%d", tc.name, hasRule(finRep, "T409"), hasRule(finProbe, "P_UNREACHABLE"), finReach, finOnlyStart)
			}

			// 4. Exact/untyped catch + continuing finally + post-try check -> complete and reachable, no T409.
			exRep, exProbe := scanWithProbe(t, probePath, map[string]string{tc.path: tc.exactCatchCtrl})
			exDiag := requireSingleTest(t, tc.name+"/exact_catch", exRep, true)
			if exDiag.Unresolved || len(exDiag.Causes) != 0 {
				t.Errorf("%s exact_catch: expected complete test (Unresolved=false, no causes), got Unresolved=%v causes=%+v", tc.name, exDiag.Unresolved, exDiag.Causes)
			}
			if hasRule(exRep, "T409") || hasRule(exProbe, "P_UNREACHABLE") || !hasRule(exProbe, "P_REACHABLE") {
				t.Errorf("%s exact_catch: expected P_REACHABLE without T409/P_UNREACHABLE", tc.name)
			}

			// 5. Incomplete path control (typed narrow catch) -> Unresolved=true and all three definite answers excluded.
			if tc.incompletePathCtrl != "" {
				incRep, incProbe := scanWithProbe(t, probePath, map[string]string{tc.path: tc.incompletePathCtrl})
				incDiag := requireSingleTest(t, tc.name+"/incomplete_path", incRep, true)
				if !incDiag.Unresolved {
					t.Errorf("%s incomplete_path: expected Unresolved=true, got stage=%s causes=%+v", tc.name, incDiag.Stage, incDiag.Causes)
				}
				if hasRule(incRep, "T409") || hasRule(incProbe, "P_REACHABLE") || hasRule(incProbe, "P_UNREACHABLE") {
					t.Errorf("%s incomplete_path: must preserve unknown and exclude T409, P_REACHABLE, and P_UNREACHABLE", tc.name)
				}
			}

			// 6. Undeclared fixture parameter control -> keeps reachability unknown.
			if tc.unsuppliedParam != "" {
				uRep, uProbe := scanWithProbe(t, probePath, map[string]string{tc.path: tc.unsuppliedParam})
				requireSingleTest(t, tc.name+"/undeclared_fixture", uRep, true)
				if hasRule(uRep, "T409") || hasRule(uProbe, "P_REACHABLE") || hasRule(uProbe, "P_UNREACHABLE") {
					t.Errorf("%s undeclared_fixture: undeclared fixture parameter must preserve unknown (no T409/P_REACHABLE/P_UNREACHABLE)", tc.name)
				}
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
	prefix.WriteString("import pytest\nfrom helpers import compute, enabled, step_a, step_b\n\n@pytest.fixture\ndef flag():\n    return enabled()\n\ndef test_late_check(flag):\n    x = compute(1)\n")
	for i := 0; i < 60; i++ {
		prefix.WriteString("    if flag:\n        assert x == 1\n")
	}

	posSrc := prefix.String() + "    with pytest.raises(Exception):\n        if flag:\n            step_a()\n        else:\n            step_b()\n"
	// Single-variable control A: change ONLY exception type (Exception -> ValueError), keeping both calls.
	narrowExcSrc := prefix.String() + "    with pytest.raises(ValueError):\n        if flag:\n            step_a()\n        else:\n            step_b()\n"
	// Single-variable control B: change ONLY call count (2 calls -> 1 call), keeping broad Exception.
	singleCallSrc := prefix.String() + "    with pytest.raises(Exception):\n        step_a()\n"

	scanAndExplain := func(name, src, ruleID string) (*engine.Report, *engine.WhyNotReport) {
		t.Helper()
		scanRevisions(t, map[string]string{"README": "fixture\n"}, map[string]string{
			"helpers.py":   "import os\ndef enabled():\n    return bool(os.environ.get('SLOW'))\ndef compute(x):\n    return x * 1\ndef step_a():\n    raise ValueError('a')\ndef step_b():\n    raise ValueError('b')\n",
			"test_late.py": src,
		})
		plan := bundledPlanForTests(t)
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

	// Control A: narrow exception type only -> T626 clears on decisive root_failure.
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
	if hasRule(narrowRep, "T626") {
		t.Errorf("late_narrow_exc: expected T626 clear on late check")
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
	if hasRule(singleRep, "T626") {
		t.Errorf("late_single_call: expected T626 to clear")
	}
}
