package syntax

import (
	"slices"
	"strings"
)

var (
	rustNames = namesIn("rust")

	rustBar                    = rustNames.kind("'|'")
	rustArrayExpression        = rustNames.kind("array_expression")
	rustAssignmentExpression   = rustNames.kind("assignment_expression")
	rustAttribute              = rustNames.kind("attribute")
	rustBinaryExpression       = rustNames.kind("binary_expression")
	rustCallExpression         = rustNames.kind("call_expression")
	rustFieldInitializer       = rustNames.kind("field_initializer")
	rustFieldInitializerList   = rustNames.kind("field_initializer_list")
	rustFunctionItem           = rustNames.kind("function_item")
	rustIdentifier             = rustNames.kind("identifier")
	rustInnerAttributeItem     = rustNames.kind("inner_attribute_item")
	rustMacroDefinition        = rustNames.kind("macro_definition")
	rustMacroInvocation        = rustNames.kind("macro_invocation")
	rustMacroRule              = rustNames.kind("macro_rule")
	rustMatchArm               = rustNames.kind("match_arm")
	rustTokenBindingPattern    = rustNames.kind("token_binding_pattern")
	rustTokenRepetition        = rustNames.kind("token_repetition")
	rustTokenRepetitionPattern = rustNames.kind("token_repetition_pattern")
	rustTokens                 = rustNames.kind("token_tree")
	rustTokenTreePattern       = rustNames.kind("token_tree_pattern")
	rustTypeItem               = rustNames.kind("type_item")

	rustArgumentsField = rustNames.field("arguments")
	rustBodyField      = rustNames.field("body")
	rustLeftField      = rustNames.field("left")
	rustLengthField    = rustNames.field("length")
	rustNameField      = rustNames.field("name")
	rustOperatorField  = rustNames.field("operator")
	rustRightField     = rustNames.field("right")
	rustTypeField      = rustNames.field("type")

	// An expression of these kinds can also be a pattern.
	rustLiterals    = rustNames.all("string_literal raw_string_literal char_literal integer_literal float_literal boolean_literal")
	rustPatternLike = rustNames.all("identifier scoped_identifier call_expression struct_expression tuple_expression array_expression reference_expression range_expression unary_expression parenthesized_expression unit_expression")
)

// rustTokenTree reads tokens that the grammar leaves unparsed: the arguments of
// a macro or an attribute, cfg_attr, and the rule of a macro_rules! definition.
// It knows cfg, cfg_attr and their operators, which are words of the language,
// and no other name.
func rustTokenTree(c *converter, it item, rest *rule) []*Draft {
	switch {
	case it.node.is(rustMacroDefinition):
		out := c.make(it, rest)
		c.readAll(it)
		c.rustMacro(it, out)
		return out
	case it.node.is(rustAttribute):
		out, ok := c.rustCfgAttr(it)
		if !ok {
			out = c.make(it, rest)
		}
		c.readAll(it)
		return out
	}
	c.readAll(it)
	from, to := inside(it.node)
	args, ok := c.rustArguments(from, to)
	owner := it.node.Parent().NamedChild(0)
	switch {
	case ok && c.text(item{node: owner}) == "cfg" && len(args) == 1:
		test := cfgPredicate(args[0])
		if it.node.Parent().is(rustMacroInvocation) {
			test = argument(test)
		}
		return []*Draft{test}
	case ok:
		return args
	}
	if c.source[from-1] == '{' {
		// Items or statements between braces are a block given to the macro.
		if body := c.rustBlock(from, to); body != nil {
			return []*Draft{argument(body)}
		}
	} else if list := c.rustRepeat(from, to); list != nil {
		return []*Draft{list}
	}
	return c.rustPieces(it, from, to)
}

// inside returns where the text between the delimiters of n starts and ends.
func inside(n *node) (from, to int) {
	start, end := n.ByteRange()
	return int(start) + 1, int(end) - 1
}

func argument(value *Draft) *Draft {
	return &Draft{Kind: Argument, Span: value.Span, Parts: map[Part][]*Draft{PartValue: {value}}}
}

