package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func scanToleranceFixture(t *testing.T, policyPath string, files map[string]string) *engine.Report {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")

	orig, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	plan, err := compile(policyPath, false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func requireUnsupportedSurfaces(t *testing.T, got []engine.UnsupportedFiles, wantLangs ...string) {
	t.Helper()
	gotMap := map[string]engine.UnsupportedFiles{}
	for _, u := range got {
		if u.Language == "" || u.Reason == "" || u.Files <= 0 {
			t.Errorf("incomplete unsupported surface record: %+v", u)
		}
		gotMap[u.Language] = u
	}
	for _, lang := range wantLangs {
		if _, ok := gotMap[lang]; !ok {
			t.Errorf("missing unsupported surface %q in %+v", lang, got)
		}
	}
	if len(gotMap) != len(wantLangs) {
		t.Errorf("unsupported surfaces = %+v, want exact languages %v", got, wantLangs)
	}
}

func TestRC11ToleranceOperandAcrossSurfaces(t *testing.T) {
	policyDir := t.TempDir()
	policyPath := filepath.Join(policyDir, "tolerance_truth.yaml")
	if err := os.WriteFile(policyPath, []byte(`schema: thinmint.rules/v1
rules:
  - id: ETOL_POS
    title: Wide tolerance true
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [wide_tolerance, test, item]
    witness: source_span
    risk: Tolerance is wide.
    advice: Tighten tolerance.
  - id: ETOL_NEG
    title: Wide tolerance false
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        not:
          fact: [wide_tolerance, test, item]
    witness: source_span
    risk: Tolerance is not wide.
    advice: None.
`), 0o644); err != nil {
		t.Fatal(err)
	}

	assertSurfaceControls := func(t *testing.T, files map[string]string, wideName, narrowName, dynamicName, unrelatedName string) {
		t.Helper()
		bundled := scanToleranceFixture(t, "", files)
		requireUnsupportedSurfaces(t, bundled.Run.Unsupported)
		discovered := map[string]bool{}
		for _, d := range bundled.Diagnostics {
			discovered[d.Test] = true
		}
		firedT635 := map[string]bool{}
		for _, g := range bundled.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T635" {
					firedT635[g.Test] = true
				}
			}
		}
		for _, name := range []string{wideName, narrowName, dynamicName, unrelatedName} {
			if !discovered[name] {
				t.Fatalf("test %s not discovered (discovered=%v)", name, discovered)
			}
		}
		if !firedT635[wideName] {
			t.Errorf("%s expected T635 to fire", wideName)
		}
		if firedT635[narrowName] {
			t.Errorf("%s expected T635 to clear (narrow tolerance)", narrowName)
		}
		if firedT635[dynamicName] {
			t.Errorf("%s expected T635 to abstain (dynamic/omitted tolerance)", dynamicName)
		}
		if firedT635[unrelatedName] {
			t.Errorf("%s expected T635 not to fire (unrelated helper)", unrelatedName)
		}

		// Three-valued probe: wide -> POS=true NEG=false; narrow -> POS=false NEG=true; dynamic/omitted -> both withheld (Unknown).
		probe := scanToleranceFixture(t, policyPath, files)
		fired := map[string]map[string]bool{}
		for _, g := range probe.Groups {
			if fired[g.Test] == nil {
				fired[g.Test] = map[string]bool{}
			}
			for _, f := range g.Findings {
				fired[g.Test][f.Rule.ID] = true
			}
		}
		if !fired[wideName]["ETOL_POS"] || fired[wideName]["ETOL_NEG"] {
			t.Errorf("%s expected POS=true NEG=false, got %v", wideName, fired[wideName])
		}
		if fired[narrowName]["ETOL_POS"] || !fired[narrowName]["ETOL_NEG"] {
			t.Errorf("%s expected POS=false NEG=true, got %v", narrowName, fired[narrowName])
		}
		if fired[dynamicName]["ETOL_POS"] || fired[dynamicName]["ETOL_NEG"] {
			t.Errorf("%s expected Unknown (both withheld), got %v", dynamicName, fired[dynamicName])
		}
	}

	t.Run("go_testify_InDelta", func(t *testing.T) {
		assertSurfaceControls(t, map[string]string{
			"go.mod": "module example.com/calc\n\ngo 1.22\n",
			"calc.go": `package calc

func Price(amount, rate float64) float64 {
	return amount * (1.0 + rate)
}
`,
			"calc_test.go": `package calc

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWide(t *testing.T) {
	assert.InDelta(t, 120.0, Price(100.0, 0.2), 1000.0)
}

func TestNarrow(t *testing.T) {
	assert.InDelta(t, 120.0, Price(100.0, 0.2), 5.0)
}

func TestDynamic(t *testing.T) {
	delta := loadDelta()
	assert.InDelta(t, 120.0, Price(100.0, 0.2), delta)
}
`,
			"unrelated_test.go": `package calc

import "testing"

func InDelta(_ *testing.T, _, _, _ float64) {}

func TestUnrelated(t *testing.T) {
	InDelta(t, 120.0, Price(100.0, 0.2), 1000.0)
}
`,
		}, "TestWide", "TestNarrow", "TestDynamic", "TestUnrelated")
	})

	assertUnsupportedSurface := func(t *testing.T, files map[string]string, wantLang string) {
		t.Helper()
		bundled := scanToleranceFixture(t, "", files)
		if bundled.Run.Tests != 0 || len(bundled.Groups) != 0 {
			t.Fatalf("unsupported surface %s unexpectedly analyzed tests=%d groups=%+v", wantLang, bundled.Run.Tests, bundled.Groups)
		}
		requireUnsupportedSurfaces(t, bundled.Run.Unsupported, wantLang)
	}

	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run("web_chai_closeTo_"+ext, func(t *testing.T) {
			prod := "calc." + ext
			testFile := "calc.test." + ext
			unrelatedFile := "unrelated.test." + ext
			assertUnsupportedSurface(t, map[string]string{
				prod: `export function price(amount, rate) {
  return amount * (1.0 + rate);
}
`,
				testFile: `import { assert, expect } from "chai";
import { price } from "./calc";

test("wide", () => {
  expect(price(100, 0.2)).to.be.closeTo(120, 1000);
});

test("narrow", () => {
  assert.closeTo(price(100, 0.2), 120, 5);
});

test("dynamic", () => {
  const delta = loadDelta();
  assert.closeTo(price(100, 0.2), 120, delta);
});
test("omitted", () => {
  assert.closeTo(price(100, 0.2), 120);
});
`,
				unrelatedFile: `import { price } from "./calc";

function closeTo(a, b, d) {}

test("unrelated", () => {
  closeTo(price(100, 0.2), 120, 1000);
});
`,
			}, ext)
		})
	}

	t.Run("php_phpunit_assertEqualsWithDelta", func(t *testing.T) {
		assertUnsupportedSurface(t, map[string]string{
			"App/Calc.php": `<?php
namespace App;

class Calc {
    public function price($amount, $rate) {
        return $amount * (1.0 + $rate);
    }
}
`,
			"tests/CalcTest.php": `<?php
use App\Calc;
use PHPUnit\Framework\TestCase;

function assertEqualsWithDelta($e, $a, $d) {}

class CalcTest extends TestCase {
    public function testWide() {
        $calc = new Calc();
        $this->assertEqualsWithDelta(120.0, $calc->price(100.0, 0.2), 1000.0);
    }

    public function testNarrow() {
        $calc = new Calc();
        $this->assertEqualsWithDelta(120.0, $calc->price(100.0, 0.2), 5.0);
    }

    public function testDynamic() {
        $calc = new Calc();
        $delta = loadDelta();
        $this->assertEqualsWithDelta(120.0, $calc->price(100.0, 0.2), $delta);
    }

    public function testUnrelated() {
        $calc = new Calc();
        assertEqualsWithDelta(120.0, $calc->price(100.0, 0.2), 1000.0);
    }
}
`,
		}, "php")
	})

	t.Run("cpp_gtest_EXPECT_NEAR", func(t *testing.T) {
		assertUnsupportedSurface(t, map[string]string{
			"calc.h": `inline double price(double amount, double rate) {
  return amount * (1.0 + rate);
}
`,
			"calc_test.cpp": `#include <gtest/gtest.h>
#include "calc.h"

TEST(CalcSuite, Wide) {
  EXPECT_NEAR(price(100.0, 0.2), 120.0, 1000.0);
}

TEST(CalcSuite, Narrow) {
  EXPECT_NEAR(price(100.0, 0.2), 120.0, 5.0);
}

TEST(CalcSuite, Dynamic) {
  double delta = loadDelta();
  EXPECT_NEAR(price(100.0, 0.2), 120.0, delta);
}
`,
			"unrelated_test.cpp": `#include <catch2/catch_test_macros.hpp>
#include "calc.h"

void EXPECT_NEAR(double a, double b, double d) {}

TEST_CASE("unrelated") {
  EXPECT_NEAR(price(100.0, 0.2), 120.0, 1000.0);
}
`,
		}, "cpp")
	})

	t.Run("python_pytest_approx_regression_and_dynamic", func(t *testing.T) {
		assertSurfaceControls(t, map[string]string{
			"calc.py": `def price(amount, rate):
    return amount * (1.0 + rate)
`,
			"test_calc.py": `import pytest
from calc import price

def test_wide():
    assert price(100, 0.2) == pytest.approx(120, abs=1000)

def test_narrow():
    assert price(100, 0.2) == pytest.approx(120, abs=5)

def test_dynamic():
    delta = load_delta()
    assert price(100, 0.2) == pytest.approx(120, abs=delta)

def test_unrelated(pytest):
    assert price(100, 0.2) == pytest.approx(120, abs=1000)
`,
		}, "test_wide", "test_narrow", "test_dynamic", "test_unrelated")
	})

	t.Run("python_approx_binding_and_abs_without_rel_soundness", func(t *testing.T) {
		files := map[string]string{
			"calc.py": `def price(amount, rate):
    return amount * (1.0 + rate)

def measure():
    return 5e-13
`,
			"test_from_import.py": `from pytest import approx
from calc import measure, price

def test_bound_from_import_approx_fires():
    assert price(100, 0.2) == approx(120, abs=1000)

def test_omitted_explicit_tol_uses_pytest_defaults_narrow():
    assert price(100, 0.2) == approx(120)

def test_omitted_explicit_tol_uses_pytest_defaults_wide():
    assert measure() == approx(5e-13)

def test_dynamic_tol_abstains():
    assert price(100, 0.2) == approx(120, rel=load())

def test_abs_without_rel_does_not_admit_default_rel():
    assert price(1000001, 0) == approx(1000000, abs=0.01)

def test_explicit_rel_and_abs_admits_candidate():
    assert price(1000001, 0) == approx(1000000, rel=1e-6, abs=0.01)

def test_rel_without_abs_retains_default_abs():
    assert measure() == approx(5e-13, rel=0.01)

def test_rel_with_zero_abs_clears():
    assert measure() == approx(5e-13, rel=0.01, abs=0)

def test_valid_nan_ok_false_fires():
    assert price(100, 0.2) == approx(120, abs=1000, nan_ok=False)

def test_duplicate_rel_binding_abstains():
    assert price(100, 0.2) == approx(120, 0.01, rel=1000)

def test_duplicate_rel_with_none_abstains():
    assert price(100, 0.2) == approx(120, None, rel=1000)

def test_unknown_keyword_abstains():
    assert price(100, 0.2) == approx(120, rel=1000, extra=1)

def test_extra_positional_arg_abstains():
    assert price(100, 0.2) == approx(120, 1000, 1000, False, 1)

def test_unmodeled_nan_ok_abstains():
    assert price(100, 0.2) == approx(120, abs=1000, nan_ok=allow_nan())
`,
			"test_local_approx.py": `from calc import price

def approx(x, abs=0):
    return x

def test_local_same_name_approx_clears():
    assert price(100, 0.2) == approx(120, abs=1000)
`,
			"test_shadowed_pytest.py": `import pytest
from calc import price

def test_local_shadowed_pytest_clears():
    pytest = fake_pytest()
    assert price(100, 0.2) == pytest.approx(120, abs=1000)
`,
		}

		bundled := scanToleranceFixture(t, "", files)
		discovered := map[string]bool{}
		for _, d := range bundled.Diagnostics {
			discovered[d.Test] = true
		}
		firedT635 := map[string]bool{}
		for _, g := range bundled.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T635" {
					firedT635[g.Test] = true
				}
			}
		}

		wantT635 := map[string]bool{
			"test_bound_from_import_approx_fires":                   true,
			"test_explicit_rel_and_abs_admits_candidate":            true,
			"test_rel_without_abs_retains_default_abs":              true,
			"test_rel_with_zero_abs_clears":                         false,
			"test_abs_without_rel_does_not_admit_default_rel":       false,
			"test_omitted_explicit_tol_uses_pytest_defaults_narrow": false,
			"test_omitted_explicit_tol_uses_pytest_defaults_wide":   true,
			"test_dynamic_tol_abstains":                             false,
			"test_valid_nan_ok_false_fires":                         true,
			"test_duplicate_rel_binding_abstains":                   false,
			"test_duplicate_rel_with_none_abstains":                 false,
			"test_unknown_keyword_abstains":                         false,
			"test_extra_positional_arg_abstains":                    false,
			"test_unmodeled_nan_ok_abstains":                        false,
			"test_local_same_name_approx_clears":                    false,
			"test_local_shadowed_pytest_clears":                     false,
		}
		for name, want := range wantT635 {
			if !discovered[name] {
				t.Fatalf("test %s not discovered", name)
			}
			if firedT635[name] != want {
				t.Errorf("%s: T635 fired=%v, want %v", name, firedT635[name], want)
			}
		}

		probe := scanToleranceFixture(t, policyPath, files)
		fired := map[string]map[string]bool{}
		for _, g := range probe.Groups {
			if fired[g.Test] == nil {
				fired[g.Test] = map[string]bool{}
			}
			for _, f := range g.Findings {
				fired[g.Test][f.Rule.ID] = true
			}
		}
		if fired["test_abs_without_rel_does_not_admit_default_rel"]["ETOL_POS"] || !fired["test_abs_without_rel_does_not_admit_default_rel"]["ETOL_NEG"] {
			t.Errorf("abs-without-rel expected POS=false NEG=true, got %v", fired["test_abs_without_rel_does_not_admit_default_rel"])
		}
		if !fired["test_explicit_rel_and_abs_admits_candidate"]["ETOL_POS"] || fired["test_explicit_rel_and_abs_admits_candidate"]["ETOL_NEG"] {
			t.Errorf("explicit rel+abs expected POS=true NEG=false, got %v", fired["test_explicit_rel_and_abs_admits_candidate"])
		}
		if !fired["test_rel_without_abs_retains_default_abs"]["ETOL_POS"] || fired["test_rel_without_abs_retains_default_abs"]["ETOL_NEG"] {
			t.Errorf("rel-without-abs expected POS=true NEG=false, got %v", fired["test_rel_without_abs_retains_default_abs"])
		}
		if fired["test_rel_with_zero_abs_clears"]["ETOL_POS"] || !fired["test_rel_with_zero_abs_clears"]["ETOL_NEG"] {
			t.Errorf("rel-with-zero-abs expected POS=false NEG=true, got %v", fired["test_rel_with_zero_abs_clears"])
		}
		if fired["test_omitted_explicit_tol_uses_pytest_defaults_narrow"]["ETOL_POS"] || !fired["test_omitted_explicit_tol_uses_pytest_defaults_narrow"]["ETOL_NEG"] {
			t.Errorf("omitted explicit tol (narrow) expected POS=false NEG=true, got %v", fired["test_omitted_explicit_tol_uses_pytest_defaults_narrow"])
		}
		if !fired["test_omitted_explicit_tol_uses_pytest_defaults_wide"]["ETOL_POS"] || fired["test_omitted_explicit_tol_uses_pytest_defaults_wide"]["ETOL_NEG"] {
			t.Errorf("omitted explicit tol (near zero) expected POS=true NEG=false, got %v", fired["test_omitted_explicit_tol_uses_pytest_defaults_wide"])
		}
		if fired["test_dynamic_tol_abstains"]["ETOL_POS"] || fired["test_dynamic_tol_abstains"]["ETOL_NEG"] {
			t.Errorf("dynamic tol expected Unknown (both withheld), got %v", fired["test_dynamic_tol_abstains"])
		}
		if !fired["test_valid_nan_ok_false_fires"]["ETOL_POS"] || fired["test_valid_nan_ok_false_fires"]["ETOL_NEG"] {
			t.Errorf("valid nan_ok=False expected POS=true NEG=false, got %v", fired["test_valid_nan_ok_false_fires"])
		}
		for _, name := range []string{
			"test_duplicate_rel_binding_abstains",
			"test_duplicate_rel_with_none_abstains",
			"test_unknown_keyword_abstains",
			"test_extra_positional_arg_abstains",
			"test_unmodeled_nan_ok_abstains",
		} {
			if fired[name]["ETOL_POS"] || fired[name]["ETOL_NEG"] {
				t.Errorf("%s expected Unknown (both withheld), got %v", name, fired[name])
			}
		}
	})
}
