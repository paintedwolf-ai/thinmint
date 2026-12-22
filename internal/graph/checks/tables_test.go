package checks

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// These tests parse real source and read it by the rows that come with thinmint.

// imported stands in for the resolver on a surface that it does not answer for
// yet. A name is what one of the modules has a row for, or a module itself.
type imported struct {
	fake
	surface, runner string
	modules         []string // an empty one stands for the names that a runner supplies
	extends         bool     // a module may add functions to any value
}

func (w imported) Identity(n syntax.Node) resolve.Identity {
	switch n.Kind() {
	case syntax.Call:
		return w.Identity(n.One(syntax.PartCallee))
	case syntax.Member:
		if !n.One(syntax.PartObject).Valid() { // ::StandardError
			return resolve.Identity{Outcome: resolve.External, Members: []string{"::" + n.One(syntax.PartName).Name()}}
		}
		of := w.Identity(n.One(syntax.PartObject))
		if !w.extends || of.Outcome == resolve.External {
			return w.Member(of, n)
		}
		n = n.One(syntax.PartName)
	case syntax.Name:
	default:
		return resolve.Identity{}
	}
	set := frameworks.Builtin()
	for _, module := range w.modules {
		if n.Name() == "self" {
			return resolve.Identity{Outcome: resolve.External, Module: module}
		}
		id := resolve.Identity{Outcome: resolve.External, Module: module, Members: []string{n.Name()}}
		if _, ok := set.Row(w.surface, id, w.runner); ok {
			return id
		}
		for _, group := range []string{"hamcrest", "kotest", "rspec"} {
			if _, ok := set.Matcher(w.surface, group, id, w.runner); ok {
				return id
			}
		}
		if module != "" && strings.HasSuffix("."+module, "."+n.Name()) {
			return resolve.Identity{Outcome: resolve.External, Module: module}
		}
	}
	return resolve.Identity{}
}

// readsAll reads each source where the file has HERE. A runner is empty if it is
// not known.
func readsAll(t *testing.T, surface, file, runner string, names Names, cases []reading) {
	t.Helper()
	var runners []string
	if runner != "" {
		runners = []string{runner}
	}
	named := map[string]reading{}
	for _, c := range cases {
		named[c.source] = c
	}
	readsSource(t, surface, file, names, runners, named)
}

func through(surface, runner string, modules ...string) Names {
	return imported{surface: surface, runner: runner, modules: modules}
}

// extended is through, for modules that add functions to any value.
func extended(surface string, modules ...string) Names {
	return imported{surface: surface, modules: modules, extends: true}
}

func TestPythonSource(t *testing.T) {
	t.Parallel()
	readsAll(t, "py", "import unittest\n\nclass TestShop(unittest.TestCase):\n    def test_price(self, x, p, f):\n        HERE\n", "", nil, []reading{
		{"assert x", "truthy(x)"},
		{"assert x == 3, 'm'", "truthy(operator message:m)"},
		{"self.assertEqual(x, 3)", "equal(x expected:3)"},
		{"self.assertEqual(second=3, first=x)", "equal(x expected:3)"},
		{"self.assertIn(3, x)", "contains(x expected:3)"},
		{"self.assertCountEqual(x, [3])", "equal ignores_order(x expected:collection)"},
		{"self.assertSequenceEqual(x, 3, 'm', list)", "equal loose(x expected:3 message:m)?"},
		{"self.assertAlmostEqual(x, 3)", "equal close(x expected:3 tolerance:7)"},
		{"self.assertAlmostEqual(x, 3, delta=1)", "equal close(x expected:3 tolerance:1)"},
		{"self.assertNotAlmostEqual(x, 3)", "not equal close(x expected:3 tolerance:7)"},
		{"self.assertNotRegex(x, 'a')", "not pattern(x expected:a)"},
		{"self.assertRaises(ValueError, f, 1)", "must_fail(f applied:1 failure:ValueError)"},
		{"self.assertShop(x)", "nothing"},
	})
	readsAll(t, "py", "import unittest\n\nclass TestShop(unittest.TestCase):\n    def test_price(self, f):\n        with HERE:\n            f()\n", "", nil, []reading{
		{"self.assertRaises(ValueError)", "must_fail(block failure:ValueError)"},
	})
	readsAll(t, "py", "from unittest import IsolatedAsyncioTestCase as Case\n\nclass TestShop(Case):\n    async def test_price(self, x):\n        HERE\n", "", nil, []reading{
		{"self.assertTrue(x)", "truthy(x)"},
	})
	readsAll(t, "py", "class TestShop:\n    def test_price(self, x):\n        HERE\n", "", nil, []reading{
		{"self.assertTrue(x)", "nothing"},
	})
}

