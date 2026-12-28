package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Summaries have no reading and must hold for every caller. A direct
// call can also use the values already read from its arguments.
func mayDispatch(s checks.Step, r *reading) bool {
	if !s.Row.Dispatches {
		return false
	}
	switch s.Row.Effect {
	case "size":
		return !builtinSequenceLiteral(s.Subject.Node)
	case "quantifier":
		// Obtaining a built-in iterator is insufficient. Testing the
		// truth of each element may also invoke user code.
		n := s.Subject.Node
		if !builtinSequenceLiteral(n) {
			return true
		}
		for _, item := range n.All(syntax.PartEntries) {
			if item.Kind() != syntax.Entry || item.Attr(syntax.AttrSpread) != "" {
				return true
			}
			value := item.One(syntax.PartKey)
			if !value.Valid() {
				value = item.One(syntax.PartValue)
			}
			if !value.Valid() || value.Kind() != syntax.Literal && value.Kind() != syntax.Collection {
				return true
			}
		}
	default:
		for i, arg := range s.At.All(syntax.PartArguments) {
			n := arg.One(syntax.PartValue)
			if arg.Attr(syntax.AttrSpread) != "" || !n.Valid() {
				return true
			}
			switch {
			case s.Row.Iterates == "numbers" || s.Row.Iterates == "first" && (i > 0 || arg.Label() != ""):
				if !builtinIndex(n, r) {
					return true
				}
			case s.Row.Effect == "text" || arg.Label() != "":
				if n.Kind() != syntax.Literal {
					return true
				}
			case !builtinSequenceLiteral(n) && (r == nil || !r.builtinSequence(r.values[n], false)):
				return true
			}
		}
	}
	return false
}

// A size result is an integer even when obtaining it involved a user method.
func builtinIndex(n syntax.Node, r *reading) bool {
	if n.Kind() == syntax.Literal && n.Literal().Number == "integer" {
		return true
	}
	if r == nil {
		return false
	}
	v := r.values[n]
	return v != nil && !v.Unknown && (v.SizeInput() != nil || r.isInteger(v))
}

func builtinSequenceLiteral(n syntax.Node) bool {
	return n.Valid() && (n.Kind() == syntax.Collection || n.Kind() == syntax.Literal && n.Literal().Form == "text")
}

// A collection supplies its own length but rendering it may still
// invoke methods on the elements. A built-in string is safe for both.
func (w *knowledge) builtinSequence(v *graph.Value, textOnly bool) bool {
	if v == nil || v.Unknown {
		return false
	}
	if op := v.Origin; op != nil && !op.Unknown && op.Summary != nil && op.Summary.Complete && op.Returned != nil && !op.Returned.Unknown {
		v = op.Returned
	}
	if v.Kind == expressionKind && v.Name == "*" && len(v.Args) == 2 {
		sequence, _, ok := w.repetition(v.Args[0], v.Args[1])
		if !ok {
			return false
		}
		v = sequence
	}
	if l := w.about[v].literal; l != nil && l.Form == "text" {
		return true
	}
	if textOnly {
		return false
	}
	if v.Kind == "comprehension" {
		return v.Type == collectionKind || v.Type == "object"
	}
	return v.Kind == collectionKind
}
