package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func scanBundledAdapters(t *testing.T, files map[string]string) engine.Report {
	t.Helper()
	scanRevisions(t, map[string]string{"README": "fixture\n"}, files)
	plan, err := compile("", false)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	rep, err := engine.Scan(plan, engine.Options{
		Severity:    "low",
		Diagnostics: true,
	})
	if err != nil {
		t.Fatalf("engine.Scan failed: %v", err)
	}
	return *rep
}

func hasRuleForTest(rep engine.Report, ruleID, testSubstr string) bool {
	for _, g := range rep.Groups {
		if testSubstr != "" && !strings.Contains(g.Test, testSubstr) {
			continue
		}
		for _, f := range g.Findings {
			if f.Rule.ID == ruleID {
				return true
			}
		}
	}
	return false
}

func scanSnippet(t *testing.T, path, src string) engine.Report {
	t.Helper()
	return scanBundledAdapters(t, map[string]string{path: src})
}

func hasAdapterRule(rep engine.Report, testSubstr, ruleID string) bool {
	return hasRuleForTest(rep, ruleID, testSubstr)
}

func diagForTest(rep engine.Report, testSubstr string) (engine.Diagnostic, bool) {
	for _, d := range rep.Diagnostics {
		if strings.Contains(d.Test, testSubstr) {
			return d, true
		}
	}
	return engine.Diagnostic{}, false
}

func lowerGraphTests(t *testing.T, path, src string) []*graph.Test {
	t.Helper()
	idx := &graph.Index{Frameworks: frameworks.Builtin()}
	if err := idx.Add(path, []byte(src)); err != nil {
		t.Fatalf("idx.Add(%s): %v", path, err)
	}
	return idx.Lowerer(map[string]bool{path: true})(path)
}

func TestJSResourceBounds(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "nested_calls_1000_in_test",
			src:  "test(\"t\", () => { " + strings.Repeat("f(", 1000) + "1" + strings.Repeat(")", 1000) + "; });\n",
		},
		{
			name: "nested_calls_1000_top_level",
			src:  strings.Repeat("f(", 1000) + "1" + strings.Repeat(")", 1000) + ";\n",
		},
		{
			name: "chained_calls_5000_top_level",
			src:  "a()" + strings.Repeat(".b()", 5000) + ";\n",
		},
		{
			name: "chained_calls_5000_in_test",
			src:  "test(\"t\", () => { a()" + strings.Repeat(".b()", 5000) + "; });\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			done := make(chan time.Duration, 1)
			go func() {
				t0 := time.Now()
				_ = lowerGraphTests(t, "bounds.test.js", tc.src)
				done <- time.Since(t0)
			}()
			select {
			case d := <-done:
				if d > 5*time.Second {
					t.Errorf("%s took too long: %v", tc.name, d)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s timed out after 5s", tc.name)
			}
		})
	}

	// Ordinary bindings and shadowing remain accurate after iterative indexing.
	t.Run("ordinary_binding_and_shadowing", func(t *testing.T) {
		src := `test("real_const", () => {
  expect(1).toBe(1);
});
test("shadowed_expect", () => {
  const expect = (v) => ({ toBe: () => {} });
  expect(1).toBe(1);
});
`
		rep := scanBundledAdapters(t, map[string]string{"bind.test.js": src})
		if !hasRuleForTest(rep, "T405", "real_const") {
			t.Errorf("expected T405 on real_const, groups=%+v", rep.Groups)
		}
		if hasRuleForTest(rep, "T405", "shadowed_expect") {
			t.Errorf("shadowed expect must not trigger T405, groups=%+v", rep.Groups)
		}
	})
}

func TestSuiteLevelSkipInheritance(t *testing.T) {
	t.Run("js_describe_skip_xdescribe_and_controls", func(t *testing.T) {
		src := `describe.skip("skipped suite", () => {
  it("in_describe_skip", () => {
    expect(1).toBe(1);
  });
});

xdescribe("xdescribe suite", () => {
  it("in_xdescribe", () => {
    expect(1).toBe(1);
  });
});

describe("outer", () => {
  describe.skip("inner skipped", () => {
    it("nested_skipped", () => {
      expect(1).toBe(1);
    });
  });
  it("active_sibling", () => {
    expect(1).toBe(1);
  });
});

{
  const xdescribe = (name, fn) => fn();
  xdescribe("shadowed", () => {
    it("in_shadowed_xdescribe", () => {
      expect(1).toBe(1);
    });
  });
}
`
		rep := scanBundledAdapters(t, map[string]string{"suite_skip.test.js": src})
		for _, skipped := range []string{"in_describe_skip", "in_xdescribe", "nested_skipped"} {
			if hasRuleForTest(rep, "T405", skipped) {
				t.Errorf("skipped test %s must not trigger T405, groups=%+v", skipped, rep.Groups)
			}
			if _, ok := diagForTest(rep, skipped); !ok {
				t.Errorf("skipped test %s must still be discovered (not unrecognized)", skipped)
			}
		}
		for _, active := range []string{"active_sibling", "in_shadowed_xdescribe"} {
			if !hasRuleForTest(rep, "T405", active) {
				t.Errorf("active test %s must trigger T405, groups=%+v", active, rep.Groups)
			}
		}
	})

	t.Run("python_class_skip_pytestmark_and_conditional_controls", func(t *testing.T) {
		src := `import pytest

@pytest.mark.skip(reason="wip")
class TestSkippedClass:
    def test_in_skipped_class(self):
        assert True

class TestClassMark:
    pytestmark = pytest.mark.skip(reason="class mark")
    def test_in_class_mark(self):
        assert True

@pytest.mark.skipif(True, reason="always")
class TestUnconditionalSkipIf:
    def test_in_skipif_true(self):
        assert True

@pytest.mark.skipif(False, reason="never")
class TestConditionalSkipIfFalse:
    def test_in_skipif_false(self):
        assert True

class TestActiveClass:
    def test_active_sibling(self):
        assert True
`
		rep := scanBundledAdapters(t, map[string]string{"test_suite_skip.py": src})
		for _, skipped := range []string{"test_in_skipped_class", "test_in_class_mark", "test_in_skipif_true"} {
			if hasRuleForTest(rep, "T405", skipped) {
				t.Errorf("skipped test %s must not trigger T405, groups=%+v", skipped, rep.Groups)
			}
		}
		for _, active := range []string{"test_in_skipif_false", "test_active_sibling"} {
			if !hasRuleForTest(rep, "T405", active) {
				t.Errorf("active test %s must trigger T405, groups=%+v", active, rep.Groups)
			}
		}
	})

	t.Run("python_module_pytestmark", func(t *testing.T) {
		src := `import pytest

pytestmark = [pytest.mark.skip(reason="whole module")]

def test_module_skipped():
    assert True
`
		rep := scanBundledAdapters(t, map[string]string{"test_mod_skip.py": src})
		if hasRuleForTest(rep, "T405", "test_module_skipped") {
			t.Errorf("module pytestmark skip must suppress T405, groups=%+v", rep.Groups)
		}
	})

	t.Run("kotest_bang_prefix_and_active_sibling", func(t *testing.T) {
		src := `import io.kotest.core.spec.style.FunSpec
import io.kotest.matchers.shouldBe

class BangSpec : FunSpec({
    context("!disabled suite") {
        test("child_in_bang_suite") {
            1 shouldBe 1
        }
    }
    test("!disabled_direct") {
        1 shouldBe 1
    }
    test("active_sibling") {
        1 shouldBe 1
    }
})
`
		rep := scanBundledAdapters(t, map[string]string{"BangSpec.kt": src})
		for _, skipped := range []string{"child_in_bang_suite", "!disabled_direct"} {
			if hasRuleForTest(rep, "T405", skipped) {
				t.Errorf("Kotest !-prefixed test %s must not trigger T405, groups=%+v", skipped, rep.Groups)
			}
		}
		if !hasRuleForTest(rep, "T405", "active_sibling") {
			t.Errorf("Kotest active_sibling must trigger T405, groups=%+v", rep.Groups)
		}
	})
}