const javaTest = "class ShopTest {\n  void price(Object x, String p) {\n    HERE;\n  }\n}\n"

func TestJavaSource(t *testing.T) {
	t.Parallel()
	readsAll(t, "java", javaTest, "", through("java", "", "org.junit.jupiter.api.Assertions"), []reading{
		{"assertEquals(3, x)", "equal method(x expected:3)"},
		{"Assertions.assertEquals(3, x)", "equal method(x expected:3)"},
		{`assertEquals(3, x, "m")`, "equal method(x expected:3 message:m)"},
		{`assertEquals(3, x, () -> "m")`, "equal method(x expected:3 message:lambda)"},
		{"assertEquals(3.0, x, 0.1)", "equal close(x expected:3 tolerance:0.1)"},
		{"assertEquals(3, x, p)", "equal(x)?"},
		{`assertEquals(3, x, 1, "m", "n")`, "?"},
		{"assertNotSame(p, x)", "nonidentity(x expected:p)"},
		{"assertTrue(p)", "truthy(p) assumed"},
		{"assertTrue(x == p)", "truthy(operator)"},
		{"assertTrue(!x.ready())", "truthy(operator)"},
		{"assertTrue(x instanceof String)", "truthy(conversion)"},
		{"assertTrue(x.ready())", "truthy(call) assumed"},
		{"assertTrue(x.ready)", "truthy(member) assumed"},
		{"assertTrue(() -> x)", "truthy(lambda called)"},
		{"assertTrue(x::ready)", "truthy(member called)"},
		{"assertInstanceOf(String.class, x)", "type(x expected:String)"},
		{`assertThrows(IllegalStateException.class, () -> x.run(), "m")`, "must_fail subtype(lambda failure:IllegalStateException message:m)"},
		{"assertThrowsExactly(IllegalStateException.class, x::run)", "must_fail exact(member failure:IllegalStateException)"},
		{"assertDoesNotThrow(() -> x.run())", "must_not_fail(lambda)"},
		{"assertTimeout(p, () -> x.run())", "must_have(lambda limit:p)"},
		{`assertAll("m", () -> assertNull(x), () -> assertNull(p))`, "holds_checks(lambda other:lambda message:m)"},
		{"assertAll(() -> assertNull(x), () -> assertNull(p))", "holds_checks(lambda other:lambda)"},
		{"check(3, x)", "nothing"},
	})
	readsAll(t, "java", javaTest, "", through("java", "", "org.junit.Assert", "org.hamcrest.Matchers"), []reading{
		{"assertEquals(3, x)", "equal method(x expected:3)"},
		{`Assert.assertEquals("m", 3, x)`, "equal method(x message:m expected:3)"},
		{"assertEquals(3.0, 4.0, 0.1)", "equal close(4 expected:3 tolerance:0.1)"},
		{`assertEquals("m", 3.0, x, 0.1)`, "equal close(x message:m expected:3 tolerance:0.1)"},
		{`assertTrue("m", p)`, "truthy(p message:m)"},
		{`assertThrows("m", IllegalStateException.class, () -> x.run())`, "must_fail subtype(lambda message:m failure:IllegalStateException)"},
		{"assertThat(x, is(3))", "equal deep method(x expected:3)"},
		{"assertThat(x, Matchers.is(3))", "equal deep method(x expected:3)"},
		{"assertThat(x, is(not(equalTo(3))))", "not_equal deep method(x expected:3)"},
		{"assertThat(x, is(p))", "equal deep method(x expected:p) assumed"},
		{"assertThat(x, 3)", "(x)?"},
		{`assertThat("m", x, greaterThan(3))`, "gt(x message:m bound:3)"},
		{"assertThat(x, hasSize(3))", "equal(x expected:3)"},
		{"assertThat(x, hasSize(greaterThan(3)))", "gt(x bound:3)"},
		{`assertThat(x, hasEntry("k", 3))`, "contains deep method(x key:k expected:3)"},
		{`assertThat(x, hasEntry(equalTo("k"), 3))`, "contains deep method(x expected:3)?"},
		{"assertThat(x, contains(3, 4))", "equal deep method(x item:3 item:4)"},
		{"assertThat(x, oneOf(3, 4))", "one_of method(x item:3 item:4)"},
		{"assertThat(x, not(in(p)))", "none_of method(x expected:p)"},
		{"assertThat(x, either(is(3)).or(is(4)))", "(x)?"},
		{`assertThat(x, not(containsString("a")))`, "excludes(x expected:a)"},
		{"assertThat(x, nullValue())", "absent(x)"},
		{"assertThat(x, instanceOf(String.class))", "type(x expected:String)"},
		{"assertThat(x, closeTo(3.0, 0.1))", "equal close(x expected:3 tolerance:0.1)"},
	})
	readsAll(t, "java", javaTest, "", through("java", "", "org.hamcrest.MatcherAssert", "org.hamcrest.Matchers"), []reading{
		{"assertThat(x, is(3))", "equal deep method(x expected:3)"},
		{`assertThat("m", p)`, "(m)?"},
	})
}

