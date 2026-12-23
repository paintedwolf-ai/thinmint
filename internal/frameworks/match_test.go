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
		"framework: a\nsurfaces: [py, rs]\nbind: [{import: pytest}, {provided: a.T}]\nnames:\n  mark.skip: {effect: skip, failure: end_test}\n",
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
    - {at: {argument: legacy}, not: [], then: {each: test, when: after}}
`)
	m, _ := s.Row("py", external("m", "fixture"))
	is := func(form, text string) Value {
		return Value{Present: true, Known: true, Constant: Constant{form, text}}
	}
	for name, c := range map[string]struct {
		values     map[string]Value
		when, each string
		unknown    string
	}{
		"nothing given":            {nil, "before", "test", ""},
		"selected":                 {map[string]Value{"autouse": is("bool", "true")}, "around", "test", ""},
		"another value":            {map[string]Value{"autouse": is("bool", "false")}, "before", "test", ""},
		"two that differ in keys":  {map[string]Value{"autouse": is("bool", "true"), "scope": is("text", "module")}, "around", "scope", ""},
		"text of the same letters": {map[string]Value{"autouse": is("text", "true")}, "before", "test", ""},
		"symbol":                   {map[string]Value{"scope": is("symbol", "module")}, "before", "scope", ""},
		"not constant":             {map[string]Value{"scope": {Present: true}}, "before", "", "each"},
		"present is enough":        {map[string]Value{"legacy": {Present: true}}, "after", "test", ""},
		"perhaps present":          {map[string]Value{"legacy": {}}, "", "test", "when"},
		"two that disagree":        {map[string]Value{"autouse": is("bool", "true"), "legacy": is("number", "1")}, "", "test", "when"},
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

// A pattern asks for a text that is known.
func TestOptionByAPartOfAText(t *testing.T) {
	t.Parallel()
	s := set(t, "", `framework: a
surfaces: [cpp]
bind: [{import: m}]
names:
  CASE: {registers: test, by: call, options: [{at: {argument: 1}, matches: ^OFF_, then: {modifies: [skip]}}]}
`)
	text := func(s string) Value { return Value{Present: true, Known: true, Constant: Constant{"text", s}} }
	for _, c := range []struct {
		value   Value
		skips   bool
		unknown int
	}{
		{text("OFF_a"), true, 0},
		{text("a"), false, 0},
		{Value{Present: true}, false, 1},
		{text("a_OFF_"), false, 0},
		{Value{Known: true}, false, 0},
		{Value{Present: true, Known: true, Constant: Constant{"number", "1"}}, false, 0},
	} {
		m, _ := s.Row("cpp", external("m", "CASE"))
		r, unknown := m.Lifecycle(Call{Count: 2, Value: func(Source) Value { return c.value }})
		if (len(r.Modifies) > 0) != c.skips || len(unknown) != c.unknown {
			t.Errorf("%+v: got %v, unknown %v", c.value, r.Modifies, unknown)
		}
	}
}

func TestOptionThatAValueSwitchesOff(t *testing.T) {
	t.Parallel()
	s := set(t, "", `framework: a
surfaces: [js]
bind: [{import: m}]
names:
  it:
    registers: test
    by: call
    options:
    - {at: {argument: skip}, not: [false, {literal: "null"}], then: {modifies: [skip]}}
`)
	m, _ := s.Row("js", external("m", "it"))
	known := func(form, text string) Value {
		return Value{Present: true, Known: true, Constant: Constant{form, text}}
	}
	for name, c := range map[string]struct {
		value   Value
		skips   bool
		unknown int
	}{
		"off":          {known("bool", "false"), false, 0},
		"null":         {known("null", "None"), false, 0},
		"on":           {known("bool", "true"), true, 0},
		"zero":         {known("number", "0"), true, 0},
		"made here":    {Value{Present: true, Made: true}, true, 0},
		"a reason":     {known("text", "why"), true, 0},
		"not constant": {Value{Present: true}, false, 1},
		"not there":    {Value{Known: true}, false, 0},
		"maybe there":  {Value{}, false, 1},
	} {
		r, unknown := m.Lifecycle(Call{Count: 2, Value: func(Source) Value { return c.value }})
		if (len(r.Modifies) > 0) != c.skips || len(unknown) != c.unknown {
			t.Errorf("%s: got %v, unknown %v", name, r.Modifies, unknown)
		}
	}
}

func TestOptionsByType(t *testing.T) {
	t.Parallel()
	s := set(t, `framework: a
