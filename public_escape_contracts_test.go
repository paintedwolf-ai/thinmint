package main

import "testing"

const phpHead = "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass ATest extends TestCase {\n"

// A named callback whose name is passed on may run, in whatever form the name
// is passed. One that is never named again cannot.
func TestEscapingCallbackIsNotUnreachable(t *testing.T) {
	js := func(use string) string {
		return `import { parse } from "lib";
test("maps errors", () => {
  const onIssue = (issue) => { expect(issue.code).toBe("bad"); return "x"; };
  ` + use + `
  expect(parse("a").ok).toBe(false);
});
`
	}
	runCertaintyCases(t, "T409", []certaintyCase{
		{name: "js shorthand property", path: "a.test.js", src: js(`parse("", { onIssue });`)},
		{name: "js named property", path: "a.test.js", src: js(`parse("", { onIssue: onIssue });`)},
		{name: "js spread", path: "a.test.js", src: js(`parse("", ...[onIssue]);`)},
		{name: "js never named", path: "a.test.js", fires: true, src: js(`parse("", { other: 1 });`)},
		{name: "ts shorthand property", path: "a.test.ts", src: js(`parse("", { onIssue });`)},
		{name: "py decorated", path: "test_a.py", src: `import app
def test_handles():
    @app.handler
    def on_error(e):
        assert e.code == 3
    assert app.run() == 3
`},
		{name: "py undecorated", path: "test_a.py", fires: true, src: `import app
def test_handles():
    def on_error(e):
        assert e.code == 3
    assert app.run() == 3
`},
		{name: "py keyword argument", path: "test_a.py", src: `import app
def test_handles():
    def on_error(e):
        assert e.code == 3
    assert app.run(handler=on_error) == 3
`},
		{name: "go stored in field", path: "a_test.go", src: `package p
import "testing"
func TestHook(t *testing.T) {
	c := newClient()
	c.onError = func(code int) { if code != 3 { t.Fatal("code") } }
	if c.run() != 3 { t.Fatal("run") }
}
`},
		{name: "go never used", path: "a_test.go", fires: true, src: `package p
import "testing"
func TestHook(t *testing.T) {
	c := newClient()
	onError := func(code int) { if code != 3 { t.Fatal("code") } }
	_ = onError
	if c.run() != 3 { t.Fatal("run") }
}
`},
	})
}

// A callback that holds the only checks leaves the absence of checks unknown.
func TestCallbackChecksAreNotMissing(t *testing.T) {
	const cause = "escaping callback"
	js := func(arg string) string {
		return `import { compute, run } from "./prod";
test("reports", () => {
  compute(1);
  const client = run(` + arg + `);
});
`
	}
	php := func(arg string) string {
		return phpHead + `  public function testRuns(): void {
    $x = \Lib::compute(1);
    $stack = [` + arg + `];
  }
}
`
	}
	runCertaintyCases(t, "T702", []certaintyCase{
		{name: "js method in object", path: "a.test.js", cause: cause, src: js(`{ onDone(v) { expect(v).toBe(2); } }`)},
		{name: "js arrow in object", path: "a.test.js", cause: cause, src: js(`{ onDone: (v) => { expect(v).toBe(2); } }`)},
		{name: "js callback without checks", path: "a.test.js", fires: true, src: js(`{ onDone(v) { return v; } }`)},
		{name: "php closure in array", path: "tests/ATest.php", cause: cause, src: php(`function ($r) { self::assertSame(2, $r); }`)},
		{name: "php closure without checks", path: "tests/ATest.php", fires: true, src: php(`function ($r) { return $r; }`)},
	})
}

