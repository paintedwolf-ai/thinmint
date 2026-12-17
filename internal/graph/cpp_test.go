package graph

import (
	"fmt"
	"strings"
	"testing"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func TestCppGoogleTestDeclarationsAndChecks(t *testing.T) {
	pos := withTables(t, fw.Builtin(), map[string]string{
		"calc_test.cc": `#include <gtest/gtest.h>
TEST(CalcSuite, Basic) {
  int v = f(1);
  EXPECT_EQ(v, 3) << "diagnostic message";
  ASSERT_TRUE(v > 0);
}
`,
	})
	if len(pos) != 1 {
		t.Fatalf("positive: got %d tests, want 1", len(pos))
	}
	if pos[0].Name != "CalcSuite.Basic" {
		t.Errorf("name = %q, want CalcSuite.Basic", pos[0].Name)
	}
	if pos[0].Framework != "gtest" {
		t.Errorf("framework = %q, want gtest", pos[0].Framework)
	}
	if len(pos[0].Checks) != 2 {
		t.Fatalf("checks = %d, want 2", len(pos[0].Checks))
	}
	if pos[0].Checks[0].Kind != "equal" || pos[0].Checks[0].Fatal {
		t.Errorf("check[0] = (%s, fatal=%v), want (equal, fatal=false)", pos[0].Checks[0].Kind, pos[0].Checks[0].Fatal)
	}
	if pos[0].Checks[1].Kind != "gt" || !pos[0].Checks[1].Fatal {
		t.Errorf("check[1] = (%s, fatal=%v), want (gt, fatal=true)", pos[0].Checks[1].Kind, pos[0].Checks[1].Fatal)
	}

	// Control: wrong/renamed header does not bind GoogleTest.
	ctrl := withTables(t, fw.Builtin(), map[string]string{
		"calc_test.cc": `#include "my_fake_gtest.h"
TEST(CalcSuite, Basic) {
  EXPECT_EQ(f(1), 3);
}
`,
	})
	if len(ctrl) != 0 {
		t.Fatalf("renamed header control: got %d tests, want 0", len(ctrl))
	}
}

func TestCppGoogleTestFixtureSetUpAndInheritedUnknown(t *testing.T) {
	pos := withTables(t, fw.Builtin(), map[string]string{
		"fixture_test.cc": `#include <gtest/gtest.h>
class BaseFixture : public ::testing::Test {
protected:
  int x;
  void SetUp() override { x = f(1); }
  void TearDown() override {}
};
class ChildFixture : public BaseFixture {};
TEST_F(ChildFixture, ReadsBaseSetup) {
  EXPECT_EQ(x, 3);
}
`,
	})
	if !hasEqualCallLiteral(pos, "f", "3") {
		t.Fatalf("expected setup value flow f(1) -> x -> EXPECT_EQ(x, 3)")
	}
	if len(pos[0].Unknowns) != 0 {
		t.Errorf("unexpected unknowns on tracked fixture: %+v", pos[0].Unknowns)
	}

	// Control: untracked external base class records inherited setup unknown.
	ctrl := withTables(t, fw.Builtin(), map[string]string{
		"fixture_test.cc": `#include <gtest/gtest.h>
class ExternalChild : public ExternalBase {
protected:
  int x;
};
TEST_F(ExternalChild, ReadsExternal) {
  EXPECT_EQ(x, 3);
}
`,
	})
	if len(ctrl) != 1 {
		t.Fatalf("got %d tests, want 1", len(ctrl))
	}
	foundInherited := false
	for _, u := range ctrl[0].Unknowns {
		if u.Reason == "inherited setup" {
			foundInherited = true
		}
	}
	if !foundInherited {
		t.Errorf("expected inherited setup unknown on untracked base, got %+v", ctrl[0].Unknowns)
	}
}

func TestCppGoogleTestParamRowsAndGeneratedStopBoundary(t *testing.T) {
	pos := withTables(t, fw.Builtin(), map[string]string{
		"param_test.cc": `#include <gtest/gtest.h>
class ParamSuite : public ::testing::TestWithParam<int> {};
TEST_P(ParamSuite, Checks) {
  EXPECT_EQ(f(1), GetParam());
}
INSTANTIATE_TEST_SUITE_P(Inst, ParamSuite, ::testing::Values(2, 4));
`,
	})
	if len(pos) != 2 || !hasEqualCallLiteral(pos, "f", "2") || !hasEqualCallLiteral(pos, "f", "4") {
		t.Fatalf("expected 2 expanded rows with literals 2 and 4, got %d tests", len(pos))
	}

	// Countercase: INSTANTIATE_TEST_SUITE_P with generated values stays unresolved.
	ctrl := withTables(t, fw.Builtin(), map[string]string{
		"param_test.cc": `#include <gtest/gtest.h>
class ParamSuite : public ::testing::TestWithParam<int> {};
TEST_P(ParamSuite, Checks) {
  EXPECT_EQ(f(1), GetParam());
}
INSTANTIATE_TEST_SUITE_P(Inst, ParamSuite, ::testing::Range(0, 5));
`,
	})
	if len(ctrl) != 1 {
		t.Fatalf("generated suite: got %d tests, want 1", len(ctrl))
	}
	if len(ctrl[0].Unknowns) == 0 {
		t.Errorf("expected generated parameter suite to remain unresolved")
	}
}

func TestCppCatch2TenCasesNoParseLossAndSectionPaths(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("#include <catch2/catch_test_macros.hpp>\n")
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&sb, "TEST_CASE(\"case %d\", \"[unit]\") {\n  REQUIRE(f(%d) == %d);\n}\n", i, i, i+1)
	}
	idx := &Index{Frameworks: fw.Builtin()}
	if err := idx.Add("catch_ten_test.cpp", []byte(sb.String())); err != nil {
		t.Fatal(err)
	}
	if loss := idx.ParseLoss(); len(loss) != 0 {
		t.Fatalf("expected 0 parse-loss warnings for Catch2 TEST_CASE registration shape, got %v", loss)
	}
	var tests []*Test
	idx.Tests(nil, func(x *Test) { tests = append(tests, x) })
	if len(tests) != 10 {
		t.Fatalf("got %d tests, want 10", len(tests))
	}
	for i, tc := range tests {
		if tc.Framework != "catch2" {
			t.Errorf("test[%d] framework = %q, want catch2", i, tc.Framework)
		}
		if len(tc.Checks) != 1 || tc.Checks[0].Kind != "equal" || !tc.Checks[0].Fatal {
			t.Errorf("test[%d] check = %+v, want fatal equal", i, tc.Checks)
		}
	}

	// Countercase: any other syntax error node keeps its parse loss.
	broken := &Index{Frameworks: fw.Builtin()}
	if err := broken.Add("catch_broken_test.cpp", []byte(`#include <catch2/catch_test_macros.hpp>
TEST_CASE("broken", "[unit]") {
  int x = ;
  REQUIRE(x == 3);
}
`)); err != nil {
		t.Fatal(err)
	}
	if loss := broken.ParseLoss(); len(loss) == 0 {
		t.Fatalf("expected parse-loss warning for syntax error inside TEST_CASE, got none")
	}
}

