package query

import (
	"fmt"
	"strings"
	"testing"
)

func completenessRegistry() Registry {
	return Registry{
		Choices: map[string][]string{"UnknownExtent": {"call", "variable", "construct", "declaration"}},
		Fields: map[string]map[string]string{
			"Test":     {"checks": "[]Check", "operations": "[]Value", "paths": "[]Path", "regions": "[]Region", "loops": "[]Loop", "values": "[]Value", "unknowns": "[]Unknown"},
			"Path":     {"checks": "[]Check", "operations": "[]Value", "visits": "[]Visit", "exits": "[]Exit"},
			"Exit":     {"handler_checks": "[]Check"},
			"Region":   {"checks": "[]Check"},
			"Loop":     {"checks": "[]Check"},
			"Visit":    {"loop": "Loop"},
			"CasePair": {},
			"Change":   {"pairs": "[]CasePair", "before": "Test", "after": "Test", "added": "[]Check", "removed": "[]Check"},
			"Check":    {"operands": "[]Value", "regions": "[]Region"},
			"Value":    {"inputs": "[]Value"},
			"Unknown":  {"reach": "[]Value"},
		},
		Scopes: map[string]map[string]string{
			"test": {"test": "Test"},

			"change": {"before": "Test", "after": "Test", "change": "Change"},
		},
		Facts: map[string][]string{
			"weak": {"Check"}, "used": {"Value"}, "unknown_reaches": {"Unknown", "Value"},
			"unknown_extent": {"Unknown", "UnknownExtent"}, "unknown_hides_check": {"Unknown"},
			"looks_at": {"Check", "Value"}, "same": {"Value", "Value"},
		},
		Witnesses: map[string][]string{"source_span": {"Value", "Check", "Path", "Region", "CasePair"}},
	}
}

// completenessRule writes one rule. Line 4 holds the selector.
func completenessRule(scope, about, from, where string) string {
	if about != "" {
		about = ", about: " + about
	}
	return fmt.Sprintf(`schema: thinmint.rules/v1
rules:
- {id: R, title: t, scope: %s%s, severity: low, claim: cannot_fail, risk: r, advice: a, witness: source_span,
   select: {from: %s, as: x, where: %s}}
`, scope, about, from, where)
}

const completenessPredicates = `schema: thinmint.rules/v1
predicates:
- {name: p.none_weak, params: [{t: Test}], where: {none: {from: t.checks, as: c, where: {fact: [weak, c]}}}}
- {name: p.some_weak, params: [{t: Test}], where: {exists: {from: t.checks, as: c, where: {fact: [weak, c]}}}}
- {name: p.nested, params: [{t: Test}], where: {not: {call: [p.some_weak, t]}}}
- {name: p.path_clean, params: [{route: Path}], where: {every: {from: route.checks, as: c, where: {fact: [weak, c]}}}}
- {name: p.path_dirty, params: [{route: Path}], where: {not: {call: [p.path_clean, route]}}}
- {name: p.enclosed, params: [{c: Check}], where: {exists: {from: c.regions, as: r, where: {none: {from: r.checks, as: o, where: {fact: [weak, o]}}}}}}
- {name: p.after_clean, params: [{d: Change}], where: {none: {from: d.after.checks, as: c, where: {fact: [weak, c]}}}}
- {name: p.guarded, params: [{t: Test}], where: {all: [{complete: t}, {call: [p.none_weak, t]}]}}
- {name: p.wrong_owner, params: [{a: Test}, {b: Test}], where: {all: [{complete: a}, {call: [p.none_weak, b]}]}}
- {name: p.closed, params: [{t: Test}], where: {complete: t}}
`

func compileCompleteness(t *testing.T, rule string) (*Plan, error) {
	t.Helper()
	return Compile([]Source{{Name: "predicates.yaml", Data: []byte(completenessPredicates)}, {Name: "rule.yaml", Data: []byte(rule)}}, completenessRegistry())
}

