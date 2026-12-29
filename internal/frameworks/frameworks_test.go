package frameworks

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

func tables(files map[string]string) fstest.MapFS {
	out := fstest.MapFS{"checks": {Mode: fs.ModeDir | 0o755}, "lifecycle": {Mode: fs.ModeDir | 0o755}}
	for name, text := range files {
		if text != "" {
			out[name] = &fstest.MapFile{Data: []byte(text)}
		}
	}
	return out
}

func TestLoad(t *testing.T) {
	t.Parallel()
	const head = "framework: a\nsurfaces: [go]\nbind: [{import: m}]\nnames:\n"
	const set = "framework: a\nsurfaces: [go]\nbind: [{import: m}]\nsettings: [{file: a.ini, sections: [a]}]\nnames:\n"
	const marks = "framework: a\nsurfaces: [go]\nbind: [{import: m}]\nsettings: [{file: a.ini, sections: [a]}]\nmarks: {read_by: [get], objects: [a.B], configured: [-m]}\nnames:\n"
	for _, c := range []struct{ name, checks, lifecycle, err string }{
		{"rows", head + "  eq: {effect: check, kind: equal, subject: {argument: 1}, operands: [{expected: 0}, {tolerance: 2, type: real}]}", head + "  T: {registers: test, by: call}", ""},
		{"matcher without a kind", head + "  that: {effect: check, operands: [{matcher: 1}]}", "", ""},
		{"check without meaning", head + "  eq: {effect: check}", "", "a check needs a kind"},
		{"unknown kind", head + "  eq: {effect: check, kind: equals}", "", `"equals" is not one of equal`},
		{"lifecycle field in a check table", head + "  eq: {effect: check, kind: equal, registers: test}", "", `unknown key "registers"`},
		{"two roles", head + "  eq: {effect: check, kind: equal, operands: [{expected: 0, message: 1}]}", "", "an operand has one role"},
		{"how operands are read", head + "  eq: {effect: check, kind: equal, operands: [{expected: 0, pattern: true}, {predicate: 1, refers: declaration}, {message: 2}]}", "", ""},
		{"range", head + "  in: {effect: check, kind: within, operands: [{bound: 1, included: true}, {bound: 2, included: false}]}", "", ""},
		{"range without its ends", head + "  in: {effect: check, kind: within, operands: [{bound: 1}, {bound: 2}]}", "", "take two bounds"},
		{"tolerance", head + "  eq: {effect: check, kind: equal, operands: [{expected: 0}, {tolerance: [2, {argument: delta}], unit: places, default: 7}]}", "", ""},
		{"unit of something else", head + "  eq: {effect: check, kind: equal, operands: [{expected: 0, unit: ulps}]}", "", "unit to a tolerance"},
		{"syntax of a pattern", head + "  eq: {effect: check, kind: pattern, syntax: regex}", "", ""},
		{"syntax of an equality", head + "  eq: {effect: check, kind: equal, syntax: regex}", "", "checks/a.yaml:5:7: syntax"},
		{"alternatives without a choice", head + "  eq: [{effect: check, kind: equal}, {effect: check, kind: equal}]", "", "an alternative needs takes"},
		{"option without an argument", head + "  eq: {effect: check, kind: equal, options: [{at: {argument: x}, type: none, then: {kind: truthy}}]}", "", "an option asks for"},
		{"operand without an argument", head + "  eq: {effect: check, kind: equal, operands: [{expected: 1, type: none}]}", "", "only an alternative"},
		{"option that breaks the row", head + "  eq: {effect: check, kind: equal, options: [{at: {argument: x}, not: [], then: {kind: equals}}]}", "", `"equals" is not one of`},
		{"option for anything", head + "  eq: {effect: check, kind: equal, options: [{at: {argument: x}, then: {kind: empty}}]}", "", "lists under not the values that switch it off"},
		{"option for anything but null", head + "  eq: {effect: check, kind: equal, options: [{at: {argument: x}, not: [{literal: \"null\"}], then: {kind: empty}}]}", "", ""},
		{"option for null", head + "  eq: {effect: check, kind: equal, options: [{at: {argument: x}, is: [{literal: \"null\"}], then: {kind: empty}}]}", "", ""},
		{"null as a name", head + "  eq: {effect: check, kind: equal, options: [{at: {argument: x}, not: [{literal: nil}], then: {kind: empty}}]}", "", "null as a literal"},
		{"option for a link", head + "  eq: {effect: check, kind: equal, options: [{at: {link: x}, then: {kind: empty}}]}", "", ""},
		{"option by a value and not by another", head + "  eq: {effect: check, kind: equal, options: [{at: {argument: x}, is: [1], not: [2], then: {kind: empty}}]}", "", "not belongs to"},
		{"option in an option", head + "  eq: {effect: check, kind: equal, options: [{at: {argument: x}, not: [], then: {options: [x]}}]}", "", "cannot change options"},
		{"macros", strings.Replace(head, "{import: m}", "{import: m, space: macro}", 1) + "  eq: {effect: check, kind: equal}", "", ""},
		{"space alone", strings.Replace(head, "{import: m}", "{space: macro}", 1) + "  eq: {effect: check, kind: equal}", "", "one way to reach the table"},
		{"inert annotation", "", head + "  T: {registers: none, by: annotation}", ""},
		{"inert call", "", head + "  T: {registers: none, by: call}", "requires only by: annotation"},
		{"inert skip", "", head + "  T: {registers: none, by: annotation, modifies: [skip]}", "requires only by: annotation"},
		{"order of a test", "", head + "  T: {registers: test, by: call, order: written}", "only a hook has an order"},
		{"first of a test", "", head + "  T: {registers: test, by: call, order: first}", "only a hook has an order"},
		{"hook that runs first", "", head + "  T: {registers: hook, by: annotation, when: before, order: first}", ""},
		{"providers by name", "", head + "  T: {by: annotation, asks: rest, searched: [file]}", ""},
		{"providers of a call", "", head + "  T: {registers: test, by: call, asks: rest}", "belong to an annotation"},
		{"flag without argument source", "", marks + "  T: {by: annotation, marks: {given: {option: mode, value: auto, override: {flag: --mode}}}}", "arguments"},
		{"flag with argument source", "", marks + "  T: {by: annotation, marks: {given: {option: mode, value: auto, override: {arguments: args, flag: --mode}}}}", ""},
		{"marks", "", marks + "  T: {by: annotation, marks: {given: {option: mode, value: auto}}}", ""},
		{"marks that a project declares", "", marks + "  T: {by: annotation, marks: {declared: {option: marks, by: add}}}", ""},
		{"marks declared without an option", "", marks + "  T: {by: annotation, marks: {declared: {by: add}}}", "option"},
		{"marks declared without settings", "", head + "  T: {by: annotation, marks: {declared: {option: marks}}}", "no table states the settings of a"},
		{"marks that nothing reads", "", set + "  T: {by: annotation, marks: {declared: {option: marks}}}", "no table states who reads the marks of a"},
		{"option marks declared without settings", "", head + "  T: {by: annotation, modifies: [tag], options: [{at: {argument: x}, is: [true], then: {marks: {declared: {option: marks}}}}]}", "no table states the settings of a"},
		{"option marks given without settings", "", head + "  T: {by: annotation, modifies: [tag], options: [{at: {argument: x}, is: [true], then: {marks: {given: {option: mode, value: auto}}}}]}", "no table states the settings of a"},
		{"option marks that nothing reads", "", set + "  T: {by: annotation, modifies: [tag], options: [{at: {argument: x}, is: [true], then: {marks: {declared: {option: marks}}}}]}", "no table states who reads the marks of a"},
		{"marks read by no member", "", strings.Replace(marks, "read_by: [get], ", "", 1) + "  T: {by: annotation}", "read_by"},
		{"option without settings", "", strings.Replace(head, "names:", "marks: {read_by: [get], objects: [a.B], configured: [-m]}\nnames:", 1) + "  T: {by: annotation, modifies: [tag]}", "no table states the settings of a"},
		{"mark that an option gives, without settings", "", head + "  T: {by: annotation, marks: {given: {option: mode, value: auto}}}", "no table states the settings of a"},
		{"option of a convention, without settings", "", head + "  T: {registers: test, by: convention, convention: {kind: function, files: [case.py], file_option: cases}}", "no table states the settings of a"},
		{"settings without sections", "", strings.Replace(set, ", sections: [a]", "", 1) + "  T: {registers: test, by: call}", "sections"},
		{"settings in two tables", set + "  eq: {effect: check, kind: equal, subject: {argument: 1}, operands: [{expected: 0}]}", set + "  T: {registers: test, by: call}", "another table states the settings of a"},
		{"provider that runs after", "", head + "  T: {registers: provider, by: call, when: after}", "only a provider that runs unasked"},
		{"size method", head + "  count: {effect: size, subject: {argument: 0}, dispatches: true}", "", ""},
		{"output method", head + "  write: {effect: output, dispatches: true}", "", "dispatches belongs"},
		{"runtime throw", head + "  boom: {effect: failure, failure: throw, runtime_failure: true}", "", ""},
		{"runtime check", head + "  eq: {effect: check, kind: equal, failure: throw, runtime_failure: true}", "", "runtime_failure requires"},
		{"runtime return", head + "  boom: {effect: failure, failure: end_test, runtime_failure: true}", "", "runtime_failure requires"},
		{"thrown without a throw", head + "  eq: {effect: check, kind: equal, failure: record, throws: m.E}", "", "throws belongs to failure: throw"},
		{"holder", head + "  raises: {effect: check, use: must_fail, returns: holder, yields: info}", "", ""},
		{"holder of nothing", head + "  raises: {effect: check, use: must_fail, returns: holder}", "", "holder needs yields"},
		{"equality without matchers", strings.Replace(head, "{import: m}", "{import: m, equality: true}", 1) + "  eq: {effect: check, kind: equal}", "", "equality belongs to a matcher"},
		{"applied rest", head + "  eq: {effect: check, use: must_fail, subject: {rest: 1, applied: true}}", "", "only an argument can be applied"},
		{"member of an argument", "", head + "  T: {registers: test, by: call, modifies: [skip], skip_when: \"true\", condition: {argument: 1, member: skip}}", ""},
		{"member of a link", head + "  eq: {effect: check, kind: equal, operands: [{expected: {link: x, member: skip}}]}", "", "or have a member"},
		{"another name in a lifecycle table", "", head + "  T: {registers: test, by: call}\n  U: T", ""},
		{"path of names on a chain", strings.Replace(head, "{import: m}", "{chain: c}", 1) + "  a.eq: {effect: check, kind: equal}", "", "one name at a time"},
		{"path of names", head + "  a.eq: {effect: check, kind: equal}", "", ""},
		{"unbound callable", strings.Replace(head, "import: m", "ambient: true, callable: eq", 1) + "  eq: {effect: check, kind: equal}", "", "callable belongs to a value import"},
		{"absent callable", strings.Replace(head, "import: m", "import: m, callable: missing", 1) + "  eq: {effect: check, kind: equal}", "", "callable names an absent row"},
		{"two bindings", strings.Replace(head, "{import: m}", "{import: m, chain: c}", 1) + "  eq: {effect: check, kind: equal}", "", "one way to reach the table"},
		{"base of a provided type", strings.Replace(head, "{import: m}", "{provided: m.Scope}", 1) + "  eq: {effect: check, kind: equal}\nderives: {m.Inner: m.Scope}", "", ""},
		{"base that is not provided", strings.Replace(head, "{import: m}", "{provided: m.Scope}", 1) + "  eq: {effect: check, kind: equal}\nderives: {m.Inner: m.Other}", "", "m.Inner does not lead to"},
		{"unknown surface", strings.Replace(head, "[go]", "[cobol]", 1) + "  eq: {effect: check, kind: equal}", "", `there is no surface "cobol"`},
		{"fixed on import", "", head + "  Run: {registers: test, by: call, fixed_method: true, body: {argument: 0}}", "provided receiver"},
		{"fixed on annotation", "", head + "  Run: {registers: test, by: annotation, fixed_method: true, body: {argument: 0}}", "fixed_method needs"},
		{"fixed without callback", "", head + "  Run: {registers: test, by: call, fixed_method: true}", "fixed_method needs"},
		{"completion on ignored hook", "", head + "  H: {registers: hook, by: call, when: before, completion_parameter: 0}", "completion_parameter"},
		{"completion on test without settles", "", head + "  T: {registers: test, by: call, completion_parameter: 0}", "completion_parameter"},
		{"completion on settling test", "", head + "  T: {registers: test, by: call, result: settles, completion_parameter: 0}", ""},
		{"done callback settling without completion", "", head + "  T: {registers: test, by: call, result: settles, through: parameter, provides: DoneCallback}", "completion_parameter"},
		{"done callback without settles", "", head + "  H: {registers: hook, by: call, when: after, through: parameter, provides: DoneCallback}", ""},
		{"negative completion position", "", head + "  H: {registers: hook, by: call, when: before, result: settles, completion_parameter: -1}", "unsigned"},
		{"completion after context", "", head + "  H: {registers: hook, by: call, when: before, result: settles, completion_parameter: 1}", ""},
		{"hook without a time", "", head + "  Setup: {registers: hook, by: call}", "a hook needs when"},
		{"pattern that is none", "", head + "  T: {registers: test, by: convention, convention: {kind: function, pattern: '^Test('}}", "pattern: "},
		{"prefix beside a pattern", "", head + "  T: {registers: test, by: convention, convention: {kind: function, prefix: T, pattern: '^T'}}", "a prefix or a pattern"},
		{"convention without parts", "", head + "  T: {registers: test, by: convention}", "by: convention needs a convention"},
		{"another name of a row", head + "  eq: {effect: check, kind: equal}\n  same: eq", "", ""},
		{"another name of another name", head + "  eq: {effect: check, kind: equal}\n  same: eq\n  too: same", "", `"same" is not a row`},
		{"another name of nothing", head + "  same: eq", "", `"eq" is not a row`},
		{"path of something else", head + "  eq: {effect: check, kind: equal, operands: [{expected: 0, path: true}]}", "", "path belongs to a key"},
		{"negated each of an equality", head + "  eq: {effect: check, kind: equal, negated: each}", "", "negated: each belongs to kind: contains"},
		{"unsupported negation of an equality", head + "  eq: {effect: check, kind: equal, negated: unsupported}", "", "negated: unsupported belongs to kind: snapshot"},
		{"runner of an import", strings.Replace(head, "{import: m}", "{import: m, from: [a]}", 1) + "  eq: {effect: check, kind: equal}", "", "from belongs to ambient"},
		{"no names", strings.Replace(head, "names:\n", "", 1), "", "a table needs names"},
		{"failure of a lifecycle table", "", strings.Replace(head, "names:", "failure: throw\nnames:", 1) + "  T: {registers: test, by: call}", "are about checks"},
		{"no alternatives", head + "  eq: []", "", "this is empty"},
		{"option that changes nothing", head + "  eq: {effect: check, kind: equal, options: [{at: {argument: x}, not: [], then: ignores_case}]}", "", "then holds the fields"},
		{"option for no value", head + "  eq: {effect: check, kind: equal, options: [{at: {argument: x}, is: [], then: {proper: true}}]}", "", "this is empty"},
		{"alternative that takes anything", head + "  eq: {takes: {}, effect: check, kind: equal}", "", "this is empty"},
		{"more types than arguments", head + "  eq: {takes: {count: [1], types: [any, text]}, effect: check, kind: equal}", "", "types for more arguments"},
		{"no way to reach it", strings.Replace(head, "{import: m}", "{ambient: false}", 1) + "  eq: {effect: check, kind: equal}", "", "does not say so"},
		{"module without a name", strings.Replace(head, "{import: m}", "{import: \"\"}", 1) + "  eq: {effect: check, kind: equal}", "", "this text is empty"},
		{"empty text as a value", head + "  eq: {effect: check, kind: equal, operands: [{expected: {value: \"\"}}]}", "", ""},
		{"proper equality", head + "  eq: {effect: check, kind: equal, proper: true}", "", "proper belongs to"},
		{"nulls of an equality", head + "  eq: {effect: check, kind: equal, nulls: [\"null\"]}", "", "nulls belongs to"},
		{"comparison of a truth", head + "  eq: {effect: check, kind: truthy, compares: [loose]}", "", "compares belongs to"},
		{"skip of a check", head + "  eq: {effect: check, kind: equal, skip_when: unknown}", "", "skip_when belongs to"},
		{"skip without its condition", head + "  eq: {effect: skip, failure: throw, skip_when: \"true\"}", "", "need a condition"},
		{"condition that nothing asks", head + "  eq: {effect: skip, failure: throw, operands: [{condition: 0}]}", "", "nothing asks the condition"},
		{"rows from nowhere", "", head + "  T: {registers: rows, by: call}", "needs rows"},
		{"unknown skip in a lifecycle table", "", head + "  T: {modifies: [skip], skip_when: unknown, by: call}", ""},
		{"skip of nothing", "", head + "  T: {registers: test, by: call, skip_when: unknown}", "belong to a skip"},
		{"tolerance that is no number", head + "  eq: {effect: check, kind: equal, operands: [{tolerance: 2, default: small}]}", "", "is a number"},
		{"comparison", head + "  eq: {effect: comparison, kind: equal, returns: difference}", "", ""},
		{"comparison that says nothing", head + "  eq: {effect: comparison, kind: equal}", "", "returns passed or difference"},
		{"comparison without a kind", head + "  eq: {effect: comparison, returns: passed}", "", "a comparison needs a kind"},
		{"comparison that fails", head + "  eq: {effect: comparison, kind: equal, returns: passed, failure: throw}", "", "only a check, a failure or a verify fails"},
		{"check that returns whether it held", head + "  eq: {effect: check, kind: equal, returns: passed}", "", ""},
		{"check that returns a difference", head + "  eq: {effect: check, kind: equal, returns: difference}", "", "returns a difference"},
		{"partial equality", head + "  eq: {effect: check, kind: equal, compares: [partial]}", "", "partial belongs to"},
		{"number of checks", head + "  plan: {effect: check, constrains: count, operands: [{count: 0}]}", "", ""},
		{"number of checks without one", head + "  plan: {effect: check, constrains: count}", "", "needs a count"},
		{"iteration side by side", head + "  zip: {effect: pure, iterates: shortest}", "", ""},
		{"condition on every element", head + "  all: {effect: quantifier, holds: all, subject: {argument: 0}}", "", ""},
		{"condition on some number of elements", head + "  all: {effect: quantifier, subject: {argument: 0}}", "", "says by holds"},
		{"number of elements of a check", head + "  eq: {effect: check, kind: equal, holds: any}", "", "holds belongs to"},
		{"iteration of a check", head + "  eq: {effect: check, kind: equal, iterates: first}", "", "iterates belongs to"},
		{"count of an equality", head + "  eq: {effect: check, kind: equal, operands: [{count: 0}]}", "", "count belongs to"},
		{"settled result", head + "  give: {effect: double, sets: value, settles: value, operands: [{result: 0}]}", "", ""},
		{"settled double", head + "  give: {effect: double, settles: value}", "", ""},
		{"settled failure", head + "  give: {effect: failure, settles: value}", "", "settles belongs to"},
		{"members of a double", head + "  give: {effect: double, operands: [{member: labeled}]}", "", ""},
		{"one member of a double", head + "  give: {effect: double, operands: [{member: size}]}", "", "the label of an argument names the member"},
		{"members of a check", head + "  eq: {effect: check, kind: truthy, operands: [{member: labeled}]}", "", "only what makes a double sets its members"},
		{"result of nothing set", head + "  give: {effect: double, operands: [{result: 0}]}", "", "a result needs sets"},
		{"function or value", head + "  eq: {effect: check, kind: truthy, subject: {argument: 0, applied: known}}", "", ""},
		{"applied in some other way", head + "  eq: {effect: check, kind: truthy, subject: {argument: 0, applied: maybe}}", "", "expected"},
		{"exact failure", head + "  eq: {effect: check, use: must_fail, accepts_type: exact, subject: {argument: 0}}", "", ""},
		{"exact value", head + "  eq: {effect: check, kind: equal, accepts_type: exact}", "", "accepts_type belongs to"},
		{"wider failure", head + "  eq: {effect: check, use: must_fail, accepts_type: supertype}", "", "of the class itself"},
		{"result of a run", head + "  eq: {effect: check, use: must_not_fail, returns: result}", "", ""},
		{"result of a value", head + "  eq: {effect: check, kind: equal, returns: result}", "", "returns: result belongs to"},
		{"failure message", head + "  eq: {effect: check, kind: truthy, subject: {argument: 0}, operands: [{message: 1}], failure: throw, message_on_failure: true}", "", ""},
		{"recording message", head + "  eq: {effect: check, kind: truthy, subject: {argument: 0}, operands: [{message: 1}], failure: record, message_on_failure: true}", "", "message_on_failure"},
		{"missing message", head + "  eq: {effect: check, kind: truthy, subject: {argument: 0}, failure: throw, message_on_failure: true}", "", "message_on_failure"},
		{"check at the end", head + "  eq: {effect: check, kind: interaction, evaluated: end, operands: [{call: {link: method}, refers: declaration}]}", "", ""},
		{"step at the end", head + "  eq: {effect: step, evaluated: end}", "", "evaluated: end and verified belong to"},
		{"check that something makes", head + "  eq: {effect: check, kind: interaction, evaluated: verified, operands: [{call: replaced}]}", "", ""},
		{"what makes it for every double", head + "  close: {effect: verify, subject: none, failure: throw}", "", ""},
		{"what makes it for no one knows", head + "  close: {effect: verify}", "", "needs the double"},
		{"replaced value", head + "  eq: {effect: check, kind: equal, operands: [{expected: replaced}]}", "", "replaced is the member"},
		{"several functions", head + "  eq: {effect: check, use: holds_checks, subject: {rest: 0}}", "", ""},
		{"several values", head + "  eq: {effect: check, kind: equal, subject: {rest: 0}}", "", "several functions belong to"},
		{"matchers among arguments", head + "  eq: {effect: check, kind: interaction, operands: [{arguments: {rest: 0}, group: g}, {call: {link: x}, group: g}]}", "", ""},
		{"unnamed matcher group", head + "  eq: {effect: check, operands: [{matcher: 0, group: ' '}]}", "", "a group needs a name"},
		{"matchers of a value", head + "  eq: {effect: check, kind: equal, operands: [{expected: 0, group: g}]}", "", "group belongs to"},
		{"object and member", head + "  spy: {effect: double, replaces: {object: 0, member: 1}, during: until}", "", ""},
		{"object with every member", head + "  spy: {effect: double, replaces: {object: 0}, during: until}", "", ""},
		{"object and something else", head + "  spy: {effect: double, replaces: {object: 0, path: 1}, during: until}", "", "only an object and a member"},
		{"dotted path", head + "  spy: {effect: double, replaces: {argument: 0}, during: until}", "", ""},
		{"two tolerances", head + "  eq: {effect: check, kind: equal, combines: max, operands: [{tolerance: 1}, {tolerance: 2}]}", "", ""},
		{"one tolerance combined", head + "  eq: {effect: check, kind: equal, combines: max, operands: [{tolerance: 1}]}", "", "with two tolerances"},
		{"least of a value", head + "  eq: {effect: check, kind: equal, operands: [{expected: 0, counts: least}]}", "", "counts belongs to a count"},
		{"failure that passes through a value", head + "  eq: {effect: check, kind: equal, never_accepts: [a.F]}", "", "never_accepts belongs to"},
		{"members of no chain", head + "  eq: {effect: step, members: same}", "", "members needs yields"},
		{"option by type", head + "  m: {effect: double, options: [{at: {argument: x}, type: failure, then: {sets: failure, operands: [{result: x}]}}]}", "", ""},
		{"option by type and value", head + "  m: {effect: double, options: [{at: {argument: x}, type: list, is: [a], then: {sets: value}}]}", "", "for values, for one type"},
		{"alternative for a failure", head + "  m: {takes: {types: [failure]}, effect: double}", "", "only an option asks"},
		{"operand for a failure", head + "  m: {effect: check, kind: equal, operands: [{expected: 0, type: failure}]}", "", "only an option asks"},
		{"other arguments", head + "  m: {effect: step, operands: [{arguments: {rest: 0}, others: fail}]}", "", ""},
		{"other arguments than in a call", head + "  m: {effect: check, kind: interaction, operands: [{call: 1, others: expected}]}", "", ""},
		{"other calls of a double", head + "  m: {effect: double, others: ignored}", "", ""},
		{"other calls of a check", head + "  m: {effect: check, kind: interaction, others: ignored}", "", "others belongs to a double"},
		{"other values", head + "  m: {effect: check, kind: equal, operands: [{expected: 0, others: fail}]}", "", "others belongs to"},
		{"others in some way", head + "  m: {effect: step, operands: [{arguments: 0, others: sometimes}]}", "", "others is fail or expected"},
		{"one call", head + "  m: {effect: double, sets: failure, once: true}", "", ""},
		{"one call of several results", head + "  m: {effect: double, sets: results, once: true}", "", "once belongs to"},
		{"value for a while", head + "  m: {effect: double, replaces: {argument: 0}, during: block, gives: a, members: same}", "", ""},
		{"check that gives", head + "  m: {effect: check, kind: equal, gives: a}", "", "gives belongs to"},
		{"record of a check", head + "  m: {effect: check, kind: equal, returns: record}", "", "only a step returns the record"},
		{"scalar identity", head + "  eq: {effect: check, kind: identity, compares: [same_value]}", "", ""},
		{"not structural equality", head + "  eq: {effect: check, kind: equal, compares: [same_value]}", "", "same_value belongs"},
		{"no normalization", head + "  eq: {effect: check, kind: identity, compares: [same_value, normalized]}", "", "same_value belongs"},
		{"equality of the type", head + "  eq: {effect: check, kind: equal, compares: [deep, method]}", "", ""},
		{"two equalities", head + "  eq: {effect: check, kind: equal, compares: [own, method]}", "", "exclude each other"},
		{"position and label", head + "  eq: {effect: check, kind: equal, operands: [{expected: [0, want]}]}", "", "names in takes gives the position"},
		{"names of the parameters", head + "  eq: {takes: {names: [want, got]}, effect: check, kind: equal, subject: {argument: 1}, operands: [{expected: 0}]}", "", ""},
		{"a name twice", head + "  eq: {takes: {names: [want, want]}, effect: check, kind: equal, operands: [{expected: 0}]}", "", "every parameter once"},
		{"fewer names than types", head + "  eq: {takes: {names: [want], types: [any, text]}, effect: check, kind: equal, operands: [{expected: 0}]}", "", "every parameter once"},
		{"overload with a matcher", head + "  that: {takes: {types: [any, matcher]}, effect: check, operands: [{matcher: 1, group: m}]}", "", ""},
		{"overload with a matcher of no group", head + "  that: {takes: {types: [matcher]}, effect: check, operands: [{matcher: 1, group: m}]}", "", "names its group"},
		{"option by the name of a constant", head + "  eq: {effect: check, kind: equal, options: [{at: {argument: 1}, is: [{name: a.B.C}], then: {compares: [ignores_case]}}]}", "", ""},
		{"option by a short name", head + "  eq: {effect: check, kind: equal, options: [{at: {argument: 1}, is: [{name: C}], then: {compares: [ignores_case]}}]}", "", "full name of a constant"},
		{"operand by the name of a constant", head + "  eq: {effect: check, kind: equal, operands: [{expected: {value: {name: a.B.C}}}]}", "", "only an option"},
		{"elements by the equality of their type", head + "  eq: {effect: check, kind: equal, compares: [ignores_order, elements, method]}", "", ""},
		{"elements and what is inside them", head + "  eq: {effect: check, kind: equal, compares: [deep, elements]}", "", "deep and elements exclude"},
		{"view of the checks after a step", head + "  eq: {effect: step, view: size, each: true}", "", ""},
		{"view of a double", head + "  eq: {effect: double, view: size}", "", "has a view"},
		{"argument with open completion", head + "  eq: {effect: check, use: holds_checks, open_completion: true, subject: {argument: 0}, operands: [{limit: 1}]}", "", ""},
		{"block with open completion", head + "  eq: {effect: check, use: holds_checks, open_completion: true, subject: block}", "", "open_completion needs"},
		{"comparison with open completion", head + "  eq: {effect: check, use: holds_checks, open_completion: true, subject: {argument: 0}, operands: [{expected: 1}]}", "", "open_completion needs"},
		{"value with open completion", head + "  eq: {effect: check, kind: equal, open_completion: true}", "", "open_completion belongs to"},
		{"checks of what was thrown", head + "  eq: {effect: check, use: must_fail, settles: failure, yields: c}", "", ""},
		{"same size of an equality", head + "  eq: {effect: check, kind: equal, compares: [same_size]}", "", "same_size belongs to"},
		{"own equality", head + "  eq: {effect: check, kind: equal, compares: [own]}", "", ""},
		{"zero is empty", head + "  hollow: {effect: check, kind: empty, zero: true}", "", ""},
		{"zero is falsy", head + "  hollow: {effect: check, kind: falsy, zero: true}", "", "zero belongs to"},
		{"failure of the framework", strings.Replace(head, "[go]", "[py]\nderives: {\"m.A\": \"m.B\", \"m.B\": \"builtins.Exception\"}", 1) + "  eq: {effect: check, kind: equal}", "", ""},
		{"failure from nowhere", strings.Replace(head, "[go]", "[py]\nderives: {\"m.A\": \"m.B\"}", 1) + "  eq: {effect: check, kind: equal}", "", "m.A does not lead to"},
		{"failure that is its own base", strings.Replace(head, "[go]", "[py]\nderives: {\"m.A\": \"m.B\", \"m.B\": \"m.A\"}", 1) + "  eq: {effect: check, kind: equal}", "", "m.A does not lead to"},
		{"one base from nowhere", strings.Replace(head, "[go]", "[py]\nderives: {\"m.A\": [\"builtins.Exception\", \"m.B\"]}", 1) + "  eq: {effect: check, kind: equal}", "", "m.A does not lead to"},
		{"applied member", head + "  eq: {effect: check, use: must_fail, subject: {argument: 0, member: a, applied: true}}", "", "a member is not applied"},
		{"skip that returns", head + "  skip: {effect: skip, failure: end_function}", "", ""},
		{"skip that throws", head + "  skip: {effect: skip, failure: throw, throws: a.Skipped}", "", ""},
		{"skip that does not say how it leaves", strings.Replace(head, "names:", "failure: throw\nnames:", 1) + "  skip: {effect: skip}", "", "a skip says by its failure"},
		{"skip that stays", head + "  skip: {effect: skip, failure: record}", "", "a skip says by its failure"},
		{"option by a part of a text", "", head + "  T: {registers: test, by: call, options: [{at: {argument: 0}, matches: ^x, then: {modifies: [skip]}}]}", ""},
		{"option by no pattern", "", head + "  T: {registers: test, by: call, options: [{at: {argument: 0}, matches: (, then: {modifies: [skip]}}]}", "matches: error parsing"},
		{"option by a text and a part", "", head + "  T: {registers: test, by: call, options: [{at: {argument: 0}, is: [x], matches: x, then: {modifies: [skip]}}]}", "or for a pattern"},
		{"unknown number", head + "  eq: {effect: step, operands: [{count: none, counts: unknown}]}", "", ""},
		{"unknown number in a place", head + "  eq: {effect: step, operands: [{count: 0, counts: unknown}]}", "", "in no place"},
		{"number in no place", head + "  eq: {effect: step, operands: [{count: none}]}", "", "in no place"},
		{"like nothing", head + "  eq: {effect: check, kind: equal}\nlike: b", "", `no file before this one is "b"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, err := load(tables(map[string]string{"checks/a.yaml": c.checks, "lifecycle/a.yaml": c.lifecycle}), ".")
			if c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
				t.Fatalf("got error %v, want %q", err, c.err)
			}
		})
	}
}

func TestOperandOptions(t *testing.T) {
	for name, text := range map[string]string{
		"check.yaml": "tolerance: 2\nunit: relative",
		"check.json": `{"tolerance":2,"unit":"relative"}`,
	} {
		for _, key := range []string{"unit", "units"} {
			doc, err := docload.Decode(docload.Source{Name: name, Data: []byte(strings.Replace(text, "unit", key, 1))})
			if err != nil {
				t.Fatal(err)
			}
			var operand Operand
			err = docload.Into(doc, &operand)
			if key == "unit" {
				if err != nil || operand.Role != AsTolerance || operand.Unit != "relative" || len(operand.At) != 1 || operand.At[0].Position != 2 {
					t.Errorf("%s: operand %+v, error %v", name, operand, err)
				}
			} else if problem, ok := err.(docload.Error); !ok || problem.Span != doc.Object[key].Span || !strings.Contains(problem.Message, key) {
				t.Errorf("%s: expected error at %s, got %v", name, key, err)
			}
		}
	}
}

func TestLikeRestatesOnlyWhatDiffers(t *testing.T) {
	t.Parallel()
	s, err := load(tables(map[string]string{
		"checks/a.yaml": "framework: a\nsurfaces: [go]\nbind: [{import: a}]\nnames:\n  snap: {effect: check, kind: snapshot, failure: record}\n  eq: {effect: check, kind: equal}\n",
		"checks/b.yaml": "framework: b\nsurfaces: [go]\nbind: [{import: b}]\nlike: a\nnames:\n  snap: {failure: throw}\n",
	}), ".")
	if err != nil {
		t.Fatal(err)
	}
	a, b := s.Tables()[0].Checks, s.Tables()[1].Checks
	if a["snap"][0].Failure != "record" || b["snap"][0].Failure != "throw" || b["snap"][0].Kind != Snapshot || b["eq"][0].Kind != Equal {
		t.Fatalf("got %+v and %+v", a["snap"], b["snap"])
	}
}

func TestNegateIsItsOwnInverse(t *testing.T) {
	t.Parallel()
	want := map[Kind]struct {
		opposite Kind
		ok       bool
	}{
		Equal:       {NotEqual, true},
		NotEqual:    {Equal, true},
		Identity:    {Nonidentity, true},
		Nonidentity: {Identity, true},
		Truthy:      {Falsy, true},
		Falsy:       {Truthy, true},
		Absent:      {Present, true},
		Present:     {Absent, true},
		Empty:       {Nonempty, true},
		Nonempty:    {Empty, true},
		Lt:          {Ge, true},
		Ge:          {Lt, true},
		Le:          {Gt, true},
		Gt:          {Le, true},
		Within:      {Outside, true},
		Outside:     {Within, true},
		Contains:    {Excludes, true},
		Excludes:    {Contains, true},
		HasKey:      {LacksKey, true},
		LacksKey:    {HasKey, true},
		OneOf:       {NoneOf, true},
		NoneOf:      {OneOf, true},
		Subset:      {Subset, false},
		Superset:    {Superset, false},
		Prefix:      {Prefix, false},
		Suffix:      {Suffix, false},
		Pattern:     {Pattern, false},
		Type:        {Type, false},
		Variant:     {Variant, false},
		Predicate:   {Predicate, false},
		Throws:      {Throws, false},
		Interaction: {Interaction, false},
		Snapshot:    {Snapshot, false},
		Unmodeled:   {Unmodeled, false},
	}
	values := Kind("").Values()
	seen := make(map[Kind]bool, len(values))
	for _, name := range values {
		k := Kind(name)
		if seen[k] {
			t.Fatalf("duplicate kind %q in Kind.Values()", k)
		}
		seen[k] = true
		expected, exists := want[k]
		if !exists {
			t.Fatalf("missing fixed truth entry for kind %q", k)
		}
		opposite, ok := k.Negate()
		if opposite != expected.opposite || ok != expected.ok {
			t.Errorf("%s.Negate() = (%s, %v), want (%s, %v)", k, opposite, ok, expected.opposite, expected.ok)
		}
		if ok {
			if back, backOK := opposite.Negate(); !backOK || back != k || opposite == k {
				t.Errorf("%s negates to %s and back to %s (ok=%v)", k, opposite, back, backOK)
			}
		}
	}
	if len(seen) != len(want) {
		t.Fatalf("fixed negation table covers %d kinds, want %d unique kinds", len(want), len(seen))
	}
}

func TestNamesForTheResolver(t *testing.T) {
	set, err := load(tables(map[string]string{
		"checks/a.yaml":    "framework: a\nsurfaces: [go]\nbind: [{import: m}, {base: m.Case}, {provided: m.Scope}, {import: h, space: macro}]\nnames:\n  eq: {effect: check, kind: equal}\n",
		"lifecycle/a.yaml": "framework: a\nsurfaces: [go]\nbind: [{ambient: true}]\nnames:\n  it: {registers: test, by: call}\n  Fact: {registers: test, by: annotation}\n",
	}), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		surface, module, member string
		found, macro            bool
	}{
		{"go", "m", "eq", true, false},
		{"go", "n", "eq", false, false},
		{"go", "m", "it", false, false},
		{"py", "m", "eq", false, false},
		{"go", "h", "eq", true, true},
		{"go", "m.Case", "eq", true, false},
		{"go", "m.Scope", "eq", true, false},
		{"go", "m.Other", "eq", false, false},
	} {
		if found, macro := set.Supplies(c.surface, c.module, c.member); found != c.found || macro != c.macro {
			t.Errorf("%+v: got %v, %v", c, found, macro)
		}
	}
	if !set.Ambient("go", "it") || set.Ambient("go", "eq") {
		t.Error("Ambient does not follow the ambient binding")
	}
	if r := set.Registrations("go"); len(r) != 1 || r[0].From[0].Name != "Fact" {
		t.Errorf("got %d registrations", len(r))
	}
}

func TestHeaderSpeaksForTheRows(t *testing.T) {
	t.Parallel()
	s, err := load(tables(map[string]string{
		"checks/a.yaml": "framework: a\nsurfaces: [go]\nbind: [{import: a}]\nfailure: throw\nthrows: a.Failed\nnames:\n  eq: {effect: check, kind: equal}\n  own: {effect: check, kind: equal, failure: record}\n  size: {effect: size}\n  same: eq\n",
		"checks/b.yaml": "framework: b\nsurfaces: [go]\nbind: [{import: b}]\nlike: a\nthrows: b.Failed\n",
		"checks/c.yaml": "framework: c\nsurfaces: [go]\nbind: [{import: c}]\nlike: a\nfailure: end_test\n",
	}), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		table                 int
		name, failure, throws string
	}{
		{0, "eq", "throw", "a.Failed"},
		{0, "same", "throw", "a.Failed"},
		{0, "own", "record", ""},
		{0, "size", "", ""},
		{1, "eq", "throw", "b.Failed"},
		{2, "eq", "end_test", ""},
		{2, "own", "record", ""},
	} {
		if r := s.Tables()[c.table].Checks[c.name][0]; r.Failure != c.failure || r.Throws != c.throws {
			t.Errorf("%+v: got %q and %q", c, r.Failure, r.Throws)
		}
	}
}

func TestEveryFileReportsItsError(t *testing.T) {
	t.Parallel()
	const head = "framework: a\nsurfaces: [go]\nbind: [{import: m}]\nnames:\n"
	_, err := load(tables(map[string]string{
		"checks/a.yaml":    head + "  eq: {effect: check}\n",
		"checks/b.yaml":    head + "  eq: {effect: check, kind: equal}\n",
		"lifecycle/c.yaml": head + "  T: {registers: rows, by: call}\n",
	}), ".")
	if err == nil || !strings.Contains(err.Error(), "checks/a.yaml") || !strings.Contains(err.Error(), "lifecycle/c.yaml") || strings.Contains(err.Error(), "checks/b.yaml") {
		t.Errorf("got %v", err)
	}
}

// Who reads a project asks which files the runners read their settings from.
func TestConfigures(t *testing.T) {
	t.Parallel()
	for file, want := range map[string]bool{"pytest.ini": true, "shop/pyproject.toml": true, "pytest.ini/a.txt": false, "README.md": false} {
		if got := Builtin().Configures(file); got != want {
			t.Errorf("%s: got %t", file, got)
		}
	}
}
