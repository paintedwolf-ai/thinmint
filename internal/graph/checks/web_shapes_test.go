package checks

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// webNames is what the names in these sources refer to, until the resolver
// answers for JavaScript and TypeScript.
var webNames = map[string][]string{
	"jest": {"@jest/globals", "expect"}, "jestObject": {"@jest/globals", "jest"}, "bun": {"bun:test", "expect"},
	"vitest": {"vitest", "expect"}, "vi": {"vitest", "vi"}, "viGlobal": {"", "vi"}, "expect": {"", "expect"},
	"chai": {"chai", "expect"}, "assert": {"chai", "assert"}, "vitestAssert": {"vitest", "assert"},
	"node": {"node:assert"}, "strict": {"node:assert/strict"}, "tape": {"tape", "Test"}, "context": {"node:test", "TestContext", "assert"},
	"page": {"@playwright/test", "expect"}, "types": {"expect-type", "expectTypeOf"}, "vitestTypes": {"vitest", "assertType"},
	"sinon": {"sinon"}, "library": {"@testing-library/dom"}, "TypeError": {"globalThis", "TypeError"},
}

// meanings reads the first expression with a meaning in each source.
func meanings(t *testing.T, runners []string, cases map[string]string) {
	t.Helper()
	for source, want := range cases {
		tree, err := syntax.Parse("x.ts", st.Surface(t, "ts"), []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		if len(tree.Losses()) > 0 {
			t.Errorf("%s does not parse", source)
			continue
		}
		in := Context{Program: supplied{names: webNames}, Set: frameworks.Builtin(), Runners: runners}
		if got := meaning(in, tree.Root()); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", source, got, want)
		}
	}
}

// TestSharedMatchers reads the matchers of Jest through each expect that has them.
func TestSharedMatchers(t *testing.T) {
	t.Parallel()
	shared := map[string]string{
		`(x).toEqual(y)`:                              "equal deep ignores_absent(x expected:y) assumed",
		`(x).toBeGreaterThan(3)`:                      "gt(x bound:3)",
		`(x).not.toBeNull()`:                          "present(x)",
		`(x).toBeCloseTo(3, 5)`:                       "equal close(x expected:3 tolerance:5)",
		`(x).rejects.toBe(3)`:                         "identity same_value(x expected:3)",
		`(x).resolves.toBe(3)`:                        "identity same_value(x expected:3)",
		`(f).toThrow()`:                               "must_fail(f)",
		`(f).toThrow(TypeError)`:                      "must_fail(f failure:TypeError)",
		`(f).toThrow("a")`:                            "contains must_fail message(f expected:a)",
		`(f).toThrow(/a/)`:                            "pattern must_fail message(f expected:/a/)",
		`(f).toHaveBeenCalledWith(3, 4)`:              "interaction deep ignores_absent(f item:3 item:4)",
		`(f).toHaveBeenLastCalledWith(3)`:             "interaction deep ignores_absent(f position:last item:3)",
		`(f).toHaveBeenNthCalledWith(2, 3)`:           "interaction deep ignores_absent(f position:2 item:3)",
		`(f).toHaveBeenCalledTimes(2)`:                "interaction(f count:2)",
		`(x).toMatch("a")`:                            "contains(x expected:a)",
		`(x).toMatch(/a/)`:                            "pattern(x expected:/a/)",
		`(x).toMatchSnapshot()`:                       "snapshot(x)",
		`(x).toMatchSnapshot("a")`:                    "snapshot(x message:a)",
		`(x).toMatchInlineSnapshot("a")`:              "snapshot(x expected:a)",
		`(f).toThrowErrorMatchingSnapshot("a")`:       "snapshot must_fail message(f message:a)",
		`(f).toThrowErrorMatchingInlineSnapshot("a")`: "snapshot must_fail message(f expected:a)",
		`(x).toHaveProperty("a.b")`:                   "has_key(x key:a.b)",
		`(x).toHaveProperty("a.b", 3)`:                "has_key deep ignores_absent(x key:a.b expected:3)",
	}
	for start, failure := range map[string][2]string{ // of a check, and of a snapshot
		"jest": {"throw", "record"}, "bun": {"throw", "record"}, "vitest": {"throw", "throw"}, "vitest.soft": {"record", "throw"}, "page": {"throw", "record"},
	} {
		cases := map[string]string{}
		for source, want := range shared {
			leaves := failure[0]
			if strings.Contains(source, "napshot") {
				leaves = failure[1]
			}
			cases[start+source] = want + " " + leaves
		}
		meanings(t, nil, cases)
	}
	meanings(t, nil, map[string]string{
		`jest.hasAssertions()`:                    "(-) throw",
		`jest(x).toHaveTextContent(/a/)`:          "pattern text(x expected:/a/) throw",
		`jest(x).toHaveClass("a")`:                "(x item:a)? throw",
		`jest(f).toHaveReturnedWith(3)`:           "(f item:3)? throw",
		`jest(f).toBeCalledWith(3)`:               "interaction deep ignores_absent(f item:3) throw",
		`vitest(x).toBeInTheDocument()`:           "predicate(x) throw",
		`jest(x).toEqual(jest.closeTo(3))`:        "equal close(x expected:3 tolerance:2) throw",
		`jest(x).toEqual(jest.not.closeTo(3, 5))`: "not equal close(x expected:3 tolerance:5) throw",
		`vitest(x).toEqual(vitest.any(String))`:   "type(x expected:String) throw",
		`page(x).toEqual(page.anything())`:        "present(x) throw",
		`bun(x).toEqual(bun.anything())`:          "present(x) throw",
	})
}

