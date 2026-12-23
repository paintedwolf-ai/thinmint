package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// comparesItself notes how a value takes the comparison if a check compares it
// with itself, or with what it may still be.
func (w *knowledge) comparesItself(c *graph.Check) {
	if c.Kind != string(frameworks.Equal) || len(c.Operands) != 2 {
		return
	}
	v, o := c.Operands[0], c.Operands[1]
	if v == o || v.MayStillBe(o) {
		v.Equality = w.equality(v)
	}
}

// equality says how a value compares with itself. An object of a class of the
// project that defines no equality is compared by identity, where the language
// names the methods that define one.
func (w *knowledge) equality(v *graph.Value) graph.Equality {
	if v.Type != "" || w.about[v].literal != nil || v.Kind == collectionKind || v.Kind == "closure" || v.Kind == "float" {
		return graph.EqualityOfType
	}
	of := w.about[v].instance
	if from := w.about[v].from; of == nil && from.Valid() && from.Kind() == syntax.Call {
		of = w.madeBy(from, maxDepth)
	}
	methods := w.rules.OperatorUser[string(syntax.OpEq)]
	if of == nil || of.Outcome != resolve.Definite || of.Decl.Kind() != syntax.Class || len(methods) == 0 {
		return graph.EqualityUnknown
	}
	classes, outside, assumed := w.names.Lineage(of.Decl)
	if len(outside) > 0 || len(assumed) > 0 {
		return graph.EqualityUnknown
	}
	for _, class := range classes {
		if len(class.All(syntax.PartAnnotations)) > 0 {
			return graph.EqualityUnknown // it can add a method
		}
	}
	for _, name := range methods {
		switch id := w.names.Named(*of, name); {
		case id.Outcome == resolve.Definite:
			return graph.EqualityDefined
		case !id.Lacks():
			return graph.EqualityUnknown
		}
	}
	return graph.EqualityIdentity
}

// madeBy is the class of the object that a call makes, itself or in the one
// function that it calls. It is nil if any way through can give something else.
func (w *knowledge) madeBy(call syntax.Node, depth int) *resolve.Identity {
	if id := w.names.Type(call); id.Exact() && len(id.Assumed) == 0 {
		return &id
	}
	fns, complete, assumed := w.names.Functions(call.One(syntax.PartCallee))
	if !complete || len(fns) != 1 || len(assumed) > 0 || depth == 0 {
		return nil
	}
	fn := fns[0]
	items := fn.One(syntax.PartBody).All(syntax.PartItems)
	if fn.Has(syntax.IsAsync) || fn.Has(syntax.IsGenerator) || len(items) == 0 || items[len(items)-1].Kind() != syntax.Exit {
		return nil
	}
	var of *resolve.Identity
	same := true
	var walk func(syntax.Node)
	walk = func(n syntax.Node) {
		switch {
		case !same, n.Kind() == syntax.Function, n.Kind() == syntax.Lambda, n.Kind() == syntax.Class:
			return
		case n.Kind() == syntax.Yield:
			same = false
			return
		case n.Kind() == syntax.Exit && n.Attr(syntax.AttrForm) == byReturn:
			var id *resolve.Identity
			if v := n.One(syntax.PartValue); v.Valid() && v.Kind() == syntax.Call {
				id = w.madeBy(v, depth-1)
			}
			same = id != nil && (of == nil || of.Decl == id.Decl)
			of = id
			return
		}
		for _, c := range n.Children() {
			walk(c)
		}
	}
	walk(fn.One(syntax.PartBody))
	if !same {
		return nil
	}
	return of
}
