package syntax

import "go/build/constraint"

// escape is code for a construct of one language that no other shares. It gets
// the entry's last case, which reads the node as if the construct were absent.
// It reads a child by converting it or by marking it read, as a rule does. An
// opaque node that it makes is not complete unless it sets whole.
// given has the kinds that the mapping names for it.
type escape func(c *converter, it item, given groups, rest *rule) []*Draft

// escapeNamed returns nil for a name that is not registered here. Each is
// described under Named escapes in docs/frontend.md.
func escapeNamed(name string) escape {
	return map[string]escape{
		"go_build_line":   goBuildLine,
		"rust_token_tree": rustTokenTree,
		"php_doc_tag":     phpDocTag,
		"precedence":      precedence,
	}[name]
}

// goBuildLine puts the items of a file in a branch that the build decides.
func goBuildLine(c *converter, it item, _ groups, rest *rule) []*Draft {
	out := c.make(it, rest)
	for _, k := range it.kids {
		if k.node.IsNamed() && !k.node.IsExtra() {
			break // the line is only read above the package clause
		}
		line := c.text(item{node: k.node})
		if !constraint.IsGoBuild(line) || len(out) != 1 || out[0].Kind != Module {
			continue
		}
		span := spanOf(item{node: k.node})
		test := &Draft{Kind: Opaque, Span: span, Attrs: map[Attr]string{AttrReason: "a build condition that does not parse"}}
		if x, err := constraint.Parse(line); err == nil {
			test = buildCondition(x, span)
		}
		body := &Draft{Kind: Block, Span: out[0].Span, Parts: map[Part][]*Draft{PartItems: out[0].Parts[PartItems]}}
		arm := &Draft{Kind: Arm, Span: out[0].Span, Parts: map[Part][]*Draft{PartTest: {test}, PartBody: {body}}}
		out[0].Parts[PartItems] = []*Draft{{Kind: Branch, Span: out[0].Span, Attrs: map[Attr]string{AttrDecided: "build"}, Parts: map[Part][]*Draft{PartArms: {arm}}}}
		break
	}
	return out
}

func buildCondition(x constraint.Expr, span Span) *Draft {
	op, operands := OpNot, []constraint.Expr(nil)
	switch x := x.(type) {
	case *constraint.TagExpr:
		return &Draft{Kind: Name, Span: span, Attrs: map[Attr]string{AttrText: x.Tag}}
	case *constraint.NotExpr:
		operands = []constraint.Expr{x.X}
	case *constraint.AndExpr:
		op, operands = OpAnd, []constraint.Expr{x.X, x.Y}
	case *constraint.OrExpr:
		op, operands = OpOr, []constraint.Expr{x.X, x.Y}
	}
	d := &Draft{Kind: OperatorNode, Span: span, Attrs: map[Attr]string{AttrOps: string(op)}}
	for _, o := range operands {
		d.put(PartOperands, []*Draft{buildCondition(o, span)})
	}
	return d
}
