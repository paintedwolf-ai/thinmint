package lifecycle

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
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
