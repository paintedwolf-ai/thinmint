package index

import (
	"crypto/sha256"
	"fmt"
	"hash"

	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// declarationHash identifies what the source of a test says. Comments, layout
// and the place in the file have no part in it.
func declarationHash(t *lifecycle.Test) [32]byte {
	h := sha256.New()
	digest(h, t.Declaration)
	if t.Body.Valid() && !inside(t.Body, t.Declaration) {
		digest(h, t.Body)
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
