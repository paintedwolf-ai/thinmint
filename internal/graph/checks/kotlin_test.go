package checks

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
)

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
		{"assertEquals(3, x, s)", "equal(x expected:3)?"},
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
		{"assertContains(x, 3)", "(x expected:3)?"},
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

// notYet reads as readsAs does, and expects each case to fail for the reason
// that the item gives. A case that reads as it should belongs with the others.
func notYet(t *testing.T, item string, say func(Expression, bool) string, names Names, cases []reading) {
	t.Helper()
	for _, c := range cases {
		right := false
		readsAs(t, func(e Expression, ok bool) string {
			right = say(e, ok) == c.want
			return c.want
		}, "kt", kotlinTest, names, nil, map[string]reading{c.source: c})
		if right {
			t.Errorf("%s: %s is right now, so its mark can go", item, c.source)
		}
	}
}

func TestKotlinNotYet(t *testing.T) {
	t.Parallel()
	const parser = "mapping lanes 129, an infix call before a call with type arguments"
	notYet(t, parser, said, extended("kt", "io.kotest.matchers", "io.kotest.matchers.types"), []reading{
		{"x should beInstanceOf<String>()", "type(x expected:String)"},
		{"x shouldNot beOfType<String>()", "not type(x expected:String)"},
	})
	mockk := extended("kt", "io.mockk", "io.mockk.MockKVerificationScope", "io.mockk.MockKMatcherScope")
	notYet(t, parser, doubled, mockk, []reading{
		{"every { x.get(1) } returns mockk<Shop>()", "double; step sets value call"},
	})
}

// TestMockKBlocks reads blocks that are no single call of a double, and a property.
func TestMockKBlocks(t *testing.T) {
	t.Parallel()
	mockk := extended("kt", "io.mockk", "io.mockk.MockKVerificationScope", "io.mockk.MockKMatcherScope")
	readsAll(t, "kt", kotlinTest, "", mockk, []reading{
		{"verify { x.save(1); x.save(2) }", "interaction(- call:lambda)?"},
		{"verify { x wasNot Called }", "interaction(- call:lambda)?"},
		{"verify { x.name }", "interaction(- call:lambda)"},
	})
}

func TestKotestBlocks(t *testing.T) {
	t.Parallel()
	const at = "io.kotest.assertions"
	names := extended("kt", at, at+".nondeterministic")
	readsAs(t, func(e Expression, ok bool) string {
		if ok && len(e.Steps) == 1 && e.Steps[0].Row.Gathers {
			return said(e, ok) + " gathers"
		}
		return said(e, ok)
	}, "kt", kotlinTest, names, nil, map[string]reading{
		"gathers":           {"assertSoftly { f(x) }", "holds_checks(lambda) gathers"},
		"gathers for one":   {"assertSoftly(x) { f(it) }", "holds_checks(lambda message:x) gathers"},
		"gathers for two":   {"assertSoftly(x, s) { f(it) }", "?"},
		"clue":              {`withClue("m") { f(x) }`, "holds_checks(lambda message:m)"},
		"value as clue":     {"x.asClue { f(it) }", "holds_checks(lambda)"},
		"until it holds":    {"eventually(100) { f(x) }", "holds_checks(lambda limit:100)"},
		"as long as":        {"continually(100) { f(x) }", "holds_checks(lambda limit:100)"},
		"of another module": {"soften { f(x) }", "nothing"},
	})
}

func TestKotestUnmodeledSource(t *testing.T) {
	t.Parallel()
	const m = "io.kotest.matchers"
	readsAll(t, "kt", kotlinTest, "", extended("kt", m, m+".collections", m+".file", "io.kotest.assertions", "io.kotest.inspectors"), []reading{
		{"x.shouldBeSorted()", "(-)?"},
		{"x.shouldBeAFile()", "(-)?"},
		{"x should beSorted()", "(x)?"},
		{"x shouldBe beSorted()", "(x)?"},
		{"x.forAll { it shouldBe 3 }", "(-)?"},
		{"x.sorted()", "nothing"},
	})
}