surfaces: [py]
bind: [{import: m}]
names:
  Mock:
    effect: double
    options:
    - {at: {argument: x}, type: failure, then: {sets: failure}}
    - {at: {argument: x}, type: callable, then: {sets: implementation}}
`, "")
	m, _ := s.Row("py", external("m", "Mock"))
	for name, c := range map[string]struct {
		x             Value
		sets, unknown string
	}{
		"absent":                  {Value{Known: true}, "", ""},
		"failure":                 {Value{Present: true, Type: "class", Failure: Is}, "failure", ""},
		"failure of its own type": {Value{Present: true, Failure: Is}, "failure", ""},
		"function":                {Value{Present: true, Type: "callable", Failure: Not}, "implementation", ""},
		"type not known":          {Value{Present: true}, "", "sets"},
		"no failure, not known":   {Value{Present: true, Failure: Not}, "", "sets"},
		"type of no option":       {Value{Present: true, Type: "integer", Failure: Not}, "", "options"},
	} {
		r, unknown := m.Check(Call{Value: func(Source) Value { return c.x }})
		if r.Sets != c.sets || strings.Join(unknown, " ") != c.unknown {
			t.Errorf("%s: got sets=%q unknown %v", name, r.Sets, unknown)
		}
	}
}

// TestOneRowForOneAnswer asks calls that differ in what decides, and in what
// does not.
func TestOneRowForOneAnswer(t *testing.T) {
	t.Parallel()
	s := set(t, `framework: a
surfaces: [py]
bind: [{import: m}]
names:
  eq: {effect: check, kind: equal, options: [{at: {argument: 1}, is: [true], then: {kind: identity}}]}
  same: eq
  zero: {effect: check, kind: empty, options: [{at: {argument: 1}, is: [true], then: {kind: absent}}]}
`, "")
	m, _ := s.Row("py", external("m", "eq"))
	ask := func(v Value) *CheckRow {
		r, _ := m.Check(Call{Value: func(Source) Value { return v }})
		return r
	}
	is := func(text string) Value {
		return Value{Present: true, Known: true, Constant: Constant{Form: "bool", Text: text}}
	}
	yes, no, open := ask(is("true")), ask(is("false")), ask(Value{Present: true})
	if yes.Kind != Identity || no.Kind != Equal || open.Kind != "" {
		t.Errorf("got %q, %q and %q", yes.Kind, no.Kind, open.Kind)
	}
	if ask(is("true")) != yes || ask(Value{Known: true}) != no || ask(Value{Present: true}) != open {
		t.Error("the same answer has several rows")
	}
	// A second name for a row does not make the next row look like it.
	zero, _ := s.Row("py", external("m", "zero"))
	if r, _ := zero.Check(Call{Value: func(Source) Value { return is("true") }}); r.Kind != Absent {
		t.Errorf("another row gives %q", r.Kind)
	}
	if s.Until(yes, "test").During != "test" || yes.During != "" || s.Until(yes, "test") != s.Until(yes, "test") {
		t.Error("a row with another end is not one row beside the first")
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
		"whole number":         {Call{Count: 3, Type: types("integer", "real", "real")}, Identity, nil},
		"by other types":       {Call{Count: 3, Type: types("real", "real", "real")}, Identity, nil},
		"types not known":      {Call{Count: 3}, "", []string{"kind", "operands"}},
		"count not known":      {Call{Count: -1, Type: types("text")}, Equal, []string{"operands"}},
		"only one, and it may": {Call{Count: 3, Type: types("", "text")}, "", []string{"effect", "kind", "operands", "failure"}},
		"nothing that fits":    {Call{Count: 5}, "none", nil},
	} {
		r, unknown := m.Check(c.call)
		if r == nil {
			r = &CheckRow{Meaning: Meaning{Kind: "none"}}
		} else if r.Failure != "throw" && !slices.Contains(unknown, "failure") {
			t.Errorf("%s: lost what the alternatives share", name)
		}
		if r.Kind != c.kind || !slices.Equal(unknown, c.unknown) {
			t.Errorf("%s: got %q, unknown %v", name, r.Kind, unknown)
		}
	}
}

// Two alternatives that put a label in different places leave the operands open.
func TestNamesOfAlternatives(t *testing.T) {
	t.Parallel()
	s := set(t, `framework: a