// again parses source[from:to] between two texts and gives read the first node
// of a kind. The drafts that read returns get their place in this file. It is
// false if any of the text does not parse or if read finds nothing.
func (c *converter) again(before string, from, to int, after string, kind kindRef, read func(*converter, *node) []*Draft) ([]*Draft, bool) {
	if c.depth > 40 || from > to {
		return nil, false
	}
	root, text, err := c.read(before, c.source[from:to], after)
	if err != nil {
		return nil, false
	}
	n := first(root, kind)
	if root.HasError() || root.NamedChildCount() != 1 || n == nil || keyworded(root, text, len(before), len(text)-len(after)) {
		return nil, false
	}
	sub := &converter{mapping: c.mapping, source: text, parser: c.parser, budget: c.budget, depth: c.depth + 1}
	sub.open(root)
	out := read(sub, n)
	if c.lines == nil {
		c.lines = []int{0}
		for i, b := range c.source {
			if b == '\n' {
				c.lines = append(c.lines, i+1)
			}
		}
	}
	for _, d := range out {
		d.move(from-len(before), from, to, c.lines)
	}
	return out, len(out) > 0
}

// strict lists the words that are never a name. The parser reads one as a name
// where the grammar does not expect it.
var strict = strings.Fields("as async await break const continue crate dyn else enum extern false fn for if impl in let loop match mod move mut pub ref return self static struct super trait true type unsafe use where while")

// keyworded reports whether a keyword was read as a name.
func keyworded(root *node, text []byte, from, to int) bool {
	for n, inside := root, true; n != nil; n = n.after(root, inside) {
		start, end := n.ByteRange()
		// The words among tokens are read when the tokens are.
		inside = n.IsNamed() && int(end) > from && int(start) < to && !n.is(rustTokens)
		if inside && n.is(rustIdentifier) {
			if _, found := slices.BinarySearch(strict, string(text[start:end])); found {
				return true
			}
		}
	}
	return false
}

// move shifts d to where its text is in the file, without the text added around.
func (d *Draft) move(by, from, to int, lines []int) {
	start, end := min(max(d.Span.Start+by, from), to), min(max(d.Span.End+by, from), to)
	at, ok := slices.BinarySearch(lines, start)
	if !ok {
		at--
	}
	d.Span = Span{at + 1, start - lines[at] + 1, start, end}
	for _, children := range d.Parts {
		for _, x := range children {
			x.move(by, from, to, lines)
		}
	}
}

// rustArguments reads the text as the arguments of a call. None is a result too.
func (c *converter) rustArguments(from, to int) ([]*Draft, bool) {
	got, ok := c.again("f(", from, to, ");", rustCallExpression, func(c *converter, n *node) []*Draft {
		if int(n.EndByte()) != len(c.source)-1 {
			return nil
		}
		call := &Draft{Kind: Call}
		for _, k := range c.open(n.ChildByFieldName(rustArgumentsField)).kids {
			if k.node.IsNamed() && !k.node.IsExtra() {
				call.put(PartArguments, c.rustArgument(k.node))
			}
		}
		return []*Draft{call}
	})
	if !ok {
		return nil, false
	}
	return got[0].Parts[PartArguments], true
}

// rustArgument reads one expression. name = value labels the value, since a
// macro argument that starts with a bare name is not known to be a place.
func (c *converter) rustArgument(n *node) []*Draft {
	label := ""
	if n.is(rustAssignmentExpression) && n.ChildByFieldName(rustLeftField).is(rustIdentifier) {
		label = c.text(item{node: n.ChildByFieldName(rustLeftField)})
		n = n.ChildByFieldName(rustRightField)
	}
	got := c.convert(c.open(n))
	if len(got) != 1 || got[0].Kind == Argument {
		return got
	}
	a := argument(got[0])
	if label != "" {
		a.Attrs = map[Attr]string{AttrLabel: label}
	}
	if n.is(rustLiterals...) && got[0].Kind == Literal && len(got[0].Parts) == 0 {
		// A match arm wraps the same literal as a value pattern. Each
		// reading needs its own span when move shifts the arguments.
		leaf := *got[0]
		a.put(PartPattern, wrap([]*Draft{&leaf}, Pattern))
	} else if patternLike(n) {
		if p, test := c.rustPattern(int(n.StartByte()), int(n.EndByte())); p != nil {
			a.put(PartPattern, []*Draft{p})
			a.put(PartTest, test)
		}
	}
	return []*Draft{a}
}

// patternLike says whether an expression of this kind can also be a pattern. A
// macro inside would be read twice at every depth.
func patternLike(n *node) bool {
	switch {
	case n.is(rustPatternLike...), n.is(rustLiterals...):
	case n.is(rustBinaryExpression):
		if !n.ChildByFieldName(rustOperatorField).is(rustBar) {
			return false
		}
	default:
		return false
	}
	return first(n, rustMacroInvocation) == nil
}

