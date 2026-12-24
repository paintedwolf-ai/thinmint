package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func each(over string, body ...draft) draft {
	return st.N(syntax.Loop, st.A(syntax.AttrForm, "each"), st.P(syntax.PartOver, st.Name(over)), st.P(syntax.PartTarget, st.Name("item")), st.P(syntax.PartBody, st.Block(body...)))
}

func over(count int, body ...draft) draft {
	var entries []draft
	for range count {
		entries = append(entries, st.N(syntax.Entry, st.P(syntax.PartValue, st.Lit("number", "1"))))
	}
	list := st.N(syntax.Collection, st.A(syntax.AttrForm, "list"), st.P(syntax.PartEntries, entries...))
	return st.N(syntax.Loop, st.A(syntax.AttrForm, "each"), st.P(syntax.PartOver, list), st.P(syntax.PartTarget, st.Name("item")), st.P(syntax.PartBody, st.Block(body...)))
}

func lambda(body ...draft) draft {
	return st.N(syntax.Lambda, st.A(syntax.AttrValue, "explicit"), st.P(syntax.PartBody, st.Block(body...)))
}

func jump(form string) draft { return st.N(syntax.Exit, st.A(syntax.AttrForm, form)) }

func opaque(flags ...syntax.Flag) draft {
	return st.N(syntax.Opaque, st.A(syntax.AttrReason, "new syntax"), st.F(flags...), st.P(syntax.PartInside, st.Name("x")))
}

func TestUnresolvedCall(t *testing.T) {
	body := func(rest ...func() draft) func() []draft {
		return test(func() drafts {
			d := drafts{on("other", "x")}
			for _, r := range rest {
				d = append(d, r())
			}
			return d
		})
	}
	// A call that may leave does not make the code after it unknown.
	expect(t, body(func() draft { return on("check", "a") }), "truthy a")
	w := lowered(t, "py", body()()...)
	if u := w.test.Unknowns; len(u) != 1 || !u[0].MayCheck || !u[0].MayExit || u[0].Jumps {
		t.Errorf("an unresolved call may check and leave, but not jump: %+v", u)
	}
}

func TestOpaque(t *testing.T) {
	with := func(flags ...syntax.Flag) func() []draft {
		return test(func() drafts { return drafts{on("check", "a"), opaque(flags...), on("check", "b")} })
	}
	expect(t, with(syntax.IsComplete), "truthy a; truthy b")
	expect(t, with(syntax.IsComplete, syntax.IsJumps), "truthy a; truthy b; unknown")
	expect(t, with(), "truthy a; truthy b; unknown")
	expect(t, test(func() drafts { return drafts{returns(), opaque()} }), "return")
}

func TestHandlerOfUnresolvedCall(t *testing.T) {
	expect(t, test(func() drafts {
		return drafts{try(st.Block(on("other")), handler(st.Block(on("check", "a")))), on("check", "b")}
	}), "truthy b", "caught throw; truthy a; truthy b")
	expect(t, test(func() drafts {
		return drafts{try(st.Block(on("size", "x")), handler(st.Block(on("check", "a")))), on("check", "b")}
	}), "truthy b")
}

func TestHandlerOfFailedCheck(t *testing.T) {
	// A throw leaves through the handler. A verdict that ends the test does not.
	expect(t, test(func() drafts {
		return drafts{try(st.Block(on("check", "a")), handler(st.Block())), on("check", "b")}
	}), "truthy a; truthy b", "truthy a; caught throw; truthy b")
	expect(t, test(func() drafts {
		return drafts{try(st.Block(on("stop")), handler(st.Block())), on("check", "b")}
	}), "fail")
}

