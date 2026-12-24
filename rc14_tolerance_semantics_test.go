package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/index"
)

// Each probe rule reports one truth value of wide_tolerance, so a check that
// triggers neither is unknown.
const toleranceProbePolicy = `schema: thinmint.rules/v1
rules:
  - id: WIDE
    title: Wide
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [wide_tolerance, test, item]
    witness: source_span
    risk: Wide.
    advice: Tighten.
  - id: NARROW
    title: Not wide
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
    risk: None.
    advice: None.
`

// TestToleranceSemanticsPerFramework reads the truth of wide_tolerance through
// scan output. A test's name says the expected answer: wide, narrow or unknown.
// Every subject returns a value the arguments cannot explain, so a tolerance is
// wide only when it admits zero or the argument.
func TestToleranceSemanticsPerFramework(t *testing.T) {
	policy := filepath.Join(t.TempDir(), "probe.yaml")
	if err := os.WriteFile(policy, []byte(toleranceProbePolicy), 0o600); err != nil {
		t.Fatal(err)
	}
	java := map[string]string{"src/main/java/shop/Calc.java": "package shop;\npublic class Calc { public static double price(double x) { return x * 1.2; } }\n"}
	kotlin := map[string]string{"src/main/kotlin/Calc.kt": "package shop\nclass Calc { fun price(x: Double): Double = x * 1.2 }\n"}
	csharp := map[string]string{"Shop/Calc.cs": "namespace Shop { public class Calc { public static double Price(double x) => x * 1.2; } }\n"}
	ruby := map[string]string{"lib/calc.rb": "class Calc\n  def price(x)\n    x * 1.2\n  end\nend\n"}
	cpp := map[string]string{"calc.h": "inline double price(double x) { return x * 1.2; }\n"}

	csTest := func(imports, attr, body string) string {
		return imports + "using Shop;\nnamespace Shop.Tests { public class CalcTests {\n  static double Load() => 1;\n" +
			regexp.MustCompile(`(?m)^(\w+): (.*)$`).ReplaceAllString(body, "  ["+attr+"] public void $1() { $2 }") + "} }\n"
	}
	jvmTest := func(head, fn, tail, body string) string {
		return head + regexp.MustCompile(`(?m)^(\w+): (.*)$`).ReplaceAllString(body, "  @Test "+fn+" $1() { $2 }") + tail
	}

	for _, tc := range []struct {
		name    string
		support map[string]string
		path    string
		src     string
	}{
		{"xunit", csharp, "Shop.Tests/CalcTests.cs", csTest("using System;\nusing Xunit;\n", "Fact", `
two_digits: Assert.Equal(1.2, Calc.Price(1.0), 2);
zero_digits: Assert.Equal(0.2, Calc.Price(1.0), 0);
two_digits_named: Assert.Equal(1.2, Calc.Price(1.0), precision: 2);
unknown_precision_variable: int digits = (int)Load(); Assert.Equal(1.2, Calc.Price(1.0), digits);
unknown_rounding: Assert.Equal(1.2, Calc.Price(1.0), 2, MidpointRounding.ToEven);
wide_tolerance: Assert.Equal(1.2, Calc.Price(1.0), 2.0);
narrow_tolerance: Assert.Equal(1.2, Calc.Price(1.0), 0.1);
wide_tolerance_named: Assert.Equal(1.2, Calc.Price(1.0), tolerance: 2);
wide_reordered: Assert.Equal(actual: Calc.Price(1.0), expected: 1.2, tolerance: 2.0);
unknown_tolerance_variable: double tol = Load(); Assert.Equal(1.2, Calc.Price(1.0), tol);
unknown_comparer: Assert.Equal(1.2, Calc.Price(1.0), Comparers.Loose);
unknown_timespan: Assert.Equal(1.2, Calc.Price(1.0), TimeSpan.FromDays(1));
unknown_not_equal: Assert.NotEqual(1.2, Calc.Price(1.0), 2.0);
narrow_exact: Assert.Equal(1.2, Calc.Price(1.0));
`)},
		{"nunit", csharp, "Shop.Tests/CalcTests.cs", csTest("using NUnit.Framework;\nusing NUnit.Framework.Legacy;\n", "Test", `
wide_within: Assert.That(Calc.Price(1.0), Is.EqualTo(1.2).Within(2));
narrow_within: Assert.That(Calc.Price(1.0), Is.EqualTo(1.2).Within(0.1));
small_percent: Assert.That(Calc.Price(1.0), Is.EqualTo(1.2).Within(2).Percent);
large_percent: Assert.That(Calc.Price(1.0), Is.EqualTo(1.2).Within(100).Percent);
unknown_ulps: Assert.That(Calc.Price(1.0), Is.EqualTo(1.2).Within(2).Ulps);
unknown_within_variable: var tol = Load(); Assert.That(Calc.Price(1.0), Is.EqualTo(1.2).Within(tol));
unknown_not_within: Assert.That(Calc.Price(1.0), Is.Not.EqualTo(1.2).Within(2));
unknown_comparer: Assert.That(Calc.Price(1.0), Is.EqualTo(1.2).Using(Comparers.Loose));
unknown_all: Assert.That(Calc.Price(1.0), Is.All.EqualTo(1.2));
narrow_exact: Assert.That(Calc.Price(1.0), Is.EqualTo(1.2));
wide_classic: ClassicAssert.AreEqual(1.2, Calc.Price(1.0), 2);
unknown_classic_variable: double tol = Load(); ClassicAssert.AreEqual(1.2, Calc.Price(1.0), tol);
narrow_classic_message: string why = Name(); ClassicAssert.AreEqual(1.2, Calc.Price(1.0), why);
`)},
		{"mstest", csharp, "Shop.Tests/CalcTests.cs", csTest("using Microsoft.VisualStudio.TestTools.UnitTesting;\n", "TestMethod", `
wide_delta: Assert.AreEqual(1.2, Calc.Price(1.0), 2, "price");
narrow_delta: Assert.AreEqual(1.2, Calc.Price(1.0), delta: 0.1);
unknown_delta_variable: double tol = Load(); Assert.AreEqual(1.2, Calc.Price(1.0), tol);
narrow_message: Assert.AreEqual(1.2, Calc.Price(1.0), $"price {Load()}");
narrow_to_string: Assert.AreEqual(1.2, Calc.Price(1.0), Load().ToString());
`)},
		{"shouldly", csharp, "Shop.Tests/CalcTests.cs", csTest("using Xunit;\nusing Shouldly;\n", "Fact", `
wide_tolerance: Calc.Price(1.0).ShouldBe(1.2, 2);
narrow_tolerance: Calc.Price(1.0).ShouldBe(1.2, 0.1);
unknown_tolerance_variable: var tol = Load(); Calc.Price(1.0).ShouldBe(1.2, tol);
unknown_not_tolerance: Calc.Price(1.0).ShouldNotBe(1.2, 2.0);
narrow_message: Calc.Price(1.0).ShouldBe(1.2, "price");
`)},
		{"fluentassertions", csharp, "Shop.Tests/CalcTests.cs", csTest("using Xunit;\nusing FluentAssertions;\n", "Fact", `
unknown_approximately: Calc.Price(1.0).Should().BeApproximately(1.2, 2);
unknown_options: Calc.Price(1.0).Should().BeEquivalentTo(1.2, o => o.Excluding(x => x));
narrow_because: Calc.Price(1.0).Should().Be(1.2, because: "tax applies");
`)},
		{"junit5", java, "src/test/java/shop/CalcTest.java", jvmTest("package shop;\nimport org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass CalcTest {\n  static final double LOOSE = load();\n", "void", "}\n", `
wide_delta: assertEquals(1.2, Calc.price(1.0), 2);
narrow_delta: assertEquals(1.2, Calc.price(1.0), 0.1, "price");
unknown_delta_field: assertEquals(1.2, Calc.price(1.0), LOOSE);
unknown_delta_local: var tol = 1.0 * 2; assertEquals(1.2, Calc.price(1.0), tol);
unknown_inherited: assertEquals(1.2, Calc.price(1.0), INHERITED);
unknown_not_equal: assertNotEquals(1.2, Calc.price(1.0), 2.0);
narrow_message: String why = name(); assertEquals(1.2, Calc.price(1.0), why);
narrow_supplier: assertEquals(1.2, Calc.price(1.0), () -> "price");
narrow_to_string: assertEquals(1.2, Calc.price(1.0), load().toString());
narrow_formatted: assertEquals(1.2, Calc.price(1.0), "price %s".formatted(load()));
unknown_call_delta: assertEquals(1.2, Calc.price(1.0), load().size());
`)},
		{"junit4", java, "src/test/java/shop/CalcTest.java", jvmTest("package shop;\nimport org.junit.Test;\nimport static org.junit.Assert.*;\npublic class CalcTest {\n", "public void", "}\n", `
wide_delta: assertEquals(1.2, Calc.price(1.0), 2.0);
narrow_delta: assertEquals("price", 1.2, Calc.price(1.0), 0.1);
unknown_delta_variable: double tol = load(); assertEquals(1.2, Calc.price(1.0), tol);
narrow_message: String why = name(); assertEquals(why, 1.2, Calc.price(1.0));
unknown_overload: assertEquals(load(), Calc.price(1.0), load());
`)},
		{"testng", java, "src/test/java/shop/CalcTest.java", jvmTest("package shop;\nimport org.testng.annotations.Test;\nimport static org.testng.Assert.*;\npublic class CalcTest {\n", "public void", "}\n", `
wide_delta: assertEquals(Calc.price(1.0), 1.2, 2.0);
narrow_message: assertEquals(Calc.price(1.0), 1.2, "price");
unknown_delta_variable: double tol = load(); assertEquals(Calc.price(1.0), 1.2, tol);
`)},
		{"hamcrest", java, "src/test/java/shop/CalcTest.java", jvmTest("package shop;\nimport org.junit.jupiter.api.Test;\nimport static org.hamcrest.MatcherAssert.assertThat;\nimport static org.hamcrest.Matchers.*;\nclass CalcTest {\n", "void", "}\n", `
wide_close: assertThat(Calc.price(1.0), is(closeTo(1.2, 2.0)));
narrow_close: assertThat(Calc.price(1.0), closeTo(1.2, 0.1));
unknown_close_variable: double tol = load(); assertThat(Calc.price(1.0), closeTo(1.2, tol));
unknown_not_close: assertThat(Calc.price(1.0), not(closeTo(1.2, 2.0)));
`)},
		{"assertj", java, "src/test/java/shop/CalcTest.java", jvmTest("package shop;\nimport org.junit.jupiter.api.Test;\nimport static org.assertj.core.api.Assertions.*;\nclass CalcTest {\n", "void", "}\n", `
unknown_offset: assertThat(Calc.price(1.0)).isCloseTo(1.2, within(2.0));
unknown_equal_offset: assertThat(Calc.price(1.0)).isEqualTo(1.2, offset(2.0));
narrow_exact: assertThat(Calc.price(1.0)).isEqualTo(1.2);
`)},
		{"kotlin_test", kotlin, "src/test/kotlin/CalcTest.kt", jvmTest("package shop\nimport kotlin.test.*\nclass CalcTest {\n  val loose: Double = load()\n", "fun", "}\n", `
wide_named: val c = Calc(); assertEquals(1.2, c.price(1.0), absoluteTolerance = 2.0)
wide_positional: val c = Calc(); assertEquals(1.2, c.price(1.0), 2.0, "price")
narrow_named: val c = Calc(); assertEquals(1.2, c.price(1.0), absoluteTolerance = 0.1)
wide_reordered: val c = Calc(); assertEquals(actual = c.price(1.0), expected = 1.2, absoluteTolerance = 2.0)
unknown_property: val c = Calc(); assertEquals(1.2, c.price(1.0), loose)
unknown_not_equal: val c = Calc(); assertNotEquals(1.2, c.price(1.0), absoluteTolerance = 2.0)
narrow_message: val c = Calc(); assertEquals(1.2, c.price(1.0), "price")
narrow_lambda: val c = Calc(); assertEquals(1.2, c.price(1.0)) { "price" }
narrow_to_string: val c = Calc(); assertEquals(1.2, c.price(1.0), load().toString())
`)},
		{"kotest", kotlin, "src/test/kotlin/CalcTest.kt", jvmTest("package shop\nimport org.junit.jupiter.api.Test\nimport io.kotest.matchers.shouldBe\nimport io.kotest.matchers.shouldNotBe\nimport io.kotest.matchers.doubles.plusOrMinus\nclass CalcTest {\n", "fun", "}\n", `
wide_infix: val c = Calc(); c.price(1.0) shouldBe (1.2 plusOrMinus 2.0)
narrow_infix: val c = Calc(); c.price(1.0) shouldBe (1.2 plusOrMinus 0.1)
wide_call: val c = Calc(); c.price(1.0).shouldBe(1.2 plusOrMinus 2.0)
unknown_percentage: val c = Calc(); c.price(1.0) shouldBe (1.2 plusOrMinus 50.percent)
unknown_not: val c = Calc(); c.price(1.0) shouldNotBe (1.2 plusOrMinus 2.0)
narrow_exact: val c = Calc(); c.price(1.0) shouldBe 1.2
`)},
		{"rspec", ruby, "spec/calc_spec.rb", "require 'calc'\nRSpec.describe Calc do\n" + regexp.MustCompile(`(?m)^(\w+): (.*)$`).ReplaceAllString(`
wide_of: expect(c.price(1.0)).to be_within(5).of(1.2)
narrow_of: expect(c.price(1.0)).to be_within(0.1).of(1.2)
small_percent: expect(c.price(1.0)).to be_within(5).percent_of(1.2)
large_percent: expect(c.price(1.0)).to be_within(100).percent_of(1.2)
unknown_variable: expect(c.price(1.0)).to be_within(load_tolerance).of(1.2)
unknown_negated: expect(c.price(1.0)).not_to be_within(5).of(1.2)
narrow_exact: expect(c.price(1.0)).to eq(1.2)
`, "  it '$1' do\n    c = Calc.new\n    $2\n  end") + "end\n"},
		{"gtest", cpp, "calc_test.cc", `#include <gtest/gtest.h>
#include "calc.h"
TEST(Calc, wide_near) { EXPECT_NEAR(price(1.0), 1.2, 2.0); }
TEST(Calc, narrow_near) { EXPECT_NEAR(price(1.0), 1.2, 0.1); }
TEST(Calc, unknown_variable) { double tol = load(); EXPECT_NEAR(price(1.0), 1.2, tol); }
`},
		{"catch2", cpp, "calc_test.cc", `#include <catch2/catch_all.hpp>
#include "calc.h"
TEST_CASE("unknown_approx") { REQUIRE(price(1.0) == Approx(1.2)); }
TEST_CASE("unknown_margin") { REQUIRE(price(1.0) == Catch::Approx(1.2).margin(2.0)); }
TEST_CASE("unknown_within") { REQUIRE_THAT(price(1.0), WithinAbs(1.2, 2.0)); }
TEST_CASE("narrow_exact") { REQUIRE(price(1.0) == 1.2); }
`},
		{"doctest", cpp, "calc_test.cc", `#include <doctest/doctest.h>
#include "calc.h"
TEST_CASE("unknown_epsilon") { CHECK(price(1.0) == doctest::Approx(1.2).epsilon(2.0)); }
TEST_CASE("narrow_other_wrapper") { CHECK(price(1.0) == Money(1.2)); }
`},
		{"jest", map[string]string{"calc.js": "export function price(x) { return x * 1.2; }\n"}, "calc.test.js", `import { price } from "./calc";
test("unknown_close", () => { expect(price(1.0)).toBeCloseTo(1.2, 0); });
test("narrow_exact", () => { expect(price(1.0)).toBe(1.2); });
`},
		{"pytest", map[string]string{"calc.py": "def price(x): return x * 1.2\ndef tiny(): return 5e-13\n"}, "test_prices.py", `from calc import price, tiny
from pytest import approx

def test_wide_boundary():
    assert price(10) == approx(12, abs=2)

def test_wide_reversed():
    assert approx(12, rel=0.25, abs=0) == price(10)

def test_narrow_reversed():
    assert approx(12, rel=0.1, abs=0) == price(10)

def test_wide_abs_none():
    assert tiny() == approx(5e-13, abs=None, rel=0)

def test_narrow_abs_zero():
    assert tiny() == approx(5e-13, abs=0, rel=0)

def test_unknown_negated():
    assert price(5) != approx(12, abs=3)
`},
		{"unittest", map[string]string{"calc.py": "def price(x): return x * 1.2\n"}, "test_prices.py", `import unittest
from calc import price

class TestPrice(unittest.TestCase):
    def test_wide_delta(self):
        self.assertAlmostEqual(price(10), 12, delta=2)
    def test_narrow_delta(self):
        self.assertAlmostEqual(price(10), 12, delta=1)
    def test_unknown_places(self):
        self.assertAlmostEqual(price(10), 12, places=2)
`},
		{"testify", map[string]string{"go.mod": "module example.com/calc\n\ngo 1.22\n", "calc.go": "package calc\n\nfunc Price(x float64) float64 { return x * 1.2 }\n"}, "calc_test.go", `package calc

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func Test_wide_delta(t *testing.T) { assert.InDelta(t, 1.2, Price(1.0), 2.0) }

func Test_wide_boundary(t *testing.T) { assert.InDelta(t, 12.0, Price(10.0), 2.0) }

func Test_narrow_delta(t *testing.T) { assert.InDelta(t, 12.0, Price(10.0), 1.0) }

func Test_wide_method(t *testing.T) { assert.New(t).InDelta(12.0, Price(10.0), 2.0) }

func Test_narrow_method(t *testing.T) { assert.New(t).InDelta(12.0, Price(10.0), 1.0) }

func Test_unknown_epsilon(t *testing.T) { assert.InEpsilon(t, 1.2, Price(1.0), 2.0) }

func Test_narrow_exact(t *testing.T) { assert.Equal(t, 1.2, Price(1.0)) }
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{tc.path: tc.src}
			for path, src := range tc.support {
				files[path] = src
			}
			rep := scanToleranceFixture(t, policy, files)
			unsupportedByFramework := map[string]string{
				"xunit": "cs", "nunit": "cs", "mstest": "cs", "shouldly": "cs", "fluentassertions": "cs",
				"junit5": "java", "junit4": "java", "testng": "java", "hamcrest": "java", "assertj": "java",
				"kotlin_test": "kt", "kotest": "kt",
				"rspec": "rb",
				"gtest": "cpp", "catch2": "cpp", "doctest": "cpp",
				"jest": "js",
			}
			if wantUnsupported, ok := unsupportedByFramework[tc.name]; ok {
				if rep.Run.Tests != 0 || len(rep.Groups) != 0 {
					t.Fatalf("unsupported framework %s unexpectedly analyzed tests=%d groups=%+v", tc.name, rep.Run.Tests, rep.Groups)
				}
				requireUnsupportedSurfaces(t, rep.Run.Unsupported, wantUnsupported)
				return
			}
			requireUnsupportedSurfaces(t, rep.Run.Unsupported)
			got := map[string]string{}
			for _, d := range rep.Diagnostics {
				if d.Checks == 0 {
					t.Errorf("%s has no recorded check", d.Test)
				}
				got[d.Test] = "unknown"
			}
			for _, g := range rep.Groups {
				for _, f := range g.Findings {
					got[g.Test] = strings.ToLower(f.Rule.ID)
				}
			}
			if want := strings.Count(tc.src, "wide_") + strings.Count(tc.src, "narrow_") + strings.Count(tc.src, "unknown_"); len(got) != want {
				t.Errorf("found %d tests, want %d: %v", len(got), want, got)
			}
			for name, state := range got {
				if !strings.Contains(name, state+"_") {
					t.Errorf("%s: wide tolerance is %s", name, state)
				}
			}
			bundled := scanToleranceFixture(t, "", files)
			fired := map[string]bool{}
			for _, g := range bundled.Groups {
				for _, f := range g.Findings {
					fired[g.Test] = fired[g.Test] || f.Rule.ID == "T635"
				}
			}
			for name := range got {
				if want := strings.Contains(name, "wide_"); fired[name] != want {
					t.Errorf("%s: T635=%v, want %v", name, fired[name], want)
				}
			}
		})
	}
}

// TestVariadicNeedlesAreAllConstraints scans string checks whose extra
// arguments are further needles or another constraint, not a message.
func TestVariadicNeedlesAreAllConstraints(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  map[string]bool
	}{
		{"pest", map[string]string{
			"src/Prod.php": "<?php\nnamespace Shop;\nclass Prod {\n  public static function tag(string $x): string { return 'red!'; }\n  public static function map(string $x): array { return ['red' => 1]; }\n}\n",
			"tests/TagTest.php": `<?php
use Shop\Prod;
it('one needle', function () { expect(Prod::tag('red'))->toContain('red'); });
it('many needles', function () { expect(Prod::tag('red'))->toContain('red', '!'); });
it('one key', function () { expect(Prod::map('red'))->toHaveKey('red'); });
it('key with value', function () { expect(Prod::map('red'))->toHaveKey('red', 1); });
`}, map[string]bool{"one needle": true, "many needles": false, "one key": true, "key with value": false}},
		{"rspec", map[string]string{
			"prod.rb": "def tag(x)\n  \"#{x}!\"\nend\n",
			"tag_spec.rb": `require_relative 'prod'
RSpec.describe 'tag' do
  it 'one needle' do
    expect(tag('red')).to include('red')
  end
  it 'many needles' do
    expect(tag('red')).to include('red', '!')
  end
  it 'whole collection' do
    expect(tag('red')).to contain_exactly('red', '!')
  end
end
`}, map[string]bool{"one needle": true, "many needles": false, "whole collection": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := scanToleranceFixture(t, "", tc.files)
			wantUnsupported := map[string]string{"pest": "php", "rspec": "rb"}[tc.name]
			if rep.Run.Tests != 0 || len(rep.Groups) != 0 {
				t.Fatalf("unsupported framework %s unexpectedly analyzed tests=%d groups=%+v", tc.name, rep.Run.Tests, rep.Groups)
			}
			requireUnsupportedSurfaces(t, rep.Run.Unsupported, wantUnsupported)
		})
	}
}

// A caught failure call rescues a test only when the call does nothing but
// throw. One that marks the test failed first leaves no successful path.
func TestCaughtFailureCallsFollowTheFailureMode(t *testing.T) {
	cs := func(using, attr string) string {
		return "using System;\nusing " + using + ";\npublic class CaughtTests {\n  [" + attr + "] public void Swallowed() {\n    try { Assert.Fail(\"no\"); } catch (Exception) { }\n  }\n}\n"
	}
	cpp := func(include, call string) string {
		return "#include <" + include + ">\nTEST_CASE(\"swallowed\") {\n  try { " + call + "; } catch (...) { }\n}\n"
	}
	jvm := func(imports, decl, catch string) string {
		return imports + "class CaughtTest {\n  @Test " + decl + " swallowed() {\n    try { fail(\"no\"); } catch (" + catch + ") { }\n  }\n}\n"
	}
	const catch2, doctest = "catch2/catch_test_macros.hpp", "doctest/doctest.h"
	for _, c := range []struct {
		name, path, src string
		rescued         bool
	}{
		{"xunit throws", "CaughtTests.cs", cs("Xunit", "Fact"), true},
		{"mstest throws", "CaughtTests.cs", cs("Microsoft.VisualStudio.TestTools.UnitTesting", "TestMethod"), true},
		{"nunit records", "CaughtTests.cs", cs("NUnit.Framework", "Test"), false},
		{"junit5 throws", "CaughtTest.java", jvm("import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\n", "void", "Throwable e"), true},
		{"kotlin throws", "CaughtTest.kt", jvm("import kotlin.test.*\n", "fun", "e: Throwable"), true},
		{"catch2 plain throw", "caught_test.cpp", cpp(catch2, "throw 1"), true},
		{"catch2 FAIL records", "caught_test.cpp", cpp(catch2, `FAIL("no")`), false},
		{"catch2 REQUIRE records", "caught_test.cpp", cpp(catch2, "REQUIRE(false)"), false},
		{"doctest plain throw", "caught_test.cpp", cpp(doctest, "throw 1"), true},
		{"doctest FAIL records", "caught_test.cpp", cpp(doctest, `FAIL("no")`), false},
		{"doctest REQUIRE records", "caught_test.cpp", cpp(doctest, "REQUIRE(false)"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			idx := index.New(map[string]bool{c.path: true}, frameworks.Builtin())
			if err := idx.Add(c.path, []byte(c.src)); err != nil {
				t.Fatalf("Add(%s): %v", c.path, err)
			}
			if got := idx.Open().Tests(c.path); len(got) != 0 {
				t.Fatalf("unsupported surface %s unexpectedly lowered %d tests", c.path, len(got))
			}
		})
	}
}
