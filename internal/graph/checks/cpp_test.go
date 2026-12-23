package checks

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// cppNames stands for the resolver, which does not answer for C++ yet. A bare name
// is a macro of the header, or of the namespace that is used.
type cppNames struct {
	fake
	header string
	spaces []string
	groups []string
}

func (w cppNames) Identity(n syntax.Node) resolve.Identity {
	switch n.Kind() {
	case syntax.Call:
		return w.Identity(n.One(syntax.PartCallee))
	case syntax.Type:
		return w.Identity(n.One(syntax.PartName))
	case syntax.Member:
		name := n.One(syntax.PartName).Name()
		for _, space := range w.spaces {
			if path(n.One(syntax.PartObject)) == strings.TrimPrefix(space, "::") {
				return w.known(space, name)
			}
		}
	case syntax.Name:
		for _, from := range append([]string{w.header}, w.spaces...) {
			if id := w.known(from, n.Name()); id.Outcome != resolve.Unknown {
				return id
			}
		}
	}
	return resolve.Identity{}
}

func (w cppNames) known(module, name string) resolve.Identity {
	id := resolve.Identity{Outcome: resolve.External, Module: module, Members: []string{name}}
	if _, ok := frameworks.Builtin().Row("cpp", id); ok {
		return id
	}
	for _, group := range w.groups {
		if _, ok := frameworks.Builtin().Matcher("cpp", group, id); ok {
			return id
		}
	}
	return resolve.Identity{}
}

func path(n syntax.Node) string {
	if n.Kind() == syntax.Member {
		return path(n.One(syntax.PartObject)) + "::" + n.One(syntax.PartName).Name()
	}
	return n.Name()
}

const cppTest = "void test() {\n  HERE;\n}\n"

func TestGoogleTestRows(t *testing.T) {
	t.Parallel()
	for _, header := range []string{"gtest/gtest.h", "gmock/gmock.h"} {
		readsSource(t, "cpp", cppTest, cppNames{header: header, spaces: []string{"::testing"}, groups: []string{"gmock"}}, nil, map[string]reading{
			"equality":                 {`EXPECT_EQ(x, 3)`, "equal(x expected:3)"},
			"fatal":                    {`ASSERT_EQ(x, 3)`, "equal(x expected:3)"},
			"old name":                 {`GTEST_ASSERT_EQ(x, 3)`, "equal(x expected:3)"},
			"message":                  {`EXPECT_EQ(x, 3) << "m"`, "equal(x expected:3 message:m)"},
			"two messages":             {`EXPECT_EQ(x, 3) << "m" << y`, "equal(x expected:3 message:m message:y)"},
			"truth":                    {`EXPECT_TRUE(x)`, "truthy(x)"},
			"falsehood":                {`EXPECT_FALSE(x)`, "falsy(x)"},
			"bound":                    {`EXPECT_LT(x, 3)`, "lt(x bound:3)"},
			"text":                     {`EXPECT_STREQ(x, "a")`, "equal deep(x expected:a)"},
			"text in any case":         {`EXPECT_STRCASENE(x, "a")`, "not_equal deep ignores_case(x expected:a)"},
			"ulps":                     {`EXPECT_DOUBLE_EQ(x, 3.0)`, "equal close(x expected:3 tolerance:4)"},
			"tolerance":                {`EXPECT_NEAR(x, 3.0, 0.5)`, "equal close(x expected:3 tolerance:0.5)"},
			"thrown type":              {`EXPECT_THROW(f(x), std::runtime_error)`, "must_fail subtype(call failure:member)"},
			"block that throws":        {`EXPECT_THROW({ f(x); g(x); }, Failure)`, "must_fail subtype(block failure:Failure)"},
			"anything thrown":          {`ASSERT_ANY_THROW(f(x))`, "must_fail(call)"},
			"nothing thrown":           {`EXPECT_NO_THROW(f(x))`, "must_not_fail(call)"},
			"death":                    {`EXPECT_DEATH(f(x), "bad")`, "pattern must_end(call expected:bad)"},
			"exit":                     {`EXPECT_EXIT(f(x), testing::ExitedWithCode(1), "bad")`, "pattern must_end(call predicate:call expected:bad)"},
			"predicate of one value":   {`EXPECT_PRED1(ready, x)`, "predicate(x predicate:ready item:x)"},
			"formatter":                {`EXPECT_PRED_FORMAT2(close, x, 3)`, "(x predicate:close item:x item:3)?"},
			"death in some builds":     {`EXPECT_DEBUG_DEATH(f(x), "bad")`, "(call arguments:bad)?"},
			"fatal failure inside":     {`ASSERT_NO_FATAL_FAILURE(check(x))`, "holds_checks(call)"},
			"predicate":                {`EXPECT_PRED2(less, x, 3)`, "predicate(x predicate:less item:x item:3)"},
			"macro without a row":      {`EXPECT_SHINY(x)`, "nothing"},
			"call of the same name":    {`a.EXPECT_EQ(x, 3)`, "nothing"},
			"failure that is no check": {`FAIL() << "m"`, ""},
			"skip":                     {`GTEST_SKIP() << "m"`, ""},
		})
	}
}