func TestHandlerThatMayReport(t *testing.T) {
	caught := func(handling, after func() draft) func() []draft {
		return test(func() drafts {
			return drafts{st.Let("ok", st.Lit("bool", "true")), try(st.Block(on("check", "a")), handler(st.Block(handling()))), after()}
		})
	}
	quiet := func() draft { return on("size", "a") }
	other := func(given ...string) func() draft { return func() draft { return on("other", given...) } }
	note := func() draft {
		return st.N(syntax.Binding, st.P(syntax.PartTargets, st.Name("ok")), st.P(syntax.PartValues, st.Lit("bool", "false")))
	}
	expect(t, caught(quiet, quiet), "truthy a", "truthy a; caught throw")
	// What the handler calls may fail the test.
	expect(t, caught(other(), quiet), "truthy a", "truthy a; caught throw; unknown")
	// So may a later call that is told of the failure, but not one that is not.
	expect(t, caught(note, other("ok")), "truthy a", "truthy a; caught throw; unknown")
	expect(t, caught(quiet, other("a")), "truthy a", "truthy a; caught throw")
}

func TestCleanupReplacesExit(t *testing.T) {
	expect(t, test(func() drafts {
		return drafts{try(st.Block(throws("TypeError")), st.P(syntax.PartFinally, st.Block(returns()))), on("check", "b")}
	}), "caught throw; return")
	expect(t, test(func() drafts {
		return drafts{try(st.Block(on("skip")), st.P(syntax.PartFinally, st.Block(on("check", "a"))))}
	}), "skip; truthy a")
}

func TestLoops(t *testing.T) {
	expect(t, test(func() drafts { return drafts{over(0, on("check", "a")), on("check", "b")} }), "truthy b")
	expect(t, test(func() drafts { return drafts{over(2, on("check", "a")), on("check", "b")} }), "truthy a; truthy b")
	expect(t, test(func() drafts { return drafts{over(2, on("check", "a"), jump("break")), on("check", "b")} }), "truthy a; truthy b")
	expect(t, test(func() drafts { return drafts{over(2, jump("continue"), on("check", "a")), on("check", "b")} }), "truthy b")
	expect(t, test(func() drafts { return drafts{over(2, returns()), on("check", "b")} }), "return")
	expect(t, test(func() drafts { return drafts{each("xs", on("check", "a")), on("check", "b")} }), "truthy a; truthy b", "truthy b; unknown")
}

func TestExpectedFailure(t *testing.T) {
	raising := func(kind string, body func() draft) func() []draft {
		return test(func() drafts {
			return drafts{st.Call(st.Name("raises"), st.Name(kind), lambda(body())), on("check", "b")}
		})
	}
	expect(t, raising("TypeError", func() draft { return throws("TypeError") }), "throws TypeError; caught throw; truthy b")
	expect(t, raising("TypeError", func() draft { return throws("SyntaxError") }), "throws TypeError; throw")
	expect(t, raising("TypeError", func() draft { return on("size", "x") }), "throws TypeError; fail")
}

func TestExpectationThatAFailedCheckDoesNotMeet(t *testing.T) {
	around := func(callee, inner string) func() []draft {
		return test(func() drafts {
			return drafts{st.Call(st.Name(callee), st.Name("AnyError"), lambda(on(inner, "a"))), on("check", "b")}
		})
	}
	expect(t, around("raises", "assert"), "throws AnyError; truthy a; fail", "throws AnyError; truthy a; caught throw; truthy b")
	expect(t, around("expects", "assert"), "throws AnyError; truthy a; fail")
	// A call that nothing describes may throw something else.
	expect(t, around("expects", "other"), "throws AnyError; fail", "throws AnyError; caught throw; truthy b")
}

func TestCheckOfEachElement(t *testing.T) {
	expect(t, test(func() drafts { return drafts{on("all", "xs"), on("check", "b")} }), "truthy; truthy b", "truthy b; unknown")
	expect(t, test(func() drafts {
		return drafts{st.Call(st.Name("all"), list("x")), on("check", "b")}
	}), "truthy x; truthy b")
}

func list(names ...string) draft {
	var entries []draft
	for _, n := range names {
		entries = append(entries, st.N(syntax.Entry, st.P(syntax.PartValue, st.Name(n))))
	}
	return st.N(syntax.Collection, st.A(syntax.AttrForm, "list"), st.P(syntax.PartEntries, entries...))
}