surfaces: [kt]
bind: [{import: m}]
names:
  eq:
  - {takes: {types: [text], names: [want, got]}, effect: check, kind: equal, operands: [{expected: 0}]}
  - {takes: {types: [any, integer], names: [got, want]}, effect: check, kind: equal, operands: [{expected: 0}]}
  - {takes: {count: [1], names: [other]}, effect: check, kind: truthy}
`, "")
	m, _ := s.Row("kt", external("m", "eq"))
	for name, c := range map[string]struct {
		label   string
		kind    ArgumentType
		names   []string
		unknown []string
	}{
		"text":          {"want", "text", []string{"want", "got"}, nil},
		"no known type": {"want", "", []string{"want", "got"}, []string{"subject", "operands"}},
		"another label": {"other", "", []string{"other"}, nil},
	} {
		call := Call{Count: 1, Labels: []string{c.label}}
		call.Named = func(names []string) Call {
			at := slices.Index(names, c.label)
			return Call{Count: 1, Labels: call.Labels, Type: func(i int) ArgumentType {
				if i != at {
					return NoArgument
				}
				return c.kind
			}}
		}
		r, unknown := m.Check(call)
		if r == nil || !slices.Equal(r.Takes.Names, c.names) || !slices.Equal(unknown, c.unknown) {
			t.Errorf("%s: got %+v, unknown %v", name, r, unknown)
		}
	}
}

// The arguments decide between overloads as in the language: the more exact one
// is meant if it fits for certain.
func TestMoreExactAlternative(t *testing.T) {
	t.Parallel()
	const head = "framework: a\nsurfaces: [kt, java]\nbind: [{import: m}]\nnames:\n"
	const loose = "{takes: {count: [2]}, effect: check, kind: contains}"
	const exact = "{takes: {count: [2], types: [text]}, effect: check, kind: pattern}"
	const other = "{takes: {count: [2], types: [any, text]}, effect: check, kind: prefix}"
	const without = "{takes: {names: [a, b, c], types: [any, any, none]}, effect: check, kind: equal}"
	const with = "{takes: {names: [a, b, c]}, effect: check, kind: contains}"
	given := func(list ...ArgumentType) Call {
		return Call{Count: len(list), Type: func(i int) ArgumentType { return append(list, "", "")[i] }}
	}
	for name, c := range map[string]struct {
		tables []string
		call   Call
		kind   Kind
		open   bool
	}{
		"both fit":               {[]string{"  has: [" + loose + ", " + exact + "]\n"}, given("text", "real"), Pattern, false},
		"in the other order":     {[]string{"  has: [" + exact + ", " + loose + "]\n"}, given("text", "real"), Pattern, false},
		"the exact one may fit":  {[]string{"  has: [" + loose + ", " + exact + "]\n"}, given("", "real"), "", true},
		"the exact one does not": {[]string{"  has: [" + loose + ", " + exact + "]\n"}, given("list", "real"), Contains, false},
		"neither is more exact":  {[]string{"  has: [" + exact + ", " + other + "]\n"}, given("text", "text"), "", true},
		"one beats two":          {[]string{"  has: [" + loose + ", " + exact + ", " + other + ", {takes: {count: [2], types: [text, text]}, effect: check, kind: suffix}]\n"}, given("text", "text"), Suffix, false},
		"without an argument":    {[]string{"  has: [" + with + ", " + without + "]\n"}, given("text", "text"), Equal, false},
		"with that argument":     {[]string{"  has: [" + with + ", " + without + "]\n"}, given("text", "text", "text"), Contains, false},
		"if it stands for none":  {[]string{"  has: [" + with + ", " + without + "]\n"}, given("text", "text", ""), "", true},
		"in two tables":          {[]string{"  has: [" + loose + "]\n", "  has: [" + exact + "]\n"}, given("text", "real"), "", true},
	} {
		files := map[string]string{}
		for i, rows := range c.tables {
			files["checks/"+string(rune('a'+i))+".yaml"] = head + rows
		}
		s, err := load(tables(files), ".")
		if err != nil {
			t.Fatal(err)
		}
		for _, surface := range []string{"kt", "java"} {
			m, _ := s.Row(surface, external("m", "has"))
			if r, unknown := m.Check(c.call); r.Kind != c.kind || slices.Contains(unknown, "kind") != c.open {
				t.Errorf("%s: got %q, unknown %v", name, r.Kind, unknown)
			}
		}
	}
}

func TestAlternativeByBlock(t *testing.T) {
	t.Parallel()
	s := set(t, `framework: a