// rustPattern reads the text as the pattern of a match arm with its guard.
func (c *converter) rustPattern(from, to int) (pattern *Draft, test []*Draft) {
	got, ok := c.again("match x{", from, to, "=>(),}", rustMatchArm, func(c *converter, arm *node) []*Draft {
		if int(arm.EndByte()) != len(c.source)-1 {
			return nil
		}
		return c.convert(c.open(arm))
	})
	if !ok || len(got) != 1 || got[0].Kind != Arm || len(got[0].Parts[PartPatterns]) != 1 {
		return nil, nil
	}
	return got[0].Parts[PartPatterns][0], got[0].Parts[PartTest]
}

// rustBlock reads the text as the statements of a block.
func (c *converter) rustBlock(from, to int) *Draft {
	got, ok := c.again("fn f(){", from, to, "}", rustFunctionItem, func(c *converter, n *node) []*Draft {
		if int(n.EndByte()) != len(c.source) {
			return nil
		}
		return c.convert(c.open(n.ChildByFieldName(rustBodyField)))
	})
	if !ok {
		return nil
	}
	return got[0]
}

// rustRepeat reads x; n as the items of the list [x; n].
func (c *converter) rustRepeat(from, to int) *Draft {
	got, ok := c.again("[", from, to, "];", rustArrayExpression, func(c *converter, n *node) []*Draft {
		if n.ChildByFieldName(rustLengthField) == nil || int(n.EndByte()) != len(c.source)-1 {
			return nil
		}
		return c.convert(c.open(n))
	})
	if !ok {
		return nil
	}
	a := argument(got[0])
	a.Attrs = map[Attr]string{AttrSpread: "list"}
	return a
}

// rustPieces splits text that is no argument list at its commas and reads each
// piece as an expression, a pattern or a type. Commas can also be inside a
// piece, so it tries longer ones.
func (c *converter) rustPieces(it item, from, to int) []*Draft {
	type cut struct{ at, child, arrows int }
	cuts := []cut{{at: from}}
	arrows := 0
	for i, k := range it.kids {
		switch kindName(k.node) {
		case "','":
			cuts = append(cuts, cut{int(k.node.EndByte()), i + 1, arrows})
		case "'=>'":
			arrows++
		}
	}
	cuts = append(cuts, cut{to + 1, len(it.kids), arrows})
	intact := !broken(it.node)
	var out []*Draft
	for i := 0; i+1 < len(cuts); {
		start := cuts[i]
		if strings.TrimSpace(string(c.source[start.at:max(start.at, cuts[i+1].at-1)])) == "" {
			i++
			continue
		}
		next := 0
		for j := i + 1; j < len(cuts) && j <= i+8 && next == 0; j++ {
			if c.budget.work < 0 || c.budget.stopped != nil {
				break
			}
			// Only the arrow form accepts an exposed =>, and only one.
			// Arrows inside match arms and nested macros belong to child groups.
			if intact && cuts[j].arrows-start.arrows > 1 {
				break
			}
			if x := c.rustPiece(start.at, cuts[j].at-1); x != nil {
				out, next = append(out, x), j
			}
		}
		if next == 0 {
			next = i + 1
			kids := it.kids
			if intact {
				kids = kids[start.child:cuts[next].child]
			}
			out = append(out, c.tokens(kids, start.at, cuts[next].at-1))
		}
		i = next
	}
	return out
}