func TestGoogleMockMatchers(t *testing.T) {
	t.Parallel()
	readsSource(t, "cpp", cppTest, cppNames{header: "gmock/gmock.h", spaces: []string{"::testing"}, groups: []string{"gmock"}}, nil, map[string]reading{
		"value":                  {`EXPECT_THAT(x, 3)`, "equal(x expected:3)"},
		"value that may be more": {`EXPECT_THAT(x, y)`, "equal(x expected:y) assumed"},
		"equality":               {`EXPECT_THAT(x, Eq(3))`, "equal(x expected:3)"},
		"full name":              {`ASSERT_THAT(x, testing::Eq(3))`, "equal(x expected:3)"},
		"message":                {`EXPECT_THAT(x, Eq(3)) << "m"`, "equal(x expected:3 message:m)"},
		"truth":                  {`EXPECT_THAT(x, IsTrue())`, "truthy(x)"},
		"nothing in it":          {`EXPECT_THAT(x, IsEmpty())`, "empty(x)"},
		"anything":               {`EXPECT_THAT(x, _)`, "(x matcher:{})"},
		"negated":                {`EXPECT_THAT(x, Not(Eq(3)))`, "not_equal(x expected:3)"},
		"negated value":          {`EXPECT_THAT(x, Not(3))`, "not_equal(x expected:3)"},
		"size":                   {`EXPECT_THAT(x, SizeIs(3))`, "equal(x expected:3)"},
		"size by a matcher":      {`EXPECT_THAT(x, SizeIs(Gt(3)))`, "gt(x bound:3)"},
		"elements":               {`EXPECT_THAT(x, ElementsAre(1, Gt(2)))`, "equal(x item:1 item:{gt(- bound:2)})"},
		"no elements":            {`EXPECT_THAT(x, ElementsAre())`, "empty(x)"},
		"matcher, then value":    {`EXPECT_THAT(x, ElementsAre(Gt(2), 1))`, "equal(x item:{gt(- bound:2)} item:1)"},
		"in any order":           {`EXPECT_THAT(x, UnorderedElementsAre(1, 2))`, "equal ignores_order(x item:1 item:2)"},
		"element":                {`EXPECT_THAT(x, Contains(1))`, "contains(x expected:1)"},
		"both":                   {`EXPECT_THAT(x, AllOf(Gt(1), Lt(3)))`, "equal(x item:{gt(- bound:1)} item:{lt(- bound:3)})"},
		"text":                   {`EXPECT_THAT(x, HasSubstr("a"))`, "contains(x expected:a)"},
		"pattern":                {`EXPECT_THAT(x, MatchesRegex("a.*"))`, "pattern(x expected:a.*)"},
		"thrown":                 {`EXPECT_THAT(f, Throws<Failure>())`, "must_fail subtype(f failure:Failure)"},
		"matcher of the project": {`EXPECT_THAT(x, IsShiny())`, "equal(x expected:call) assumed"},
		"death by a matcher":     {`EXPECT_DEATH(f(x), HasSubstr("a"))`, "pattern must_end(call matcher:{contains(- expected:a)})"},
	})
}