surfaces: [kt, java]
bind: [{import: m}]
names:
  holds:
  - {takes: {count: [1], block: false}, effect: check, kind: truthy}
  - {takes: {count: [0, 1], block: true}, effect: check, use: must_fail}
  either: {takes: {count: [1]}, effect: check, kind: truthy}
`, "")
	for name, c := range map[string]struct {
		row  string
		call Call
		want string
	}{
		"without a block":      {"holds", Call{Count: 1}, "truthy"},
		"with a block":         {"holds", Call{Count: 1, Block: true}, "must_fail"},
		"count not known":      {"holds", Call{Count: -1}, ""},
		"no such form":         {"holds", Call{Count: 0}, "none"},
		"the row does not say": {"either", Call{Count: 1, Block: true}, "truthy"},
	} {
		m, _ := s.Row("kt", external("m", c.row))
		got := "none"
		if r, _ := m.Check(c.call); r != nil {
			got = string(r.Kind) + r.Use
		}
		if got != c.want {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestOptionThatChangesTheFailure(t *testing.T) {
	t.Parallel()
	s := set(t, `framework: a
surfaces: [py]
bind: [{import: m}]
throws: m.Failed
names:
  soft: {effect: check, kind: equal, failure: throw, options: [{at: {argument: soft}, not: [], then: {failure: record}}]}
  hard: {effect: check, kind: equal, failure: record, options: [{at: {argument: hard}, not: [], then: {failure: throw}}]}
`, "")
	for name, given := range map[string]map[bool]string{"soft": {false: "m.Failed", true: ""}, "hard": {false: "", true: "m.Failed"}} {
		m, _ := s.Row("py", external("m", name))
		for present, want := range given {
			r, unknown := m.Check(Call{Value: func(Source) Value { return Value{Present: present, Known: true} }})
			if r.Throws != want || unknown != nil {
				t.Errorf("%s, given %v: got %q, unknown %v", name, present, r.Throws, unknown)
			}
		}
	}
}

func TestAmbientNamesBelongToARunner(t *testing.T) {
	t.Parallel()
	s, err := load(tables(map[string]string{
		"checks/a.yaml": "framework: a\nsurfaces: [rb]\nbind: [{ambient: true, from: [a]}]\nnames:\n  expect: {effect: step, yields: a}\n",
		"checks/b.yaml": "framework: b\nsurfaces: [rb]\nbind: [{ambient: true, from: [b]}]\nnames:\n  expect: {effect: step, yields: b}\n",
		"checks/c.yaml": "framework: c\nsurfaces: [rb]\nbind: [{ambient: true}]\nnames:\n  puts: {effect: output}\n",
	}), ".")
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		name    string
		runners []string
		yields  string
		unknown []string
		found   bool
	}{
		"one runner":        {"expect", []string{"a"}, "a", nil, true},
		"the other":         {"expect", []string{"b"}, "b", nil, true},
		"either":            {"expect", []string{"a", "b"}, "", []string{"yields"}, true},
		"not known":         {"expect", nil, "", []string{"yields"}, true},
		"a third":           {"expect", []string{"z"}, "", nil, false},
		"name of no runner": {"puts", []string{"a"}, "", nil, true},
	} {
		m, found := s.Row("rb", external("", c.name), c.runners...)
		if found != c.found {
			t.Errorf("%s: found %v", name, found)
			continue
		}
		if row, unknown := m.Check(Call{}); found && (row.Yields != c.yields || !slices.Equal(unknown, c.unknown)) {
			t.Errorf("%s: got %q and unknown %v", name, row.Yields, unknown)
		}
	}
}

func TestLifecycleAlternatives(t *testing.T) {
	t.Parallel()
	s := set(t, "", `framework: a