func (c *converter) rustPiece(from, to int) *Draft {
	if got, ok := c.rustArguments(from, to); ok && len(got) == 1 {
		return got[0]
	}
	if p, test := c.rustPattern(from, to); p != nil {
		// No expression. A row that asks for a pattern reads the other parts. They
		// are not inside the value too, or nested macros would double each time.
		a := argument(&Draft{Kind: Opaque, whole: "the pattern and its guard beside it are all of it", Span: p.Span, Attrs: map[Attr]string{AttrReason: "a macro argument that is only a pattern"}})
		a.put(PartPattern, []*Draft{p})
		a.put(PartTest, test)
		return a
	}
	if marked := strings.TrimLeft(string(c.source[from:to]), " \t\r\n"); strings.HasPrefix(marked, "@") {
		// A marker before one value, as in assert_snapshot!(x, @"text").
		if got, ok := c.rustArguments(to-len(marked)+1, to); ok && len(got) == 1 && got[0].Attrs == nil {
			got[0].Attrs = map[Attr]string{AttrLabel: "@"}
			return got[0]
		}
	}
	// name: value labels a value, the way a struct literal does.
	field, ok := c.again("X{", from, to, "};", rustFieldInitializerList, func(c *converter, n *node) []*Draft {
		if n.NamedChildCount() != 1 || !n.NamedChild(0).is(rustFieldInitializer) {
			return nil
		}
		return c.convert(c.open(n.NamedChild(0)))
	})
	if ok && field[0].Kind == Entry && len(field[0].Parts[PartKey]) == 1 {
		a := argument(field[0].Parts[PartValue][0])
		a.Span = field[0].Span
		a.Attrs = map[Attr]string{AttrLabel: field[0].Parts[PartKey][0].Attrs[AttrText]}
		return a
	}
	if x := c.rustArrow(from, to); x != nil {
		return argument(x)
	}
	t, ok := c.again("type X=", from, to, ";", rustTypeItem, func(c *converter, n *node) []*Draft {
		return c.convert(c.open(n.ChildByFieldName(rustTypeField)))
	})
	if ok {
		return argument(t[0])
	}
	return nil
}

// rustArrow keeps both sides of a => b. What the arrow means is the macro's own.
// It tries each arrow, and only one with an expression on both sides counts.
func (c *converter) rustArrow(from, to int) *Draft {
	for i, tries := from, 0; i+1 < to && tries < 8; i++ {
		if c.source[i] != '=' || c.source[i+1] != '>' {
			continue
		}
		tries++
		left, ok := c.rustArguments(from, i)
		if !ok || len(left) != 1 {
			continue
		}
		right, ok := c.rustArguments(i+2, to)
		if !ok || len(right) != 1 {
			continue
		}
		span := left[0].Span
		span.End = right[0].Span.End
		return &Draft{Kind: Opaque, whole: "both sides are inside and the reason names the arrow", Span: span, Attrs: map[Attr]string{AttrReason: "two expressions joined by => in a macro"}, Parts: map[Part][]*Draft{PartInside: {left[0].Parts[PartValue][0], right[0].Parts[PartValue][0]}}}
	}
	return nil
}

// tokens keeps the names and literals of text that did not parse. Such a node is
// not complete.
func (c *converter) tokens(kids []kid, from, to int) *Draft {
	var held []*Draft
	keep := func(root *node) {
		for n, inside := root, true; n != nil; n = n.after(root, inside) {
			switch {
			case n.is(rustTokens, rustTokenRepetition, rustTokenTreePattern, rustTokenRepetitionPattern, rustTokenBindingPattern):
				inside = true
			default:
				if inside = false; n.IsNamed() {
					held = append(held, c.convert(c.open(n))...)
				}
			}
		}
	}
	reason := "macro tokens that are no expression"
	if c.budget.work < 0 {
		reason = overWork
	}
	d := &Draft{Kind: Opaque, Attrs: map[Attr]string{AttrReason: reason}}
	for _, k := range kids {
		start, end := k.node.ByteRange()
		if int(start) < from || int(end) > to {
			continue
		}
		if span := spanOf(item{node: k.node}); d.Span.Line == 0 {
			d.Span = span
		} else {
			d.Span.End = span.End
		}
		if k.node.IsNamed() {
			keep(k.node)
		}
	}
	d.put(PartInside, held)
	return d
}

// rustCfgAttr reads cfg_attr(predicate, attribute, ...): annotations that exist
// under a build condition.
func (c *converter) rustCfgAttr(it item) ([]*Draft, bool) {
	args := it.node.ChildByFieldName(rustArgumentsField)
	if args == nil {
		return nil, false
	}
	from, to := inside(args)
	cuts := []int{}
	for _, k := range c.open(args).kids {
		if kindName(k.node) == "','" {
			cuts = append(cuts, int(k.node.StartByte()))
		}
	}
	if len(cuts) == 0 {
		return nil, false
	}
	test, ok := c.rustArguments(from, cuts[0])
	if !ok || len(test) != 1 {
		return nil, false
	}
	cuts = append(cuts, to)
	body := &Draft{Kind: Block, Span: spanOf(it)}
	for i := range len(cuts) - 1 {
		start, end := cuts[i]+1, cuts[i+1]
		if start >= end || strings.TrimSpace(string(c.source[start:end])) == "" {
			continue
		}
		got, ok := c.again("#[", start, end, "]", rustAttribute, func(c *converter, n *node) []*Draft { return c.convert(c.open(n)) })
		if !ok {
			return nil, false
		}
		for _, d := range got {
			if it.node.Parent().is(rustInnerAttributeItem) && d.Kind == Annotation {
				d.Attrs = map[Attr]string{AttrTarget: "enclosing"}
			}
		}
		body.put(PartItems, got)
	}
	arm := &Draft{Kind: Arm, Span: body.Span, Parts: map[Part][]*Draft{PartTest: {cfgPredicate(test[0])}, PartBody: {body}}}
	return []*Draft{{Kind: Branch, Span: body.Span, Attrs: map[Attr]string{AttrDecided: "build"}, Parts: map[Part][]*Draft{PartArms: {arm}}}}, true
}

