package graph

import (
	"slices"
	"testing"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func TestJavaOperandOrderByImport(t *testing.T) {
	cases := []struct {
		name string
		src  string
		fw   string
	}{
		{
			name: "junit4 expected first",
			fw:   "junit4",
			src: `import org.junit.Test;
import static org.junit.Assert.assertEquals;
public class J4Test {
  @Test public void check() { assertEquals(3, f(1)); }
}`,
		},
		{
			name: "junit4 leading message",
			fw:   "junit4",
			src: `import org.junit.Test;
import static org.junit.Assert.assertEquals;
public class J4MsgTest {
  @Test public void check() { assertEquals("mismatch", 3, f(1)); }
}`,
		},
		{
			name: "junit5 expected first",
			fw:   "junit5",
			src: `import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
class J5Test {
  @Test void check() { assertEquals(3, f(1), "mismatch"); }
}`,
		},
		{
			name: "junit5 qualified Assertions",
			fw:   "junit5",
			src: `import org.junit.jupiter.api.Assertions;
import org.junit.jupiter.api.Test;
class J5QualTest {
  @Test void check() { Assertions.assertEquals(3, f(1)); }
}`,
		},
		{
			name: "testng actual first",
			fw:   "testng",
			src: `import org.testng.annotations.Test;
import static org.testng.Assert.assertEquals;
public class NGTest {
  @Test public void check() { assertEquals(f(1), 3, "mismatch"); }
}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tests := withTables(t, fw.Builtin(), map[string]string{"OrderTest.java": tc.src})
			if len(tests) != 1 {
				t.Fatalf("got %d tests, want 1", len(tests))
			}
			x := tests[0]
			if x.Framework != tc.fw {
				t.Errorf("framework = %q, want %q", x.Framework, tc.fw)
			}
			if len(x.Checks) != 1 {
				t.Fatalf("checks = %+v, want 1", x.Checks)
			}
			c := x.Checks[0]
			if c.Kind != "equal" || len(c.Operands) != 2 {
				t.Fatalf("check = %+v, want equal with 2 operands", c)
			}
			if c.Operands[0].Name != "f" || c.Operands[1].Raw != "3" {
				t.Errorf("operands = (%s, %s), want actual=f expected=3", c.Operands[0].Name, c.Operands[1].Raw)
			}
		})
	}
}

func TestJavaFluentAndHamcrestChains(t *testing.T) {
	t.Run("assertj chained", func(t *testing.T) {
		src := `import org.junit.jupiter.api.Test;
import static org.assertj.core.api.Assertions.assertThat;
class AJTest {
  @Test void check() {
    assertThat(f(1)).as("result").isNotNull().isEqualTo(3);
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"AJTest.java": src})
		if len(tests) != 1 || len(tests[0].Checks) != 2 {
			t.Fatalf("got tests=%d checks=%+v, want 2 checks", len(tests), tests[0].Checks)
		}
		if tests[0].Checks[0].Kind != "present" || tests[0].Checks[1].Kind != "equal" {
			t.Errorf("check kinds = (%s, %s), want (present, equal)", tests[0].Checks[0].Kind, tests[0].Checks[1].Kind)
		}
		if tests[0].Checks[1].Operands[0].Name != "f" || tests[0].Checks[1].Operands[1].Raw != "3" {
			t.Errorf("equal operands = (%s, %s), want (f, 3)", tests[0].Checks[1].Operands[0].Name, tests[0].Checks[1].Operands[1].Raw)
		}
	})

	t.Run("assertj throws", func(t *testing.T) {
		src := `import org.junit.jupiter.api.Test;
import static org.assertj.core.api.Assertions.assertThatThrownBy;
class AJThrowsTest {
  @Test void check() {
    assertThatThrownBy(() -> risky()).isInstanceOf(IllegalArgumentException.class);
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"AJThrowsTest.java": src})
		if len(tests) != 1 || len(tests[0].Checks) != 1 || tests[0].Checks[0].Kind != "throws" {
			t.Fatalf("got checks=%+v, want throws", tests[0].Checks)
		}
	})

	t.Run("truth with message", func(t *testing.T) {
		src := `import org.junit.jupiter.api.Test;
import static com.google.common.truth.Truth.assertWithMessage;
class TruthMsgTest {
  @Test void check() {
    assertWithMessage("count").that(f(1)).isGreaterThan(0);
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"TruthMsgTest.java": src})
		if len(tests) != 1 || len(tests[0].Checks) != 1 {
			t.Fatalf("got checks=%+v, want 1", tests[0].Checks)
		}
		c := tests[0].Checks[0]
		if c.Kind != "gt" || c.Operands[0].Name != "f" || c.Operands[1].Raw != "0" {
			t.Errorf("check = %+v, want gt(f, 0)", c)
		}
	})

	t.Run("hamcrest nested combinators", func(t *testing.T) {
		src := `import org.junit.jupiter.api.Test;
import static org.hamcrest.MatcherAssert.assertThat;
import static org.hamcrest.Matchers.*;
class HamTest {
  @Test void check() {
    assertThat("msg", f(1), is(equalTo(3)));
    assertThat(g(1), is(not(nullValue())));
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"HamTest.java": src})
		if len(tests) != 1 || len(tests[0].Checks) != 2 {
			t.Fatalf("got checks=%+v, want 2", tests[0].Checks)
		}
		c0, c1 := tests[0].Checks[0], tests[0].Checks[1]
		if c0.Kind != "equal" || c0.Operands[0].Name != "f" || c0.Operands[1].Raw != "3" {
			t.Errorf("c0 = %+v, want equal(f, 3)", c0)
		}
		if c1.Kind != "present" || c1.Operands[0].Name != "g" {
			t.Errorf("c1 = %+v, want present(g)", c1)
		}
	})
}

func TestJavaSetupScopeAndInheritedUnknown(t *testing.T) {
	t.Run("bare field and this field in BeforeEach", func(t *testing.T) {
		src := `import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
class FieldSetupTest {
  private int a;
  private int b;

  @BeforeEach void setUp() {
    a = f(1);
    this.b = g(2);
  }

  @Test void check() {
    assertEquals(3, a);
    assertEquals(4, this.b);
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"FieldSetupTest.java": src})
		if len(tests) != 1 || len(tests[0].Checks) != 2 {
			t.Fatalf("got checks=%+v, want 2", tests[0].Checks)
		}
		if tests[0].Checks[0].Operands[0].Name != "f" || tests[0].Checks[1].Operands[0].Name != "g" {
			t.Errorf("setup field flow lost: %+v", tests[0].Checks)
		}
	})

	t.Run("untracked superclass stays unknown", func(t *testing.T) {
		src := `import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
class ChildTest extends RemoteBaseTest {
  @Test void check() {
    assertEquals(3, f(1));
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"ChildTest.java": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		if !slices.Contains(tests[0].Reasons, "inherited setup") {
			t.Errorf("reasons = %v, want \"inherited setup\"", tests[0].Reasons)
		}
	})
}

func TestJavaDeclaredRowsAndCountercases(t *testing.T) {
	t.Run("ValueSource expands rows", func(t *testing.T) {
		src := `import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.ValueSource;
import static org.junit.jupiter.api.Assertions.assertEquals;
class ValRowsTest {
  @ParameterizedTest
  @ValueSource(ints = {1, 2, 3})
  void check(int n) {
    assertEquals(n, f(n));
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"ValRowsTest.java": src})
		if len(tests) != 3 {
			t.Fatalf("got %d expanded tests, want 3", len(tests))
		}
	})

	t.Run("MethodSource stays unresolved", func(t *testing.T) {
		src := `import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.MethodSource;
import static org.junit.jupiter.api.Assertions.assertEquals;
class MethodRowsTest {
  @ParameterizedTest
  @MethodSource("provideCases")
  void check(int n) {
    assertEquals(n, f(n));
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"MethodRowsTest.java": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		if len(tests[0].Unknowns) == 0 {
			t.Errorf("expected MethodSource to remain unresolved")
		}
	})
}

func TestJavaUnresolvedCountercasesAndDefaultCallModel(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "project-local class named Assert",
			src: `import org.junit.jupiter.api.Test;
class Assert {
  static void assertEquals(int a, int b) {}
}
class LocalAssertTest {
  @Test void check() {
    Assert.assertEquals(3, f(1));
  }
}`,
		},
		{
			name: "unresolved static import",
			src: `import org.junit.jupiter.api.Test;
import static com.example.UnknownAssert.assertEquals;
class UnresolvedStaticTest {
  @Test void check() {
    assertEquals(3, f(1));
  }
}`,
		},
		{
			name: "custom AssertJ assertion class",
			src: `import org.junit.jupiter.api.Test;
import static com.example.MyAssertions.assertThat;
class CustomAssertJTest {
  @Test void check() {
    assertThat(f(1)).isEqualTo(3);
  }
}`,
		},
		{
			name: "ambiguous static wildcard imports",
			src: `import org.junit.jupiter.api.Test;
import static org.junit.Assert.*;
import static org.testng.Assert.*;
class AmbiguousWildcardTest {
  @Test void check() {
    assertEquals(3, f(1));
  }
}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tests := withTables(t, fw.Builtin(), map[string]string{"CounterTest.java": tc.src})
			if len(tests) != 1 {
				t.Fatalf("got %d tests, want 1", len(tests))
			}
			if len(tests[0].Checks) != 0 {
				t.Errorf("countercase unexpectedly bound check: %+v", tests[0].Checks)
			}
		})
	}

	t.Run("unknown call reaches only its arguments", func(t *testing.T) {
		src := `import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;
class ReachTest {
  @Test void check() {
    int a = f(1);
    int b = g(2);
    mysteryHelper(a);
    assertEquals(3, b);
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"ReachTest.java": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		x := tests[0]
		if len(x.Checks) != 1 || x.Checks[0].Kind != "equal" {
			t.Fatalf("checks = %+v, want 1 equal check", x.Checks)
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
			t.Errorf("expected unknown call to reach its argument a")
		}
		if x.Reached(valB) {
			t.Errorf("expected unknown call NOT to reach unrelated value b")
		}
	})

	t.Run("non-test method in test file not discovered as test", func(t *testing.T) {
		src := `class HelperOnlyTest {
  void helperMethod() {
    int x = 1;
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"HelperOnlyTest.java": src})
		if len(tests) != 0 {
			t.Fatalf("got %d tests, want 0", len(tests))
		}
	})

	t.Run("skip annotations", func(t *testing.T) {
		for name, src := range map[string]string{
			"junit4 Ignore": `import org.junit.Ignore;
import org.junit.Test;
public class STest { @Ignore @Test public void a() {} }`,
			"junit5 Disabled": `import org.junit.jupiter.api.Disabled;
import org.junit.jupiter.api.Test;
class STest { @Disabled @Test void a() {} }`,
			"testng enabled false": `import org.testng.annotations.Test;
public class STest { @Test(enabled = false) public void a() {} }`,
		} {
			t.Run(name, func(t *testing.T) {
				tests := withTables(t, fw.Builtin(), map[string]string{"STest.java": src})
				if len(tests) != 1 || !tests[0].Skipped {
					t.Errorf("%s: tests=%+v, want 1 skipped test", name, tests)
				}
			})
		}
	})
}