func TestVitestShapes(t *testing.T) {
	t.Parallel()
	meanings(t, nil, map[string]string{
		`vitest.assertions(2)`:                         "(- count:2) throw",
		`vitest.hasAssertions()`:                       "(-) throw",
		`vitest.unreachable("a")`:                      "failure throw",
		`vitest(f).toHaveBeenCalledOnce()`:             "interaction(f count:1) throw",
		`vitest(f).toHaveBeenCalledExactlyOnceWith(3)`: "interaction deep ignores_absent(f count:1 item:3) throw",
		`vitest(f).toHaveBeenCalledBefore(g)`:          "(f item:g)? throw",
		`vitest(x).toSatisfy(f, "a")`:                  "predicate(x predicate:f message:a) throw",
		`vitest.soft(x).toBeOneOf(y)`:                  "contains deep ignores_absent(y expected:x) record",
		`vitest(x).not.to.equal(3)`:                    "not_equal(x expected:3) throw",
		`viGlobal.waitFor(f)`:                          "holds_checks(f) throw",
		`vi.waitFor(f)`:                                "holds_checks(f) throw",
		`vi.waitFor(f, {timeout: 5, interval: 1})`:     "holds_checks(f limit:5 limit:1) throw",
		`vitestAssert.isTrue(x)`:                       "identity(x expected:true) throw",
		`vitestAssert(x, "a")`:                         "truthy(x message:a) throw",
		`vitestTypes<string>(x)`:                       "type(x expected:string)",
		`types(x).not.toBeAny()`:                       "not predicate(x)",
		`types(x).parameter(0).toBeString()`:           "predicate(x)",
		`types(x).returns.toBeString()`:                "predicate(x)",
		`types(x).toHaveProperty("a").toBeString()`:    "has_key(x key:a), predicate(x)",
	})
}

