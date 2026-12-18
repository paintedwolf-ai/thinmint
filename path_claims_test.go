package main

import (
	"fmt"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func hasRule(r *engine.Report, id string) bool {
	return slices.ContainsFunc(r.Groups, func(g *engine.Group) bool {
		return slices.ContainsFunc(g.Findings, func(f engine.Finding) bool { return f.Rule.ID == id })
	})
}

// T621 requires at least one positive check on the loop element. A loop whose
// every check fails only when a forbidden element appears asserts absence and
// is satisfied by zero iterations. A loop with both a positive and a negative
// check still reports T621.
func TestT621AbsenceOnlyLoopsClearedAcrossSurfaces(t *testing.T) {
	type surface struct {
		path, tmpl, positive, absence, mixed string
	}
	surfaces := []surface{
		{
			"absence_test.go",
			"package p\nimport (\"strings\"; \"testing\")\nfunc TestLines(t *testing.T) {\n\tlines := fetch()\n\tfor _, line := range lines {\n\t\t%s\n\t}\n}\n",
			`if !strings.Contains(line, "ok") { t.Fatal() }`,
			`if strings.Contains(line, "bad") { t.Fatal() }`,
			"if strings.Contains(line, \"bad\") { t.Fatal() }\n\t\tif !strings.Contains(line, \"ok\") { t.Fatal() }",
		},
		{
			"test_absence.py",
			"def test_lines():\n    lines = fetch()\n    for line in lines:\n        %s\n",
			`assert "ok" in line`,
			`assert "bad" not in line`,
			"assert \"bad\" not in line\n        assert \"ok\" in line",
		},
		{
			"absence.rs",
			"#[test]\nfn lines() {\n    let lines = fetch();\n    for line in lines {\n        %s\n    }\n}\n",
			`assert!(line.valid());`,
			`assert_ne!(line, "bad");`,
			"assert_ne!(line, \"bad\");\n        assert!(line.valid());",
		},
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		surfaces = append(surfaces, surface{
			"absence.test." + ext,
			"import { test, expect } from \"vitest\";\ntest(\"lines\", () => {\n  const lines = fetch();\n  for (const line of lines) {\n    %s\n  }\n});\n",
			`expect(line).toContain("ok");`,
			`expect(line).not.toContain("bad");`,
			"expect(line).not.toContain(\"bad\");\n    expect(line).toContain(\"ok\");",
		})
	}
	for _, s := range surfaces {
		for _, tc := range []struct {
			name, body string
			want       bool
		}{
			{"positive", s.positive, true},
			{"absence only", s.absence, false},
			{"positive and absence", s.mixed, true},
		} {
			r := lossScan(t, nil, map[string]string{s.path: fmt.Sprintf(s.tmpl, tc.body)})
			if got := hasRule(r, "T621"); got != tc.want {
				t.Fatalf("%s (%s): T621=%v, want %v", s.path, tc.name, got, tc.want)
			}
		}
	}
}

// A constant arithmetic range such as range(2 ** power) with power bound to a
// literal is nonempty, whereas a dynamic power still reports T621.
func TestT621ConstantRangeBound(t *testing.T) {
	const tmpl = `def test_range():
    power = %s
    for i in range(2 ** power):
        assert count(i) >= 0
`
	fixed := lossScan(t, nil, map[string]string{"test_range.py": fmt.Sprintf(tmpl, "4")})
	dynamic := lossScan(t, nil, map[string]string{"test_range.py": fmt.Sprintf(tmpl, "get_power()")})
	if hasRule(fixed, "T621") {
		t.Fatal("constant range(2 ** 4) should not report T621")
	}
	if !hasRule(dynamic, "T621") {
		t.Fatal("dynamic range(2 ** get_power()) should still report T621")
	}
}

// A sentinel throw inside try whose catch block refutes the sentinel message
// does not end in success, so T624 does not fire. An empty catch or a check
// that accepts the sentinel still reports T624.
func TestT624SentinelThrowRefutedInCatch(t *testing.T) {
	const tmpl = `import { test, expect } from "vitest";
test("throws", () => {
  try {
    const out = parse(null);
    throw new Error();
  } catch (e: any) {
    %s
  }
});
`
	for _, tc := range []struct {
		name, catchBody string
		want            bool
	}{
		{"message includes", `expect(e.message.includes("expected")).toBe(true);`, false},
		{"JSON.parse message", `expect(JSON.parse(e.message)).toEqual([]);`, false},
		{"empty catch", ``, true},
		{"toBeDefined accepts sentinel", `expect(e).toBeDefined();`, true},
	} {
		r := lossScan(t, nil, map[string]string{"sentinel.test.ts": fmt.Sprintf(tmpl, tc.catchBody)})
		if got := hasRule(r, "T624"); got != tc.want {
			t.Fatalf("%s: T624=%v, want %v", tc.name, got, tc.want)
		}
	}
}

// Narrow exception handlers do not swallow test framework assertion failures,
// so T624 withholds them while still reporting broad handlers across surfaces.
func TestT624NarrowCatchAcrossSurfaces(t *testing.T) {
	cases := []struct {
		name, path, src string
		want            bool
	}{
		{
			name: "java broad Throwable",
			path: "CatchTest.java",
			src:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass CatchTest {\n  @Test void t() { try { assertEquals(3, work()); } catch (Throwable e) {} }\n}\n",
			want: true,
		},
		{
			name: "java narrow EOFException",
			path: "CatchTest.java",
			src:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass CatchTest {\n  @Test void t() { try { assertEquals(3, work()); } catch (EOFException e) {} }\n}\n",
			want: false,
		},
		{
			name: "java narrow Exception",
			path: "CatchTest.java",
			src:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass CatchTest {\n  @Test void t() { try { assertEquals(3, work()); } catch (Exception e) {} }\n}\n",
			want: false,
		},
		{
			name: "kotlin broad Throwable",
			path: "CatchTest.kt",
			src:  "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass CatchTest {\n  @Test fun t() { try { assertEquals(3, work()) } catch (e: Throwable) {} }\n}\n",
			want: true,
		},
		{
			name: "kotlin narrow IOException",
			path: "CatchTest.kt",
			src:  "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass CatchTest {\n  @Test fun t() { try { assertEquals(3, work()) } catch (e: IOException) {} }\n}\n",
			want: false,
		},
		{
			name: "csharp broad Exception",
			path: "CatchTests.cs",
			src:  "using Xunit;\npublic class CatchTests {\n  [Fact] public void T() { try { Assert.Equal(3, Work()); } catch (Exception e) {} }\n}\n",
			want: true,
		},
		{
			name: "csharp narrow InvalidOperationException",
			path: "CatchTests.cs",
			src:  "using Xunit;\npublic class CatchTests {\n  [Fact] public void T() { try { Assert.Equal(3, Work()); } catch (InvalidOperationException e) {} }\n}\n",
			want: false,
		},
		{
			name: "csharp filtered Exception",
			path: "CatchTests.cs",
			src:  "using Xunit;\npublic class CatchTests {\n  [Fact] public void T() { try { Assert.Equal(3, Work()); } catch (Exception e) when (e.Message != null) {} }\n}\n",
			want: false,
		},
		{
			name: "ruby broad Exception",
			path: "catch_test.rb",
			src:  "require 'minitest/autorun'\nclass CatchTest < Minitest::Test\n  def test_t\n    begin\n      assert_equal 3, work\n    rescue Exception\n    end\n  end\nend\n",
			want: true,
		},
		{
			name: "ruby narrow ArgumentError",
			path: "catch_test.rb",
			src:  "require 'minitest/autorun'\nclass CatchTest < Minitest::Test\n  def test_t\n    begin\n      assert_equal 3, work\n    rescue ArgumentError\n    end\n  end\nend\n",
			want: false,
		},
		{
			name: "ruby bare rescue",
			path: "catch_test.rb",
			src:  "require 'minitest/autorun'\nclass CatchTest < Minitest::Test\n  def test_t\n    begin\n      assert_equal 3, work\n    rescue\n    end\n  end\nend\n",
			want: false,
		},
		{
			name: "php broad Throwable",
			path: "CatchTest.php",
			src:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass CatchTest extends TestCase {\n  public function testT(): void { try { $this->assertEquals(3, work()); } catch (\\Throwable $e) {} }\n}\n",
			want: true,
		},
		{
			name: "php narrow InvalidArgumentException",
			path: "CatchTest.php",
			src:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass CatchTest extends TestCase {\n  public function testT(): void { try { $this->assertEquals(3, work()); } catch (\\InvalidArgumentException $e) {} }\n}\n",
			want: false,
		},
		{
			name: "swift broad bare catch",
			path: "CatchTests.swift",
			src:  "import Testing\n@Test func t() { do { try work(); try #require(false) } catch {} }\n",
			want: true,
		},
		{
			name: "swift narrow pattern catch",
			path: "CatchTests.swift",
			src:  "import Testing\n@Test func t() { do { try work(); try #require(false) } catch MyError.bad {} }\n",
			want: false,
		},
		{
			name: "cpp broad catch ellipsis",
			path: "catch_test.cc",
			src:  "#include <gtest/gtest.h>\nTEST(CatchSuite, T) { try { EXPECT_EQ(work(), 3); } catch (...) {} }\n",
			want: true,
		},
		{
			name: "cpp narrow runtime_error",
			path: "catch_test.cc",
			src:  "#include <gtest/gtest.h>\nTEST(CatchSuite, T) { try { EXPECT_EQ(work(), 3); } catch (const std::runtime_error& e) {} }\n",
			want: false,
		},
		{
			name: "python tuple with AssertionError",
			path: "test_catch.py",
			src:  "def test_t():\n    try:\n        assert False\n    except (ValueError, AssertionError):\n        pass\n",
			want: true,
		},
		{
			name: "python narrow tuple",
			path: "test_catch.py",
			src:  "def test_t():\n    try:\n        assert False\n    except (ValueError, KeyError):\n        pass\n",
			want: false,
		},
	}
	for _, tc := range cases {
		r := lossScan(t, nil, map[string]string{tc.path: tc.src})
		if got := hasRule(r, "T624"); got != tc.want {
			t.Errorf("%s: T624=%v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestTF03ConstantChecksAndT410(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		rule  string
		want  bool
	}{
		{
			name: "python tuple condition T405",
			files: map[string]string{
				"test_t.py": "def test_tuple():\n    assert (price(100, 0.2) == 121.0, 'tax')\n",
			},
			rule: "T405",
			want: true,
		},
		{
			name: "python parenthesized condition with message control",
			files: map[string]string{
				"test_t.py": "def test_paren():\n    assert (price(100, 0.2) == 121.0), 'tax'\n",
			},
			rule: "T405",
			want: false,
		},
		{
			name: "python disjunction with True T405",
			files: map[string]string{
				"test_t.py": "def test_or():\n    assert x == 1 or True\n",
			},
			rule: "T405",
			want: true,
		},
		{
			name: "python disjunction computed control",
			files: map[string]string{
				"test_t.py": "def test_or_ctrl():\n    assert x or y\n",
			},
			rule: "T405",
			want: false,
		},
		{
			name: "js disjunction with true T405",
			files: map[string]string{
				"or.test.js": "import assert from 'node:assert';\nit('or', () => { assert.ok(x === 1 || true); });\n",
			},
			rule: "T405",
			want: true,
		},
		{
			name: "python unawaited async call T405",
			files: map[string]string{
				"svc.py":    "async def fetch_total(cart):\n    return 1\n",
				"test_s.py": "from svc import fetch_total\ndef test_unawaited():\n    assert fetch_total(cart)\n",
			},
			rule: "T405",
			want: true,
		},
		{
			name: "python awaited async call control",
			files: map[string]string{
				"svc.py":    "async def fetch_total(cart):\n    return 1\n",
				"test_s.py": "from svc import fetch_total\nasync def test_awaited():\n    assert await fetch_total(cart)\n",
			},
			rule: "T405",
			want: false,
		},
		{
			name: "python method reference not called T405",
			files: map[string]string{
				"cart.py":   "class Cart:\n    def is_valid(self):\n        return True\n",
				"test_c.py": "from cart import Cart\ndef test_ref():\n    obj = Cart()\n    assert obj.is_valid\n",
			},
			rule: "T405",
			want: true,
		},
		{
			name: "python fresh class without __bool__ T405",
			files: map[string]string{
				"cart.py":   "class Cart:\n    def total(self):\n        return 1\n",
				"test_c.py": "from cart import Cart\ndef test_inst():\n    assert Cart()\n",
			},
			rule: "T405",
			want: true,
		},
		{
			name: "python fresh class with __bool__ control",
			files: map[string]string{
				"cart.py":   "class Cart:\n    def __bool__(self):\n        return False\n",
				"test_c.py": "from cart import Cart\ndef test_inst():\n    assert Cart()\n",
			},
			rule: "T405",
			want: false,
		},
		{
			name: "python assertTrue with numeric message T410",
			files: map[string]string{
				"test_m.py": "import unittest\nclass T(unittest.TestCase):\n    def test_x(self):\n        self.assertTrue(price(100), 121.0)\n",
			},
			rule: "T410",
			want: true,
		},
		{
			name: "python assertTrue with text message control",
			files: map[string]string{
				"test_m.py": "import unittest\nclass T(unittest.TestCase):\n    def test_x(self):\n        self.assertTrue(price(100), 'positive price')\n",
			},
			rule: "T410",
			want: false,
		},
		{
			name: "node assert.ok with numeric message T410",
			files: map[string]string{
				"ok.test.js": "import assert from 'node:assert';\nit('x', () => { assert.ok(actual, 5); });\n",
			},
			rule: "T410",
			want: true,
		},
		{
			name: "php assertTrue with numeric message T410",
			files: map[string]string{
				"MsgTest.php": "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass MsgTest extends TestCase {\n  public function testX(): void { $this->assertTrue($got, 42); }\n}\n",
			},
			rule: "T410",
			want: true,
		},
	}
	for _, tc := range cases {
		r := lossScan(t, nil, tc.files)
		if got := hasRule(r, tc.rule); got != tc.want {
			t.Errorf("%s: %s=%v, want %v", tc.name, tc.rule, got, tc.want)
		}
	}
}

func TestTF04InertComparisons(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{
			name: "python discarded comparison T408",
			files: map[string]string{
				"test_i.py": "def test_cmp():\n    value = price(100)\n    value == 120.0\n",
			},
			want: true,
		},
		{
			name: "python literal-only comparison control",
			files: map[string]string{
				"test_i.py": "def test_lit():\n    1 == 2\n",
			},
			want: false,
		},
		{
			name: "python comparison inside pytest.raises control",
			files: map[string]string{
				"test_i.py": "import pytest\ndef test_raises():\n    with pytest.raises(TypeError):\n        value < 10\n",
			},
			want: false,
		},
		{
			name: "go dropped reflect.DeepEqual T408",
			files: map[string]string{
				"i_test.go": "package p\nimport (\n\t\"reflect\"\n\t\"testing\"\n)\nfunc TestEq(t *testing.T) {\n\tgot := calc(2)\n\treflect.DeepEqual(got, 4)\n}\n",
			},
			want: true,
		},
		{
			name: "go output-only comparison branch T408",
			files: map[string]string{
				"i_test.go": "package p\nimport \"testing\"\nfunc TestLog(t *testing.T) {\n\tgot := calc(2)\n\tif got != 4 {\n\t\tt.Logf(\"got %d\", got)\n\t}\n}\n",
			},
			want: true,
		},
		{
			name: "go logging branch with fatal control",
			files: map[string]string{
				"i_test.go": "package p\nimport \"testing\"\nfunc TestLogFail(t *testing.T) {\n\tgot := calc(2)\n\tif got != 4 {\n\t\tt.Logf(\"got %d\", got)\n\t\tt.Fatal(\"mismatch\")\n\t}\n}\n",
			},
			want: false,
		},
		{
			name: "ts uncompleted expect T408",
			files: map[string]string{
				"i.test.ts": "import { test, expect } from 'vitest';\ntest('bare', () => { expect(total(xs) === 3); });\n",
			},
			want: true,
		},
		{
			name: "ts uncalled matcher property T408",
			files: map[string]string{
				"i.test.ts": "import { test, expect } from 'vitest';\ntest('uncalled', () => { expect(total(xs)).toBeTruthy; });\n",
			},
			want: true,
		},
		{
			name: "js chai property matcher control",
			files: map[string]string{
				"i.test.js": "import { expect } from 'chai';\nit('chai', () => { expect(total(xs)).to.be.true; });\n",
			},
			want: false,
		},
		{
			name: "java uncompleted assertThat T408",
			files: map[string]string{
				"InertTest.java": "import org.junit.jupiter.api.Test;\nimport static org.assertj.core.api.Assertions.assertThat;\nclass InertTest {\n  @Test void t() { assertThat(calc(1)); }\n}\n",
			},
			want: true,
		},
	}
	for _, tc := range cases {
		r := lossScan(t, nil, tc.files)
		if got := hasRule(r, "T408"); got != tc.want {
			t.Errorf("%s: T408=%v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestTF05IdleChecks(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{
			name: "python assertion after unconditional return T409",
			files: map[string]string{
				"test_idle.py": "def test_ret():\n    x = calc(1)\n    return\n    assert x == 2\n",
			},
			want: true,
		},
		{
			name: "python assertion after conditional return control",
			files: map[string]string{
				"test_idle.py": "def test_cond():\n    x = calc(1)\n    if flag():\n        return\n    assert x == 2\n",
			},
			want: false,
		},
		{
			name: "python uncalled nested function T409",
			files: map[string]string{
				"test_idle.py": "def test_nested():\n    x = calc(1)\n    def verify():\n        assert x == 2\n",
			},
			want: true,
		},
		{
			name: "python called nested function control",
			files: map[string]string{
				"test_idle.py": "def test_nested_called():\n    x = calc(1)\n    def verify():\n        assert x == 2\n    verify()\n",
			},
			want: false,
		},
		{
			name: "go uncalled closure discarded with blank T409",
			files: map[string]string{
				"idle_test.go": "package p\nimport \"testing\"\nfunc TestClosure(t *testing.T) {\n\tcheck := func(t *testing.T) {\n\t\tif calc(1) != 2 {\n\t\t\tt.Fatal(\"bad\")\n\t\t}\n\t}\n\t_ = check\n}\n",
			},
			want: true,
		},
		{
			name: "go closure passed to t.Run control",
			files: map[string]string{
				"idle_test.go": "package p\nimport \"testing\"\nfunc TestSub(t *testing.T) {\n\tcheck := func(t *testing.T) {\n\t\tif calc(1) != 2 {\n\t\t\tt.Fatal(\"bad\")\n\t\t}\n\t}\n\tt.Run(\"sub\", check)\n}\n",
			},
			want: false,
		},
		{
			name: "python check after raising call in pytest.raises(ValueError) T409",
			files: map[string]string{
				"test_idle.py": "import pytest\ndef test_raises():\n    with pytest.raises(ValueError):\n        add_item(-1)\n        assert items == []\n",
			},
			want: true,
		},
		{
			name: "python check in pytest.raises(AssertionError) control",
			files: map[string]string{
				"test_idle.py": "import pytest\ndef test_raises_assert():\n    with pytest.raises(AssertionError):\n        add_item(-1)\n        assert items == []\n",
			},
			want: false,
		},
		{
			name: "python check in pytest.warns control",
			files: map[string]string{
				"test_idle.py": "import pytest\ndef test_warns():\n    with pytest.warns(RuntimeWarning):\n        x = calc(1)\n        assert x == 2\n",
			},
			want: false,
		},
		{
			name: "ts assertion after unconditional return T409",
			files: map[string]string{
				"idle.test.ts": "import { test, expect } from 'vitest';\ntest('ret', () => {\n  const x = calc(1);\n  return;\n  expect(x).toBe(2);\n});\n",
			},
			want: true,
		},
	}
	for _, tc := range cases {
		r := lossScan(t, nil, tc.files)
		if got := hasRule(r, "T409"); got != tc.want {
			t.Errorf("%s: T409=%v, want %v", tc.name, got, tc.want)
		}
	}
}

// With --compiler, a resolved cross-package Go function that returns a
// nonempty literal excludes the empty path, while an unresolved callee does not.
func TestT621GoCompilerNonemptyBound(t *testing.T) {
	files := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.23\n",
		"data/data.go": `package data
func Fixed() []int { return []int{1, 2} }
`,
		"use_test.go": `package use
import (
	"testing"
	"example.com/m/data"
)
func TestFixed(t *testing.T) {
	for _, v := range data.Fixed() {
		if v <= 0 { t.Fatal() }
	}
}
func TestUnresolved(t *testing.T) {
	for _, v := range data.Missing() {
		if v <= 0 { t.Fatal() }
	}
}
`,
	}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	noComp, err := engine.Scan(p, engine.Options{Severity: "low", Rules: []string{"T621"}, Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	withComp, err := engine.Scan(p, engine.Options{Compiler: true, Severity: "low", Rules: []string{"T621"}, Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	tests := func(r *engine.Report) []string {
		var out []string
		for _, g := range r.Groups {
			out = append(out, g.Test)
		}
		slices.Sort(out)
		return out
	}
	if !slices.Equal(tests(noComp), []string{"TestFixed", "TestUnresolved"}) {
		t.Fatalf("without compiler: %v", tests(noComp))
	}
	if !slices.Equal(tests(withComp), []string{"TestUnresolved"}) {
		t.Fatalf("with compiler: %v (expected only TestUnresolved)", tests(withComp))
	}
}
