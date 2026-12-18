package graph

import (
	"slices"
	"testing"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func TestCSharpOperandOrderAndEquivalence(t *testing.T) {
	cases := []struct {
		name string
		src  string
		fw   string
	}{
		{
			name: "xunit expected first",
			fw:   "xunit",
			src: `using Xunit;
public class XunitOrderTests {
  [Fact] public void Check() { Assert.Equal(3, f(1)); }
}`,
		},
		{
			name: "xunit ambient global using",
			fw:   "xunit",
			src: `namespace App.Tests;
public class AmbientXunitTests {
  [Fact] public void Check() { Assert.Equal(3, f(1)); }
}`,
		},
		{
			name: "nunit classic expected first",
			fw:   "nunit",
			src: `using NUnit.Framework;
public class NUnitOrderTests {
  [Test] public void Check() { Assert.AreEqual(3, f(1), "mismatch"); }
}`,
		},
		{
			name: "nunit Assert.That actual first",
			fw:   "nunit",
			src: `using NUnit.Framework;
public class NUnitThatTests {
  [Test] public void Check() { Assert.That(f(1), Is.EqualTo(3)); }
}`,
		},
		{
			name: "mstest expected first",
			fw:   "mstest",
			src: `using Microsoft.VisualStudio.TestTools.UnitTesting;
public class MSTestOrderTests {
  [TestMethod] public void Check() { Assert.AreEqual(3, f(1), "mismatch"); }
}`,
		},
		{
			name: "shouldly actual first",
			fw:   "shouldly+xunit",
			src: `using Xunit;
using Shouldly;
public class ShouldlyOrderTests {
  [Fact] public void Check() { f(1).ShouldBe(3, "mismatch"); }
}`,
		},
		{
			name: "fluentassertions actual first",
			fw:   "fluentassertions+xunit",
			src: `using Xunit;
using FluentAssertions;
public class FluentOrderTests {
  [Fact] public void Check() { f(1).Should().Be(3, "mismatch"); }
}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tests := withTables(t, fw.Builtin(), map[string]string{"OrderTests.cs": tc.src})
			if len(tests) != 1 {
				t.Fatalf("got %d tests, want 1", len(tests))
			}
			x := tests[0]
			if tc.fw != "" && x.Framework != tc.fw {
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

func TestCSharpConstraintsChainsAndThrows(t *testing.T) {
	t.Run("nunit constraints and negation", func(t *testing.T) {
		src := `using NUnit.Framework;
public class ConstraintTests {
  [Test] public void Check() {
    Assert.That(f(1), Is.Not.Null);
    Assert.That(g(1), Does.Contain("ok"));
    Assert.That(h(1), Has.Count.EqualTo(2));
    Assert.That(() => risky(), Throws.TypeOf<System.InvalidOperationException>());
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"ConstraintTests.cs": src})
		if len(tests) != 1 || len(tests[0].Checks) != 4 {
			t.Fatalf("got tests=%d checks=%+v, want 4", len(tests), tests[0].Checks)
		}
		got := []string{tests[0].Checks[0].Kind, tests[0].Checks[1].Kind, tests[0].Checks[2].Kind, tests[0].Checks[3].Kind}
		want := []string{"present", "contains", "length", "throws"}
		if !slices.Equal(got, want) {
			t.Errorf("check kinds = %v, want %v", got, want)
		}
	})

	t.Run("fluentassertions chained with And", func(t *testing.T) {
		src := `using Xunit;
using FluentAssertions;
public class FluentChainTests {
  [Fact] public void Check() {
    f(1).Should().NotBeNull().And.Be(3);
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"FluentChainTests.cs": src})
		if len(tests) != 1 || len(tests[0].Checks) != 2 {
			t.Fatalf("got checks=%+v, want 2", tests[0].Checks)
		}
		if tests[0].Checks[0].Kind != "present" || tests[0].Checks[1].Kind != "equal" {
			t.Errorf("check kinds = (%s, %s), want (present, equal)", tests[0].Checks[0].Kind, tests[0].Checks[1].Kind)
		}
		if tests[0].Checks[1].Operands[0].Name != "f" || tests[0].Checks[1].Operands[1].Raw != "3" {
			t.Errorf("equal operands = (%s, %s), want (f, 3)", tests[0].Checks[1].Operands[0].Name, tests[0].Checks[1].Operands[1].Raw)
		}
	})

	t.Run("Assert.Throws and Should.Throw", func(t *testing.T) {
		src := `using Xunit;
using Shouldly;
public class ThrowsTests {
  [Fact] public void Check() {
    Assert.Throws<System.ArgumentException>(() => risky());
    Should.Throw<System.InvalidOperationException>(() => risky2());
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"ThrowsTests.cs": src})
		if len(tests) != 1 || len(tests[0].Checks) != 2 {
			t.Fatalf("got checks=%+v, want 2", tests[0].Checks)
		}
		if tests[0].Checks[0].Kind != "throws" || tests[0].Checks[1].Kind != "throws" {
			t.Errorf("check kinds = (%s, %s), want (throws, throws)", tests[0].Checks[0].Kind, tests[0].Checks[1].Kind)
		}
	})
}

func TestCSharpSetupScopeAndStopBoundaries(t *testing.T) {
	t.Run("constructor and SetUp field flow", func(t *testing.T) {
		src := `using NUnit.Framework;
public class SetupFlowTests {
  private int _a;
  private int _b;
  public SetupFlowTests() { _a = f(1); }
  [SetUp] public void Init() { this._b = g(2); }
  [Test] public void Check() {
    Assert.AreEqual(3, _a);
    Assert.AreEqual(4, this._b);
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"SetupFlowTests.cs": src})
		if len(tests) != 1 || len(tests[0].Checks) != 2 {
			t.Fatalf("got checks=%+v, want 2", tests[0].Checks)
		}
		if tests[0].Checks[0].Operands[0].Name != "f" || tests[0].Checks[1].Operands[0].Name != "g" {
			t.Errorf("setup field flow lost: %+v", tests[0].Checks)
		}
	})

	t.Run("IDisposable base does not trigger inherited setup unknown", func(t *testing.T) {
		src := `using Xunit;
public class DisposableTests : IDisposable {
  [Fact] public void Check() { Assert.Equal(3, f(1)); }
  public void Dispose() {}
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"DisposableTests.cs": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		for _, u := range tests[0].Unknowns {
			if u.Reason == "inherited setup" {
				t.Errorf("IDisposable should not produce inherited setup unknown: %+v", tests[0].Unknowns)
			}
		}
	})

	t.Run("partial class stays unresolved", func(t *testing.T) {
		src := `using Xunit;
public partial class SplitTests {
  [Fact] public void Check() { Assert.Equal(3, f(1)); }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"SplitTests.cs": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		found := false
		for _, u := range tests[0].Unknowns {
			if u.Reason == "partial class" {
				found = true
			}
		}
		if !found {
			t.Errorf("expected partial class unknown, got %+v", tests[0].Unknowns)
		}
	})

	t.Run("look-alike extension method stays unresolved while other checks stand", func(t *testing.T) {
		src := `using Xunit;
public class LookAlikeTests {
  [Fact] public void Check() {
    var x = f(1);
    var y = g(2);
    x.ShouldMatchCustom(3);
    Assert.Equal(4, y);
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"LookAlikeTests.cs": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		// Only Assert.Equal(4, y) should be a check; x.ShouldMatchCustom(3) must stay unresolved.
		if len(tests[0].Checks) != 1 {
			t.Fatalf("got %d checks (%+v), want 1 (look-alike extension method must not bind)", len(tests[0].Checks), tests[0].Checks)
		}
		if tests[0].Checks[0].Operands[0].Name != "g" || tests[0].Checks[0].Operands[1].Raw != "4" {
			t.Errorf("standing check = %+v, want equal(g, 4)", tests[0].Checks[0])
		}
		if len(tests[0].Unknowns) == 0 {
			t.Errorf("expected unresolved call unknown for look-alike extension method")
		}
	})
}

func TestCSharpDeclaredRowsAndStopBoundaries(t *testing.T) {
	t.Run("nunit TestCase rows", func(t *testing.T) {
		src := `using NUnit.Framework;
public class NUnitRowTests {
  [TestCase(1, 2)]
  [TestCase(3, 4)]
  public void Check(int a, int b) { Assert.AreEqual(b, f(a)); }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"NUnitRowTests.cs": src})
		if len(tests) != 2 || !hasEqualCallLiteral(tests, "f", "2") || !hasEqualCallLiteral(tests, "f", "4") {
			t.Fatalf("expected 2 instantiated TestCase rows, got %d tests", len(tests))
		}
	})

	t.Run("mstest DataRow rows", func(t *testing.T) {
		src := `using Microsoft.VisualStudio.TestTools.UnitTesting;
public class MSTestRowTests {
  [DataTestMethod]
  [DataRow(1, 2)]
  [DataRow(3, 4)]
  public void Check(int a, int b) { Assert.AreEqual(b, f(a)); }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"MSTestRowTests.cs": src})
		if len(tests) != 2 || !hasEqualCallLiteral(tests, "f", "2") || !hasEqualCallLiteral(tests, "f", "4") {
			t.Fatalf("expected 2 instantiated DataRow rows, got %d tests", len(tests))
		}
	})

	t.Run("xunit MemberData and ClassData stay unknown", func(t *testing.T) {
		src := `using Xunit;
public class DynamicRowTests {
  [Theory]
  [MemberData(nameof(Cases))]
  public void FromMember(int a) { Assert.Equal(3, f(a)); }

  [Theory]
  [ClassData(typeof(MyData))]
  public void FromClass(int a) { Assert.Equal(3, f(a)); }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"DynamicRowTests.cs": src})
		if len(tests) != 2 {
			t.Fatalf("got %d tests, want 2", len(tests))
		}
		for _, tc := range tests {
			if len(tc.Unknowns) == 0 {
				t.Errorf("%s: expected unknown for dynamic row provider", tc.Name)
			}
		}
	})
}

func TestCSharpCommonControls(t *testing.T) {
	t.Run("renamed import positive and non-framework alias control", func(t *testing.T) {
		pos := `using Xunit;
using XAssert = Xunit.Assert;
public class AliasPosTests {
  [Fact] public void Check() { XAssert.Equal(3, f(1)); }
}`
		ctrl := `using Xunit;
using Assert = MyCustom.Assert;
public class AliasCtrlTests {
  [Fact] public void Check() { Assert.Equal(3, f(1)); }
}`
		posTests := withTables(t, fw.Builtin(), map[string]string{"AliasPosTests.cs": pos})
		if !hasEqualCallLiteral(posTests, "f", "3") {
			t.Errorf("renamed framework import XAssert.Equal should bind")
		}
		ctrlTests := withTables(t, fw.Builtin(), map[string]string{"AliasCtrlTests.cs": ctrl})
		if hasEqualCallLiteral(ctrlTests, "f", "3") {
			t.Errorf("non-framework alias MyCustom.Assert must not bind")
		}
	})

	t.Run("unrelated method with same spelling and local class shadowing", func(t *testing.T) {
		src := `using Xunit;
public class Assert {
  public static void Equal(int a, int b) {}
}
public class SpellingTests {
  [Fact] public void Check() {
    Assert.Equal(3, f(1));
    helper.Equal(3, f(1));
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"SpellingTests.cs": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		if len(tests[0].Checks) != 0 {
			t.Errorf("shadowed Assert and helper.Equal must not bind as checks: %+v", tests[0].Checks)
		}
	})

	t.Run("shadowed Assert handle in local scope", func(t *testing.T) {
		src := `using Xunit;
public class ShadowHandleTests {
  [Fact] public void Check() {
    var Assert = helper;
    Assert.Equal(3, f(1));
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"ShadowHandleTests.cs": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		if len(tests[0].Checks) != 0 {
			t.Errorf("locally shadowed Assert variable must not bind as check: %+v", tests[0].Checks)
		}
	})

	t.Run("message-only argument does not swap operands", func(t *testing.T) {
		src := `using Xunit;
public class MessageTests {
  [Fact] public void Check() {
    Assert.True(f(1) == 3, "expected 3");
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"MessageTests.cs": src})
		if !hasEqualCallLiteral(tests, "f", "3") {
			t.Errorf("Assert.True(f(1) == 3, msg) should decompose to equal(f, 3)")
		}
	})

	t.Run("fatal check followed by unreachable check", func(t *testing.T) {
		src := `using Xunit;
public class FatalUnreachableTests {
  [Fact] public void Check() {
    Assert.Fail("boom");
    Assert.Equal(3, f(1));
  }
}`
		tests := withTables(t, fw.Builtin(), map[string]string{"FatalUnreachableTests.cs": src})
		if len(tests) != 1 || hasPathWithEqualCheck(tests) {
			t.Errorf("check after fatal Assert.Fail must not be reachable on any path")
		}
	})

	t.Run("skipped tests across frameworks", func(t *testing.T) {
		cases := map[string]string{
			"XunitSkipTests.cs": `using Xunit;
public class XunitSkipTests {
  [Fact(Skip = "broken")] public void A() { Assert.Equal(3, f(1)); }
}`,
			"NUnitIgnoreTests.cs": `using NUnit.Framework;
public class NUnitIgnoreTests {
  [Test] [Ignore("broken")] public void A() { Assert.AreEqual(3, f(1)); }
}`,
			"MSTestIgnoreTests.cs": `using Microsoft.VisualStudio.TestTools.UnitTesting;
public class MSTestIgnoreTests {
  [TestMethod] [Ignore] public void A() { Assert.AreEqual(3, f(1)); }
}`,
		}
		for path, src := range cases {
			tests := withTables(t, fw.Builtin(), map[string]string{path: src})
			if len(tests) != 1 || !tests[0].Skipped {
				t.Errorf("%s: expected 1 skipped test, got %+v", path, tests)
			}
		}
	})
}
