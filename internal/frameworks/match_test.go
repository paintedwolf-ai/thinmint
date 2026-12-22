package frameworks

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func set(t *testing.T, checks, lifecycle string) *Set {
	t.Helper()
	s, err := load(tables(map[string]string{"checks/a.yaml": checks, "lifecycle/a.yaml": lifecycle}), ".")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func external(module string, members ...string) resolve.Identity {
	return resolve.Identity{Outcome: resolve.External, Module: module, Members: members}
}

func TestRowFollowsTheBinding(t *testing.T) {
	t.Parallel()
	s := set(t,
		"framework: a\nsurfaces: [py, rs]\nbind: [{import: pytest}, {provided: a.T}]\nnames:\n  mark.skip: {effect: skip}\n",
		"framework: a\nsurfaces: [py]\nbind: [{ambient: true}]\nnames:\n  setUp: {registers: hook, by: convention, when: before, convention: {kind: function}}\n  it: {registers: test, by: call}\n")
	for name, c := range map[string]struct {
		surface string
		id      resolve.Identity
		want    bool
	}{
		"module and members":      {"py", external("pytest", "mark", "skip"), true},
		"split at another place":  {"py", external("pytest.mark", "skip"), true},
		"another separator":       {"rs", external("pytest::mark", "skip"), true},
		"member of a provided":    {"py", external("a.T", "mark", "skip"), true},
		"another module":          {"py", external("mypytest", "mark", "skip"), false},
		"a longer name":           {"py", external("pytest", "mark", "skip", "x"), false},
		"another surface":         {"go", external("pytest", "mark", "skip"), false},
		"supplied by the runner":  {"py", external("", "it"), true},
		"the same from a module":  {"py", external("m", "it"), false},
		"name of a convention":    {"py", external("", "setUp"), false},
		"declared in the project": {"py", resolve.Identity{Outcome: resolve.Definite, Members: []string{"it"}}, false},
		"not known":               {"py", resolve.Identity{Outcome: resolve.Unknown, Members: []string{"it"}}, false},
	} {
		if _, ok := s.Row(c.surface, c.id); ok != c.want {
			t.Errorf("%s: got %v", name, ok)
		}
	}
	if s.Ambient("py", "setUp") {
		t.Error("a convention is not a name that code can use")
	}
	if r := s.Registrations("py"); len(r) != 1 || r[0].From[0].Name != "setUp" || r[0].From[0].Framework != "a" {
		t.Errorf("got %+v", r)
	}
}

func TestLinksAndMatchers(t *testing.T) {
	t.Parallel()
	link := set(t, "framework: a\nsurfaces: [js]\nbind: [{chain: expect}]\nnames:\n  toBe: {effect: check, kind: identity}\n  (): {effect: step}\n", "")
	for name, want := range map[string]bool{"toBe": true, "()": true, "toEqual": false} {
		if _, ok := link.Link("js", "expect", name); ok != want {
			t.Errorf("%s: got %v", name, ok)
		}
	}
	if _, ok := link.Link("js", "other", "toBe"); ok {
		t.Error("a link belongs to its chain")
	}
	matcher := set(t, "framework: a\nsurfaces: [go]\nbind: [{import: org.M}, {matcher: hamcrest}]\nnames:\n  is: {effect: check, kind: equal}\n", "")
	if _, ok := matcher.Matcher("go", "hamcrest", external("org.M", "is")); !ok {
		t.Error("the matcher is in its group")
	}
	if _, ok := matcher.Matcher("go", "mockito", external("org.M", "is")); ok {
		t.Error("the matcher is not in another group")
	}
	if _, ok := matcher.Row("go", external("org.M", "is")); ok {
		t.Error("a matcher alone checks nothing")
	}
}

// Any object can stand where a value is compared. A table says which of them
// decide the comparison themselves.
func TestMatchersInEquality(t *testing.T) {
	t.Parallel()
	const table = "framework: a\nsurfaces: [py]\nbind: [{import: mock}, {matcher: any, equality: true}]\nnames:\n  ANY: {effect: check, kind: present}\n"
	id := external("mock", "ANY")
	if _, group, ok := set(t, table, "").Equal("py", id); !ok || group != "any" {
		t.Errorf("got %q, %v", group, ok)
	}
	if _, _, ok := set(t, strings.Replace(table, ", equality: true", "", 1), "").Equal("py", id); ok {
		t.Error("the group does not say that it takes part")
	}
}

func TestThrownType(t *testing.T) {
	t.Parallel()
	s := set(t, `framework: a
surfaces: [py]
bind: [{import: m}]
throws: m.Failed
names:
  eq: {effect: check, kind: equal, failure: throw}
  own: {effect: check, kind: equal, failure: throw, throws: m.Other}
  soft: {effect: check, kind: equal, failure: record}
`, "")
	for name, want := range map[string]string{"eq": "m.Failed", "own": "m.Other", "soft": ""} {
		m, _ := s.Row("py", external("m", name))
		if r, _ := m.Check(Call{}); r.Throws != want {
			t.Errorf("%s: got %q", name, r.Throws)
		}
	}
}

func TestOptions(t *testing.T) {
	t.Parallel()
	s := set(t, "", `framework: a
surfaces: [py]
bind: [{import: m}]
names:
  fixture:
    registers: hook
    by: call
    when: before
    each: test
    options:
    - {at: {argument: autouse}, is: [true], then: {when: around}}
    - {at: [{argument: 0}, {argument: scope}], is: [module], then: {each: scope}}
    - {at: {argument: legacy}, then: {each: test, when: after}}
`)
	m, _ := s.Row("py", external("m", "fixture"))
	is := func(text string) Value { return Value{Present: true, Known: true, Text: text} }
	for name, c := range map[string]struct {
		values     map[string]Value
		when, each string
		unknown    string
	}{
		"nothing given":           {nil, "before", "test", ""},
		"selected":                {map[string]Value{"autouse": is("true")}, "around", "test", ""},
		"another value":           {map[string]Value{"autouse": is("false")}, "before", "test", ""},
		"two that differ in keys": {map[string]Value{"autouse": is("true"), "scope": is("module")}, "around", "scope", ""},
		"not constant":            {map[string]Value{"scope": {Present: true}}, "before", "", "each"},
		"present is enough":       {map[string]Value{"legacy": {Present: true}}, "after", "test", ""},
		"perhaps present":         {map[string]Value{"legacy": {}}, "", "test", "when"},
		"two that disagree":       {map[string]Value{"autouse": is("true"), "legacy": is("1")}, "", "test", "when"},
	} {
		r, unknown := m.Lifecycle(Call{Count: len(c.values), Value: func(at Source) Value {
			if v, ok := c.values[at.Label]; ok {
				return v
			}
			return Value{Known: true}
		}})
		if r.When != c.when || r.Each != c.each || strings.Join(unknown, " ") != c.unknown {
			t.Errorf("%s: got when=%q each=%q unknown %v", name, r.When, r.Each, unknown)
		}
	}
	if r, unknown := m.Lifecycle(Call{}); r.When != "before" || unknown != nil {
		t.Errorf("without a call: got %+v, unknown %v", r, unknown)
	}
}

func TestAlternatives(t *testing.T) {
	t.Parallel()
	s := set(t, `framework: a
surfaces: [go]
bind: [{import: m}]
names:
  equals:
  - {takes: {count: [2]}, effect: check, kind: equal, failure: throw, operands: [{expected: 0}]}
  - {takes: {count: [3], types: [text]}, effect: check, kind: equal, failure: throw, operands: [{expected: 1}]}
  - {takes: {count: [3], types: [real, real, real]}, effect: check, kind: identity, failure: throw, operands: [{expected: 0}]}
`, "")
	m, _ := s.Row("go", external("m", "equals"))
	types := func(list ...ArgumentType) func(int) ArgumentType {
		return func(i int) ArgumentType {
			if i < len(list) {
				return list[i]
			}
			return ""
		}
	}
	for name, c := range map[string]struct {
		call    Call
		kind    Kind
		unknown []string
	}{
		"by count":             {Call{Count: 2}, Equal, nil},
		"by type":              {Call{Count: 3, Type: types("text")}, Equal, nil},
		"by other types":       {Call{Count: 3, Type: types("real", "real", "real")}, Identity, nil},
		"types not known":      {Call{Count: 3}, "", []string{"kind", "operands"}},
		"count not known":      {Call{Count: -1, Type: types("text")}, Equal, []string{"operands"}},
		"only one, and it may": {Call{Count: 3, Type: types("", "text")}, "", []string{"effect", "kind", "operands", "failure"}},
		"nothing that fits":    {Call{Count: 5}, "none", nil},
	} {
		r, unknown := m.Check(c.call)
		if r == nil {
			r = &CheckRow{Kind: "none"}
		} else if r.Failure != "throw" && !slices.Contains(unknown, "failure") {
			t.Errorf("%s: lost what the alternatives share", name)
		}
		if r.Kind != c.kind || !slices.Equal(unknown, c.unknown) {
			t.Errorf("%s: got %q, unknown %v", name, r.Kind, unknown)
		}
	}
}