func TestClosures(t *testing.T) {
	// A function that nothing can run holds checks on no path.
	expect(t, test(func() drafts { return drafts{st.Let("f", lambda(on("check", "a"))), on("check", "b")} }), "truthy b")
	w := lowered(t, "js", test(func() drafts { return drafts{st.Let("f", lambda(on("check", "a")))} })()...)
	if len(w.test.Checks) != 1 || w.test.Regions[len(w.test.Regions)-1].Kind != "uninvoked" {
		t.Errorf("the check of a function that does not run is missing")
	}
	expect(t, test(func() drafts {
		return drafts{st.Let("f", lambda(on("check", "a"))), st.Call(st.Name("f")), on("check", "b")}
	}), "truthy a; truthy b")
	// Given to unknown code, it may run.
	expect(t, test(func() drafts {
		return drafts{st.Let("f", lambda(on("check", "a"))), on("other", "f"), on("check", "b")}
	}), "truthy b")
	w = lowered(t, "py", test(func() drafts { return drafts{on("other", "f"), st.Let("f", lambda(on("check", "a")))} })()...)
	if got := shown(w); !slices.Equal(got, []string{""}) {
		t.Errorf("got %q", got)
	}
}

// A function in a member of an object may run where the object goes, and by what
// the object does itself, so its check perhaps runs. One that nothing holds does not run.
func TestFunctionInMember(t *testing.T) {
	member := func(object string) draft {
		return st.N(syntax.Binding, st.P(syntax.PartTargets, st.N(syntax.Member, st.P(syntax.PartObject, st.Name(object)), st.P(syntax.PartName, st.Name("f")))), st.P(syntax.PartValues, lambda(on("check", "a"))))
	}
	for _, surface := range []string{"py", "js"} {
		for name, c := range map[string]struct {
			holds  draft
			checks int
			may    bool
		}{
			"an object": {member("c"), 1, true},
			"a name":    {st.Let("f", lambda(on("check", "a"))), 1, false},
		} {
			w := lowered(t, surface, test(func() drafts {
				return drafts{st.Let("c", on("size", "x")), c.holds, on("other", "d")}
			})()...)
			may := slices.ContainsFunc(w.test.Unknowns, func(u *graph.Unknown) bool { return u.Reason == "a function that other code may run" })
			if len(w.test.Checks) != c.checks || may != c.may {
				t.Errorf("%s: with %s that holds it, the test has %d checks, and that it may run is %v", surface, name, len(w.test.Checks), may)
			}
		}
	}
}

func TestHelperGetsTestValues(t *testing.T) {
	expect(t, func() []draft {
		return drafts{
			st.Func("test", st.Call(st.Name("help"), st.Name("a"), lambda(on("check", "c")))),
			st.N(syntax.Function, st.A(syntax.AttrName, "help"),
				st.P(syntax.PartParameters, parameter("p"), parameter("q")),
				st.P(syntax.PartBody, st.Block(on("check", "p"), st.Call(st.Name("q"))))),
		}
	}, "truthy a; truthy c")
}

func parameter(name string) draft {
	return st.N(syntax.Parameter, st.P(syntax.PartTarget, st.Name(name)))
}

func TestBranchRemembersCondition(t *testing.T) {
	expect(t, test(func() drafts {
		return drafts{when(arm(st.Block(on("check", "a")), "x")), when(arm(st.Block(on("check", "b")), "x"))}
	}), "truthy a; truthy b", "")
	expect(t, test(func() drafts {
		return drafts{when(arm(st.Block(on("check", "a")), "x")), when(arm(st.Block(on("check", "b")), "y"))}
	}), "truthy a; truthy b", "truthy a", "truthy b", "")
}

func branches(n int, body func(name string) draft) func() drafts {
	return func() drafts {
		items := drafts{on("check", "first")}
		for i := range n {
			name := string(rune('a' + i))
			items = append(items, when(arm(st.Block(body(name)), "x"+name)))
		}
		return append(items, on("check", "last"))
	}
}