// expects says which call a check expects, by its arguments, and how often.
func expects(e Expression, ok bool) string {
	if !ok || len(e.Steps) != 1 {
		return "nothing"
	}
	var out []string
	s := e.Steps[0]
	for _, o := range s.Operands {
		if o.Role != frameworks.AsCall {
			out = append(out, strings.TrimSpace(string(o.Role)+":"+shown(o.Node)+" "+o.Row.Counts))
			continue
		}
		var of []string
		for _, a := range o.Arguments {
			if a.Matcher != nil {
				of = append(of, "{"+said(*a.Matcher, true)+"}")
			} else {
				of = append(of, shown(a.Node))
			}
		}
		out = append(out, "("+strings.Join(of, " ")+")")
	}
	if len(s.Gaps)+len(s.Unknown) > 0 {
		out = append(out, "?")
	}
	return strings.Join(out, " ")
}

func TestMockKSource(t *testing.T) {
	t.Parallel()
	names := extended("kt", "io.mockk", "io.mockk.MockKVerificationScope", "io.mockk.MockKMatcherScope")
	readsAll(t, "kt", kotlinTest, "", names, []reading{
		{"verifyOrder { x.save(1) }", "(-)?"},
		{"confirmVerified(x)", "(-)?"},
		{"check(x)", "nothing"},
	})
	readsAs(t, expects, "kt", kotlinTest, names, nil, map[string]reading{
		"one call":              {"verify { x.save(1) }", "(1)"},
		"for coroutines":        {"coVerify { x.save(eq(1)) }", "({equal deep method(- expected:1)})"},
		"a number of calls":     {"verify(exactly = 2) { x.save(1) }", "(1) count:2"},
		"no call":               {"verify(exactly = 0) { x.save(any()) }", "({}) count:0"},
		"at least":              {"verify(atLeast = 2) { x.save(more(3)) }", "({gt(- bound:3)}) count:2 least"},
		"at most":               {"verify(atMost = 2) { x.save(1) }", "(1) ?"},
		"in some time":          {"verify(timeout = 100) { x.save(1) }", "(1) limit:100"},
		"with a negation":       {"verify { x.save(not(eq(3))) }", "({not_equal deep method(- expected:3)})"},
		"with a predicate":      {"verify { x.save(match { it }) }", "({predicate(- predicate:lambda)})"},
		"with checks":           {"verify { x.save(withArg { it }) }", "({(-)?})"},
		"with another argument": {"verify { x.save(1, less(3, andEquals = true)) }", "(1 {le(- bound:3)})"},
	})
	cases := map[string]reading{}
	for _, c := range []reading{
		{"mockk<Shop>()", "double"},
		{"mockk<Shop>(relaxed = true)", "double"},
		{`mockk<Shop>("shop")`, "double"},
		{"mockk<Shop>(relaxed = x)", "double"},
		{"spyk<Shop>()", "double sets original"},
		{"spyk(x)", "double sets original ?"},
		{"spyk(3)", "double sets original 3"},
		{"every { x.get(1) } returns 3", "double; step sets value 3"},
		{"every { x.get(any()) } throws x", "double; step sets failure x"},
		{"every { x.get(1) } answers { 3 }", "double; step sets implementation lambda"},
		{"every { x.get(1) } returnsMany listOf(1, 2)", "double;  ?"},
		{"every { x.get(1) } returns 3 andThen 4", "double; step sets value 3; step sets implementation ?"},
		{"every { x.get(1) } just x", "double; step ?"},
		{"justRun { x.save(1) }", "double sets value -"},
		{"clearMocks(x)", "double sets value clears ?"},
		{"clearAllMocks()", "double sets value clears ?"},
		{"unmockkAll()", "double ends all"},
	} {
		cases[c.source] = c
	}
	readsAs(t, doubled, "kt", kotlinTest, names, nil, cases)
}
