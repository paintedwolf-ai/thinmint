package graph

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type matrixKey struct {
	capability string
	surface    string
}

// capabilityCell holds either a paired positive + control fixture exercising
// one (capability, surface) cell, or the recorded unsupported reason matching
// the adapter's registration.
type capabilityCell struct {
	Unsupported string
	Support     map[string]string
	Path        string
	Positive    string
	Control     string
	Verify      func(tests []*Test) bool
}

func runMatrixFixture(t *testing.T, path, src string, support map[string]string) []*Test {
	t.Helper()
	files := make(map[string]string, len(support)+1)
	for k, v := range support {
		files[k] = v
	}
	files[path] = src
	return withTables(t, fw.Builtin(), files)
}

func hasEqualCallLiteral(tests []*Test, callName, literal string) bool {
	for _, x := range tests {
		for _, c := range x.Checks {
			if c.Kind == "equal" && len(c.Operands) >= 2 &&
				c.Operands[0].Name == callName && c.Operands[1].Raw == literal {
				return true
			}
		}
	}
	return false
}

func hasPathWithEqualCheck(tests []*Test) bool {
	for _, x := range tests {
		for _, p := range x.Paths {
			for _, c := range p.Checks {
				if c.Kind == "equal" {
					return true
				}
			}
		}
	}
	return false
}

func hasUncheckedPassingPath(tests []*Test) bool {
	for _, x := range tests {
		for _, p := range x.Paths {
			if p.Successful && len(p.Checks) == 0 {
				return true
			}
		}
	}
	return false
}

func hasInteractionCheck(tests []*Test) bool {
	for _, x := range tests {
		for _, c := range x.Checks {
			if c.Kind == "interaction" {
				return true
			}
		}
	}
	return false
}

// defaultCapabilityVerifier returns the shared behavioral predicate for each
// capability: true on Positive, false on Control.
var defaultCapabilityVerifier = map[string]func(tests []*Test) bool{
	"declarations": func(tests []*Test) bool {
		return len(tests) == 1 && !tests[0].Skipped
	},
	"checks": func(tests []*Test) bool {
		return hasEqualCallLiteral(tests, "f", "3")
	},
	"fatality": func(tests []*Test) bool {
		return len(tests) == 1 && len(tests[0].Paths) > 0 && !hasPathWithEqualCheck(tests)
	},
	"setup_scope": func(tests []*Test) bool {
		return hasEqualCallLiteral(tests, "f", "3")
	},
	"declared_rows": func(tests []*Test) bool {
		return len(tests) >= 2 && hasEqualCallLiteral(tests, "f", "2") && hasEqualCallLiteral(tests, "f", "4")
	},
	"branches_and_loops": func(tests []*Test) bool {
		return len(tests) == 1 && hasUncheckedPassingPath(tests)
	},
	"value_flow": func(tests []*Test) bool {
		return hasEqualCallLiteral(tests, "f", "3")
	},
	"interactions": func(tests []*Test) bool {
		return len(tests) == 1 && hasInteractionCheck(tests)
	},
	"receiver_methods": func(tests []*Test) bool {
		if len(tests) != 1 {
			return false
		}
		for _, op := range tests[0].Operations {
			if op.Target != "" && op.Production && (strings.HasSuffix(op.Name, ".total") || strings.HasSuffix(op.Name, ".Total") || strings.HasSuffix(op.Name, "->total")) {
				return true
			}
		}
		return false
	},
	"expected_failures": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if c.BroadFailure {
					return true
				}
			}
		}
		return false
	},
	"settlement": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if c.Unsettled {
					return true
				}
			}
		}
		return false
	},
	"snapshots": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if c.Variant == "snapshot" {
					return true
				}
			}
		}
		return false
	},
	"tolerances": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if c.Kind == "allclose" || (c.Kind == "equal" && len(c.Operands) >= 3) {
					return true
				}
			}
		}
		return false
	},
	"lenient_marks": func(tests []*Test) bool {
		return len(tests) == 1 && tests[0].LenientMark
	},
	"ambient_reads": func(tests []*Test) bool {
		for _, x := range tests {
			for _, v := range x.Values {
				if v.Ambient {
					return true
				}
			}
		}
		return false
	},
	"nullable_lookups": func(tests []*Test) bool {
		for _, x := range tests {
			for _, v := range x.Values {
				if NullableLookup(v) {
					return true
				}
			}
		}
		return false
	},
	"auto_member_doubles": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if len(c.Operands) > 0 {
					v := c.Operands[0]
					if v.Double && v.DoubleAutoMembers && !v.DoubleConfigured && (v.Origin == nil || v.Origin.Configuration == nil) {
						return true
					}
				}
			}
		}
		return false
	},
	"target_patching": func(tests []*Test) bool {
		for _, x := range tests {
			for _, op := range x.Operations {
				if op.PatchTarget != "" {
					return true
				}
			}
		}
		return false
	},
	"reversible_projections": func(tests []*Test) bool {
		for _, x := range tests {
			for _, v := range x.Values {
				if v.Reversible {
					return true
				}
			}
		}
		return false
	},
	"universal_quantifiers": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if len(c.Operands) > 0 && c.Operands[0].Kind == "quantifier" {
					return true
				}
			}
		}
		return false
	},
	"membership_probes": func(tests []*Test) bool {
		for _, x := range tests {
			for _, op := range x.Operations {
				if op.Membership != nil {
					return true
				}
			}
		}
		return false
	},
	"text_boundaries": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if c.Kind == "prefix" || c.Kind == "suffix" {
					return true
				}
			}
		}
		return false
	},
}

func webCapabilityCells(surface, ext string) map[matrixKey]capabilityCell {
	p := func(stem string) string { return stem + ".test." + ext }
	jsxDecl := `test("works", () => { expect(f(1)).toBe(3) })`
	jsxSkip := `test.skip("works", () => { expect(f(1)).toBe(3) })`
	if surface == "tsx" {
		jsxDecl = `test("works", () => { const el = <div />; expect(f(el)).toBe(3) })`
		jsxSkip = `test.skip("works", () => { const el = <div />; expect(f(el)).toBe(3) })`
	}
	return map[matrixKey]capabilityCell{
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
			Positive: `test("flow", () => { const x = f(1); let y = x; expect(y).toBe(3) })`,
			Control:  `test("flow", () => { const x = f(1); let y = x; y = 3; expect(y).toBe(3) })`,
		},
		{"interactions", surface}: {
			Path:     p("interact"),
			Positive: `test("mock", () => { const m = vi.fn().mockReturnValue(3); m(); expect(m).toHaveBeenCalledOnce() })`,
			Control:  `test("mock", () => { const m = vi.fn().mockReturnValue(3); expect(m()).toBe(3) })`,
		},
	}
}

