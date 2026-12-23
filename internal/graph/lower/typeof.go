package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// instanceOf evaluates a resolved subtype type-check comparison (such as
// builtins.isinstance) when both the subject's runtime type and the target
// class(es) have definite, unshadowed, non-overridden semantics derived from
// language rules and resolved project class lineages.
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
	if subj == nil || t.isDoubleValue(subj) {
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

// matchesTarget evaluates whether subj is an instance of target (a single class
// or a tuple of classes). In a tuple, an earlier unknown target stops evaluation
// with perhaps because an invalid earlier target can raise before a later match.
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
		for i, entry := range entries {
			if entry.Attr(syntax.AttrSpread) != "" {
				return perhaps
			}
			item := entry
			if entry.Kind() == syntax.Entry {
				item = entry.One(syntax.PartValue)
			}
			v := t.matchesTarget(p, subj, targetVal.Args[i], item)
			if v == perhaps {
				return perhaps
			}
			if v == yes {
				return yes
			}
		}
		return no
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

// hasCustomClassBehavior reports whether any class in classes has decorators,
// a metaclass annotation, an opaque member, or a language-configured dynamic
// allocator, member-lookup, or type-identity hook.
func (t truths) hasCustomClassBehavior(classes []syntax.Node) bool {
	isHook := func(name string) bool {
		if name == "" {
			return false
		}
		if t.rules.Construct.Allocator != "" && name == t.rules.Construct.Allocator {
			return true
		}
		return slices.Contains(t.rules.MemberDynamic, name) || slices.Contains(t.rules.Construct.Identity, name)
	}
	checkMember := func(m syntax.Node) bool {
		if m.Kind() == syntax.Opaque {
			return true
		}
		if isHook(m.Name()) {
			return true
		}
		if m.Kind() == syntax.Binding {
			for _, target := range m.All(syntax.PartTargets) {
				if isHook(target.Name()) {
					return true
				}
			}
		}
		return false
	}
	for _, c := range classes {
		if len(c.All(syntax.PartAnnotations)) > 0 {
			return true
		}
		for _, m := range c.All(syntax.PartMembers) {
			if checkMember(m) {
				return true
			}
		}
		if body := c.One(syntax.PartBody); body.Valid() {
			for _, m := range body.All(syntax.PartItems) {
				if checkMember(m) {
					return true
				}
			}
		}
	}
	return false
}

// isInstance checks whether subj is an instance of targetID using resolved
// project class lineages and language value.types tables.
func (t truths) isInstance(subj *graph.Value, targetID resolve.Identity) verdict {
	// Guard against custom __instancecheck__ / ABC virtual subclass registration
	// on user classes that have decorators/metaclasses or external/unknown bases.
	if targetID.Outcome == resolve.Definite {
		classes, outside, _ := t.Lineage(targetID.Decl)
		if len(outside) > 0 || t.hasCustomClassBehavior(classes) {
			return perhaps
		}
	}

	// 1. Concrete project class instance.
	if inst := t.about[subj].instance; inst != nil && inst.Outcome == resolve.Definite {
		classes, outside, _ := t.Lineage(inst.Decl)
		if t.hasCustomClassBehavior(classes) {
			return perhaps
		}
		switch targetID.Outcome {
		case resolve.Definite:
			if len(outside) > 0 {
				return perhaps
			}
			if slices.Contains(classes, targetID.Decl) {
				return yes
			}
			return no
		case resolve.External:
			targetName := targetID.FullName()
			kinds, ok := t.rules.ValueTypes[targetName]
			if !ok {
				return perhaps
			}
			if len(outside) == 0 {
				return no
			}
			// Positive match only when targetName is the sole external base
			// with an exact unique value form (never guessing across numeric,
			// bool-compatible, or multi-base external hierarchies).
			if len(outside) == 1 && outside[0].Outcome == resolve.External && outside[0].FullName() == targetName &&
				len(kinds) == 1 && t.uniqueValueTypeForm(kinds[0]) {
				return yes
			}
			return perhaps
		}
		return perhaps
	}

	// 2. Proven runtime built-in literal or collection value (never from a
	// static type annotation alone).
	subjForm, ok := t.runtimeValueForm(subj)
	if !ok {
		return perhaps
	}
	switch targetID.Outcome {
	case resolve.Definite:
		// Plain user class (checked above: no metaclass/decorators/external bases)
		// cannot have a runtime literal/collection as an instance.
		return no
	case resolve.External:
		targetName := targetID.FullName()
		kinds, ok := t.rules.ValueTypes[targetName]
		if !ok {
			return perhaps
		}
		if !slices.Contains(kinds, subjForm) {
			return no
		}
		// Match positively only when targetName uniquely owns subjForm as an
		// exact single-form entry in language rules.
		if len(kinds) == 1 && kinds[0] == subjForm && t.uniqueValueTypeForm(subjForm) {
			return yes
		}
		return perhaps
	}
	return perhaps
}

// uniqueValueTypeForm reports whether exactly one language value.types entry
// maps exclusively to form.
func (t truths) uniqueValueTypeForm(form string) bool {
	count := 0
	for _, kinds := range t.rules.ValueTypes {
		if len(kinds) == 1 && kinds[0] == form {
			count++
		}
	}
	return count == 1
}

// runtimeValueForm returns the exact syntax value form of a proven runtime
// literal, collection literal, or unrewritten module-level collection literal,
// using syntax.LiteralValue.Number rather than spelling heuristics.
func (t truths) runtimeValueForm(v *graph.Value) (string, bool) {
	if v == nil || v.Unknown {
		return "", false
	}
	if form := t.about[v].literalForm; form != "" {
		return form, true
	}
	if lit := t.about[v].literal; lit != nil {
		if !lit.Complete {
			return "", false
		}
		switch lit.Form {
		case "text", "bytes", "bool", "null":
			return lit.Form, true
		case "number":
			switch lit.Number {
			case "integer", "character":
				return "integer", true
			case "real":
				return "float", true
			}
		}
		return "", false
	}
	if v.Kind == collectionKind && v.Name != "" {
		return v.Name, true
	}
	return "", false
}