// Every universal conclusion over a collection that can have unseen members
// needs its own owner complete. The same question about a guarded or local
// collection compiles.
func TestUniversalConclusionsRequireTheirOwner(t *testing.T) {
	none := func(from string) string { return "{none: {from: " + from + ", as: c, where: {fact: [weak, c]}}}" }
	every := func(from string) string {
		return "{every: {from: " + from + ", as: c, where: {fact: [weak, c]}}}"
	}
	absent := func(from string) string {
		return "{not: {exists: {from: " + from + ", as: c, where: {fact: [weak, c]}}}}"
	}
	count := func(cmp, from string) string {
		return "{compare: [" + cmp + ", {count: {from: " + from + ", as: c, where: {fact: [weak, c]}}}, 1]}"
	}
	handler := "{exists: {from: x.exits, as: e, where: " + none("e.handler_checks") + "}}"
	both := func(guard, where string) string { return "{all: [{complete: " + guard + "}, " + where + "]}" }

	for _, tc := range []struct {
		name, scope, about, from, where string
		reject                          string // empty when the rule compiles
	}{
		{"none", "test", "", "test.checks", none("test.checks"), "none over Test.checks requires about: checks"},
		{"every", "test", "", "test.checks", every("test.checks"), "every over Test.checks requires about: checks"},
		{"absent", "test", "", "test.checks", absent("test.checks"), "negated exists over Test.checks requires about: checks"},
		{"count below", "test", "", "test.checks", count("lt", "test.checks"), "count over Test.checks requires about: checks"},
		{"negated every", "test", "", "test.operations", "{not: " + every("test.checks") + "}", "negated every over Test.checks requires about: checks"},
		{"negated predicate", "test", "", "test.paths", "{call: [p.path_dirty, x]}", "negated every over Path.checks in p.path_clean requires"},
		{"negated with owner", "test", "checks", "test.paths", "{call: [p.path_dirty, x]}", ""},
		{"negated with other revision", "change", "", "before.paths", both("after", "{call: [p.path_dirty, x]}"), "negated every over Path.checks in p.path_clean requires complete: before"},
		{"count above", "test", "", "test.checks", count("gt", "test.checks"), "count over Test.checks requires about: checks"},
		{"negated count", "test", "", "test.checks", "{not: " + count("eq", "test.checks") + "}", "count over Test.checks requires"},
		{"narrow about", "test", "check", "test.checks", none("test.checks"), "none over Test.checks cannot be guarded by about: check, use about: checks"},
		{"handler", "test", "", "test.paths", handler, "none over Exit.handler_checks requires about: checks"},
		{"guarded handler", "test", "checks", "test.paths", handler, ""},
		{"base handler", "change", "", "before.paths", both("after", handler), "none over Exit.handler_checks requires complete: before"},
		{"revision handler", "change", "", "after.paths", both("before", handler), "none over Exit.handler_checks requires complete: after"},
		{"guarded revision handler", "change", "", "after.paths", both("after", handler), ""},
		{"path", "test", "", "test.paths", none("x.checks"), "none over Path.checks requires about: checks"},
		{"region", "test", "", "test.regions", absent("x.checks"), "negated exists over Region.checks requires"},
		{"loop through a visit", "test", "", "test.paths", "{exists: {from: x.visits, as: v, where: " + every("v.loop.checks") + "}}", "every over Loop.checks requires"},
		{"wrong side of the pair", "change", "", "change.pairs", both("after", every("change.before.checks")), "every over Test.checks requires complete: before"},
		{"matching side of the pair", "change", "", "change.pairs", both("before", every("change.before.checks")), ""},
		{"inside a counted item", "test", "check", "test.checks", "{compare: [lt, {count: {from: x.operands, as: o, where: {exists: {from: test.checks, as: c, where: {fact: [weak, c]}}}}}, 1]}", "negated exists over Test.checks cannot be guarded by about: check"},
		{"called", "test", "", "test.checks", "{call: [p.none_weak, test]}", "none over Test.checks in p.none_weak requires about: checks"},
		{"called twice removed", "test", "", "test.checks", "{call: [p.nested, test]}", "negated exists over Test.checks in p.some_weak requires"},
		{"called under not", "test", "", "test.checks", "{not: {call: [p.some_weak, test]}}", "negated exists over Test.checks in p.some_weak requires"},
		{"called on a path", "test", "", "test.paths", "{call: [p.path_clean, x]}", "every over Path.checks in p.path_clean requires"},
		{"called on a check's region", "test", "", "test.checks", "{call: [p.enclosed, x]}", "none over Region.checks in p.enclosed requires"},
		{"alternative guard", "test", "", "test.checks", "{any: [{complete: test}, " + none("test.checks") + "]}", "none over Test.checks requires"},
		{"negated guard", "test", "", "test.checks", "{all: [{not: {complete: test}}, " + none("test.checks") + "]}", "none over Test.checks requires"},
		{"other revision", "change", "", "before.checks", both("before", none("after.checks")), "none over Test.checks requires complete: after"},
		{"other revision of a path", "change", "", "before.paths", both("after", "{call: [p.path_clean, x]}"), "every over Path.checks in p.path_clean requires complete: before"},
		{"other revision through a parameter", "change", "", "before.checks", both("before", "{call: [p.after_clean, change]}"), "none over Test.checks in p.after_clean requires complete: after"},
		{"other parameter", "change", "", "before.checks", "{call: [p.wrong_owner, before, after]}", "none over Test.checks in p.none_weak requires complete: after"},
		{"added needs the base", "change", "", "before.checks", both("after", none("change.added")), "none over Change.added requires complete: before"},
		{"removed needs the revision", "change", "", "before.checks", both("before", absent("change.removed")), "negated exists over Change.removed requires complete: after"},

		{"about checks", "test", "checks", "test.checks", none("test.checks"), ""},
		{"path under about", "test", "checks", "test.paths", "{call: [p.path_clean, x]}", ""},
		{"check's region under about", "test", "checks", "test.checks", "{call: [p.enclosed, x]}", ""},
		{"local collection", "test", "check", "test.checks", "{none: {from: x.operands, as: o, where: {fact: [used, o]}}}", ""},
		{"collection the host marks", "test", "", "test.checks", "{none: {from: test.operations, as: o, where: {fact: [used, o]}}}", ""},
		{"existence", "test", "", "test.checks", "{exists: {from: test.checks, as: c, where: {fact: [weak, c]}}}", ""},
		{"result guards a value", "test", "result", "test.values", "{fact: [used, x]}", ""},
		{"refuted universal", "test", "", "test.checks", "{not: " + none("test.checks") + "}", ""},
		{"guard inside a predicate", "test", "", "test.checks", "{call: [p.guarded, test]}", ""},
		{"same revision", "change", "", "before.checks", both("after", none("after.checks")), ""},
		{"same revision through change", "change", "", "before.checks", both("change.after", "{call: [p.after_clean, change]}"), ""},
		{"path of the same revision", "change", "", "before.paths", both("before", "{call: [p.path_clean, x]}"), ""},
		{"both revisions", "change", "", "before.checks", both("before", both("after", none("change.added"))), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := compileCompleteness(t, completenessRule(tc.scope, tc.about, tc.from, tc.where))
			if tc.reject == "" {
				if err != nil {
					t.Fatalf("rejected: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.reject) || !strings.HasPrefix(err.Error(), "rule.yaml:4:") {
				t.Fatalf("got %v, want a rule.yaml:4 error with %q", err, tc.reject)
			}
		})
	}
}

func TestCompletenessDeclarationsAreChecked(t *testing.T) {
	weak := "{fact: [weak, x]}"
	for _, tc := range []struct{ name, src, want string }{
		{"override", strings.Replace(completenessRule("test", "", "test.checks", weak), "title: t", "title: t, assume: [checks]", 1), `unknown field "assume"`},
		{"unknown scope", completenessRule("test", "other", "test.checks", weak), `invalid about scope "other"`},
		{"wrong subject", completenessRule("test", "result", "test.checks", weak), `about "result" requires Value subject, got Check`},
		{"no test in scope", completenessRule("change", "check", "before.checks", weak), `about "check" requires a scope with test: Test`},
		{"complete on another type", completenessRule("test", "", "test.checks", "{complete: x}"), "complete requires Test or Value, got Check"},
		{"value without its test", completenessRule("change", "", "before.values", "{complete: x}"), "complete with a Value requires a rule with test: Test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := compileCompleteness(t, tc.src); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.HasPrefix(err.Error(), "rule.yaml:") {
				t.Fatalf("got %v, want %q at a location", err, tc.want)
			}
		})
	}
}