func buildCapabilityMatrixFixtures() map[matrixKey]capabilityCell {
	cells := map[matrixKey]capabilityCell{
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
			Positive: "package p\nimport \"testing\"\nfunc TestFlow(t *testing.T) { x := f(1); y := x; if y != 3 { t.Fatal() } }\n",
			Control:  "package p\nimport \"testing\"\nfunc TestFlow(t *testing.T) { x := f(1); y := x; y = 3; if y != 3 { t.Fatal() } }\n",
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
			Path:     "test_check.py",
			Positive: "def test_check(self):\n    self.assertEqual(f(1), 3)\n",
			Control:  "def test_check(self):\n    check_equal(f(1), 3)\n",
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
			Positive: "def test_flow():\n    x = f(1)\n    y = x\n    assert y == 3\n",
			Control:  "def test_flow():\n    x = f(1)\n    y = x\n    y = 3\n    assert y == 3\n",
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
			Path:     "check.rs",
			Positive: "#[test]\nfn check() { assert_eq!(f(1), 3); }\n",
			Control:  "#[test]\nfn check() { check_equal(f(1), 3); }\n",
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
			Positive: "#[test]\nfn flow() { let x = f(1); let y = x; assert_eq!(y, 3); }\n",
			Control:  "#[test]\nfn flow() { let x = f(1); let mut y = x; y = 3; assert_eq!(y, 3); }\n",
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
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass FlowTest {\n  @Test void flow() { int x = f(1); int y = x; assertEquals(3, y); }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass FlowTest {\n  @Test void flow() { int x = f(1); int y = x; y = 3; assertEquals(3, y); }\n}\n",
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
			Positive: "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass FlowTest {\n  @Test fun flow() { val x = f(1); var y = x; assertEquals(3, y) }\n}\n",
			Control:  "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass FlowTest {\n  @Test fun flow() { val x = f(1); var y = x; y = 3; assertEquals(3, y) }\n}\n",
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
			Path:     "CheckTests.cs",
			Positive: "using Xunit;\npublic class CheckTests {\n  [Fact] public void Check() { Assert.Equal(3, f(1)); }\n}\n",
			Control:  "using Xunit;\npublic class CheckTests {\n  [Fact] public void Check() { CheckEqual(3, f(1)); }\n}\n",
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
			Positive: "using Xunit;\npublic class FlowTests {\n  [Fact] public void Flow() { var x = f(1); var y = x; Assert.Equal(3, y); }\n}\n",
			Control:  "using Xunit;\npublic class FlowTests {\n  [Fact] public void Flow() { var x = f(1); var y = x; y = 3; Assert.Equal(3, y); }\n}\n",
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
			Path:     "check_spec.rb",
			Positive: "RSpec.describe 'check' do\n  it 'checks' do\n    expect(f(1)).to eq(3)\n  end\nend\n",
			Control:  "RSpec.describe 'check' do\n  it 'checks' do\n    check_equal(f(1), 3)\n  end\nend\n",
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
			Positive: "RSpec.describe 'flow' do\n  it 'flows' do\n    x = f(1)\n    y = x\n    expect(y).to eq(3)\n  end\nend\n",
			Control:  "RSpec.describe 'flow' do\n  it 'flows' do\n    x = f(1)\n    y = x\n    y = 3\n    expect(y).to eq(3)\n  end\nend\n",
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
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass FlowTest extends TestCase {\n  public function testFlow(): void { $x = f(1); $y = $x; $this->assertEquals(3, $y); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass FlowTest extends TestCase {\n  public function testFlow(): void { $x = f(1); $y = $x; $y = 3; $this->assertEquals(3, $y); }\n}\n",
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
			Positive: "import Testing\n@Test func flow() { let x = f(1); var y = x; #expect(y == 3) }\n",
			Control:  "import Testing\n@Test func flow() { let x = f(1); var y = x; y = 3; #expect(y == 3) }\n",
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
			Path:     "check_test.cc",
			Positive: "#include <gtest/gtest.h>\nTEST(CheckSuite, Basic) { EXPECT_EQ(f(1), 3); }\n",
			Control:  "#include <gtest/gtest.h>\nTEST(CheckSuite, Basic) { check_equal(f(1), 3); }\n",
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
			Positive: "#include <gtest/gtest.h>\nTEST(FlowSuite, Flow) { int x = f(1); int y = x; EXPECT_EQ(y, 3); }\n",
			Control:  "#include <gtest/gtest.h>\nTEST(FlowSuite, Flow) { int x = f(1); int y = x; y = 3; EXPECT_EQ(y, 3); }\n",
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
		cells[matrixKey{"receiver_methods", w.surface}] = capabilityCell{
			Support:  map[string]string{"cart." + w.ext: "export class Cart { total() { return 2; } }\n"},
			Path:     p("cart"),
			Positive: `import { Cart } from "./cart"; test("total", () => { const c = new Cart(); expect(c.total()).toBe(2); })`,
			Control:  `test("total", () => { const c = unknownCart(); expect(c.total()).toBe(2); })`,
		}
		cells[matrixKey{"expected_failures", w.surface}] = capabilityCell{
			Path:     p("throws"),
			Positive: `test("broad", () => { expect(() => f(1)).toThrow(); })`,
			Control:  `test("specific", () => { expect(() => f(1)).toThrow(RangeError); })`,
		}
		cells[matrixKey{"settlement", w.surface}] = capabilityCell{
			Path:     p("settle"),
			Positive: `test("unsettled", () => { fetch(1).then((x) => { expect(x).toBe(3); }); })`,
			Control:  `test("settled", async () => { const x = await fetch(1); expect(x).toBe(3); })`,
		}
		cells[matrixKey{"snapshots", w.surface}] = capabilityCell{
			Path:     p("snap"),
			Positive: `test("snap", () => { expect(f(1)).toMatchSnapshot(); })`,
			Control:  `test("value", () => { expect(f(1)).toBe(3); })`,
		}
		cells[matrixKey{"tolerances", w.surface}] = capabilityCell{
			Path:     p("tol"),
			Positive: `import { expect } from "chai"; test("near", () => { expect(f(1)).to.be.closeTo(3, 0.1); })`,
			Control:  `import { expect } from "chai"; test("exact", () => { expect(f(1)).to.equal(3); })`,
		}
		cells[matrixKey{"nullable_lookups", w.surface}] = capabilityCell{
			Path:     p("lookup"),
			Positive: `test("lookup", () => { const a = root.querySelector("a"); expect(a).toBe("ok"); })`,
			Control:  `test("lookup", () => { const a = root.find("a"); expect(a).toBe("ok"); })`,
		}
		cells[matrixKey{"target_patching", w.surface}] = capabilityCell{
			Support:  map[string]string{"shop." + w.ext: `export function price(x) { return x * 2; }`},
			Path:     p("patch"),
			Positive: `import * as shop from "./shop"; test("patch", () => { vi.spyOn(shop, "price"); expect(shop.price(5)).toBe(10); })`,
			Control:  `import * as shop from "./shop"; test("plain", () => { expect(shop.price(5)).toBe(10); })`,
		}
	}

	// Paired fixtures for receiver_methods across all non-web surfaces.
	cells[matrixKey{"receiver_methods", "go"}] = capabilityCell{
		Support:  map[string]string{"cart.go": "package shop\ntype Cart struct{}\nfunc (c *Cart) Total() int { return 2 }\n"},
		Path:     "cart_test.go",
		Positive: "package shop\nimport \"testing\"\nfunc TestCart(t *testing.T) { var c Cart; if c.Total() != 2 { t.Fatal(\"bad\") } }\n",
		Control:  "package shop\nimport \"testing\"\nfunc TestCart(t *testing.T) { c := unknownCart(); if c.Total() != 2 { t.Fatal(\"bad\") } }\n",
	}
	cells[matrixKey{"receiver_methods", "py"}] = capabilityCell{
		Support:  map[string]string{"cart.py": "class Cart:\n    def total(self):\n        return 2\n"},
		Path:     "test_cart.py",
		Positive: "from cart import Cart\ndef test_cart():\n    c = Cart()\n    assert c.total() == 2\n",
		Control:  "def test_cart():\n    c = unknown_cart()\n    assert c.total() == 2\n",
	}
	cells[matrixKey{"receiver_methods", "rs"}] = capabilityCell{
		Path:     "src/lib.rs",
		Positive: "pub struct Cart {}\nimpl Cart { pub fn new() -> Self { Cart {} } pub fn total(&self) -> i32 { 2 } }\n#[test] fn total() { let c = Cart::new(); assert_eq!(c.total(), 2); }\n",
		Control:  "#[test] fn total() { let c = unknown_cart(); assert_eq!(c.total(), 2); }\n",
	}
	cells[matrixKey{"receiver_methods", "java"}] = capabilityCell{
		Support:  map[string]string{"src/main/java/shop/Cart.java": "package shop;\npublic class Cart { public int total() { return 2; } }\n"},
		Path:     "src/test/java/shop/CartTest.java",
		Positive: "package shop;\nimport org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass CartTest { @Test void total() { Cart c = new Cart(); assertEquals(2, c.total()); } }\n",
		Control:  "package shop;\nimport org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass CartTest { @Test void total() { var c = unknownCart(); assertEquals(2, c.total()); } }\n",
	}
	cells[matrixKey{"receiver_methods", "kt"}] = capabilityCell{
		Support:  map[string]string{"src/main/kotlin/Cart.kt": "package shop\nclass Cart { fun total(): Int = 2 }\n"},
		Path:     "src/test/kotlin/CartTest.kt",
		Positive: "package shop\nimport kotlin.test.*\nclass CartTest { @Test fun total() { val c = Cart(); assertEquals(2, c.total()) } }\n",
		Control:  "package shop\nimport kotlin.test.*\nclass CartTest { @Test fun total() { val c = unknownCart(); assertEquals(2, c.total()) } }\n",
	}
	cells[matrixKey{"receiver_methods", "cs"}] = capabilityCell{
		Support:  map[string]string{"Shop/Cart.cs": "namespace Shop { public class Cart { public int Total() => 2; } }\n"},
		Path:     "Shop.Tests/CartTests.cs",
		Positive: "using Xunit;\nusing Shop;\nnamespace Shop.Tests { public class CartTests { [Fact] public void Total() { var c = new Cart(); Assert.Equal(2, c.Total()); } } }\n",
		Control:  "using Xunit;\nnamespace Shop.Tests { public class CartTests { [Fact] public void Total() { var c = UnknownCart(); Assert.Equal(2, c.Total()); } } }\n",
	}
	cells[matrixKey{"receiver_methods", "rb"}] = capabilityCell{
		Support:  map[string]string{"lib/cart.rb": "class Cart\n  def total; 2; end\nend\n"},
		Path:     "spec/cart_spec.rb",
		Positive: "require 'cart'\nRSpec.describe Cart do\n  it 'total' do\n    c = Cart.new\n    expect(c.total).to eq 2\n  end\nend\n",
		Control:  "RSpec.describe 'Cart' do\n  it 'total' do\n    c = unknown_cart\n    expect(c.total).to eq 2\n  end\nend\n",
	}
	cells[matrixKey{"receiver_methods", "php"}] = capabilityCell{
		Support:  map[string]string{"src/Cart.php": "<?php\nnamespace Shop;\nclass Cart { public function total(): int { return 2; } }\n"},
		Path:     "tests/CartTest.php",
		Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nuse Shop\\Cart;\nclass CartTest extends TestCase { public function testTotal(): void { $c = new Cart(); $this->assertSame(2, $c->total()); } }\n",
		Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass CartTest extends TestCase { public function testTotal(): void { $c = unknownCart(); $this->assertSame(2, $c->total()); } }\n",
	}
	cells[matrixKey{"receiver_methods", "swift"}] = capabilityCell{
		Support:  map[string]string{"Sources/Shop/Cart.swift": "public final class Cart { public init() {} public func total() -> Int { return 2 } }\n"},
		Path:     "Tests/ShopTests/CartTests.swift",
		Positive: "import XCTest\n@testable import Shop\nfinal class CartTests: XCTestCase { func testTotal() { let c = Cart(); XCTAssertEqual(c.total(), 2) } }\n",
		Control:  "import XCTest\nfinal class CartTests: XCTestCase { func testTotal() { let c = unknownCart(); XCTAssertEqual(c.total(), 2) } }\n",
	}
	cells[matrixKey{"receiver_methods", "cpp"}] = capabilityCell{
		Support:  map[string]string{"cart.h": "struct Cart { int total() const { return 2; } };\n"},
		Path:     "cart_test.cc",
		Positive: "#include <gtest/gtest.h>\n#include \"cart.h\"\nTEST(Cart, Total) { Cart c; EXPECT_EQ(c.total(), 2); }\n",
		Control:  "#include <gtest/gtest.h>\nTEST(Cart, Total) { auto c = unknownCart(); EXPECT_EQ(c.total(), 2); }\n",
	}

	// Paired fixtures for baseline-supported derived capabilities on non-web surfaces.
	cells[matrixKey{"expected_failures", "py"}] = capabilityCell{
		Path:     "test_throws.py",
		Positive: "import pytest\ndef test_broad():\n    with pytest.raises(Exception):\n        f(1)\n",
		Control:  "import pytest\ndef test_specific():\n    with pytest.raises(ValueError):\n        f(1)\n",
	}
	cells[matrixKey{"settlement", "go"}] = capabilityCell{
		Path:     "settle_test.go",
		Positive: "package p\nimport \"testing\"\nfunc TestUnsettled(t *testing.T) {\n\tgo func() {\n\t\tif f(1) != 3 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n}\n",
		Control:  "package p\nimport \"testing\"\nfunc TestSettled(t *testing.T) {\n\tif f(1) != 3 {\n\t\tt.Errorf(\"bad\")\n\t}\n}\n",
	}
	cells[matrixKey{"tolerances", "py"}] = capabilityCell{
		Path:     "test_tol.py",
		Positive: "from numpy.testing import assert_allclose\ndef test_near():\n    assert_allclose(f(1), 3.0)\n",
		Control:  "def test_exact():\n    assert f(1) == 3.0\n",
	}
	cells[matrixKey{"tolerances", "php"}] = capabilityCell{
		Path:     "TolTest.php",
		Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass TolTest extends TestCase {\n  public function testNear() {\n    $this->assertEqualsWithDelta(3.0, f(1), 0.1);\n  }\n}\n",
		Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass TolTest extends TestCase {\n  public function testExact() {\n    $this->assertEquals(3.0, f(1));\n  }\n}\n",
	}
	cells[matrixKey{"tolerances", "cpp"}] = capabilityCell{
		Path:     "tol_test.cc",
		Positive: "#include <gtest/gtest.h>\nTEST(TolSuite, Near) { EXPECT_NEAR(f(1), 3.0, 0.1); }\n",
		Control:  "#include <gtest/gtest.h>\nTEST(TolSuite, Exact) { EXPECT_EQ(f(1), 3); }\n",
	}
	cells[matrixKey{"tolerances", "go"}] = capabilityCell{
		Path:     "tol_test.go",
		Positive: "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestNear(t *testing.T) {\n\tassert.InDelta(t, 3.0, f(1), 0.1)\n}\n",
		Control:  "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestExact(t *testing.T) {\n\tassert.Equal(t, 3.0, f(1))\n}\n",
	}
	cells[matrixKey{"lenient_marks", "py"}] = capabilityCell{
		Path:     "test_mark.py",
		Positive: "import pytest\n@pytest.mark.xfail\ndef test_lenient():\n    assert f(1) == 3\n",
		Control:  "import pytest\n@pytest.mark.xfail(strict=True)\ndef test_strict():\n    assert f(1) == 3\n",
	}
	cells[matrixKey{"nullable_lookups", "py"}] = capabilityCell{
		Path:     "test_lookup.py",
		Positive: "def test_lookup():\n    a = store.get('k')\n    assert a == 'ok'\n",
		Control:  "def test_plain():\n    a = store.fetch('k')\n    assert a == 'ok'\n",
	}
	cells[matrixKey{"auto_member_doubles", "py"}] = capabilityCell{
		Path:     "test_auto_double.py",
		Positive: "from unittest.mock import MagicMock\ndef test_auto():\n    m = MagicMock()\n    assert m.total()\n",
		Control:  "from unittest.mock import MagicMock\ndef test_configured():\n    m = MagicMock()\n    m.total.return_value = 3\n    assert m.total() == 3\n",
	}
	cells[matrixKey{"auto_member_doubles", "rb"}] = capabilityCell{
		Path:     "auto_double_spec.rb",
		Positive: "RSpec.describe 'auto' do\n  it 'uses spy' do\n    s = spy('cart')\n    expect(s.total).to be_truthy\n  end\nend\n",
		Control:  "RSpec.describe 'auto' do\n  it 'uses real' do\n    expect(f(1)).to eq(3)\n  end\nend\n",
	}
	cells[matrixKey{"target_patching", "py"}] = capabilityCell{
		Support:  map[string]string{"shop.py": "def price(x):\n    return x * 2\n"},
		Path:     "test_patch.py",
		Positive: "from unittest.mock import patch\nimport shop\ndef test_patched():\n    with patch('shop.price', return_value=10):\n        assert shop.price(5) == 10\n",
		Control:  "import shop\ndef test_plain():\n    assert shop.price(5) == 10\n",
	}
	cells[matrixKey{"reversible_projections", "go"}] = capabilityCell{
		Path:     "rev_test.go",
		Positive: "package p\nimport \"testing\"\nfunc TestRev(t *testing.T) {\n\tx := \"a\"\n\tif x != string([]byte(x)) { t.Fatal() }\n}\n",
		Control:  "package p\nimport \"testing\"\nfunc TestRev(t *testing.T) {\n\tx := \"a\"\n\tif x != \"a\" { t.Fatal() }\n}\n",
	}
	cells[matrixKey{"reversible_projections", "py"}] = capabilityCell{
		Path:     "test_rev.py",
		Positive: "def test_rev():\n    x = 'a'\n    assert x == x.encode().decode()\n",
		Control:  "def test_rev():\n    x = 'a'\n    assert x == 'a'\n",
	}
	cells[matrixKey{"universal_quantifiers", "go"}] = capabilityCell{
		Path:     "quant_test.go",
		Positive: "package p\nimport (\n\t\"slices\"\n\t\"testing\"\n)\nfunc TestAll(t *testing.T) {\n\trows := fetch()\n\tif slices.ContainsFunc(rows, func(x int) bool { return x <= 0 }) { t.Fatal() }\n}\n",
		Control:  "package p\nimport \"testing\"\nfunc TestAll(t *testing.T) {\n\tif f(1) != 3 { t.Fatal() }\n}\n",
	}
	cells[matrixKey{"universal_quantifiers", "py"}] = capabilityCell{
		Path:     "test_quant.py",
		Positive: "def test_all():\n    rows = fetch()\n    assert all(x > 0 for x in rows)\n",
		Control:  "def test_all():\n    assert f(1) == 3\n",
	}
	cells[matrixKey{"universal_quantifiers", "rs"}] = capabilityCell{
		Path:     "quant.rs",
		Positive: "#[test]\nfn check_all() {\n    let rows = fetch();\n    assert!(rows.iter().all(|x| *x > 0));\n}\n",
		Control:  "#[test]\nfn check_all() {\n    assert_eq!(f(1), 3);\n}\n",
	}
	cells[matrixKey{"membership_probes", "go"}] = capabilityCell{
		Support:  map[string]string{"prod.go": "package p\nvar ids = map[string]bool{\"a\": true, \"b\": true}\nfunc selected(k string) bool {\n\t_, ok := ids[k]\n\treturn ok\n}\n"},
		Path:     "probe_test.go",
		Positive: "package p\nimport \"testing\"\nfunc TestProbe(t *testing.T) {\n\tfor k := range ids {\n\t\tif !selected(k) { t.Fatal() }\n\t}\n}\n",
		Control:  "package p\nimport \"testing\"\nfunc TestProbe(t *testing.T) {\n\tif f(1) != 3 { t.Fatal() }\n}\n",
	}
	cells[matrixKey{"membership_probes", "py"}] = capabilityCell{
		Support:  map[string]string{"registry.py": "IDS = [2, 3]\ndef selected(n):\n    return n in IDS\n"},
		Path:     "test_probe.py",
		Positive: "from registry import IDS, selected\ndef test_probe():\n    for k in IDS:\n        assert selected(k)\n",
		Control:  "def test_probe():\n    assert f(1) == 3\n",
	}
	cells[matrixKey{"membership_probes", "rs"}] = capabilityCell{
		Path:     "probe.rs",
		Positive: "const IDS: [i32; 2] = [2, 3];\nfn selected(n: i32) -> bool { IDS.contains(&n) }\n#[test]\nfn probe() {\n    for k in IDS {\n        assert!(selected(k));\n    }\n}\n",
		Control:  "#[test]\nfn probe() {\n    assert_eq!(f(1), 3);\n}\n",
	}
	cells[matrixKey{"text_boundaries", "go"}] = capabilityCell{
		Path:     "bound_test.go",
		Positive: "package p\nimport (\n\t\"strings\"\n\t\"testing\"\n)\nfunc TestBound(t *testing.T) {\n\tif !strings.HasPrefix(f(\"a\"), \"a\") { t.Fatal() }\n}\n",
		Control:  "package p\nimport \"testing\"\nfunc TestBound(t *testing.T) {\n\tif f(\"a\") != \"a\" { t.Fatal() }\n}\n",
	}
	cells[matrixKey{"text_boundaries", "py"}] = capabilityCell{
		Path:     "test_bound.py",
		Positive: "def test_bound():\n    assert f('a').startswith('a')\n",
		Control:  "def test_bound():\n    assert f('a') == 'a'\n",
	}
	cells[matrixKey{"text_boundaries", "rs"}] = capabilityCell{
		Path:     "bound.rs",
		Positive: "#[test]\nfn bound() {\n    assert!(f(\"a\").starts_with(\"a\"));\n}\n",
		Control:  "#[test]\nfn bound() {\n    assert_eq!(f(\"a\"), \"a\");\n}\n",
	}
	for _, spec := range []struct{ surface, ext string }{{"js", "js"}, {"ts", "ts"}, {"tsx", "tsx"}} {
		cells[matrixKey{"universal_quantifiers", spec.surface}] = capabilityCell{
			Path:     "quant.test." + spec.ext,
			Positive: "test(\"all\", () => { const rows = fetch(); expect(rows.every(x => x > 0)).toBe(true); });\n",
			Control:  "test(\"all\", () => { expect(f(1)).toBe(3); });\n",
		}
		cells[matrixKey{"membership_probes", spec.surface}] = capabilityCell{
			Support:  map[string]string{"registry." + spec.ext: "export const ids = [\"x\", \"y\"];\nexport function member(k) { return ids.includes(k); }\n"},
			Path:     "probe.test." + spec.ext,
			Positive: "import { ids, member } from \"./registry." + spec.ext + "\";\ntest(\"probe\", () => { for (const k of ids) { expect(member(k)).toBe(true); } });\n",
			Control:  "test(\"probe\", () => { expect(f(1)).toBe(3); });\n",
		}
		cells[matrixKey{"text_boundaries", spec.surface}] = capabilityCell{
			Path:     "bound.test." + spec.ext,
			Positive: "test(\"bound\", () => { assert(f(\"a\").startsWith(\"a\")); });\n",
			Control:  "test(\"bound\", () => { expect(f(\"a\")).toBe(\"a\"); });\n",
		}
	}

	// Unsupported derived cells carry the derived reason; flipping a surface to
	// supported in a later card fails validateCapabilityMatrix until paired
	// fixtures are added above.
	for _, s := range Surfaces() {
		for _, c := range derivedCapabilities {
			key := matrixKey{c.ID, s.Name}
			if _, exists := cells[key]; !exists {
				st := s.Capabilities[c.ID]
				if !st.Supported {
					cells[key] = capabilityCell{Unsupported: st.Reason}
				}
			}
		}
	}
	return cells
}

func validateCapabilityMatrix(caps []CapabilityInfo, surfaces []SurfaceInfo, cells map[matrixKey]capabilityCell) error {
	capSet := make(map[string]bool, len(caps))
	for _, c := range caps {
		capSet[c.ID] = true
	}
	surfaceSet := make(map[string]bool, len(surfaces))
	for _, s := range surfaces {
		surfaceSet[s.Name] = true
	}

	for _, c := range caps {
		for _, s := range surfaces {
			key := matrixKey{c.ID, s.Name}
			cell, ok := cells[key]
			if !ok {
				return fmt.Errorf("capability matrix missing cell (%q, %q)", c.ID, s.Name)
			}
			st, hasStatus := s.Capabilities[c.ID]
			if !hasStatus {
				return fmt.Errorf("surface %q missing registered status for capability %q", s.Name, c.ID)
			}
			if st.Supported {
				if cell.Unsupported != "" {
					return fmt.Errorf("cell (%q, %q) is marked unsupported, but adapter declares it supported", c.ID, s.Name)
				}
				if cell.Path == "" || cell.Positive == "" || cell.Control == "" {
					return fmt.Errorf("supported cell (%q, %q) must provide Path, Positive, and Control fixtures", c.ID, s.Name)
				}
			} else {
				if strings.TrimSpace(cell.Unsupported) == "" {
					return fmt.Errorf("unsupported cell (%q, %q) has no reason", c.ID, s.Name)
				}
				if cell.Unsupported != st.Reason {
					return fmt.Errorf("unsupported cell (%q, %q) reason %q does not match adapter reason %q", c.ID, s.Name, cell.Unsupported, st.Reason)
				}
				if cell.Positive != "" || cell.Control != "" {
					return fmt.Errorf("unsupported cell (%q, %q) must not provide positive/control fixtures", c.ID, s.Name)
				}
			}
		}
	}

	for key := range cells {
		if !capSet[key.capability] {
			return fmt.Errorf("capability matrix contains unknown capability %q", key.capability)
		}
		if !surfaceSet[key.surface] {
			return fmt.Errorf("capability matrix contains unknown surface %q", key.surface)
		}
	}
	return nil
}

func TestCapabilityMatrixFixtures(t *testing.T) {
	caps := Capabilities()
	surfaces := Surfaces()
	cells := buildCapabilityMatrixFixtures()

	if err := validateCapabilityMatrix(caps, surfaces, cells); err != nil {
		t.Fatal(err)
	}

	for _, c := range caps {
		for _, s := range surfaces {
			cell := cells[matrixKey{c.ID, s.Name}]
			if cell.Unsupported != "" {
				continue
			}
			verify := cell.Verify
			if verify == nil {
				verify = defaultCapabilityVerifier[c.ID]
			}
			if verify == nil {
				t.Fatalf("no verifier for capability %q", c.ID)
			}
			t.Run(c.ID+"/"+s.Name, func(t *testing.T) {
				pos := runMatrixFixture(t, cell.Path, cell.Positive, cell.Support)
				if !verify(pos) {
					t.Errorf("positive fixture for (%s, %s) did not satisfy capability verifier (tests=%d)", c.ID, s.Name, len(pos))
				}
				ctrl := runMatrixFixture(t, cell.Path, cell.Control, cell.Support)
				if verify(ctrl) {
					t.Errorf("control fixture for (%s, %s) unexpectedly satisfied capability verifier (tests=%d)", c.ID, s.Name, len(ctrl))
				}
			})
		}
	}
}

func TestCapabilityMatrixMissingCellRejected(t *testing.T) {
	caps := append(Capabilities(), CapabilityInfo{ID: "synthetic_cap", Name: "Synthetic"})
	surfaces := Surfaces()
	for i := range surfaces {
		surfaces[i].Capabilities = maps.Clone(surfaces[i].Capabilities)
		surfaces[i].Capabilities["synthetic_cap"] = supportedCapability()
	}
	cells := buildCapabilityMatrixFixtures()

	err := validateCapabilityMatrix(caps, surfaces, cells)
	if err == nil {
		t.Fatal("expected error for missing cell, got nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, "synthetic_cap") || !strings.Contains(msg, surfaces[0].Name) {
		t.Errorf("error %q must name missing capability %q and surface %q", msg, "synthetic_cap", surfaces[0].Name)
	}
}

func TestCapabilityMatrixUnsupportedWithoutReasonRejected(t *testing.T) {
	caps := Capabilities()
	surfaces := Surfaces()
	cells := buildCapabilityMatrixFixtures()

	// Clear the reason on an existing unsupported cell.
	cells[matrixKey{"interactions", "go"}] = capabilityCell{Unsupported: "   "}

	err := validateCapabilityMatrix(caps, surfaces, cells)
	if err == nil {
		t.Fatal("expected error for unsupported cell with no reason, got nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, "interactions") || !strings.Contains(msg, "go") || !strings.Contains(msg, "reason") {
		t.Errorf("error %q must name cell (interactions, go) and missing reason", msg)
	}
}

type frameworkKey struct {
	surface   string
	framework string
}

type frameworkFixture struct {
	Path   string
	Source string
	Verify func(tests []*Test) bool
}

func webFrameworkFixtures(surface, ext string) map[frameworkKey]frameworkFixture {
	p := func(stem string) string { return stem + ".test." + ext }
	return map[frameworkKey]frameworkFixture{
		{surface, "chai-assert"}: {
			Path:   p("fw_chai_assert"),
			Source: `import { assert } from "chai"; test("x", () => { assert.equal(f(1), 3) })`,
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{surface, "chai-expect"}: {
			Path:   p("fw_chai_expect"),
			Source: `import { expect } from "chai"; test("x", () => { expect(f(1)).to.equal(3) })`,
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{surface, "console"}: {
			Path:   p("fw_console"),
			Source: `test("x", () => { const v = f(1); console.log(v) })`,
			Verify: func(tests []*Test) bool {
				return len(tests) == 1 && len(tests[0].Checks) == 0 && len(tests[0].Unknowns) == 0
			},
		},
		{surface, "expect"}: {
			Path:   p("fw_expect"),
			Source: `test("x", () => { expect(f(1)).toBe(3) })`,
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{surface, "expect-type"}: {
			Path:   p("fw_expect_type"),
			Source: `import { expectTypeOf } from "vitest"; test("x", () => { expectTypeOf(f(1)).toBeNumber() })`,
			Verify: func(tests []*Test) bool {
				return len(tests) == 1 && len(tests[0].Checks) == 1 && tests[0].Checks[0].Kind == "type" && len(tests[0].Unknowns) == 0
			},
		},
		{surface, "node-assert"}: {
			Path:   p("fw_assert"),
			Source: `test("x", () => { assert.strictEqual(f(1), 3) })`,
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{surface, "tape"}: {
			Path:   p("fw_tape"),
			Source: `import test from "tape"; test("x", (t) => { t.equal(f(1), 3); t.end() })`,
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "tape"
			},
		},
		{surface, "testing-library"}: {
			Path:   p("fw_tl"),
			Source: `import { render } from "@testing-library/react"; test("x", () => { const v = render(f(1)); expect(v).toBeTruthy() })`,
			Verify: func(tests []*Test) bool {
				return len(tests) == 1 && len(tests[0].Checks) > 0
			},
		},
		{surface, "unittest-mock"}: {
			Path:   p("fw_mock"),
			Source: `test("x", () => { m.assert_called_once() })`,
			Verify: func(tests []*Test) bool { return hasInteractionCheck(tests) },
		},
		{surface, "web-runners"}: {
			Path:   p("fw_runner"),
			Source: `import { test } from "vitest"; test("x", () => { expect(f(1)).toBe(3) })`,
			Verify: func(tests []*Test) bool {
				return len(tests) == 1 && tests[0].Framework == "vitest"
			},
		},
	}
}

func buildFrameworkFixtures() map[frameworkKey]frameworkFixture {
	out := map[frameworkKey]frameworkFixture{
		{"go", "go-testing"}: {
			Path:   "fw_testing_test.go",
			Source: "package p\nimport \"testing\"\nfunc TestX(t *testing.T) { t.Skip() }\n",
			Verify: func(tests []*Test) bool { return len(tests) == 1 && tests[0].Skipped },
		},
		{"go", "testify"}: {
			Path:   "fw_testify_test.go",
			Source: "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestX(t *testing.T) { assert.Equal(t, 3, f(1)) }\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{"go", "testify-suite"}: {
			Path:   "fw_suite_test.go",
			Source: "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/suite\"\n)\nvar _ = suite.Suite{}\nfunc TestX(t *testing.T) { if f(1) != 3 { t.Fatal() } }\n",
			Verify: func(tests []*Test) bool {
				return len(tests) == 1 && tests[0].Framework == "testify"
			},
		},
		{"py", "numpy"}: {
			Path:   "test_fw_numpy.py",
			Source: "import numpy as np\n\ndef test_x():\n    np.testing.assert_equal(f(1), 3)\n",
			Verify: func(tests []*Test) bool {
				return len(tests) == 1 && len(tests[0].Checks) == 1 && tests[0].Checks[0].Kind == "numpy_equal"
			},
		},
		{"py", "numpy-testing"}: {
			Path:   "test_fw_numpy_testing.py",
			Source: "from numpy.testing import assert_equal\n\ndef test_x():\n    assert_equal(f(1), 3)\n",
			Verify: func(tests []*Test) bool {
				return len(tests) == 1 && len(tests[0].Checks) == 1 && tests[0].Checks[0].Kind == "numpy_equal"
			},
		},
		{"py", "pytest"}: {
			Path:   "test_fw_pytest.py",
			Source: "import pytest\n\ndef test_x():\n    pytest.skip()\n",
			Verify: func(tests []*Test) bool { return len(tests) == 1 && tests[0].Skipped },
		},
		{"py", "pytest-fixtures"}: {
			Path:   "test_fw_pytest_fixtures.py",
			Source: "def test_x(monkeypatch):\n    with monkeypatch.context():\n        assert f(1) == 3\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") && len(tests[0].Unknowns) == 0 },
		},
		{"py", "python-builtins"}: {
			Path:   "test_fw_python_builtins.py",
			Source: "def test_x():\n    with open('a'):\n        assert f(1) == 3\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") && len(tests[0].Unknowns) == 0 },
		},
		{"py", "python-mock-patch"}: {
			Path:   "test_fw_python_mock_patch.py",
			Source: "from unittest.mock import patch\n\ndef test_x():\n    with patch('m.g'):\n        assert f(1) == 3\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") && len(tests[0].Unknowns) == 0 },
		},
		{"py", "python-tempfile"}: {
			Path:   "test_fw_python_tempfile.py",
			Source: "import tempfile\n\ndef test_x():\n    with tempfile.TemporaryDirectory():\n        assert f(1) == 3\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") && len(tests[0].Unknowns) == 0 },
		},
		{"py", "python-warnings"}: {
			Path:   "test_fw_python_warnings.py",
			Source: "import warnings\n\ndef test_x():\n    with warnings.catch_warnings():\n        assert f(1) == 3\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") && len(tests[0].Unknowns) == 0 },
		},
		{"py", "unittest"}: {
			Path:   "test_fw_unittest.py",
			Source: "def test_x(self):\n    self.assertEqual(f(1), 3)\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{"py", "unittest-mock"}: {
			Path:   "test_fw_mock.py",
			Source: "def test_x():\n    m.assert_called_once()\n",
			Verify: func(tests []*Test) bool { return hasInteractionCheck(tests) },
		},
		{"rs", "assert-matches"}: {
			Path:   "fw_assert_matches.rs",
			Source: "use assert_matches::assert_matches;\n#[test]\nfn x() { assert_matches!(f(1), Ok(_)); }\n",
			Verify: func(tests []*Test) bool {
				return len(tests) == 1 && len(tests[0].Checks) == 1 && tests[0].Checks[0].Kind == "variant"
			},
		},
		{"rs", "pretty-assertions"}: {
			Path:   "fw_pretty_assertions.rs",
			Source: "use pretty_assertions::assert_eq;\n#[test]\nfn x() { assert_eq!(f(1), 3); }\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{"rs", "rust-assert"}: {
			Path:   "fw_assert.rs",
			Source: "#[test]\nfn x() { assert_eq!(f(1), 3); }\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{"rs", "similar-asserts"}: {
			Path:   "fw_similar_asserts.rs",
			Source: "use similar_asserts::assert_eq;\n#[test]\nfn x() { assert_eq!(f(1), 3); }\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{"rs", "unittest-mock"}: {
			Path:   "fw_mock.rs",
			Source: "#[test]\nfn x() { m.assert_called_once(); }\n",
			Verify: func(tests []*Test) bool { return hasInteractionCheck(tests) },
		},
		{"java", "junit4"}: {
			Path:   "FwJUnit4Test.java",
			Source: "import org.junit.Test;\nimport static org.junit.Assert.assertEquals;\npublic class FwJUnit4Test {\n  @Test public void x() { assertEquals(3, f(1)); }\n}\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "junit4"
			},
		},
		{"java", "junit5"}: {
			Path:   "FwJUnit5Test.java",
			Source: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass FwJUnit5Test {\n  @Test void x() { assertEquals(3, f(1)); }\n}\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "junit5"
			},
		},
		{"java", "testng"}: {
			Path:   "FwTestNGTest.java",
			Source: "import org.testng.annotations.Test;\nimport static org.testng.Assert.assertEquals;\npublic class FwTestNGTest {\n  @Test public void x() { assertEquals(f(1), 3); }\n}\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "testng"
			},
		},
		{"java", "assertj"}: {
			Path:   "FwAssertJTest.java",
			Source: "import org.junit.jupiter.api.Test;\nimport static org.assertj.core.api.Assertions.assertThat;\nclass FwAssertJTest {\n  @Test void x() { assertThat(f(1)).isEqualTo(3); }\n}\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{"java", "truth"}: {
			Path:   "FwTruthTest.java",
			Source: "import org.junit.jupiter.api.Test;\nimport static com.google.common.truth.Truth.assertThat;\nclass FwTruthTest {\n  @Test void x() { assertThat(f(1)).isEqualTo(3); }\n}\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{"java", "hamcrest"}: {
			Path:   "FwHamcrestTest.java",
			Source: "import org.junit.jupiter.api.Test;\nimport static org.hamcrest.MatcherAssert.assertThat;\nimport static org.hamcrest.Matchers.is;\nclass FwHamcrestTest {\n  @Test void x() { assertThat(f(1), is(3)); }\n}\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{"java", "mockito"}: {
			Path:   "FwMockitoTest.java",
			Source: "import org.junit.jupiter.api.Test;\nimport static org.mockito.Mockito.verify;\nclass FwMockitoTest {\n  @Test void x() { verify(m).run(); }\n}\n",
			Verify: func(tests []*Test) bool { return hasInteractionCheck(tests) },
		},
		{"kt", "junit4"}: {
			Path:   "FwJUnit4Test.kt",
			Source: "import org.junit.Test\nimport org.junit.Assert.assertEquals\nclass FwJUnit4Test {\n  @Test fun x() { assertEquals(3, f(1)) }\n}\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "junit4"
			},
		},
		{"kt", "junit5"}: {
			Path:   "FwJUnit5Test.kt",
			Source: "import org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass FwJUnit5Test {\n  @Test fun x() { assertEquals(3, f(1)) }\n}\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "junit5"
			},
		},
		{"kt", "kotlin-test"}: {
			Path:   "FwKotlinTest.kt",
			Source: "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass FwKotlinTest {\n  @Test fun x() { assertEquals(3, f(1)) }\n}\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "kotlin-test"
			},
		},
		{"kt", "kotest"}: {
			Path:   "FwKotestSpec.kt",
			Source: "import io.kotest.core.spec.style.StringSpec\nimport io.kotest.matchers.shouldBe\nclass FwKotestSpec : StringSpec({\n  \"x\" { f(1) shouldBe 3 }\n})\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "kotest"
			},
		},
		{"kt", "assertj"}: {
			Path:   "FwAssertJTest.kt",
			Source: "import org.junit.jupiter.api.Test\nimport org.assertj.core.api.Assertions.assertThat\nclass FwAssertJTest {\n  @Test fun x() { assertThat(f(1)).isEqualTo(3) }\n}\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{"kt", "truth"}: {
			Path:   "FwTruthTest.kt",
			Source: "import org.junit.jupiter.api.Test\nimport com.google.common.truth.Truth.assertThat\nclass FwTruthTest {\n  @Test fun x() { assertThat(f(1)).isEqualTo(3) }\n}\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{"kt", "hamcrest"}: {
			Path:   "FwHamcrestTest.kt",
			Source: "import org.junit.jupiter.api.Test\nimport org.hamcrest.MatcherAssert.assertThat\nimport org.hamcrest.Matchers.equalTo\nclass FwHamcrestTest {\n  @Test fun x() { assertThat(f(1), equalTo(3)) }\n}\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{"kt", "mockito"}: {
			Path:   "FwMockitoTest.kt",
			Source: "import org.junit.jupiter.api.Test\nimport org.mockito.Mockito.verify\nclass FwMockitoTest {\n  @Test fun x() { verify(m).run() }\n}\n",
			Verify: func(tests []*Test) bool { return hasInteractionCheck(tests) },
		},
		{"cs", "xunit"}: {
			Path:   "FwXunitTests.cs",
			Source: "using Xunit;\npublic class FwXunitTests {\n  [Fact] public void X() { Assert.Equal(3, f(1)); }\n}\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "xunit"
			},
		},
		{"cs", "nunit"}: {
			Path:   "FwNUnitTests.cs",
			Source: "using NUnit.Framework;\npublic class FwNUnitTests {\n  [Test] public void X() { Assert.That(f(1), Is.EqualTo(3)); }\n}\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "nunit"
			},
		},
		{"cs", "mstest"}: {
			Path:   "FwMSTestTests.cs",
			Source: "using Microsoft.VisualStudio.TestTools.UnitTesting;\npublic class FwMSTestTests {\n  [TestMethod] public void X() { Assert.AreEqual(3, f(1)); }\n}\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "mstest"
			},
		},
		{"cs", "shouldly"}: {
			Path:   "FwShouldlyTests.cs",
			Source: "using Xunit;\nusing Shouldly;\npublic class FwShouldlyTests {\n  [Fact] public void X() { f(1).ShouldBe(3); }\n}\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{"cs", "fluentassertions"}: {
			Path:   "FwFluentTests.cs",
			Source: "using Xunit;\nusing FluentAssertions;\npublic class FwFluentTests {\n  [Fact] public void X() { f(1).Should().Be(3); }\n}\n",
			Verify: func(tests []*Test) bool { return hasEqualCallLiteral(tests, "f", "3") },
		},
		{"cs", "moq"}: {
			Path:   "FwMoqTests.cs",
			Source: "using Xunit;\nusing Moq;\npublic class FwMoqTests {\n  [Fact] public void X() { m.Verify(x => x.Run()); }\n}\n",
			Verify: func(tests []*Test) bool { return hasInteractionCheck(tests) },
		},
		{"rb", "rspec"}: {
			Path:   "fw_rspec_spec.rb",
			Source: "require 'rspec'\nRSpec.describe 'x' do\n  it 'checks' do\n    expect(f(1)).to eq(3)\n  end\nend\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "rspec"
			},
		},
		{"rb", "minitest"}: {
			Path:   "fw_minitest_test.rb",
			Source: "require 'minitest/autorun'\nclass FwMinitestTest < Minitest::Test\n  def test_x\n    assert_equal 3, f(1)\n  end\nend\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "minitest"
			},
		},
		{"rb", "minitest-spec"}: {
			Path:   "fw_minitest_spec.rb",
			Source: "require 'minitest/spec'\ndescribe 'x' do\n  it 'checks' do\n    _(f(1)).must_equal 3\n  end\nend\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "minitest-spec"
			},
		},
		{"php", "phpunit"}: {
			Path:   "FwPHPUnitTest.php",
			Source: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass FwPHPUnitTest extends TestCase {\n  public function testX(): void { $this->assertEquals(3, f(1)); }\n}\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "phpunit"
			},
		},
		{"php", "pest"}: {
			Path:   "tests/FwPestTest.php",
			Source: "<?php\ntest('x', function (): void {\n  expect(f(1))->toEqual(3);\n});\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "pest"
			},
		},
		{"swift", "xctest"}: {
			Path:   "FwXCTestTests.swift",
			Source: "import XCTest\nfinal class FwXCTestTests: XCTestCase {\n  func testX() { XCTAssertEqual(f(1), 3) }\n}\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "xctest"
			},
		},
		{"swift", "swift-testing"}: {
			Path:   "FwSwiftTestingTests.swift",
			Source: "import Testing\n@Test func x() { #expect(f(1) == 3) }\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "swift-testing"
			},
		},
		{"cpp", "gtest"}: {
			Path:   "fw_gtest_test.cc",
			Source: "#include <gtest/gtest.h>\nTEST(Suite, X) { EXPECT_EQ(f(1), 3); }\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "gtest"
			},
		},
		{"cpp", "gmock"}: {
			Path:   "fw_gmock_test.cc",
			Source: "#include <gmock/gmock.h>\nTEST(Suite, X) { EXPECT_CALL(m, Run(1)).Times(1); }\n",
			Verify: func(tests []*Test) bool {
				return hasInteractionCheck(tests) && tests[0].Framework == "gmock"
			},
		},
		{"cpp", "catch2"}: {
			Path:   "fw_catch2_test.cpp",
			Source: "#include <catch2/catch_test_macros.hpp>\nTEST_CASE(\"x\") { REQUIRE(f(1) == 3); }\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "catch2"
			},
		},
		{"cpp", "doctest"}: {
			Path:   "fw_doctest_test.cpp",
			Source: "#include <doctest/doctest.h>\nTEST_CASE(\"x\") { CHECK(f(1) == 3); }\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3") && tests[0].Framework == "doctest"
			},
		},
	}
	for _, w := range []struct{ surface, ext string }{
		{"js", "js"},
		{"ts", "ts"},
		{"tsx", "tsx"},
	} {
		maps.Copy(out, webFrameworkFixtures(w.surface, w.ext))
	}
	return out
}