func TestRubySource(t *testing.T) {
	t.Parallel()
	readsAll(t, "rb", "describe Shop do\n  it 'has a price' do\n    x = shop\n    HERE\n  end\nend\n", "rspec", through("rb", "rspec", ""), []reading{
		{"expect(x).to eq(3)", "equal(x expected:3)"},
		{"expect(x).to eq 3", "equal(x expected:3)"},
		{"expect(x).not_to eq(3)", "not_equal(x expected:3)"},
		{"expect(x).to contain_exactly(3, 4)", "equal ignores_order(x item:3 item:4)"},
		{"expect(x).to contain_exactly(be_nil)", "equal ignores_order(x item:{absent(-)})"},
		{"expect(x).not_to include(3, 4)", "excludes(x item:3 item:4)"},
		{"expect(x).to include(3, 4)", "contains(x item:3 item:4)"},
		{`expect(x).to include(start_with("a").and(end_with("b")))`, "contains(x)?"},
		{"expect(x).to include([be_nil])", "contains(x)?"},
		{"expect(x).to include([[be_nil]])", "contains(x)?"},
		{"expect(x).to include([3, 4])", "contains(x item:collection)"},
		{`expect(x).to include("a".upcase)`, "contains(x item:member) assumed"},
		{"expect(x).to include(shop)", "contains(x item:shop) assumed"},
		{"expect(x).to eql(3)", "equal same_type(x expected:3)"},
		{"expect(x).to match(/a+/)", "pattern(x expected:a+)"},
		{`expect(x).to match("a+")`, "(x matcher:{?})"},
		{"expect(x).to be > 3", "gt(x bound:3)"},
		{"expect(x).to be", "truthy(x)"},
		{"expect(x).to be(3)", "identity(x expected:3)"},
		{"expect(x).to be_nil", "absent(x)"},
		{"expect(x).to be_within(1).of(3)", "equal close(x expected:3 tolerance:1)"},
		{"expect(x).to be_within(1).percent_of(3)", "(x)?"},
		{"expect(x).to be_between(1, 3)", "within(x bound:1 bound:3)"},
		{"expect { shop }.to raise_error", "must_fail(lambda failure:::Exception)"},
		{"expect { shop }.to raise_error(::StandardError)", "must_fail(lambda failure:member)"},
		{`expect { shop }.to raise_error("no")`, "equal must_fail(lambda failure:::Exception expected:no)"},
		{"expect do\n      shop\n    end.not_to raise_error", "not must_fail(lambda failure:::Exception)"},
		{"expect { shop }.to raise_error(e)", "must_fail(lambda)?"},
		{"expect(x).to be_shiny", "(x)?"},
	})
	readsAll(t, "rb", "class ShopTest < Minitest::Test\n  def test_price\n    HERE\n  end\nend\n", "minitest", through("rb", "minitest", "Minitest::Test"), []reading{
		{"assert_equal 3, x", "equal(x expected:3)"},
		{`assert_equal(3, x, "m")`, "equal(x expected:3 message:m)"},
		{`assert_match "a+", x`, "contains(x expected:a+)"},
		{"refute_match(/a+/, x)", "not pattern(x expected:a+)"},
		{"assert_match p, x", "(x expected:p)?"},
		{"refute_in_delta 3, x", "not equal close(x expected:3 tolerance:0.001)"},
		{"assert_operator x, :<, 3", "predicate(x operator:< expected:3)"},
		{"assert_operator x, :ok?", "predicate(x predicate:ok?)"},
		{"assert_raises(KeyError) { shop }", "must_fail(lambda failure:KeyError)"},
	})
	readsAll(t, "rb", "describe Shop do\n  it 'has a price' do\n    HERE\n  end\nend\n", "minitest", through("rb", "minitest", ""), []reading{
		{"_(x).must_equal 3", "equal(x expected:3)"},
		{"expect(x).must_equal 3", "equal(x expected:3)"},
		{"_(x).wont_be :<, 3", "not predicate(x operator:< expected:3)"},
		{"_ { shop }.must_raise KeyError", "must_fail(lambda failure:KeyError)"},
	})
	// Both runners supply expect, and only one of them has the link.
	readsAll(t, "rb", "HERE", "rspec", through("rb", "rspec", ""), []reading{{"expect(x).must_equal 3", "?"}})
	readsAll(t, "rb", "HERE", "", through("rb", "minitest", ""), []reading{{"expect(x).must_equal 3", "nothing"}})
}