func completenessNode(id string, fields map[string]any) *Node {
	return &Node{ID: id, Fields: fields}
}

// A failed obligation is unknown at any depth and either polarity, while a
// refuted conjunct stays false. Scanning, single-rule evaluation and the trace
// must report the same answer.
func TestFailedObligationsStayUnknown(t *testing.T) {
	weak := completenessNode("weak", map[string]any{"operands": []*Node{}})
	strong := completenessNode("strong", map[string]any{"operands": []*Node{}})
	gap := completenessNode("gap", map[string]any{"reach": []*Node{}})
	handle := completenessNode("handle", map[string]any{"reach": []*Node{completenessNode("t", nil)}})
	fact := func(name string, args []any) Truth {
		id := args[0].(*Node).ID
		if name == "weak" && id == "weak" || name == "unknown_hides_check" && id == "gap" {
			return True
		}
		return False
	}
	for _, tc := range []struct {
		name, about, where string
		unknowns           []*Node
		check              *Node
		want               Truth
	}{
		{"direct", "", "{complete: test}", []*Node{gap}, weak, Unknown},
		{"negated", "", "{not: {complete: test}}", []*Node{gap}, weak, Unknown},
		{"negated call", "", "{not: {call: [p.closed, test]}}", []*Node{gap}, weak, Unknown},
		{"double negation", "", "{not: {not: {call: [p.closed, test]}}}", []*Node{gap}, weak, Unknown},
		{"negated complete test", "", "{not: {call: [p.closed, test]}}", nil, weak, False},
		{"refuted conjunct", "", "{all: [{complete: test}, {fact: [weak, x]}]}", []*Node{gap}, strong, False},
		{"proven conjunct", "", "{all: [{complete: test}, {fact: [weak, x]}]}", []*Node{gap}, weak, Unknown},
		{"about refuted", "checks", "{fact: [weak, x]}", []*Node{gap}, strong, False},
		{"about withheld", "checks", "{fact: [weak, x]}", []*Node{gap}, weak, Unknown},
		{"later gap", "checks", "{fact: [weak, x]}", []*Node{handle, gap}, weak, Unknown},
		{"about satisfied", "checks", "{fact: [weak, x]}", []*Node{handle}, weak, True},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := compileCompleteness(t, completenessRule("test", tc.about, "test.checks", tc.where))
			if err != nil {
				t.Fatal(err)
			}
			roots := map[string]any{"test": completenessNode("test", map[string]any{"checks": []*Node{tc.check}, "unknowns": tc.unknowns})}
			answer := func(r Result) Truth {
				if len(r.Matches) == 1 {
					return True
				}
				if r.Unknown == 1 {
					return Unknown
				}
				return False
			}
			one, err := plan.EvalRule("R", "test", roots, fact, nil)
			if err != nil {
				t.Fatal(err)
			}
			trace, err := plan.TraceRule("R", "test", roots, fact)
			if err != nil {
				t.Fatal(err)
			}
			if all := plan.Eval("test", roots, fact); answer(all) != tc.want || answer(one) != tc.want || trace.Bindings[0].Truth != tc.want {
				t.Fatalf("scan %s, rule %s, trace %s, want %s", answer(all), answer(one), trace.Bindings[0].Truth, tc.want)
			}
			if cause := trace.Bindings[0].Decisive; tc.want == Unknown && (cause == nil || cause.Op != "unknown_hides_check" || cause.Args[0] != gap.ID || cause.Truth != True) {
				t.Fatalf("cause %+v, want the unknown that blocks the obligation", cause)
			}
		})
	}
}

