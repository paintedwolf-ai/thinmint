package index

import (
	"crypto/sha256"
	"fmt"
	"hash"

	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// declarationHash identifies what the source of a test says. Layout and the place
// in the file have no part in it, and neither has a comment, unless it states
// something: the output of an example, or when the test is built.
func declarationHash(t *lifecycle.Test) [32]byte {
	h := sha256.New()
	digest(h, t.Declaration)
	if t.Body.Valid() && !inside(t.Body, t.Declaration) {
		digest(h, t.Body)
	}
	if t.Prints != nil {
		fmt.Fprintf(h, " prints %q %t", t.Prints.Text, t.Prints.AnyOrder)
	}
	for n := t.Declaration; n.Valid(); n = n.Parent() {
		branch := n.Parent()
		if n.Kind() != syntax.Arm || !branch.Valid() || branch.Attr(syntax.AttrDecided) != "build" {
			continue
		}
		for _, arm := range branch.All(syntax.PartArms) {
			fmt.Fprintf(h, " built %t ", arm == n)
			if when := arm.One(syntax.PartTest); when.Valid() {
				digest(h, when)
			}
		}
	}
	return [32]byte(h.Sum(nil))
}

func digest(h hash.Hash, n syntax.Node) {
	fmt.Fprintf(h, "%s%s", n.Kind(), n.Attributes())
	switch k := n.Kind(); {
	case k == syntax.Loss, (k == syntax.Opaque || k == syntax.Literal) && !n.Has(syntax.IsComplete):
		fmt.Fprintf(h, " %q", n.Tree().Source(n.Span()))
	}
	for _, p := range n.Parts() {
		fmt.Fprintf(h, " %s(", p)
		for _, c := range n.All(p) {
			digest(h, c)
			fmt.Fprint(h, ",")
		}
		fmt.Fprint(h, ")")
	}
}

func inside(n, outer syntax.Node) bool {
	for ; n.Valid(); n = n.Parent() {
		if n == outer {
			return true
		}
	}
	return false
}