func TestPathLimit(t *testing.T) {
	w := lowered(t, "js", test(branches(12, func(name string) draft { return on("check", name) }))()...)
	// What is certain stays so, and only the checks in the branches are open.
	if got := shown(w); !slices.Equal(got, []string{"truthy first; truthy last; unknown"}) {
		t.Errorf("got %d paths: %q", len(got), got[0])
	}
	first := w.test.Checks[0]
	if on, known := w.test.OnModeledPath(first); !on || !known {
		t.Error("the check before the branches lost its answer")
	}
	if !w.test.ChecksClosed() || !slices.Contains(w.test.Reasons, "path limit") {
		t.Error("the limit hides no check, and is reported")
	}
}

// At the limit, paths that differ only in failures of calls that a handler took
// become one, unless the handler does something that a rule can ask for.
func TestPathLimitOfCaughtFailures(t *testing.T) {
	for _, surface := range []string{"js", "py"} {
		for name, c := range map[string]struct {
			handles func() []draft
			cut     bool
		}{
			"nothing":  {func() []draft { return nil }, false},
			"a check":  {func() []draft { return []draft{on("check", "x")} }, true},
			"a return": {func() []draft { return []draft{returns()} }, false}, // these paths end, so no more than one is added for each block
		} {
			w := lowered(t, surface, test(func() drafts {
				items := drafts{on("check", "first")}
				for range 10 {
					items = append(items, try(st.Block(on("other")), handler(st.Block(c.handles()...))))
				}
				return append(items, on("check", "last"))
			})()...)
			if cut := slices.Contains(w.test.Reasons, "path limit"); cut != c.cut {
				t.Errorf("%s, %s: cut is %v, want %v", surface, name, cut, c.cut)
			}
			if name != "nothing" {
				continue
			}
			first, last := w.test.Checks[0], w.test.Checks[1]
			for _, p := range w.test.Paths {
				if p.Unknown || !slices.Contains(p.Checks, first) || !slices.Contains(p.Checks, last) {
					t.Errorf("%s: a path lost a check, or is unknown", surface)
				}
			}
			// The path that stands for the others does not claim to be free of failures.
			if !slices.ContainsFunc(w.test.Paths, func(p *graph.Path) bool { return p.MayCatch && p.HasCaughtFailure() }) {
				t.Errorf("%s: no path says that it stands for others", surface)
			}
			if on, known := w.test.OnModeledPath(last); !on || !known {
				t.Errorf("%s: a path without a failure gets to the last check", surface)
			}
			if _, known := w.test.AllPathsExitBefore(last); known {
				t.Errorf("%s: it is certain what comes before the last check", surface)
			}
		}
	}
}

// When no plain path continues past the handlers, withoutFailures has no plain
// representative and checks reached only through caught implicit throws stay
// doubted.
func TestPathLimitWithoutPlainContinuationStaysDoubted(t *testing.T) {
	for _, surface := range []string{"js", "py"} {
		w := lowered(t, surface, test(func() drafts {
			items := drafts{on("check", "first")}
			for range 10 {
				items = append(items, try(st.Block(on("other"), returns()), handler(st.Block())))
			}
			return append(items, on("check", "last"))
		})()...)
		first, last := w.test.Checks[0], w.test.Checks[1]
		if on, known := w.test.OnModeledPath(first); !on || !known {
			t.Errorf("%s: first check: on=%v known=%v, want true, true", surface, on, known)
		}
		if on, known := w.test.OnModeledPath(last); on || known {
			t.Errorf("%s: last check without plain continuation: on=%v known=%v, want false, false", surface, on, known)
		}
	}
}

func TestPathsThatBecomeOne(t *testing.T) {
	// Branches that nothing can tell apart are one path again. It is certain
	// only of what every one of them did.
	w := lowered(t, "js", test(branches(12, func(name string) draft { return on("size", name) }))()...)
	if got := shown(w); !slices.Equal(got, []string{"truthy first; truthy last"}) || w.full {
		t.Fatalf("got %d paths: %q", len(got), got[0])
	}
	if p := w.test.Paths[0]; !p.Merged || len(p.Operations) != 0 {
		t.Errorf("the calls in the branches are not certain: %d, merged %v", len(p.Operations), p.Merged)
	}
	always := func() drafts { return drafts{on("size", "a"), when(arm(st.Block(st.Lit("null", "")), "x"))} }
	if p := lowered(t, "py", test(always)()...).test.Paths[0]; len(p.Operations) != 1 {
		t.Errorf("a call on both ways is certain")
	}
}