// TestExpectOfAnyRunner reads expect without an import. What Jest and Vitest
// agree on holds, and so does all that one of them says if it is the runner.
func TestExpectOfAnyRunner(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		`expect(x).not.toBe(3)`:          "nonidentity same_value(x expected:3)? unknown: throws",
		`expect(x).resolves.not.toBe(3)`: "nonidentity same_value(x expected:3)? unknown: throws",
		`expect(x, "a").not.toBe(3)`:     "nonidentity same_value(x expected:3)? unknown: throws",
		`expect(x).toMatchSnapshot()`:    "snapshot(x)? unknown: failure throws",
	} {
		tree, err := syntax.Parse("x.ts", st.Surface(t, "ts"), []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		e, ok := Read(Context{Program: supplied{names: webNames}, Set: frameworks.Builtin()}, firstCall(tree.Root()))
		got := said(e, ok) + " unknown:"
		for _, s := range e.Steps {
			for _, field := range slices.Sorted(slices.Values(s.Unknown)) {
				got += " " + field
			}
		}
		if got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", source, got, want)
		}
	}
	meanings(t, []string{"vitest"}, map[string]string{
		`expect.assertions(2)`:                 "(- count:2) throw",
		`expect.hasAssertions()`:               "(-) throw",
		`expect.soft(x).toBe(3)`:               "identity same_value(x expected:3) record",
		`expect.unreachable("a")`:              "failure throw",
		`expect(x).toBeDisabled()`:             "predicate(x) throw",
		`expect(x).toEqual(expect.anything())`: "present(x)? throw",
	})
	meanings(t, []string{"jest"}, map[string]string{
		`expect.assertions(2)`:   "(- count:2) throw",
		`expect.hasAssertions()`: "(-) throw",
	})
}

