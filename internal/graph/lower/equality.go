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
	for x := v; of == nil && x.Origin != nil && x.Origin.Returned != nil && len(x.Origin.Results) > 0 && x == x.Origin.Results[0]; {
		x = x.Origin.Returned // what a call gave is what its function made
		of = w.about[x].instance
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
