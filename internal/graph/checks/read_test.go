package checks

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// tables holds one small framework for each form.
var tables = map[string]string{
	"call": `
framework: call
surfaces: [py, js]
bind: [{import: call}]
names:
  equal: {effect: check, kind: equal, subject: {argument: 1}, operands: [{expected: 0}, {tolerance: 2, type: real, unit: absolute}, {message: 2, type: text}]}
  cased: {effect: check, kind: equal, subject: {argument: 1}, operands: [{expected: 0}], options: [{at: {argument: 2}, is: [true], then: {compares: [ignores_case]}}]}
  raises: {effect: check, use: must_fail, subject: [block, {argument: 1, applied: true}], operands: [{failure: 0}], returns: failure}
  matching: {effect: check, use: must_fail, subject: {argument: 0, applied: true}, options: [{at: {argument: match}, not: [], then: {operands: [{expected: match}]}}]}
  options: {effect: check, kind: equal, subject: {argument: 1}, operands: [{expected: 0}], options: [{at: {argument: 2, member: fold}, is: [true], then: {compares: [ignores_case]}}]}
  with: {effect: check, kind: interaction, subject: none, operands: [{expected: {rest: 0}}, {expected: labeled}, {message: msg}]}
  both: {effect: check, kind: equal, combines: max, subject: {argument: 0}, operands: [{expected: 1}, {tolerance: 2}, {tolerance: 3}]}
  either: {effect: check, kind: equal, subject: {argument: 0}, operands: [{expected: 1}, {tolerance: 2}, {tolerance: 3}]}
  double: {effect: double, yields: double, members: same}
  strict: {effect: double, yields: double, options: [{at: {argument: 0}, is: [true], then: {others: expected}}]}
  rigid: {effect: double, yields: double}
  spy: {effect: double, replaces: {object: 0, member: 1}, during: until}
  expects: {effect: check, kind: interaction, evaluated: end, subject: receiver, operands: [{count: 0, group: counts}, {call: {link: method}, refers: declaration}], yields: expected}
  forbids: {effect: check, kind: interaction, evaluated: end, negates: next, subject: receiver, operands: [{count: 0, group: counts}, {call: {link: method}, refers: declaration}], yields: expected}
  mayforbid: {effect: check, kind: interaction, evaluated: end, subject: receiver, operands: [{call: {link: method}, refers: declaration}], options: [{at: {argument: 0}, is: [true], then: {negates: next}}], yields: expected}
  verify: {effect: check, kind: interaction, evaluated: end, subject: {argument: 0}, operands: [{call: {link: "*"}}, {count: {value: 1}}], yields: expected}
  must: {effect: check, subject: {argument: 0}, operands: [{matcher: 1, group: m}]}
  nearly: {effect: check, kind: equal, compares: [close], subject: {argument: 0}, operands: [{expected: 1}, {tolerance: 2, group: margins}]}
  awaits: {effect: check, kind: interaction, subject: {argument: 0}, operands: [{call: 1, others: expected}]}
  told: {effect: check, kind: interaction, subject: {argument: 0}, operands: [{call: 1, group: m}]}
  waits: {effect: check, kind: equal, subject: {argument: 0}, operands: [{expected: 1}, {limit: 2}]}
  differs: {effect: comparison, kind: equal, subject: {argument: 1}, operands: [{expected: 0}], returns: difference}
  named: {takes: {names: [first, second, delta]}, effect: check, kind: equal, subject: {argument: 1}, operands: [{expected: 0}, {tolerance: 2}]}
  that: [{takes: {types: [any, matcher]}, effect: check, subject: {argument: 0}, operands: [{matcher: 1, group: m}]}, {takes: {count: [2], types: [any, text]}, effect: check, kind: truthy, subject: {argument: 0}, operands: [{message: 1}]}]
  finds: {effect: check, kind: contains, subject: {argument: 1}, operands: [{expected: 0}], options: [{at: {argument: 0}, type: callable, then: {operands: [{predicate: 0}]}}]}
  compared: {effect: check, kind: unknown, subject: {argument: 1}, operands: [{expected: 0}], options: [{at: {argument: 2}, is: [{name: m.Mode.Fold}], then: {kind: equal, compares: [ignores_case]}}, {at: {argument: 2}, is: [{name: m.Mode.Exact}], then: {kind: equal}}]}
  unequal: {effect: check, kind: not_equal, subject: {argument: 1}, operands: [{expected: 0}]}
  same: {effect: check, kind: identity, subject: {argument: 1}, operands: [{expected: 0}]}
  which: [{takes: {types: [class]}, effect: check, kind: type, subject: none, operands: [{expected: 0}]}, {takes: {types: [pattern]}, effect: check, kind: pattern, subject: none, operands: [{expected: 0}]}, {takes: {types: [object]}, effect: check, kind: subset, subject: none, operands: [{expected: 0}]}]
  logged: {effect: check, kind: equal, subject: {argument: 1}, operands: [{expected: 0}, {message: stream}]}
  "true": [{takes: {count: [1]}, effect: check, kind: truthy, subject: {argument: 0}}, {takes: {count: [2]}, effect: check, kind: truthy, subject: {argument: 1}, operands: [{message: 0}]}]
`,
	"chain": `
framework: chain
surfaces: [py, js]
bind: [{import: chain}]
names:
  expect: {effect: step, subject: {argument: 0}, yields: expect, words: [to, be]}
  expect.soft: expect
`,
	"margins": `
framework: margins
surfaces: [py, js]
bind: [{import: margins}, {matcher: margins}]
names:
  inside: {effect: step, operands: [{tolerance: 0, unit: absolute, included: true}]}
  below: {effect: step, operands: [{tolerance: 0, unit: absolute, included: false}]}
`,
	"counts": `
framework: counts
surfaces: [py, js]
bind: [{import: counts}, {matcher: counts}]
names:
  exactly: {effect: step, operands: [{count: 0}]}
  least: {effect: step, operands: [{count: 0, counts: least}]}
  between: {effect: step, operands: [{count: 0, counts: least}, {count: 1, counts: most}]}
  never: {effect: step, operands: [{count: {value: 0}}]}
  odd: {effect: step}
`,
	"expected": `
framework: expected
surfaces: [py, js]
bind: [{chain: expected}]
names:
  method: {effect: step, operands: [{call: 0, refers: declaration}]}
  given: {effect: step, operands: [{arguments: {rest: 0}, group: m}]}
  strictly: {effect: step, operands: [{arguments: {rest: 0}, others: fail}]}
  known: {effect: step, operands: [{arguments: {rest: 0}, others: expected}]}
  times: {effect: step, operands: [{count: 0, group: counts}]}
  gives: {effect: step, sets: value, operands: [{result: 0}]}
  answers: {effect: step, sets: value, once: true, operands: [{result: 0}, {count: none, counts: unknown}]}
  repeats: {effect: step, sets: value, operands: [{result: 0}, {count: none, counts: unknown}]}
`,
	"nextonly": `
framework: nextonly
surfaces: [py, js]
bind: [{chain: expect}]
names:
  isnt: {effect: step, negates: next}
`,
	"forrest": `
framework: forrest
surfaces: [py, js]
bind: [{chain: expect}]
names:
  isnt: {effect: step, negates: rest}
`,
	"double": `
framework: double
surfaces: [py, js]
bind: [{chain: double}]
names:
  called: {effect: check, kind: interaction}
  awaits: {effect: check, kind: interaction, evaluated: end, operands: [{call: 0, refers: declaration}], yields: expected}
  gives: {effect: double, sets: value, settles: value, operands: [{result: 0}], yields: double}
  describes: {effect: double, operands: [{call: 0, group: m}], yields: double}
  marks: {effect: check, kind: interaction, evaluated: verified, operands: [{call: replaced}, {count: {value: 1}, counts: least}]}
  step: {effect: step, sets: value, settles: value, operands: [{result: 0}]}
`,
	"links": `
framework: links
surfaces: [py, js]
bind: [{chain: expect}]
names:
  equal: {effect: check, kind: equal, operands: [{expected: 0}]}
  near: {effect: check, kind: equal, operands: [{expected: 0}, {tolerance: {link: by}, unit: absolute}]}
  not: {effect: step, negates: next}
  never: {effect: step, negates: rest}
  and: {effect: step, subject: {argument: 0}}
  holds: {effect: check, kind: contains, negated: each, operands: [{expected: {rest: 0}}]}
  all: {effect: check, kind: equal, each: true, operands: [{expected: 0}]}
  below: {effect: check, kind: lt, operands: [{bound: 0}]}
  size: {effect: check, kind: lt, view: size, operands: [{bound: 0}]}
  count: {effect: step, view: size}
  every: {effect: step, each: true}
  also: {effect: step, joins: and}
  close: {effect: check, kind: equal, compares: [close], operands: [{expected: 0}]}
  throws: {effect: check, use: must_fail, settles: failure, operands: [{failure: 0}]}
  prefix: {effect: check, kind: prefix, operands: [{expected: 0}]}
  matches: {effect: check, operands: [{matcher: 0, group: m}]}
  mismatches: {effect: check, negates: next, operands: [{matcher: 0, group: m}]}
  has: {effect: check, kind: contains, operands: [{matcher: 0, group: m}, {expected: 0}]}
  allMatch: {effect: check, each: true, operands: [{matcher: 0, group: m}]}
  sized: {effect: check, view: size, operands: [{matcher: 0, group: m}]}
`,
	"asked": `
framework: asked
surfaces: [py, js]
bind: [{import: asked}, {matcher: asked, equality: true}]
names:
  near: {effect: check, kind: equal, compares: [close], operands: [{expected: 0}]}
`,
	"matchers": `
framework: matchers
surfaces: [py, js]
bind: [{import: m}, {matcher: m}]
names:
  eq: {effect: check, kind: equal, operands: [{expected: 0}]}
  is: {effect: check, kind: equal, operands: [{matcher: 0, group: m}, {expected: 0}]}
  not: {effect: check, negates: next, operands: [{matcher: 0, group: m}]}
  any: {effect: check, joins: or, operands: [{matcher: {rest: 0}, group: m}]}
  Not: {effect: step, negates: next, yields: more}
  Count: {effect: step, view: size, yields: more}
  Every: {effect: step, each: true, yields: more}
`,
	"more": `
framework: more
surfaces: [py, js]
bind: [{chain: more}]
names:
  Eq: {effect: check, kind: equal, operands: [{expected: 0}]}
`,
}