func TestFluentChainSingleSubject(t *testing.T) {
	t.Run("assertj_fluent_chain_defeats_T310_and_T670", func(t *testing.T) {
		files := map[string]string{
			"src/main/java/Formatter.java": `public class Formatter {
  public static String format(String s) { return s + "!"; }
}
`,
			"src/test/java/FormatterTest.java": `import org.junit.jupiter.api.Test;
import static org.assertj.core.api.Assertions.assertThat;

class FormatterTest {
  @Test
  void chainedClears() {
    assertThat(Formatter.format("red")).contains("red").isEqualTo("red!");
  }

  @Test
  void echoOnlyMatchesT310() {
    assertThat(Formatter.format("red")).contains("red");
  }
}
`,
		}
		rep := scanBundledAdapters(t, files)
		if hasRuleForTest(rep, "T310", "chainedClears") || hasRuleForTest(rep, "T670", "chainedClears") {
			t.Errorf("AssertJ fluent chain with .isEqualTo must clear T310 and T670, groups=%+v", rep.Groups)
		}
		if !hasRuleForTest(rep, "T310", "echoOnlyMatchesT310") {
			t.Errorf("AssertJ .contains alone must still trigger T310, groups=%+v", rep.Groups)
		}
	})

	t.Run("fluentassertions_chain_defeats_T310_and_T670", func(t *testing.T) {
		files := map[string]string{
			"Formatter.cs": `public static class Formatter {
  public static string Format(string s) => s + "!";
}
`,
			"FormatterTests.cs": `using FluentAssertions;
using Xunit;

public class FormatterTests {
  [Fact]
  public void ChainedClears() {
    Formatter.Format("red").Should().Contain("red").And.Be("red!");
  }

  [Fact]
  public void EchoOnlyMatchesT310() {
    Formatter.Format("red").Should().Contain("red");
  }
}
`,
		}
		rep := scanBundledAdapters(t, files)
		if hasRuleForTest(rep, "T310", "ChainedClears") || hasRuleForTest(rep, "T670", "ChainedClears") {
			t.Errorf("FluentAssertions chain with .And.Be must clear T310 and T670, groups=%+v", rep.Groups)
		}
		if !hasRuleForTest(rep, "T310", "EchoOnlyMatchesT310") {
			t.Errorf("FluentAssertions .Contain alone must still trigger T310, groups=%+v", rep.Groups)
		}
	})

	t.Run("pest_fluent_chain_defeats_T310_and_T670", func(t *testing.T) {
		files := map[string]string{
			"src/Formatter.php": `<?php
function format_tag(string $s): string { return $s . '!'; }
`,
			"tests/FormatterTest.php": `<?php
test('chained_clears', function () {
    expect(format_tag('red'))->toContain('red')->toBe('red!');
});

test('echo_only_matches', function () {
    expect(format_tag('red'))->toContain('red');
});
`,
		}
		rep := scanBundledAdapters(t, files)
		if hasRuleForTest(rep, "T310", "chained_clears") || hasRuleForTest(rep, "T670", "chained_clears") {
			t.Errorf("Pest fluent chain with ->toBe must clear T310 and T670, groups=%+v", rep.Groups)
		}
		if !hasRuleForTest(rep, "T310", "echo_only_matches") {
			t.Errorf("Pest ->toContain alone must still trigger T310, groups=%+v", rep.Groups)
		}
	})

	t.Run("rspec_and_chain_defeats_T310_and_T670", func(t *testing.T) {
		files := map[string]string{
			"lib/formatter.rb": `def format_tag(s)
  s + "!"
end
`,
			"spec/formatter_spec.rb": `require_relative '../lib/formatter'

RSpec.describe 'formatter' do
  it 'chained_clears' do
    expect(format_tag('red')).to include('red').and eq('red!')
  end

  it 'echo_only_matches' do
    expect(format_tag('red')).to include('red')
  end
end
`,
		}
		rep := scanBundledAdapters(t, files)
		if hasRuleForTest(rep, "T310", "chained_clears") || hasRuleForTest(rep, "T670", "chained_clears") {
			t.Errorf("RSpec .and eq(...) must clear T310 and T670, groups=%+v", rep.Groups)
		}
		if !hasRuleForTest(rep, "T310", "echo_only_matches") {
			t.Errorf("RSpec include alone must still trigger T310, groups=%+v", rep.Groups)
		}
	})
}

