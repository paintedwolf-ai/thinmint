package lifecycle

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

type handleQueries struct {
	*double
	types int
}

func (p *handleQueries) Type(n syntax.Node) resolve.Identity {
	p.types++
	return p.double.Type(n)
}

func TestPossibleHandleQueries(t *testing.T) {
	t.Parallel()
	const tests = `framework: sample
surfaces: [py]
bind: [{import: toolkit}]
names:
  spec: {registers: test, by: call, title: {argument: 0}, body: {argument: 1}}
`
	const hooks = `framework: sample
bind: [{provided: token}]
names:
  cleanup: {registers: hook, by: call, when: after, each: test, order: reversed, body: {argument: 0}}
`
	for _, c := range []struct {
		surface, module string
		queries, gaps   int
	}{
		{"go", "token", 0, 0},
		{"py", "other", 1, 0},
		{"py", "token", 1, 1},
	} {
		set := lifecycleTables(t, tests, hooks+"surfaces: ["+c.surface+"]\n")
		body := arrow(nil, st.Call(st.Name("opaque"), st.Name("value")))
		call := st.Call(dotted("api.spec"), text("active"), body)
		tree := st.File(t, st.Surface(t, "py"), "spec.py", call)
		p := &handleQueries{double: &double{
			trees:   map[string]*syntax.Tree{"spec.py": tree},
			imports: map[string]string{"api": "toolkit", "value": c.module},
		}}
		found, open := discover(p, set, nil, tree)
		if len(open) != 0 || len(found) != 1 || len(found[0].Gaps) != c.gaps || p.types != c.queries {
			t.Errorf("%+v: tests %q, open %v, type queries %d", c, under(found), open, p.types)
		}
	}
}
