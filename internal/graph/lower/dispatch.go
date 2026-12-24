package lower

import (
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