func TestVariadicAndMatcherArguments(t *testing.T) {
	t.Run("assertj_variadic_containsExactly_not_truncated", func(t *testing.T) {
		src := `import org.junit.jupiter.api.Test;
import static org.assertj.core.api.Assertions.assertThat;

class VarTest {
  @Test
  void variadic() {
    assertThat(items()).containsExactly("a", "b");
  }
}
`
		tests := lowerGraphTests(t, "src/test/java/VarTest.java", src)
		if len(tests) != 1 || len(tests[0].Checks) != 1 {
			t.Fatalf("expected 1 test with 1 check, got tests=%d", len(tests))
		}
		c := tests[0].Checks[0]
		if c.Kind == "equal" {
			t.Errorf("variadic containsExactly(\"a\", \"b\") must not be truncated to exact equal(items, \"a\")")
		}
		if len(c.Operands) < 3 {
			t.Errorf("variadic containsExactly(\"a\", \"b\") must carry all operands, got %d", len(c.Operands))
		}
	})

	t.Run("rspec_be_within_of_uses_expected_and_tolerance", func(t *testing.T) {
		src := `RSpec.describe 'math' do
  it 'within_delta' do
    expect(compute()).to be_within(0.1).of(3.0)
  end
end
`
		tests := lowerGraphTests(t, "spec/math_spec.rb", src)
		if len(tests) != 1 || len(tests[0].Checks) != 1 {
			t.Fatalf("expected 1 test with 1 check, got tests=%d", len(tests))
		}
		c := tests[0].Checks[0]
		if c.Kind != "allclose" {
			t.Fatalf("be_within(0.1).of(3.0): got kind %q, want allclose", c.Kind)
		}
		if len(c.Operands) != 3 || c.Operands[1].Raw != "3.0" || c.Operands[2].Raw != "0.1" {
			t.Errorf("be_within(0.1).of(3.0): expected operands [actual, 3.0, 0.1], got %+v", c.Operands)
		}
	})

	t.Run("minitest_assert_in_delta_is_allclose", func(t *testing.T) {
		src := `require 'minitest/autorun'
class DeltaTest < Minitest::Test
  def test_delta
    assert_in_delta 3.0, compute(), 0.1
  end
end
`
		tests := lowerGraphTests(t, "test/delta_test.rb", src)
		if len(tests) != 1 || len(tests[0].Checks) != 1 {
			t.Fatalf("expected 1 test with 1 check, got tests=%d", len(tests))
		}
		if tests[0].Checks[0].Kind != "allclose" {
			t.Errorf("assert_in_delta must lower to allclose, got %q", tests[0].Checks[0].Kind)
		}
	})

	t.Run("nunit_has_none_not_inverted", func(t *testing.T) {
		src := `using NUnit.Framework;
public class NoneTests {
  [Test]
  public void HasNoneChecks() {
    Assert.That(items(), Has.None.EqualTo("bad"));
    Assert.That(items(), Has.None.Null);
  }
}
`
		tests := lowerGraphTests(t, "NoneTests.cs", src)
		if len(tests) != 1 || len(tests[0].Checks) != 2 {
			t.Fatalf("expected 1 test with 2 checks, got tests=%d", len(tests))
		}
		for i, c := range tests[0].Checks {
			if c.Kind != "excludes" {
				t.Errorf("Has.None check %d: got kind %q, want excludes (not inverted equal)", i, c.Kind)
			}
		}
	})

	t.Run("junit4_message_first_delta_and_ambiguous_overload", func(t *testing.T) {
		src := `import org.junit.Test;
import static org.junit.Assert.assertTrue;
import static org.junit.Assert.assertEquals;

public class J4Test {
  @Test
  public void nonLiteralMsgAssertTrue() {
    String msg = "boom";
    assertTrue(msg, true);
  }

  @Test
  public void concatMsgAssertEquals() {
    assertEquals("case " + 1, 1, 1);
  }

  @Test
  public void deltaOverload() {
    assertEquals(1.0, compute(), 0.01);
  }

  @Test
  public void ambiguousThreeArg() {
    assertEquals(msgVar, expectedVal, actualVal);
  }
}
`
		rep := scanBundledAdapters(t, map[string]string{"src/test/java/J4Test.java": src})
		if !hasRuleForTest(rep, "T405", "nonLiteralMsgAssertTrue") {
			t.Errorf("JUnit4 assertTrue(msg, true) with variable message must trigger T405, groups=%+v", rep.Groups)
		}
		if !hasRuleForTest(rep, "T405", "concatMsgAssertEquals") {
			t.Errorf("JUnit4 assertEquals(\"case \" + 1, 1, 1) must trigger T405, groups=%+v", rep.Groups)
		}
		if d, ok := diagForTest(rep, "ambiguousThreeArg"); !ok || !d.Unresolved || !slices.ContainsFunc(d.Causes, func(c engine.Cause) bool { return c.Reason == "ambiguous overload" }) {
			t.Errorf("JUnit4 ambiguous 3-arg assertEquals must record ambiguous overload unknown, got ok=%v diag=%+v", ok, d)
		}
		tests := lowerGraphTests(t, "src/test/java/J4Test.java", src)
		for _, gt := range tests {
			if strings.Contains(gt.Name, "deltaOverload") {
				if len(gt.Checks) != 1 || gt.Checks[0].Kind != "allclose" {
					t.Errorf("JUnit4 assertEquals(1.0, compute(), 0.01) must lower to allclose, got %+v", gt.Checks)
				}
			}
		}
	})
}

func TestIdentityBySpelling(t *testing.T) {
	t.Run("rust_module_local_macro_rules_assert_eq_shadows_std", func(t *testing.T) {
		src := `mod tests {
    macro_rules! assert_eq {
        ($a:expr, $b:expr) => { custom_check($a, $b) };
    }

    #[test]
    fn shadowed_local_macro() {
        assert_eq!(1, 1);
    }
}

mod real_tests {
    #[test]
    fn real_std_macro() {
        assert_eq!(1, 1);
    }
}
`
		rep := scanBundledAdapters(t, map[string]string{"src/lib.rs": src})
		if hasRuleForTest(rep, "T405", "shadowed_local_macro") {
			t.Errorf("module-local macro_rules! assert_eq must not trigger T405, groups=%+v", rep.Groups)
		}
		if !hasRuleForTest(rep, "T405", "real_std_macro") {
			t.Errorf("real std assert_eq!(1, 1) must trigger T405, groups=%+v", rep.Groups)
		}
	})

	t.Run("python_nontest_class_and_local_assertEqual", func(t *testing.T) {
		src := `import unittest

class Helper:
    def assertEqual(self, a, b):
        return a == b
    def test_not_collected(self):
        self.assertEqual(1, 1)

class TestCustom:
    def assertEqual(self, a, b):
        return a == b
    def test_shadowed_assert_equal(self):
        self.assertEqual(1, 1)

class RealTests(unittest.TestCase):
    def test_real_unittest_const(self):
        self.assertEqual(1, 1)
`
		rep := scanBundledAdapters(t, map[string]string{"test_spelling.py": src})
		if hasRuleForTest(rep, "T405", "test_not_collected") {
			t.Errorf("non-test class Helper.test_not_collected must not trigger T405, groups=%+v", rep.Groups)
		}
		if hasRuleForTest(rep, "T405", "test_shadowed_assert_equal") {
			t.Errorf("TestCustom with its own assertEqual must not trigger T405, groups=%+v", rep.Groups)
		}
		if !hasRuleForTest(rep, "T405", "test_real_unittest_const") {
			t.Errorf("RealTests(unittest.TestCase) self.assertEqual(1, 1) must trigger T405, groups=%+v", rep.Groups)
		}
	})
}