const kotlinTest = "fun price(x: Any, s: String) {\n    HERE\n}\n"

func TestKotlinTestSource(t *testing.T) {
	t.Parallel()
	readsAll(t, "kt", kotlinTest, "", through("kt", "", "kotlin.test"), []reading{
		{"assertTrue(x)", "truthy(x)"},
		{"assertTrue { x }", "truthy(lambda called)"},
		{`assertFalse("m") { x }`, "falsy(lambda called message:m)"},
		{`assertTrue(true) { "m" }`, "truthy(true message:lambda)"},
		{`assertTrue(x) { "m" }`, "truthy(-)?"},
		{`assertTrue("m", { x })`, "truthy(lambda called message:m)"},
		{`assertTrue(x, "m")`, "truthy(x message:m)"},
		{"assertEquals(3, x)", "equal method(x expected:3)"},
		{`assertEquals(3, x) { "m" }`, "equal method(x expected:3 message:lambda)"},
		{`assertEquals(3, x, "m")`, "equal method(x expected:3 message:m)"},
		{"assertEquals(3.0, x, 0.1)", "equal close(x expected:3 tolerance:0.1)"},
		{`assertEquals(3.0, x, 0.1) { "m" }`, "equal close(x expected:3 tolerance:0.1 message:lambda)"},
		{"assertEquals(3, x, s)", "equal(x)?"},
		{`assertEquals(actual = x, expected = 3, message = "m")`, "equal method(x expected:3 message:m)"},
		{"assertEquals(expected = 3.0, actual = x, absoluteTolerance = 0.1)", "equal close(x expected:3 tolerance:0.1)"},
		{"assertNotEquals(3, x)", "not_equal method(x expected:3)"},
		{`assertNotSame(s, x) { "m" }`, "nonidentity(x expected:s message:lambda)"},
		{`assertNull(x, "m")`, "absent(x message:m)"},
		{`assertNotNull(x, "m")`, "present(x message:m)"},
		{"assertNotNull(x) { println(it) }", "present(x)?"},
		{"assertIs<String>(x)", "type(x expected:String)"},
		{"assertIsNot<String>(x)", "not type(x expected:String)"},
		{"assertIs(x)", "type(x)?"},
		{`assertContains("abc", "a")`, "contains(abc expected:a)"},
		{`assertContains("abc", "a", ignoreCase = true)`, "contains ignores_case(abc expected:a)"},
		{`assertContains("abc", "a", true)`, "contains ignores_case(abc expected:a)"},
		{"assertContains(x, 3)", "(x)?"},
		{"assertContentEquals(x, s)", "equal elements method(s expected:x)"},
		{"expect(3) { x }", "equal method(lambda called expected:3)"},
		{`expect(3, "m") { x }`, "equal method(lambda called expected:3 message:m)"},
		{"expect(3, { x })", "equal method(lambda called expected:3)"},
		{"assertFails { x }", "must_fail(lambda failure:kotlin.Throwable)"},
		{`assertFails("m") { x }`, "must_fail(lambda failure:kotlin.Throwable message:m)"},
		{"assertFailsWith<IllegalStateException> { x }", "must_fail subtype(lambda failure:IllegalStateException)"},
		{`assertFailsWith<IllegalStateException>("m") { x }`, "must_fail subtype(lambda failure:IllegalStateException message:m)"},
		{"assertFailsWith(IllegalStateException::class) { x }", "must_fail subtype(lambda failure:IllegalStateException)"},
		{`assertFailsWith(IllegalStateException::class, "m") { x }`, "must_fail subtype(lambda failure:IllegalStateException message:m)"},
		{"assertFailsWith(IllegalStateException::class, { x })", "must_fail subtype(lambda failure:IllegalStateException)"},
		{`assertFailsWith<IllegalStateException>(message = "m") { x }`, "must_fail subtype(lambda failure:IllegalStateException message:m)"},
		{"assertFailsWith { x }", "must_fail subtype(lambda)?"},
		{"check(x)", "nothing"},
	})
	readsAll(t, "kt", kotlinTest, "", through("kt", "", "mine"), []reading{{"assertTrue { x }", "nothing"}})
}

