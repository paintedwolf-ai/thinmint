package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
)

func lowerSingleTest(t *testing.T, path, src string) *graph.Test {
	t.Helper()
	idx := index.New(nil, nil)
	if err := idx.Add(path, []byte(src)); err != nil {
		t.Fatal(err)
	}
	tests := idx.Open().Tests(path)
	if len(tests) != 1 {
		t.Fatalf("%s: expected 1 test, got %d", path, len(tests))
	}
	return tests[0]
}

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

	// Grounded explicit throws on C++/Swift still produce a successful caught
	// path in the graph, while T624 requires a swallowed assertion failure.
	explicitThrows := []struct {
		name string
		path string
		src  string
	}{
		{
			name: "cpp_explicit_throw_caught",
			path: "cpp_throw_test.cpp",
			src: `#include <gtest/gtest.h>
#include <stdexcept>
TEST(Throw, ExplicitCaught) {
    try {
        throw std::runtime_error("boom");
    } catch (...) {
    }
}
`,
		},
		{
			name: "swift_explicit_throw_caught",
			path: "SwiftThrowTests.swift",
			src: `import XCTest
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
	}

	for _, tc := range explicitThrows {
		t.Run(tc.name, func(t *testing.T) {
			rep := scanBundledForCaught(t, map[string]string{tc.path: tc.src})
			requireSingleTest(t, tc.name, rep, false)
			if hasRule(rep, "T624") {
				t.Errorf("%s: explicit throw alone must not trigger T624, groups=%+v", tc.name, rep.Groups)
			}
			gt := lowerSingleTest(t, tc.path, tc.src)
			saw := false
			for _, p := range gt.Paths {
				if gt.IsPathSuccessful(p) && p.HasCaughtFailure() {
					saw = true
				}
			}
			if !saw {
				t.Errorf("%s: explicit throw caught by broad handler must still produce a successful caught path", tc.name)
			}
		})
	}

	// Assertions that record the failure and then throw stay failed when caught.
	// The same handler around an assertion that only throws rescues the test.
	cases := []struct {
		name  string
		want  bool
		files map[string]string
	}{
		{
			name: "nunit_assert_caught",
			files: map[string]string{
				"NUnitCaughtTests.cs": `using System;
using NUnit.Framework;
public class CaughtTests {
    [Test] public void Swallowed() {
        try { Assert.That(Compute(), Is.EqualTo(1)); } catch (Exception) { }
    }
}
`,
			},
		},
		{
			name: "xunit_assert_caught",
			want: true,
			files: map[string]string{
				"XunitCaughtTests.cs": `using System;
using Xunit;
public class CaughtTests {
    [Fact] public void Swallowed() {
        try { Assert.Equal(1, Compute()); } catch (Exception) { }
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

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := scanBundledForCaught(t, tc.files)
			requireSingleTest(t, tc.name, rep, false)
			if got := hasRule(rep, "T624"); got != tc.want {
				t.Errorf("%s: T624=%v, want %v, groups=%+v", tc.name, got, tc.want, rep.Groups)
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

	t.Run("assert_false_is_not_caught_by_value_error", func(t *testing.T) {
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
		// An AssertionError is no ValueError, so the test fails.
		if d.Unresolved {
			t.Errorf("which exceptions the handler takes is known, got causes=%+v", d.Causes)
		}
	})

	t.Run("assert_false_under_a_class_from_outside_is_unknown", func(t *testing.T) {
		// The package errors is not part of the project. Refused may be a base of
		// AssertionError or another name of it.
		rep := scanBundledForCaught(t, map[string]string{
			"test_py_outside.py": `from errors import Refused

def test_caught_refused():
    try:
        assert False
    except Refused:
        pass
`,
		})
		d := requireSingleTest(t, "py/outside", rep, true)
		if hasRule(rep, "T624") || !d.Unresolved || len(d.Causes) == 0 {
			t.Errorf("whether the handler takes it is not known, got T624=%v Unresolved=%v causes=%+v", hasRule(rep, "T624"), d.Unresolved, d.Causes)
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

	t.Run("explicit_raise_caught_by_exception_graph_only", func(t *testing.T) {
		src := `def test_explicit_raise_swallowed():
    try:
        raise RuntimeError("boom")
    except Exception:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{
			"test_py_explicit_raise.py": src,
		})
		requireSingleTest(t, "py/explicit_raise", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("explicit raise alone must not trigger T624, groups=%+v", rep.Groups)
		}
		gt := lowerSingleTest(t, "test_py_explicit_raise.py", src)
		saw := false
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) && p.HasCaughtFailure() {
				saw = true
			}
		}
		if !saw {
			t.Errorf("explicit raise swallowed by except Exception must still produce a successful caught path")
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

func TestRecordingOnlyFailedAssertionNotSuccessfulPath(t *testing.T) {
	// A recording-only failed constant assertion (EXPECT_TRUE(false), ASSERT_TRUE(false),
	// XCTAssertTrue(false), #expect(false)) must NOT become a successful path merely
	// because it does not throw, and must NOT be intercepted by catch/do-catch.
	cases := []struct {
		name string
		path string
		src  string
	}{
		{
			name: "gtest_expect_true_false",
			path: "expect_false_test.cpp",
			src: `#include <gtest/gtest.h>
TEST(RecordingFail, ExpectFalse) {
    try {
        EXPECT_TRUE(false);
    } catch (...) {
    }
}
`,
		},
		{
			name: "gtest_assert_true_false",
			path: "assert_false_test.cpp",
			src: `#include <gtest/gtest.h>
TEST(RecordingFail, AssertFalse) {
    try {
        ASSERT_TRUE(false);
    } catch (...) {
    }
}
`,
		},
		{
			name: "xctest_assert_true_false",
			path: "XCTestFalseTests.swift",
			src: `import XCTest
final class XCTestFalseTests: XCTestCase {
    func testFalse() {
        do {
            XCTAssertTrue(false)
        } catch {
        }
    }
}
`,
		},
		{
			name: "swift_testing_expect_false",
			path: "SwiftTestingFalseTests.swift",
			src: `import Testing
@Test func expectFalse() {
    do {
        #expect(false)
    } catch {
    }
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := scanBundledForCaught(t, map[string]string{tc.path: tc.src})
			requireSingleTest(t, tc.name, rep, true)
			if hasRule(rep, "T624") {
				t.Errorf("%s: recording-only failed assertion must not trigger T624, groups=%+v", tc.name, rep.Groups)
			}
			idx := index.New(nil, nil)
			if err := idx.Add(tc.path, []byte(tc.src)); err != nil {
				t.Fatal(err)
			}
			tests := idx.Open().Tests(tc.path)
			if len(tests) != 1 || len(tests[0].Paths) == 0 {
				t.Fatalf("%s: expected 1 test with >=1 path, got %d tests", tc.name, len(tests))
			}
			for _, p := range tests[0].Paths {
				if tests[0].IsPathSuccessful(p) {
					t.Errorf("%s: recording-only failed assertion produced a successful path: %+v", tc.name, p.Exits)
				}
				if p.HasCaughtFailure() {
					t.Errorf("%s: recording-only failed assertion must not produce a caught failure", tc.name)
				}
			}
		})
	}
}

func TestExplicitNonAssertionThrowsAndNestedHandlers(t *testing.T) {
	// 1. A handler takes what is raised only if the classes match.
	for _, tc := range []struct {
		name   string
		src    string
		caught bool // that a failed assertion is swallowed
	}{
		{
			name: "explicit_matching_narrow_value_error",
			src: `def test_matching_narrow():
    try:
        raise ValueError("boom")
    except ValueError:
        pass
`,
		},
		{
			name: "explicit_mismatching_narrow_key_error",
			src: `def test_mismatching_narrow():
    try:
        raise ValueError("boom")
    except KeyError:
        pass
`,
		},
		{
			name: "nested_inner_mismatch_outer_match",
			src: `def test_nested_narrow_then_broad():
    try:
        try:
            assert False
        except ValueError:
            pass
    except AssertionError:
        pass
`,
			caught: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := scanBundledForCaught(t, map[string]string{"test_nested.py": tc.src})
			d := requireSingleTest(t, tc.name, rep, false)
			if got := hasRule(rep, "T624"); got != tc.caught {
				t.Errorf("%s: T624 reported=%v, want %v, groups=%+v", tc.name, got, tc.caught, rep.Groups)
			}
			if d.Unresolved {
				t.Errorf("%s: which exceptions the handlers take is known, got causes=%+v", tc.name, d.Causes)
			}
		})
	}

	// 2. Nested broad handlers: inner rethrow caught by outer swallow -> T624;
	// inner swallow before outer rethrow -> T624; both rethrow -> clears T624.
	for _, tc := range []struct {
		name string
		src  string
		want bool
	}{
		{
			name: "nested_inner_rethrow_outer_swallow",
			src: `def test_inner_rethrow_outer_swallow():
    try:
        try:
            assert False
        except AssertionError:
            raise
    except Exception:
        pass
`,
			want: true,
		},
		{
			name: "nested_inner_swallow_outer_rethrow",
			src: `def test_inner_swallow_outer_rethrow():
    try:
        try:
            assert False
        except AssertionError:
            pass
    except Exception:
        raise
`,
			want: true,
		},
		{
			name: "nested_both_rethrow_clears",
			src: `def test_both_rethrow():
    try:
        try:
            assert False
        except AssertionError:
            raise
    except Exception:
        raise
`,
			want: false,
		},
		{
			name: "nested_handler_restores_prior_context_for_outer_rethrow",
			src: `def test_nested_handler_restores_prior_context():
    try:
        try:
            assert False
        except AssertionError:
            try:
                raise ValueError("inner")
            except Exception:
                pass
            raise
    except AssertionError:
        pass
`,
			want: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := scanBundledForCaught(t, map[string]string{"test_nested_broad.py": tc.src})
			requireSingleTest(t, tc.name, rep, true)
			if got := hasRule(rep, "T624"); got != tc.want {
				t.Errorf("%s: T624=%v, want %v (groups=%+v)", tc.name, got, tc.want, rep.Groups)
			}
		})
	}

	t.Run("nested_inner_fresh_exception_escapes_outer_assertion_handler", func(t *testing.T) {
		src := `def test_inner_fresh_exception_escapes_outer_assertion_handler():
    try:
        try:
            assert False
        except AssertionError:
            raise ValueError("fresh")
    except AssertionError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_fresh_escape.py": src})
		requireSingleTest(t, "nested_inner_fresh_exception_escapes_outer_assertion_handler", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("fresh ValueError raised inside inner handler must escape outer AssertionError handler (no T624), groups=%+v", rep.Groups)
		}
		idx := index.New(nil, nil)
		if err := idx.Add("test_fresh_escape.py", []byte(src)); err != nil {
			t.Fatal(err)
		}
		tests := idx.Open().Tests("test_fresh_escape.py")
		if len(tests) != 1 {
			t.Fatalf("expected 1 test, got %d", len(tests))
		}
		for _, p := range tests[0].Paths {
			if tests[0].IsPathSuccessful(p) {
				t.Errorf("fresh ValueError raised inside inner handler must not yield a successful path under outer AssertionError handler")
			}
		}
	})
}

func TestAssertionOnlyHandlerVsCatchAllAndShadowedIdentity(t *testing.T) {
	lowerSingle := func(t *testing.T, path, src string) *graph.Test {
		t.Helper()
		idx := index.New(nil, nil)
		if err := idx.Add(path, []byte(src)); err != nil {
			t.Fatal(err)
		}
		tests := idx.Open().Tests(path)
		if len(tests) != 1 {
			t.Fatalf("%s: expected 1 test, got %d", path, len(tests))
		}
		return tests[0]
	}

	// 1. raise ValueError() with except AssertionError (assertion-only) vs except Exception (catch-all).
	t.Run("raise_value_error_with_except_assertion_error_not_caught", func(t *testing.T) {
		src := `def test_raise_value_error_assertion_handler():
    try:
        raise ValueError("boom")
    except AssertionError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_ae.py": src})
		requireSingleTest(t, "raise_ve/assertion_error", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("except AssertionError must not claim raise ValueError() was caught (T624), groups=%+v", rep.Groups)
		}
		gt := lowerSingle(t, "test_ae.py", src)
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) {
				t.Errorf("except AssertionError on raise ValueError() must not produce a successful path")
			}
			if p.HasCaughtFailure() {
				t.Errorf("except AssertionError on raise ValueError() must not produce a caught failure")
			}
		}
	})

	t.Run("raise_value_error_with_except_exception_caught", func(t *testing.T) {
		src := `def test_raise_value_error_exception_handler():
    try:
        raise ValueError("boom")
    except Exception:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_ex.py": src})
		requireSingleTest(t, "raise_ve/exception", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("explicit raise ValueError() alone must not trigger T624, groups=%+v", rep.Groups)
		}
		gt := lowerSingle(t, "test_ex.py", src)
		sawCaughtSuccess := false
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) && p.HasCaughtFailure() {
				sawCaughtSuccess = true
			}
		}
		if !sawCaughtSuccess {
			t.Errorf("except Exception catching raise ValueError() must produce a successful caught path")
		}
	})

	// 2. assert False with locally shadowed AssertionError vs builtin AssertionError.
	t.Run("assert_false_is_not_caught_by_a_local_class_of_the_same_name", func(t *testing.T) {
		src := `class AssertionError(Exception):
    pass

def test_shadowed_class():
    try:
        assert False
    except AssertionError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_shadow_cls.py": src})
		d := requireSingleTest(t, "shadow_cls", rep, true)
		if hasRule(rep, "T624") {
			t.Errorf("local class AssertionError must not claim builtin assert False was caught, groups=%+v", rep.Groups)
		}
		// An assert statement raises the builtin class, whatever the name stands for.
		if d.Unresolved {
			t.Errorf("which exceptions the handler takes is known, got causes=%+v", d.Causes)
		}
		gt := lowerSingle(t, "test_shadow_cls.py", src)
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) || p.HasCaughtFailure() {
				t.Errorf("shadowed AssertionError class must not produce a successful or caught path")
			}
		}
	})

	t.Run("assert_false_is_not_caught_by_a_rebound_name", func(t *testing.T) {
		src := `AssertionError = ValueError

def test_shadowed_assign():
    try:
        assert False
    except AssertionError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_shadow_assign.py": src})
		d := requireSingleTest(t, "shadow_assign", rep, true)
		if hasRule(rep, "T624") {
			t.Errorf("rebound AssertionError must not claim builtin assert False was caught, groups=%+v", rep.Groups)
		}
		// An assert statement raises the builtin class, whatever the name stands for.
		if d.Unresolved {
			t.Errorf("which exceptions the handler takes is known, got causes=%+v", d.Causes)
		}
	})

	t.Run("assert_false_with_builtin_assertion_error_matches", func(t *testing.T) {
		src := `def test_builtin_assertion_error():
    try:
        assert False
    except AssertionError:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_builtin_ae.py": src})
		requireSingleTest(t, "builtin_ae", rep, true)
		if !hasRule(rep, "T624") {
			t.Errorf("builtin except AssertionError catching assert False must trigger T624")
		}
		gt := lowerSingle(t, "test_builtin_ae.py", src)
		sawCaughtSuccess := false
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) && p.HasCaughtFailure() {
				sawCaughtSuccess = true
			}
		}
		if !sawCaughtSuccess {
			t.Errorf("builtin except AssertionError catching assert False must produce a successful caught path")
		}
	})

	// 3. Unrelated qualified and imported same-spelling types in Java must not convert to proof.
	t.Run("java_custom_package_assertion_error_abstains", func(t *testing.T) {
		src := `import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
class CustomPkgTest {
    @Test void testCustomPkg() {
        try {
            assertEquals(1, compute());
        } catch (com.example.AssertionError e) {
        }
    }
}
`
		rep := scanBundledForCaught(t, map[string]string{"CustomPkgTest.java": src})
		d := requireSingleTest(t, "java_custom_pkg", rep, true)
		if hasRule(rep, "T624") {
			t.Errorf("com.example.AssertionError must not claim JUnit assertion was caught, groups=%+v", rep.Groups)
		}
		if !d.Unresolved || !slices.ContainsFunc(d.Causes, func(c engine.Cause) bool { return c.Reason == "narrow exception handler" }) {
			t.Errorf("com.example.AssertionError must record narrow exception handler unknown, got Unresolved=%v causes=%+v", d.Unresolved, d.Causes)
		}
	})

	t.Run("java_imported_custom_assertion_error_abstains", func(t *testing.T) {
		src := `import com.example.AssertionError;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
class ImportedCustomTest {
    @Test void testImportedCustom() {
        try {
            assertEquals(1, compute());
        } catch (AssertionError e) {
        }
    }
}
`
		rep := scanBundledForCaught(t, map[string]string{"ImportedCustomTest.java": src})
		d := requireSingleTest(t, "java_imported_custom", rep, true)
		if hasRule(rep, "T624") {
			t.Errorf("imported com.example.AssertionError must not claim JUnit assertion was caught, groups=%+v", rep.Groups)
		}
		if !d.Unresolved || !slices.ContainsFunc(d.Causes, func(c engine.Cause) bool { return c.Reason == "narrow exception handler" }) {
			t.Errorf("imported com.example.AssertionError must record narrow exception handler unknown, got Unresolved=%v causes=%+v", d.Unresolved, d.Causes)
		}
	})

	// 4. Python raise SystemExit(1) and unresolved explicit raises under except Exception vs except BaseException.
	t.Run("python_system_exit_under_except_exception_not_caught", func(t *testing.T) {
		src := `def test_system_exit_except_exception():
    try:
        raise SystemExit(1)
    except Exception:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_sysexit_ex.py": src})
		requireSingleTest(t, "sysexit/exception", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("except Exception must not catch raise SystemExit(1), groups=%+v", rep.Groups)
		}
		gt := lowerSingle(t, "test_sysexit_ex.py", src)
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) || p.HasCaughtFailure() {
				t.Errorf("except Exception on raise SystemExit(1) must not produce a successful or caught path")
			}
		}
	})

	t.Run("python_system_exit_under_except_base_exception_caught", func(t *testing.T) {
		src := `def test_system_exit_except_base_exception():
    try:
        raise SystemExit(1)
    except BaseException:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_sysexit_base.py": src})
		requireSingleTest(t, "sysexit/base_exception", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("explicit raise SystemExit(1) alone must not trigger T624, groups=%+v", rep.Groups)
		}
		gt := lowerSingle(t, "test_sysexit_base.py", src)
		saw := false
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) && p.HasCaughtFailure() {
				saw = true
			}
		}
		if !saw {
			t.Errorf("except BaseException catching raise SystemExit(1) must produce a successful caught path")
		}
	})

	t.Run("python_unresolved_raise_under_except_exception_abstains", func(t *testing.T) {
		src := `from checks import make_error

def test_unresolved_raise_except_exception():
    try:
        raise make_error()
    except Exception:
        pass
`
		rep := scanBundledForCaught(t, map[string]string{"test_unres_raise.py": src})
		requireSingleTest(t, "unres_raise/exception", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("except Exception must abstain on unresolved raise make_error(), groups=%+v", rep.Groups)
		}
		gt := lowerSingle(t, "test_unres_raise.py", src)
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) || p.HasCaughtFailure() {
				t.Errorf("except Exception on unresolved raise must not produce a successful or caught path")
			}
		}
	})

	// 5. C# System.SystemException and framework-specific handlers abstain; System.Exception catches.
	t.Run("csharp_system_exception_narrow_abstains_vs_exception", func(t *testing.T) {
		narrowSrc := `using System;
using Xunit;
public class CatchNarrowTests {
    [Fact]
    public void SystemExceptionDoesNotCatchException() {
        try {
            throw new Exception("boom");
        } catch (SystemException) {
        }
    }
}
`
		rep := scanBundledForCaught(t, map[string]string{"CatchNarrowTests.cs": narrowSrc})
		d := requireSingleTest(t, "cs/system_exception", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("C# catch (SystemException) must not claim System.Exception was caught, groups=%+v", rep.Groups)
		}
		if !d.Unresolved || !slices.ContainsFunc(d.Causes, func(c engine.Cause) bool { return c.Reason == "narrow exception handler" }) {
			t.Errorf("C# catch (SystemException) must record narrow exception handler unknown")
		}

		crossFwSrc := `using Xunit;
public class CrossFrameworkTests {
    [Fact]
    public void NUnitHandlerDoesNotCatchXunit() {
        try {
            Assert.Equal(1, compute());
        } catch (NUnit.Framework.AssertionException) {
        }
    }
}
`
		repCross := scanBundledForCaught(t, map[string]string{"CrossFrameworkTests.cs": crossFwSrc})
		if hasRule(repCross, "T624") {
			t.Errorf("NUnit AssertionException handler must not claim xUnit assertion was caught, groups=%+v", repCross.Groups)
		}
	})

	// 6. PHP catch (\Exception) cannot catch \Error; catch (\Throwable) does.
	t.Run("php_exception_cannot_catch_error_vs_throwable", func(t *testing.T) {
		narrowSrc := `<?php
use PHPUnit\Framework\TestCase;
class PhpNarrowCatchTest extends TestCase {
    public function testExceptionDoesNotCatchError(): void {
        try {
            throw new \Error('boom');
        } catch (\Exception $e) {
        }
    }
}
`
		rep := scanBundledForCaught(t, map[string]string{"PhpNarrowCatchTest.php": narrowSrc})
		d := requireSingleTest(t, "php/exception_on_error", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("PHP catch (\\Exception) must not claim \\Error was caught, groups=%+v", rep.Groups)
		}
		if !d.Unresolved || !slices.ContainsFunc(d.Causes, func(c engine.Cause) bool { return c.Reason == "narrow exception handler" }) {
			t.Errorf("PHP catch (\\Exception) must record narrow exception handler unknown")
		}

		rootSrc := `<?php
use PHPUnit\Framework\TestCase;
class PhpRootCatchTest extends TestCase {
    public function testThrowableCatchesError(): void {
        try {
            throw new \Error('boom');
        } catch (\Throwable $e) {
        }
    }
}
`
		repRoot := scanBundledForCaught(t, map[string]string{"PhpRootCatchTest.php": rootSrc})
		requireSingleTest(t, "php/throwable_on_error", repRoot, false)
		if hasRule(repRoot, "T624") {
			t.Errorf("explicit throw new \\Error alone must not trigger T624, groups=%+v", repRoot.Groups)
		}
		gtRoot := lowerSingle(t, "PhpRootCatchTest.php", rootSrc)
		sawRoot := false
		for _, p := range gtRoot.Paths {
			if gtRoot.IsPathSuccessful(p) && p.HasCaughtFailure() {
				sawRoot = true
			}
		}
		if !sawRoot {
			t.Errorf("PHP catch (\\Throwable) must catch \\Error and produce a successful caught path")
		}
	})

	// 7. Unqualified root type shortcuts must respect imports/aliases/namespaces across C#, PHP, and Ruby.
	t.Run("csharp_aliased_exception_abstains_vs_using_system", func(t *testing.T) {
		aliasedSrc := `using System;
using Exception = System.ArgumentException;
using Xunit;
public class AliasedCatchTests {
    [Fact]
    public void AliasedExceptionIsNotCatchAll() {
        try {
            throw new System.Exception("boom");
        } catch (Exception) {
        }
    }
}
`
		rep := scanBundledForCaught(t, map[string]string{"AliasedCatchTests.cs": aliasedSrc})
		d := requireSingleTest(t, "cs/aliased_exception", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("C# using Exception = System.ArgumentException must not claim System.Exception was caught, groups=%+v", rep.Groups)
		}
		if !d.Unresolved || !slices.ContainsFunc(d.Causes, func(c engine.Cause) bool { return c.Reason == "narrow exception handler" }) {
			t.Errorf("C# aliased Exception must record narrow exception handler unknown")
		}
		gt := lowerSingle(t, "AliasedCatchTests.cs", aliasedSrc)
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) || p.HasCaughtFailure() {
				t.Errorf("C# aliased Exception must not produce a successful caught path")
			}
		}

		systemSrc := `using System;
using Xunit;
public class SystemCatchTests {
    [Fact]
    public void SystemExceptionCatchesAll() {
        try {
            throw new System.Exception("boom");
        } catch (Exception) {
        }
    }
}
`
		repSys := scanBundledForCaught(t, map[string]string{"SystemCatchTests.cs": systemSrc})
		requireSingleTest(t, "cs/system_exception_root", repSys, false)
		if hasRule(repSys, "T624") {
			t.Errorf("explicit throw new System.Exception alone must not trigger T624, groups=%+v", repSys.Groups)
		}
		gtSys := lowerSingle(t, "SystemCatchTests.cs", systemSrc)
		saw := false
		for _, p := range gtSys.Paths {
			if gtSys.IsPathSuccessful(p) && p.HasCaughtFailure() {
				saw = true
			}
		}
		if !saw {
			t.Errorf("C# using System; catch (Exception) must produce a successful caught path")
		}
	})

	t.Run("php_namespaced_unqualified_throwable_abstains_vs_root_throwable", func(t *testing.T) {
		nsSrc := `<?php
namespace Demo;
use PHPUnit\Framework\TestCase;
class NamespacedThrowableTest extends TestCase {
    public function testUnqualifiedThrowableIsNotGlobal(): void {
        try {
            throw new \Error('boom');
        } catch (Throwable $e) {
        }
    }
}
`
		rep := scanBundledForCaught(t, map[string]string{"NamespacedThrowableTest.php": nsSrc})
		d := requireSingleTest(t, "php/ns_unqualified_throwable", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("PHP namespace Demo; catch (Throwable) must not claim global \\Throwable, groups=%+v", rep.Groups)
		}
		if !d.Unresolved || !slices.ContainsFunc(d.Causes, func(c engine.Cause) bool { return c.Reason == "narrow exception handler" }) {
			t.Errorf("PHP namespaced unqualified Throwable must record narrow exception handler unknown")
		}
		gt := lowerSingle(t, "NamespacedThrowableTest.php", nsSrc)
		for _, p := range gt.Paths {
			if gt.IsPathSuccessful(p) || p.HasCaughtFailure() {
				t.Errorf("PHP namespaced unqualified Throwable must not produce a successful caught path")
			}
		}

		rootSrc := `<?php
namespace Demo;
use PHPUnit\Framework\TestCase;
class NamespacedRootThrowableTest extends TestCase {
    public function testRootQualifiedThrowableCatches(): void {
        try {
            throw new \Error('boom');
        } catch (\Throwable $e) {
        }
    }
}
`
		repRoot := scanBundledForCaught(t, map[string]string{"NamespacedRootThrowableTest.php": rootSrc})
		requireSingleTest(t, "php/ns_root_throwable", repRoot, false)
		if hasRule(repRoot, "T624") {
			t.Errorf("explicit throw new \\Error alone must not trigger T624, groups=%+v", repRoot.Groups)
		}
		gtRoot := lowerSingle(t, "NamespacedRootThrowableTest.php", rootSrc)
		saw := false
		for _, p := range gtRoot.Paths {
			if gtRoot.IsPathSuccessful(p) && p.HasCaughtFailure() {
				saw = true
			}
		}
		if !saw {
			t.Errorf("PHP namespace Demo; catch (\\Throwable) must produce a successful caught path")
		}
	})

	t.Run("ruby_unqualified_exception_abstains_vs_root_exception", func(t *testing.T) {
		unqualSrc := `require 'minitest/autorun'
class UnqualifiedRescueTest < Minitest::Test
  def test_unqualified_exception_abstains
    begin
      assert_equal 3, work
    rescue Exception
    end
  end
end
`
		rep := scanBundledForCaught(t, map[string]string{"unqualified_rescue_test.rb": unqualSrc})
		d := requireSingleTest(t, "rb/unqualified_exception", rep, false)
		if hasRule(rep, "T624") {
			t.Errorf("Ruby unqualified rescue Exception must abstain and not trigger T624, groups=%+v", rep.Groups)
		}
		if !d.Unresolved || !slices.ContainsFunc(d.Causes, func(c engine.Cause) bool { return c.Reason == "narrow exception handler" }) {
			t.Errorf("Ruby unqualified rescue Exception must record narrow exception handler unknown")
		}
		gt := lowerSingle(t, "unqualified_rescue_test.rb", unqualSrc)
		for _, p := range gt.Paths {
			if p.HasCaughtFailure() {
				t.Errorf("Ruby unqualified rescue Exception must not produce a caught failure path")
			}
		}

		rootSrc := `require 'minitest/autorun'
class RootRescueTest < Minitest::Test
  def test_root_exception_catches
    begin
      assert_equal 3, work
    rescue ::Exception
    end
  end
end
`
		repRoot := scanBundledForCaught(t, map[string]string{"root_rescue_test.rb": rootSrc})
		requireSingleTest(t, "rb/root_exception", repRoot, false)
		if !hasRule(repRoot, "T624") {
			t.Errorf("Ruby rescue ::Exception must catch assertion failure and trigger T624, groups=%+v", repRoot.Groups)
		}
		gtRoot := lowerSingle(t, "root_rescue_test.rb", rootSrc)
		saw := false
		for _, p := range gtRoot.Paths {
			if gtRoot.IsPathSuccessful(p) && p.HasCaughtFailure() {
				saw = true
			}
		}
		if !saw {
			t.Errorf("Ruby rescue ::Exception must produce a successful caught path")
		}
	})
}