// Completeness is remembered per scope and owner within one declaration. The
// answer for one owner must not serve another, and the cost a rule is charged
// must not depend on whether an earlier rule already asked.
func TestCompletenessAnswersStayWithTheirOwner(t *testing.T) {
	gap := completenessNode("gap", map[string]any{"reach": []*Node{}})
	check := completenessNode("check", map[string]any{"operands": []*Node{}})
	closed := completenessNode("closed", map[string]any{"checks": []*Node{check}, "unknowns": []*Node{}})
	open := completenessNode("open", map[string]any{"checks": []*Node{check}, "unknowns": []*Node{gap}})
	fact := func(name string, args []any) Truth {
		if name == "weak" || name == "unknown_hides_check" {
			return True
		}
		return False
	}
	rule := func(id, where string) string {
		return strings.Replace(completenessRule("change", "", "before.checks", where), "id: R", "id: "+id, 1)
	}
	plan, err := Compile([]Source{
		{Name: "a.yaml", Data: []byte(rule("A", "{complete: before}"))},
		{Name: "b.yaml", Data: []byte(rule("B", "{complete: after}"))},
		{Name: "c.yaml", Data: []byte(rule("C", "{complete: change.after}"))},
	}, completenessRegistry())
	if err != nil {
		t.Fatal(err)
	}
	for _, revision := range []struct {
		before, after *Node
		match         string
	}{{closed, open, "A"}, {open, closed, "BC"}, {closed, closed, "ABC"}, {open, open, ""}} {
		roots := map[string]any{"before": revision.before, "after": revision.after, "change": completenessNode("change", map[string]any{"before": revision.before, "after": revision.after})}
		got := ""
		for _, m := range plan.Eval("change", roots, fact).Matches {
			got += m.Rule.ID
		}
		if got != revision.match {
			t.Errorf("before %s, after %s matched %q, want %q", revision.before.ID, revision.after.ID, got, revision.match)
		}
	}
	// Two rules share the same completeness obligation on the revised test.
	for _, gap := range []Omission{Partial, ObservationBound} {
		after := completenessNode("after", map[string]any{"checks": []*Node{check}, "unknowns": []*Node{}})
		after.Mark(gap, "unknowns")
		roots := map[string]any{"before": closed, "after": after, "change": completenessNode("delta", map[string]any{"before": closed, "after": after})}
		r := plan.Eval("change", roots, fact)
		expected := 0
		if gap == ObservationBound {
			expected = 2
		}
		if len(r.Cuts) != expected || r.Unknown != 2 || len(r.Matches) != 1 || r.Matches[0].Rule.ID != "A" {
			t.Errorf("gap %v result %+v", gap, r)
		}
	}

}

