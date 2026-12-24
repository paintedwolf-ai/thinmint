package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A function summary must hold for every caller. Prove the receivers
// built-in at the call itself, without relying on parameter annotations.
func mayDispatch(s checks.Step) bool {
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
		for _, arg := range s.At.All(syntax.PartArguments) {
			n := arg.One(syntax.PartValue)
			if arg.Attr(syntax.AttrSpread) != "" || !n.Valid() {
				return true
			}
			if s.Row.Effect == "text" || arg.Label() != "" {
				if n.Kind() != syntax.Literal {
					return true
				}
			} else if !builtinSequenceLiteral(n) {
				return true
			}
		}
	}
	return false
}

func builtinSequenceLiteral(n syntax.Node) bool {
	return n.Valid() && (n.Kind() == syntax.Collection || n.Kind() == syntax.Literal && n.Literal().Form == "text")
}

// A collection supplies its own length but rendering it may still
// invoke methods on the elements. A built-in string is safe for both.
func (w *knowledge) builtinReceiver(s checks.Step, result *graph.Value) bool {
	v := result.SizeOf
	if s.Row.Effect == "text" && len(result.Origin.Arguments) == 1 && len(s.Gaps) == 0 && !open(s) {
		v = result.Origin.Arguments[0]
	}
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
	if s.Row.Effect != "size" {
		return false
	}
	if v.Kind == "comprehension" {
		return v.Type == collectionKind || v.Type == "object"
	}
	return v.Kind == collectionKind
}