func TestChaiShapes(t *testing.T) {
	t.Parallel()
	meanings(t, nil, map[string]string{
		`chai.fail("a")`:                              "failure throw",
		`chai.fail(1, 2, "a", ">")`:                   "failure throw",
		`chai(x).to.be.above(3)`:                      "gt(x bound:3) throw",
		`chai(x).to.be.within(1, 3)`:                  "within(x bound:1 bound:3) throw",
		`chai(x).to.include(3)`:                       "contains(x expected:3) throw",
		`chai(x).to.include(1.5)`:                     "contains(x expected:1.5) throw",
		`chai(x).to.include({a: 1})`:                  "(x expected:collection)? throw",
		`chai(x).to.be.oneOf([1, 2])`:                 "contains(collection expected:x) throw",
		`chai(f).to.throw()`:                          "must_fail(f) throw",
		`chai(f).to.not.throw()`:                      "not must_fail(f) throw",
		`chai(f).to.throw(TypeError)`:                 "must_fail(f failure:TypeError) throw",
		`chai(f).to.throw("a")`:                       "contains must_fail message(f expected:a) throw",
		`chai(f).to.throw(/a/)`:                       "pattern must_fail message(f expected:/a/) throw",
		`chai(f).to.throw(TypeError, /a/)`:            "pattern must_fail message(f failure:TypeError expected:/a/) throw",
		`chai(x).to.satisfy(f)`:                       "predicate(x predicate:f) throw",
		`chai(x).to.be.closeTo(3, 1)`:                 "equal close(x expected:3 tolerance:1) throw",
		`chai(x).to.have.property("a")`:               "has_key(x key:a) throw",
		`chai(x).to.have.property("a", 3)`:            "has_key(x key:a expected:3) throw",
		`chai(x).to.have.deep.property("a")`:          "has_key deep(x key:a) throw",
		`chai(x).to.deep.contain.members(y)`:          "superset deep(x expected:y) throw",
		`chai(x).to.deep.include({a: 1})`:             " deep(x expected:collection)? throw",
		`chai(x).to.deep.not.include("a")`:            "excludes deep(x expected:a) throw",
		`chai(x).to.include.not.members(y)`:           "not superset(x expected:y) throw",
		`chai(x).to.include.deep.but.also.members(y)`: "superset deep(x expected:y) throw",
		`chai(x).to.have.ordered.and.members(y)`:      "equal in_order(x expected:y) throw",
		`chai(x).to.have.deep.ordered.and.members(y)`: "equal deep in_order(x expected:y) throw",
		`assert.hasAllKeys(x, y)`:                     "(x item:y)? throw",
		`chai(x).to.deep.include(3)`:                  "contains deep(x expected:3) throw",
		`chai(x).to.deep.include("a")`:                "contains deep(x expected:a) throw",
		`chai(x).to.have.length.within(1, 3)`:         "within size(x bound:1 bound:3) throw",
		`chai(x).to.have.length.that.is.not.above(3)`: "le size(x bound:3) throw",
		`chai(x).to.have.nested.property("a.b", 3)`:   "has_key(x key:a.b expected:3) throw",
		`chai(x).to.nested.not.have.property("a.b")`:  "lacks_key(x key:a.b) throw",
		`chai(x).to.include.deep.not.members(y)`:      "not superset deep(x expected:y) throw",
		`chai(x).to.have.ordered.not.members(y)`:      "not_equal in_order(x expected:y) throw",
		`chai(x).to.have.deep.ordered.not.members(y)`: "not_equal deep in_order(x expected:y) throw",
		`assert.isEmpty(x)`:                           "empty(x) throw",
		`assert.isNotFrozen(x)`:                       "not predicate(x) throw",
		`assert.isAbove(x, 3)`:                        "gt(x bound:3) throw",
		`assert.include(x, 3)`:                        "contains(x expected:3) throw",
		`assert.include(x, 1.5)`:                      "contains(x expected:1.5) throw",
		`assert.include(x, true)`:                     "contains(x expected:true) throw",
		`assert.notInclude(x, false)`:                 "excludes(x expected:false) throw",
		`assert.deepInclude(x, true)`:                 "contains deep(x expected:true) throw",
		`assert.notDeepInclude(x, false)`:             "excludes deep(x expected:false) throw",
		`chai(x).to.include(true)`:                    "contains(x expected:true) throw",
		`chai(x).to.not.include(false)`:               "excludes(x expected:false) throw",
		`chai(x).to.deep.include(true)`:               "contains deep(x expected:true) throw",
		`chai(x).to.not.deep.include(false)`:          "excludes deep(x expected:false) throw",
		`assert.include(x, {a: 1})`:                   "(x expected:collection)? throw",
		`assert.notInclude(x, {a: 1})`:                "(x expected:collection)? throw",
		`assert.throws(f)`:                            "must_fail(f) throw",
		`assert.throws(f, TypeError)`:                 "must_fail(f failure:TypeError) throw",
		`assert.throws(f, "a")`:                       "contains must_fail message(f expected:a) throw",
		`assert.throws(f, /a/)`:                       "pattern must_fail message(f expected:/a/) throw",
		`assert.throws(f, TypeError, "a")`:            "contains must_fail message(f failure:TypeError expected:a) throw",
		`assert.throws(f, TypeError, /a/)`:            "pattern must_fail message(f failure:TypeError expected:/a/) throw",
		`assert.closeTo(x, 3, 1)`:                     "equal close(x expected:3 tolerance:1) throw",
		`assert.notInstanceOf(x, TypeError)`:          "not type(x expected:TypeError) throw",
		`assert.property(x, "a")`:                     "has_key(x key:a) throw",
		`assert.propertyVal(x, "a", 3)`:               "has_key(x key:a expected:3) throw",
		`chai(x).to.not.have.property("a", 3)`:        "not has_key(x key:a expected:3) throw",
		`assert.notPropertyVal(x, "a", 3)`:            "not has_key(x key:a expected:3) throw",
		`assert.notNestedProperty(x, "a.b")`:          "lacks_key(x key:a.b) throw",
		`assert.ifError(x)`:                           "falsy(x) throw",
		`assert.doesNotThrow(f)`:                      "must_not_fail(f) throw",
		`assert.fail("a")`:                            "failure throw",
		`assert.fail(1, 2, "a")`:                      "failure throw",
	})
}