// cfgPredicate gives the argument of cfg its operators.
func cfgPredicate(a *Draft) *Draft {
	if a.Kind != Argument {
		return a
	}
	v := a.Parts[PartValue][0]
	operator := func(op Operator, operands ...*Draft) *Draft {
		return &Draft{Kind: OperatorNode, Span: a.Span, Attrs: map[Attr]string{AttrOps: string(op)}, Parts: map[Part][]*Draft{PartOperands: operands}}
	}
	if label := a.Attrs[AttrLabel]; label != "" {
		return operator(OpEq, &Draft{Kind: Name, Span: a.Span, Attrs: map[Attr]string{AttrText: label}}, v)
	}
	if v.Kind == Binding && len(v.Parts[PartValues]) == 1 {
		return operator(OpEq, v.Parts[PartTargets][0], v.Parts[PartValues][0])
	}
	if v.Kind != Call || v.Parts[PartCallee][0].Kind != Name {
		return v
	}
	var operands []*Draft
	for _, x := range v.Parts[PartArguments] {
		operands = append(operands, cfgPredicate(x))
	}
	op, empty := OpAnd, "true"
	switch v.Parts[PartCallee][0].Attrs[AttrText] {
	case "all":
	case "any":
		op, empty = OpOr, "false"
	case "not":
		if len(operands) != 1 {
			return v
		}
		return operator(OpNot, operands...)
	default:
		return v
	}
	switch len(operands) {
	case 0:
		return &Draft{Kind: Literal, Span: a.Span, Flags: []Flag{IsComplete}, Attrs: map[Attr]string{AttrForm: "bool", AttrValue: empty}}
	case 1:
		return operands[0]
	}
	return operator(op, operands...)
}

// rustMacro gives the function that stands for a definition its parameters and
// body. A definition with several rules, or whose parameters are no plain list,
// keeps the unknown body.
func (c *converter) rustMacro(it item, out []*Draft) {
	f := functionIn(out)
	if f != nil {
		f.Parts[PartBody][0].whole = "" // until its one rule has been read
	}
	var rule *node
	for _, k := range it.kids {
		if k.node.is(rustMacroRule) {
			if rule != nil {
				return
			}
			rule = k.node
		}
	}
	if rule == nil || f == nil {
		return
	}
	var params []*Draft
	comma := true
	for _, k := range c.open(rule.ChildByFieldName(rustLeftField)).kids {
		switch {
		case !k.node.IsNamed() && strings.Contains("()[]{}", k.node.symbol.kind), k.node.IsExtra():
		case kindName(k.node) == "','" && !comma:
			comma = true
		case k.node.is(rustTokenBindingPattern) && comma:
			comma = false
			params = append(params, &Draft{Kind: Parameter, Span: spanOf(item{node: k.node}), Attrs: map[Attr]string{AttrBy: "name"}, Parts: map[Part][]*Draft{PartTarget: c.convert(c.open(k.node.ChildByFieldName(rustNameField)))}})
		case k.node.is(rustTokenRepetitionPattern) && strings.Trim(c.text(item{node: k.node}), "$()?*, ") == "":
		default:
			return
		}
	}
	from, to := inside(rule.ChildByFieldName(rustRightField))
	if body := c.rustBlock(from, to); body != nil {
		f.Parts[PartParameters], f.Parts[PartBody] = params, []*Draft{body}
	}
}

func functionIn(in []*Draft) *Draft {
	for _, d := range in {
		if d.Kind == Function {
			return d
		}
		for _, children := range d.Parts {
			if f := functionIn(children); f != nil {
				return f
			}
		}
	}
	return nil
}

// readAll marks the children as read. One with a parse error stays a loss.
func (c *converter) readAll(it item) {
	for _, k := range it.kids {
		if !broken(k.node) {
			k.node.read = true
		}
	}
}