func TestGoogleMockCalls(t *testing.T) {
	t.Parallel()
	names := cppNames{header: "gmock/gmock.h", spaces: []string{"::testing"}, groups: []string{"gmock", "gmock-count", "gmock-action"}}
	for _, c := range []struct{ source, want, gives string }{
		{`EXPECT_CALL(m, get(3))`, "interaction(m call:call count:1)", ""},
		{`EXPECT_CALL(m, get)`, "interaction(m call:get count:1)", ""},
		{`EXPECT_CALL(m, get())`, "interaction(m call:call count:1)", ""},
		{`EXPECT_CALL(m, get(3)).Times(2)`, "interaction(m call:call count:2)", ""},
		{`EXPECT_CALL(m, get(3)).Times(AtLeast(2))`, "interaction(m call:call count least:2)", ""},
		{`EXPECT_CALL(m, get(3)).Times(testing::Between(1, 3))`, "interaction(m call:call count least:1 count most:3)", ""},
		{`EXPECT_CALL(m, get(3)).Times(AnyNumber())`, "interaction(m call:call count least:0)", ""},
		{`EXPECT_CALL(m, get(3)).Times(n)`, "interaction(m call:call count:1)?", ""},
		{`EXPECT_CALL(m, get(3)).WillOnce(Return(5))`, "interaction(m call:call count:1)", "value 5 once"},
		{`EXPECT_CALL(m, get(3)).WillOnce(Return(5)).WillOnce(Return(6))`, "interaction(m call:call count unknown:)", "value 5 once; value 6 once"},
		{`EXPECT_CALL(m, get(3)).WillRepeatedly(Return(5))`, "interaction(m call:call count unknown:)", "value 5"},
		{`EXPECT_CALL(m, get(3)).WillOnce(Return(5)).WillRepeatedly(Return(6))`, "interaction(m call:call count unknown:)", "value 5 once; value 6"},
		{`EXPECT_CALL(m, get(3)).Times(1).WillOnce(Return(5))`, "interaction(m call:call count:1)", "value 5 once"},
		{`EXPECT_CALL(m, get(3)).Times(2).WillOnce(Return(5)).WillOnce(Return(6))`, "interaction(m call:call count:2)", "value 5 once; value 6 once"},
		{`EXPECT_CALL(m, get(3)).Times(4).WillRepeatedly(Return(5))`, "interaction(m call:call count:4)", "value 5"},
		{`EXPECT_CALL(m, get(3)).WillOnce(Invoke(f))`, "interaction(m call:call count:1)", "implementation f once"},
		{`EXPECT_CALL(m, get(3)).WillOnce([](int x) { return x; })`, "interaction(m call:call count:1)", "value lambda once"},
		{`EXPECT_CALL(m, get(3)).WillOnce(Throw(e))`, "interaction(m call:call count:1)", "failure e once"},
		{`EXPECT_CALL(m, get(3)).WillOnce(DoAll(save, Return(5)))`, "interaction(m call:call count:1)", "?"},
		{`EXPECT_CALL(m, get(3)).WillOnce(action)`, "interaction(m call:call count:1)", "?"},
		{`EXPECT_CALL(m, get(3)).With(Lt())`, "interaction(m call:call count:1)?; ?", ""},
		{`ON_CALL(m, get(3)).WillByDefault(Return(5))`, "", "value 5"},
	} {
		e, ok := Read(Context{Program: names, Set: frameworks.Builtin()}, cppExpression(t, c.source))
		if got := said(e, ok); got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.source, got, c.want)
		}
		if got := givenBy(e); got != c.gives {
			t.Errorf("%s gives %s, want %s", c.source, got, c.gives)
		}
	}
	for define, want := range map[string]string{"#define LOAD get\n": "get", "#ifdef FAST\n#define LOAD get\n#endif\n": "", "": "LOAD"} {
		tree, err := syntax.Parse("x.cc", st.Surface(t, "cpp"), []byte(define+strings.Replace(cppTest, "HERE", "EXPECT_CALL(m, LOAD)", 1)))
		if err != nil {
			t.Fatal(err)
		}
		e, _ := Read(Context{Program: names, Set: frameworks.Builtin()}, expressionAt(tree.Root(), len(define)+strings.Index(cppTest, "HERE")))
		if s := e.Steps[0]; s.Operands[0].Value.Text != want || (len(s.Gaps) > 0) != (want == "") {
			t.Errorf("after %q: the member is %q, gaps %v", define, s.Operands[0].Value.Text, s.Gaps)
		}
	}
	e, _ := Read(Context{Program: names, Set: frameworks.Builtin()}, cppExpression(t, `EXPECT_CALL(m, get(_, Gt(3), 4))`))
	var got []string
	for _, o := range e.Steps[0].Operands[0].Arguments {
		if o.Matcher != nil {
			got = append(got, "{"+said(*o.Matcher, true)+"}")
		} else {
			got = append(got, shown(o.Node))
		}
	}
	if want := "{} {gt(- bound:3)} 4"; strings.Join(got, " ") != want {
		t.Errorf("arguments: got %v, want %s", got, want)
	}
}