func TestKotestSource(t *testing.T) {
	t.Parallel()
	const m = "io.kotest.matchers"
	readsAll(t, "kt", kotlinTest, "", extended("kt", m, m+".nulls", m+".booleans", m+".equals", m+".types", m+".ints", m+".doubles", m+".comparables"), []reading{
		{"x shouldBe 3", "equal own(x expected:3)"},
		{"x.shouldBe(3)", "equal own(x expected:3)"},
		{"x shouldNotBe 3", "not_equal own(x expected:3)"},
		{"x shouldBe s", "equal own(x expected:s) assumed"},
		{"x shouldBe beNull()", "absent(x)"},
		{"x shouldBe be(3)", "equal own(x expected:3)"},
		{"x shouldNotBe beNull()", "present(x)"},
		{"x should beNull()", "absent(x)"},
		{"x shouldNot beNull()", "present(x)"},
		{"x shouldNot be(3)", "not_equal own(x expected:3)"},
		{"x.should(beInstanceOf<String>())", "type(x expected:String)"},
		{"x should beInstanceOf(String::class)", "type(x expected:String)"},
		{"x should (beOfType<String>())", "type(x expected:String)"},
		{"x should s", "(-)?"},
		{"x should lt(3)", "lt(x bound:3)"},
		{"x.shouldBeNull()", "absent(x)"},
		{"x.shouldNotBeNull()", "present(x)"},
		{"x.shouldBeTrue()", "equal(x expected:true)"},
		{"x.shouldNotBeFalse()", "not_equal(x expected:false)"},
		{"x.shouldBeInstanceOf<String>()", "type(x expected:String)"},
		{"x.shouldNotBeInstanceOf<String>()", "not type(x expected:String)"},
		{"x.shouldBeTypeOf<String>()", "type(x expected:String)"},
		{"x shouldBeSameInstanceAs s", "identity(x expected:s)"},
		{"x shouldBeEqual 3", "equal method(x expected:3)"},
		{"x shouldBeGreaterThan 3", "gt(x bound:3)"},
		{"x shouldBeAtMost 3", "le(x bound:3)"},
		{"x.shouldBeZero()", "equal(x expected:0)"},
		{"x.shouldBePositive()", "gt(x bound:0)"},
		{"x.shouldBeBetween(1, 3)", "within(x bound:1 bound:3)"},
		{"x.shouldBeBetween(1.0, 3.0, 0.1)", "?"},
		{"x shouldBe (3.0 plusOrMinus 0.1)", "equal close(x expected:3 tolerance:0.1)"},
		{"x.shouldBeShop()", "nothing"},
	})
	readsAll(t, "kt", kotlinTest, "", extended("kt", m, m+".string"), []reading{
		{`s shouldContain "a"`, "contains(s expected:a)"},
		{`s shouldNotContain "a"`, "excludes(s expected:a)"},
		{"s shouldContain x", "(s expected:x)?"},
		{`s shouldMatch "a+"`, "pattern(s expected:a+)"},
		{`s shouldStartWith "a"`, "prefix(s expected:a)"},
		{`s shouldNotEndWith "a"`, "not suffix(s expected:a)"},
		{`s shouldContainIgnoringCase "a"`, "contains ignores_case(s expected:a)"},
		{"s shouldHaveLength 3", "equal(s expected:3)"},
		{"s shouldHaveMinLength 3", "ge(s bound:3)"},
		{"s.shouldBeEmpty()", "empty(s)"},
		{`s should startWith("a")`, "prefix(s expected:a)"},
		{`s shouldNot include("a")`, "excludes(s expected:a)"},
	})
	readsAll(t, "kt", kotlinTest, "", extended("kt", m, m+".collections"), []reading{
		{"x shouldContain 3", "contains own(x expected:3)"},
		{"x shouldNotContain 3", "excludes own(x expected:3)"},
		{"x.shouldContainExactly(1, 2)", "equal own(x item:1 item:2)"},
		{"x shouldContainExactly s", "equal own(x)?"},
		{"x.shouldContainAll(1, 2)", "contains method(x item:1 item:2)"},
		{"x shouldHaveSize 3", "equal(x expected:3)"},
		{"x shouldHaveAtLeastSize 3", "ge(x bound:3)"},
		{"x.shouldBeEmpty()", "empty(x)"},
		{"x.shouldNotBeEmpty()", "nonempty(x)"},
		{"x should haveSize(3)", "equal(x expected:3)"},
		{"x shouldNot contain(3)", "excludes own(x expected:3)"},
		{"x.shouldBeOneOf(1, 2)", "one_of identical(x item:1 item:2)"},
	})
	readsAll(t, "kt", kotlinTest, "", extended("kt", m+".maps"), []reading{
		{`x shouldContainKey "a"`, "has_key method(x expected:a)"},
		{`x.shouldNotContainKey("a")`, "lacks_key method(x expected:a)"},
		{`x.shouldContain("a", 3)`, "contains method(x key:a expected:3)"},
		{`x shouldContain ("a" to 3)`, "?"},
	})
	readsAll(t, "kt", kotlinTest, "", extended("kt", "io.kotest.assertions.throwables", "io.kotest.assertions", m+".throwable"), []reading{
		{"shouldThrow<IllegalStateException> { x }", "must_fail subtype(lambda failure:IllegalStateException)"},
		{"shouldThrowExactly<IllegalStateException> { x }", "must_fail exact(lambda failure:IllegalStateException)"},
		{"shouldThrow { x }", "must_fail subtype(lambda)?"},
		{"shouldThrowAny { x }", "must_fail(lambda failure:kotlin.Throwable)"},
		{`shouldThrowMessage("a") { x }`, "equal must_fail(lambda failure:kotlin.Throwable expected:a)"},
		{"shouldNotThrowAny { x }", "must_not_fail(lambda)"},
		{"shouldNotThrow<IllegalStateException> { x }", "must_not_fail(lambda)"},
		{"shouldFail { x }", "must_fail subtype(lambda failure:kotlin.AssertionError)"},
		{`x shouldHaveMessage "a"`, "equal loose(x expected:a)"},
		{"x shouldHaveMessage s", "(x expected:s)?"},
	})
	readsAll(t, "kt", kotlinTest, "", extended("kt", "mine"), []reading{{"x shouldBe 3", "nothing"}})
}