func TestParsedInterpolationAndAmbientTotality(t *testing.T) {
	t.Run("js_plain_escaped_vs_actual_interpolation", func(t *testing.T) {
		src := "test('plain_marker', () => { expect('${x}').toBe('${x}'); });\n" +
			"test('escaped_interp', () => { expect(`\\${x}`).toBe(`\\${x}`); });\n" +
			"test('actual_interp', () => { const x = compute(); expect(`${x}`).toBe('ok'); });\n"
		tests := lowerGraphTests(t, "interp.test.js", src)
		byName := map[string]*graph.Test{}
		for _, gt := range tests {
			byName[gt.Name] = gt
		}
		for _, litName := range []string{"plain_marker", "escaped_interp"} {
			gt := byName[litName]
			if gt == nil || len(gt.Checks) != 1 || gt.Checks[0].Operands[0].Kind != "text" {
				t.Errorf("%s: plain/escaped literal must remain Kind=text, got %+v", litName, gt)
			}
		}
		if gt := byName["actual_interp"]; gt == nil || len(gt.Checks) != 1 || gt.Checks[0].Operands[0].Kind != "expression" || gt.Checks[0].Operands[0].Name != "interpolate" {
			t.Errorf("actual_interp operand must be expression(interpolate) with dependencies, got %+v", gt)
		}
	})

	t.Run("python_plain_escaped_vs_actual_fstring", func(t *testing.T) {
		src := `def test_plain_braces():
    assert "{x}" == "{x}"

def test_escaped_fstring():
    assert f"{{x}}" == "{{x}}"

def test_actual_fstring():
    x = compute()
    assert f"{x}" == "ok"
`
		tests := lowerGraphTests(t, "test_fstring.py", src)
		byName := map[string]*graph.Test{}
		for _, gt := range tests {
			byName[gt.Name] = gt
		}
		for _, litName := range []string{"test_plain_braces", "test_escaped_fstring"} {
			gt := byName[litName]
			if gt == nil || len(gt.Checks) != 1 || gt.Checks[0].Operands[0].Kind != "text" {
				t.Errorf("%s: plain/escaped literal must remain Kind=text, got %+v", litName, gt)
			}
		}
		if gt := byName["test_actual_fstring"]; gt == nil || len(gt.Checks) != 1 || gt.Checks[0].Operands[0].Kind != "expression" || gt.Checks[0].Operands[0].Name != "interpolate" {
			t.Errorf("test_actual_fstring operand must be expression(interpolate), got %+v", gt)
		}
	})

	t.Run("ruby_env_fetch_throwing_vs_nonthrowing_ambient", func(t *testing.T) {
		src := `RSpec.describe 'env' do
  it 'env_index_nonthrowing' do
    v = ENV['APP_MODE']
    expect(v).to eq('prod')
  end

  it 'env_fetch_default_nonthrowing' do
    v = ENV.fetch('APP_MODE', 'dev')
    expect(v).to eq('prod')
  end

  it 'env_fetch_block_may_raise' do
    v = ENV.fetch('APP_MODE') { raise 'missing' }
    expect(v).to eq('prod')
  end

  it 'env_fetch_one_arg_throwing' do
    v = ENV.fetch('APP_MODE')
    expect(v).to eq('prod')
  end

  it 'shadowed_env_not_ambient' do
    ENV = custom_map()
    v = ENV.fetch('APP_MODE', 'dev')
    expect(v).to eq('prod')
  end
end
`
		tests := lowerGraphTests(t, "spec/env_spec.rb", src)
		byName := map[string]*graph.Test{}
		for _, gt := range tests {
			byName[gt.Name] = gt
		}
		checkOp := func(name string, wantAmbient, wantPure, wantTotal bool) {
			gt := byName[name]
			if gt == nil {
				t.Fatalf("missing test %s", name)
			}
			var found *graph.Operation
			for _, op := range gt.Operations {
				if op.Name == "ENV.fetch" {
					found = op
					break
				}
			}
			if found == nil {
				t.Fatalf("%s: missing ENV.fetch operation in %+v", name, gt.Operations)
			}
			gotAmbient := strings.HasPrefix(found.Target, "ambient:")
			if gotAmbient != wantAmbient || found.Pure != wantPure || found.Total != wantTotal {
				t.Errorf("%s: got ambient=%v pure=%v total=%v target=%q, want ambient=%v pure=%v total=%v",
					name, gotAmbient, found.Pure, found.Total, found.Target, wantAmbient, wantPure, wantTotal)
			}
		}
		checkOp("env_fetch_default_nonthrowing", true, true, true)
		checkOp("env_fetch_block_may_raise", true, false, false)
		checkOp("env_fetch_one_arg_throwing", true, true, false)
		checkOp("shadowed_env_not_ambient", false, false, false)

		if gt := byName["env_index_nonthrowing"]; gt == nil || len(gt.Checks) != 1 || !gt.Checks[0].Operands[0].Ambient {
			t.Errorf("env_index_nonthrowing: expected Ambient=true on ENV['APP_MODE']")
		}
	})

	t.Run("python_shadowed_os_missing_import_and_unresolved_key", func(t *testing.T) {
		src := `import os

def test_real_os_getenv():
    v = os.getenv("APP_MODE")
    assert v == "prod"

def test_unresolved_key_not_total():
    k = get_key()
    v = os.environ.get(k)
    assert v == "prod"

def test_shadowed_os():
    os = make_os()
    v = os.getenv("APP_MODE")
    assert v == "prod"

def test_similar_spelling():
    v = my_os.getenv("APP_MODE")
    assert v == "prod"
`
		tests := lowerGraphTests(t, "test_ambient.py", src)
		byName := map[string]*graph.Test{}
		for _, gt := range tests {
			byName[gt.Name] = gt
		}
		findOp := func(name, suffix string) *graph.Operation {
			gt := byName[name]
			if gt == nil {
				t.Fatalf("missing test %s", name)
			}
			for _, op := range gt.Operations {
				if strings.HasSuffix(op.Name, suffix) {
					return op
				}
			}
			t.Fatalf("%s: missing %s op in %+v", name, suffix, gt.Operations)
			return nil
		}
		realOp := findOp("test_real_os_getenv", ".getenv")
		if !strings.HasPrefix(realOp.Target, "ambient:") || !realOp.Total || !realOp.Pure {
			t.Errorf("real os.getenv with literal key must be ambient+pure+total, got %+v", realOp)
		}
		unresOp := findOp("test_unresolved_key_not_total", ".get")
		if !strings.HasPrefix(unresOp.Target, "ambient:") || !unresOp.Pure || unresOp.Total {
			t.Errorf("os.environ.get(unresolved_key) must be ambient+pure but NOT total, got %+v", unresOp)
		}
		for _, nonAmbient := range []string{"test_shadowed_os", "test_similar_spelling"} {
			op := findOp(nonAmbient, ".getenv")
			if strings.HasPrefix(op.Target, "ambient:") || op.Total {
				t.Errorf("%s must NOT be classified as ambient, got %+v", nonAmbient, op)
			}
		}

		// Missing import must NOT default to ambient.
		noImportSrc := `def test_missing_import():
    v = os.getenv("APP_MODE")
    assert v == "prod"
`
		noImpTests := lowerGraphTests(t, "test_no_import.py", noImportSrc)
		if len(noImpTests) != 1 {
			t.Fatalf("expected 1 test, got %d", len(noImpTests))
		}
		for _, op := range noImpTests[0].Operations {
			if strings.HasPrefix(op.Target, "ambient:") {
				t.Errorf("missing import os must NOT default to ambient: %+v", op)
			}
		}
	})

	t.Run("js_process_env_direct_vs_deep_and_effectful_index", func(t *testing.T) {
		src := `test("direct_prop", () => {
  const v = process.env.APP_MODE;
  expect(v).toBe("prod");
});
test("deep_prop_can_throw", () => {
  const v = process.env.APP_MODE.deep;
  expect(v).toBe("prod");
});
test("effectful_index", () => {
  const v = process.env[computeKey()];
  expect(v).toBe("prod");
});
`
		tests := lowerGraphTests(t, "env.test.js", src)
		byName := map[string]*graph.Test{}
		for _, gt := range tests {
			byName[gt.Name] = gt
		}
		if gt := byName["direct_prop"]; gt == nil || len(gt.Checks) != 1 || !gt.Checks[0].Operands[0].Ambient {
			t.Errorf("direct_prop: expected Ambient=true on process.env.APP_MODE")
		}
		if gt := byName["deep_prop_can_throw"]; gt == nil || len(gt.Checks) != 1 {
			t.Fatalf("deep_prop_can_throw: missing test/check")
		} else {
			v := gt.Checks[0].Operands[0]
			if !v.Ambient {
				t.Errorf("deep_prop_can_throw: expected Ambient=true on process.env.APP_MODE.deep")
			}
		}
		if gt := byName["effectful_index"]; gt == nil || len(gt.Checks) != 1 {
			t.Fatalf("effectful_index: missing test/check")
		} else {
			var sawCompute bool
			for _, op := range gt.Operations {
				if op.Name == "computeKey" {
					sawCompute = true
					if op.Pure || op.Total {
						t.Errorf("effectful_index: computeKey() must remain non-pure/non-total, got %+v", op)
					}
				}
			}
			if !sawCompute {
				t.Errorf("effectful_index: expected computeKey operation in %+v", gt.Operations)
			}
		}
	})

	t.Run("handler_sensitive_ambient_member_and_index", func(t *testing.T) {
		jsSrc := `test("direct_prop_not_competing", () => {
  expect(() => {
    const k = process.env.KEY;
    work(k);
  }).toThrow();
});
test("deep_prop_competing", () => {
  expect(() => {
    const k = process.env.KEY.deep;
    work(k);
  }).toThrow();
});
`
		jsFindings := scanSnippet(t, "handler_env.test.js", jsSrc)
		if hasAdapterRule(jsFindings, "direct_prop_not_competing", "T626") {
			t.Errorf("direct process.env.KEY must not create a competing fallible op: %+v", jsFindings)
		}
		if !hasAdapterRule(jsFindings, "deep_prop_competing", "T626") {
			t.Errorf("process.env.KEY.deep must create a competing fallible op (T626): %+v", jsFindings)
		}

		pySrc := `import os
import pytest

def test_environ_get_not_competing():
    with pytest.raises(Exception):
        val = os.environ.get("KEY")
        work(val)

def test_environ_index_competing():
    with pytest.raises(Exception):
        val = os.environ["KEY"]
        work(val)
`
		pyFindings := scanSnippet(t, "test_handler_env.py", pySrc)
		if hasAdapterRule(pyFindings, "test_environ_get_not_competing", "T626") {
			t.Errorf("os.environ.get with literal key must not create a competing fallible op: %+v", pyFindings)
		}
		if !hasAdapterRule(pyFindings, "test_environ_index_competing", "T626") {
			t.Errorf("os.environ[\"KEY\"] must create a competing fallible op (T626): %+v", pyFindings)
		}
	})

	t.Run("cpp_php_getenv_and_js_module_process_shadowing", func(t *testing.T) {
		// C++ local getenv function must NOT be hijacked as stdlib ambient.
		cppLocal := `#include <gtest/gtest.h>
const char* getenv(const char* k) { return k; }
TEST(EnvSuite, LocalGetenv) {
  if (!getenv("CI")) { return; }
  EXPECT_EQ(work(1), 2);
}
`
		if f := scanSnippet(t, "local_env_test.cc", cppLocal); hasAdapterRule(f, "EnvSuite.LocalGetenv", "T636") {
			t.Errorf("C++ local getenv def must not fire T636: %+v", f)
		}

		// C++ namespaced bare getenv must NOT guess stdlib, while std::getenv resolves.
		cppNs := `#include <gtest/gtest.h>
namespace Demo {
void helper_ns() {
  if (!getenv("CI")) { return; }
  EXPECT_EQ(work(1), 2);
}
}
TEST(EnvSuite, StdGetenv) {
  if (!std::getenv("CI")) { return; }
  EXPECT_EQ(work(1), 2);
}
`
		if f := scanSnippet(t, "ns_env_test.cc", cppNs); !hasAdapterRule(f, "EnvSuite.StdGetenv", "T636") {
			t.Errorf("C++ std::getenv must fire T636: %+v", f)
		}

		// PHP local getenv def, namespaced bare getenv vs \getenv, and array argument non-totality.
		phpLocal := `<?php
use PHPUnit\Framework\TestCase;
function getenv($k) { return $k; }
class LocalEnvTest extends TestCase {
  public function testLocal(): void {
    if (!getenv('CI')) { return; }
    $this->assertEquals(2, work(1));
  }
}
`
		if f := scanSnippet(t, "LocalEnvTest.php", phpLocal); hasAdapterRule(f, "LocalEnvTest::testLocal", "T636") {
			t.Errorf("PHP local getenv def must not fire T636: %+v", f)
		}

		phpNs := `<?php
namespace Demo;
use PHPUnit\Framework\TestCase;
class NsEnvTest extends TestCase {
  public function testBareInNamespace(): void {
    if (!getenv('CI')) { return; }
    $this->assertEquals(2, work(1));
  }
  public function testRootQualifiedInNamespace(): void {
    if (!\getenv('CI')) { return; }
    $this->assertEquals(2, work(1));
  }
  public function testArrayArgNotTotal(): void {
    $v = \getenv(['CI']);
    $this->assertEquals('1', $v);
  }
}
`
		phpNsFindings := scanSnippet(t, "NsEnvTest.php", phpNs)
		if hasAdapterRule(phpNsFindings, "NsEnvTest::testBareInNamespace", "T636") {
			t.Errorf("PHP bare getenv inside namespace must not fire T636: %+v", phpNsFindings)
		}
		if !hasAdapterRule(phpNsFindings, "NsEnvTest::testRootQualifiedInNamespace", "T636") {
			t.Errorf("PHP \\getenv inside namespace must fire T636: %+v", phpNsFindings)
		}
		phpTests := lowerGraphTests(t, "NsEnvTest.php", phpNs)
		for _, gt := range phpTests {
			if gt.Name == "NsEnvTest::testArrayArgNotTotal" {
				for _, op := range gt.Operations {
					if strings.HasPrefix(op.Target, "ambient:") && op.Total {
						t.Errorf("PHP \\getenv(['CI']) with array arg must NOT be total: %+v", op)
					}
				}
			}
		}

		// JS module-level and enclosing-suite process shadowing vs unshadowed and node:process.
		jsModShadow := `const process = { env: { CI: "1" } };
test("module_shadowed_process", () => {
  if (!process.env.CI) { return; }
  expect(work(1)).toBe(2);
});
`
		if f := scanSnippet(t, "mod_shadow.test.js", jsModShadow); hasAdapterRule(f, "module_shadowed_process", "T636") {
			t.Errorf("module-level shadowed process must not fire T636: %+v", f)
		}

		jsSuiteShadow := `describe("s", () => {
  const process = { env: { CI: "1" } };
  test("suite_shadowed_process", () => {
    if (!process.env.CI) { return; }
    expect(work(1)).toBe(2);
  });
});
`
		if f := scanSnippet(t, "suite_shadow.test.js", jsSuiteShadow); hasAdapterRule(f, "suite_shadowed_process", "T636") {
			t.Errorf("enclosing-suite shadowed process must not fire T636: %+v", f)
		}

		jsNodeImport := `import process from "node:process";
test("node_process_import", () => {
  if (!process.env.CI) { return; }
  expect(work(1)).toBe(2);
});
`
		if f := scanSnippet(t, "node_import.test.js", jsNodeImport); !hasAdapterRule(f, "node_process_import", "T636") {
			t.Errorf("import process from node:process must fire T636: %+v", f)
		}
	})

	t.Run("js_parsed_suite_resolution_and_modifiers", func(t *testing.T) {
		aliased := `import { describe as group, it, expect } from "vitest";
group.skip("aliased", () => {
  it("skipped_via_alias", () => {
    expect(1).toBe(1);
  });
});
`
		if f := scanSnippet(t, "alias_suite.test.js", aliased); hasAdapterRule(f, "skipped_via_alias", "T405") {
			t.Errorf("aliased describe as group with group.skip must inherit skip: %+v", f)
		}

		commented := `describe /* comment */ . skip("commented", () => {
  it("skipped_with_comment", () => {
    expect(1).toBe(1);
  });
});
`
		if f := scanSnippet(t, "comment_suite.test.js", commented); hasAdapterRule(f, "skipped_with_comment", "T405") {
			t.Errorf("describe /* comment */ . skip must inherit skip: %+v", f)
		}

		wrongRole := `import { expect as describe } from "vitest";
describe.skip("not_a_suite", () => {
  it("active_under_non_suite_role", () => {
    expect(1).toBe(1);
  });
});
`
		if f := scanSnippet(t, "wrong_role.test.js", wrongRole); !hasAdapterRule(f, "active_under_non_suite_role", "T405") {
			t.Errorf("non-suite binding (expect as describe) must NOT inherit suite skip: %+v", f)
		}

		// Labeled non-runner module (chai) has no suite export, so importing describe from it must NOT inherit suite skip.
		nonRunner := `import { describe as group } from "chai";
group.skip("chai_has_no_suite_export", () => {
  it("active_under_non_runner_module", () => {
    expect(1).toBe(1);
  });
});
`
		if f := scanSnippet(t, "non_runner.test.js", nonRunner); !hasAdapterRule(f, "active_under_non_runner_module", "T405") {
			t.Errorf("labeled non-runner module without suite export must NOT inherit suite skip: %+v", f)
		}

		aliasedSkip := `import { xdescribe as skippedGroup, it, expect } from "@jest/globals";
skippedGroup("aliased_xdescribe", () => {
  it("skipped_via_xdescribe_alias", () => {
    expect(1).toBe(1);
  });
});
`
		if f := scanSnippet(t, "alias_xdescribe.test.js", aliasedSkip); hasAdapterRule(f, "skipped_via_xdescribe_alias", "T405") {
			t.Errorf("aliased xdescribe from @jest/globals must inherit suite_skip role: %+v", f)
		}

		// Unmodeled modifier chain (describe.unmodeled.skip) and arbitrary curried call must NOT be recognized as skipped suites.
		unmodeled := `describe.unmodeled.skip("unknown_mod", () => {
  it("active_under_unmodeled_mod", () => {
    expect(1).toBe(1);
  });
});
describe.custom()("arbitrary_curry", () => {
  it("active_under_arbitrary_curry", () => {
    expect(1).toBe(1);
  });
});
`
		unmodeledF := scanSnippet(t, "unmodeled_suite.test.js", unmodeled)
		if !hasAdapterRule(unmodeledF, "active_under_unmodeled_mod", "T405") {
			t.Errorf("describe.unmodeled.skip must NOT be treated as a known skipped suite: %+v", unmodeledF)
		}
		if !hasAdapterRule(unmodeledF, "active_under_arbitrary_curry", "T405") {
			t.Errorf("describe.custom()() must NOT be treated as a known suite: %+v", unmodeledF)
		}

		// Modeled curried describe.skip.each and dynamic/interpolated label still inherit Skipped=true.
		curriedAndDynamic := "describe.skip.each([1, 2])(`dynamic ${name}`, () => {\n  it(\"skipped_with_dynamic_label\", () => {\n    expect(1).toBe(1);\n  });\n});\n"
		if f := scanSnippet(t, "dynamic_label.test.js", curriedAndDynamic); hasAdapterRule(f, "skipped_with_dynamic_label", "T405") {
			t.Errorf("describe.skip.each with dynamic template label must still inherit skip: %+v", f)
		}
	})

	t.Run("python_unconditional_lenient_mark_controls", func(t *testing.T) {
		src := `import sys
import sysconfig
import pytest

@pytest.mark.xfail
def test_unconditional_xfail():
    assert work(1) == 2

@pytest.mark.xfail(condition=sysconfig.get_config_var("Py_DEBUG") not in (None, 0, "0"), reason="debug")
def test_conditional_kw_xfail():
    assert work(1) == 2

@pytest.mark.xfail(sys.platform == "win32", reason="win")
def test_conditional_pos_xfail():
    assert work(1) == 2

@pytest.mark.xfail(False, reason="off")
def test_explicit_false_xfail():
    assert work(1) == 2

@pytest.mark.xfail(strict=flag)
def test_dynamic_strict_xfail():
    assert work(1) == 2

@pytest.mark.xfail(raises=ValueError)
def test_raises_restricted_xfail():
    assert work(1) == 2

@pytest.mark.xfail(run=False, reason="no run")
def test_run_false_xfail():
    assert work(1) == 2
`
		findings := scanSnippet(t, "test_lenient_controls.py", src)
		if !hasAdapterRule(findings, "test_unconditional_xfail", "T637") {
			t.Errorf("plain @pytest.mark.xfail must fire T637: %+v", findings)
		}
		for _, control := range []string{
			"test_conditional_kw_xfail",
			"test_conditional_pos_xfail",
			"test_explicit_false_xfail",
			"test_dynamic_strict_xfail",
			"test_raises_restricted_xfail",
			"test_run_false_xfail",
		} {
			if hasAdapterRule(findings, control, "T637") {
				t.Errorf("%s must NOT fire unconditional T637: %+v", control, findings)
			}
		}
	})

	t.Run("transitive_local_uses_and_unused_controls", func(t *testing.T) {
		src := `def test_unused_sibling():
    def dead():
        assert work(1) == 2
    def live():
        assert work(2) == 3
    live()

def test_self_recursive_unused():
    def self_rec(n):
        if n > 0:
            self_rec(n - 1)
        assert work(n) == 2

def test_indirect_use_through_runner():
    def inner():
        assert work(1) == 2
    def runner():
        inner()
    runner()

def test_eager_default_param_calls_local():
    def verify():
        assert work(1) == 2
    def wrapper(x=verify()):
        return x

def test_blank_discard_call_vs_bare_ref():
    def called():
        assert work(1) == 2
    _ = called()

def test_blank_discard_bare_ref_still_unused():
    def uncalled():
        assert work(1) == 2
    _ = uncalled
`
		findings := scanSnippet(t, "test_local_uses.py", src)
		if !hasAdapterRule(findings, "test_unused_sibling", "T409") {
			t.Errorf("true unused sibling must still fire T409: %+v", findings)
		}
		if !hasAdapterRule(findings, "test_self_recursive_unused", "T409") {
			t.Errorf("self-recursive unused local function must still fire T409: %+v", findings)
		}
		if hasAdapterRule(findings, "test_indirect_use_through_runner", "T409") {
			t.Errorf("indirectly invoked local function must NOT fire T409: %+v", findings)
		}
		if hasAdapterRule(findings, "test_eager_default_param_calls_local", "T409") {
			t.Errorf("eager Python default param calling local verify() must NOT fire T409: %+v", findings)
		}
		if hasAdapterRule(findings, "test_blank_discard_call_vs_bare_ref", "T409") {
			t.Errorf("Python _ = called() actually invokes called() and must NOT fire T409: %+v", findings)
		}
		if !hasAdapterRule(findings, "test_blank_discard_bare_ref_still_unused", "T409") {
			t.Errorf("bare _ = uncalled does not invoke uncalled and must still fire T409: %+v", findings)
		}
	})

	t.Run("python_nonempty_repeat_and_opaque_range_controls", func(t *testing.T) {
		prod := `def get_items():
    return []
`
		testSrc := `from prod import get_items

def test_repeat_nonempty_range_len():
    chunk = 1
    tgt = [chunk] * 4
    for i in range(len(tgt)):
        assert tgt[i] == 1

def test_opaque_range_bound_withheld():
    for proto in range(cfg.HIGHEST + 1):
        assert proto >= 0

def test_prod_range_len_still_vacuous():
    xs = get_items()
    for i in range(len(xs)):
        assert xs[i] == 1

def test_range_len_plus_one_not_vacuous():
    xs = get_items()
    for i in range(len(xs) + 1):
        assert i >= 0
`
		shadowLenProd := `def len(xs):
    return 0
`
		shadowLenTest := `from shadow_len import len

def test_shadowed_len_not_proven_nonempty():
    tgt = [1] * 4
    for i in range(len(tgt)):
        assert tgt[i] == 1
`
		findings := scanBundledAdapters(t, map[string]string{
			"prod.py":              prod,
			"test_range_bounds.py": testSrc,
			"shadow_len.py":        shadowLenProd,
			"test_shadow_len.py":   shadowLenTest,
		})
		if hasAdapterRule(findings, "test_repeat_nonempty_range_len", "T621") {
			t.Errorf("[chunk] * 4 through range(len(...)) must NOT fire T621: %+v", findings)
		}
		if hasAdapterRule(findings, "test_opaque_range_bound_withheld", "T621") {
			t.Errorf("opaque range(cfg.HIGHEST + 1) must withhold instead of firing T621: %+v", findings)
		}
		if !hasAdapterRule(findings, "test_prod_range_len_still_vacuous", "T621") {
			t.Errorf("production range(len(get_items())) must still fire T621: %+v", findings)
		}
		if hasAdapterRule(findings, "test_range_len_plus_one_not_vacuous", "T621") {
			t.Errorf("range(len(get_items()) + 1) must NOT fire T621: %+v", findings)
		}
		if !hasAdapterRule(findings, "test_shadowed_len_not_proven_nonempty", "T621") {
			t.Errorf("shadowed len returning 0 must NOT prove range(len([1]*4)) nonempty: %+v", findings)
		}
	})

	t.Run("python_elif_exhaustive_branch_controls", func(t *testing.T) {
		src := `from shop import pick, work

def test_one_elif_exhaustive():
    x = pick()
    y = work(x)
    if x == 0:
        assert y == 0
    elif x < 0:
        assert y <= 0
    else:
        assert y >= 0

def test_multi_elif_exhaustive():
    x = pick()
    y = work(x)
    if x == 0:
        assert y == 0
    elif x == 1:
        assert y == 1
    elif x == 2:
        assert y == 2
    else:
        assert y > 2

def test_missing_final_else_fires():
    x = pick()
    y = work(x)
    if x == 0:
        assert y == 0
    elif x == 1:
        assert y == 1

def test_unchecked_middle_elif_with_else_fires():
    x = pick()
    y = work(x)
    if x == 0:
        assert y == 0
    elif x == 1:
        pass
    else:
        assert y > 1
`
		findings := scanBundledAdapters(t, map[string]string{
			"shop.py":               "def work(x):\n    return abs(x)\n\ndef pick():\n    return 3\n",
			"test_elif_branches.py": src,
		})
		if hasAdapterRule(findings, "test_one_elif_exhaustive", "T622") {
			t.Errorf("exhaustive if/elif/else must NOT fire T622: %+v", findings)
		}
		if hasAdapterRule(findings, "test_multi_elif_exhaustive", "T622") {
			t.Errorf("exhaustive multi-elif/else must NOT fire T622: %+v", findings)
		}
		if !hasAdapterRule(findings, "test_missing_final_else_fires", "T622") {
			t.Errorf("if/elif without final else must fire T622: %+v", findings)
		}
		if !hasAdapterRule(findings, "test_unchecked_middle_elif_with_else_fires", "T622") {
			t.Errorf("unchecked middle elif branch with else check must fire T622: %+v", findings)
		}
	})

	t.Run("loop_repeatability_and_dynamic_controls", func(t *testing.T) {
		src := `def test_repeatable_sequence_nested():
    items = [1, 2, 3]
    for i in items:
        for j in items:
            assert i + j >= 0

def test_single_pass_iterator_nested():
    items = iter(fetch())
    for i in items:
        for j in items:
            assert i + j >= 0

def test_shadowed_iter_withholds_inner_exhaustion():
    def iter(x):
        return x
    items = iter(fetch())
    for i in items:
        for j in items:
            assert i + j >= 0

def test_uncertain_dynamic_nested_withholds_contradiction():
    items = fetch()
    for i in items:
        for j in items:
            assert i + j >= 0

def test_dynamic_single_loop_still_fires():
    items = fetch()
    for i in items:
        assert i >= 0
`
		report := scanSnippet(t, "test_loop_repeatability.py", src)
		if hasAdapterRule(report, "test_repeatable_sequence_nested", "T621") {
			t.Errorf("repeatable sequence literal must NOT fire T621: %+v", report.Groups)
		}
		if !hasAdapterRule(report, "test_single_pass_iterator_nested", "T621") {
			t.Errorf("single-pass iterator iter(fetch()) must fire T621: %+v", report.Groups)
		}
		if !hasAdapterRule(report, "test_uncertain_dynamic_nested_withholds_contradiction", "T621") {
			t.Errorf("uncertain dynamic nested loop must still retain outer 0-iteration T621: %+v", report.Groups)
		}
		if !hasAdapterRule(report, "test_dynamic_single_loop_still_fires", "T621") {
			t.Errorf("genuine dynamic input must still fire T621: %+v", report.Groups)
		}
	})

	t.Run("python_class_collection_controls", func(t *testing.T) {
		src := `import unittest

class OrdinaryBase:
    pass

class UnrelatedHelper(OrdinaryBase):
    def test_helper_method(self):
        assert 1 == 1

class MixinChecks:
    def test_from_mixin(self):
        assert 1 == 1

class TestConcrete(MixinChecks):
    def test_own_method(self):
        assert 1 == 1

class RealUnitSuite(unittest.TestCase):
    def test_real_case(self):
        self.assertEqual(1, 1)

class TransitiveChild(RealUnitSuite):
    def test_transitive_case(self):
        self.assertEqual(1, 1)

class CycleA(CycleB):
    def test_cycle_a(self):
        assert 1 == 1

class CycleB(CycleA):
    pass

class DupBase(unittest.TestCase):
    pass

class DupBase:
    pass

class AmbiguousChild(DupBase):
    def test_ambiguous_case(self):
        assert 1 == 1
`
		report := scanSnippet(t, "test_classes.py", src)
		if report.Run.Tests != 3 {
			t.Errorf("expected exactly 3 collected Python tests (test_own_method, test_real_case, test_transitive_case), got %d", report.Run.Tests)
		}
		if hasAdapterRule(report, "test_helper_method", "T405") {
			t.Errorf("unrelated class deriving from ordinary base must NOT be collected as a test class: %+v", report.Groups)
		}
		if hasAdapterRule(report, "test_from_mixin", "T405") {
			t.Errorf("non-Test* mixin must NOT be collected directly without inheritance expansion: %+v", report.Groups)
		}
		if hasAdapterRule(report, "test_cycle_a", "T405") {
			t.Errorf("cyclic non-TestCase class must NOT be collected: %+v", report.Groups)
		}
		if hasAdapterRule(report, "test_ambiguous_case", "T405") {
			t.Errorf("ambiguous duplicate base class must NOT be collected: %+v", report.Groups)
		}
		if !hasAdapterRule(report, "test_own_method", "T405") {
			t.Errorf("Test* class own test method must be collected: %+v", report.Groups)
		}
		if !hasAdapterRule(report, "test_real_case", "T405") {
			t.Errorf("resolved unittest.TestCase subclass must be collected: %+v", report.Groups)
		}
		if !hasAdapterRule(report, "test_transitive_case", "T405") {
			t.Errorf("transitive unittest.TestCase subclass must be collected: %+v", report.Groups)
		}

		reboundSrc := `import unittest as ut

class OrdinaryBase:
    pass

TestCase = OrdinaryBase
unittest = OrdinaryBase

class ReboundTCChild(TestCase):
    def test_rebound_tc(self):
        assert 1 == 1

class ReboundModChild(unittest.TestCase):
    def test_rebound_mod(self):
        assert 1 == 1

class AliasedUnitSuite(ut.TestCase):
    def test_aliased_case(self):
        self.assertEqual(1, 1)
`
		reboundRep := scanSnippet(t, "test_rebound_classes.py", reboundSrc)
		if reboundRep.Run.Tests != 1 {
			t.Errorf("expected only AliasedUnitSuite.test_aliased_case (1 test), got %d", reboundRep.Run.Tests)
		}
		if hasAdapterRule(reboundRep, "test_rebound_tc", "T405") {
			t.Errorf("rebound TestCase = OrdinaryBase must NOT be collected: %+v", reboundRep.Groups)
		}
		if hasAdapterRule(reboundRep, "test_rebound_mod", "T405") {
			t.Errorf("rebound unittest = OrdinaryBase must NOT be collected: %+v", reboundRep.Groups)
		}
		if !hasAdapterRule(reboundRep, "test_aliased_case", "T405") {
			t.Errorf("aliased ut.TestCase subclass must be collected: %+v", reboundRep.Groups)
		}
	})

	t.Run("web_direct_test_skip_alias_and_formatting", func(t *testing.T) {
		src := `import { test as myTest, expect } from 'vitest';

myTest.skip('aliased skip', () => {
  expect(1).toBe(1);
});

myTest
  .skip('aliased multiline skip', () => {
    expect(1).toBe(1);
  });

myTest('active aliased test', () => {
  expect(1).toBe(1);
});
`
		report := scanSnippet(t, "alias_skip.test.ts", src)
		if report.Run.Tests != 3 || report.Run.Skipped != 2 {
			t.Errorf("expected 3 discovered tests with 2 skipped, got tests=%d skipped=%d", report.Run.Tests, report.Run.Skipped)
		}
		if hasAdapterRule(report, "aliased skip", "T405") {
			t.Errorf("imported alias myTest.skip must be marked skipped: %+v", report.Groups)
		}
		if hasAdapterRule(report, "aliased multiline skip", "T405") {
			t.Errorf("imported alias with newline before .skip must be marked skipped: %+v", report.Groups)
		}
		if !hasAdapterRule(report, "active aliased test", "T405") {
			t.Errorf("active imported alias myTest must still be analyzed: %+v", report.Groups)
		}
	})

	t.Run("web_shadowed_and_unrelated_test_not_collected", func(t *testing.T) {
		src := `const test = (name: string, fn: () => void) => fn();
const obj = { test: (name: string, fn: () => void) => fn() };

test('shadowed local test', () => {
  expect(1).toBe(1);
});

obj.test('unrelated object test', () => {
  expect(1).toBe(1);
});
`
		report := scanSnippet(t, "shadow_unrelated.test.ts", src)
		if report.Run.Tests != 0 {
			t.Errorf("shadowed local test and unrelated obj.test must NOT be collected, got tests=%d", report.Run.Tests)
		}
	})

	t.Run("web_long_comment_formatting_invariance", func(t *testing.T) {
		longComment := "/* " + strings.Repeat("formatting comment padding ", 8) + "*/"
		makeSrc := func(pad string) string {
			return `import { test as myTest, expect } from 'vitest';

myTest` + pad + `.skip('skipped with comment', () => {
  expect(1).toBe(1);
});

myTest` + pad + `.only('active with comment', () => {
  expect(1).toBe(1);
});
`
		}
		shortRep := scanSnippet(t, "short_comment.test.ts", makeSrc(""))
		longRep := scanSnippet(t, "long_comment.test.ts", makeSrc(longComment))
		if shortRep.Run.Tests != 2 || shortRep.Run.Skipped != 1 {
			t.Fatalf("short comment version: want tests=2 skipped=1, got tests=%d skipped=%d", shortRep.Run.Tests, shortRep.Run.Skipped)
		}
		if longRep.Run.Tests != shortRep.Run.Tests || longRep.Run.Skipped != shortRep.Run.Skipped {
			t.Errorf("long comment (>128B) changed discovery/skip: short=(tests=%d,skipped=%d) long=(tests=%d,skipped=%d)",
				shortRep.Run.Tests, shortRep.Run.Skipped, longRep.Run.Tests, longRep.Run.Skipped)
		}
		if !hasAdapterRule(longRep, "active with comment", "T405") {
			t.Errorf("long-comment active test must still fire T405: %+v", longRep.Groups)
		}
		if hasAdapterRule(longRep, "skipped with comment", "T405") {
			t.Errorf("long-comment skipped test must stay skipped: %+v", longRep.Groups)
		}
	})
}