func TestCompletenessCostDoesNotDependOnRuleOrder(t *testing.T) {
	checks := make([]*Node, 600)
	for i := range checks {
		checks[i] = completenessNode(fmt.Sprint("c", i), map[string]any{"operands": []*Node{}})
	}
	manyUnknowns := func(n int) []*Node {
		out := make([]*Node, n)
		for i := range out {
			out[i] = completenessNode(fmt.Sprint("u", i), map[string]any{"reach": []*Node{}})
		}
		return out
	}
	fact := func(name string, args []any) Truth {
		if name == "weak" {
			return True
		}
		return False
	}
	src := completenessRule("test", "checks", "test.checks", "{fact: [weak, x]}")
	first := strings.Replace(src, "id: R", "id: A", 1)
	plan, err := Compile([]Source{{Name: "a.yaml", Data: []byte(first)}, {Name: "r.yaml", Data: []byte(src)}}, completenessRegistry())
	if err != nil {
		t.Fatal(err)
	}
	// 600 candidates times 50 unknowns would exceed the rule budget if every
	// candidate paid for the walk.
	roots := map[string]any{"test": completenessNode("test", map[string]any{"checks": checks, "unknowns": manyUnknowns(50)})}
	alone, err := plan.EvalRule("R", "test", roots, fact, nil)
	if err != nil {
		t.Fatal(err)
	}
	all := plan.Eval("test", roots, fact)
	if len(alone.Matches) != 32 || alone.Unknown != 0 || len(all.Matches) != 64 || all.Unknown != 0 {
		t.Fatalf("alone %d matches %d unknown, together %d matches %d unknown", len(alone.Matches), alone.Unknown, len(all.Matches), all.Unknown)
	}
	for _, step := range alone.Matches[0].Proof {
		if step.Op == "unknown_hides_check" {
			t.Fatal("proof lists an unknown that does not matter")
		}
	}
	// Running out of budget is reported only when it could have hidden a finding.
	slow, err := Compile([]Source{{Name: "r.yaml", Data: []byte(completenessRule("test", "checks", "test.checks", "{exists: {from: test.checks, as: c, where: {fact: [weak, c]}}}"))}}, completenessRegistry())
	if err != nil {
		t.Fatal(err)
	}
	absent := func(name string, args []any) Truth {
		if name == "unknown_hides_check" && args[0].(*Node).ID == "gap" {
			return True
		}
		return False
	}
	for _, id := range []string{"gap", "other"} {
		roots["test"].(*Node).Fields["unknowns"] = []*Node{completenessNode(id, map[string]any{"reach": []*Node{}})}
		r := slow.Eval("test", roots, absent)
		if hidden := id != "gap"; (len(r.Cuts) > 0) != hidden || r.Unknown == 0 || len(r.Matches) != 0 {
			t.Fatalf("unknown %s: %+v", id, r)
		}
	}
	// A walk that cannot finish is reported, never taken as an answer.
	roots["test"].(*Node).Fields["unknowns"] = manyUnknowns(maxVisits + 1)
	if r, _ := plan.EvalRule("R", "test", roots, fact, nil); len(r.Matches) != 0 || r.Unknown == 0 || len(r.Cuts) == 0 {
		t.Fatalf("exhausted obligation gave %+v", r)
	}
}

