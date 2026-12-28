package lifecycle

import (
	"crypto/sha256"
	"fmt"
	"hash"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// SourceHash identifies what the source of a test says. Layout and the place
// in the file have no part in it, and neither has a comment, unless it states
// something: the output of an example, or when the test is built.
func (t *Test) SourceHash() [32]byte {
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

// literalHash identifies one locally written row, including the key of
// a map entry even when the loop binds only the value. Nil means open.
func (r *reader) literalHash(row Row, decl syntax.Node) *[32]byte {
	n := row.At
	if len(row.Cells) != 1 || row.Cells[0].Value != n || !n.Valid() || n.Kind() != syntax.Collection || n.Tree() != decl.Tree() {
		return nil
	}
	entry := n.Parent()
	if !entry.Valid() || entry.Kind() != syntax.Entry || entry.One(syntax.PartValue) != n || entry.Attr(syntax.AttrSpread) != "" {
		return nil
	}
	table := entry.Parent()
	if !table.Valid() || table.Kind() != syntax.Collection || !literalCell(n) {
		return nil
	}
	if key := entry.One(syntax.PartKey); key.Valid() && !literalCell(key) {
		return nil
	}
	h := sha256.New()
	fmt.Fprintf(h, "table %q ", table.Attr(syntax.AttrForm))
	if name := row.Cells[0].Name; name != "" {
		fmt.Fprintf(h, "binding %q ", name)
	}
	if typ := table.One(syntax.PartType); typ.Valid() {
		sum, ok := r.tableTypes[typ]
		if !ok {
			if r.tableTypes == nil {
				r.tableTypes = make(map[syntax.Node][32]byte)
			}
			part := sha256.New()
			digest(part, typ)
			sum = [32]byte(part.Sum(nil))
			r.tableTypes[typ] = sum
		}
		h.Write(sum[:])
	}
	digest(h, entry)
	return (*[32]byte)(h.Sum(nil))
}

// FunctionName identifies the syntax of an anonymous function. It says
// nothing about the values the function closes over.
func FunctionName(n syntax.Node) string {
	h := sha256.New()
	digest(h, n)
	return fmt.Sprintf("%x", h.Sum(nil))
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