func TestKotlinJUnitSource(t *testing.T) {
	t.Parallel()
	readsAll(t, "kt", kotlinTest, "", through("kt", "", "org.junit.jupiter.api.Assertions"), []reading{
		{"assertTrue(x == 3)", "truthy(operator)"},
		{"assertTrue { x }", "truthy(lambda called)"},
		{`assertTrue(!x) { "m" }`, "truthy(operator message:lambda)"},
		{`assertTrue({ x }, "m")`, "truthy(lambda called message:m)"},
		{"assertTrue(x)", "truthy(x) assumed"},
		{`assertNull(x) { "m" }`, "absent(x message:lambda)"},
		{"assertEquals(3, x)", "equal method(x expected:3)"},
		{`Assertions.assertEquals(3, x) { "m" }`, "equal method(x expected:3 message:lambda)"},
		{"assertEquals(3.0, x, 0.1)", "equal close(x expected:3 tolerance:0.1)"},
		{`assertEquals(3.0, x, 0.1) { "m" }`, "equal close(x expected:3 tolerance:0.1 message:lambda)"},
		{"assertArrayEquals(s, x)", "equal deep method(x expected:s)"},
		{"assertThrows(IllegalStateException::class.java) { x }", "must_fail subtype(lambda failure:member)"},
		{`assertThrows(IllegalStateException::class.java, { x }, "m")`, "must_fail subtype(lambda failure:member message:m)"},
		{"assertThrowsExactly(IllegalStateException::class.java) { x }", "must_fail exact(lambda failure:member)"},
		{"assertDoesNotThrow { x }", "must_not_fail(lambda)"},
		{`assertDoesNotThrow({ x }) { "m" }`, "must_not_fail(lambda message:lambda)"},
		{"assertTimeout(s) { x }", "must_have(lambda limit:s)"},
		{"assertAll({ x }, { s })", "holds_checks(lambda other:lambda)"},
	})
	readsAll(t, "kt", kotlinTest, "", through("kt", "", "org.junit.jupiter.api"), []reading{
		{"assertThrows<IllegalStateException> { x }", "must_fail subtype(lambda failure:IllegalStateException)"},
		{`assertThrows<IllegalStateException>("m") { x }`, "must_fail subtype(lambda failure:IllegalStateException message:m)"},
		{`assertThrowsExactly<IllegalStateException>({ "m" }) { x }`, "must_fail exact(lambda failure:IllegalStateException message:lambda)"},
		{"assertThrows { x }", "must_fail subtype(lambda)?"},
		{"assertDoesNotThrow { x }", "must_not_fail(lambda)"},
		{`assertTimeout(s, "m") { x }`, "must_have(lambda limit:s message:m)"},
		{"assertInstanceOf<String>(x)", "type(x expected:String)"},
		{`assertAll("m", { x }, { s })`, "holds_checks(lambda other:lambda message:m)"},
		{"assertEquals(3, x)", "nothing"},
	})
	readsAll(t, "kt", kotlinTest, "", through("kt", "", "org.junit.Assert", "org.hamcrest.Matchers"), []reading{
		{`assertEquals("m", 3, x)`, "equal method(x message:m expected:3)"},
		{"assertEquals(3, x)", "equal method(x expected:3)"},
		{"assertThrows(IllegalStateException::class.java) { x }", "must_fail subtype(lambda failure:member)"},
		{`assertThrows("m", IllegalStateException::class.java) { x }`, "must_fail subtype(lambda message:m failure:member)"},
		{"assertThat(x, equalTo(3))", "equal deep method(x expected:3)"},
		{"assertThat(x, `is`(3))", "equal deep method(x expected:3)"},
	})
	readsAll(t, "kt", kotlinTest, "", through("kt", "", "org.hamcrest.MatcherAssert", "org.hamcrest.Matchers"), []reading{
		{`assertThat("m", x, greaterThan(3))`, "gt(x message:m bound:3)"},
	})
}

