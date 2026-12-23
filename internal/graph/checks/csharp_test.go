package checks

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// csharpNames stands for the resolver. A name is a type of the namespaces that the
// file uses, and a member is never in scope by itself. A namespace can add methods
// to any value.
type csharpNames struct {
	fake
	types   []string
	extends []string
}

func (c csharpNames) Identity(n syntax.Node) resolve.Identity {
	switch n.Kind() {
	case syntax.Call:
		return c.Identity(n.One(syntax.PartCallee))
	case syntax.Member:
		of := c.Identity(n.One(syntax.PartObject))
		if of.Outcome != resolve.External {
			name := n.One(syntax.PartName).Name()
			for _, namespace := range c.extends {
				if frameworks.Builtin().Extends("cs", namespace, name) {
					return resolve.Identity{Outcome: resolve.External, Module: namespace, Members: []string{name}}
				}
			}
		}
		return c.Member(of, n)
	case syntax.Type:
		return c.Identity(n.One(syntax.PartName))
	case syntax.Name:
		for _, t := range c.types {
			if namespace, ok := strings.CutSuffix(t, "."+n.Name()); ok {
				return resolve.Identity{Outcome: resolve.External, Module: namespace, Members: []string{n.Name()}}
			}
		}
	}
	return resolve.Identity{}
}

const csharpFile = `using System;
using Xunit;
using NUnit.Framework;
using NUnit.Framework.Legacy;
using Microsoft.VisualStudio.TestTools.UnitTesting;
class CartTest {
	void It(object x, object y, Func<int> f) { HERE; }
}
`

func TestXunitRows(t *testing.T) {
	t.Parallel()
	readsAll(t, "cs", csharpFile, "", csharpNames{types: []string{"Xunit.Assert", "Xunit.Record", "System.StringComparison"}}, []reading{
		{`Assert.True(x)`, "truthy(x)"},
		{`Assert.False(x, "why")`, "falsy(x message:why)"},
		{`Assert.Equal(3, x)`, "equal deep method(x expected:3)"},
		{`Assert.Equal(actual: x, expected: 3)`, "equal deep method(x expected:3)"},
		{`Assert.NotEqual(3, x)`, "not_equal deep method(x expected:3)"},
		{`Assert.Equal(3.1, x, 1)`, "equal close(x expected:3.1 tolerance:1)"},
		{`Assert.Equal(3.1, x, 0.1)`, "equal close(x expected:3.1 tolerance:0.1)"},
		{`Assert.Equal(3.1, x, y)`, "(x)?"},
		{`Assert.Equal("a", x, ignoreCase: true)`, "equal ignores_case(x expected:a)"},
		{`Assert.Equal("a", x, ignoreCase: false)`, "equal(x expected:a)"},
		{`Assert.Equal("a", x, ignoreLineEndingDifferences: true)`, "equal normalized(x expected:a)"},
		{`Assert.StrictEqual(3, x)`, "equal method(x expected:3)"},
		{`Assert.Equivalent(y, x)`, "superset deep partial same_size ignores_order(x expected:y)"},
		{`Assert.Equivalent(y, x, true)`, "equal deep ignores_order(x expected:y)"},
		{`Assert.Same(y, x)`, "identity(x expected:y)"},
		{`Assert.NotSame(y, x)`, "nonidentity(x expected:y)"},
		{`Assert.Null(x)`, "absent(x)"},
		{`Assert.NotNull(x)`, "present(x)"},
		{`Assert.Contains("a", x)`, "contains culture(x expected:a) assumed"},
		{`Assert.Contains(3, x)`, "contains deep method(x expected:3) assumed"},
		{`Assert.Contains(x, n => n > 3)`, "contains(x predicate:lambda)"},
		{`Assert.DoesNotContain("a", x)`, "excludes culture(x expected:a) assumed"},
		{`Assert.Contains("a", x, StringComparison.Ordinal)`, "contains(x expected:a)"},
		{`Assert.Contains("a", x, StringComparison.OrdinalIgnoreCase)`, "contains ignores_case(x expected:a)"},
		{`Assert.StartsWith("a", x)`, "prefix culture(x expected:a)"},
		{`Assert.EndsWith("a", x)`, "suffix culture(x expected:a)"},
		{`Assert.Matches("a+", x)`, "pattern(x expected:a+)"},
		{`Assert.DoesNotMatch("a+", x)`, "not pattern(x expected:a+)"},
		{`Assert.Empty(x)`, "empty(x)"},
		{`Assert.NotEmpty(x)`, "nonempty(x)"},
		{`Assert.Single(x)`, "equal(x expected:1)"},
		{`Assert.InRange(x, 1, 3)`, "within(x bound:1 bound:3)"},
		{`Assert.NotInRange(x, 1, 3)`, "outside(x bound:1 bound:3)"},
		{`Assert.IsType<string>(x)`, "type(x expected:string)"},
		{`Assert.IsType<string>(x, exactMatch: false)`, "type(x expected:string)"},
		{`Assert.IsNotType<string>(x)`, "not type(x expected:string)"},
		{`Assert.IsAssignableFrom<string>(x)`, "type(x expected:string)"},
		{`Assert.Throws<ArgumentException>(() => f())`, "must_fail exact(lambda failure:ArgumentException)"},
		{`Assert.ThrowsAny<ArgumentException>(() => f())`, "must_fail subtype(lambda failure:ArgumentException)"},
		{`Assert.Throws(typeof(ArgumentException), () => f())`, "must_fail exact(lambda failure:ArgumentException)"},
		{`Assert.Throws<ArgumentException>("name", () => f())`, "must_fail exact(lambda arguments:name failure:ArgumentException)?"},
		{`Assert.All(x, n => Assert.Equal(3, n))`, "holds_checks(lambda arguments:x)"},
		{`Assert.Multiple(() => Assert.Null(x), () => Assert.Null(y))`, "holds_checks(lambda other:lambda)"},
		{`Assert.Raises<EventArgs>(h => {}, h => {}, () => f())`, "holds_checks(lambda arguments:lambda arguments:lambda)?"},
	})
}