func TestCppCatch2NestedSectionPaths(t *testing.T) {
	tests := withTables(t, fw.Builtin(), map[string]string{
		"sections_test.cpp": `#include <catch2/catch_test_macros.hpp>
TEST_CASE("nested sections") {
  int x = f(1);
  SECTION("first") {
    SECTION("inner a") {
      REQUIRE(x == 3);
    }
    SECTION("inner b") {
      CHECK(x != 0);
    }
  }
  SECTION("second") {
    REQUIRE(x > 0);
  }
}
`,
	})
	if len(tests) != 1 {
		t.Fatalf("got %d declarations, want 1 enclosing TEST_CASE", len(tests))
	}
	if len(tests[0].Paths) != 3 {
		t.Fatalf("got %d paths, want 3 (one per leaf SECTION)", len(tests[0].Paths))
	}
	kinds := map[string]int{}
	for _, p := range tests[0].Paths {
		if len(p.Checks) != 1 {
			t.Errorf("expected 1 check on section path, got %d", len(p.Checks))
			continue
		}
		kinds[p.Checks[0].Kind]++
	}
	if kinds["equal"] != 1 || kinds["not_equal"] != 1 || kinds["gt"] != 1 {
		t.Errorf("unexpected check kinds across section paths: %v", kinds)
	}
}

