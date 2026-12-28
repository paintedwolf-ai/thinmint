package lower

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// said are words that change nothing in the small test below, each with the
// reason. A word that needs another test to show has its name there.
var said = map[string]string{
	"effect none":     "it is the row without an effect, one of those that the others are compared with",
	"effect output":   "writing output does not assert its condition: TestCapturedOutput",
	"effect text":     "it is a call without an effect on the test, and the text is of use only to its reader",
	"effect message":  "it is a call without an effect on the test, and the message is of use only to its reader",
	"effect nullable": "it is a call without an effect on the test, and its result can be null as any other",

	"failure throw": "it is what the row of a check has here already",
	"throws":        "it differs only where a failure is expected: TestExpectationThatAFailedCheckDoesNotMeet",

	"use value":       "a value that is used as such is what a step without the word has",
	"evaluated run":   "a value that is evaluated before the call is what a step without the word has",
	"block function":  "a function as the block of a call is what a step without the word has",
	"returns chain":   "the chain itself is followed in checks, and no step follows here",
	"returns failure": "it differs only if the check expects a failure: TestExpectedFailure",
	"joins and":       "both parts must hold, and each is a check of its own",
	"combines max":    "it differs only if two matchers are combined: TestMatcherInEquality",
	"compares":        "it differs only for values that are equal and not the same: TestHowValuesCompare",

	"kind unknown": "the kind says so itself, and a rule gets unknown from it",

	"holds":          "it differs only for a condition on each element: TestConditionOnEachElement",
	"iterates":       "it differs only for a loop over the result: TestLoopThroughArguments",
	"syntax regex":   "how a pattern is written matters to the replay in the engine, not to what runs",
	"nulls null":     "how a null is compared matters to the replay in the engine, not to what runs",
	"returns holder": "it needs yields, and then the value has the chain that yields names",
	"accepts_type":   "which types a check accepts matters only to a replay, and no rule replays a check of a type",
	"boxes":          "how a type is boxed matters only to a replay, and no rule replays a check of a type",
	"view message":   "it differs only for an expected failure: TestExpectedFailureLetsTheTestGoOn",
	"skip_when":      "it differs only for a skip: TestSkip",
	"never_accepts":  "it differs only for an expected failure: TestExpectationThatAFailedCheckDoesNotMeet",
	"accepts":        "it differs only for an expected failure: TestHandlerOfOneTypeAroundCall",
	"stream":         "a captured or redirected stream can be observed: TestGoExampleOutputContract, TestCapturedOutput",
	"result_type":    "consumed by resolve.Set.Result; lowering reads the resolved type",
	"process_state":  "it differs only for scoped_state calls with unfollowed duration: TestScopedStateDoesNotPoisonCallableProvenance",

	"runtime_failure": "permanent: this probe runs in test code, while TestProductionExitAndTestFailure compares both roles inside a production helper",
}

// read are the keys that the reader follows. The steps say what came of them.
var read = []string{"subject", "operands", "options", "takes", "negates", "negated", "yields", "members", "words"}

