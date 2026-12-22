package graph

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func runMatrixFixture(t *testing.T, path, src string, support map[string]string) []*Test {
	t.Helper()
	files := make(map[string]string, len(support)+1)
	for k, v := range support {
		files[k] = v
	}
	files[path] = src
	return withTables(t, fw.Builtin(), files)
}

func validateCapabilityMatrix(caps []CapabilityInfo, surfaces []SurfaceInfo, cells map[ConformanceKey]ConformanceCell) error {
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
			key := ConformanceKey{c.ID, s.Name}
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
		if !capSet[key.Capability] {
			return fmt.Errorf("capability matrix contains unknown capability %q", key.Capability)
		}
		if !surfaceSet[key.Surface] {
			return fmt.Errorf("capability matrix contains unknown surface %q", key.Surface)
		}
	}
	return nil
}

func TestCapabilityMatrixFixtures(t *testing.T) {
	caps := Capabilities()
	surfaces := Surfaces()
	cells := ConformanceFixtures(fw.Builtin())

	if err := validateCapabilityMatrix(caps, surfaces, cells); err != nil {
		t.Fatal(err)
	}

	for _, c := range caps {
		for _, s := range surfaces {
			cell := cells[ConformanceKey{c.ID, s.Name}]
			if cell.Unsupported != "" {
				continue
			}
			verify := cell.Verify
			if verify == nil {
				verify = defaultConformanceVerifier[c.ID]
			}
			if verify == nil {
				t.Fatalf("no verifier for capability %q", c.ID)
			}
			verifyControl := cell.VerifyControl
			if verifyControl == nil {
				verifyControl = defaultConformanceControlVerifier[c.ID]
			}
			if verifyControl == nil {
				t.Fatalf("no control verifier for capability %q", c.ID)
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
				if !verifyControl(ctrl) {
					t.Errorf("control fixture for (%s, %s) failed explicit control verifier (tests=%d)", c.ID, s.Name, len(ctrl))
				}
			})
		}
	}
}

func TestConformanceDetectsDroppedRegionOrFlowEdge(t *testing.T) {
	cells := ConformanceFixtures(fw.Builtin())

	t.Run("dropping branch region flips regions_and_exits", func(t *testing.T) {
		cell := cells[ConformanceKey{"regions_and_exits", "py"}]
		tests := runMatrixFixture(t, cell.Path, cell.Positive, cell.Support)
		if !defaultConformanceVerifier["regions_and_exits"](tests) {
			t.Fatal("baseline regions_and_exits positive must pass")
		}
		var bodyOnly []*Region
		for _, r := range tests[0].Regions {
			if r.Kind == "body" {
				bodyOnly = append(bodyOnly, r)
			}
		}
		tests[0].Regions = bodyOnly
		if defaultConformanceVerifier["regions_and_exits"](tests) {
			t.Fatal("dropping non-body regions must fail regions_and_exits verifier")
		}
	})

	t.Run("dropping exit flips regions_and_exits", func(t *testing.T) {
		cell := cells[ConformanceKey{"regions_and_exits", "py"}]
		tests := runMatrixFixture(t, cell.Path, cell.Positive, cell.Support)
		if !defaultConformanceVerifier["regions_and_exits"](tests) {
			t.Fatal("baseline regions_and_exits positive must pass")
		}
		tests[0].Exits = nil
		if defaultConformanceVerifier["regions_and_exits"](tests) {
			t.Fatal("dropping exits must fail regions_and_exits verifier")
		}
	})

	t.Run("dropping Test.Flows while preserving Operands flips value_flow", func(t *testing.T) {
		cell := cells[ConformanceKey{"value_flow", "py"}]
		tests := runMatrixFixture(t, cell.Path, cell.Positive, cell.Support)
		if !defaultConformanceVerifier["value_flow"](tests) {
			t.Fatal("baseline value_flow positive must pass")
		}
		// Drop ONLY Test.Flows while keeping Checks[0].Operands intact.
		tests[0].Flows = nil
		if !hasEqualCallLiteral(tests, "g", "3") {
			t.Fatal("check operands must remain intact when mutating only Test.Flows")
		}
		if defaultConformanceVerifier["value_flow"](tests) {
			t.Fatal("dropping Test.Flows while preserving check operands must fail value_flow verifier")
		}
	})

	t.Run("unrelated unknown fails checks control verifier", func(t *testing.T) {
		cell := cells[ConformanceKey{"checks", "py"}]
		verifyCtrl := cell.VerifyControl
		if verifyCtrl == nil {
			verifyCtrl = defaultConformanceControlVerifier["checks"]
		}
		ctrl := runMatrixFixture(t, cell.Path, cell.Control, cell.Support)
		if !verifyCtrl(ctrl) {
			t.Fatal("baseline checks control must pass")
		}
		for _, u := range ctrl[0].Unknowns {
			if u.Call != nil {
				u.Call = &Operation{Name: "unrelated_helper"}
			}
		}
		if verifyCtrl(ctrl) {
			t.Fatal("unrelated unknown call must fail checks control verifier")
		}
	})
}

