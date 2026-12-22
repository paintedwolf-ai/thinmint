package lifecycle

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

const memberRows = `framework: two
surfaces: [js, py]
bind: [{base: plugin.Suite}]
names:
  Test: {registers: test, by: convention, convention: {prefix: Test, kind: member}}
  SetupTest: {registers: hook, by: convention, convention: {kind: member}, when: before, each: test}
`

const memberSuite = `framework: two
surfaces: [js, py]
bind: [{import: plugin}]
names:
  Suite: {registers: suite, by: base}
`

const functionRows = `framework: one
surfaces: [js, py]
bind: [{ambient: true}]
names:
  Test: {registers: test, by: convention, convention: {prefix: Test, kind: function}}
`

func TestMembersDeclaredOutsideTheirClass(t *testing.T) {
	t.Parallel()
	method := func(name, of string) *syntax.Draft {
		return with(st.Func(name, st.Name(name)), st.P(syntax.PartReceiver, st.N(syntax.Parameter, st.P(syntax.PartTarget, st.Name("s")), st.P(syntax.PartType, st.Name(of)))))
	}
	for name, c := range map[string]struct {
		base   []*syntax.Draft
		want   string
		before string
	}{
		"a suite":       {[]*syntax.Draft{dotted("plugin.Suite")}, "Shop/TestA runs, TestB runs", "SetupTest"},
		"another class": {nil, "TestB runs", ""},
	} {
		for _, surface := range []string{"js", "py"} {
			tree := st.File(t, st.Surface(t, surface), "a", class("Shop", c.base), method("SetupTest", "Shop"), method("TestA", "Shop"), st.Func("TestB"))
			tests, _ := discover(&double{imports: map[string]string{"plugin": "plugin"}}, chainTables(t, memberRows, memberSuite, functionRows), tree)
			if got := summary(tests); got != c.want {
				t.Errorf("%s in %s: got %q", name, surface, got)
			}
			if got := order(tests[0].Before); !strings.EqualFold(got, c.before) {
				t.Errorf("%s in %s: got before %q", name, surface, got)
			}
		}
	}
}

// A test that is found through an assumption is still a test, and says so.
func TestAnAssumptionIsKept(t *testing.T) {
	t.Parallel()
	guess := []resolve.Assumption{{Reason: "the package has the name that its path ends with", Name: "plugin"}}
	handle := functionRows[:strings.Index(functionRows, "  Test:")] + "  Test: {registers: test, by: convention, convention: {prefix: Test, kind: function, parameter: plugin.T}}\n"
	typed := with(st.Func("TestA"), st.P(syntax.PartParameters, st.N(syntax.Parameter, st.P(syntax.PartTarget, st.Name("t")), st.P(syntax.PartType, dotted("plugin.T")))))
	call := st.Call(dotted("plugin.test"), text("TestA"), arrow(nil))
	method := with(st.Func("TestA"), st.P(syntax.PartReceiver, st.N(syntax.Parameter, st.P(syntax.PartTarget, st.Name("s")), st.P(syntax.PartType, st.Name("Shop")))))
	for name, c := range map[string]struct {
		items   []*syntax.Draft
		assumed []resolve.Assumption
	}{
		"by a parameter's type":   {[]*syntax.Draft{typed}, guess},
		"by a call":               {[]*syntax.Draft{call}, guess},
		"by a base":               {[]*syntax.Draft{class("Shop", []*syntax.Draft{dotted("plugin.Suite")}), method}, guess},
		"nothing assumed, a type": {[]*syntax.Draft{typed}, nil},
		"nothing assumed, a call": {[]*syntax.Draft{call}, nil},
	} {
		for _, surface := range []string{"js", "py"} {
			tree := st.File(t, st.Surface(t, surface), "a", c.items...)
			tests, _ := discover(&double{assumed: c.assumed, imports: map[string]string{"plugin": "plugin"}}, chainTables(t, memberRows, memberSuite, handle, optionRows), tree)
			if len(tests) != 1 || !tests[0].Runs.Runs || !slices.Equal(tests[0].Assumed, c.assumed) {
				t.Errorf("%s in %s: got %+v", name, surface, tests)
			}
		}
	}
}