var nunitTypes = []string{
	"NUnit.Framework.Assert", "NUnit.Framework.Is", "NUnit.Framework.Has", "NUnit.Framework.Does", "NUnit.Framework.Throws", "NUnit.Framework.Contains",
	"NUnit.Framework.Legacy.ClassicAssert", "NUnit.Framework.StringAssert", "NUnit.Framework.CollectionAssert",
}

func TestNUnitRows(t *testing.T) {
	t.Parallel()
	readsAll(t, "cs", csharpFile, "", csharpNames{types: nunitTypes}, []reading{
		{`Assert.That(x)`, "truthy(x) assumed"},
		{`Assert.That(x, "why")`, "truthy(x message:why) assumed"},
		{`Assert.That(x, Is.EqualTo(3))`, "equal deep method(x expected:3) assumed"},
		{`Assert.That(x, Is.EqualTo(3), "why")`, "equal deep method(x expected:3 item:why) assumed"},
		{`Assert.That(x, Is.Not.EqualTo(3))`, "not_equal deep method(x expected:3) assumed"},
		{`Assert.That(x, Is.EqualTo(3).Within(0.1))`, "equal close(x expected:3 tolerance:0.1) assumed"},
		{`Assert.That(x, Is.EqualTo(3).Within(1).Percent)`, "(x matcher:{equal close(- expected:3 tolerance:1); ?}) assumed"},
		{`Assert.That(x, Is.EqualTo("a").IgnoreCase)`, "equal deep culture ignores_case(x expected:a) assumed"},
		{`Assert.That(x, Is.Null)`, "absent(x) assumed"},
		{`Assert.That(x, Is.Not.Null)`, "present(x) assumed"},
		{`Assert.That(x, Is.True)`, "truthy(x) assumed"},
		{`Assert.That(x, Is.Empty)`, "empty(x) assumed"},
		{`Assert.That(x, Is.GreaterThan(3))`, "gt(x bound:3) assumed"},
		{`Assert.That(x, Is.AtLeast(3))`, "ge(x bound:3) assumed"},
		{`Assert.That(x, Is.InRange(1, 3))`, "within(x bound:1 bound:3) assumed"},
		{`Assert.That(x, Is.GreaterThan(1).And.LessThan(3))`, "(x matcher:{gt(- bound:1); lt(- bound:3)}) assumed"},
		{`Assert.That(x, Is.SameAs(y))`, "identity(x expected:y) assumed"},
		{`Assert.That(x, Is.TypeOf<string>())`, "type(x expected:string) assumed"},
		{`Assert.That(x, Is.InstanceOf(typeof(string)))`, "type(x expected:string) assumed"},
		{`Assert.That(x, Is.All.GreaterThan(3))`, "gt each(x bound:3) assumed"},
		{`Assert.That(x, Has.Count.EqualTo(3))`, "equal deep method size(x expected:3) assumed"},
		{`Assert.That(x, Has.Exactly(3).Items)`, "equal(x expected:3) assumed"},
		{`Assert.That(x, Has.Exactly(2).GreaterThan(3))`, "(x)? assumed"},
		{`Assert.That(x, Has.Some.EqualTo(3))`, "contains deep method(x expected:3) assumed"},
		{`Assert.That(x, Has.None.EqualTo(3))`, "excludes deep method(x expected:3) assumed"},
		{`Assert.That(x, Has.Some.GreaterThan(3))`, "(x)? assumed"},
		{`Assert.That(x, Has.Member(3))`, "contains deep method(x expected:3) assumed"},
		{`Assert.That(x, Has.Property("Name").EqualTo(3))`, "(x matcher:{?}) assumed"},
		{`Assert.That(x, Does.Contain("a"))`, "contains culture(x expected:a) assumed"},
		{`Assert.That(x, Does.Not.Contain("a"))`, "excludes culture(x expected:a) assumed"},
		{`Assert.That(x, Does.StartWith("a").IgnoreCase)`, "prefix culture ignores_case(x expected:a) assumed"},
		{`Assert.That(x, Does.Match("a+"))`, "pattern(x expected:a+) assumed"},
		{`Assert.That(x, Contains.Substring("a"))`, "contains culture(x expected:a) assumed"},
		{`Assert.That(() => f(), Is.EqualTo(3))`, "equal deep method(lambda called expected:3)"},
		{`Assert.That(() => f(), Throws.TypeOf<ArgumentException>())`, "must_fail exact(lambda called failure:ArgumentException)"},
		{`Assert.That(() => f(), Throws.ArgumentNullException)`, "must_fail exact(lambda called failure:System.ArgumentNullException)"},
		{`Assert.That(() => f(), Throws.Exception.With.Message.EqualTo("no"))`, "(lambda called matcher:{must_fail(- failure:System.Exception); equal deep method message(- expected:no)})"},
		{`Assert.That(() => f(), Throws.Nothing)`, "must_not_fail(lambda called)"},
		{`Assert.That(x, y)`, "(x)? assumed"},
		{`Assert.Throws<ArgumentException>(() => f())`, "must_fail exact(lambda failure:ArgumentException)"},
		{`Assert.Catch(() => f())`, "must_fail subtype(lambda failure:System.Exception)"},
		{`Assert.DoesNotThrow(() => f())`, "must_not_fail(lambda)"},
		{`Assert.Pass()`, "(-)?"},
		{`Assert.AreEqual(3, x)`, "equal deep method(x expected:3)"},
		{`Assert.AreEqual(3.1, x, 0.1)`, "equal close(x expected:3.1 tolerance:0.1)"},
		{`ClassicAssert.AreEqual(3, x)`, "equal deep method(x expected:3)"},
		{`Assert.Greater(x, 3)`, "gt(x bound:3)"},
		{`Assert.Less(x, 3)`, "lt(x bound:3)"},
		{`Assert.IsInstanceOf<string>(x)`, "type(x expected:string)"},
		{`StringAssert.Contains("a", x)`, "contains culture(x expected:a)"},
		{`CollectionAssert.AreEquivalent(y, x)`, "equal ignores_order deep method(x expected:y)"},
		{`CollectionAssert.Contains(x, 3)`, "contains deep method(x expected:3)"},
	})
}