func TestCppDoctestSubcaseAndFatalVsNonfatal(t *testing.T) {
	tests := withTables(t, fw.Builtin(), map[string]string{
		"doctest_test.cpp": `#include <doctest/doctest.h>
TEST_CASE("doctest case") {
  int x = f(1);
  SUBCASE("fatal") {
    REQUIRE(x == 3);
  }
  SUBCASE("nonfatal") {
    CHECK(x == 3);
  }
}
`,
	})
	if len(tests) != 1 {
		t.Fatalf("got %d tests, want 1", len(tests))
	}
	if tests[0].Framework != "doctest" {
		t.Errorf("framework = %q, want doctest", tests[0].Framework)
	}
	if len(tests[0].Paths) != 2 {
		t.Fatalf("got %d paths, want 2", len(tests[0].Paths))
	}
	fatalCount, nonfatalCount := 0, 0
	for _, c := range tests[0].Checks {
		if c.Kind == "equal" && c.Fatal {
			fatalCount++
		}
		if c.Kind == "equal" && !c.Fatal {
			nonfatalCount++
		}
	}
	if fatalCount != 1 || nonfatalCount != 1 {
		t.Errorf("got fatal=%d nonfatal=%d, want 1 and 1", fatalCount, nonfatalCount)
	}
}

