package graph

import (
	"slices"
	"testing"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func TestKotlinJUnitAndKotlinTestAssertions(t *testing.T) {
	t.Run("backtick name and kotlin.test assertions", func(t *testing.T) {
		src := `import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertTrue
import kotlin.test.assertNotNull
import kotlin.test.assertFailsWith

class CalcTest {
  @Test
  fun ` + "`computes result and fails on invalid`" + `() {
    val got = f(1)
    assertNotNull(got)
    assertEquals(3, got, "mismatch")
    assertTrue(got > 0)
    assertFailsWith<IllegalArgumentException> { boom() }
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"CalcTest.kt": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		x := tests[0]
		if x.Name != "CalcTest.computes result and fails on invalid" {
			t.Errorf("name = %q, want backtick-unwrapped qualified name", x.Name)
		}
		if x.Framework != "kotlin-test" {
			t.Errorf("framework = %q, want kotlin-test", x.Framework)
		}
		if len(x.Checks) != 4 {
			t.Fatalf("checks = %+v, want 4", x.Checks)
		}
		if x.Checks[0].Kind != "present" || x.Checks[1].Kind != "equal" || x.Checks[2].Kind != "gt" || x.Checks[3].Kind != "throws" {
			t.Errorf("check kinds = [%s, %s, %s, %s], want [present, equal, gt, throws]",
				x.Checks[0].Kind, x.Checks[1].Kind, x.Checks[2].Kind, x.Checks[3].Kind)
		}
		if x.Checks[1].Operands[0].Name != "f" || x.Checks[1].Operands[1].Raw != "3" {
			t.Errorf("equal operands = (%s, %s), want actual=f expected=3",
				x.Checks[1].Operands[0].Name, x.Checks[1].Operands[1].Raw)
		}
	})

	t.Run("named arguments reorder expected and actual", func(t *testing.T) {
		src := `import kotlin.test.Test
import kotlin.test.assertEquals
class NamedArgTest {
  @Test fun check() {
    assertEquals(actual = f(1), expected = 3)
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"NamedArgTest.kt": src})
		if len(tests) != 1 || len(tests[0].Checks) != 1 {
			t.Fatalf("got checks=%+v, want 1", tests)
		}
		c := tests[0].Checks[0]
		if c.Kind != "equal" || c.Operands[0].Name != "f" || c.Operands[1].Raw != "3" {
			t.Errorf("check = %+v, want equal(actual=f, expected=3)", c)
		}
	})

	t.Run("junit4 leading message argument", func(t *testing.T) {
		src := `import org.junit.Test
import org.junit.Assert.assertEquals
class J4MsgTest {
  @Test fun check() {
    assertEquals("mismatch", 3, f(1))
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"J4MsgTest.kt": src})
		if len(tests) != 1 || len(tests[0].Checks) != 1 {
			t.Fatalf("got checks=%+v, want 1", tests)
		}
		c := tests[0].Checks[0]
		if c.Kind != "equal" || c.Operands[0].Name != "f" || c.Operands[1].Raw != "3" {
			t.Errorf("check = %+v, want equal(actual=f, expected=3)", c)
		}
	})

	t.Run("renamed import alias resolves check", func(t *testing.T) {
		src := `import org.junit.jupiter.api.Test as JTest
import kotlin.test.assertEquals as eq
class AliasTest {
  @JTest fun check() {
    eq(3, f(1))
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"AliasTest.kt": src})
		if len(tests) != 1 || len(tests[0].Checks) != 1 {
			t.Fatalf("got tests=%d checks=%+v, want 1", len(tests), tests)
		}
		c := tests[0].Checks[0]
		if c.Kind != "equal" || c.Operands[0].Name != "f" || c.Operands[1].Raw != "3" {
			t.Errorf("check = %+v, want equal(f, 3)", c)
		}
	})
}

func TestKotlinKotestSpecsAndMatchers(t *testing.T) {
	t.Run("StringSpec with shouldBe and shouldThrow", func(t *testing.T) {
		src := `import io.kotest.core.spec.style.StringSpec
import io.kotest.matchers.shouldBe
import io.kotest.assertions.throwables.shouldThrow

class MyStringSpec : StringSpec({
  "computes and throws" {
    f(1) shouldBe 3
    shouldThrow<IllegalStateException> { boom() }
  }
  "skipped case".config(enabled = false) {
    f(1) shouldBe 3
  }
})`
		tests := withTables(t, fw.Builtin(), map[string]string{"MyStringSpec.kt": src})
		if len(tests) != 2 {
			t.Fatalf("got %d tests, want 2", len(tests))
		}
		if tests[0].Name != "MyStringSpec/computes and throws" || tests[0].Skipped {
			t.Errorf("test[0] = name=%q skipped=%v", tests[0].Name, tests[0].Skipped)
		}
		if len(tests[0].Checks) != 2 || tests[0].Checks[0].Kind != "equal" || tests[0].Checks[1].Kind != "throws" {
			t.Fatalf("checks = %+v, want [equal, throws]", tests[0].Checks)
		}
		if tests[0].Checks[0].Operands[0].Name != "f" || tests[0].Checks[0].Operands[1].Raw != "3" {
			t.Errorf("shouldBe operands = (%s, %s), want (f, 3)",
				tests[0].Checks[0].Operands[0].Name, tests[0].Checks[0].Operands[1].Raw)
		}
		if !tests[1].Skipped {
			t.Errorf("expected config(enabled = false) test to be skipped")
		}
	})

	t.Run("FunSpec with beforeEach and xtest", func(t *testing.T) {
		src := `import io.kotest.core.spec.style.FunSpec
import io.kotest.matchers.shouldBe

class MyFunSpec : FunSpec({
  var v = 0
  beforeEach {
    v = f(1)
  }
  test("reads setup") {
    v shouldBe 3
  }
  xtest("skipped") {
    v shouldBe 3
  }
})`
		tests := withTables(t, fw.Builtin(), map[string]string{"MyFunSpec.kt": src})
		if len(tests) != 2 {
			t.Fatalf("got %d tests, want 2", len(tests))
		}
		if tests[0].Skipped || !hasEqualCallLiteral(tests[:1], "f", "3") {
			t.Errorf("FunSpec beforeEach value flow failed: %+v", tests[0].Checks)
		}
		if !tests[1].Skipped {
			t.Errorf("expected xtest to be marked skipped")
		}
	})

	t.Run("DescribeSpec with nested describe, it, and xit", func(t *testing.T) {
		src := `import io.kotest.core.spec.style.DescribeSpec
import io.kotest.matchers.shouldBe

class MyDescribeSpec : DescribeSpec({
  describe("math") {
    it("adds") {
      f(1) shouldBe 3
    }
    xit("disabled") {
      f(1) shouldBe 3
    }
  }
})`
		tests := withTables(t, fw.Builtin(), map[string]string{"MyDescribeSpec.kt": src})
		if len(tests) != 2 {
			t.Fatalf("got %d tests, want 2", len(tests))
		}
		if tests[0].Name != "MyDescribeSpec/math/adds" || tests[0].Skipped {
			t.Errorf("test[0] = name=%q skipped=%v", tests[0].Name, tests[0].Skipped)
		}
		if !hasEqualCallLiteral(tests[:1], "f", "3") {
			t.Errorf("DescribeSpec check failed: %+v", tests[0].Checks)
		}
		if !tests[1].Skipped {
			t.Errorf("expected xit to be marked skipped")
		}
	})

	t.Run("Kotest init block style", func(t *testing.T) {
		src := `import io.kotest.core.spec.style.StringSpec
import io.kotest.matchers.shouldBe

class InitSpec : StringSpec() {
  init {
    "works" {
      f(1) shouldBe 3
    }
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"InitSpec.kt": src})
		if len(tests) != 1 || !hasEqualCallLiteral(tests, "f", "3") {
			t.Fatalf("InitSpec failed: %+v", tests)
		}
	})
}

func TestKotlinSetupRowsAndInheritedUnknown(t *testing.T) {
	t.Run("bare and this property in BeforeEach", func(t *testing.T) {
		src := `import org.junit.jupiter.api.BeforeEach
import org.junit.jupiter.api.Test
import org.junit.jupiter.api.Assertions.assertEquals

class FieldSetupTest {
  private var a: Int = 0
  private var b: Int = 0

  @BeforeEach
  fun setUp() {
    a = f(1)
    this.b = g(2)
  }

  @Test
  fun check() {
    assertEquals(3, a)
    assertEquals(4, this.b)
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"FieldSetupTest.kt": src})
		if len(tests) != 1 || len(tests[0].Checks) != 2 {
			t.Fatalf("got checks=%+v, want 2", tests[0].Checks)
		}
		if tests[0].Checks[0].Operands[0].Name != "f" || tests[0].Checks[1].Operands[0].Name != "g" {
			t.Errorf("setup field flow lost: %+v", tests[0].Checks)
		}
	})

	t.Run("untracked superclass records inherited setup unknown", func(t *testing.T) {
		src := `import org.junit.jupiter.api.Test
import org.junit.jupiter.api.Assertions.assertEquals

class ChildTest : RemoteBaseTest() {
  @Test fun check() {
    assertEquals(3, f(1))
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"ChildTest.kt": src})
		if len(tests) != 1 || !slices.Contains(tests[0].Reasons, "inherited setup") {
			t.Errorf("reasons = %v, want \"inherited setup\"", tests[0].Reasons)
		}
	})

	t.Run("ValueSource expands literal rows", func(t *testing.T) {
		src := `import org.junit.jupiter.params.ParameterizedTest
import org.junit.jupiter.params.provider.ValueSource
import org.junit.jupiter.api.Assertions.assertEquals

class ValRowsTest {
  @ParameterizedTest
  @ValueSource(ints = [1, 2, 3])
  fun check(n: Int) {
    assertEquals(n, f(n))
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"ValRowsTest.kt": src})
		if len(tests) != 3 {
			t.Fatalf("got %d expanded tests, want 3", len(tests))
		}
	})

	t.Run("MethodSource stays unresolved", func(t *testing.T) {
		src := `import org.junit.jupiter.params.ParameterizedTest
import org.junit.jupiter.params.provider.MethodSource
import org.junit.jupiter.api.Assertions.assertEquals

class MethodRowsTest {
  @ParameterizedTest
  @MethodSource("provideCases")
  fun check(n: Int) {
    assertEquals(n, f(n))
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"MethodRowsTest.kt": src})
		if len(tests) != 1 || len(tests[0].Unknowns) == 0 {
			t.Errorf("expected MethodSource to remain unresolved: %+v", tests)
		}
	})
}

func TestKotlinStopBoundariesAndCommonControls(t *testing.T) {
	t.Run("scope function rebinding it stays unresolved", func(t *testing.T) {
		src := `import kotlin.test.Test
import io.kotest.matchers.shouldBe

class ScopeTest {
  @Test fun reboundIt() {
    val x = f(1)
    x.let { it shouldBe 3 }
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"ScopeTest.kt": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		if len(tests[0].Checks) != 0 {
			t.Errorf("rebound it inside let should not bind a check: %+v", tests[0].Checks)
		}
		if len(tests[0].Unknowns) == 0 {
			t.Errorf("expected scope function rebinding it to stay unresolved")
		}
	})

	t.Run("user infix function named shouldBe stays unresolved and reaches its arguments", func(t *testing.T) {
		src := `import kotlin.test.Test
import kotlin.test.assertEquals

infix fun Int.shouldBe(other: Int) {}

class UserInfixTest {
  @Test fun check() {
    val a = f(1)
    val b = g(2)
    a shouldBe 3
    assertEquals(4, b)
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"UserInfixTest.kt": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		x := tests[0]
		if len(x.Checks) != 1 || x.Checks[0].Kind != "equal" || x.Checks[0].Operands[0].Name != "g" {
			t.Fatalf("checks = %+v, want only equal(g, 4)", x.Checks)
		}
		var valA, valB *Value
		for _, op := range x.Operations {
			if op.Name == "f" && len(op.Results) > 0 {
				valA = op.Results[0]
			}
			if op.Name == "g" && len(op.Results) > 0 {
				valB = op.Results[0]
			}
		}
		if valA == nil || valB == nil {
			t.Fatalf("missing f/g operations: %+v", x.Operations)
		}
		if !x.Reached(valA) {
			t.Errorf("expected user infix shouldBe to reach its argument a")
		}
		if x.Reached(valB) {
			t.Errorf("expected user infix shouldBe NOT to reach unrelated value b")
		}
	})

	t.Run("coroutine test builder with opaque dispatcher stays unresolved", func(t *testing.T) {
		src := `import kotlin.test.Test
import io.kotest.matchers.shouldBe

class CoroutineTest {
  @Test fun asyncCheck() {
    runTest(opaqueDispatcher) {
      f(1) shouldBe 3
    }
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"CoroutineTest.kt": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		if len(tests[0].Checks) != 0 {
			t.Errorf("opaque dispatcher runTest should not bind inner checks: %+v", tests[0].Checks)
		}
		if len(tests[0].Unknowns) == 0 {
			t.Errorf("expected coroutine builder with opaque dispatcher to stay unresolved")
		}
	})

	t.Run("unrelated method with same spelling does not bind", func(t *testing.T) {
		src := `import kotlin.test.Test

class UnrelatedTest {
  fun assertEquals(a: Int, b: Int) {}
  @Test fun check() {
    assertEquals(3, f(1))
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"UnrelatedTest.kt": src})
		if len(tests) != 1 || len(tests[0].Checks) != 0 {
			t.Errorf("unrelated local method unexpectedly bound check: %+v", tests)
		}
	})

	t.Run("shadowed handle does not bind", func(t *testing.T) {
		src := `import org.junit.jupiter.api.Test
import org.junit.jupiter.api.Assertions

class ShadowTest {
  @Test fun check() {
    val Assertions = customHelper()
    Assertions.assertEquals(3, f(1))
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"ShadowTest.kt": src})
		if len(tests) != 1 || len(tests[0].Checks) != 0 {
			t.Errorf("shadowed Assertions handle unexpectedly bound check: %+v", tests)
		}
	})

	t.Run("message-only argument does not fabricate operand", func(t *testing.T) {
		src := `import kotlin.test.Test
import kotlin.test.assertEquals

class ShortArgTest {
  @Test fun check() {
    assertEquals("only one arg")
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"ShortArgTest.kt": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		for _, c := range tests[0].Checks {
			if c.Kind == "equal" {
				t.Errorf("message-only arg unexpectedly produced equal check: %+v", c)
			}
		}
	})

	t.Run("fatal check followed by unreachable check", func(t *testing.T) {
		src := `import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.fail

class FatalReachTest {
  @Test fun check() {
    fail("stop")
    assertEquals(3, f(1))
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"FatalReachTest.kt": src})
		if len(tests) != 1 || hasPathWithEqualCheck(tests) {
			t.Errorf("equal check after fail() should be unreachable: %+v", tests[0].Paths)
		}
	})

	t.Run("skip annotations", func(t *testing.T) {
		for name, src := range map[string]string{
			"kotlin.test Ignore": "import kotlin.test.Ignore\nimport kotlin.test.Test\nclass STest { @Ignore @Test fun a() {} }",
			"junit5 Disabled":    "import org.junit.jupiter.api.Disabled\nimport org.junit.jupiter.api.Test\nclass STest { @Disabled @Test fun a() {} }",
			"junit4 Ignore":      "import org.junit.Ignore\nimport org.junit.Test\nclass STest { @Ignore @Test fun a() {} }",
		} {
			t.Run(name, func(t *testing.T) {
				tests := withTables(t, fw.Builtin(), map[string]string{"STest.kt": src})
				if len(tests) != 1 || !tests[0].Skipped {
					t.Errorf("%s: tests=%+v, want 1 skipped test", name, tests)
				}
			})
		}
	})
}