var mstestTypes = []string{
	"Microsoft.VisualStudio.TestTools.UnitTesting.Assert", "Microsoft.VisualStudio.TestTools.UnitTesting.StringAssert",
	"Microsoft.VisualStudio.TestTools.UnitTesting.CollectionAssert", "System.StringComparison",
}

func TestMSTestRows(t *testing.T) {
	t.Parallel()
	readsAll(t, "cs", csharpFile, "", csharpNames{types: mstestTypes}, []reading{
		{`Assert.IsTrue(x)`, "truthy(x)"},
		{`Assert.IsFalse(x, "why")`, "falsy(x item:why)"},
		{`Assert.IsNull(x)`, "absent(x)"},
		{`Assert.AreEqual(3, x)`, "equal method(x expected:3)"},
		{`Assert.AreEqual(3, x, "why")`, "equal method(x expected:3 item:why)"},
		{`Assert.AreEqual(3.1, x, 0.1)`, "equal close(x expected:3.1 tolerance:0.1)"},
		{`Assert.AreEqual("a", x, true)`, "equal culture ignores_case(x expected:a)"},
		{`Assert.AreEqual("a", x, false)`, "equal culture(x expected:a)"},
		{`Assert.AreEqual("a", x, y)`, "(x)?"},
		{`Assert.AreNotEqual(3, x)`, "not_equal method(x expected:3)"},
		{`Assert.AreSame(y, x)`, "identity(x expected:y)"},
		{`Assert.IsInstanceOfType(x, typeof(string))`, "type(x expected:string)"},
		{`Assert.IsInstanceOfType<string>(x)`, "type(x expected:string)"},
		{`Assert.IsNotInstanceOfType(x, typeof(string))`, "not type(x expected:string)"},
		{`Assert.Throws<ArgumentException>(() => f())`, "must_fail subtype(lambda failure:ArgumentException)"},
		{`Assert.ThrowsExactly<ArgumentException>(() => f())`, "must_fail exact(lambda failure:ArgumentException)"},
		{`Assert.ThrowsException<ArgumentException>(() => f())`, "must_fail exact(lambda failure:ArgumentException)"},
		{`Assert.Contains("a", x)`, "contains method(x expected:a)"},
		{`Assert.StartsWith("a", x)`, "prefix(x expected:a)"},
		{`Assert.StartsWith("a", x, StringComparison.OrdinalIgnoreCase)`, "prefix ignores_case(x expected:a)"},
		{`Assert.StartsWith("a", x, "why")`, "prefix(x expected:a item:why)"},
		{`Assert.StartsWith("a", x, y)`, "(x)?"},
		{`Assert.StartsWith("a", x, Ours.Comparison)`, "(x)?"},
		{`Assert.MatchesRegex("a+", x)`, "pattern(x expected:a+)"},
		{`Assert.HasCount(3, x)`, "equal(x expected:3)"},
		{`Assert.IsEmpty(x)`, "empty(x)"},
		{`Assert.IsGreaterThan(3, x)`, "gt(x bound:3)"},
		{`Assert.IsInRange(1, 3, x)`, "within(x bound:1 bound:3)"},
		{`StringAssert.Contains(x, "a")`, "contains(x expected:a)"},
		{`StringAssert.DoesNotMatch(x, y)`, "not pattern(x expected:y)"},
		{`CollectionAssert.AreEqual(y, x)`, "equal deep method(x expected:y)"},
		{`CollectionAssert.AreEquivalent(y, x)`, "equal ignores_order elements method(x expected:y)"},
		{`CollectionAssert.Contains(x, 3)`, "contains method(x expected:3)"},
		{`CollectionAssert.AllItemsAreUnique(x)`, "(x)?"},
	})
}

