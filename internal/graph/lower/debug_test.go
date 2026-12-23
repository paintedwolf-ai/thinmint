package lower

import (
	"fmt"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func TestDebugOfTheOpenControl(t *testing.T) {
	defer t.Fail()
	src := "def deep(u):\n    u['n'] = 2\n\n\ndef rename(u):\n    deep({})\n\n\ndef test_a():\n    u = {'n': 1}\n    rename(u)\n    if u['n'] == 1:\n        return\n"
	s, _ := language.ForPath("test_a.py")
	tree, _ := syntax.Parse("test_a.py", s, []byte(src))
	set := frameworks.Builtin()
	l := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
	tests, _, _ := l.File(tree)
	l.summaries.Range(func(k, v any) bool {
		x := v.(*summary)
		fmt.Printf("SUM %s %q %+v\n", k.(summarized).fn.Name(), k.(summarized).runner, *x)
		return true
	})
	for _, c := range []string{"deep"} {
		var visit func(syntax.Node)
		visit = func(n syntax.Node) {
			if n.Kind() == syntax.Call && n.One(syntax.PartCallee).Kind() == syntax.Name && n.One(syntax.PartCallee).Name() == c {
				f, ok, a := l.Functions(n.One(syntax.PartCallee))
				e, row := l.Read(nil, nil, n)
				fmt.Println("CALL", c, len(f), ok, a, row, len(e.Steps))
			}
			for _, x := range n.Children() {
				visit(x)
			}
		}
		visit(tree.Root())
	}
	for _, x := range tests {
		for _, u := range x.Unknowns {
			fmt.Println("UNKNOWN", u.Reason, u.Site.Line)
		}
		for _, p := range x.Paths {
			fmt.Println("PATH", p.Unknown, len(p.Exits))
			for _, e := range p.Exits {
				fmt.Println("  EXIT", e.Kind)
			}
		}
		for _, v := range x.Values {
			fmt.Printf("VALUE %s %q unknown=%v line=%d deps=%d\n", v.Kind, v.Raw, v.Unknown, v.Line, len(v.Deps))
		}
	}
}
