package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func scanBundledForCaught(t *testing.T, files map[string]string) *engine.Report {
	t.Helper()
	scanRevisions(t, map[string]string{"README": "fixture\n"}, files)
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(plan, engine.Options{
		Severity:    "low",
		Workers:     1,
		Diagnostics: true,
		Frameworks:  frameworks.Builtin(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestCaughtAssertionRecordingOnlyControls(t *testing.T) {
	// Constant-argument recording-only controls isolate default framework
	// recording behavior from operand errors: neither GoogleTest EXPECT_EQ/ASSERT_EQ
	// nor XCTest XCTAssertEqual nor Catch2 CHECK throws on failure.
	controls := []struct {
		name  string
		files map[string]string
	}{
		{
			name: "gtest_expect_eq_constant",
			files: map[string]string{
				"gtest_caught_test.cpp": `#include <gtest/gtest.h>
TEST(Recording, ExpectEqConstant) {
    try {
        EXPECT_EQ(1, 2);
    } catch (...) {
    }
}
`,
			},
		},
		{
			name: "gtest_assert_eq_constant",
			files: map[string]string{
				"gtest_assert_test.cpp": `#include <gtest/gtest.h>
TEST(Recording, AssertEqConstant) {
    try {
        ASSERT_EQ(1, 2);
    } catch (...) {
    }
}
`,
			},
		},
		{
			name: "xctest_assert_equal_constant",
			files: map[string]string{
				"XCTestCaughtTests.swift": `import XCTest
final class XCTestCaughtTests: XCTestCase {
    func testRecordingOnly() {
        do {
            XCTAssertEqual(1, 2)
        } catch {
        }
    }
}
`,
			},
		},
		{
			name: "swift_testing_expect_constant",
			files: map[string]string{
				"SwiftTestingCaughtTests.swift": `import Testing
@Test func recordingOnlyExpect() {
    do {
        #expect(1 == 2)
    } catch {
    }
}
`,
			},
		},
		{
			name: "catch2_check_constant",
			files: map[string]string{
				"catch2_caught_test.cpp": `#include <catch2/catch_test_macros.hpp>
TEST_CASE("recording only check") {
    try {
        CHECK(1 == 2);
    } catch (...) {
    }
}
`,
			},
		},
	}

	for _, tc := range controls {
		t.Run(tc.name, func(t *testing.T) {
			rep := scanBundledForCaught(t, tc.files)
			requireSingleTest(t, tc.name, rep, true)
			if hasRule(rep, "T624") {
				t.Errorf("%s: recording-only assertion must not trigger T624, groups=%+v", tc.name, rep.Groups)
			}
		})
	}

	// Grounded throwing positives on the same surfaces still trigger T624:
	// explicit C++/Swift throw, Swift XCTUnwrap, and Swift Testing #require.
	positives := []struct {
		name  string
		files map[string]string
	}{
		{
			name: "cpp_explicit_throw_caught",
			files: map[string]string{
				"cpp_throw_test.cpp": `#include <gtest/gtest.h>
#include <stdexcept>
TEST(Throw, ExplicitCaught) {
    try {
        throw std::runtime_error("boom");
    } catch (...) {
    }
}
`,
			},
		},
		{
			name: "swift_explicit_throw_caught",
			files: map[string]string{
				"SwiftThrowTests.swift": `import XCTest
enum SampleError: Error { case boom }
final class SwiftThrowTests: XCTestCase {
    func testExplicitThrow() {
        do {
            throw SampleError.boom
        } catch {
        }
    }
}
`,
			},
		},
		{
			name: "swift_testing_require_caught",
			files: map[string]string{
				"SwiftRequireCaughtTests.swift": `import Testing
@Test func swallowedRequire() {
    do {
        try #require(compute() == 1)
    } catch {
    }
}
`,
			},
		},
		{
			name: "xctest_unwrap_caught",
			files: map[string]string{
				"XCTUnwrapCaughtTests.swift": `import XCTest
final class XCTUnwrapCaughtTests: XCTestCase {
    func testSwallowedUnwrap() {
        do {
            _ = try XCTUnwrap(compute())
        } catch {
        }
    }
}
`,
			},
		},
	}

	for _, tc := range positives {
		t.Run(tc.name, func(t *testing.T) {
			rep := scanBundledForCaught(t, tc.files)
			requireSingleTest(t, tc.name, rep, false)
			if !hasRule(rep, "T624") {
				t.Errorf("%s: grounded throwing failure caught by broad handler must trigger T624, groups=%+v", tc.name, rep.Groups)
			}
		})
	}
}

func TestCaughtAssertionPythonHandlerCompatibilityAndRethrow(t *testing.T) {
	t.Run("assert_false_caught_by_assertion_error_matches", func(t *testing.T) {
		rep := scanBundledForCaught(t, map[string]string{
			"test_py_caught.py": `def test_caught_assertion_error():
    try:
        assert False
    except AssertionError:
        pass
`,
		})
		requireSingleTest(t, "py/assertion_error", rep, true)
		if !hasRule(rep, "T624") {
			t.Errorf("expected T624 when assert False is swallowed by except AssertionError")
		}
	})

	t.Run("assert_false_caught_by_value_error_clears_with_narrow_unknown", func(t *testing.T) {
		rep := scanBundledForCaught(t, map[string]string{
			"test_py_narrow.py": `def test_caught_value_error():
    try:
        assert False
    except ValueError:
        pass
`,
		})
		d := requireSingleTest(t, "py/value_error", rep, true)
		if hasRule(rep, "T624") {
			t.Errorf("except ValueError must not claim assert False was caught (T624), groups=%+v", rep.Groups)
		}
		if !d.Unresolved || !slices.ContainsFunc(d.Causes, func(c engine.Cause) bool { return c.Reason == "narrow exception handler" }) {
			t.Errorf("expected explicit narrow exception handler unknown, got Unresolved=%v causes=%+v", d.Unresolved, d.Causes)
		}
	})

	t.Run("assert_false_rethrown_by_assertion_error_clears", func(t *testing.T) {
		rep := scanBundledForCaught(t, map[string]string{
			"test_py_rethrow.py": `def test_rethrow_assertion_error():
    try:
        assert False
    except AssertionError:
        raise
`,
		})
		requireSingleTest(t, "py/rethrow", rep, true)
		if hasRule(rep, "T624") {
			t.Errorf("rethrowing AssertionError must clear T624, groups=%+v", rep.Groups)
		}
	})

	t.Run("explicit_raise_caught_by_exception_preserved", func(t *testing.T) {
		rep := scanBundledForCaught(t, map[string]string{
			"test_py_explicit_raise.py": `def test_explicit_raise_swallowed():
    try:
        raise RuntimeError("boom")
    except Exception:
        pass
`,
		})
		requireSingleTest(t, "py/explicit_raise", rep, false)
		if !hasRule(rep, "T624") {
			t.Errorf("explicit raise swallowed by except Exception must preserve T624, groups=%+v", rep.Groups)
		}
	})
}

func TestCaughtAssertionPathConsumersT628(t *testing.T) {
	t.Run("t628_handler_only_check_preserved", func(t *testing.T) {
		rep := scanBundledForCaught(t, map[string]string{
			"test_t628.py": `def test_handler_only():
    try:
        compute()
    except Exception as e:
        assert "boom" in str(e)
`,
		})
		requireSingleTest(t, "t628/pos", rep, true)
		if !hasRule(rep, "T628") {
			t.Errorf("expected T628 when checks sit only in catch handler, groups=%+v", rep.Groups)
		}
	})

	t.Run("t628_and_t624_clear_with_recording_check_in_try", func(t *testing.T) {
		rep := scanBundledForCaught(t, map[string]string{
			"t628_gtest_test.cpp": `#include <gtest/gtest.h>
TEST(HandlerConsumer, RecordingCheckInTry) {
    try {
        EXPECT_EQ(compute(), 1);
    } catch (...) {
        EXPECT_EQ(1, 1);
    }
}
`,
		})
		requireSingleTest(t, "t628/gtest_recording", rep, true)
		if hasRule(rep, "T624") || hasRule(rep, "T628") {
			t.Errorf("recording check inside try must clear both T624 and T628, groups=%+v", rep.Groups)
		}
	})
}