// TestCSharpOpposites holds each check against its opposite: with the same
// arguments one accepts exactly what the other rejects.
func TestCSharpOpposites(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		types []string
		pairs string
	}{
		"shouldly": {nil, `x.ShouldBe(3) x.ShouldNotBe(3)
x.ShouldBe(3.1,0.1) x.ShouldNotBe(3.1,0.1)
x.ShouldBeSameAs(y) x.ShouldNotBeSameAs(y)
x.ShouldBeTrue() x.ShouldBeFalse()
x.ShouldBeNull() x.ShouldNotBeNull()
x.ShouldBeEmpty() x.ShouldNotBeEmpty()
x.ShouldContain(3) x.ShouldNotContain(3)
x.ShouldStartWith("a") x.ShouldNotStartWith("a")
x.ShouldEndWith("a") x.ShouldNotEndWith("a")
x.ShouldMatch("a") x.ShouldNotMatch("a")
x.ShouldContainKey("a") x.ShouldNotContainKey("a")
x.ShouldBeInRange(1,3) x.ShouldNotBeInRange(1,3)
x.ShouldBeOneOf(1,3) x.ShouldNotBeOneOf(1,3)
x.ShouldBeOfType<string>() x.ShouldNotBeOfType<string>()`},
		"fluentassertions": {nil, `x.Should().Be(3) x.Should().NotBe(3)
x.Should().BeSameAs(y) x.Should().NotBeSameAs(y)
x.Should().BeTrue() x.Should().BeFalse()
x.Should().BeNull() x.Should().NotBeNull()
x.Should().BeAfter(y) x.Should().NotBeAfter(y)
x.Should().BeInRange(1,3) x.Should().NotBeInRange(1,3)
x.Should().BeCloseTo(y,1) x.Should().NotBeCloseTo(y,1)
x.Should().BeOfType<string>() x.Should().NotBeOfType<string>()
x.Should().Match("a*") x.Should().NotMatch("a*")
x.Should().MatchRegex("a") x.Should().NotMatchRegex("a")
x.Should().StartWith("a") x.Should().NotStartWith("a")
x.Should().EndWith("a") x.Should().NotEndWith("a")
x.Should().Contain("a") x.Should().NotContain("a")
x.Should().ContainKey("a") x.Should().NotContainKey("a")
x.Should().BeEmpty() x.Should().NotBeEmpty()
x.Should().HaveCount(3) x.Should().NotHaveCount(3)`},
		"xunit": {[]string{"Xunit.Assert"}, `Assert.True(x) Assert.False(x)
Assert.Null(x) Assert.NotNull(x)
Assert.Same(y,x) Assert.NotSame(y,x)
Assert.Equal(3,x) Assert.NotEqual(3,x)
Assert.Equal(3.1,x,1) Assert.NotEqual(3.1,x,1)
Assert.Equal(3.1,x,0.1) Assert.NotEqual(3.1,x,0.1)
Assert.StrictEqual(3,x) Assert.NotStrictEqual(3,x)
Assert.Contains(3,x) Assert.DoesNotContain(3,x)
Assert.Contains("a",x) Assert.DoesNotContain("a",x)
Assert.Matches("a",x) Assert.DoesNotMatch("a",x)
Assert.Empty(x) Assert.NotEmpty(x)
Assert.InRange(x,1,3) Assert.NotInRange(x,1,3)
Assert.IsType<string>(x) Assert.IsNotType<string>(x)
Assert.IsAssignableFrom<string>(x) Assert.IsNotAssignableFrom<string>(x)`},
		"nunit": {nunitTypes, `Assert.IsTrue(x) Assert.IsFalse(x)
Assert.IsNull(x) Assert.IsNotNull(x)
Assert.AreEqual(3,x) Assert.AreNotEqual(3,x)
Assert.AreSame(y,x) Assert.AreNotSame(y,x)
Assert.IsEmpty(x) Assert.IsNotEmpty(x)
Assert.IsInstanceOf<string>(x) Assert.IsNotInstanceOf<string>(x)
Assert.Contains(3,x) CollectionAssert.DoesNotContain(x,3)
StringAssert.Contains("a",x) StringAssert.DoesNotContain("a",x)
StringAssert.StartsWith("a",x) StringAssert.DoesNotStartWith("a",x)
StringAssert.EndsWith("a",x) StringAssert.DoesNotEndWith("a",x)
StringAssert.IsMatch("a",x) StringAssert.DoesNotMatch("a",x)
CollectionAssert.AreEqual(y,x) CollectionAssert.AreNotEqual(y,x)
CollectionAssert.AreEquivalent(y,x) CollectionAssert.AreNotEquivalent(y,x)
CollectionAssert.IsSubsetOf(x,y) CollectionAssert.IsNotSubsetOf(x,y)
Assert.That(x,Is.Null) Assert.That(x,Is.Not.Null)
Assert.That(x,Is.EqualTo(3)) Assert.That(x,Is.Not.EqualTo(3))
Assert.That(x,Is.EqualTo(3).Within(1)) Assert.That(x,Is.Not.EqualTo(3).Within(1))
Assert.That(x,Is.Empty) Assert.That(x,Is.Not.Empty)
Assert.That(x,Is.SameAs(y)) Assert.That(x,Is.Not.SameAs(y))
Assert.That(x,Is.GreaterThan(3)) Assert.That(x,Is.AtMost(3))
Assert.That(x,Is.LessThan(3)) Assert.That(x,Is.AtLeast(3))
Assert.That(x,Has.Member(3)) Assert.That(x,Has.No.Member(3))
Assert.That(x,Does.Contain("a")) Assert.That(x,Does.Not.Contain("a"))
Assert.That(x,Does.StartWith("a")) Assert.That(x,Does.Not.StartWith("a"))
Assert.That(x,Does.Match("a")) Assert.That(x,Does.Not.Match("a"))`},
		"mstest": {mstestTypes, `Assert.IsTrue(x) Assert.IsFalse(x)
Assert.IsNull(x) Assert.IsNotNull(x)
Assert.AreEqual(3,x) Assert.AreNotEqual(3,x)
Assert.AreEqual("a",x,true) Assert.AreNotEqual("a",x,true)
Assert.AreEqual(3.1,x,0.1) Assert.AreNotEqual(3.1,x,0.1)
Assert.AreSame(y,x) Assert.AreNotSame(y,x)
Assert.IsInstanceOfType<string>(x) Assert.IsNotInstanceOfType<string>(x)
Assert.IsExactInstanceOfType<string>(x) Assert.IsNotExactInstanceOfType<string>(x)
Assert.Contains("a",x) Assert.DoesNotContain("a",x)
Assert.StartsWith("a",x) Assert.DoesNotStartWith("a",x)
Assert.EndsWith("a",x) Assert.DoesNotEndWith("a",x)
Assert.MatchesRegex("a",x) Assert.DoesNotMatchRegex("a",x)
Assert.IsEmpty(x) Assert.IsNotEmpty(x)
Assert.AreSequenceEqual(y,x) Assert.AreNotSequenceEqual(y,x)
Assert.AreEquivalent(y,x) Assert.AreNotEquivalent(y,x)
StringAssert.Matches(x,y) StringAssert.DoesNotMatch(x,y)
CollectionAssert.AreEqual(y,x) CollectionAssert.AreNotEqual(y,x)
CollectionAssert.AreEquivalent(y,x) CollectionAssert.AreNotEquivalent(y,x)
CollectionAssert.Contains(x,y) CollectionAssert.DoesNotContain(x,y)
CollectionAssert.IsSubsetOf(x,y) CollectionAssert.IsNotSubsetOf(x,y)`},
	} {
		shape := func(source string) (string, Step) {
			var e Expression
			var ok bool
			readsAs(t, func(read Expression, is bool) string { e, ok = read, is; return "" }, "cs", csharpFile, csharpNames{types: c.types, extends: []string{"Shouldly", "FluentAssertions"}}, nil, map[string]reading{source: {source: source}})
			i := slices.IndexFunc(e.Steps, func(s Step) bool { return s.Row.Effect == "check" })
			if !ok || i < 0 || len(e.Gaps)+len(e.Steps[i].Gaps)+len(e.Steps[i].Unknown) > 0 {
				t.Errorf("%s: %s is not known: %s", name, source, said(e, ok))
				return "", Step{}
			}
			return strings.TrimPrefix(strings.TrimPrefix(check(e.Steps[i]), "not "), string(e.Steps[i].Kind)), e.Steps[i]
		}
		for _, pair := range strings.Split(c.pairs, "\n") {
			one, other, _ := strings.Cut(pair, " ")
			says, s := shape(one)
			against, not := shape(other)
			if says == "" || against == "" {
				continue
			}
			opposite, has := s.Kind.Negate()
			if says != against || !(s.Kind == not.Kind && s.Negated != not.Negated || has && opposite == not.Kind && s.Negated == not.Negated) {
				t.Errorf("%s: %s and %s are no opposites: %s, %s", name, one, other, check(s), check(not))
			}
		}
	}
}

