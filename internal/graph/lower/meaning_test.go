package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// given runs the body if the test holds.
func given(test draft, body ...draft) draft {
	return when(st.N(syntax.Arm, st.P(syntax.PartTest, test), st.P(syntax.PartBody, st.Block(body...))))
}

func op(o syntax.Operator, operands ...draft) draft {
	return st.N(syntax.OperatorNode, st.A(syntax.AttrOps, string(o)), st.P(syntax.PartOperands, operands...))
}

func TestBranchOnComparison(t *testing.T) {
	expect(t, test(func() drafts { return drafts{given(op(syntax.OpNot, on("same", "a", "b")), on("stop"))} }), "equal a,b")
	expect(t, test(func() drafts { return drafts{given(on("same", "a", "b"), on("stop"))} }), "not_equal a,b")
	expect(t, test(func() drafts { return drafts{given(on("less", "a", "b"), on("stop"))} }), "lt a,b negated")
	expect(t, test(func() drafts {
		return drafts{st.Let("d", on("diff", "a", "b")), given(op(syntax.OpNe, st.Name("d"), st.Lit("text", "")), on("stop"))}
	}), "equal a,b")
	expect(t, test(func() drafts {
		return drafts{st.Let("d", on("diff", "a", "b")), given(op(syntax.OpGt, on("size", "d"), st.Lit("number", "0")), on("stop"))}
	}), "equal a,b")
	// Other calls and unsupported argument counts cannot identify the
	// compared values. The branch still checks the call's result.
	for _, project := range []func() draft{
		func() draft { return on("other", "d") },
		func() draft { return on("size") },
		func() draft { return on("size", "d", "extra") },
	} {
		w := lowered(t, "py", test(func() drafts {
			return drafts{st.Let("d", on("diff", "a", "b")), given(op(syntax.OpGt, project(), st.Lit("number", "0")), on("stop"))}
		})()...)
		if checks := w.test.Checks; len(checks) != 1 || checks[0].Kind == "equal" {
			t.Errorf("expected a check on the call result, got %v", shown(w))
		}
	}
	// What the comparison is with says nothing about whether it held.
	expect(t, test(func() drafts {
		return drafts{st.Let("d", on("diff", "a", "b")), given(op(syntax.OpNe, st.Name("d"), st.Lit("text", "x")), on("stop"))}
	}), "equal ,")
	// Without a failure there is no check.
	expect(t, test(func() drafts { return drafts{given(op(syntax.OpNot, on("same", "a", "b")), on("size", "a"))} }), "")
}

func TestDefaultThatOnlyFails(t *testing.T) {
	arm := func(body draft, test ...draft) draft {
		parts := []st.Option{st.P(syntax.PartBody, st.Block(body))}
		if len(test) > 0 {
			parts = append(parts, st.P(syntax.PartTest, test[0]))
		}
		return st.N(syntax.Arm, parts...)
	}
	either := func(last func() draft) func() []draft {
		return test(func() drafts {
			return drafts{when(arm(on("size", "x"), on("same", "a", "b")), arm(last())), on("check", "c")}
		})
	}
	expect(t, either(func() draft { return on("stop") }), "equal a,b; truthy c")
	// Nothing tells the arms apart after them, so they are one path.
	expect(t, either(func() draft { return on("size", "x") }), "truthy c")
	// What an unresolved call does is not known.
	expect(t, either(func() draft { return on("other") }), "truthy c")
}

func TestBranchOnRecordedCheck(t *testing.T) {
	early := func(name string) func() []draft {
		return func() []draft {
			return drafts{st.Func("test", given(op(syntax.OpNot, on(name, "a")), returns()), on("check", "b"))}
		}
	}
	// The check has failed the test where the function returns early.
	expect(t, early("holds"), "fail; truthy a; return", "truthy a; truthy b")
	// Another call says nothing about a failure.
	expect(t, early("other"), "return", "truthy b")
	// A stop after the failure adds no check.
	expect(t, func() []draft {
		return drafts{st.Func("test", given(op(syntax.OpNot, on("holds", "a")), on("stop")), on("check", "b"))}
	}, "truthy a; truthy b")
}

func TestHandle(t *testing.T) {
	through := func(handle func() draft) func() []draft {
		return func() []draft {
			return drafts{st.N(syntax.Function, st.A(syntax.AttrName, "test"), st.P(syntax.PartParameters, parameter("t")),
				st.P(syntax.PartBody, st.Block(st.Call(st.Name("on"), handle(), st.Name("a")), on("check", "b"))))}
		}
	}
	expect(t, through(func() draft { return st.Name("t") }), "truthy a; truthy b")
	expect(t, through(func() draft { return st.Lit("null", "") }), "truthy b")
	for _, surface := range []string{"py", "js"} {
		w := lowered(t, surface, through(func() draft { return st.Name("u") })()...)
		if got := shown(w); len(got) != 1 || got[0] != "truthy b" {
			t.Errorf("%s: another value gave %q", surface, got)
		}
		if len(w.test.Unknowns) != 1 || !w.test.Unknowns[0].MayCheck {
			t.Errorf("%s: a check through another value is not unknown", surface)
		}
	}
}

func TestCheckForTrue(t *testing.T) {
	holds := func(value func() draft, is string) func() []draft {
		return test(func() drafts {
			return drafts{st.Call(st.Name("equal"), value(), st.Lit("bool", is))}
		})
	}
	same := func() draft { return op(syntax.OpEq, st.Name("a"), st.Name("b")) }
	expect(t, holds(same, "true"), "equal a,b")
	expect(t, holds(same, "false"), "not_equal a,b")
	// A value may be true enough without being true.
	expect(t, holds(func() draft { return st.Name("a") }, "true"), "equal a,")
}

func TestMatcherInEquality(t *testing.T) {
	checked := func(o syntax.Operator, left, right func() draft) func() []draft {
		return test(func() drafts { return drafts{st.Call(st.Name("check"), op(o, left(), right()))} })
	}
	near := func() draft { return on("near", "a") }
	x := func() draft { return st.Name("x") }
	// The other side is what is checked, whichever stands first.
	expect(t, checked(syntax.OpEq, x, near), "allclose x,a,")
	expect(t, checked(syntax.OpEq, near, x), "allclose x,a,")
	expect(t, checked(syntax.OpEq, x, func() draft { return st.Name("a") }), "equal x,a")
	expect(t, checked(syntax.OpEq, x, func() draft { return on("size", "a") }), "equal x,")
	expect(t, test(func() drafts {
		return drafts{st.Let("m", near()), st.Call(st.Name("check"), op(syntax.OpEq, st.Name("m"), st.Name("x")))}
	}), "allclose x,a,")
	// Which of two matchers is asked is not known, nor what one inside a value is asked.
	expect(t, checked(syntax.OpEq, near, near), "condition ,")
	expect(t, checked(syntax.OpEq, x, func() draft {
		return st.N(syntax.Collection, st.A(syntax.AttrForm, "list"), st.P(syntax.PartEntries, st.N(syntax.Entry, st.P(syntax.PartValue, near()))))
	}), "condition x,")
	// The facts have no form for a value that must be further away.
	expect(t, checked(syntax.OpNe, x, near), "condition x,a,")
}
