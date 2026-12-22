package graph

import (
	"maps"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func webCapabilityCells(surface, ext string) map[ConformanceKey]ConformanceCell {
	p := func(stem string) string { return stem + ".test." + ext }
	jsxDecl := `test("works", () => { expect(f(1)).toBe(3) })`
	jsxSkip := `test.skip("works", () => { expect(f(1)).toBe(3) })`
	if surface == "tsx" {
		jsxDecl = `test("works", () => { const el = <div />; expect(f(el)).toBe(3) })`
		jsxSkip = `test.skip("works", () => { const el = <div />; expect(f(el)).toBe(3) })`
	}
	return map[ConformanceKey]ConformanceCell{
		{"declarations", surface}: {
			Path:     p("decl"),
			Positive: jsxDecl,
			Control:  jsxSkip,
		},
		{"checks", surface}: {
			Path:     p("check"),
			Positive: `test("check", () => { expect(f(1)).toBe(3) })`,
			Control:  `test("check", () => { checkEqual(f(1), 3) })`,
		},
		{"fatality", surface}: {
			Path:     p("fatal"),
			Positive: `test("fatal", () => { assert.fail(); expect(f(1)).toBe(3) })`,
			Control:  `test("fatal", () => { if (false) { assert.fail() } expect(f(1)).toBe(3) })`,
		},
		{"setup_scope", surface}: {
			Path: p("setup"),
			Positive: `describe("suite", () => {
  let got
  beforeEach(() => { got = f(1) })
  test("reads setup", () => { expect(got).toBe(3) })
})`,
			Control: `describe("suite", () => {
  let got
  beforeEach(() => { got = 3 })
  test("reads setup", () => { expect(got).toBe(3) })
})`,
		},
		{"declared_rows", surface}: {
			Path:     p("rows"),
			Positive: `test.each([[1, 2], [3, 4]])("row", (a, b) => { expect(f(a)).toBe(b) })`,
			Control:  `test("row", () => { expect(f(1)).toBe(2) })`,
		},
		{"branches_and_loops", surface}: {
			Path:     p("loop"),
			Positive: `test("loop", () => { const rows = fetch(); for (const row of rows) { expect(row).toBeTruthy() } })`,
			Control:  `test("loop", () => { const rows = fetch(); expect(rows.length).toBeGreaterThan(0); for (const row of rows) { expect(row).toBeTruthy() } })`,
		},
		{"value_flow", surface}: {
			Path:     p("flow"),
			Positive: `test("flow", () => { const x = f(1); let y = g(x); expect(y).toBe(3) })`,
			Control:  `test("flow", () => { const x = f(1); let y = g(x); y = 3; expect(y).toBe(3) })`,
		},
		{"interactions", surface}: {
			Path:     p("interact"),
			Positive: `test("mock", () => { const m = vi.fn().mockReturnValue(3); m(); expect(m).toHaveBeenCalledOnce() })`,
			Control:  `test("mock", () => { const m = vi.fn().mockReturnValue(3); expect(m()).toBe(3) })`,
		},
	}
}

func ConformanceFixtures(conventions *fw.Set) map[ConformanceKey]ConformanceCell {
	if conventions == nil {
		conventions = fw.Builtin()
	}
	cells := map[ConformanceKey]ConformanceCell{
		// Go
		{"declarations", "go"}: {
			Path:     "decl_test.go",
			Positive: "package p\nimport \"testing\"\nfunc TestWorks(t *testing.T) { if f(1) != 3 { t.Fatal() } }\n",
			Control:  "package p\nimport \"testing\"\nfunc TestWorks(t *testing.T) { t.Skip(); if f(1) != 3 { t.Fatal() } }\n",
		},
		{"checks", "go"}: {
			Path:     "check_test.go",
			Positive: "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestCheck(t *testing.T) { assert.Equal(t, 3, f(1)) }\n",
			Control:  "package p\nimport \"testing\"\nfunc TestCheck(t *testing.T) { checkEqual(t, 3, f(1)) }\n",
		},
		{"fatality", "go"}: {
			Path:     "fatal_test.go",
			Positive: "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestFatal(t *testing.T) { t.Fatal(); assert.Equal(t, 3, f(1)) }\n",
			Control:  "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestFatal(t *testing.T) { t.Error(); assert.Equal(t, 3, f(1)) }\n",
		},
		{"setup_scope", "go"}: {
			Path:     "setup_test.go",
			Positive: "package p\nimport \"testing\"\nfunc TestSetup(t *testing.T) {\n\tgot := f(1)\n\tt.Run(\"sub\", func(t *testing.T) { if got != 3 { t.Fatal() } })\n}\n",
			Control:  "package p\nimport \"testing\"\nfunc TestSetup(t *testing.T) {\n\tgot := 3\n\tt.Run(\"sub\", func(t *testing.T) { if got != 3 { t.Fatal() } })\n}\n",
		},
		{"declared_rows", "go"}: {
			Path: "rows_test.go",
			Positive: `package p
import "testing"
func TestRows(t *testing.T) {
	cases := []struct{ name string; in, want int }{
		{name: "a", in: 1, want: 2},
		{name: "b", in: 3, want: 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if f(tc.in) != tc.want { t.Fatal() }
		})
	}
}
`,
			Control: `package p
import "testing"
func TestRows(t *testing.T) {
	if f(1) != 2 { t.Fatal() }
}
`,
		},
		{"branches_and_loops", "go"}: {
			Path:     "loop_test.go",
			Positive: "package p\nimport \"testing\"\nfunc TestLoop(t *testing.T) { rows := fetch(); for _, row := range rows { if row == nil { t.Fatal() } } }\n",
			Control:  "package p\nimport \"testing\"\nfunc TestLoop(t *testing.T) { rows := fetch(); if len(rows) == 0 { t.Fatal() }; for _, row := range rows { if row == nil { t.Fatal() } } }\n",
		},
		{"value_flow", "go"}: {
			Path:     "flow_test.go",
			Positive: "package p\nimport \"testing\"\nfunc TestFlow(t *testing.T) { x := f(1); y := g(x); if y != 3 { t.Fatal() } }\n",
			Control:  "package p\nimport \"testing\"\nfunc TestFlow(t *testing.T) { x := f(1); y := g(x); y = 3; if y != 3 { t.Fatal() } }\n",
		},
		{"interactions", "go"}: {
			Unsupported: "no built-in Go mock framework table",
		},

		// Python
		{"declarations", "py"}: {
			Path:     "test_decl.py",
			Positive: "def test_works():\n    assert f(1) == 3\n",
			Control:  "import pytest\n\n@pytest.mark.skip\ndef test_works():\n    assert f(1) == 3\n",
		},
		{"checks", "py"}: {
			Path:          "test_check.py",
			Positive:      "def test_check(self):\n    self.assertEqual(f(1), 3)\n",
			Control:       "def test_check(self):\n    check_equal(f(1), 3)\n",
			VerifyControl: verifyCheckControl("check_equal"),
		},
		{"fatality", "py"}: {
			Path:     "test_fatal.py",
			Positive: "def test_fatal():\n    assert False\n    assert f(1) == 3\n",
			Control:  "def test_fatal():\n    if False:\n        assert False\n    assert f(1) == 3\n",
		},
		{"setup_scope", "py"}: {
			Path: "test_setup.py",
			Positive: `import unittest

class MyTest(unittest.TestCase):
    def setUp(self):
        self.x = f(1)

    def test_reads(self):
        self.assertEqual(self.x, 3)
`,
			Control: `import unittest

class MyTest(unittest.TestCase):
    def setUp(self):
        self.x = 3

    def test_reads(self):
        self.assertEqual(self.x, 3)
`,
		},
		{"declared_rows", "py"}: {
			Path:     "test_rows.py",
			Positive: "import pytest\n\n@pytest.mark.parametrize('a,b', [(1, 2), (3, 4)])\ndef test_rows(a, b):\n    assert f(a) == b\n",
			Control:  "def test_rows():\n    assert f(1) == 2\n",
		},
		{"branches_and_loops", "py"}: {
			Path:     "test_loop.py",
			Positive: "def test_loop():\n    for row in fetch():\n        assert row\n",
			Control:  "def test_loop():\n    rows = fetch()\n    assert rows\n    for row in rows:\n        assert row\n",
		},
		{"value_flow", "py"}: {
			Path:     "test_flow.py",
			Positive: "def test_flow():\n    x = f(1)\n    y = g(x)\n    assert y == 3\n",
			Control:  "def test_flow():\n    x = f(1)\n    y = g(x)\n    y = 3\n    assert y == 3\n",
		},
		{"interactions", "py"}: {
			Path:     "test_interact.py",
			Positive: "def test_mock():\n    m = Mock(return_value=3)\n    m()\n    m.assert_called_once()\n",
			Control:  "def test_mock():\n    m = Mock(return_value=3)\n    assert m() == 3\n",
		},

		// Rust
		{"declarations", "rs"}: {
			Path:     "decl.rs",
			Positive: "#[test]\nfn works() { assert_eq!(f(1), 3); }\n",
			Control:  "#[test]\n#[ignore]\nfn works() { assert_eq!(f(1), 3); }\n",
		},
		{"checks", "rs"}: {
			Path:          "check.rs",
			Positive:      "#[test]\nfn check() { assert_eq!(f(1), 3); }\n",
			Control:       "#[test]\nfn check() { check_equal(f(1), 3); }\n",
			VerifyControl: verifyCheckControl("check_equal"),
		},
		{"fatality", "rs"}: {
			Path:     "fatal.rs",
			Positive: "#[test]\nfn fatal() { panic!(\"stop\"); assert_eq!(f(1), 3); }\n",
			Control:  "#[test]\nfn fatal() { if false { panic!(\"stop\"); } assert_eq!(f(1), 3); }\n",
		},
		{"setup_scope", "rs"}: {
			Unsupported: "standard #[test] functions have no built-in setup hook",
		},
		{"declared_rows", "rs"}: {
			Unsupported: "standard #[test] functions have no built-in parametrized row attribute",
		},
		{"branches_and_loops", "rs"}: {
			Path:     "loop.rs",
			Positive: "#[test]\nfn rows() { let rows = fetch(); for row in rows { assert!(row.valid()); } }\n",
			Control:  "#[test]\nfn rows() { let rows = fetch(); assert_ne!(rows.len(), 0); for row in rows { assert!(row.valid()); } }\n",
		},
		{"value_flow", "rs"}: {
			Path:     "flow.rs",
			Positive: "#[test]\nfn flow() { let x = f(1); let y = g(x); assert_eq!(y, 3); }\n",
			Control:  "#[test]\nfn flow() { let x = f(1); let mut y = g(x); y = 3; assert_eq!(y, 3); }\n",
		},
		{"interactions", "rs"}: {
			Unsupported: "no built-in Rust mock double setup",
		},
		{"declarations", "java"}: {
			Path:     "DeclTest.java",
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass DeclTest {\n  @Test void works() { assertEquals(3, f(1)); }\n}\n",
			Control:  "import org.junit.jupiter.api.Disabled;\nimport org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass DeclTest {\n  @Disabled @Test void works() { assertEquals(3, f(1)); }\n}\n",
		},
		{"checks", "java"}: {
			Path:     "CheckTest.java",
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass CheckTest {\n  @Test void check() { assertEquals(3, f(1)); }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nclass CheckTest {\n  @Test void check() { checkEqual(3, f(1)); }\n}\n",
		},
		{"fatality", "java"}: {
			Path:     "FatalTest.java",
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass FatalTest {\n  @Test void fatal() { fail(\"stop\"); assertEquals(3, f(1)); }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass FatalTest {\n  @Test void fatal() { if (false) { fail(\"stop\"); } assertEquals(3, f(1)); }\n}\n",
		},
		{"setup_scope", "java"}: {
			Path:     "SetupTest.java",
			Positive: "import org.junit.jupiter.api.BeforeEach;\nimport org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass SetupTest {\n  int val;\n  @BeforeEach void setUp() { this.val = f(1); }\n  @Test void readsSetup() { assertEquals(3, this.val); }\n}\n",
			Control:  "import org.junit.jupiter.api.BeforeEach;\nimport org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass SetupTest {\n  int val;\n  @BeforeEach void setUp() { this.val = 3; }\n  @Test void readsSetup() { assertEquals(3, this.val); }\n}\n",
		},
		{"declared_rows", "java"}: {
			Path:     "RowsTest.java",
			Positive: "import org.junit.jupiter.params.ParameterizedTest;\nimport org.junit.jupiter.params.provider.CsvSource;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RowsTest {\n  @ParameterizedTest\n  @CsvSource({\"1, 2\", \"2, 4\"})\n  void rows(int input, int want) { assertEquals(want, f(input)); }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RowsTest {\n  @Test void single() { assertEquals(2, f(1)); }\n}\n",
		},
		{"branches_and_loops", "java"}: {
			Path:     "LoopTest.java",
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertNotNull;\nclass LoopTest {\n  @Test void rows() { var rows = fetch(); for (var row : rows) { assertNotNull(row); } }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass LoopTest {\n  @Test void rows() { var rows = fetch(); assertTrue(rows.size() > 0); for (var row : rows) { assertNotNull(row); } }\n}\n",
		},
		{"value_flow", "java"}: {
			Path:     "FlowTest.java",
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass FlowTest {\n  @Test void flow() { int x = f(1); int y = g(x); assertEquals(3, y); }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass FlowTest {\n  @Test void flow() { int x = f(1); int y = g(x); y = 3; assertEquals(3, y); }\n}\n",
		},
		{"interactions", "java"}: {
			Path:     "MockTest.java",
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.mockito.Mockito.verify;\nclass MockTest {\n  @Test void interacts() { svc.run(); verify(svc).run(); }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nclass MockTest {\n  @Test void interacts() { svc.run(); }\n}\n",
		},
		{"declarations", "kt"}: {
			Path:     "DeclTest.kt",
			Positive: "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass DeclTest {\n  @Test fun `works well`() { assertEquals(3, f(1)) }\n}\n",
			Control:  "import kotlin.test.Ignore\nimport kotlin.test.Test\nimport kotlin.test.assertEquals\nclass DeclTest {\n  @Ignore @Test fun `works well`() { assertEquals(3, f(1)) }\n}\n",
		},
		{"checks", "kt"}: {
			Path:     "CheckTest.kt",
			Positive: "import io.kotest.core.spec.style.StringSpec\nimport io.kotest.matchers.shouldBe\nclass CheckSpec : StringSpec({\n  \"check\" { f(1) shouldBe 3 }\n})\n",
			Control:  "import io.kotest.core.spec.style.StringSpec\nclass CheckSpec : StringSpec({\n  \"check\" { checkEqual(f(1), 3) }\n})\n",
		},
		{"fatality", "kt"}: {
			Path:     "FatalTest.kt",
			Positive: "import kotlin.test.Test\nimport kotlin.test.assertEquals\nimport kotlin.test.fail\nclass FatalTest {\n  @Test fun fatal() { fail(\"stop\"); assertEquals(3, f(1)) }\n}\n",
			Control:  "import kotlin.test.Test\nimport kotlin.test.assertEquals\nimport kotlin.test.fail\nclass FatalTest {\n  @Test fun fatal() { if (false) { fail(\"stop\") }; assertEquals(3, f(1)) }\n}\n",
		},
		{"setup_scope", "kt"}: {
			Path:     "SetupTest.kt",
			Positive: "import org.junit.jupiter.api.BeforeEach\nimport org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass SetupTest {\n  var v: Int = 0\n  @BeforeEach fun setUp() { this.v = f(1) }\n  @Test fun readsSetup() { assertEquals(3, this.v) }\n}\n",
			Control:  "import org.junit.jupiter.api.BeforeEach\nimport org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass SetupTest {\n  var v: Int = 0\n  @BeforeEach fun setUp() { this.v = 3 }\n  @Test fun readsSetup() { assertEquals(3, this.v) }\n}\n",
		},
		{"declared_rows", "kt"}: {
			Path:     "RowsTest.kt",
			Positive: "import org.junit.jupiter.params.ParameterizedTest\nimport org.junit.jupiter.params.provider.CsvSource\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass RowsTest {\n  @ParameterizedTest\n  @CsvSource(\"1, 2\", \"2, 4\")\n  fun rows(input: Int, want: Int) { assertEquals(want, f(input)) }\n}\n",
			Control:  "import org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass RowsTest {\n  @Test fun single() { assertEquals(2, f(1)) }\n}\n",
		},
		{"branches_and_loops", "kt"}: {
			Path:     "LoopTest.kt",
			Positive: "import kotlin.test.Test\nimport kotlin.test.assertNotNull\nclass LoopTest {\n  @Test fun rows() { val rows = fetch(); for (row in rows) { assertNotNull(row) } }\n}\n",
			Control:  "import kotlin.test.Test\nimport kotlin.test.assertNotNull\nimport kotlin.test.assertTrue\nclass LoopTest {\n  @Test fun rows() { val rows = fetch(); assertTrue(rows.size > 0); for (row in rows) { assertNotNull(row) } }\n}\n",
		},
		{"value_flow", "kt"}: {
			Path:     "FlowTest.kt",
			Positive: "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass FlowTest {\n  @Test fun flow() { val x = f(1); var y = g(x); assertEquals(3, y) }\n}\n",
			Control:  "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass FlowTest {\n  @Test fun flow() { val x = f(1); var y = g(x); y = 3; assertEquals(3, y) }\n}\n",
		},
		{"interactions", "kt"}: {
			Path:     "MockTest.kt",
			Positive: "import org.junit.jupiter.api.Test\nimport org.mockito.Mockito.verify\nclass MockTest {\n  @Test fun interacts() { svc.run(); verify(svc).run() }\n}\n",
			Control:  "import org.junit.jupiter.api.Test\nclass MockTest {\n  @Test fun interacts() { svc.run() }\n}\n",
		},

		// C#
		{"declarations", "cs"}: {
			Path:     "DeclTests.cs",
			Positive: "using Xunit;\npublic class DeclTests {\n  [Fact] public void Works() { Assert.Equal(3, f(1)); }\n}\n",
			Control:  "using Xunit;\npublic class DeclTests {\n  [Fact(Skip = \"wip\")] public void Works() { Assert.Equal(3, f(1)); }\n}\n",
		},
		{"checks", "cs"}: {
			Path:          "CheckTests.cs",
			Positive:      "using Xunit;\npublic class CheckTests {\n  [Fact] public void Check() { Assert.Equal(3, f(1)); }\n}\n",
			Control:       "using Xunit;\npublic class CheckTests {\n  [Fact] public void Check() { CheckEqual(3, f(1)); }\n}\n",
			VerifyControl: verifyCheckControl("CheckEqual"),
		},
		{"fatality", "cs"}: {
			Path:     "FatalTests.cs",
			Positive: "using Xunit;\npublic class FatalTests {\n  [Fact] public void Fatal() { Assert.Fail(\"stop\"); Assert.Equal(3, f(1)); }\n}\n",
			Control:  "using Xunit;\npublic class FatalTests {\n  [Fact] public void Fatal() { if (false) { Assert.Fail(\"stop\"); } Assert.Equal(3, f(1)); }\n}\n",
		},
		{"setup_scope", "cs"}: {
			Path:     "SetupTests.cs",
			Positive: "using Xunit;\npublic class SetupTests {\n  private int _x;\n  public SetupTests() { _x = f(1); }\n  [Fact] public void Reads() { Assert.Equal(3, _x); }\n}\n",
			Control:  "using Xunit;\npublic class SetupTests {\n  private int _x;\n  public SetupTests() { _x = 3; }\n  [Fact] public void Reads() { Assert.Equal(3, _x); }\n}\n",
		},
		{"declared_rows", "cs"}: {
			Path:     "RowsTests.cs",
			Positive: "using Xunit;\npublic class RowsTests {\n  [Theory]\n  [InlineData(1, 2)]\n  [InlineData(3, 4)]\n  public void Row(int a, int b) { Assert.Equal(b, f(a)); }\n}\n",
			Control:  "using Xunit;\npublic class RowsTests {\n  [Fact] public void Row() { Assert.Equal(2, f(1)); }\n}\n",
		},
		{"branches_and_loops", "cs"}: {
			Path:     "LoopTests.cs",
			Positive: "using Xunit;\npublic class LoopTests {\n  [Fact] public void Loop() { var rows = fetch(); foreach (var row in rows) { Assert.NotNull(row); } }\n}\n",
			Control:  "using Xunit;\npublic class LoopTests {\n  [Fact] public void Loop() { var rows = fetch(); Assert.True(rows.Length > 0); foreach (var row in rows) { Assert.NotNull(row); } }\n}\n",
		},
		{"value_flow", "cs"}: {
			Path:     "FlowTests.cs",
			Positive: "using Xunit;\npublic class FlowTests {\n  [Fact] public void Flow() { var x = f(1); var y = g(x); Assert.Equal(3, y); }\n}\n",
			Control:  "using Xunit;\npublic class FlowTests {\n  [Fact] public void Flow() { var x = f(1); var y = g(x); y = 3; Assert.Equal(3, y); }\n}\n",
		},
		{"interactions", "cs"}: {
			Path:     "InteractTests.cs",
			Positive: "using Xunit;\nusing Moq;\npublic class InteractTests {\n  [Fact] public void Mock() { m.Verify(x => x.Run(), Times.Once); }\n}\n",
			Control:  "using Xunit;\npublic class InteractTests {\n  [Fact] public void Mock() { Assert.Equal(3, m.Run()); }\n}\n",
		},
		{"declarations", "rb"}: {
			Path:     "decl_spec.rb",
			Positive: "RSpec.describe 'decl' do\n  it 'works' do\n    expect(f(1)).to eq(3)\n  end\nend\n",
			Control:  "RSpec.describe 'decl' do\n  xit 'works' do\n    expect(f(1)).to eq(3)\n  end\nend\n",
		},
		{"checks", "rb"}: {
			Path:          "check_spec.rb",
			Positive:      "RSpec.describe 'check' do\n  it 'checks' do\n    expect(f(1)).to eq(3)\n  end\nend\n",
			Control:       "RSpec.describe 'check' do\n  it 'checks' do\n    check_equal(f(1), 3)\n  end\nend\n",
			VerifyControl: verifyCheckControl("check_equal"),
		},
		{"fatality", "rb"}: {
			Path:     "fatal_test.rb",
			Positive: "require 'minitest/autorun'\nclass FatalTest < Minitest::Test\n  def test_fatal\n    flunk 'stop'\n    assert_equal 3, f(1)\n  end\nend\n",
			Control:  "require 'minitest/autorun'\nclass FatalTest < Minitest::Test\n  def test_fatal\n    flunk 'stop' if false\n    assert_equal 3, f(1)\n  end\nend\n",
		},
		{"setup_scope", "rb"}: {
			Path:     "setup_spec.rb",
			Positive: "RSpec.describe 'setup' do\n  let(:val) { f(1) }\n  it 'reads let' do\n    expect(val).to eq(3)\n  end\nend\n",
			Control:  "RSpec.describe 'setup' do\n  let(:val) { 3 }\n  it 'reads let' do\n    expect(val).to eq(3)\n  end\nend\n",
		},
		{"declared_rows", "rb"}: {
			Path:     "rows_spec.rb",
			Positive: "RSpec.describe 'rows' do\n  [[1, 2], [3, 4]].each do |input, want|\n    it 'checks row' do\n      expect(f(input)).to eq(want)\n    end\n  end\nend\n",
			Control:  "RSpec.describe 'rows' do\n  it 'single' do\n    expect(f(1)).to eq(2)\n  end\nend\n",
		},
		{"branches_and_loops", "rb"}: {
			Path:     "loop_spec.rb",
			Positive: "RSpec.describe 'loop' do\n  it 'iterates' do\n    rows = fetch()\n    rows.each do |row|\n      expect(row).to be_truthy\n    end\n  end\nend\n",
			Control:  "RSpec.describe 'loop' do\n  it 'iterates' do\n    rows = fetch()\n    expect(rows.length).to be > 0\n    rows.each do |row|\n      expect(row).to be_truthy\n    end\n  end\nend\n",
		},
		{"value_flow", "rb"}: {
			Path:     "flow_spec.rb",
			Positive: "RSpec.describe 'flow' do\n  it 'flows' do\n    x = f(1)\n    y = g(x)\n    expect(y).to eq(3)\n  end\nend\n",
			Control:  "RSpec.describe 'flow' do\n  it 'flows' do\n    x = f(1)\n    y = g(x)\n    y = 3\n    expect(y).to eq(3)\n  end\nend\n",
		},
		{"interactions", "rb"}: {
			Path:     "mock_spec.rb",
			Positive: "RSpec.describe 'mock' do\n  it 'interacts' do\n    expect(svc).to receive(:run)\n    svc.run\n  end\nend\n",
			Control:  "RSpec.describe 'mock' do\n  it 'interacts' do\n    svc.run\n  end\nend\n",
		},
		{"declarations", "php"}: {
			Path:     "DeclTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass DeclTest extends TestCase {\n  public function testWorks(): void { $this->assertEquals(3, f(1)); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass DeclTest extends TestCase {\n  public function testWorks(): void { $this->markTestSkipped('skip'); $this->assertEquals(3, f(1)); }\n}\n",
		},
		{"checks", "php"}: {
			Path:     "CheckTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass CheckTest extends TestCase {\n  public function testCheck(): void { $this->assertEquals(3, f(1)); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass CheckTest extends TestCase {\n  public function testCheck(): void { checkEqual(3, f(1)); }\n}\n",
		},
		{"fatality", "php"}: {
			Path:     "FatalTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass FatalTest extends TestCase {\n  public function testFatal(): void { $this->fail('stop'); $this->assertEquals(3, f(1)); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass FatalTest extends TestCase {\n  public function testFatal(): void { if (false) { $this->fail('stop'); } $this->assertEquals(3, f(1)); }\n}\n",
		},
		{"setup_scope", "php"}: {
			Path:     "SetupTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass SetupTest extends TestCase {\n  private $val;\n  protected function setUp(): void { $this->val = f(1); }\n  public function testReadsSetup(): void { $this->assertEquals(3, $this->val); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass SetupTest extends TestCase {\n  private $val;\n  protected function setUp(): void { $this->val = 3; }\n  public function testReadsSetup(): void { $this->assertEquals(3, $this->val); }\n}\n",
		},
		{"declared_rows", "php"}: {
			Path:     "RowsTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nuse PHPUnit\\Framework\\Attributes\\TestWith;\nclass RowsTest extends TestCase {\n  #[TestWith([1, 2])]\n  #[TestWith([2, 4])]\n  public function testRows(int $input, int $want): void { $this->assertEquals($want, f($input)); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass RowsTest extends TestCase {\n  public function testSingle(): void { $this->assertEquals(2, f(1)); }\n}\n",
		},
		{"branches_and_loops", "php"}: {
			Path:     "LoopTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass LoopTest extends TestCase {\n  public function testRows(): void { $rows = fetch(); foreach ($rows as $row) { $this->assertNotNull($row); } }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass LoopTest extends TestCase {\n  public function testRows(): void { $rows = fetch(); $this->assertTrue(count($rows) > 0); foreach ($rows as $row) { $this->assertNotNull($row); } }\n}\n",
		},
		{"value_flow", "php"}: {
			Path:     "FlowTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass FlowTest extends TestCase {\n  public function testFlow(): void { $x = f(1); $y = g($x); $this->assertEquals(3, $y); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass FlowTest extends TestCase {\n  public function testFlow(): void { $x = f(1); $y = g($x); $y = 3; $this->assertEquals(3, $y); }\n}\n",
		},
		{"interactions", "php"}: {
			Path:     "MockTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass MockTest extends TestCase {\n  public function testInteracts(): void { $mock = $this->createMock(Svc::class); $mock->expects($this->once())->method('run'); $mock->run(); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass MockTest extends TestCase {\n  public function testInteracts(): void { $svc->run(); }\n}\n",
		},
		// Swift
		{"declarations", "swift"}: {
			Path:     "DeclTests.swift",
			Positive: "import Testing\n@Test func works() { #expect(f(1) == 3) }\n",
			Control:  "import Testing\n@Test(.disabled(\"skip\")) func works() { #expect(f(1) == 3) }\n",
		},
		{"checks", "swift"}: {
			Path:     "CheckTests.swift",
			Positive: "import XCTest\nfinal class CheckTests: XCTestCase {\n  func testCheck() { XCTAssertEqual(f(1), 3) }\n}\n",
			Control:  "import XCTest\nfinal class CheckTests: XCTestCase {\n  func testCheck() { checkEqual(f(1), 3) }\n}\n",
		},
		{"fatality", "swift"}: {
			Path:     "FatalTests.swift",
			Positive: "import Testing\n@Test func fatal() throws { try #require(false); #expect(f(1) == 3) }\n",
			Control:  "import Testing\n@Test func fatal() throws { if false { try #require(false) }; #expect(f(1) == 3) }\n",
		},
		{"setup_scope", "swift"}: {
			Path:     "SetupTests.swift",
			Positive: "import XCTest\nfinal class SetupTests: XCTestCase {\n  var val: Int = 0\n  override func setUp() { self.val = f(1) }\n  func testReadsSetup() { XCTAssertEqual(val, 3) }\n}\n",
			Control:  "import XCTest\nfinal class SetupTests: XCTestCase {\n  var val: Int = 0\n  override func setUp() { self.val = 3 }\n  func testReadsSetup() { XCTAssertEqual(val, 3) }\n}\n",
		},
		{"declared_rows", "swift"}: {
			Path:     "RowsTests.swift",
			Positive: "import Testing\n@Test(arguments: [(1, 2), (2, 4)])\nfunc rows(input: Int, want: Int) { #expect(f(input) == want) }\n",
			Control:  "import Testing\n@Test func single() { #expect(f(1) == 2) }\n",
		},
		{"branches_and_loops", "swift"}: {
			Path:     "LoopTests.swift",
			Positive: "import XCTest\nfinal class LoopTests: XCTestCase {\n  func testRows() { let rows = fetch(); for row in rows { XCTAssertNotNil(row) } }\n}\n",
			Control:  "import XCTest\nfinal class LoopTests: XCTestCase {\n  func testRows() { let rows = fetch(); XCTAssertTrue(rows.count > 0); for row in rows { XCTAssertNotNil(row) } }\n}\n",
		},
		{"value_flow", "swift"}: {
			Path:     "FlowTests.swift",
			Positive: "import Testing\n@Test func flow() { let x = f(1); var y = g(x); #expect(y == 3) }\n",
			Control:  "import Testing\n@Test func flow() { let x = f(1); var y = g(x); y = 3; #expect(y == 3) }\n",
		},
		{"interactions", "swift"}: {
			Unsupported: "no built-in Swift mock framework table",
		},
		// C++
		{"declarations", "cpp"}: {
			Path:     "decl_test.cc",
			Positive: "#include <gtest/gtest.h>\nTEST(DeclSuite, Works) { EXPECT_EQ(f(1), 3); }\n",
			Control:  "#include <gtest/gtest.h>\nTEST(DeclSuite, DISABLED_Works) { EXPECT_EQ(f(1), 3); }\n",
		},
		{"checks", "cpp"}: {
			Path:          "check_test.cc",
			Positive:      "#include <gtest/gtest.h>\nTEST(CheckSuite, Basic) { EXPECT_EQ(f(1), 3); }\n",
			Control:       "#include <gtest/gtest.h>\nTEST(CheckSuite, Basic) { check_equal(f(1), 3); }\n",
			VerifyControl: verifyCheckControl("check_equal"),
		},
		{"fatality", "cpp"}: {
			Path:     "fatal_test.cc",
			Positive: "#include <gtest/gtest.h>\nTEST(FatalSuite, Stops) { FAIL(); EXPECT_EQ(f(1), 3); }\n",
			Control:  "#include <gtest/gtest.h>\nTEST(FatalSuite, Continues) { ADD_FAILURE(); EXPECT_EQ(f(1), 3); }\n",
		},
		{"setup_scope", "cpp"}: {
			Path: "setup_test.cc",
			Positive: `#include <gtest/gtest.h>
class CalcFixture : public ::testing::Test {
protected:
  int x;
  void SetUp() override { x = f(1); }
};
TEST_F(CalcFixture, ReadsSetup) {
  EXPECT_EQ(x, 3);
}
`,
			Control: `#include <gtest/gtest.h>
class CalcFixture : public ::testing::Test {
protected:
  int x;
  void SetUp() override { x = 3; }
};
TEST_F(CalcFixture, ReadsSetup) {
  EXPECT_EQ(x, 3);
}
`,
		},
		{"declared_rows", "cpp"}: {
			Path: "rows_test.cc",
			Positive: `#include <gtest/gtest.h>
class RowTest : public ::testing::TestWithParam<int> {};
TEST_P(RowTest, Checks) {
  EXPECT_EQ(f(1), GetParam());
}
INSTANTIATE_TEST_SUITE_P(Inst, RowTest, ::testing::Values(2, 4));
`,
			Control: `#include <gtest/gtest.h>
TEST(RowTest, Single) {
  EXPECT_EQ(f(1), 2);
}
`,
		},
		{"branches_and_loops", "cpp"}: {
			Path:     "loop_test.cc",
			Positive: "#include <gtest/gtest.h>\nTEST(LoopSuite, Rows) { auto rows = fetch(); for (auto& row : rows) { EXPECT_NE(row, nullptr); } }\n",
			Control:  "#include <gtest/gtest.h>\nTEST(LoopSuite, Rows) { auto rows = fetch(); EXPECT_GT(rows.size(), 0); for (auto& row : rows) { EXPECT_NE(row, nullptr); } }\n",
		},
		{"value_flow", "cpp"}: {
			Path:     "flow_test.cc",
			Positive: "#include <gtest/gtest.h>\nTEST(FlowSuite, Flow) { int x = f(1); int y = g(x); EXPECT_EQ(y, 3); }\n",
			Control:  "#include <gtest/gtest.h>\nTEST(FlowSuite, Flow) { int x = f(1); int y = g(x); y = 3; EXPECT_EQ(y, 3); }\n",
		},
		{"interactions", "cpp"}: {
			Path:     "mock_test.cc",
			Positive: "#include <gmock/gmock.h>\nTEST(MockSuite, Interacts) { EXPECT_CALL(svc, Run(1)).Times(1); svc.Run(1); }\n",
			Control:  "#include <gtest/gtest.h>\nTEST(MockSuite, Interacts) { svc.Run(1); }\n",
		},
	}

	for _, w := range []struct{ surface, ext string }{
		{"js", "js"},
		{"ts", "ts"},
		{"tsx", "tsx"},
	} {
		maps.Copy(cells, webCapabilityCells(w.surface, w.ext))
		p := func(stem string) string { return stem + ".test." + w.ext }
		cells[ConformanceKey{"receiver_methods", w.surface}] = ConformanceCell{
			Support:  map[string]string{"cart." + w.ext: "export class Cart { total() { return 2; } }\n"},
			Path:     p("cart"),
			Positive: `import { Cart } from "./cart"; test("total", () => { const c = new Cart(); expect(c.total()).toBe(2); })`,
			Control:  `test("total", () => { const c = unknownCart(); expect(c.total()).toBe(2); })`,
		}
		cells[ConformanceKey{"expected_failures", w.surface}] = ConformanceCell{
			Path:     p("throws"),
			Positive: `test("broad", () => { expect(() => f(1)).toThrow(); })`,
			Control:  `test("specific", () => { expect(() => f(1)).toThrow(RangeError); })`,
		}
		cells[ConformanceKey{"settlement", w.surface}] = ConformanceCell{
			Path:     p("settle"),
			Positive: `test("unsettled", () => { fetch(1).then((x) => { expect(x).toBe(3); }); })`,
			Control:  `test("settled", async () => { const x = await fetch(1); expect(x).toBe(3); })`,
		}
		cells[ConformanceKey{"snapshots", w.surface}] = ConformanceCell{
			Path:     p("snap"),
			Positive: `test("snap", () => { expect(f(1)).toMatchSnapshot(); })`,
			Control:  `test("value", () => { expect(f(1)).toBe(3); })`,
		}
		cells[ConformanceKey{"tolerances", w.surface}] = ConformanceCell{
			Path:     p("tol"),
			Positive: `import { expect } from "chai"; test("near", () => { expect(f(1)).to.be.closeTo(3, 0.1); })`,
			Control:  `import { expect } from "chai"; test("exact", () => { expect(f(1)).to.equal(3); })`,
		}
	}

	// Paired fixtures for receiver_methods across all non-web surfaces.
	cells[ConformanceKey{"receiver_methods", "go"}] = ConformanceCell{
		Support:       map[string]string{"cart.go": "package shop\ntype Cart struct{}\nfunc (c *Cart) Total() int { return 2 }\n"},
		Path:          "cart_test.go",
		Positive:      "package shop\nimport \"testing\"\nfunc TestCart(t *testing.T) { var c Cart; if c.Total() != 2 { t.Fatal(\"bad\") } }\n",
		Control:       "package shop\nimport \"testing\"\nfunc TestCart(t *testing.T) { c := unknownCart(); if c.Total() != 2 { t.Fatal(\"bad\") } }\n",
		Verify:        verifyReceiverMethod("c.Total", "equal", true),
		VerifyControl: verifyReceiverMethod("c.Total", "equal", false),
	}
	cells[ConformanceKey{"receiver_methods", "py"}] = ConformanceCell{
		Support:  map[string]string{"cart.py": "class Cart:\n    def total(self):\n        return 2\n"},
		Path:     "test_cart.py",
		Positive: "from cart import Cart\ndef test_cart():\n    c = Cart()\n    assert c.total() == 2\n",
		Control:  "def test_cart():\n    c = unknown_cart()\n    assert c.total() == 2\n",
	}
	cells[ConformanceKey{"receiver_methods", "rs"}] = ConformanceCell{
		Path:     "src/lib.rs",
		Positive: "pub struct Cart {}\nimpl Cart { pub fn new() -> Self { Cart {} } pub fn total(&self) -> i32 { 2 } }\n#[test] fn total() { let c = Cart::new(); assert_eq!(c.total(), 2); }\n",
		Control:  "#[test] fn total() { let c = unknown_cart(); assert_eq!(c.total(), 2); }\n",
	}
	cells[ConformanceKey{"receiver_methods", "java"}] = ConformanceCell{
		Support:  map[string]string{"src/main/java/shop/Cart.java": "package shop;\npublic class Cart { public int total() { return 2; } }\n"},
		Path:     "src/test/java/shop/CartTest.java",
		Positive: "package shop;\nimport org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass CartTest { @Test void total() { Cart c = new Cart(); assertEquals(2, c.total()); } }\n",
		Control:  "package shop;\nimport org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass CartTest { @Test void total() { var c = unknownCart(); assertEquals(2, c.total()); } }\n",
	}
	cells[ConformanceKey{"receiver_methods", "kt"}] = ConformanceCell{
		Support:  map[string]string{"src/main/kotlin/Cart.kt": "package shop\nclass Cart { fun total(): Int = 2 }\n"},
		Path:     "src/test/kotlin/CartTest.kt",
		Positive: "package shop\nimport kotlin.test.*\nclass CartTest { @Test fun total() { val c = Cart(); assertEquals(2, c.total()) } }\n",
		Control:  "package shop\nimport kotlin.test.*\nclass CartTest { @Test fun total() { val c = unknownCart(); assertEquals(2, c.total()) } }\n",
	}
	cells[ConformanceKey{"receiver_methods", "cs"}] = ConformanceCell{
		Support:       map[string]string{"Shop/Cart.cs": "namespace Shop { public class Cart { public int Total() => 2; } }\n"},
		Path:          "Shop.Tests/CartTests.cs",
		Positive:      "using Xunit;\nusing Shop;\nnamespace Shop.Tests { public class CartTests { [Fact] public void Total() { var c = new Cart(); Assert.Equal(2, c.Total()); } } }\n",
		Control:       "using Xunit;\nnamespace Shop.Tests { public class CartTests { [Fact] public void Total() { var c = UnknownCart(); Assert.Equal(2, c.Total()); } } }\n",
		Verify:        verifyReceiverMethod("c.Total", "equal", true),
		VerifyControl: verifyReceiverMethod("c.Total", "equal", false),
	}
	cells[ConformanceKey{"receiver_methods", "rb"}] = ConformanceCell{
		Support:  map[string]string{"lib/cart.rb": "class Cart\n  def total; 2; end\nend\n"},
		Path:     "spec/cart_spec.rb",
		Positive: "require 'cart'\nRSpec.describe Cart do\n  it 'total' do\n    c = Cart.new\n    expect(c.total).to eq 2\n  end\nend\n",
		Control:  "RSpec.describe 'Cart' do\n  it 'total' do\n    c = unknown_cart\n    expect(c.total).to eq 2\n  end\nend\n",
	}
	cells[ConformanceKey{"receiver_methods", "php"}] = ConformanceCell{
		Support:       map[string]string{"src/Cart.php": "<?php\nnamespace Shop;\nclass Cart { public function total(): int { return 2; } }\n"},
		Path:          "tests/CartTest.php",
		Positive:      "<?php\nuse PHPUnit\\Framework\\TestCase;\nuse Shop\\Cart;\nclass CartTest extends TestCase { public function testTotal(): void { $c = new Cart(); $this->assertSame(2, $c->total()); } }\n",
		Control:       "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass CartTest extends TestCase { public function testTotal(): void { $c = unknownCart(); $this->assertSame(2, $c->total()); } }\n",
		Verify:        verifyReceiverMethod("$c->total", "identity", true),
		VerifyControl: verifyReceiverMethod("$c->total", "identity", false),
	}
	cells[ConformanceKey{"receiver_methods", "swift"}] = ConformanceCell{
		Support:  map[string]string{"Sources/Shop/Cart.swift": "public final class Cart { public init() {} public func total() -> Int { return 2 } }\n"},
		Path:     "Tests/ShopTests/CartTests.swift",
		Positive: "import XCTest\n@testable import Shop\nfinal class CartTests: XCTestCase { func testTotal() { let c = Cart(); XCTAssertEqual(c.total(), 2) } }\n",
		Control:  "import XCTest\nfinal class CartTests: XCTestCase { func testTotal() { let c = unknownCart(); XCTAssertEqual(c.total(), 2) } }\n",
	}
	cells[ConformanceKey{"receiver_methods", "cpp"}] = ConformanceCell{
		Support:  map[string]string{"cart.h": "struct Cart { int total() const { return 2; } };\n"},
		Path:     "cart_test.cc",
		Positive: "#include <gtest/gtest.h>\n#include \"cart.h\"\nTEST(Cart, Total) { Cart c; EXPECT_EQ(c.total(), 2); }\n",
		Control:  "#include <gtest/gtest.h>\nTEST(Cart, Total) { auto c = unknownCart(); EXPECT_EQ(c.total(), 2); }\n",
	}

	// Paired fixtures for baseline-supported derived capabilities on non-web surfaces.
	cells[ConformanceKey{"expected_failures", "py"}] = ConformanceCell{
		Path:     "test_throws.py",
		Positive: "import pytest\ndef test_broad():\n    with pytest.raises(Exception):\n        f(1)\n",
		Control:  "import pytest\ndef test_specific():\n    with pytest.raises(ValueError):\n        f(1)\n",
	}
	cells[ConformanceKey{"expected_failures", "rs"}] = ConformanceCell{
		Path:     "throws_test.rs",
		Positive: "#[test]\n#[should_panic]\nfn test_broad() {\n    f(1);\n}\n",
		Control:  "#[test]\n#[should_panic(expected = \"boom\")]\nfn test_specific() {\n    f(1);\n}\n",
	}
	cells[ConformanceKey{"settlement", "go"}] = ConformanceCell{
		Path:     "settle_test.go",
		Positive: "package p\nimport \"testing\"\nfunc TestUnsettled(t *testing.T) {\n\tgo func() {\n\t\tif f(1) != 3 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n}\n",
		Control:  "package p\nimport \"testing\"\nfunc TestSettled(t *testing.T) {\n\tif f(1) != 3 {\n\t\tt.Errorf(\"bad\")\n\t}\n}\n",
		VerifyControl: func(tests []*Test) bool {
			return len(tests) == 1 && !hasDetachedRegion(tests) && hasEqualCallLiteral(tests, "f", "3")
		},
	}
	cells[ConformanceKey{"tolerances", "py"}] = ConformanceCell{
		Path:     "test_tol.py",
		Positive: "from numpy.testing import assert_allclose\ndef test_near():\n    assert_allclose(f(1), 3.0)\n",
		Control:  "def test_exact():\n    assert f(1) == 3.0\n",
		VerifyControl: func(tests []*Test) bool {
			return len(tests) == 1 && hasEqualCallLiteral(tests, "f", "3.0")
		},
	}
	cells[ConformanceKey{"tolerances", "php"}] = ConformanceCell{
		Path:     "TolTest.php",
		Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass TolTest extends TestCase {\n  public function testNear() {\n    $this->assertEqualsWithDelta(3.0, f(1), 0.1);\n  }\n}\n",
		Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass TolTest extends TestCase {\n  public function testExact() {\n    $this->assertEquals(3.0, f(1));\n  }\n}\n",
		VerifyControl: func(tests []*Test) bool {
			return len(tests) == 1 && hasEqualCallLiteral(tests, "f", "3.0")
		},
	}
	cells[ConformanceKey{"tolerances", "cpp"}] = ConformanceCell{
		Path:     "tol_test.cc",
		Positive: "#include <gtest/gtest.h>\nTEST(TolSuite, Near) { EXPECT_NEAR(f(1), 3.0, 0.1); }\n",
		Control:  "#include <gtest/gtest.h>\nTEST(TolSuite, Exact) { EXPECT_EQ(f(1), 3); }\n",
	}
	cells[ConformanceKey{"tolerances", "go"}] = ConformanceCell{
		Path:     "tol_test.go",
		Positive: "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestNear(t *testing.T) {\n\tassert.InDelta(t, 3.0, f(1), 0.1)\n}\n",
		Control:  "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestExact(t *testing.T) {\n\tassert.Equal(t, 3.0, f(1))\n}\n",
		VerifyControl: func(tests []*Test) bool {
			return len(tests) == 1 && hasEqualCallLiteral(tests, "f", "3.0")
		},
	}
	cells[ConformanceKey{"lenient_marks", "py"}] = ConformanceCell{
		Path:     "test_mark.py",
		Positive: "import pytest\n@pytest.mark.xfail\ndef test_lenient():\n    assert f(1) == 3\n",
		Control:  "import pytest\n@pytest.mark.xfail(strict=True)\ndef test_strict():\n    assert f(1) == 3\n",
	}

	addPrimitiveConformanceCells(cells)
	fillUnsupportedConformanceCells(cells, conventions)
	return cells
}

func addWildcardAndBlockConstructCells(out map[string]map[string]ConformanceCell) {
	out["wildcard_interactions"] = map[string]ConformanceCell{
		"py": {
			Path:     "test_wild.py",
			Positive: "from unittest.mock import ANY, MagicMock\ndef test_w():\n    s = MagicMock()\n    s.put('a', 1)\n    s.put.assert_called_with(ANY, ANY)\n",
			Control:  "from unittest.mock import MagicMock\ndef test_w():\n    s = MagicMock()\n    s.put('a', 1)\n    s.put.assert_called_with('a', 1)\n",
		},
		"java": {
			Path:     "WildTest.java",
			Positive: "import static org.mockito.ArgumentMatchers.any;\nimport static org.mockito.Mockito.mock;\nimport static org.mockito.Mockito.verify;\nimport org.junit.jupiter.api.Test;\nclass WildTest {\n  @Test void w() { Store s = mock(Store.class); verify(s).put(any()); }\n}\n",
			Control:  "import static org.mockito.Mockito.mock;\nimport static org.mockito.Mockito.verify;\nimport org.junit.jupiter.api.Test;\nclass WildTest {\n  @Test void w() { Store s = mock(Store.class); verify(s).put(\"a\"); }\n}\n",
		},
		"kt": {
			Path:     "WildTest.kt",
			Positive: "import org.junit.jupiter.api.Test\nimport org.mockito.Mockito.any\nimport org.mockito.Mockito.mock\nimport org.mockito.Mockito.verify\nclass WildTest {\n  @Test fun w() { val s = mock(Store::class.java); verify(s).put(any()) }\n}\n",
			Control:  "import org.junit.jupiter.api.Test\nimport org.mockito.Mockito.mock\nimport org.mockito.Mockito.verify\nclass WildTest {\n  @Test fun w() { val s = mock(Store::class.java); verify(s).put(\"a\") }\n}\n",
		},
		"rb": {
			Path:     "wild_spec.rb",
			Positive: "RSpec.describe 'wild' do\n  it 'mixed' do\n    s = double('s')\n    expect(s).to have_received(:put).with('a', anything)\n  end\nend\n",
			Control:  "RSpec.describe 'wild' do\n  it 'concrete' do\n    s = double('s')\n    expect(s).to have_received(:put).with('a', 1)\n  end\nend\n",
		},
		"php": {
			Path:     "WildTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass WildTest extends TestCase {\n  public function testMixed(): void {\n    $s = $this->createMock(Store::class);\n    $s->expects($this->once())->method('put')->with('a', $this->anything());\n  }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass WildTest extends TestCase {\n  public function testConcrete(): void {\n    $s = $this->createMock(Store::class);\n    $s->expects($this->once())->method('put')->with('a', 1);\n  }\n}\n",
		},
	}
	for _, spec := range []struct{ surface, ext string }{{"js", "js"}, {"ts", "ts"}, {"tsx", "tsx"}} {
		out["wildcard_interactions"][spec.surface] = ConformanceCell{
			Path:     "wild.test." + spec.ext,
			Positive: "test(\"w\", () => { const s = vi.fn(); s(\"a\", 1); expect(s).toHaveBeenCalledWith(expect.anything(), expect.anything()) })\n",
			Control:  "test(\"w\", () => { const s = vi.fn(); s(\"a\", 1); expect(s).toHaveBeenCalledWith(\"a\", 1) })\n",
		}
	}
	out["block_expected_failure"] = map[string]ConformanceCell{
		"py": {
			Path:     "test_block_ef.py",
			Positive: "import pytest\ndef test_b():\n    with pytest.raises(ValueError):\n        a = parse('x')\n        work(a)\n",
			Control:  "def test_b():\n    assert f(1) == 3\n",
		},
	}
	out["present_checks"] = map[string]ConformanceCell{
		"py": {
			Path:     "test_pres.py",
			Positive: "def test_p():\n    assert tag('a') is not None\n",
			Control:  "def test_p():\n    assert tag('a') == 'a!'\n",
		},
		"go": {
			Path:     "pres_test.go",
			Positive: "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestP(t *testing.T) {\n\tassert.NotNil(t, tag(\"a\"))\n}\n",
			Control:  "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestP(t *testing.T) {\n\tassert.Equal(t, \"a!\", tag(\"a\"))\n}\n",
		},
		"java": {
			Path:     "PresTest.java",
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass PresTest {\n  @Test void p() { assertNotNull(tag(\"a\")); }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass PresTest {\n  @Test void p() { assertEquals(\"a!\", tag(\"a\")); }\n}\n",
		},
		"kt": {
			Path:     "PresTest.kt",
			Positive: "import kotlin.test.Test\nimport kotlin.test.assertNotNull\nclass PresTest {\n  @Test fun p() { assertNotNull(tag(\"a\")) }\n}\n",
			Control:  "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass PresTest {\n  @Test fun p() { assertEquals(\"a!\", tag(\"a\")) }\n}\n",
		},
		"cs": {
			Path:     "PresTests.cs",
			Positive: "using Xunit;\npublic class PresTests {\n  [Fact] public void P() { Assert.NotNull(Tag(\"a\")); }\n}\n",
			Control:  "using Xunit;\npublic class PresTests {\n  [Fact] public void P() { Assert.Equal(\"a!\", Tag(\"a\")); }\n}\n",
		},
		"rb": {
			Path:     "pres_spec.rb",
			Positive: "RSpec.describe 'p' do\n  it 'checks' do\n    expect(tag('a')).not_to be_nil\n  end\nend\n",
			Control:  "RSpec.describe 'p' do\n  it 'checks' do\n    expect(tag('a')).to eq('a!')\n  end\nend\n",
		},
		"php": {
			Path:     "PresTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass PresTest extends TestCase {\n  public function testP(): void { $this->assertNotNull(tag('a')); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass PresTest extends TestCase {\n  public function testP(): void { $this->assertEquals('a!', tag('a')); }\n}\n",
		},
		"swift": {
			Path:     "PresTests.swift",
			Positive: "import XCTest\nfinal class PresTests: XCTestCase {\n  func testP() { XCTAssertNotNil(tag(\"a\")) }\n}\n",
			Control:  "import XCTest\nfinal class PresTests: XCTestCase {\n  func testP() { XCTAssertEqual(tag(\"a\"), \"a!\") }\n}\n",
		},
		"cpp": {
			Path:     "pres_test.cc",
			Positive: "#include <gtest/gtest.h>\nTEST(PSuite, P) { EXPECT_NE(tag(\"a\"), nullptr); }\n",
			Control:  "#include <gtest/gtest.h>\nTEST(PSuite, P) { EXPECT_EQ(tag(\"a\"), \"a!\"); }\n",
		},
		"rs": {
			Unsupported: "Rust has no null/nil scalar presence assertion; Option/Result presence uses variant checks (is_some/is_ok) or unwrap (.expect) which cannot justify bare-scalar alternatives",
		},
	}
	for _, spec := range []struct{ surface, ext string }{{"js", "js"}, {"ts", "ts"}, {"tsx", "tsx"}} {
		out["present_checks"][spec.surface] = ConformanceCell{
			Path:     "pres.test." + spec.ext,
			Positive: "test(\"p\", () => { expect(tag(\"a\")).toBeDefined() })\n",
			Control:  "test(\"p\", () => { expect(tag(\"a\")).toBe(\"a!\") })\n",
		}
	}
	wildReasons := map[string]string{
		"cs":  "Moq Verify(s => ...) lambda expression matcher is unmodeled",
		"cpp": "GMock EXPECT_CALL macro is not lowered as an interaction check with wildcard operands",
	}
	blockReasons := map[string]string{
		"js":  "expect(() => ...).toThrow(...) lowers broad callbacks as a closure region (not block) and does not emit a region for narrow error matchers",
		"ts":  "expect(() => ...).toThrow(...) lowers broad callbacks as a closure region (not block) and does not emit a region for narrow error matchers",
		"tsx": "expect(() => ...).toThrow(...) lowers broad callbacks as a closure region (not block) and does not emit a region for narrow error matchers",
		"rs":  "#[should_panic] lowers as a test-body attribute region, not a multi-statement block region",
	}
	for _, a := range adapterOrder {
		if _, ok := out["wildcard_interactions"][a.name]; !ok {
			reason := wildReasons[a.name]
			if reason == "" {
				reason = "wildcard interaction argument lowering currently covers py, js, ts, tsx, java, kt, rb, php only"
			}
			out["wildcard_interactions"][a.name] = ConformanceCell{Unsupported: reason}
		}
		if _, ok := out["block_expected_failure"][a.name]; !ok {
			reason := blockReasons[a.name]
			if reason == "" {
				reason = "multi-statement block expected-failure regions currently cover py only"
			}
			out["block_expected_failure"][a.name] = ConformanceCell{Unsupported: reason}
		}
	}
	addCollectionMembershipConstructCells(out)
}

func addCollectionMembershipConstructCells(out map[string]map[string]ConformanceCell) {
	out["collection_membership"] = map[string]ConformanceCell{
		"py": {
			Path:     "test_cm.py",
			Positive: "def test_m():\n    xs = [1, 2]\n    assert 1 in xs\n",
			Control:  "def test_m():\n    xs = [1, 2]\n    assert 9 in xs\n",
		},
		"go": {
			Path:     "cm_test.go",
			Positive: "package demo\nimport (\"testing\"; \"github.com/stretchr/testify/assert\")\nfunc TestM(t *testing.T) {\n\txs := []int{1, 2}\n\tassert.Contains(t, xs, 1)\n}\n",
			Control:  "package demo\nimport (\"testing\"; \"github.com/stretchr/testify/assert\")\nfunc TestM(t *testing.T) {\n\txs := []int{1, 2}\n\tassert.Contains(t, xs, 9)\n}\n",
		},
		"java": {
			Path:     "CmTest.java",
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.assertj.core.api.Assertions.*;\nclass CmTest {\n  @Test void m() { int[] xs = {1, 2}; assertThat(xs).contains(1); }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nimport static org.assertj.core.api.Assertions.*;\nclass CmTest {\n  @Test void m() { int[] xs = {1, 2}; assertThat(xs).contains(9); }\n}\n",
		},
		"cs": {
			Path:     "CmTests.cs",
			Positive: "using Xunit;\npublic class CmTests {\n  [Fact] public void M() { int[] xs = { 1, 2 }; Assert.Contains(1, xs); }\n}\n",
			Control:  "using Xunit;\npublic class CmTests {\n  [Fact] public void M() { int[] xs = { 1, 2 }; Assert.Contains(9, xs); }\n}\n",
		},
		"php": {
			Path:     "CmTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass CmTest extends TestCase {\n  public function testM(): void { $xs = [1, 2]; $this->assertContains(1, $xs); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass CmTest extends TestCase {\n  public function testM(): void { $xs = [1, 2]; $this->assertContains(9, $xs); }\n}\n",
		},
		"rb": {
			Path:     "cm_spec.rb",
			Positive: "RSpec.describe 'cm' do\n  it 'm' do\n    xs = [1, 2]\n    expect(xs).to include(1)\n  end\nend\n",
			Control:  "RSpec.describe 'cm' do\n  it 'm' do\n    xs = [1, 2]\n    expect(xs).to include(9)\n  end\nend\n",
		},
		"swift": {
			Path:     "CmTests.swift",
			Positive: "import Testing\n@Test func m() { let xs = [1, 2]; #expect(xs.contains(1)) }\n",
			Control:  "import Testing\n@Test func m() { let xs = [1, 2]; #expect(xs.contains(9)) }\n",
		},
		"cpp": {
			Path:     "cm_test.cc",
			Positive: "#include <gtest/gtest.h>\n#include <gmock/gmock.h>\nusing ::testing::Contains;\nTEST(CmTest, M) { auto xs = {1, 2}; EXPECT_THAT(xs, Contains(1)); }\n",
			Control:  "#include <gtest/gtest.h>\n#include <gmock/gmock.h>\nusing ::testing::Contains;\nTEST(CmTest, M) { auto xs = {1, 2}; EXPECT_THAT(xs, Contains(9)); }\n",
		},
		"rs": {
			Unsupported: "Rust slice/Vec contains(&x) borrows its element operand via &x rather than binding the unborrowed element directly",
		},
		"kt": {
			Unsupported: "Kotlin collection factories (listOf/intArrayOf/arrayOf) parse as call expressions rather than collection literals",
		},
	}
	for _, spec := range []struct{ surface, ext string }{{"js", "js"}, {"ts", "ts"}, {"tsx", "tsx"}} {
		out["collection_membership"][spec.surface] = ConformanceCell{
			Path:     "cm.test." + spec.ext,
			Positive: "test(\"m\", () => { const xs = [1, 2]; expect(xs).toContain(1); })\n",
			Control:  "test(\"m\", () => { const xs = [1, 2]; expect(xs).toContain(9); })\n",
		}
	}
}