// A return leaves the function or macro block that contains it. Checks after
// that block still run.
func TestNestedReturnLeavesOnlyItsBody(t *testing.T) {
	cpp := func(header, macro string) string {
		return `#include <` + header + `>
int compute(int x);
TEST_CASE("runs") {
  ` + macro + ` { return compute(1); };
  REQUIRE(compute(1) == 2);
}
`
	}
	runCertaintyCases(t, "T409", []certaintyCase{
		{name: "cpp benchmark", path: "tests/a_test.cpp", src: cpp("catch2/catch_all.hpp", `BENCHMARK("one")`)},
		{name: "cpp unknown macro", path: "tests/a_test.cpp", src: cpp("catch2/catch_all.hpp", `MEASURE("one")`)},
		{name: "cpp section return", path: "tests/a_test.cpp", fires: true, src: `#include <catch2/catch_all.hpp>
int compute(int x);
TEST_CASE("runs") {
  REQUIRE(compute(1) == 2);
  return;
  REQUIRE(compute(2) == 3);
}
`},
		{name: "cpp lambda", path: "tests/a_test.cpp", src: `#include <catch2/catch_all.hpp>
int compute(int x);
TEST_CASE("runs") {
  each([&](int v) { return; });
  REQUIRE(compute(1) == 2);
}
`},
		{name: "js callback", path: "a.test.js", src: `import { each, act } from "lib";
test("runs", () => {
  act(() => { return; });
  each([1], (v) => { return; });
  expect(each([])).toBe(2);
});
`},
		{name: "go closure", path: "a_test.go", src: `package p
import "testing"
func TestRuns(t *testing.T) {
	each(func(v int) { return })
	func() { return }()
	if compute(1) != 2 { t.Fatal("two") }
}
`},
		{name: "rs closure", path: "tests/a.rs", src: `#[test]
fn runs() {
    each(|v| { return; });
    assert_eq!(compute(1), 2);
}
`},
		{name: "java lambda", path: "src/test/java/ATest.java", src: `import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
class ATest {
  @Test void runs() {
    each(v -> { return; });
    assertEquals(2, compute(1));
  }
}
`},
		{name: "kt lambda", path: "src/test/kotlin/ATest.kt", src: `import org.junit.jupiter.api.Test
import org.junit.jupiter.api.Assertions.assertEquals
class ATest {
  @Test fun runs() {
    each { return@each }
    each(fun(v: Int) { return })
    assertEquals(2, compute(1))
  }
}
`},
		{name: "swift closure", path: "Tests/ATests.swift", src: `import XCTest
final class ATests: XCTestCase {
  func testRuns() {
    each { v in return }
    XCTAssertEqual(compute(1), 2)
  }
}
`},
		{name: "cs lambda", path: "ATests.cs", src: `using Xunit;
public class ATests {
  [Fact] public void Runs() {
    Each(v => { return; });
    Assert.Equal(2, Compute(1));
  }
}
`},
		{name: "php closure", path: "tests/ATest.php", src: phpHead + `  public function testRuns(): void {
    each(function ($v) { return; });
    $this->assertSame(2, compute(1));
  }
}
`},
		{name: "rb block", path: "test/a_test.rb", src: `require "minitest/autorun"
class ATest < Minitest::Test
  def test_runs
    each { |v| next }
    run = lambda { |v| return 1 }
    run.call(1)
    assert_equal 2, compute(1)
  end
end
`},
		{name: "py nested def", path: "test_a.py", src: `def test_runs():
    def step():
        return
    each(step)
    assert compute(1) == 2
`},
	})
}

// The type checker evaluates a type assertion even in a function that never
// runs. A runtime assertion in the same place proves nothing.
func TestTypeAssertionNeedsNoRuntimePath(t *testing.T) {
	tsx := func(source, check string) string {
		return `import { ` + source + `, it, expect } from "vitest";
import { useThing } from "lib";
it("infers", () => {
  const View = () => {
    const thing = useThing();
    ` + check + `;
    return null;
  };
});
`
	}
	runCertaintyCases(t, "T409", []certaintyCase{
		{name: "expectTypeOf", path: "__tests__/a.test-d.tsx", src: tsx("expectTypeOf", "expectTypeOf(thing.data).toEqualTypeOf()")},
		{name: "assertType after return", path: "__tests__/a.test-d.ts", src: `import { expectTypeOf, it } from "vitest";
it("infers", () => {
  return;
  expectTypeOf(thing()).toEqualTypeOf();
});
`},
		{name: "runtime expect", path: "a.test.tsx", fires: true, src: tsx("vi", "expect(thing.data).toBe(1)") + `it("other", () => { expect(useThing()).toBe(1); });
`},
		{name: "local expectTypeOf", path: "a.test.tsx", fires: true, src: `import { it, expect } from "vitest";
import { useThing } from "lib";
it("infers", () => {
  const View = () => { expect(useThing()).toBe(1); return null; };
});
`},
		{name: "static require after return", path: "tests/a_test.cpp", src: `#include <catch2/catch_all.hpp>
int compute(int x);
TEST_CASE("runs") {
  REQUIRE(compute(1) == 2);
  return;
  STATIC_REQUIRE(sizeof(int) == 4);
}
`},
		{name: "require after return", path: "tests/a_test.cpp", fires: true, src: `#include <catch2/catch_all.hpp>
int compute(int x);
TEST_CASE("runs") {
  REQUIRE(compute(1) == 2);
  return;
  REQUIRE(sizeof(int) == 4);
}
`},
	})
}

// A branch that holds only type assertions is not an unchecked branch, and a
// test that holds only type assertions has no runtime path to miss.
func TestTypeAssertionBranches(t *testing.T) {
	ts := func(narrowed, after string) string {
		return `import { expectTypeOf, expect, it } from "vitest";
import { parse } from "lib";
it("narrows", () => {
  const r = parse("a");
  if (r.ok) {
    ` + narrowed + `
  }` + after + `
});
`
	}
	runCertaintyCases(t, "T622", []certaintyCase{
		{name: "only type assertions", path: "a.test.ts", src: ts("expectTypeOf(r.value).toEqualTypeOf();", "")},
		{name: "type assertion against runtime check", path: "a.test.ts", src: ts("expectTypeOf(r.value).toEqualTypeOf();", " else { expect(r.error).toBe(1); }")},
		{name: "runtime check", path: "a.test.ts", fires: true, src: ts("expect(r.value).toBe(1);", "")},
	})
}