func TestT624SetupThrowVsSwallowedAssertion(t *testing.T) {
	cases := []struct {
		name           string
		src            string
		wantT624       bool
		wantCaughtPath bool
	}{
		{
			name: "setup_throw_post_assert_clears",
			src: `using System;
using Xunit;
public class SetupTests {
    [Fact]
    public void SetupThrowPostAssert() {
        Exception caught = null;
        try {
            throw new InvalidOperationException("boom");
        } catch (Exception ex) {
            caught = ex;
        }
        Assert.Equal("boom", format(caught));
    }
}
`,
			wantT624:       false,
			wantCaughtPath: true,
		},
		{
			name: "setup_throw_with_unrelated_passing_check_in_try_clears",
			src: `using System;
using Xunit;
public class SetupTests {
    [Fact]
    public void SetupThrowWithPassingCheck() {
        Exception caught = null;
        try {
            Assert.True(true);
            throw new InvalidOperationException("boom");
        } catch (Exception ex) {
            caught = ex;
        }
        Assert.Equal("boom", format(caught));
    }
}
`,
			wantT624:       false,
			wantCaughtPath: true,
		},
		{
			name: "swallowed_throwing_assertion_matches",
			src: `using System;
using Xunit;
public class SetupTests {
    [Fact]
    public void SwallowedAssertion() {
        try {
            Assert.Equal(expected, actual);
        } catch (Exception) {
        }
    }
}
`,
			wantT624:       true,
			wantCaughtPath: true,
		},
		{
			name: "rethrown_throwing_assertion_clears",
			src: `using System;
using Xunit;
public class SetupTests {
    [Fact]
    public void RethrownAssertion() {
        try {
            Assert.Equal(expected, actual);
        } catch (Exception) {
            throw;
        }
    }
}
`,
			wantT624:       false,
			wantCaughtPath: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := scanBundledForCaught(t, map[string]string{"SetupTests.cs": tc.src})
			requireSingleTest(t, tc.name, rep, false)
			if got := hasRule(rep, "T624"); got != tc.wantT624 {
				t.Errorf("%s: T624=%v, want %v (groups=%+v)", tc.name, got, tc.wantT624, rep.Groups)
			}
			gt := lowerSingleTest(t, "SetupTests.cs", tc.src)
			saw := false
			for _, p := range gt.Paths {
				if gt.IsPathSuccessful(p) && p.HasCaughtFailure() {
					saw = true
				}
			}
			if saw != tc.wantCaughtPath {
				t.Errorf("%s: caught successful path=%v, want %v", tc.name, saw, tc.wantCaughtPath)
			}
		})
	}
}