func TestNodeAndTapeShapes(t *testing.T) {
	t.Parallel()
	for _, from := range []string{"node", "strict", "context"} {
		cases := map[string]string{}
		for source, want := range map[string]string{
			`.ok(x, "a")`:              "truthy(x message:a)",
			`.doesNotMatch(x, /a/)`:    "not pattern(x expected:/a/)",
			`.ifError(x)`:              "absent(x)",
			`.throws(f)`:               "must_fail(f)",
			`.throws(f, "a")`:          "must_fail(f message:a)",
			`.throws(f, TypeError)`:    "must_fail(f failure:TypeError)",
			`.throws(f, /a/)`:          "pattern must_fail text(f expected:/a/)",
			`.doesNotThrow(f)`:         "must_not_fail(f)",
			`.doesNotThrow(f, "a")`:    "must_not_fail(f message:a)",
			`.fail("a")`:               "failure",
			`.fail(1, 2, "a", ">", f)`: "failure",
		} {
			cases[from+source] = want + " throw"
		}
		meanings(t, nil, cases)
	}
	meanings(t, nil, map[string]string{
		`tape.ok(x, "a")`:           "truthy(x message:a) record",
		`tape.error(x)`:             "falsy(x) record",
		`tape.doesNotMatch(x, /a/)`: "not pattern(x expected:/a/) record",
		`tape.throws(f)`:            "must_fail(f) record",
		`tape.throws(f, "a")`:       "must_fail(f message:a) record",
		`tape.throws(f, TypeError)`: "must_fail(f failure:TypeError) record",
		`tape.doesNotThrow(f)`:      "must_not_fail(f) record",
		`tape.doesNotThrow(f, "a")`: "must_not_fail(f message:a) record",
		`tape.fail("a")`:            "failure record",
		`tape.pass("a")`:            "none",
		`tape.comment("a")`:         "output",
	})
}

func TestPageShapes(t *testing.T) {
	t.Parallel()
	meanings(t, nil, map[string]string{
		`page(x).toHaveText(/a/)`:              "pattern text(x expected:/a/) throw",
		`page(x).toHaveURL("a", {timeout: 5})`: "(x item:a item:collection)? throw",
		`page(x).toHaveCount(3, {timeout: 5})`: "equal size(x expected:3 limit:5) throw",
		`page.soft(x).not.toHaveText("a")`:     "not_equal normalized text(x expected:a) record",
		`page.soft(f).toPass({timeout: 5})`:    "holds_checks(f limit:5) record",
		`library.render(x).getByText("a")`:     "none, predicate(- item:a) throw",
		`library.within(x).getByText("a")`:     "none, predicate(- item:a) throw",
	})
}