func TestCapabilityMatrixMissingCellRejected(t *testing.T) {
	caps := append(Capabilities(), CapabilityInfo{ID: "synthetic_cap", Name: "Synthetic"})
	surfaces := Surfaces()
	for i := range surfaces {
		surfaces[i].Capabilities = maps.Clone(surfaces[i].Capabilities)
		surfaces[i].Capabilities["synthetic_cap"] = supportedCapability()
	}
	cells := ConformanceFixtures(fw.Builtin())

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
	cells := ConformanceFixtures(fw.Builtin())

	// Clear the reason on an existing unsupported cell.
	cells[ConformanceKey{"nullable_lookups", "go"}] = ConformanceCell{Unsupported: "   "}

	err := validateCapabilityMatrix(caps, surfaces, cells)
	if err == nil {
		t.Fatal("expected error for unsupported cell with no reason, got nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, "nullable_lookups") || !strings.Contains(msg, "go") || !strings.Contains(msg, "reason") {
		t.Errorf("error %q must name cell (nullable_lookups, go) and missing reason", msg)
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
		{"rs", "quickcheck"}: {
			Path:   "fw_quickcheck.rs",
			Source: "#[quickcheck_macros::quickcheck]\nfn prop(x: i32) -> bool { f(x) > x }\n",
			Verify: func(tests []*Test) bool {
				return len(tests) == 1 && len(tests[0].Checks) == 1 && tests[0].Checks[0].Variant == "property_verdict"
			},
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
		{"go", "testify-mock"}: {
			Path:   "fw_testify_mock_test.go",
			Source: "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/mock\"\n)\ntype store struct{ mock.Mock }\nfunc TestX(t *testing.T) {\n\ts := &store{}\n\tf(s)\n\ts.AssertExpectations(t)\n}\n",
			Verify: func(tests []*Test) bool {
				return len(tests) == 1 && hasInteractionCheck(tests)
			},
		},
		{"kt", "assertk"}: {
			Path:   "FwAssertkTest.kt",
			Source: "import org.junit.jupiter.api.Test\nimport assertk.assertThat\nimport assertk.assertions.isEqualTo\nclass FwAssertkTest {\n  @Test fun x() { assertThat(f(1)).isEqualTo(3) }\n}\n",
			Verify: func(tests []*Test) bool {
				return hasEqualCallLiteral(tests, "f", "3")
			},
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

func TestConstructConformanceFailsClosed(t *testing.T) {
	conventions := fw.Builtin()
	for _, tc := range []struct {
		construct string
		sample    string
	}{
		{"truncating_loop", "py"},
		{"parameter_uses", "py"},
		{"handlers", "py"},
		{"sequence_literals", "py"},
		{"normalized_equality", "py"},
		{"typed_observations", "js"},
		{"configured_doubles", "py"},
	} {
		stBySurf, err := EvaluateConstructConformance(tc.construct, conventions)
		if err != nil {
			t.Fatalf("EvaluateConstructConformance(%q) failed: %v", tc.construct, err)
		}
		if !stBySurf[tc.sample].Supported {
			t.Errorf("%s on %s should be supported, got %+v", tc.construct, tc.sample, stBySurf[tc.sample])
		}
	}

	// Missing fixture must fail closed (error + keep surface obligation unresolved)
	// rather than silently turning into unsupported.
	cells := maps.Clone(constructConformanceCells()["truncating_loop"])
	delete(cells, "py")
	stBySurf, err := evaluateConstructCells("truncating_loop", cells, conventions)
	if err == nil {
		t.Fatal("expected error for missing construct fixture, got nil")
	}
	if !stBySurf["py"].Supported {
		t.Fatalf("missing fixture must keep obligation unresolved (Supported=true), got %+v", stBySurf["py"])
	}

	// Broken positive fixture must also fail closed rather than becoming unsupported.
	broken := maps.Clone(constructConformanceCells()["truncating_loop"])
	broken["py"] = ConformanceCell{
		Path:     "test_broken.py",
		Positive: "def test_broken():\n    assert 1 == 1\n",
		Control:  "def test_broken():\n    assert 1 == 1\n",
	}
	stBySurf, err = evaluateConstructCells("truncating_loop", broken, conventions)
	if err == nil {
		t.Fatal("expected error for broken construct fixture, got nil")
	}
	if !stBySurf["py"].Supported {
		t.Fatalf("broken fixture must keep obligation unresolved (Supported=true), got %+v", stBySurf["py"])
	}
}