surfaces: [js]
bind: [{import: m}]
names:
  test:
  - {takes: {types: [any, callable]}, registers: test, by: call, body: {argument: 1}}
  - {takes: {types: [any, object]}, registers: test, by: call, body: {argument: 2}}
`)
	m, _ := s.Row("js", external("m", "test"))
	for given, want := range map[ArgumentType]int{"callable": 1, "object": 2, "": -1} {
		r, unknown := m.Lifecycle(Call{Count: 3, Type: func(int) ArgumentType { return given }})
		got := -1
		if len(r.Body) > 0 {
			got = r.Body[0].Position
		}
		if got != want || r.Registers != "test" || slices.Contains(unknown, "body") != (want < 0) {
			t.Errorf("%q: got body %d, unknown %v", given, got, unknown)
		}
	}
}

// A map that only may be an object is one row that may fit, so all of it is open.
func TestLifecycleMap(t *testing.T) {
	t.Parallel()
	s := set(t, "", "framework: a\nsurfaces: [js]\nbind: [{import: m}]\nnames:\n  test:\n  - {takes: {types: [any, object]}, registers: test, by: call, body: {argument: 2}}\n")
	m, _ := s.Row("js", external("m", "test"))
	for given, registers := range map[ArgumentType]string{"object": "test", "map": ""} {
		r, unknown := m.Lifecycle(Call{Count: 3, Type: func(int) ArgumentType { return given }})
		if r == nil || r.Registers != registers || slices.Contains(unknown, "registers") != (registers == "") {
			t.Errorf("%q: got %+v, unknown %v", given, r, unknown)
		}
	}
	if r, _ := m.Lifecycle(Call{Count: 3, Type: func(int) ArgumentType { return "list" }}); r != nil {
		t.Error("a list is no object")
	}
}

func TestHandle(t *testing.T) {
	t.Parallel()
	s, err := load(tables(map[string]string{
		"checks/a.yaml": "framework: a\nsurfaces: [go]\nbind: [{provided: a.T}]\nnames:\n  Fail: {effect: failure}\n",
		"checks/b.yaml": "framework: a\nsurfaces: [go]\nbind: [{provided: a.Out}]\nnames:\n  Text: {effect: output}\n  Skip: {effect: skip, failure: end_test}\n",
	}), ".")
	if err != nil {
		t.Fatal(err)
	}
	for provided, want := range map[string]bool{"a.T": true, "a.Out": false, "a.X": false, "": false} {
		if s.Handle("go", provided) != want {
			t.Errorf("%q: got %v", provided, !want)
		}
	}
	if s.Handle("py", "a.T") {
		t.Error("the table is of another surface")
	}
}

func TestBases(t *testing.T) {
	t.Parallel()
	s := set(t, "framework: a\nsurfaces: [rb]\nbind: [{import: m}]\nderives: {\"::A\": [\"::Exception\"]}\nnames:\n  eq: {effect: check, kind: equal}\n", "")
	if bases, ok := s.Bases("rb", "::A"); !ok || !slices.Equal(bases, []string{"::Exception"}) {
		t.Errorf("got %v, %v", bases, ok)
	}
	for _, c := range [][2]string{{"rb", "::B"}, {"py", "::A"}} {
		if _, ok := s.Bases(c[0], c[1]); ok {
			t.Errorf("nothing is known of %v", c)
		}
	}
}

func TestReceiver(t *testing.T) {
	t.Parallel()
	const head = "framework: a\nsurfaces: [kt]\nbind: [{import: m}]\nnames:\n"
	s := set(t, head+`  verify: {effect: check, kind: unknown, receiver: m.Scope}
  same: verify
  plain: {effect: check, kind: unknown}
  both: [{takes: {count: [0]}, effect: check, kind: unknown, receiver: m.Scope}, {takes: {count: [1]}, effect: check, kind: unknown, receiver: m.Scope}]
  differ: [{takes: {types: [text]}, effect: check, kind: unknown, receiver: m.Scope}, {takes: {types: [any]}, effect: check, kind: unknown, receiver: m.Other}]
  some: [{takes: {count: [0]}, effect: check, kind: unknown}, {takes: {count: [1]}, effect: check, kind: unknown, receiver: {argument: 0}}]
  upon: {effect: check, kind: unknown, receiver: receiver}
  made: {effect: check, kind: unknown, receiver: {type_argument: 0}}
  test: {effect: check, kind: unknown, receiver: m.Scope}