// TestEveryWord goes through all that a row can say. Each word changes the facts
// or makes them unknown, so none is left out without a word about it.
func TestEveryWord(t *testing.T) {
	bases := map[string]frameworks.CheckRow{
		"check":      {Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Equal}, Failure: "throw"},
		"comparison": {Effect: "comparison", Meaning: frameworks.Meaning{Kind: frameworks.Equal}, Chaining: frameworks.Chaining{Returns: "passed"}},
		"none":       {Effect: "none"},
		"size":       {Effect: "size"},
		"failure":    {Effect: "failure", Failure: "throw"},
	}
	defer delete(rows, "word")
	facts := func(effect string, row frameworks.CheckRow) (string, bool) {
		rows["word"] = row
		if effect == "failure" {
			// A failing call can reach a handler, only cleanup, or neither.
			body := try(st.Block(on("word")), handler(st.Block(on("check", "caught"))),
				st.P(syntax.PartFinally, st.Block(on("check", "cleanup"))))
			return digest(lowered(t, "py", st.Func("test", body, on("check", "after"))))
		}
		return digest(lowered(t, "py", st.Func("test", st.Let("r", on("word", "x", "a")), on("check", "r"), on("check", "b"))))
	}
	decorated := func(row frameworks.CheckRow, ann *syntax.Draft) (string, bool) {
		rows["word"] = row
		fn := st.Func("helper", on("check", "a"))
		fn.Parts[syntax.PartAnnotations] = []*syntax.Draft{st.N(syntax.Annotation, st.P(syntax.PartValue, ann))}
		return digest(lowered(t, "py", st.Func("test", st.Call(st.Name("helper"))), fn))
	}
	plain := map[string]string{}
	for name, base := range bases {
		plain[name], _ = facts(name, base)
	}
	plainDirect, _ := decorated(bases["none"], st.Name("word"))
	plainFactory, _ := decorated(bases["none"], on("word", "x"))
	eachWord(reflect.TypeFor[frameworks.CheckRow](), nil, func(key, word string, at []int, v reflect.Value) {
		if key == "message_on_failure" {
			t.Run(key, assertionMessagePaths)
			return
		}
		if _, ok := said[key]; ok || slices.Contains(read, key) {
			return
		}
		if _, ok := said[key+" "+word]; ok {
			return
		}
		for name, base := range bases {
			if name == "failure" && key != "failure" && key != "throws" {
				continue
			}
			row := base
			reflect.ValueOf(&row).Elem().FieldByIndex(at).Set(v)
			if got, unknown := facts(name, row); got != plain[name] || unknown || reflect.DeepEqual(row, base) {
				return
			}
			if name == "none" {
				if got, _ := decorated(row, st.Name("word")); got != plainDirect {
					return
				}
				if got, _ := decorated(row, on("word", "x")); got != plainFactory {
					return
				}
			}
		}
		t.Errorf("%s: %s changes nothing, and nothing is unknown", key, word)
	})
}

// eachWord visits every value that a key of a row can have, or one if the key
// takes any.
func eachWord(in reflect.Type, at []int, visit func(key, word string, at []int, v reflect.Value)) {
	for i := range in.NumField() {
		f, at := in.Field(i), append(slices.Clone(at), i)
		if f.Anonymous {
			eachWord(f.Type, at, visit)
			continue
		}
		key, _, _ := strings.Cut(f.Tag.Get("doc"), ",")
		words := strings.Fields(f.Tag.Get("oneof"))
		one := f.Type
		if one.Kind() == reflect.Slice {
			one = one.Elem()
		}
		if v, ok := reflect.Zero(one).Interface().(interface{ Values() []string }); ok {
			words = v.Values()
		}
		if len(words) == 0 {
			words = []string{"tool.Failed"}
		}
		for _, w := range words {
			v := reflect.New(one).Elem()
			switch one.Kind() {
			case reflect.String:
				v.SetString(w)
			case reflect.Bool:
				v.SetBool(true)
			case reflect.Pointer:
				v.Set(reflect.New(one.Elem()))
			}
			if f.Type.Kind() == reflect.Slice {
				v = reflect.Append(reflect.Zero(f.Type), v)
			}
			visit(key, w, at, v)
		}
	}
}