func load(t *testing.T) *frameworks.Set {
	t.Helper()
	dir := t.TempDir()
	for _, d := range []string{"checks", "lifecycle"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range tables {
		if err := os.WriteFile(filepath.Join(dir, "checks", name+".yaml"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	set, err := frameworks.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// fake resolves only what a test imports, by the first name of a path, and
// knows only the types of literals.
type fake struct{}

func (w fake) Identity(n syntax.Node) resolve.Identity {
	switch n.Kind() {
	case syntax.Call:
		return w.Identity(n.One(syntax.PartCallee))
	case syntax.Member:
		return w.Member(w.Identity(n.One(syntax.PartObject)), n)
	case syntax.Name:
		if slices.Contains([]string{"call", "chain", "m", "asked", "counts", "margins"}, n.Name()) {
			return resolve.Identity{Outcome: resolve.External, Module: n.Name()}
		}
		if n.Name() == "Shop" {
			return resolve.Identity{Outcome: resolve.Definite, Decl: shop}
		}
	}
	return resolve.Identity{}
}

func (fake) Member(of resolve.Identity, n syntax.Node) resolve.Identity {
	if of.Outcome == resolve.External {
		of.Members = append(slices.Clone(of.Members), n.One(syntax.PartName).Name())
	}
	return of
}

func (fake) Kinds(n syntax.Node) ([]string, []resolve.Assumption) {
	if n.Kind() == syntax.Collection {
		return []string{n.Attr(syntax.AttrForm)}, nil
	}
	if n.Kind() != syntax.Literal {
		return nil, nil
	}
	form := n.Literal().Form
	if form == "number" && n.Literal().Number == "integer" {
		form = "integer"
	} else if form == "number" {
		form = "float"
	}
	return []string{form}, nil
}

func (fake) Functions(syntax.Node) ([]syntax.Node, bool, []resolve.Assumption) {
	return nil, false, nil
}

func (fake) Constant(n syntax.Node) (resolve.Constant, bool) {
	return resolve.Constant{At: n, Literal: n.Literal()}, n.Kind() == syntax.Literal
}

func (fake) Type(syntax.Node) resolve.Identity { return resolve.Identity{} }

func (fake) Lineage(syntax.Node) ([]syntax.Node, []resolve.Base, []resolve.Assumption) {
	return nil, nil, nil
}

func (fake) Declares(syntax.Node) []syntax.Node { return nil }

// Spelling follows the macros of the file, as the resolver is to do.
func (w fake) Spelling(n syntax.Node) (string, bool) {
	if !n.Valid() || n.Kind() != syntax.Name {
		return "", false
	}
	root := n
	for root.Parent().Valid() {
		root = root.Parent()
	}
	var is []syntax.Node
	var find func(syntax.Node)
	find = func(at syntax.Node) {
		if at.Kind() == syntax.Name && at.Name() == n.Name() && at.Attr(syntax.AttrSpace) == "macro" && at.Parent().Kind() == syntax.Binding {
			is = append(is, at.Parent())
		}
		for _, c := range at.Children() {
			find(c)
		}
	}
	find(root)
	if len(is) == 0 {
		return n.Name(), true
	}
	if len(is) > 1 || is[0].Parent() != root {
		return "", false
	}
	return w.Spelling(is[0].One(syntax.PartValues))
}

type draft = *syntax.Draft

var shop syntax.Node // the declaration of a class

// on calls path, such as call.equal, with arguments.
func on(path string, arguments ...draft) draft {
	names := strings.Split(path, ".")
	callee := st.Name(names[0])
	for _, name := range names[1:] {
		callee = st.Dot(callee, name)
	}
	return st.Call(callee, arguments...)
}

func then(object draft, name string, arguments ...draft) draft {
	return st.Call(st.Dot(object, name), arguments...)
}

func text(s string) draft { return st.Lit("text", s) }
func num(s string) draft  { return st.Lit("number", s) }

func collection(items ...draft) draft {
	entries := make([]draft, len(items))
	for i, item := range items {
		entries[i] = st.N(syntax.Entry, st.P(syntax.PartValue, item))
	}
	return st.N(syntax.Collection, st.A(syntax.AttrForm, "list"), st.P(syntax.PartEntries, entries...))
}

func labeled(name string, v draft) draft {
	return st.N(syntax.Argument, st.A(syntax.AttrLabel, name), st.P(syntax.PartValue, v))
}

func spreading(v draft) draft {
	return st.N(syntax.Argument, st.A(syntax.AttrSpread, "list"), st.P(syntax.PartValue, v))
}

// said writes what a read expression checks. A check with a gap ends in ?.
func said(e Expression, ok bool) string {
	if !ok {
		return "nothing"
	}
	var out []string
	for _, s := range e.Steps {
		if s.Row.Effect == "check" {
			out = append(out, check(s))
		}
	}
	for range e.Gaps {
		out = append(out, "?")
	}
	return strings.Join(out, "; ")
}

func check(s Step) string {
	var b strings.Builder
	if s.Row.Evaluated == "verified" {
		b.WriteString("verified ")
	}
	if s.Negated {
		b.WriteString("not ")
	}
	b.WriteString(strings.TrimSpace(fmt.Sprintf("%s %s", s.Kind, s.Subject.Use)))
	states := s.Row
	if s.States != nil {
		states = s.States
	}
	if s.Subject.Use == "must_fail" && states.TypeMatch != "" {
		b.WriteString(" " + states.TypeMatch)
	}
	for _, c := range s.Compares {
		fmt.Fprintf(&b, " %s", c)
	}
	if s.Subject.View != states.View { // the row that says what is accepted does not
		b.WriteString(" " + s.Subject.View)
	}
	if s.Each != states.Each {
		b.WriteString(" each")
	}
	b.WriteString("(" + shown(s.Subject.Node))
	for _, o := range s.Subject.Others {
		b.WriteString(" other:" + shown(o))
	}
	if s.Subject.Called {
		b.WriteString(" called")
	}
	for _, a := range s.Subject.Applied {
		b.WriteString(" applied:" + shown(a))
	}
	for _, o := range s.Operands {
		v := o.Value.Text
		if o.Matcher != nil {
			v = "{" + said(*o.Matcher, true) + "}"
		} else if o.Node.Valid() {
			v = shown(o.Node)
		}
		role := string(o.Role)
		if o.Item {
			role = "item"
		}
		if o.Row.Counts != "" {
			role += " " + o.Row.Counts
		}
		if o.Role == frameworks.AsTolerance && o.Row.Included != nil {
			role += map[bool]string{true: " inside", false: " below"}[*o.Row.Included]
		}
		fmt.Fprintf(&b, " %s:%s", role, v)
	}
	if others := s.Others(); others != "" {
		b.WriteString(" others:" + others)
	}
	b.WriteString(")")
	if len(s.Gaps)+len(s.Unknown) > 0 {
		b.WriteString("?")
	}
	if slices.ContainsFunc(s.Assumed, func(a resolve.Assumption) bool { return a.Reason == NoMatcher || a.Reason == NoFunction }) {
		b.WriteString(" assumed")
	}
	return b.String()
}

func shown(n syntax.Node) string {
	switch {
	case !n.Valid():
		return "-"
	case n.Name() != "":
		return n.Name()
	case n.Kind() == syntax.Literal:
		return n.Literal().Value
	case n.Kind() == syntax.Type && n.One(syntax.PartName).Valid():
		return n.One(syntax.PartName).Name()
	}
	return string(n.Kind())
}

func TestRead(t *testing.T) {
	t.Parallel()
	set := load(t)
	shop = st.File(t, st.Surface(t, "py"), "shop", st.N(syntax.Class, st.A(syntax.AttrName, "Shop"))).Root().One(syntax.PartItems)
	x := func() draft { return st.Name("x") }
	expect := func() draft { return on("chain.expect", x()) }
	options := func(entries ...draft) draft {
		return on("call.options", num("3"), x(), st.N(syntax.Collection, st.A(syntax.AttrForm, "map"), st.P(syntax.PartEntries, entries...)))
	}
	entry := func(key, value draft) draft {
		return st.N(syntax.Entry, st.P(syntax.PartKey, key), st.P(syntax.PartValue, value))
	}
	yes := func() draft { return st.Lit("bool", "true") }
	more := func() draft {
		return st.N(syntax.Entry, st.A(syntax.AttrSpread, "map"), st.P(syntax.PartValue, st.Name("o")))
	}
	for name, c := range map[string]struct {
		source draft
		want   string
	}{
		"call":                            {on("call.equal", num("3"), x()), "equal(x expected:3)"},
		"operand by type":                 {on("call.equal", num("3"), x(), num("1")), "equal(x expected:3 tolerance:1)"},
		"another type at that place":      {on("call.equal", num("3"), x(), text("m")), "equal(x expected:3 message:m)"},
		"type not established":            {on("call.equal", num("3"), x(), st.Name("y")), "equal(x expected:3)?"},
		"argument the row does not know":  {on("call.equal", num("3"), x(), num("1"), num("9")), "equal(x expected:3 tolerance:1)?"},
		"label the row does not know":     {on("call.equal", num("3"), x(), labeled("strict", num("1"))), "equal(x expected:3)?"},
		"spread hides the arguments":      {on("call.equal", spreading(st.Name("xs"))), "equal(-)?"},
		"missing operand":                 {on("call.equal"), "equal(-)?"},
		"option":                          {on("call.cased", num("3"), x(), st.Lit("bool", "true")), "equal ignores_case(x expected:3)"},
		"option not taken":                {on("call.cased", num("3"), x(), st.Lit("bool", "false")), "equal(x expected:3)"},
		"option not known":                {on("call.cased", num("3"), x(), st.Name("flag")), "equal(x expected:3)?"},
		"alternative by count":            {on("call.true", x()), "truthy(x)"},
		"other alternative":               {on("call.true", text("m"), x()), "truthy(x message:m)"},
		"no alternative":                  {on("call.true", text("m"), x(), x()), "?"},
		"applied subject":                 {on("call.raises", st.Name("E"), st.Name("f"), num("1")), "must_fail(f applied:1 failure:E)"},
		"argument for both":               {on("call.matching", st.Name("f"), labeled("match", num("1"))), "must_fail(f applied:1 expected:1)?"},
		"stream":                          {st.N(syntax.OperatorNode, st.A(syntax.AttrOps, "shl"), st.P(syntax.PartOperands, on("call.logged", num("3"), x()), text("m"))), "equal(x expected:3 message:m)"},
		"name of the project":             {on("mine.equal", num("3"), x()), "nothing"},
		"use of what a check returns":     {then(on("call.raises", st.Name("E"), st.Name("f")), "message"), "nothing"},
		"chain":                           {then(expect(), "equal", num("3")), "equal(x expected:3)"},
		"argument the link does not know": {then(expect(), "equal", num("3"), num("4")), "equal(x expected:3)?"},
		"words":                           {then(st.Dot(st.Dot(expect(), "to"), "be"), "equal", num("3")), "equal(x expected:3)"},
		"two checks":                      {then(then(expect(), "equal", num("3")), "prefix", num("4")), "equal(x expected:3); prefix(x expected:4)"},
		"later link as operand":           {then(then(expect(), "near", num("3")), "by", num("1")), "equal(x expected:3 tolerance:1)"},
		"argument of the later link":      {then(then(expect(), "near", num("3")), "by", num("1"), num("2")), "equal(x expected:3 tolerance:1)?"},
		"negates the next":                {then(then(st.Dot(expect(), "not"), "equal", num("3")), "equal", num("4")), "not_equal(x expected:3); equal(x expected:4)"},
		"negates the rest":                {then(then(st.Dot(expect(), "never"), "equal", num("3")), "equal", num("4")), "not_equal(x expected:3); not_equal(x expected:4)"},
		"negates twice":                   {then(st.Dot(st.Dot(expect(), "not"), "not"), "equal", num("3")), "equal(x expected:3)"},
		"kind without an opposite":        {then(st.Dot(expect(), "not"), "prefix", num("3")), "not prefix(x expected:3)"},
		"negated tolerance":               {then(then(st.Dot(expect(), "not"), "near", num("3")), "by", num("1")), "not equal(x expected:3 tolerance:1)"},
		"new subject":                     {then(then(then(expect(), "equal", num("3")), "and", st.Name("y")), "equal", num("4")), "equal(x expected:3); equal(y expected:4)"},
		"link without a row":              {then(then(then(expect(), "equal", num("3")), "odd"), "equal", num("4")), "equal(x expected:3); ?"},
		"matcher":                         {then(expect(), "matches", on("m.eq", num("3"))), "equal(x expected:3)"},
		"argument the matcher ignores":    {then(expect(), "matches", on("m.eq", num("3"), num("4"))), "equal(x expected:3)?"},
		"negated by the link":             {then(expect(), "mismatches", on("m.eq", num("3"))), "not_equal(x expected:3)"},
		"negated by the matcher":          {then(expect(), "matches", on("m.not", on("m.eq", num("3")))), "not_equal(x expected:3)"},
		"negated by both":                 {then(expect(), "mismatches", on("m.not", on("m.eq", num("3")))), "equal(x expected:3)"},
		"matcher as a chain":              {then(expect(), "matches", then(st.Dot(st.Name("m"), "Not"), "Eq", num("3"))), "not_equal(x expected:3)"},
		"matcher or value: value":         {then(expect(), "matches", on("m.is", num("3"))), "equal(x expected:3)"},
		"matcher or value: matcher":       {then(expect(), "matches", on("m.is", on("m.not", on("m.eq", num("3"))))), "not_equal(x expected:3)"},
		"matcher or value: not known":     {then(expect(), "matches", on("m.is", st.Name("y"))), "equal(x expected:y) assumed"},
		"element by a matcher":            {then(expect(), "has", on("m.eq", num("3"))), "contains(x matcher:{equal(- expected:3)})"},
		"alternatives":                    {then(expect(), "matches", on("m.any", on("m.eq", num("3")), on("m.eq", num("4")))), "(x item:{equal(- expected:3)} item:{equal(- expected:4)})"},
		"operand that is no matcher":      {then(expect(), "matches", st.Name("y")), "(x)?"},
		"equality asks a matcher":         {on("call.equal", on("asked.near", num("3")), x()), "equal close(x expected:3)"},
		"inequality asks a matcher":       {on("call.unequal", on("asked.near", num("3")), x()), "not equal close(x expected:3)"},
		"equality asks the subject":       {on("call.equal", x(), on("asked.near", num("3"))), "equal close(x expected:3)"},
		"inequality asks the subject":     {on("call.unequal", x(), on("asked.near", num("3"))), "not equal close(x expected:3)"},
		"both sides ask":                  {on("call.equal", on("asked.near", num("3")), on("asked.near", num("4"))), "equal close(call expected:3)?"},
		"a part of the subject asks":      {on("call.equal", x(), collection(on("asked.near", num("3")))), "equal(collection expected:x)?"},
		"a part of the value asks":        {on("call.equal", collection(on("asked.near", num("3"))), x()), "equal(x expected:collection)?"},
		"matcher that is missing":         {on("call.must", x()), "(x)?"},
		"tolerance by a call":             {on("call.nearly", x(), num("3"), on("margins.inside", num("1"))), "equal close(x expected:3 tolerance inside:1)"},
		"tolerance by another call":       {on("call.nearly", x(), num("3"), on("margins.below", num("1"))), "equal close(x expected:3 tolerance below:1)"},
		"tolerance that is a number":      {on("call.nearly", x(), num("3"), num("1")), "equal close(x expected:3 tolerance:1)"},
		"tolerance of the project":        {on("call.nearly", x(), num("3"), on("margins.other", num("1"))), "equal close(x expected:3)?"},
		"may negate the next or all":      {then(st.Dot(expect(), "isnt"), "equal", num("3")), "equal(x expected:3)?"},
		"gap before the check":            {then(on("chain.expect", x(), num("9")), "equal", num("3")), "equal(x expected:3)?"},
		"identity asks none":              {on("call.same", on("asked.near", num("3")), x()), "identity(x expected:call)"},
		"equality asks no other matcher":  {on("call.equal", on("m.eq", num("3")), x()), "equal(x expected:call)"},
		"class":                           {on("call.which", st.Name("Shop")), "type(- expected:Shop)"},
		"pattern":                         {on("call.which", st.Lit("pattern", "a+")), "pattern(- expected:a+)"},
		"a type that no row takes":        {on("call.which", text("s")), "?"},
		"object":                          {on("call.which", st.N(syntax.Collection, st.A(syntax.AttrForm, "map"))), "subset(- expected:collection)"},
		"list is no object":               {on("call.which", st.N(syntax.Collection, st.A(syntax.AttrForm, "list"))), "?"},
		"neither is known":                {on("call.which", x()), "(- expected:x)?"},
		"not below may be NaN":            {then(st.Dot(expect(), "not"), "below", num("3")), "not lt(x bound:3)"},
		"text not below":                  {then(st.Dot(on("chain.expect", text("a")), "not"), "below", num("3")), "ge(a bound:3)"},
		"size not below":                  {then(st.Dot(expect(), "not"), "size", num("3")), "ge(x bound:3)"},
		"by names":                        {on("call.named", labeled("second", x()), labeled("first", num("3"))), "equal(x expected:3)"},
		"by names and positions":          {on("call.named", num("3"), x(), labeled("delta", num("1"))), "equal(x expected:3 tolerance:1)"},
		"a name before a position":        {on("call.named", labeled("first", num("3")), x()), "equal(x expected:3)"},
		"a name that is not listed":       {on("call.named", num("3"), x(), labeled("epsilon", num("1"))), "?"},
		"names after several arguments":   {on("call.named", spreading(st.Name("a")), labeled("delta", num("1"))), "equal(- tolerance:1)?"},
		"overload with a matcher":         {on("call.that", x(), on("m.eq", num("3"))), "equal(x expected:3)"},
		"overload with a part of one":     {on("call.that", x(), collection(on("m.eq", num("3")))), "(x)?"},
		"overload with a text":            {on("call.that", x(), text("why")), "truthy(x message:why)"},
		"overload with either":            {on("call.that", x(), st.Name("y")), "(x)?"},
		"option for a function":           {on("call.finds", lambda(num("1")), x()), "contains(x predicate:lambda)"},
		"option for no function":          {on("call.finds", num("3"), x()), "contains(x expected:3)"},
		"option for a value of no type":   {on("call.finds", st.Name("y"), x()), "contains(x expected:y) assumed"},
		"option by the name of a value":   {on("call.compared", num("3"), x(), st.Dot(st.Dot(st.Name("m"), "Mode"), "Fold")), "equal ignores_case(x expected:3)"},
		"option by the other name":        {on("call.compared", num("3"), x(), st.Dot(st.Dot(st.Name("m"), "Mode"), "Exact")), "equal(x expected:3)"},
		"option by no known name":         {on("call.compared", num("3"), x(), st.Name("mode")), "(x expected:3)?"},
		"view by a link":                  {then(st.Dot(expect(), "count"), "equal", num("3")), "equal size(x expected:3)"},
		"view up to a join":               {then(st.Dot(then(st.Dot(expect(), "count"), "equal", num("3")), "also"), "equal", num("4")), "equal size(x expected:3); equal(x expected:4)"},
		"view without a join":             {then(then(st.Dot(expect(), "count"), "equal", num("3")), "equal", num("4")), "equal size(x expected:3); equal size(x expected:4)"},
		"view of a view":                  {then(st.Dot(expect(), "count"), "size", num("3")), "lt(x bound:3)?"},
		"view of another subject":         {then(then(st.Dot(expect(), "count"), "and", st.Name("y")), "equal", num("4")), "equal(y expected:4)"},
		"view by a matcher":               {then(expect(), "matches", then(st.Dot(st.Name("m"), "Count"), "Eq", num("3"))), "equal size(x expected:3)"},
		"size by a matcher":               {then(expect(), "sized", on("m.eq", num("3"))), "equal size(x expected:3)"},
		"size of a view":                  {then(expect(), "sized", then(st.Dot(st.Name("m"), "Count"), "Eq", num("3"))), "equal size(x expected:3)?"},
		"each by the row":                 {then(expect(), "allMatch", on("m.not", on("m.eq", num("3")))), "not_equal each(x expected:3)"},
		"one is not, by the row":          {then(st.Dot(expect(), "not"), "allMatch", on("m.eq", num("3"))), "not equal each(x expected:3)"},
		"each by a link":                  {then(st.Dot(expect(), "every"), "equal", num("3")), "equal each(x expected:3)"},
		"each goes on after a join":       {then(st.Dot(then(st.Dot(expect(), "every"), "equal", num("3")), "also"), "equal", num("4")), "equal each(x expected:3); equal each(x expected:4)"},
		"each up to another subject":      {then(then(st.Dot(expect(), "every"), "and", st.Name("y")), "equal", num("4")), "equal(y expected:4)"},
		"each by a matcher":               {then(expect(), "matches", then(st.Dot(st.Name("m"), "Every"), "Eq", num("3"))), "equal each(x expected:3)"},
		"each is not":                     {then(st.Dot(st.Dot(expect(), "every"), "not"), "equal", num("3")), "not_equal each(x expected:3)"},
		"one is not":                      {then(st.Dot(st.Dot(expect(), "not"), "every"), "equal", num("3")), "not equal each(x expected:3)"},
		"one is":                          {then(st.Dot(st.Dot(st.Dot(expect(), "not"), "every"), "not"), "equal", num("3")), "not not_equal each(x expected:3)"},
		"one is close":                    {then(st.Dot(st.Dot(st.Dot(expect(), "not"), "every"), "not"), "close", num("3")), "not equal close each(x expected:3)?"},
		"one fails two checks":            {then(st.Dot(then(st.Dot(st.Dot(expect(), "not"), "every"), "equal", num("3")), "also"), "equal", num("4")), "not equal each(x expected:3)?; ?"},
		"none of several":                 {then(st.Dot(expect(), "not"), "holds", num("3"), num("4")), "excludes(x item:3 item:4)"},
		"all of several":                  {then(expect(), "holds", num("3"), num("4")), "contains(x item:3 item:4)"},
		"member":                          {options(entry(text("fold"), yes())), "equal ignores_case(x expected:3)"},
		"object without members":          {options(), "equal(x expected:3)"},
		"member the row does not know":    {options(entry(text("fold"), yes()), entry(text("trim"), yes())), "equal ignores_case(x expected:3)?"},
		"computed member":                 {options(entry(st.Name("k"), yes())), "equal(x expected:3)?"},
		"spread hides the member":         {options(entry(text("fold"), yes()), more()), "equal(x expected:3)?"},
		"object that is not written":      {on("call.options", num("3"), x(), st.Name("o")), "equal(x expected:3)?"},
		"no object":                       {on("call.options", num("3"), x()), "equal(x expected:3)"},
		"value from the matchers' module": {then(expect(), "matches", on("m.is", on("m.odd"))), "equal(x)?"},
		"value from another module":       {then(expect(), "matches", on("m.is", on("call.odd"))), "equal(x expected:call) assumed"},
		"operand that can be no value":    {then(expect(), "matches", on("call.odd")), "(x)?"},
		"time limit":                      {on("call.waits", x(), num("3"), num("5")), "equal(x expected:3 limit:5)"},
		"longer name":                     {then(on("chain.expect.soft", x()), "equal", num("3")), "equal(x expected:3)"},
		"longer name without a row":       {st.Dot(on("chain.expect", x()), "soft"), "?"},
		"labels that are left":            {on("call.with", num("3"), labeled("a", num("4")), labeled("msg", text("m"))), "interaction(- item:3 message:m item:4)"},
		"spread of labels":                {on("call.with", num("3"), st.N(syntax.Argument, st.A(syntax.AttrSpread, "map"), st.P(syntax.PartValue, st.Name("k")))), "interaction(- item:3)?"},
		"two tolerances":                  {on("call.both", x(), num("3"), num("1"), num("2")), "equal(x expected:3 tolerance:1 tolerance:2)"},
		"two tolerances, not said how":    {on("call.either", x(), num("3"), num("1"), num("2")), "equal(x expected:3 tolerance:1 tolerance:2)?"},
		"not each":                        {then(st.Dot(expect(), "not"), "all", num("3")), "not equal(x expected:3)"},
		"member of a double":              {then(st.Dot(on("call.double"), "save"), "called"), "interaction(member)"},
		"member that is no double":        {then(st.Dot(on("call.rigid"), "save"), "called"), "?"},
		"a matcher alone":                 {on("m.eq", num("3")), "nothing"},
	} {
		// The same source means the same on each surface that has the tables.
		for _, surface := range []string{"py", "js"} {
			tree := st.File(t, st.Surface(t, surface), "x", c.source)
			r := &reader{names: fake{}, set: set, surface: surface, known: func(syntax.Node) (Held, bool) { return Held{}, false }}
			if got := said(r.read(tree.Root().One(syntax.PartItems), set.Row)); got != c.want {
				t.Errorf("%s, %s:\ngot  %s\nwant %s", surface, name, got, c.want)
			}
		}
	}
}

func TestReadUsesWhatTheCallerKnows(t *testing.T) {
	t.Parallel()
	set := load(t)
	for name, c := range map[string]struct {
		module string
		want   string
	}{
		"a value that has the row": {"call", "equal(x expected:3)"},
		"a value that has none":    {"other", "nothing"},
	} {
		tree := st.File(t, st.Surface(t, "py"), "x", on("t.equal", num("3"), st.Name("x")))
		known := func(n syntax.Node) (Held, bool) {
			return Held{Identity: resolve.Identity{Outcome: resolve.External, Module: c.module}}, n.Name() == "t"
		}
		r := &reader{names: fake{}, set: set, surface: "py", known: known}
		if got := said(r.read(tree.Root().One(syntax.PartItems), set.Row)); got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}
}

// A chain that a variable holds goes on where it was left.
func TestReadContinuesAChain(t *testing.T) {
	t.Parallel()
	set := load(t)
	expect := func() draft { return on("chain.expect", st.Name("x")) }
	nobody := func(syntax.Node) (Held, bool) { return Held{}, false }
	for name, c := range map[string]struct {
		held, use draft
		want      string
	}{
		"a check":            {expect(), then(st.Name("e"), "equal", num("3")), "equal(e expected:3)"},
		"negated before":     {st.Dot(expect(), "not"), then(then(st.Name("e"), "equal", num("3")), "equal", num("4")), "not_equal(e expected:3); equal(e expected:4)"},
		"words":              {expect(), then(st.Dot(st.Name("e"), "to"), "equal", num("3")), "equal(e expected:3)"},
		"link without a row": {expect(), then(st.Name("e"), "odd"), "?"},
		"no chain":           {on("call.equal", num("3"), st.Name("x")), then(st.Name("e"), "equal", num("3")), "nothing"},
		"another variable":   {expect(), then(st.Name("f"), "equal", num("3")), "nothing"},
	} {
		tree := st.File(t, st.Surface(t, "py"), "x", st.Block(c.held, c.use))
		both := tree.Root().One(syntax.PartItems).All(syntax.PartItems)
		r := &reader{names: fake{}, set: set, surface: "py", known: nobody}
		first, _ := r.read(both[0], set.Row)
		r.known = func(n syntax.Node) (Held, bool) { return Held{Chain: first.Value.Chain}, n.Name() == "e" }
		if got := said(r.read(both[1], set.Row)); got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}
}

func TestMatcherFromElsewhere(t *testing.T) {
	t.Parallel()
	set := load(t)
	source := st.Block(on("m.eq", num("3")), text("a"), then(on("chain.expect", st.Name("x")), "matches", on("m.is", st.Name("y"))))
	items := st.File(t, st.Surface(t, "js"), "x", source).Root().One(syntax.PartItems).All(syntax.PartItems)
	for want, from := range map[string]syntax.Node{
		"equal(x expected:3)":         items[0],
		"equal(x expected:y)":         items[1],
		"equal(x expected:y) assumed": {},
	} {
		in := Context{Program: fake{}, Set: set, Known: func(n syntax.Node) (Held, bool) { return Held{From: from}, n.Name() == "y" }}
		if got := said(Read(in, items[2])); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

// What a constant or a variable holds is part of a value too.
func TestMatcherInsideFromElsewhere(t *testing.T) {
	t.Parallel()
	set := load(t)
	source := st.Block(on("m.eq", num("3")), text("a"), then(on("chain.expect", st.Name("x")), "has", collection(st.Name("y"))))
	items := st.File(t, st.Surface(t, "js"), "x", source).Root().One(syntax.PartItems).All(syntax.PartItems)
	for want, from := range map[string]syntax.Node{"contains(x)?": items[0], "contains(x expected:collection)": items[1]} {
		in := Context{Program: fake{}, Set: set, Known: func(n syntax.Node) (Held, bool) { return Held{From: from}, n.Name() == "y" }}
		if got := said(Read(in, items[2])); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestResult(t *testing.T) {
	t.Parallel()
	in := Context{Program: fake{}, Set: load(t)}
	for _, name := range []string{"gives", "step"} {
		one := st.File(t, st.Surface(t, "js"), "x", then(on("call.double"), name, num("3"))).Root().One(syntax.PartItems)
		e, ok := Read(in, one)
		if !ok || len(e.Steps) != 2 || len(e.Steps[1].Operands) != 1 || e.Steps[1].Operands[0].Role != frameworks.AsResult || len(e.Steps[1].Gaps) > 0 {
			t.Fatalf("got %+v", e)
		}
		if e.Steps[1].Row.Settles != "value" || e.Value.Chain.Settles != "" {
			t.Errorf("%s: the promise is what the double gives, and not the double", name)
		}
	}
}

func TestExpectedCall(t *testing.T) {
	t.Parallel()
	in := Context{Program: fake{}, Set: load(t)}
	expects := func(links ...draft) draft { return on("call.expects", on("counts.exactly", num("2"))) }
	verify := func() draft { return then(on("call.verify", st.Name("d")), "save", num("3")) }
	for name, c := range map[string]struct {
		source draft
		want   string
		sets   int
		gap    bool
	}{
		"arguments and results":     {then(then(then(expects(), "method", text("save")), "given", num("3")), "gives", num("7")), "count:2 call:save item:3", 1, false},
		"argument by a matcher":     {then(then(expects(), "method", text("save")), "given", on("m.eq", num("4"))), "count:2 call:save item:{equal(- expected:4)}", 0, false},
		"in another order":          {then(then(expects(), "given", num("3")), "method", text("save")), "count:2 item:3 call:save", 0, false},
		"two results":               {then(then(then(expects(), "method", text("save")), "gives", num("7")), "gives", num("8")), "count:2 call:save", 2, false},
		"no call":                   {then(expects(), "given", num("3")), "count:2 item:3", 0, true},
		"name that is not constant": {then(expects(), "method", st.Name("n")), "count:2 call:n", 0, true},
		"link without a row":        {then(then(expects(), "method", text("save")), "later"), "count:2 call:save", 0, true},
		"the usual number":          {verify(), "call:call count:1", 0, false},
		"another number":            {then(verify(), "times", num("3")), "call:call count:3", 0, false},
		"one result":                {then(verify(), "answers", num("7")), "call:call count:1", 1, false},
		"results of two calls":      {then(then(verify(), "answers", num("7")), "answers", num("8")), "call:call count unknown:", 2, false},
		"results of three calls":    {then(then(then(verify(), "answers", num("7")), "answers", num("8")), "answers", num("9")), "call:call count unknown:", 3, false},
		"a result for all calls":    {then(verify(), "repeats", num("7")), "call:call count unknown:", 1, false},
		"one, then all":             {then(then(verify(), "answers", num("7")), "repeats", num("8")), "call:call count unknown:", 2, false},
		"a number and all":          {then(then(verify(), "times", num("3")), "repeats", num("7")), "call:call count:3", 1, false},
		"a number and two results":  {then(then(then(verify(), "times", num("2")), "answers", num("7")), "answers", num("8")), "call:call count:2", 2, false},
		"a number before a result":  {then(then(verify(), "times", num("3")), "answers", num("7")), "call:call count:3", 1, false},
		"a number after a result":   {then(then(verify(), "answers", num("7")), "times", num("3")), "call:call count:3", 1, false},
		"at least":                  {then(verify(), "times", on("counts.least", num("3"))), "call:call count least:3", 0, false},
		"a range":                   {then(verify(), "times", on("counts.between", num("1"), num("3"))), "call:call count least:1 count most:3", 0, false},
		"never":                     {then(verify(), "times", on("counts.never")), "call:call count:0", 0, false},
		"never and once":            {then(then(verify(), "times", on("counts.never")), "times", num("1")), "call:call count:0 count:1", 0, true},
		"a number of the project":   {then(verify(), "times", st.Name("n")), "call:call count:1", 0, true},
		"a number without a row":    {then(verify(), "times", on("counts.other")), "call:call count:1", 0, true},
		"a row without a number":    {then(verify(), "times", on("counts.odd")), "call:call count:1", 0, true},
		"a longer number":           {then(verify(), "times", on("counts.exactly", num("1"), num("2"))), "call:call count:1", 0, true},
		"two numbers":               {then(then(verify(), "times", num("3")), "times", num("4")), "call:call count:3 count:4", 0, true},
	} {
		one := st.File(t, st.Surface(t, "js"), "x", c.source).Root().One(syntax.PartItems)
		e, ok := Read(in, one)
		if !ok || len(e.Steps) != 1 {
			t.Errorf("%s: got %+v", name, e)
			continue
		}
		s := e.Steps[0]
		got := strings.TrimRight(strings.SplitN(strings.TrimPrefix(check(s), "interaction("), " ", 2)[1], ")?")
		if got != c.want || len(s.Sets) != c.sets || (len(s.Gaps)+len(e.Gaps) > 0) != c.gap || s.Row.Evaluated != "end" {
			t.Errorf("%s: got %s, %d results, gaps %v %v", name, got, len(s.Sets), s.Gaps, e.Gaps)
		}
	}
}

// TestOtherArguments asks what a call with other arguments does to a check.
func TestOtherArguments(t *testing.T) {
	t.Parallel()
	in := Context{Program: fake{}, Set: load(t)}
	for _, c := range []struct{ check, count, link, want string }{
		{"expects", "2", "given", ""},
		{"expects", "2", "known", "expected"},
		{"expects", "2", "strictly", "fail"},
		{"expects", "0", "known", "expected"},
		{"expects", "0", "strictly", "fail"},
		{"forbids", "1", "known", ""},
		{"forbids", "1", "strictly", "fail"},
	} {
		source := then(then(on("call."+c.check, on("counts.exactly", num(c.count))), "method", text("save")), c.link, num("3"))
		e, ok := Read(in, st.File(t, st.Surface(t, "js"), "x", source).Root().One(syntax.PartItems))
		if !ok || len(e.Steps) != 1 || len(e.Steps[0].Gaps) > 0 || e.Steps[0].Negated != (c.check == "forbids") {
			t.Errorf("%+v: got %+v", c, e)
			continue
		}
		if got := e.Steps[0].Others(); got != c.want {
			t.Errorf("%+v: got %q", c, got)
		}
	}
}

// TestOthersOfADouble asks what a double says of the calls that nothing expects.
func TestOthersOfADouble(t *testing.T) {
	t.Parallel()
	strict := func(flag draft) draft { return on("call.strict", flag) }
	yes, no := func() draft { return st.Lit("bool", "true") }, func() draft { return st.Lit("bool", "false") }
	for name, c := range map[string]struct {
		source draft
		want   string
		open   bool
	}{
		"strict":              {then(strict(yes()), "awaits", text("save")), "expected", false},
		"goes first":          {then(then(strict(yes()), "awaits", text("save")), "strictly", num("3")), "expected", false},
		"loose":               {then(strict(no()), "awaits", text("save")), "", false},
		"loose, link says it": {then(then(strict(no()), "awaits", text("save")), "strictly", num("3")), "fail", false},
		"open":                {then(strict(st.Name("x")), "awaits", text("save")), "", true},
		"open, calls made":    {then(strict(st.Name("x")), "called"), "", false},
	} {
		e, ok := Read(Context{Program: fake{}, Set: load(t)}, st.File(t, st.Surface(t, "js"), "x", c.source).Root().One(syntax.PartItems))
		s := e.Steps[len(e.Steps)-1]
		if !ok || s.Row.Effect != "check" || s.Others() != c.want || len(s.Gaps)+len(s.Unknown) > 0 != c.open {
			t.Errorf("%s: got %q of %+v", name, s.Others(), s)
		}
	}
}

// TestOpenNegation holds that a check is unknown if it may be negated, whatever
// other arguments do.
func TestOpenNegation(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		flag draft
		open bool
	}{
		"open":  {st.Name("x"), true},
		"known": {st.Lit("bool", "false"), false},
	} {
		source := then(then(on("call.mayforbid", c.flag), "method", text("save")), "known", num("3"))
		e, ok := Read(Context{Program: fake{}, Set: load(t)}, st.File(t, st.Surface(t, "js"), "x", source).Root().One(syntax.PartItems))
		if !ok || len(e.Steps) != 1 || e.Steps[0].Others() != "expected" || len(e.Steps[0].Gaps)+len(e.Steps[0].Unknown) > 0 != c.open {
			t.Errorf("%s: got %+v", name, e)
		}
	}
}

func TestOtherArgumentsThanInACall(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{"awaits": "expected", "told": ""} {
		source := on("call."+name, st.Name("d"), then(st.Name("d"), "save", num("3")))
		e, ok := Read(Context{Program: fake{}, Set: load(t)}, st.File(t, st.Surface(t, "js"), "x", source).Root().One(syntax.PartItems))
		if !ok || len(e.Steps) != 1 || e.Steps[0].Others() != want {
			t.Errorf("%s: got %+v", name, e)
		}
	}
}

func TestMatcherAmongArguments(t *testing.T) {
	t.Parallel()
	in := Context{Program: fake{}, Set: load(t)}
	d := func() draft { return st.Name("d") }
	save := func(arguments ...draft) draft { return then(d(), "save", arguments...) }
	for name, c := range map[string]struct {
		source  draft
		want    string // of each argument: a matcher, a value or an assumed one
		unknown bool
	}{
		"value":               {on("call.told", d(), save(num("3"))), "3", false},
		"matcher":             {on("call.told", d(), save(num("3"), on("m.eq", num("4")))), "3 {equal(- expected:4)}", false},
		"language's equality": {on("call.told", d(), save(on("asked.near", num("4")))), "{equal close(- expected:4)}", false},
		"matcher inside":      {on("call.told", d(), save(collection(on("m.eq", num("4"))))), "collection", true},
		"name":                {on("call.told", d(), save(st.Name("y"))), "y assumed", false},
		"inside a function":   {on("call.told", d(), lambda(save(on("m.eq", num("4"))))), "{equal(- expected:4)}", false},
		"spread":              {on("call.told", d(), save(num("3"), spreading(st.Name("ys")))), "3", true},
		"property":            {on("call.told", d(), st.Dot(d(), "name")), "", false},
		"no call":             {on("call.told", d(), num("3")), "", true},
		"two calls":           {on("call.told", d(), st.N(syntax.Lambda, st.P(syntax.PartBody, st.Block(save(num("3")), save(num("4")))))), "", true},
		"row of its own":      {on("call.told", d(), on("call.told", d(), save())), "", true},
		"name for the call":   {on("call.told", d(), st.Name("e")), "", true}, // it can hold the function
	} {
		e, ok := Read(in, st.File(t, st.Surface(t, "js"), "x", c.source).Root().One(syntax.PartItems))
		if !ok || len(e.Steps) != 1 || len(e.Steps[0].Operands) != 1 {
			t.Errorf("%s: got %+v", name, e)
			continue
		}
		s := e.Steps[0]
		var got []string
		for _, a := range s.Operands[0].Arguments {
			v := shown(a.Node)
			if a.Matcher != nil {
				v = "{" + said(*a.Matcher, true) + "}"
			}
			if slices.ContainsFunc(s.Assumed, func(by resolve.Assumption) bool { return by.At == a.Node }) {
				v += " assumed"
			}
			got = append(got, v)
		}
		if strings.Join(got, " ") != c.want || (len(s.Gaps) > 0) != c.unknown {
			t.Errorf("%s: got %v, gaps %v", name, got, s.Gaps)
		}
	}
}

func lambda(result draft) draft {
	return st.N(syntax.Lambda, st.P(syntax.PartBody, st.Block(result)))
}

func TestReplaces(t *testing.T) {
	t.Parallel()
	in := Context{Program: fake{}, Set: load(t)}
	one := st.File(t, st.Surface(t, "js"), "x", on("call.spy", st.Name("o"), text("save"))).Root().One(syntax.PartItems)
	e, ok := Read(in, one)
	if r := e.Steps[0].Replaces; !ok || shown(r.Object) != "o" || shown(r.Member) != "save" || r.Path.Valid() || len(e.Steps[0].Gaps) > 0 {
		t.Errorf("got %+v", e.Steps[0])
	}
}

// TestCheckOfADescribedCall marks a call for a later check, as in Setup(x => x.Save(3)).Verifiable().
func TestCheckOfADescribedCall(t *testing.T) {
	t.Parallel()
	described := func(result draft) draft { return then(on("call.double"), "describes", lambda(result)) }
	for name, c := range map[string]struct {
		source draft
		args   int
		open   bool
	}{
		"call":              {then(described(st.Call(st.Dot(st.Name("o"), "save"), num("3"))), "marks"), 1, false},
		"behind its result": {then(then(described(st.Call(st.Dot(st.Name("o"), "save"), num("3"))), "step", num("4")), "marks"), 1, false},
		"nothing described": {then(on("call.double"), "marks"), 0, true},
	} {
		e, ok := Read(Context{Program: fake{}, Set: load(t)}, st.File(t, st.Surface(t, "js"), "x", c.source).Root().One(syntax.PartItems))
		s, args, calls := e.Steps[len(e.Steps)-1], 0, 0
		for _, o := range s.Operands {
			if o.Role == frameworks.AsCall {
				args, calls = len(o.Arguments), calls+1
			}
		}
		if !ok || s.Row.Effect != "check" || calls != min(1, c.args) || args != c.args || (len(s.Gaps)+len(s.Unknown) > 0) != c.open {
			t.Errorf("%s: got %+v", name, s)
		}
	}
}

func TestComparison(t *testing.T) {
	t.Parallel()
	in := Context{Program: fake{}, Set: load(t)}
	one := st.File(t, st.Surface(t, "py"), "x", on("call.differs", num("3"), st.Name("x"))).Root().One(syntax.PartItems)
	e, ok := Read(in, one)
	if !ok || len(e.Steps) != 1 || check(e.Steps[0]) != "equal(x expected:3)" || e.Value.Is != "difference" {
		t.Errorf("got %+v", e)
	}
	if nodes, open := At(in, one, nil, frameworks.Source{From: "argument", Position: 1}); open || len(nodes) != 1 || shown(nodes[0]) != "x" {
		t.Errorf("got %v, %v", nodes, open)
	}
	if f, _ := Facts(in, one); f.Count != 2 || f.Type(0) != "real" || f.Type(1) != "" {
		t.Errorf("got %d arguments of types %q and %q", f.Count, f.Type(0), f.Type(1))
	}
}

func TestBlockSubject(t *testing.T) {
	t.Parallel()
	set := load(t)
	call := on("call.raises", st.Name("E"))
	tree := st.File(t, st.Surface(t, "py"), "x", st.N(syntax.Resource, st.P(syntax.PartItems, call), st.P(syntax.PartBody, st.Block(st.Name("f")))))
	e, ok := Read(Context{Program: resolve.New([]*syntax.Tree{tree}, nil, set, nil), Set: set}, tree.Root().One(syntax.PartItems).One(syntax.PartItems))
	if ok {
		t.Fatalf("an unresolved name has no row, got %+v", e)
	}
	r := &reader{names: fake{}, set: set, surface: "py", known: func(syntax.Node) (Held, bool) { return Held{}, false }}
	if got := said(r.read(tree.Root().One(syntax.PartItems).One(syntax.PartItems), set.Row)); got != "must_fail(block failure:E)" {
		t.Errorf("got %s", got)
	}
}

// TestUnittestRows reads calls by the rows that come with thinmint.