func TestShouldlyRows(t *testing.T) {
	t.Parallel()
	names := csharpNames{types: []string{"Shouldly.Should", "Shouldly.Case", "Shouldly.StringCompareShould"}, extends: []string{"Shouldly"}}
	readsAll(t, "cs", csharpFile, "", names, []reading{
		{`x.ShouldBe(3)`, "equal deep method(x expected:3)"},
		{`x.ShouldBe(3, "why")`, "equal deep method(x expected:3 message:why)"},
		{`x.ShouldBe(3.1, 0.1)`, "equal close(x expected:3.1 tolerance:0.1)"},
		{`x.ShouldBe(y, true)`, "equal deep method ignores_order(x expected:y)"},
		{`x.ShouldBe(y, ignoreOrder: true)`, "equal deep method ignores_order(x expected:y)"},
		{`x.ShouldBe("a", StringCompareShould.IgnoreCase)`, "equal ignores_case(x expected:a)"},
		{`x.ShouldBe("a", y)`, "(x)?"},
		{`x.ShouldBe("a", Ours.Option)`, "(x)?"},
		{`x.ShouldBe("a", "why", StringCompareShould.IgnoreCase)`, "(x)?"},
		{`x.ShouldNotBe(3)`, "not_equal deep method(x expected:3)"},
		{`x.ShouldBeSameAs(y)`, "identity(x expected:y)"},
		{`x.ShouldBeEquivalentTo(y)`, "equal deep(x expected:y)"},
		{`x.ShouldBeTrue()`, "truthy(x)"},
		{`x.ShouldBeNull("why")`, "absent(x message:why)"},
		{`x.ShouldContain(3)`, "contains method(x expected:3)"},
		{`x.ShouldContain("a", Case.Sensitive)`, "contains(x expected:a)"},
		{`x.ShouldContain(n => n > 3)`, "contains(x predicate:lambda)"},
		{`x.ShouldStartWith("a")`, "prefix ignores_case(x expected:a)"},
		{`x.ShouldStartWith("a", Case.Sensitive)`, "prefix(x expected:a)"},
		{`x.ShouldNotStartWith("a")`, "not prefix ignores_case(x expected:a)"},
		{`x.ShouldMatch("a+")`, "pattern(x expected:a+)"},
		{`x.ShouldBeEmpty()`, "empty(x)"},
		{`x.ShouldHaveSingleItem()`, "equal(x expected:1)"},
		{`x.ShouldAllBe(n => n > 3)`, "predicate(x predicate:lambda)"},
		{`x.ShouldContainKey("a")`, "has_key(x key:a)"},
		{`x.ShouldBeGreaterThan(3)`, "gt(x bound:3)"},
		{`x.ShouldBeGreaterThan(3, "why")`, "gt(x bound:3 message:why)"},
		{`x.ShouldBePositive()`, "gt(x bound:0)"},
		{`x.ShouldBeInRange(1, 3)`, "within(x bound:1 bound:3)"},
		{`x.ShouldBeOneOf(1, 3)`, "one_of method(x item:1 item:3)"},
		{`x.ShouldBeOfType<string>()`, "type(x expected:string)"},
		{`x.ShouldNotBeOfType<string>()`, "not type(x expected:string)"},
		{`x.ShouldBeAssignableTo<string>()`, "(x)?"},
		{`x.ShouldBeUnique()`, "(x)?"},
		{`x.ShouldSatisfyAllConditions(() => x.ShouldBe(3), () => x.ShouldNotBeNull())`, "holds_checks(lambda other:lambda arguments:x)"},
		{`f.ShouldThrow<ArgumentException>()`, "must_fail subtype(f failure:ArgumentException)"},
		{`f.ShouldThrow(typeof(ArgumentException))`, "must_fail exact(f failure:ArgumentException)"},
		{`Should.Throw<ArgumentException>(() => f())`, "must_fail subtype(lambda failure:ArgumentException)"},
		{`Should.Throw<ArgumentException>(() => f(), "why")`, "must_fail subtype(lambda failure:ArgumentException message:why)"},
		{`Should.NotThrow(() => f())`, "must_not_fail(lambda)"},
	})
}

