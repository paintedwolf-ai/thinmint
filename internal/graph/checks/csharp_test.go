package checks

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// csharpNames stands for the resolver. A name is a type of the namespaces that the
// file uses, and a member is never in scope by itself.
type csharpNames struct {
	fake
	types []string
}

func (c csharpNames) Identity(n syntax.Node) resolve.Identity {
	switch n.Kind() {
	case syntax.Call:
		return c.Identity(n.One(syntax.PartCallee))
	case syntax.Member:
		return c.Member(c.Identity(n.One(syntax.PartObject)), n)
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
		{`Assert.Equal(3.1, x, y)`, "?"},
		{`Assert.Equal("a", x, ignoreCase: true)`, "equal ignores_case(x expected:a)"},
		{`Assert.Equal("a", x, ignoreCase: false)`, "equal(x expected:a)"},
		{`Assert.Equal("a", x, ignoreLineEndingDifferences: true)`, "equal normalized(x expected:a)"},
		{`Assert.StrictEqual(3, x)`, "equal method(x expected:3)"},
		{`Assert.Equivalent(y, x)`, "superset(x expected:y)"},
		{`Assert.Equivalent(y, x, true)`, "equal(x expected:y)"},
		{`Assert.Same(y, x)`, "identity(x expected:y)"},
		{`Assert.NotSame(y, x)`, "nonidentity(x expected:y)"},
		{`Assert.Null(x)`, "absent(x)"},
		{`Assert.NotNull(x)`, "present(x)"},
		{`Assert.Contains("a", x)`, "contains culture(x expected:a)"},
		{`Assert.Contains(3, x)`, "contains deep method(x expected:3)"},
		{`Assert.Contains(x, n => n > 3)`, "contains(x predicate:lambda)"},
		{`Assert.DoesNotContain("a", x)`, "excludes culture(x expected:a)"},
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
		{`Assert.ThrowsAny<ArgumentException>(() => f())`, "must_fail(lambda failure:ArgumentException)"},
		{`Assert.Throws(typeof(ArgumentException), () => f())`, "must_fail(lambda failure:ArgumentException)"},
		{`Assert.Throws<ArgumentException>("name", () => f())`, "must_fail(lambda failure:ArgumentException)?"},
		{`Assert.All(x, n => Assert.Equal(3, n))`, "holds_checks(lambda arguments:x)"},
		{`Assert.Multiple(() => Assert.Null(x), () => Assert.Null(y))`, "holds_checks(lambda)"},
		{`Assert.Raises<EventArgs>(h => {}, h => {}, () => f())`, "holds_checks(lambda)?"},
	})
}

var nunitTypes = []string{
	"NUnit.Framework.Assert", "NUnit.Framework.Is", "NUnit.Framework.Has", "NUnit.Framework.Does", "NUnit.Framework.Throws", "NUnit.Framework.Contains",
	"NUnit.Framework.Legacy.ClassicAssert", "NUnit.Framework.StringAssert", "NUnit.Framework.CollectionAssert",
}

func TestNUnitRows(t *testing.T) {
	t.Parallel()
	readsAll(t, "cs", csharpFile, "", csharpNames{types: nunitTypes}, []reading{
		{`Assert.That(x)`, "truthy(x)"},
		{`Assert.That(x, "why")`, "truthy(x message:why) assumed"},
		{`Assert.That(x, Is.EqualTo(3))`, "equal deep method(x expected:3) assumed"},
		{`Assert.That(x, Is.EqualTo(3), "why")`, "equal deep method(x expected:3 item:why) assumed"},
		{`Assert.That(x, Is.Not.EqualTo(3))`, "not equal deep method(x expected:3)"},
		{`Assert.That(x, Is.EqualTo(3).Within(0.1))`, "equal close(x expected:3 tolerance:0.1) assumed"},
		{`Assert.That(x, Is.EqualTo(3).Within(1).Percent)`, "(x matcher:{equal close(- expected:3 tolerance:1); ?}) assumed"},
		{`Assert.That(x, Is.EqualTo("a").IgnoreCase)`, "equal deep culture ignores_case(x expected:a) assumed"},
		{`Assert.That(x, Is.Null)`, "absent(x) assumed"},
		{`Assert.That(x, Is.Not.Null)`, "present(x) assumed"},
		{`Assert.That(x, Is.True)`, "truthy(x) assumed"},
		{`Assert.That(x, Is.Empty)`, "empty(x) assumed"},
		{`Assert.That(x, Is.GreaterThan(3))`, "gt(x bound:3)"},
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
		{`Assert.That(x, Contains.Substring("a"))`, "contains culture(x expected:a)"},
		{`Assert.That(() => f(), Is.EqualTo(3))`, "equal deep method(lambda called expected:3)"},
		{`Assert.That(() => f(), Throws.TypeOf<ArgumentException>())`, "must_fail(lambda failure:ArgumentException)"},
		{`Assert.That(() => f(), Throws.ArgumentNullException)`, "must_fail(lambda failure:System.ArgumentNullException)"},
		{`Assert.That(() => f(), Throws.Exception.With.Message.EqualTo("no"))`, "(lambda)"},
		{`Assert.That(() => f(), Throws.Nothing)`, "must_not_fail(lambda)"},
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
		{`CollectionAssert.AreEquivalent(y, x)`, "equal(x expected:y)"},
		{`CollectionAssert.Contains(x, 3)`, "contains deep method(x expected:3)"},
	})
}