// late makes a call whose argument is a helper with a check and perhaps an exit.
func late(kind syntax.Kind, ending func() draft) func() []draft {
	return func() []draft {
		body := drafts{on("check", "g")}
		if ending != nil {
			body = append(body, ending())
		}
		statement := st.N(kind, st.P(syntax.PartBody, st.Call(st.Name("f"), on("g"))))
		if kind == syntax.Defer {
			statement = st.N(kind, st.A(syntax.AttrUntil, "function"), st.P(syntax.PartBody, st.Call(st.Name("f"), on("g"))))
		}
		return drafts{
			st.Func("test", statement, on("check", "b")),
			st.Func("g", body...),
			st.N(syntax.Function, st.A(syntax.AttrName, "f"), st.P(syntax.PartParameters, parameter("p")), st.P(syntax.PartBody, st.Block(on("check", "f")))),
		}
	}
}

func TestArgumentsOfDeferredCall(t *testing.T) {
	expect(t, late(syntax.Defer, nil), "truthy g; truthy b; truthy f")
	expect(t, late(syntax.Defer, func() draft { return on("skip") }), "truthy g; skip")
}

func TestDeferredChecksFollowEachExit(t *testing.T) {
	later := func(name string) draft {
		return st.N(syntax.Defer, st.A(syntax.AttrUntil, "function"), st.P(syntax.PartBody, on("check", name)))
	}
	expect(t, test(func() drafts {
		return drafts{
			later("outer"),
			when(arm(st.Block(returns()), "first")),
			later("middle"),
			when(arm(st.Block(returns()), "second")),
			later("inner"),
			on("check", "body"),
		}
	}), "return; truthy outer", "return; truthy middle; truthy outer", "truthy body; truthy inner; truthy middle; truthy outer")
}

func TestArgumentsOfSpawnedCall(t *testing.T) {
	expect(t, late(syntax.Spawn, nil), "truthy g; truthy f; truthy b")
	expect(t, late(syntax.Spawn, func() draft { return on("skip") }), "truthy g; skip")
}

func TestLoopThroughArguments(t *testing.T) {
	defer delete(rows, "zip")
	two := func() draft {
		var entries []draft
		for _, x := range []string{"1", "2"} {
			entries = append(entries, st.N(syntax.Entry, st.P(syntax.PartValue, st.Lit("number", x))))
		}
		return st.N(syntax.Collection, st.A(syntax.AttrForm, "list"), st.P(syntax.PartEntries, entries...))
	}
	through := func(value draft) draft {
		return st.N(syntax.Loop, st.A(syntax.AttrForm, "each"), st.P(syntax.PartOver, value), st.P(syntax.PartTarget, st.Name("item")), st.P(syntax.PartBody, st.Block(on("check", "item"))))
	}
	zip := func(values ...draft) draft { return st.Call(st.Name("zip"), values...) }
	spread := func() draft {
		return st.Call(st.Name("zip"), st.N(syntax.Argument, st.A(syntax.AttrSpread, "list"), st.P(syntax.PartValue, st.Name("xs"))))
	}
	for _, c := range []struct {
		name, iterates string
		body           drafts
		kind           graph.IteratorKind
		sources, paths int
		truncating     bool
	}{
		{"a value beside written items", "shortest", drafts{through(zip(st.Name("xs"), two()))}, graph.IteratorShortest, 2, 2, true},
		{"written items first", "shortest", drafts{through(zip(two(), st.Name("xs")))}, graph.IteratorShortest, 2, 2, true},
		{"the value is checked too", "shortest", drafts{through(zip(st.Name("xs"), two())), on("equal", "xs", "a")}, graph.IteratorShortest, 2, 2, false},
		{"another value is checked too", "shortest", drafts{through(zip(st.Name("xs"), two())), on("equal", "ys", "a")}, graph.IteratorShortest, 2, 2, true},
		{"two written lists", "shortest", drafts{through(zip(two(), two()))}, graph.IteratorShortest, 2, 1, false},
		{"values of one size", "equal", drafts{through(zip(st.Name("xs"), two()))}, graph.IteratorStrictZip, 2, 1, false},
		{"the first value", "first", drafts{through(zip(two(), st.Name("start")))}, graph.IteratorPreserving, 1, 1, false},
		{"a list of values", "shortest", drafts{through(spread())}, graph.IteratorUnknown, 0, 2, false},
		{"no value", "shortest", drafts{through(zip())}, graph.IteratorUnknown, 0, 2, false},
	} {
		rows["zip"] = frameworks.CheckRow{Effect: "pure", Iterates: c.iterates}
		w := lowered(t, "py", st.Func("test", c.body...))
		l := w.test.Loops[0]
		if l.Guard.IterKind != c.kind || len(l.Guard.IterSources) != c.sources || l.Truncating != c.truncating || len(w.test.Paths) != c.paths {
			t.Errorf("%s: iterates as %v over %d values, truncating %v, on %d paths", c.name, l.Guard.IterKind, len(l.Guard.IterSources), l.Truncating, len(w.test.Paths))
		}
	}
}