const valuePredicates = `schema: thinmint.rules/v1
predicates:
- {name: v.unseen, params: [{t: Test}, {v: Value}], where: {none: {from: t.checks, as: c, where: {call: [v.looks, c, v]}}}}
- {name: v.looks, params: [{c: Check}, {v: Value}], where: {exists: {from: c.operands, as: o, where: {fact: [same, o, v]}}}}
- {name: v.either, params: [{t: Test}, {v: Value}], where: {none: {from: t.checks, as: c, where: {any: [{call: [v.looks, c, v]}, {fact: [weak, c]}]}}}}
`

func compileAboutValue(t *testing.T, where string) (*Plan, error) {
	t.Helper()
	return Compile([]Source{{Name: "predicates.yaml", Data: []byte(valuePredicates)}, {Name: "rule.yaml", Data: []byte(completenessRule("test", "", "test.values", where))}}, completenessRegistry())
}

// complete: with a Value guards a conclusion about that value and no other.
func TestCompleteValueGuardsOnlyWhatAsksAboutIt(t *testing.T) {
	none := func(where string) string { return "{none: {from: test.checks, as: c, where: " + where + "}}" }
	guarded := func(where string) string { return "{all: [{complete: x}, " + where + "]}" }
	another := func(where string) string {
		return "{exists: {from: test.values, as: other, where: " + guarded(where) + "}}"
	}
	const apart = "is not shown to ask only about x, use about: checks"
	for _, tc := range []struct{ name, where, reject string }{
		{"the value", guarded(none("{fact: [looks_at, c, x]}")), ""},
		{"negated exists", guarded("{not: {exists: {from: test.checks, as: c, where: {fact: [looks_at, c, x]}}}}"), ""},
		{"not every that does", guarded("{not: {every: {from: test.checks, as: c, where: {fact: [looks_at, c, x]}}}}"), ""},
		{"not every that does not", guarded("{not: {every: {from: test.checks, as: c, where: {not: {fact: [looks_at, c, x]}}}}}"), "negated every over Test.checks " + apart},
		{"every that does not", guarded("{every: {from: test.checks, as: c, where: {not: {fact: [looks_at, c, x]}}}}"), ""},
		{"empty operands do not tie a check", guarded(none("{not: {every: {from: c.operands, as: o, where: {not: {fact: [same, o, x]}}}}}")), "none over Test.checks " + apart},
		{"negated none requires an operand", guarded(none("{not: {none: {from: c.operands, as: o, where: {fact: [same, o, x]}}}}")), ""},
		{"an operand of the check", guarded(none("{exists: {from: c.operands, as: o, where: {fact: [same, o, x]}}}")), ""},
		{"a part of the value", guarded(none("{exists: {from: x.inputs, as: i, where: {fact: [looks_at, c, i]}}}")), ""},
		{"another condition besides", guarded(none("{all: [{fact: [weak, c]}, {fact: [looks_at, c, x]}]}")), ""},
		{"a value that a fact ties to it", guarded(none("{exists: {from: test.values, as: other, where: {all: [{fact: [same, other, x]}, {fact: [looks_at, c, other]}]}}}")), ""},
		{"through a predicate", guarded("{call: [v.unseen, test, x]}"), ""},

		{"no guard", none("{fact: [looks_at, c, x]}"), "none over Test.checks requires about: checks"},
		{"guard that is an alternative", "{any: [{complete: x}, " + none("{fact: [looks_at, c, x]}") + "]}", "none over Test.checks requires about: checks"},
		{"negated guard", "{all: [{not: {complete: x}}, " + none("{fact: [looks_at, c, x]}") + "]}", "none over Test.checks requires about: checks"},
		{"no value", guarded(none("{fact: [weak, c]}")), "none over Test.checks " + apart},
		{"the value without the check", guarded(none("{all: [{fact: [weak, c]}, {fact: [used, x]}]}")), "none over Test.checks " + apart},
		{"another of the same collection", another(none("{fact: [looks_at, c, other]}")), "none over Test.checks " + apart},
		{"another through a predicate", another("{call: [v.unseen, test, other]}"), "none over Test.checks in v.unseen " + apart},
		{"any of the same collection", guarded(none("{exists: {from: test.values, as: other, where: {fact: [looks_at, c, other]}}}")), "none over Test.checks " + apart},
		{"one alternative without the value", guarded(none("{any: [{fact: [looks_at, c, x]}, {fact: [weak, c]}]}")), "none over Test.checks " + apart},
		{"one alternative in a predicate", guarded("{call: [v.either, test, x]}"), "none over Test.checks in v.either " + apart},
		{"every that does", guarded("{every: {from: test.checks, as: c, where: {fact: [looks_at, c, x]}}}"), "every over Test.checks " + apart},
		{"what does not look at it", guarded(none("{not: {fact: [looks_at, c, x]}}")), "none over Test.checks " + apart},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := compileAboutValue(t, tc.where)
			if tc.reject == "" {
				if err != nil {
					t.Fatalf("rejected: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.reject) || !strings.HasPrefix(err.Error(), "rule.yaml:4:") {
				t.Fatalf("got %v, want a rule.yaml:4 error with %q", err, tc.reject)
			}
		})
	}
}