func cppExpression(t *testing.T, source string) syntax.Node {
	t.Helper()
	tree, err := syntax.Parse("x.cc", st.Surface(t, "cpp"), []byte(strings.Replace(cppTest, "HERE", source, 1)))
	if err != nil || len(tree.Losses()) > 0 {
		t.Fatalf("%s does not parse: %v", source, err)
	}
	return expressionAt(tree.Root(), strings.Index(cppTest, "HERE"))
}

// Whoever reads the check needs to know that a return in the argument leaves the
// function around it.
func TestWrittenCode(t *testing.T) {
	t.Parallel()
	names := cppNames{header: "gtest/gtest.h", spaces: []string{"::testing"}}
	for source, written := range map[string]bool{`EXPECT_THROW({ f(x); }, Failure)`: true, `EXPECT_TRUE(f(x))`: false} {
		e, ok := Read(Context{Program: names, Set: frameworks.Builtin()}, cppExpression(t, source))
		if !ok || e.Steps[0].Subject.Source.Written != written {
			t.Errorf("%s: the argument is the code that runs: %v", source, !written)
		}
	}
}

// givenBy writes what the calls of a double give.
func givenBy(e Expression) string {
	var out []string
	for _, s := range e.Steps {
		for _, by := range append([]Step{s}, s.Sets...) {
			if by.Row.Sets == "" {
				continue
			}
			if len(by.Gaps)+len(by.Unknown) > 0 {
				out = append(out, "?")
				continue
			}
			row, text := by.Row, ""
			if by.States != nil {
				row = by.States
			}
			for _, o := range by.Operands {
				if o.Role == frameworks.AsResult {
					text = row.Sets + " " + shown(o.Node)
				}
			}
			if by.Row.Once {
				text += " once"
			}
			out = append(out, text)
		}
	}
	return strings.Join(out, "; ")
}

