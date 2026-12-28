package lower

import (
	"reflect"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
)

// built names what the lowering does with each key of a row and with each word
// that the key can have. A key without words takes any. Whatever is not here
// makes the answer unknown, so a new key or word is never silently left out.
var built = map[string][]string{
	"effect": {"check", "comparison", "step", "failure", "skip", "output", "wildcard", "ambient", "none", "size", "text", "message", "pure", "quantifier", "nullable", "protects", "double", "verify", "recovers"},

	// What a check states. compares has its own rule in states.
	"kind": nil, "compares": nil, "each": nil, "never_accepts": nil,
	"accepts_type": nil, "boxes": nil, // no rule replays a check of a type
	"syntax": {"regex"}, "nulls": {"null"}, "combines": {"max"}, "view": {"size", "message", "type_tag"},

	"use": {"value", "must_fail", "must_not_fail", "holds_checks"}, "accepts": nil, "skip_when": nil,
	"decorator": {"identity", "factory_identity"},
	"iterates":  nil, "may_fail": nil, "dispatches": nil, "process_state": nil, "holds": nil,
	"failure": nil, "message_on_failure": nil, "runtime_failure": nil, "throws": nil, "evaluated": {"run", "verified", "compile"},
	"returns": {"chain", "subject", "failure", "matched", "nothing", "passed", "difference", "result", "given", "holder", "record"},

	"replaces": nil, "during": {"block", "test", "open"}, "ends": nil, "gives": nil, "once": nil,
	"original": {"called", "not_called"}, "sets": nil, "clears": nil,

	// The reader has followed these, and its steps say what came of them.
	"subject": nil, "operands": nil, "options": nil, "takes": nil, "negates": nil, "negated": nil,
	"yields": nil, "members": nil, "words": nil, "joins": {"and"}, "result_type": nil,
}

// builtRoles are the operands whose role the lowering gives a meaning.
var builtRoles = []frameworks.Role{frameworks.AsExpected, frameworks.AsTolerance, frameworks.AsMessage, frameworks.AsFailure, frameworks.AsCondition, frameworks.AsHandler, frameworks.AsHandle, frameworks.AsMatcher, frameworks.AsMember}

// builtOperand are the fields of an operand that the lowering follows, or that
// the reader has. A tolerance is compared with its unit and default in tolerant.
var builtOperand = []string{"Role", "At", "Type", "Group", "Unit", "Default"}

// stating are the keys that say only what a check accepts. Without them the
// check still runs where it stands, and what it means is not known. How a value
// iterates has a fact of its own for what is not known.
var stating = keysOf(reflect.TypeFor[frameworks.Meaning](), "iterates", "view", "joins", "operands", "matcher", "chain")

// lacks lists the keys of a step that the lowering does not follow, and those
// that the source leaves open.
func lacks(s checks.Step) []string {
	out := unbuilt(reflect.ValueOf(s.Row).Elem(), slices.Clone(s.Unknown))
	if !ofDouble(s) {
		doubling := s.Row.Doubling
		doubling.Clears = doubling.Clears && s.Row.Effect != "step"
		out = named(reflect.ValueOf(doubling), out)
		if s.Row.Gives != "" {
			out = append(out, "gives")
		}
		if s.Row.Returns == "given" || s.Row.Returns == "record" && s.Row.Effect != "step" {
			out = append(out, "returns")
		}
	} else {
		out = slices.DeleteFunc(out, func(key string) bool {
			return key == "settles" || key == "effect" && started(s.Gives)
		})
	}
	if s.States != nil {
		out = unbuilt(reflect.ValueOf(s.States).Elem().FieldByName("Meaning"), out)
	}
	if s.Kind == frameworks.Interaction && s.Others() == "fail" {
		out = append(out, "others")
	}
	if s.Joined == checks.JoinOr {
		out = append(out, "joins")
	}
	if v := s.Subject.View; v != "" && !slices.Contains(built["view"], v) || v == "message" && s.Subject.Use != "must_fail" {
		out = append(out, "view")
	}
	for _, o := range s.Operands {
		if s.Kind == frameworks.Interaction && describing(o) {
			continue
		}
		bound := o.Role == frameworks.AsBound && len(s.Operands) == 1 &&
			slices.Contains([]frameworks.Kind{frameworks.Lt, frameworks.Le, frameworks.Gt, frameworks.Ge}, s.Kind)
		if !bound && !slices.Contains(builtRoles, o.Role) || says(o.Row) {
			out = append(out, "operands")
		}
		if o.Matcher != nil && s.States == nil {
			out = append(out, "matcher")
		}
	}
	return out
}