func TestExpectedExceptionContracts(t *testing.T) {
	php := func(body string) string {
		return phpHead + "  public function testFails(): void {\n" + body + "\n  }\n}\n"
	}
	t.Run("missing checks", func(t *testing.T) {
		runCertaintyCases(t, "T702", []certaintyCase{
			{name: "phpunit in try finally", path: "tests/ATest.php", src: php(`    try {
      $this->expectException(\RuntimeException::class);
      \Lib::compute(1);
    } finally {
      $done = true;
    }`)},
			{name: "phpunit in if", path: "tests/ATest.php", cause: "ambiguous expected exception", src: php(`    if (ready()) {
      $this->expectException(\RuntimeException::class);
    }
    \Lib::compute(1);`)},
			{name: "phpunit without contract", path: "tests/ATest.php", fires: true, src: php(`    try {
      \Lib::compute(1);
    } finally {
      $done = true;
    }`)},
		})
	})
	t.Run("skipped checks", func(t *testing.T) {
		runCertaintyCases(t, "T409", []certaintyCase{
			{name: "pest throws after return", path: "tests/ATest.php", src: `<?php
it('fails', function () {
    compute(1);
    return;
})->throws(RuntimeException::class);
`},
			{name: "pest expect after return", path: "tests/ATest.php", fires: true, src: `<?php
it('fails', function () {
    expect(compute(1))->toBe(2);
    return;
    expect(compute(2))->toBe(3);
});
`},
		})
	})
}

// A verification that the graph models is a check. One that it cannot resolve
// leaves the absence of checks unknown.
func TestVerificationCallsAreNotMissingChecks(t *testing.T) {
	mocks := func(typ, call string) string {
		return `package p
import (
	"testing"
	"github.com/stretchr/testify/mock"
)
type store struct { ` + typ + ` }
type other struct { mock.Mock }
func (s *store) Load(id int) int { return s.Called(id).Int(0) }
func TestLoads(t *testing.T) {
	s := &store{}
	compute(s.Load(1))
	` + call + `
}
`
	}
	kt := func(imports, call string) string {
		return `import org.junit.jupiter.api.Test
import lib.compute
` + imports + `
class ATest {
  @Test fun runs() {
    val p = Prod()
    val x = p.compute(1)
    ` + call + `
  }
}
`
	}
	runCertaintyCases(t, "T702", []certaintyCase{
		{name: "go embedded mock", path: "a_test.go", src: mocks("mock.Mock", "s.AssertExpectations(t)")},
		{name: "go mock objects", path: "a_test.go", src: mocks("mock.Mock", "mock.AssertExpectationsForObjects(t, s)")},
		{name: "go opaque method with handle", path: "a_test.go", src: mocks("n int", "s.AssertExpectations(t)")},
		{name: "go no verification", path: "a_test.go", fires: true, src: mocks("mock.Mock", "")},
		{name: "kt assertk", path: "src/test/kotlin/ATest.kt", src: kt("import assertk.assertThat\nimport assertk.assertions.isNotNull", "assertThat(x).isNotNull()")},
		{name: "kt unresolved receiver", path: "src/test/kotlin/ATest.kt", cause: "unresolved qualified call", src: kt("import other.verifying", "verifying(x.clock).isNotNull()")},
		{name: "kt receiver without test values", path: "src/test/kotlin/ATest.kt", fires: true, src: kt("import other.schema", "schema(3).build()")},
		{name: "kt no verification", path: "src/test/kotlin/ATest.kt", fires: true, src: kt("", "")},
	})
}

// A factory method returns the tests that hold the checks.
func TestDynamicTestFactoryIsNotMissingChecks(t *testing.T) {
	java := func(annotation string) string {
		return `import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.TestFactory;
class ATest {
  @` + annotation + ` Object runs() {
    Prod p = new Prod();
    p.compute(1);
    return null;
  }
}
`
	}
	kt := func(annotation string) string {
		return `import org.junit.jupiter.api.Test
import org.junit.jupiter.api.TestFactory
class ATest {
  @` + annotation + ` fun runs() {
    val p = Prod()
    p.compute(1)
  }
}
`
	}
	runCertaintyCases(t, "T702", []certaintyCase{
		{name: "java factory", path: "src/test/java/ATest.java", src: java("TestFactory")},
		{name: "java test", path: "src/test/java/ATest.java", fires: true, src: java("Test")},
		{name: "kt factory", path: "src/test/kotlin/ATest.kt", src: kt("TestFactory")},
		{name: "kt test", path: "src/test/kotlin/ATest.kt", fires: true, src: kt("Test")},
	})
}
