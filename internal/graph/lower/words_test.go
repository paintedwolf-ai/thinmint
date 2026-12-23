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

// said are words that say what holds without them too.
var said = map[string]string{
	"effect none": "", "effect output": "a call that does nothing to the test",
	"use value": "", "evaluated run": "", "block function": "", "failure throw": "",
	"syntax regex": "how the engine reads a pattern", "nulls null": "how the engine reads a null",
	"kind unknown": "", "kind ends_process": "",
	"accepts_type": "no rule replays a check of a type", "boxes": "no rule replays a check of a type",
	"skip_when": "TestSkip", "never_accepts": "TestNeverAccepts", "accepts": "TestHandlerOfOneTypeAroundCall",
	"combines max": "TestMatcherInEquality", "compares": "TestHowValuesCompare",
	"failure end_function": "TestHandlerOfFailedCheck", "failure end_test": "TestHandlerOfFailedCheck",
	"throws": "TestExpectationThatAFailedCheckDoesNotMeet", "returns failure": "TestExpectedFailure",
	"iterates":  "TestLoopThroughArguments",
	"joins and": "two checks", "returns chain": "",
	"effect text": "a pure call that gives a text", "effect message": "a pure call", "effect nullable": "a pure call",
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
		"failure":    {Effect: "failure", Failure: "throw"},
	}
	defer delete(rows, "word")
	facts := func(row frameworks.CheckRow) (string, bool) {
		rows["word"] = row
		return digest(lowered(t, "py", st.Func("test", st.Let("r", on("word", "x", "a")), on("check", "r"), on("check", "b"))))
	}
	plain := map[string]string{}
	for name, base := range bases {
		plain[name], _ = facts(base)
	}
	eachWord(reflect.TypeFor[frameworks.CheckRow](), nil, func(key, word string, at []int, v reflect.Value) {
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
			if got, unknown := facts(row); got != plain[name] || unknown || reflect.DeepEqual(row, base) {
				return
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
			out = append(out, fmt.Sprint(o.Kind, o.SizeKind))
		}
	}
	for _, op := range w.test.Operations {
		out = append(out, fmt.Sprint(op.Name, op.Total, op.Pure, op.MockSetup, op.Unknown))
		for _, v := range op.Results {
			out = append(out, fmt.Sprint(v.Kind, v.Wildcard, v.Ambient, v.Double, v.SizeKind, v.Type))
		}
	}
	for _, e := range w.test.Exits {
		out = append(out, fmt.Sprint(e.Kind, e.Implicit, e.Certain))
	}
	return strings.Join(out, "\n"), unknown
}