func TestFluentAssertionsRows(t *testing.T) {
	t.Parallel()
	names := csharpNames{types: []string{"FluentAssertions.FluentActions", "FluentAssertions.Execution.AssertionScope"}, extends: []string{"FluentAssertions"}}
	readsAll(t, "cs", csharpFile, "", names, []reading{
		{`x.Should().Be(3)`, "equal method(x expected:3)"},
		{`x.Should().Be(3, "why {0}", y)`, "equal method(x expected:3 item:why {0} item:y)"},
		{`x.Should().NotBe(3)`, "not_equal method(x expected:3)"},
		{`x.Should().BeSameAs(y)`, "identity(x expected:y)"},
		{`x.Should().BeTrue()`, "truthy(x)"},
		{`x.Should().BeNull()`, "absent(x)"},
		{`x.Should().NotBeNull().And.Be(3)`, "present(x); equal method(x expected:3)"},
		{`x.Should().BeEquivalentTo("a")`, "(x item:a)?"},
		{`x.Should().BeEquivalentTo(new { A = 1 })`, "superset deep partial same_size ignores_order(x expected:collection)"},
		{`x.Should().BeEquivalentTo(y)`, "(x)?"},
		{`x.Should().BeEquivalentTo(y, o => o.WithStrictOrdering())`, "(x)?"},
		{`x.Should().BeGreaterThan(3)`, "gt(x bound:3)"},
		{`x.Should().NotBeAfter(y)`, "le(x bound:y)"},
		{`x.Should().BeInRange(1, 3)`, "within(x bound:1 bound:3)"},
		{`x.Should().BeCloseTo(y, 0.1)`, "equal close(x expected:y tolerance:0.1)"},
		{`x.Should().BeOneOf(1, 3)`, "one_of method(x item:1 item:3)"},
		{`x.Should().BeOfType<string>()`, "type(x expected:string)"},
		{`x.Should().NotBeAssignableTo<string>()`, "not type(x expected:string)"},
		{`x.Should().Match("a*")`, "pattern(x expected:a*)"},
		{`x.Should().Match(n => n > 3)`, "predicate(x predicate:lambda)"},
		{`x.Should().MatchRegex("a+")`, "pattern(x expected:a+)"},
		{`x.Should().StartWith("a")`, "prefix(x expected:a)"},
		{`x.Should().NotStartWithEquivalentOf("a")`, "not prefix ignores_case(x expected:a)"},
		{`x.Should().Contain("a")`, "contains method(x expected:a)"},
		{`x.Should().NotContain(new[] { 1, 2 })`, "(x expected:collection)?"},
		{`x.Should().Contain(new[] { 1, 2 })`, "superset method(x expected:collection)"},
		{`x.Should().Contain(n => n > 3)`, "contains method(x predicate:lambda)"},
		{`x.Should().ContainKey("a")`, "has_key(x key:a)"},
		{`x.Should().BeEmpty()`, "empty(x)"},
		{`x.Should().HaveCount(3)`, "equal(x expected:3)"},
		{`x.Should().HaveCount(n => n > 3)`, "(x expected:lambda)?"},
		{`x.Should().ContainSingle()`, "equal(x expected:1)"},
		{`x.Should().Equal(1, 3)`, "equal elements method(x item:1 item:3)"},
		{`x.Should().OnlyContain(n => n > 3)`, "predicate(x predicate:lambda)"},
		{`x.Should().AllSatisfy(n => n.Should().Be(3))`, "holds_checks(lambda)"},
		{`x.Should().HaveQuirk()`, "?"},
		{`f.Should().Throw<ArgumentException>()`, "must_fail subtype(f failure:ArgumentException)"},
		{`f.Should().ThrowExactly<ArgumentException>()`, "must_fail exact(f failure:ArgumentException)"},
		{`f.Should().Throw<ArgumentException>().WithMessage("a*")`, "must_fail subtype(f failure:ArgumentException); pattern ignores_case(f expected:a*)"},
		{`f.Should().NotThrow()`, "must_not_fail(f)"},
		{`f.Should().NotThrow<ArgumentException>()`, "must_not_fail(f)?"},
		{`FluentActions.Invoking(() => f()).Should().Throw<ArgumentException>()`, "must_fail subtype(lambda failure:ArgumentException)"},
	})
}