func TestConditionOnEachElement(t *testing.T) {
	defer delete(rows, "every")
	rows["every"] = frameworks.CheckRow{Effect: "quantifier", Holds: "all"}
	loop := func() draft {
		return st.N(syntax.Loop, st.A(syntax.AttrForm, "each"), st.P(syntax.PartOver, st.Name("xs")), st.P(syntax.PartTarget, st.Name("x")))
	}
	of := func(clauses ...draft) draft {
		return st.N(syntax.Comprehension, st.A(syntax.AttrForm, "lazy"), st.P(syntax.PartClauses, clauses...), st.P(syntax.PartEntry, st.N(syntax.Entry, st.P(syntax.PartValue, op(syntax.OpGt, st.Name("x"), st.Lit("number", "0"))))))
	}
	for _, c := range []struct {
		name, kind string
		of         draft
	}{
		{"every element", "quantifier", of(loop())},
		{"the elements that pass a test", "call", of(loop(), st.Name("ready"))},
		{"a value", "call", st.Name("xs")},
	} {
		w := lowered(t, "py", st.Func("test", on("check", "b"), st.Call(st.Name("check"), st.Call(st.Name("every"), c.of))))
		v := w.test.Checks[1].Operands[0]
		if v.Kind != c.kind || c.kind == "quantifier" && (v.Name != "all" || len(v.Args) != 2) {
			t.Errorf("%s: %s %s of %d values", c.name, v.Kind, v.Name, len(v.Args))
		}
	}
}

func TestComparisonThatNothingAsks(t *testing.T) {
	rows["print"] = frameworks.CheckRow{Effect: "output"}
	defer delete(rows, "print")
	same := func() draft { return op(syntax.OpEq, st.Name("x"), st.Name("y")) }
	expect(t, test(func() drafts { return drafts{same(), on("check", "b")} }), "inert x,y discarded; truthy b")
	expect(t, test(func() drafts { return drafts{on("same", "x", "y"), on("check", "b")} }), "inert x,y discarded; truthy b")
	expect(t, test(func() drafts { return drafts{st.Let("z", same()), on("check", "b")} }), "truthy b")
	expect(t, test(func() drafts {
		return drafts{op(syntax.OpEq, st.Lit("number", "1"), st.Lit("number", "2")), on("check", "b")}
	}), "truthy b")
	expect(t, test(func() drafts {
		return drafts{when(arm(st.Block(on("print", "a")), "x")), on("check", "b")}
	}), "truthy b")
	compared := func(then ...draft) func() []draft {
		return test(func() drafts {
			return drafts{when(st.N(syntax.Arm, st.P(syntax.PartTest, same()), st.P(syntax.PartBody, st.Block(then...)))), on("check", "b")}
		})
	}
	expect(t, compared(on("print", "a")), "inert x,y output_only; truthy b")
	expect(t, compared(on("print", "a"), on("fail")), "not_equal x,y; truthy b")
}