func TestCatch2Rows(t *testing.T) {
	t.Parallel()
	for _, header := range []string{"catch2/catch_test_macros.hpp", "catch2/catch_template_test_macros.hpp", "catch2/catch_all.hpp", "catch2/catch.hpp", "catch.hpp"} {
		readsSource(t, "cpp", cppTest, cppNames{header: header, spaces: []string{"::Catch::Matchers", "::Catch"}, groups: []string{"catch2", "catch2-approx"}}, nil, map[string]reading{
			"fatal":              {`REQUIRE(x == 3)`, "truthy(operator)"},
			"recorded":           {`CHECK(x)`, "truthy(x)"},
			"prefixed":           {`CATCH_REQUIRE_FALSE(x)`, "falsy(x)"},
			"comma in it":        {`REQUIRE(f<int, long>(x))`, "truthy(call)"},
			"thrown":             {`REQUIRE_THROWS(f(x))`, "must_fail(call)"},
			"thrown type":        {`CHECK_THROWS_AS(f(x), Failure)`, "must_fail subtype(call failure:Failure)"},
			"nothing thrown":     {`REQUIRE_NOTHROW(f(x))`, "must_not_fail(call)"},
			"at compile time":    {`STATIC_REQUIRE(x)`, "truthy(x)"},
			"only a report":      {`CHECK_NOFAIL(x)`, ""},
			"log":                {`INFO("m")`, ""},
			"skip":               {`SKIP("m")`, ""},
			"macro without rows": {`REQUIRE_SHINY(x)`, "nothing"},
		})
	}
	for _, header := range []string{
		"catch2/matchers/catch_matchers.hpp", "catch2/matchers/catch_matchers_all.hpp", "catch2/matchers/catch_matchers_string.hpp",
		"catch2/matchers/catch_matchers_exception.hpp", "catch2/matchers/catch_matchers_container_properties.hpp",
		"catch2/matchers/catch_matchers_range_equals.hpp", "catch2/matchers/catch_matchers_predicate.hpp",
		"catch2/matchers/catch_matchers_contains.hpp", "catch2/matchers/catch_matchers_templated.hpp",
		"catch2/matchers/catch_matchers_vector.hpp", "catch2/matchers/catch_matchers_floating_point.hpp",
		"catch2/matchers/catch_matchers_quantifiers.hpp",
	} {
		readsSource(t, "cpp", cppTest, cppNames{header: header, spaces: []string{"::Catch::Matchers", "::Catch"}, groups: []string{"catch2"}}, nil, map[string]reading{
			"message":                {`REQUIRE_THROWS_WITH(f(x), "bad")`, "equal must_fail deep(call expected:bad)"},
			"message by a matcher":   {`CHECK_THROWS_WITH(f(x), ContainsSubstring("bad"))`, "equal must_fail deep(call matcher:{contains(- expected:bad)})"},
			"type and matcher":       {`REQUIRE_THROWS_MATCHES(f(x), Failure, Message("bad"))`, "must_fail subtype(call failure:Failure matcher:{equal deep(- expected:bad)})"},
			"text":                   {`CHECK_THAT(x, Equals("a"))`, "equal deep(x expected:a)"},
			"full name":              {`REQUIRE_THAT(x, Catch::Matchers::StartsWith("a"))`, "prefix(x expected:a)"},
			"case ignored":           {`REQUIRE_THAT(x, StartsWith("a", Catch::CaseSensitive::No))`, "(x matcher:{?})"},
			"whole pattern":          {`REQUIRE_THAT(x, Matches("a.*"))`, "pattern(x expected:a.*)"},
			"tolerance":              {`REQUIRE_THAT(x, WithinAbs(3.0, 0.5))`, "equal close(x expected:3 tolerance:0.5)"},
			"text or element":        {`REQUIRE_THAT(x, Contains(y))`, "(x)?"},
			"element":                {`REQUIRE_THAT(x, Contains(3))`, "contains(x expected:3)"},
			"matcher of the project": {`REQUIRE_THAT(x, IsShiny())`, "(x)?"},
		})
	}
}

func TestDoctestRows(t *testing.T) {
	t.Parallel()
	for _, header := range []string{"doctest/doctest.h", "doctest.h"} {
		readsSource(t, "cpp", cppTest, cppNames{header: header, spaces: []string{"::doctest"}, groups: []string{"doctest"}}, nil, map[string]reading{
			"fatal":              {`REQUIRE(x == 3)`, "truthy(operator)"},
			"recorded":           {`CHECK_FALSE(x)`, "falsy(x)"},
			"values":             {`CHECK_EQ(x, 3)`, "equal(x expected:3)"},
			"older name":         {`FAST_REQUIRE_LT(x, 3)`, "lt(x bound:3)"},
			"prefixed":           {`DOCTEST_CHECK_NE(x, 3)`, "not_equal(x expected:3)"},
			"message":            {`CHECK_MESSAGE(x, "m", y)`, "truthy(x item:m item:y)"},
			"thrown type":        {`CHECK_THROWS_AS(f(x), Failure)`, "must_fail subtype(call failure:Failure)"},
			"thrown message":     {`CHECK_THROWS_WITH(f(x), "bad")`, "equal must_fail deep(call expected:bad)"},
			"part of a message":  {`CHECK_THROWS_WITH(f(x), doctest::Contains("bad"))`, "equal must_fail deep(call matcher:{contains(- expected:bad)})"},
			"message and type":   {`REQUIRE_THROWS_WITH_AS(f(x), "bad", Failure)`, "equal must_fail subtype deep(call expected:bad failure:Failure)"},
			"nothing thrown":     {`CHECK_NOTHROW(f(x))`, "must_not_fail(call)"},
			"only a report":      {`WARN_EQ(x, 3)`, ""},
			"macro without rows": {`CHECK_SHINY(x)`, "nothing"},
		})
	}
}

