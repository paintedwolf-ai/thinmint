package resolve

import "github.com/paintedwolf-ai/thinmint/internal/syntax"

// Build decides which names in build.names are set. A build without tests
// clears the flags that a test build sets. Other names remain unknown.
type Build bool

const (
	WithTests    Build = true
	WithoutTests Build = false
)

// leaves reports whether every build leaves a whole file out.
func (b Build) leaves(root syntax.Node) bool {
	items := root.All(syntax.PartItems)
	if len(items) != 1 || items[0].Kind() != syntax.Branch || items[0].Attr(syntax.AttrDecided) != "build" {
		return false
	}
	return all(items[0].All(syntax.PartArms), func(arm syntax.Node) bool {
		holds, known := b.Holds(arm.One(syntax.PartTest))
		return known && !holds
	})
}

// never reports whether a node stands in an arm that no build has.
func (b Build) never(n syntax.Node) bool {
	for ; n.Valid(); n = n.Parent() {
		branch := n.Parent()
		if n.Kind() != syntax.Arm {
			continue
		}
		if holds, known := b.Holds(n.One(syntax.PartBuild)); known && !holds {
			return true
		}
		if branch.Attr(syntax.AttrDecided) != "build" {
			continue
		}
		for _, arm := range branch.All(syntax.PartArms) {
			holds, known := b.Holds(arm.One(syntax.PartTest))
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

// Holds evaluates a build predicate without consulting runtime bindings.
// An absent predicate imposes no condition.
func (b Build) Holds(test syntax.Node) (holds, known bool) {
	if !test.Valid() {
		return true, true
	}
	switch test.Kind() {
	case syntax.Literal:
		v := test.Literal()
		return v.Value == "true", v.Complete && v.Form == "bool"
	case syntax.Name:
		holds, known = test.Tree().Surface().Rules.BuildNames[test.Name()]
		return holds && b == WithTests, known
	case syntax.OperatorNode:
		ops, operands := test.Ops(), test.All(syntax.PartOperands)
		if len(ops) == 0 {
			break
		}
		switch ops[0] {
		case syntax.OpNot:
			holds, known = b.Holds(first(operands))
			return !holds, known
		case syntax.OpAnd, syntax.OpOr:
			decides := ops[0] == syntax.OpOr // one operand with this value is enough
			sure := true
			for _, o := range operands {
				holds, known := b.Holds(o)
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