`, head+`  spec: {registers: test, by: call, receiver: m.Spec}
  test: {registers: test, by: call, receiver: m.Spec}
`)
	scope, open := Receiver{Type: "m.Scope"}, Receiver{}
	for _, c := range []struct {
		surface, module, name string
		arguments             int
		want                  Receiver
		said                  bool
	}{
		{"kt", "m", "verify", 0, scope, true},
		{"kt", "m", "same", 0, scope, true},
		{"kt", "m", "both", -1, scope, true},
		{"kt", "m", "spec", 1, Receiver{Type: "m.Spec"}, true},
		{"kt", "m", "plain", 0, open, false},
		{"kt", "m", "differ", 1, open, true},
		{"kt", "m", "some", 0, open, false},
		{"kt", "m", "some", 1, Receiver{At: Source{From: "argument"}}, true},
		{"kt", "m", "some", -1, open, true}, // a spread can hold any number
		{"kt", "m", "upon", 0, Receiver{At: Source{From: "receiver"}}, true},
		{"kt", "m", "made", 0, Receiver{At: Source{From: "type_argument"}}, true},
		{"kt", "m", "test", 0, open, true}, // two tables that disagree
		{"kt", "m", "missing", 0, open, false},
		{"kt", "n", "verify", 0, open, false},
		{"java", "m", "verify", 0, open, false},
	} {
		id := resolve.Identity{Outcome: resolve.External, Module: c.module, Members: []string{c.name}}
		if got, said := s.Receiver(c.surface, id, c.arguments); got != c.want || said != c.said {
			t.Errorf("%+v: got %+v, %v", c, got, said)
		}
	}
}

func TestReceiversOfKotlin(t *testing.T) {
	t.Parallel()
	s := Builtin()
	of := func(module, name string, arguments int) (Receiver, bool) {
		return s.Receiver("kt", resolve.Identity{Outcome: resolve.External, Module: module, Members: []string{name}}, arguments)
	}
	verify, _ := of("io.mockk", "verify", 1)
	if found, _ := s.Supplies("kt", verify.Type, "withArg"); !found {
		t.Errorf("%+v has withArg itself", verify)
	}
	if found, _ := s.Supplies("kt", verify.Type, "any"); found {
		t.Errorf("%+v has any from its base", verify)
	}
	bases, _ := s.Bases("kt", verify.Type)
	if len(bases) != 1 {
		t.Fatalf("got bases %v", bases)
	}
	if found, _ := s.Supplies("kt", bases[0], "any"); !found {
		t.Errorf("%s has any", bases[0])
	}
	if r, said := of("io.kotest.assertions", "assertSoftly", 0); said {
		t.Errorf("assertSoftly { } runs on nothing, got %+v", r)
	}
	if r, _ := of("io.kotest.assertions", "assertSoftly", 1); r.At.From != "argument" {
		t.Errorf("assertSoftly(x) { } runs on x, got %+v", r)
	}
}