// says reports whether a row says more of an operand than the lowering follows.
func says(o frameworks.Operand) bool {
	v := reflect.ValueOf(o)
	for i := range v.NumField() {
		if !v.Field(i).IsZero() && !slices.Contains(builtOperand, v.Type().Field(i).Name) {
			return true
		}
	}
	return false
}

// named lists the keys that a part of a row states.
func named(row reflect.Value, out []string) []string {
	for i := range row.NumField() {
		if key, _, _ := strings.Cut(row.Type().Field(i).Tag.Get("doc"), ","); !row.Field(i).IsZero() && !slices.Contains(out, key) {
			out = append(out, key)
		}
	}
	return out
}

func unbuilt(row reflect.Value, out []string) []string {
	for i := range row.NumField() {
		f, v := row.Type().Field(i), row.Field(i)
		if f.Anonymous {
			out = unbuilt(v, out)
			continue
		}
		key, _, _ := strings.Cut(f.Tag.Get("doc"), ",")
		words, ok := built[key]
		if !v.IsZero() && (!ok || words != nil && slices.ContainsFunc(wordsOf(v), func(w string) bool { return !slices.Contains(words, w) })) {
			out = append(out, key)
		}
	}
	return out
}

func wordsOf(v reflect.Value) []string {
	if v.Kind() != reflect.Slice {
		return []string{v.String()}
	}
	var out []string
	for i := range v.Len() {
		out = append(out, v.Index(i).String())
	}
	return out
}

func keysOf(t reflect.Type, more ...string) []string {
	for i := range t.NumField() {
		key, _, _ := strings.Cut(t.Field(i).Tag.Get("doc"), ",")
		more = append(more, key)
	}
	return more
}

// judged marks what the lowering does not follow in the steps of an expression.
func (w *state) judged(e checks.Expression) checks.Expression {
	for i, s := range e.Steps {
		if s.Row == nil {
			s.Row, s.Unknown = &frameworks.CheckRow{Effect: "check"}, append(slices.Clone(s.Unknown), "effect")
			e.Steps = slices.Clone(e.Steps)
			e.Steps[i] = s
		}
		// Failure routing already treats an unnamed exception as an unknown
		// type. A disagreement only about that type leaves the check intact.
		if s.Row.Effect == "check" && s.Row.Failure == "throw" && s.Row.Throws == "" && slices.Equal(s.Unknown, []string{"throws"}) {
			e.Steps = slices.Clone(e.Steps)
			s.Unknown, e.Steps[i].Unknown = nil, nil
		}
		if normalized, ok := w.normalizePattern(s); ok {
			e.Steps = slices.Clone(e.Steps)
			s, e.Steps[i] = normalized, normalized
		}
		if missing := lacks(s); len(missing) > len(s.Unknown) {
			e.Steps = slices.Clone(e.Steps)
			e.Steps[i].Unknown = missing
		}
	}
	return e
}

// open says that a step does more than the lowering follows.
func open(s checks.Step) bool {
	return slices.ContainsFunc(s.Unknown, func(key string) bool { return !slices.Contains(stating, key) })
}

// opened records what a step may do that the lowering does not follow: check,
// leave, and put something in the place of a function.
func (r *reading) opened(s checks.Step, subject *graph.Value, operands []*graph.Value) *graph.Value {
	r.unsure = true
	if s.Row.Effect == "check" {
		c := r.newCheck(s.At, string(s.Kind))
		c.Fatal = failing(s.Row)
		r.states(c, s, subject, operands, false)
		r.record(c)
	}
	v := r.effect(s, subject, operands)
	c := call{walker: r.walker, at: s.At}
	v.Origin.Unknown, v.Origin.Total, v.Origin.Pure = true, false, false
	r.unknown(unknown{
		reason:   "a row says " + strings.Join(slices.Compact(slices.Sorted(slices.Values(s.Unknown))), ", ") + ", which is not followed",
		at:       s.At,
		extent:   graph.CallExtent,
		call:     v.Origin,
		reach:    c.reachable(v, append(slices.Clone(operands), subject)),
		mayCheck: true, mayExit: true, jumps: s.Row.Effect == "failure" && slices.Contains(s.Unknown, "failure"),
		replaces: !s.Row.ProcessState && slices.ContainsFunc(s.Unknown, func(key string) bool { return slices.Contains([]string{"replaces", "during", "ends"}, key) }),
	})
	return v
}