func TestCppStopBoundariesAndCommonControls(t *testing.T) {
	t.Run("project macro wrapping TEST_CASE stays unresolved", func(t *testing.T) {
		tests := withTables(t, fw.Builtin(), map[string]string{
			"macro_test.cpp": `#include <catch2/catch_test_macros.hpp>
#define MY_TEST(name) TEST_CASE(name)
MY_TEST("wrapped") {
  REQUIRE(f(1) == 3);
}
`,
		})
		if len(tests) != 0 {
			t.Fatalf("expected project macro wrapper not to bind as TEST_CASE, got %d tests", len(tests))
		}
	})

	t.Run("undecomposable matcher stays unmodeled", func(t *testing.T) {
		pos := withTables(t, fw.Builtin(), map[string]string{
			"matcher_test.cc": `#include <gmock/gmock.h>
TEST(MatcherSuite, Known) {
  EXPECT_THAT(f(1), ::testing::Eq(3));
}
`,
		})
		if !hasEqualCallLiteral(pos, "f", "3") {
			t.Fatalf("expected known gmock matcher Eq(3) to decompose to equal")
		}

		ctrl := withTables(t, fw.Builtin(), map[string]string{
			"matcher_test.cc": `#include <gmock/gmock.h>
TEST(MatcherSuite, Custom) {
  EXPECT_THAT(f(1), CustomMatcher(3));
}
`,
		})
		if len(ctrl) != 1 || len(ctrl[0].Checks) != 1 || ctrl[0].Checks[0].Kind != "condition" {
			t.Fatalf("expected custom matcher to stay condition/unmodeled, got %+v", ctrl)
		}
		if len(ctrl[0].Unknowns) == 0 {
			t.Errorf("expected custom matcher test to record unmodeled assertion unknown")
		}
	})

	t.Run("headers are support files and never test files", func(t *testing.T) {
		for _, hdr := range []string{"test/a_test.h", "tests/b_test.hpp", "test_c.hxx", "d_test.hh"} {
			if TestFile(hdr) {
				t.Errorf("TestFile(%q) = true, want false", hdr)
			}
			if Language(hdr) != "cpp" {
				t.Errorf("Language(%q) = %q, want cpp", hdr, Language(hdr))
			}
		}
		tests := withTables(t, fw.Builtin(), map[string]string{
			"test/helper.h": `int helper_add(int a) { return a + 2; }`,
			"test/a_test.h": `#include <gtest/gtest.h>
TEST(HeaderSuite, NeverATest) { EXPECT_EQ(1, 1); }
`,
			"test/a_test.cc": `#include <gtest/gtest.h>
#include "helper.h"
TEST(SourceSuite, CallsHeaderHelper) {
  EXPECT_EQ(helper_add(1), 3);
}
`,
		})
		if len(tests) != 1 || tests[0].Name != "SourceSuite.CallsHeaderHelper" {
			t.Fatalf("expected only source file test, got %+v", tests)
		}
	})

	t.Run("unrelated method with same spelling is not bound", func(t *testing.T) {
		tests := withTables(t, fw.Builtin(), map[string]string{
			"unrelated_test.cc": `#include <gtest/gtest.h>
TEST(UnrelatedSuite, MemberCall) {
  obj.EXPECT_EQ(f(1), 3);
}
`,
		})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		if len(tests[0].Checks) != 0 {
			t.Errorf("expected 0 checks for member call obj.EXPECT_EQ, got %d", len(tests[0].Checks))
		}
	})

	t.Run("shadowed assertion name is not bound", func(t *testing.T) {
		tests := withTables(t, fw.Builtin(), map[string]string{
			"shadow_test.cpp": `#include <catch2/catch_test_macros.hpp>
TEST_CASE("shadowed") {
  auto REQUIRE = make_fn();
  REQUIRE(f(1) == 3);
}
`,
		})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		if len(tests[0].Checks) != 0 {
			t.Errorf("expected 0 checks when REQUIRE is shadowed, got %d", len(tests[0].Checks))
		}
	})

	t.Run("skipped tests across frameworks", func(t *testing.T) {
		tests := withTables(t, fw.Builtin(), map[string]string{
			"skip_gtest_test.cc": `#include <gtest/gtest.h>
TEST(SkipSuite, RuntimeSkip) {
  GTEST_SKIP() << "not supported";
  EXPECT_EQ(f(1), 3);
}
`,
			"skip_catch_test.cpp": `#include <catch2/catch_test_macros.hpp>
TEST_CASE("hidden", "[.skip]") {
  REQUIRE(f(1) == 3);
}
TEST_CASE("runtime skip") {
  SKIP("later");
  REQUIRE(f(1) == 3);
}
`,
		})
		if len(tests) != 3 {
			t.Fatalf("got %d tests, want 3", len(tests))
		}
		for _, tc := range tests {
			if !tc.Skipped {
				t.Errorf("expected test %q to be marked skipped", tc.Name)
			}
		}
	})

	t.Run("message-only argument and unknown call isolation", func(t *testing.T) {
		tests := withTables(t, fw.Builtin(), map[string]string{
			"msg_test.cc": `#include <gtest/gtest.h>
TEST(MsgSuite, MessageOnlyAndIsolation) {
  int a = f(1);
  int b = g(2);
  unknown_helper(b);
  EXPECT_EQ(a, 3) << "only message";
}
`,
		})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		if !hasEqualCallLiteral(tests, "f", "3") {
			t.Errorf("expected claim on unreached value a = f(1) to stand despite unknown_helper(b)")
		}
		if len(tests[0].Unknowns) == 0 {
			t.Errorf("expected unknown_helper(b) to record an unknown call")
		}
	})
}