func validateFrameworkCoverage(surfaces []SurfaceInfo, conventions *fw.Set, fixtures map[frameworkKey]frameworkFixture) error {
	for _, s := range surfaces {
		for _, name := range conventions.Frameworks(s.Name) {
			if _, ok := fixtures[frameworkKey{s.Name, name}]; !ok {
				return fmt.Errorf("claimed framework (%q, %q) has no fixture exercising it", s.Name, name)
			}
		}
	}
	return nil
}

func TestCapabilityMatrixFrameworksExercised(t *testing.T) {
	surfaces := Surfaces()
	conventions := fw.Builtin()
	fixtures := buildFrameworkFixtures()

	if err := validateFrameworkCoverage(surfaces, conventions, fixtures); err != nil {
		t.Fatal(err)
	}

	for _, s := range surfaces {
		for _, name := range conventions.Frameworks(s.Name) {
			fx := fixtures[frameworkKey{s.Name, name}]
			t.Run(s.Name+"/"+name, func(t *testing.T) {
				tests := runMatrixFixture(t, fx.Path, fx.Source, nil)
				if !fx.Verify(tests) {
					t.Errorf("framework fixture (%s, %s) failed verification (tests=%d)", s.Name, name, len(tests))
				}
			})
		}
	}

	// Countercase: removing any fixture for a claimed framework fails validation.
	incomplete := maps.Clone(fixtures)
	delete(incomplete, frameworkKey{"go", "testify"})
	err := validateFrameworkCoverage(surfaces, conventions, incomplete)
	if err == nil {
		t.Fatal("expected error for unexercised claimed framework, got nil")
	}
	if !strings.Contains(err.Error(), "go") || !strings.Contains(err.Error(), "testify") {
		t.Errorf("error %q must name unexercised surface and framework", err.Error())
	}
}