func TestDoubleShapes(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		`jestObject.clearAllMocks()`:                                  "double clears",
		`jestObject.replaceProperty(shop, "rate", 3)`:                 "double shop.rate during:open original:not_called sets:binding=3",
		`jestObject.replaceProperty(shop, "rate", 3).replaceValue(4)`: "double shop.rate during:open original:not_called sets:binding=3, double sets:binding=4",
		`jestObject.replaceProperty(shop, "rate", 3).restore()`:       "double shop.rate during:open original:not_called sets:binding=3, double ends:this",
		`jestObject.fn().mockImplementationOnce(f)`:                   "double original:not_called, double sets:implementation=f once",
		`jestObject.fn().mockReturnValueOnce(3).mockReturnValue(4)`:   "double original:not_called, double sets:value=3 once, double sets:value=4",
		`jestObject.fn().mockResolvedValueOnce(3)`:                    "double original:not_called, double settles:value sets:value=3 once",
		`jestObject.fn().mockRejectedValueOnce(e)`:                    "double original:not_called, double settles:failure sets:value=e once",
		`vi.fn().mockThrowOnce(e)`:                                    "double original:not_called, double sets:failure=e once",
		`vi.fn().mock`:                                                "double original:not_called, step, record",
		`jestObject.mock("./shop", f)`:                                "double ./shop during:test",
		`jestObject.mocked(f).mockReturnValue(3)`:                     "step, double sets:value=3",
		`jestObject.fn().mockImplementation(f)`:                       "double original:not_called, double sets:implementation=f",
		`jestObject.fn().mockName("a").mockClear()`:                   "double original:not_called, step, step clears",
		`jestObject.fn().mockThrow(e)`:                                "double original:not_called, double sets:failure=e",
		`jestObject.fn().mockRejectedValue(e)`:                        "double original:not_called, double settles:failure sets:value=e",
		`vi.fn()`:                                                     "double original:not_called",
		`vi.fn(f)`:                                                    "double original:not_called sets:implementation=f",
		`vi.mocked(f).mockReturnValue(3)`:                             "step, double sets:value=3",
		`vi.mock("./shop")`:                                           "double ./shop during:test",
		`vi.mock("./shop", () => f)`:                                  "double ./shop during:test",
		`vi.restoreAllMocks()`:                                        "double ends:all",
		`vi.clearAllMocks()`:                                          "double clears",
		`vi.resetAllMocks()`:                                          "double sets:implementation clears",
		`vi.stubEnv("A", "b")`:                                        "scoped_state during:open",
		`vi.unstubAllEnvs()`:                                          "scoped_state ends:all",
		`viGlobal.fn()`:                                               "double original:not_called",
		`sinon.restore()`:                                             "double ends:all",
		`sinon.resetHistory()`:                                        "double clears",
		`sinon.stub().resetHistory()`:                                 "double original:not_called, step clears",
		`sinon.reset()`:                                               "double sets:implementation clears",
		`sinon.stub().resetBehavior()`:                                "double original:not_called, step sets:implementation",
		`sinon.replace(shop, "price", f)`:                             "double shop.price during:open original:not_called sets:binding=f, given",
		`sinon.spy().callCount`:                                       "double original:not_called, step, record",
		`sinon.spy().getCalls()`:                                      "double original:not_called, step, record",
		`sinon.spy().firstCall.args`:                                  "double original:not_called, step, step, record",
		`sinon.fake(() => 3)`:                                         "double original:not_called sets:implementation=lambda",
		`sinon.fake.throws(e)`:                                        "double original:not_called sets:failure=e",
		`sinon.fake.resolves(3)`:                                      "double original:not_called settles:value sets:value=3",
		`sinon.fake.rejects(e)`:                                       "double original:not_called settles:failure sets:value=e",
		`sinon.createSandbox().stub(shop, "price")`:                   "none, double shop.price during:open original:not_called",
		`sinon.stub().returns(3)`:                                     "double original:not_called, double sets:value=3",
		`sinon.stub().throws()`:                                       "double original:not_called, double sets:failure",
		`sinon.stub().throws(e)`:                                      "double original:not_called, double sets:failure=e",
		`sinon.stub().resolves(3)`:                                    "double original:not_called, double settles:value sets:value=3",
		`sinon.stub().callsFake(f)`:                                   "double original:not_called, double sets:implementation=f",
		`sinon.stub(shop, "price").restore()`:                         "double shop.price during:open original:not_called, double ends:this",
		`sinon.stub().lastCall.calledWithNew()`:                       "double original:not_called, step, comparison",
		`sinon.mock(shop).restore()`:                                  "step, double ends:this",
		`sinon.mock().atLeast(2).verify()`:                            "double original:not_called, step, check",
		`sinon.mock().returns(3)`:                                     "double original:not_called, double sets:value=3",
	} {
		tree, err := syntax.Parse("x.ts", st.Surface(t, "ts"), []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		in := Context{Program: supplied{names: webNames}, Set: frameworks.Builtin()}
		if got := told(in, firstCall(tree.Root())); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", source, got, want)
		}
	}
	meanings(t, nil, map[string]string{
		`sinon.assert.pass()`:                                                    "none",
		`sinon.assert.fail("a")`:                                                 "failure throw",
		`sinon.createSandbox().assert.called(f)`:                                 "none, interaction(f) throw",
		`sinon.assert.calledWithExactly(f, sinon.match.string)`:                  "interaction deep(f item:{equal(- expected:string)}) throw",
		`sinon.assert.calledWithExactly(f, sinon.match.truthy)`:                  "interaction deep(f item:{truthy(-)}) throw",
		`sinon.assert.calledWithExactly(f, sinon.match.same(x))`:                 "interaction deep(f item:{equal(- expected:x)}) throw",
		`sinon.mock(shop).expects("price").withExactArgs(3).twice()`:             "verified interaction deep(shop call:price item:3 count:2 others:expected) throw",
		`sinon.mock(shop).expects("price").returns(3)`:                           "verified interaction deep(shop call:price count:1) throw",
		`sinon.mock(shop).expects("price").atLeast(2).withArgs(sinon.match.any)`: "verified interaction deep(shop call:price count least:2 item:{} others:expected) throw",
		`sinon.mock(shop).expects("price").atLeast(1).atMost(2)`:                 "verified interaction deep(shop call:price count least:1 count most:2) throw",
		`sinon.mock(shop).expects("price").on(shop)`:                             "verified interaction deep(shop call:price count:1)? throw, ?",
		`sinon.mock(shop).verify()`:                                              "verify throw",
	})
}

