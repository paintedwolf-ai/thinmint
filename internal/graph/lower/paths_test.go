package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func arm(body draft, tests ...string) draft {
	options := []st.Option{st.P(syntax.PartBody, body)}
	for _, x := range tests {
		options = append(options, st.P(syntax.PartTest, st.Name(x)))
	}
	return st.N(syntax.Arm, options...)
}

func when(arms ...draft) draft {
	return st.N(syntax.Branch, st.A(syntax.AttrOrder, "written"), st.A(syntax.AttrDecided, "run"), st.P(syntax.PartArms, arms...))
}

func returns() draft { return st.N(syntax.Exit, st.A(syntax.AttrForm, "return")) }

func throws(name string) draft {
	return st.N(syntax.Exit, st.A(syntax.AttrForm, "throw"), st.P(syntax.PartValue, on(name)))
}

func try(body draft, options ...st.Option) draft {
	return st.N(syntax.Try, append(options, st.P(syntax.PartBody, body))...)
}

func handler(body draft, types ...string) st.Option {
	options := []st.Option{st.P(syntax.PartBody, body)}
	for _, x := range types {
		options = append(options, st.P(syntax.PartTypes, st.Name(x)))
	}
	return st.P(syntax.PartHandlers, st.N(syntax.Handler, options...))
}

// test makes a file with one test from its body, once for each surface.
func test(body func() []draft) func() []draft {
	return func() []draft { return []draft{st.Func("test", body()...)} }
}

type drafts = []draft

func TestChecksInOrder(t *testing.T) {
	expect(t, test(func() drafts { return drafts{on("check", "a"), on("check", "b")} }), "truthy a; truthy b")
}

func TestBranchOnValue(t *testing.T) {
	expect(t, test(func() drafts {
		return drafts{when(arm(st.Block(on("check", "a")), "x")), on("check", "b")}
	}), "truthy a; truthy b", "truthy b")
	expect(t, test(func() drafts {
		return drafts{when(arm(st.Block(on("check", "a")), "x"), arm(st.Block(on("check", "c")))), on("check", "b")}
	}), "truthy a; truthy b", "truthy c; truthy b")
}

func TestReturnEndsPath(t *testing.T) {
	expect(t, test(func() drafts { return drafts{when(arm(st.Block(returns()), "x")), on("check", "b")} }), "return", "truthy b")
	expect(t, test(func() drafts { return drafts{returns(), on("check", "b")} }), "return")
}

func TestSkip(t *testing.T) {
	expect(t, test(func() drafts { return drafts{on("skip"), on("check", "b")} }), "skip")
	expect(t, test(func() drafts { return drafts{on("skipif", "x"), on("check", "b")} }), "skip", "truthy b")
}

func TestFailingArmIsCheck(t *testing.T) {
	expect(t, test(func() drafts { return drafts{when(arm(st.Block(on("stop")), "x")), on("check", "b")} }), "falsy x; truthy b")
	expect(t, test(func() drafts {
		return drafts{when(arm(st.Block(on("check", "a"), on("stop")), "x")), on("check", "b")}
	}), "truthy a; fail", "truthy b")
}

func TestHandlers(t *testing.T) {
	caught := func(kind string) func() []draft {
		return test(func() drafts {
			return drafts{try(st.Block(throws("TypeError")), handler(st.Block(on("check", "a")), kind)), on("check", "b")}
		})
	}
	expect(t, caught("TypeError"), "caught throw; truthy a; truthy b")
	expect(t, caught("SyntaxError"), "throw")
}

func TestCleanup(t *testing.T) {
	cleaned := func(body func() draft) func() []draft {
		return test(func() drafts {
			return drafts{try(st.Block(body()), st.P(syntax.PartFinally, st.Block(on("check", "a")))), on("check", "b")}
		})
	}
	expect(t, cleaned(returns), "return; truthy a")
	expect(t, cleaned(func() draft { return on("size", "x") }), "truthy a; truthy b")
}

func TestHelper(t *testing.T) {
	helped := func(body func() drafts) func() []draft {
		return func() []draft {
			return drafts{st.Func("test", on("help"), on("check", "b")), st.Func("help", body()...)}
		}
	}
	expect(t, helped(func() drafts { return drafts{on("check", "a")} }), "truthy a; truthy b")
	expect(t, helped(func() drafts { return drafts{on("skip")} }), "skip")
	expect(t, helped(func() drafts { return drafts{returns(), on("check", "a")} }), "truthy b")
	expect(t, helped(func() drafts { return drafts{on("help")} }), "truthy b")
}