// Approx takes part in ==, on either side.
func TestCppApprox(t *testing.T) {
	t.Parallel()
	for header, space := range map[string]string{"catch2/catch_all.hpp": "::Catch", "doctest/doctest.h": "::doctest"} {
		names := cppNames{header: header, spaces: []string{space}, groups: []string{"catch2-approx", "doctest"}}
		readsSource(t, "cpp", cppTest, names, nil, map[string]reading{
			"in a condition": {`REQUIRE(x == Approx(3.0))`, "truthy(operator)"},
		})
		for name, close := range map[string]bool{"Approx": true, "Exact": false} {
			if _, _, ok := frameworks.Builtin().Equal("cpp", resolve.Identity{Outcome: resolve.External, Module: space, Members: []string{name}}); ok != close {
				t.Errorf("%s::%s takes part in equality: %v", space, name, ok)
			}
		}
	}
}

func TestStaticAssertTypeEq(t *testing.T) {
	t.Parallel()
	readsSource(t, "cpp", cppTest, cppNames{header: "gtest/gtest.h", spaces: []string{"::testing"}}, nil, map[string]reading{
		"same type":            {`testing::StaticAssertTypeEq<int, Price>()`, "type(Price expected:int)"},
		"type of one's own":    {`shop::StaticAssertTypeEq<int, Price>()`, "nothing"},
		"property of the test": {`testing::Test::RecordProperty("a", x)`, "nothing"},
	})
}

// What a failure and a skip leave decides what runs after them.
func TestCppFailures(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		header, name, effect, failure, throws string
		recorded                              bool
	}{
		{"gtest/gtest.h", "EXPECT_EQ", "check", "record", "", false},
		{"gtest/gtest.h", "ASSERT_EQ", "check", "end_function", "", false},
		{"gmock/gmock.h", "EXPECT_THAT", "check", "record", "", false},
		{"gmock/gmock.h", "ASSERT_THAT", "check", "end_function", "", false},
		{"gtest/gtest.h", "ADD_FAILURE", "failure", "record", "", false},
		{"gtest/gtest.h", "FAIL", "failure", "end_function", "", false},
		{"gtest/gtest.h", "GTEST_SKIP", "skip", "end_function", "", false},
		{"gtest/gtest.h", "SUCCEED", "none", "", "", false},
		{"catch2/catch_all.hpp", "CHECK", "check", "record", "", false},
		{"catch2/catch_all.hpp", "REQUIRE", "check", "throw", "::Catch::TestFailureException", true},
		{"catch2/catch_all.hpp", "FAIL", "failure", "throw", "::Catch::TestFailureException", true},
		{"catch2/catch_all.hpp", "FAIL_CHECK", "failure", "record", "", false},
		{"catch2/catch_all.hpp", "SKIP", "skip", "throw", "::Catch::TestSkipException", false},
		{"catch2/catch_all.hpp", "CHECK_NOFAIL", "none", "", "", false},
		{"doctest/doctest.h", "CHECK", "check", "record", "", false},
		{"doctest/doctest.h", "REQUIRE", "check", "throw", "::doctest::detail::TestFailureException", true},
		{"doctest/doctest.h", "WARN", "none", "", "", false},
	} {
		m, ok := frameworks.Builtin().Row("cpp", resolve.Identity{Outcome: resolve.External, Module: c.header, Members: []string{c.name}})
		if !ok {
			t.Errorf("%s of %s has no row", c.name, c.header)
			continue
		}
		r, _ := m.Check(frameworks.Call{})
		if r.Effect != c.effect || r.Failure != c.failure || r.Throws != c.throws || r.Recorded != c.recorded {
			t.Errorf("%s of %s: %s, %s %s, recorded %v", c.name, c.header, r.Effect, r.Failure, r.Throws, r.Recorded)
		}
	}
}