// TestWebImports reads one name through every import that its table binds.
func TestWebImports(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		modules      []string
		member       string
		source, want string
	}{
		{[]string{"node:assert", "node:assert.default", "assert", "assert.default"}, "equal", `(x, 3)`, "equal loose(x expected:3) throw"},
		{[]string{"node:assert/strict", "node:assert/strict.default", "assert/strict", "assert/strict.default"}, "equal", `(x, 3)`, "identity(x expected:3) throw"},
		{[]string{"node:util", "node:util.default", "util", "util.default"}, "isDeepStrictEqual", `(x, y)`, "equal deep same_type(x expected:y), passed"},
		{[]string{"sinon", "sinon.default"}, "assert.called", `(f)`, "interaction(f) throw"},
		{[]string{"sinon", "sinon.default"}, "verify", `()`, "(-)? throw"},
		{[]string{"@testing-library/dom", "@testing-library/react", "@testing-library/preact", "@testing-library/vue", "@testing-library/svelte"}, "screen.getByText", `("a")`, "predicate(- item:a) throw"},
		{[]string{"@testing-library/dom", "@testing-library/react", "@testing-library/preact", "@testing-library/vue", "@testing-library/svelte"}, "waitFor", `(f)`, "holds_checks(f) throw"},
		{[]string{"expect-type", "vitest"}, "assertType", `<string>(x)`, "type(x expected:string)"},
		{[]string{"@jest/globals", "bun:test", "vitest", "@playwright/test"}, "expect", `(x).toBe(3)`, "identity same_value(x expected:3) throw"},
	} {
		for _, module := range c.modules {
			tree, err := syntax.Parse("x.ts", st.Surface(t, "ts"), []byte("named"+c.source))
			if err != nil {
				t.Fatal(err)
			}
			full := []string{strings.TrimSuffix(module, ".default")}
			if full[0] != module {
				full = append(full, "default")
			}
			full = append(full, strings.Split(c.member, ".")...)
			in := Context{Program: supplied{names: map[string][]string{"named": full}}, Set: frameworks.Builtin()}
			if got := meaning(in, tree.Root()); got != c.want {
				t.Errorf("%s of %s:\ngot  %s\nwant %s", c.member, module, got, c.want)
			}
		}
	}
}