func TestT624EligibilityDerivedFromFrameworkContract(t *testing.T) {
	// Built-in conventions: exit_check excludes cpp and swift, whose assertions
	// record the failure even when they throw.
	exitSurfs := engine.Registry().FactDocs["exit_check"].Surfaces
	for _, s := range []string{"cpp", "swift"} {
		if slices.Contains(exitSurfs, s) {
			t.Fatalf("expected built-in exit_check to exclude %s, got %v", s, exitSurfs)
		}
	}
	for _, want := range []string{"py", "js", "ts", "tsx", "java", "kt", "cs", "rb", "php"} {
		if !slices.Contains(exitSurfs, want) {
			t.Errorf("expected exit_check to include throwing surface %q, got %v", want, exitSurfs)
		}
	}

	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	// Under built-in conventions, T624 has zero missing_surface failures (cpp is excluded).
	repBuiltin, err := engine.TestRuleExamples(plan, engine.Options{
		Frameworks:      frameworks.Builtin(),
		Rules:           []string{"T624"},
		RequireSurfaces: true,
	})
	if err != nil {
		t.Fatalf("TestRuleExamples builtin T624: %v", err)
	}
	for _, f := range repBuiltin.Failures {
		t.Errorf("unexpected built-in T624 failure: %+v", f)
	}

	// Custom conventions adding a throwing C++ assertion framework must make cpp
	// eligible for T624 (producing missing_surface for cpp rather than bypassing it).
	customTable := `framework: custom-cpp-throw
surfaces: [cpp]
bind:
  - import: custom_throw.hpp
failure: throw
names:
  REQUIRE_THROW: {effect: check, kind: equal, subject: {argument: 0}, operands: [{expected: 1}]}
`
	tablePath := filepath.Join(t.TempDir(), "custom-cpp-throw.yaml")
	if err := os.WriteFile(tablePath, []byte(customTable), 0o600); err != nil {
		t.Fatal(err)
	}
	customSet, err := frameworks.Extended(tablePath)
	if err != nil {
		t.Fatalf("load custom framework table: %v", err)
	}
	repCustom, err := engine.TestRuleExamples(plan, engine.Options{
		Frameworks:      customSet,
		Rules:           []string{"T624"},
		RequireSurfaces: true,
	})
	if err != nil {
		t.Fatalf("TestRuleExamples custom T624: %v", err)
	}
	sawCppMissing := false
	for _, f := range repCustom.Failures {
		if f.RuleID == "T624" && f.Surface == "cpp" && f.Got == "missing_surface" {
			sawCppMissing = true
		}
	}
	if !sawCppMissing {
		t.Fatalf("expected custom throwing C++ table to make cpp eligible for T624, got failures=%+v", repCustom.Failures)
	}
}
