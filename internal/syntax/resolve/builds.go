package resolve

import "github.com/paintedwolf-ai/thinmint/internal/syntax"

// builds evaluates build conditions by the names in the rule build.names.
type builds map[string]bool

// leaves reports whether every build leaves a whole file out.
func (b builds) leaves(root syntax.Node) bool {
	items := root.All(syntax.PartItems)
	if len(items) != 1 || items[0].Kind() != syntax.Branch || items[0].Attr(syntax.AttrDecided) != "build" {
		return false
	}
	return all(items[0].All(syntax.PartArms), func(arm syntax.Node) bool {
		holds, known := b.holds(arm.One(syntax.PartTest))
		return known && !holds
	})
}

// never reports whether a node stands in an arm that no build has.
func (b builds) never(n syntax.Node) bool {
	for ; n.Valid(); n = n.Parent() {
		branch := n.Parent()
		if n.Kind() != syntax.Arm {
			continue
		}
		if holds, known := b.holds(n.One(syntax.PartBuild)); known && !holds {
			return true
		}
		if branch.Attr(syntax.AttrDecided) != "build" {
			continue
		}
		for _, arm := range branch.All(syntax.PartArms) {
			holds, known := b.holds(arm.One(syntax.PartTest))
			if arm == n {
				if known && !holds {
					return true
				}
				break
			}
			if known && holds {
				return true // an arm before it is the one that is built
			}
		}
	}
	return false
}

// BuildCondition evaluates a build predicate without reading runtime bindings.
func BuildCondition(names map[string]bool, test syntax.Node) (bool, bool) {
	return builds(names).holds(test)
}

// holds evaluates a build condition. known is false if it depends on a name
// that the rules do not give.
func (b builds) holds(test syntax.Node) (holds, known bool) {
	if !test.Valid() {
		return true, true
	}
	switch test.Kind() {
	case syntax.Name:
		holds, known = b[test.Name()]
		return holds, known
	case syntax.OperatorNode:
		ops, operands := test.Ops(), test.All(syntax.PartOperands)
		if len(ops) == 0 {
			break
		}
		switch ops[0] {
		case syntax.OpNot:
			holds, known = b.holds(first(operands))
			return !holds, known
		case syntax.OpAnd, syntax.OpOr:
			decides := ops[0] == syntax.OpOr // one operand with this value is enough
			sure := true
			for _, o := range operands {
				holds, known := b.holds(o)
				if known && holds == decides {
					return decides, true
				}
				sure = sure && known
			}
			return !decides, sure
		}
	}
	return false, false
}