func TestNodeAssertStrictFailOperandsMatchLegacy(t *testing.T) {
	t.Parallel()
	type wantOp struct {
		role   frameworks.Role
		source string
	}
	cases := []struct {
		name     string
		source   string
		want     []wantOp
		wantGaps int
	}{
		{
			name:   "zero-arg",
			source: `fail()`,
			want:   nil,
		},
		{
			name:   "one-arg-message",
			source: `fail("onlyMsg")`,
			want:   []wantOp{{frameworks.AsMessage, `"onlyMsg"`}},
		},
		{
			name:   "three-arg",
			source: `fail(actualVal, expectedVal, "threeMsg")`,
			want: []wantOp{
				{frameworks.AsArguments, "actualVal"},
				{frameworks.AsExpected, "expectedVal"},
				{frameworks.AsMessage, `"threeMsg"`},
			},
			wantGaps: 1,
		},
		{
			name:   "four-arg",
			source: `fail(actualVal, expectedVal, "fourMsg", "!=")`,
			want: []wantOp{
				{frameworks.AsArguments, "actualVal"},
				{frameworks.AsExpected, "expectedVal"},
				{frameworks.AsMessage, `"fourMsg"`},
				{frameworks.AsOperator, `"!="`},
			},
		},
		{
			name:   "five-arg",
			source: `fail(actualVal, expectedVal, "fiveMsg", "===", stackStartFn)`,
			want: []wantOp{
				{frameworks.AsArguments, "actualVal"},
				{frameworks.AsExpected, "expectedVal"},
				{frameworks.AsMessage, `"fiveMsg"`},
				{frameworks.AsOperator, `"==="`},
				{frameworks.AsArguments, "stackStartFn"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tree, err := syntax.Parse("x.ts", st.Surface(t, "ts"), []byte(tc.source))
			if err != nil {
				t.Fatal(err)
			}
			call := firstCall(tree.Root())
			for _, module := range []string{"node:assert", "node:assert/strict"} {
				in := Context{Program: supplied{names: map[string][]string{"fail": {module, "fail"}}}, Set: frameworks.Builtin()}
				m, ok := Read(in, call)
				if !ok || len(m.Steps) != 1 {
					t.Fatalf("%s %s: expected 1 step, got ok=%v steps=%d", module, tc.source, ok, len(m.Steps))
				}
				if len(m.Gaps) != 0 {
					t.Fatalf("%s %s: unexpected expression gaps: %+v", module, tc.source, m.Gaps)
				}
				step := m.Steps[0]
				if len(step.Unknown) != 0 {
					t.Fatalf("%s %s: unexpected unknown fields: %v", module, tc.source, step.Unknown)
				}
				if step.Row.Effect != "failure" || step.Row.Failure != "throw" || step.Row.Throws != "node:assert.AssertionError" {
					t.Fatalf("%s %s: failure route = (effect=%q failure=%q throws=%q), want (failure, throw, node:assert.AssertionError)",
						module, tc.source, step.Row.Effect, step.Row.Failure, step.Row.Throws)
				}
				if len(step.Gaps) != tc.wantGaps {
					t.Fatalf("%s %s: got %d operand gaps (%+v), want %d", module, tc.source, len(step.Gaps), step.Gaps, tc.wantGaps)
				}
				for _, gap := range step.Gaps {
					if gap.At != call {
						t.Fatalf("%s %s: operand gap anchored at %v, want call node %v", module, tc.source, gap.At, call)
					}
				}
				if len(step.Operands) != len(tc.want) {
					t.Fatalf("%s %s: got %d operands, want %d", module, tc.source, len(step.Operands), len(tc.want))
				}
				for i, want := range tc.want {
					op := step.Operands[i]
					gotSrc := op.Node.Tree().Source(op.Node.Span())
					if op.Role != want.role || gotSrc != want.source {
						t.Fatalf("%s %s operand[%d] = (%v, %q), want (%v, %q)", module, tc.source, i, op.Role, gotSrc, want.role, want.source)
					}
				}
			}
		})
	}
}