func TestCompleteValueAnswers(t *testing.T) {
	plan, err := compileAboutValue(t, "{all: [{complete: x}, {call: [v.unseen, test, x]}]}")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		unknown string // what the test cannot see
		looks   bool
		want    Truth
	}{
		{"nothing is hidden", "", false, True},
		{"an unresolved call elsewhere", "elsewhere", false, True},
		{"an unknown reaches the value", "reaches", false, Unknown},
		{"a construct is hidden", "construct", false, Unknown},
		{"a check looks at it", "", true, False},
		{"a check looks at it and an unknown reaches it", "reaches", true, False},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value := completenessNode("v", map[string]any{"inputs": []*Node{}})
			check := completenessNode("c", map[string]any{"operands": []*Node{value}})
			unknowns := []*Node{}
			if tc.unknown != "" {
				unknowns = append(unknowns, completenessNode(tc.unknown, map[string]any{"reach": []*Node{}}))
			}
			fact := func(name string, args []any) Truth {
				switch {
				case name == "same" && tc.looks:
					return True
				case name == "unknown_reaches" && args[0].(*Node).ID == "reaches":
					return True
				case name == "unknown_reaches" && args[0].(*Node).ID == "construct":
					return Unknown
				}
				return False
			}
			roots := map[string]any{"test": completenessNode("test", map[string]any{"checks": []*Node{check}, "values": []*Node{value}, "unknowns": unknowns})}
			r, err := plan.EvalRule("R", "test", roots, fact, nil)
			if err != nil {
				t.Fatal(err)
			}
			got := False
			if len(r.Matches) == 1 {
				got = True
			} else if r.Unknown > 0 {
				got = Unknown
			}
			if got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}
