package lower

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// instanceOf evaluates a resolved type-check comparison (such as Python
// builtins.isinstance) when both the subject's runtime type and the target
// class(es) have definite, unshadowed, non-overridden semantics.
func (t truths) instanceOf(p *path, of *verdictOf) (is, known bool) {
	if t.replaced || of == nil || of.step.Kind != frameworks.Type {
		return false, false
	}
	if len(of.step.Unknown) > 0 || len(of.step.Gaps) > 0 {
		return false, false
	}
	if of.step.Row == nil || of.step.Row.TypeMatch != "subtype" {
		return false, false
	}
	if of.subject == nil || len(of.operands) != 1 || of.operands[0] == nil || len(of.step.Operands) != 1 {
		return false, false
	}
	subj := t.on(p, of.subject)
	if subj == nil || subj.Double || t.about[subj].answers {
		return false, false
	}
	v := t.matchesTarget(p, subj, of.operands[0], of.step.Operands[0].Node)
	switch v {
	case yes:
		return !of.step.Negated, true
	case no:
		return of.step.Negated, true
	}
	return false, false
}

// matchesTarget evaluates whether subj is an instance of target (which may be a
// single class or a tuple of classes).
func (t truths) matchesTarget(p *path, subj, targetVal *graph.Value, targetNode syntax.Node) verdict {
	targetVal = t.on(p, targetVal)
	if targetVal != nil && targetVal.Kind == collectionKind && targetVal.Name == "tuple" && !targetVal.Unknown {
		if !targetNode.Valid() || targetNode.Kind() != syntax.Collection {
			return perhaps
		}
		entries := targetNode.All(syntax.PartEntries)
		if len(entries) != len(targetVal.Args) {
			return perhaps
		}
		best := no
		for i, entry := range entries {
			if entry.Attr(syntax.AttrSpread) != "" {
				return perhaps
			}
			item := entry
			if entry.Kind() == syntax.Entry {
				item = entry.One(syntax.PartValue)
			}
			v := t.matchesTarget(p, subj, targetVal.Args[i], item)
			if v == yes {
				return yes
			}
			best = max(best, v)
		}
		return best
	}
	targetID, ok := t.targetClass(targetVal, targetNode)
	if !ok {
		return perhaps
	}
	return t.isInstance(subj, targetID)
}

func (t truths) targetClass(val *graph.Value, node syntax.Node) (resolve.Identity, bool) {
	if val != nil && t.about[val].class.Valid() {
		return resolve.Identity{Outcome: resolve.Definite, Decl: t.about[val].class}, true
	}
	if !node.Valid() {
		return resolve.Identity{}, false
	}
	id := t.Identity(node)
	switch id.Outcome {
	case resolve.Definite:
		if id.Decl.Kind() == syntax.Class {
			return id, true
		}
	case resolve.External:
		if id.FullName() != "" {
			return id, true
		}
	}
	return resolve.Identity{}, false
}

// isInstance checks whether subj is an instance of targetID, preserving
// uncertainty for unknown values, ABCs/protocols, and classes with custom
// metaclasses or decorators that may override __instancecheck__.
func (t truths) isInstance(subj *graph.Value, targetID resolve.Identity) verdict {
	// Guard against custom __instancecheck__ / ABC virtual subclass registration
	// on user classes that have decorators/metaclasses or external/unknown bases.
	if targetID.Outcome == resolve.Definite {
		classes, outside, _ := t.Lineage(targetID.Decl)
		if len(outside) > 0 || slices.ContainsFunc(classes, func(c syntax.Node) bool {
			return len(c.All(syntax.PartAnnotations)) > 0
		}) {
			return perhaps
		}
	}

	// 1. Concrete project class instance.
	if inst := t.about[subj].instance; inst != nil && inst.Outcome == resolve.Definite {
		classes, outside, _ := t.Lineage(inst.Decl)
		switch targetID.Outcome {
		case resolve.Definite:
			if slices.Contains(classes, targetID.Decl) {
				return yes
			}
			if slices.ContainsFunc(outside, func(b resolve.Base) bool { return b.Outcome == resolve.Unknown }) {
				return perhaps
			}
			return no
		case resolve.External:
			targetName := targetID.FullName()
			if targetName == "builtins.object" {
				return yes
			}
			if !concretePythonBuiltin[targetName] {
				return perhaps
			}
			for _, b := range outside {
				if b.Outcome == resolve.Unknown {
					return perhaps
				}
				if b.FullName() == targetName || builtinSubtype(b.FullName(), targetName) {
					return yes
				}
			}
			if len(outside) == 0 {
				return no
			}
			return perhaps
		}
		return perhaps
	}

	// 2. Known built-in literal or collection value.
	subjType, ok := t.exactBuiltinType(subj)
	if !ok {
		return perhaps
	}
	switch targetID.Outcome {
	case resolve.Definite:
		// Plain user class (checked above: no metaclass/decorators/external bases)
		// cannot have a built-in literal/collection as an instance.
		return no
	case resolve.External:
		targetName := targetID.FullName()
		if targetName == "builtins.object" {
			return yes
		}
		if !concretePythonBuiltin[targetName] {
			return perhaps
		}
		if subjType == targetName || builtinSubtype(subjType, targetName) {
			return yes
		}
		return no
	}
	return perhaps
}

var concretePythonBuiltin = map[string]bool{
	"builtins.bool":  true,
	"builtins.bytes": true,
	"builtins.dict":  true,
	"builtins.float": true,
	"builtins.int":   true,
	"builtins.list":  true,
	"builtins.set":   true,
	"builtins.str":   true,
	"builtins.tuple": true,
	"types.NoneType": true,
}

func builtinSubtype(sub, sup string) bool {
	return sub == "builtins.bool" && sup == "builtins.int"
}

func (t truths) exactBuiltinType(v *graph.Value) (string, bool) {
	if v == nil || v.Unknown {
		return "", false
	}
	if dec := t.about[v].declared; dec != nil && concretePythonBuiltin[dec.FullName()] {
		return dec.FullName(), true
	}
	if lit := t.about[v].literal; lit != nil {
		switch lit.Form {
		case "bool":
			return "builtins.bool", true
		case "text":
			return "builtins.str", true
		case "bytes":
			return "builtins.bytes", true
		case "null":
			return "types.NoneType", true
		case "number":
			if !lit.Complete {
				return "", false
			}
			if strings.ContainsAny(lit.Value, ".eEjJ") {
				if strings.ContainsAny(lit.Value, "jJ") {
					return "", false
				}
				return "builtins.float", true
			}
			return "builtins.int", true
		}
		return "", false
	}
	if v.Kind == collectionKind {
		switch v.Name {
		case "map":
			return "builtins.dict", true
		case "list":
			return "builtins.list", true
		case "tuple":
			return "builtins.tuple", true
		case "set":
			return "builtins.set", true
		}
	}
	return "", false
}