// arranged says what each link does to a double or checks of it, with the arguments of
// the call that the link describes.
func arranged(e Expression, ok bool) string {
	if !ok {
		return "nothing"
	}
	var out []string
	for _, s := range e.Steps {
		text := check(s)
		if s.Row.Effect != "check" {
			text = doubled(Expression{Steps: []Step{s}, Value: Returned{Is: "nothing"}}, true)
			if s.Row.Others != "" {
				text += " others:" + s.Row.Others
			}
		}
		for _, o := range s.Operands {
			if o.Role != frameworks.AsCall {
				continue
			}
			text += " call"
			for _, a := range o.Arguments {
				if a.Matcher != nil {
					text += " {" + said(*a.Matcher, true) + "}"
				} else {
					text += " " + shown(a.Node)
				}
			}
		}
		out = append(out, text)
	}
	if len(e.Gaps) > 0 {
		out = append(out, "?")
	}
	return strings.Join(out, "; ")
}

func TestNSubstituteRows(t *testing.T) {
	t.Parallel()
	names := csharpNames{
		types:   []string{"NSubstitute.Substitute", "NSubstitute.Arg", "NSubstitute.Received", "NSubstitute.ReceivedExtensions.Quantity"},
		extends: []string{"NSubstitute", "NSubstitute.ReceivedExtensions", "NSubstitute.ExceptionExtensions", "NSubstitute.ReturnsExtensions"},
	}
	readsAs(t, arranged, "cs", csharpFile, names, nil, map[string]reading{
		"double":            {`Substitute.For<IShop>()`, "double"},
		"result":            {`x.Price(1).Returns(3)`, "double sets value 3 call 1"},
		"several results":   {`x.Price(1).Returns(3, 4)`, "double sets results 3 4 call 1"},
		"function":          {`x.Price(1).Returns(c => 3)`, "double sets implementation lambda call 1"},
		"any arguments":     {`x.Price(1).ReturnsForAnyArgs(3)`, "double sets value ? call 1"},
		"failure":           {`x.Price(1).Throws(new ArgumentException())`, "double sets failure call call 1"},
		"received":          {`x.Received().Price(1)`, "interaction(x call:call count least:1) call 1"},
		"number":            {`x.Received(2).Price(1)`, "interaction(x call:call count:2) call 1"},
		"any argument":      {`x.Received(2).Price(Arg.Any<int>())`, "interaction(x call:call count:2) call {}"},
		"quantity":          {`x.Received(Quantity.AtLeastOne()).Price(1)`, "interaction(x call:call count least:1) call 1"},
		"not received":      {`x.DidNotReceive().Price(1)`, "interaction(x call:call count:0) call 1"},
		"with any argument": {`x.ReceivedWithAnyArgs().Price(1)`, "(x call:call)? call 1"},
		"in order":          {`Received.InOrder(() => { x.Price(1); y.Price(2); })`, "(- arguments:lambda)?"},
	})
}