// TestEveryRole does the same for the operands of a check.
func TestEveryRole(t *testing.T) {
	for _, role := range frameworks.Role("").Values() {
		if slices.Contains(builtRoles, frameworks.Role(role)) {
			continue
		}
		s := stepWith(frameworks.Operand{}, frameworks.Role(role))
		if len(lacks(s)) == 0 {
			t.Errorf("a %s is neither followed nor unknown", role)
		}
	}
	if s := stepWith(frameworks.Operand{}, frameworks.AsExpected); len(lacks(s)) != 0 {
		t.Errorf("an expected value is followed, and not unknown for %v", lacks(s))
	}
	for i := range reflect.TypeFor[frameworks.Operand]().NumField() {
		var o frameworks.Operand
		f := reflect.ValueOf(&o).Elem().Field(i)
		switch f.Kind() {
		case reflect.Bool:
			f.SetBool(true)
		case reflect.String:
			f.SetString("word")
		case reflect.Pointer:
			f.Set(reflect.New(f.Type().Elem()))
		}
		name := reflect.TypeFor[frameworks.Operand]().Field(i).Name
		if !f.IsZero() && !slices.Contains(builtOperand, name) && len(lacks(stepWith(o, frameworks.AsExpected))) == 0 {
			t.Errorf("%s is neither followed nor unknown", name)
		}
	}
}

func TestDifferenceFromNull(t *testing.T) {
	null := func() draft { return st.Lit("null", "") }
	x := func() draft { return st.Name("x") }
	expect(t, test(func() drafts { return drafts{st.Call(st.Name("check"), op(syntax.OpNe, x(), null()))} }), "present x")
	expect(t, test(func() drafts { return drafts{st.Call(st.Name("check"), op(syntax.OpNe, null(), x()))} }), "present x")
	expect(t, test(func() drafts { return drafts{st.Call(st.Name("check"), op(syntax.OpEq, x(), null()))} }), "equal x,")
}

func TestHowValuesCompare(t *testing.T) {
	defer delete(rows, "word")
	number := func() draft {
		return st.Lit("number", "2")
	}
	null := func() draft { return st.Lit("null", "") }
	name := func() draft { return st.Name("a") }
	items := func() draft { return list("a") }
	for _, c := range []struct {
		by   frameworks.Comparison
		with func() draft
		want string
	}{
		{"own", number, "equal"}, {"own", null, "condition"}, {"own", items, "condition"}, {"own", name, "equal"},
		{"method", number, "equal"}, {"method", null, "condition"}, {"method", items, "condition"},
		{"identical", null, "equal"}, {"identical", items, "condition"},
		{"deep", null, "equal"}, {"deep", items, "equal"},
		{"same_type", items, "equal"},
		{"loose", number, "condition"}, {"elements", number, "condition"}, {"close", number, "condition"},
	} {
		rows["word"] = frameworks.CheckRow{Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Equal, Compares: []frameworks.Comparison{c.by}}, Failure: "throw"}
		w := lowered(t, "py", st.Func("test", st.Call(st.Name("word"), st.Name("x"), c.with())))
		if got := w.test.Checks[0].Kind; got != c.want {
			t.Errorf("%s gives %s, want %s", c.by, got, c.want)
		}
	}
}

func stepWith(o frameworks.Operand, role frameworks.Role) checks.Step {
	return checks.Step{Row: &frameworks.CheckRow{Effect: "check"}, Operands: []checks.Operand{{Role: role, Row: o}}}
}

func digest(w *walker) (string, bool) {
	unknown := len(w.test.Unknowns) > 0
	out := shown(w)
	for _, c := range w.test.Checks {
		unknown = unknown || c.Kind == "condition"
		out = append(out, fmt.Sprint(c.Kind, c.Variant, c.Fatal, len(c.Operands), c.ExpectedFailures))
		for _, o := range c.Operands {
			out = append(out, fmt.Sprint(o.Kind, o.SizeInput() != nil))
		}
	}
	for _, op := range w.test.Operations {
		out = append(out, fmt.Sprint(op.Name, op.Total, op.Pure, op.Setup, op.Unknown))
		for _, v := range op.Results {
			out = append(out, fmt.Sprint(v.Kind, v.Wildcard, v.Ambient, v.Double, v.SizeInput() != nil, v.Type))
		}
	}
	for _, e := range w.test.Exits {
		out = append(out, fmt.Sprint(e.Kind, e.Implicit, e.Certain))
	}
	return strings.Join(out, "\n"), unknown
}