const rustTest = "#[test]\nfn price() {\n    HERE;\n}\n"

func TestRustSource(t *testing.T) {
	t.Parallel()
	readsAll(t, "rs", rustTest, "", through("rs", "", "std"), []reading{
		{"assert_eq!(x, 3)", "equal(x expected:3)"},
		{"debug_assert_ne!(x, 3)", "not_equal(x expected:3)"},
		{`assert!(x, "{}", y)`, "truthy(x item:{} item:y)"},
		{"assert!(x == 3)", "truthy(operator)"},
		{"assert_eq!(x)", "equal(x)?"},
	})
	readsAll(t, "rs", rustTest, "", through("rs", "", "pretty_assertions"), []reading{{"assert_str_eq!(x, y)", "equal(x expected:y)"}})
	readsAll(t, "rs", rustTest, "", through("rs", "", "assert_matches"), []reading{{"assert_matches!(x, Some(3))", "variant(x expected:call)"}})
	readsAll(t, "rs", rustTest, "", through("rs", "", "mine"), []reading{{"assert_eq!(x, 3)", "nothing"}})
}

// TestReturned reads what the call itself gives.
func TestReturned(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ surface, file, source, module, want string }{
		{"java", javaTest, "assertDoesNotThrow(() -> x.run())", "org.junit.jupiter.api.Assertions", "result"},
		{"java", javaTest, "assertInstanceOf(String.class, x)", "org.junit.jupiter.api.Assertions", "subject"},
		{"java", javaTest, "assertThrows(String.class, () -> x.run())", "org.junit.Assert", "failure"},
		{"java", javaTest, "assertNull(x)", "org.junit.Assert", "nothing"},
		{"kt", kotlinTest, "assertNotNull(x)", "kotlin.test", "subject"},
		{"kt", kotlinTest, "assertNotNull(x) { y }", "kotlin.test", "nothing"},
		{"kt", kotlinTest, "assertFailsWith<E> { x }", "kotlin.test", "failure"},
		{"rs", rustTest, "matches!(x, Some(3))", "std", "passed"},
	} {
		s := st.Surface(t, c.surface)
		tree, err := syntax.Parse("x"+s.Extensions[0], s, []byte(strings.Replace(c.file, "HERE", c.source, 1)))
		if err != nil {
			t.Fatal(err)
		}
		e, ok := Read(Context{Program: through(c.surface, "", c.module), Set: frameworks.Builtin()}, expressionAt(tree.Root(), strings.Index(c.file, "HERE")))
		if !ok || e.Value.Is != c.want {
			t.Errorf("%s: got %+v", c.source, e.Value)
		}
	}
}