func TestMoqRows(t *testing.T) {
	t.Parallel()
	names := csharpNames{types: []string{"Moq.Mock", "Moq.Times", "Moq.It", "Moq.MockBehavior", "Moq.MockRepository", "Moq.Range"}, extends: []string{"Moq"}}
	readsAs(t, arranged, "cs", csharpFile, names, nil, map[string]reading{
		"mock":                   {`new Mock<IShop>()`, "double"},
		"strict":                 {`new Mock<IShop>(MockBehavior.Strict)`, "double others:expected"},
		"behavior not known":     {`new Mock<IShop>(y)`, "double ?"},
		"result of a strict one": {`new Mock<IShop>(MockBehavior.Strict).Setup(s => s.Price(1)).Returns(3)`, "double others:expected; double call 1; step sets value 3"},
		"strict repository":      {`new MockRepository(MockBehavior.Strict).Create<IShop>()`, "step; ?"},
		"loose repository":       {`new MockRepository(MockBehavior.Loose).Create<IShop>()`, "step; double"},
		"the double itself":      {`Mock.Of<IShop>()`, "double"},
		"result":                 {`new Mock<IShop>().Setup(s => s.Price(1)).Returns(3)`, "double; double call 1; step sets value 3"},
		"any argument":           {`Mock.Get(x).Setup(s => s.Price(It.IsAny<int>())).Returns(3)`, "step; double call {}; step sets value 3"},
		"failure":                {`Mock.Get(x).Setup(s => s.Price(1)).Throws<ArgumentException>()`, "step; double call 1; step sets failure ArgumentException"},
		"called":                 {`Mock.Get(x).Verify(s => s.Price(1))`, "step; interaction(x call:lambda count least:1) call 1"},
		"once":                   {`Mock.Get(x).Verify(s => s.Price(1), Times.Once())`, "step; interaction(x call:lambda count:1) call 1"},
		"once, as a function":    {`Mock.Get(x).Verify(s => s.Price(1), Times.Once)`, "step; interaction(x call:lambda count:1) call 1"},
		"never, with a message":  {`Mock.Get(x).Verify(s => s.Price(1), Times.Never(), "why")`, "step; interaction(x call:lambda count:0 message:why) call 1"},
		"between":                {`Mock.Get(x).Verify(s => s.Price(1), Times.Between(1, 3, Range.Inclusive))`, "step; interaction(x call:lambda count least:1 count most:3) call 1"},
		"between, not known how": {`Mock.Get(x).Verify(s => s.Price(1), Times.Between(1, 3, y))`, "step; interaction(x call:lambda)? call 1"},
		"verifiable":             {`Mock.Get(x).Setup(s => s.Price(1)).Returns(3).Verifiable()`, "step; double call 1; step sets value 3; verified interaction(x call:lambda count least:1) call 1"},
		"verifiable, never":      {`Mock.Get(x).Setup(s => s.Price(1)).Verifiable(Times.Never())`, "step; double call 1; verified interaction(x call:lambda count:0) call 1"},
		"what is verifiable":     {`Mock.Get(x).Verify()`, "step; verify"},
		"every setup":            {`Mock.Get(x).VerifyAll()`, "step; (x)?"},
		"no other call":          {`Mock.Get(x).VerifyNoOtherCalls()`, "step; (x)?"},
	})
}
