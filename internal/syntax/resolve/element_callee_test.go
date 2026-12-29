package resolve

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func TestEmptyTagElementPrototype(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"shop.jsx", "shop.tsx"} {
		t.Run(file, func(t *testing.T) {
			p := project(t, nil, map[string]string{
				file: "const p = (<></>).prototype;\n",
			})
			tree, ok := p.Tree(file)
			if !ok {
				t.Fatalf("missing tree for %s", file)
			}
			var member syntax.Node
			var find func(syntax.Node)
			find = func(n syntax.Node) {
				if n.Kind() == syntax.Member && n.One(syntax.PartName).Name() == "prototype" {
					member = n
					return
				}
				for _, c := range n.Children() {
					find(c)
				}
			}
			find(tree.Root())
			if !member.Valid() {
				t.Fatalf("%s: did not find prototype member", file)
			}
			obj := member.One(syntax.PartObject)
			if !obj.IsElement() {
				t.Fatalf("%s: expected element object, got kind %s", file, obj.Kind())
			}
			q := p.query()
			if decl, shared := q.sharedBy(member); shared || decl.Valid() {
				t.Errorf("%s: sharedBy = (%v, %t), want (invalid, false)", file, decl, shared)
			}
			if id := q.identity(obj); id.Outcome != Unknown {
				t.Errorf("%s: identity(element) = %v (%s), want Unknown", file, id.Outcome, id.Reason)
			}
		})
	}
}
