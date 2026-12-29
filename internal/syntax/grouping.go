package syntax

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// group is for a grammar that gives an operator the wrong operands. It can
// read `!a.b` as `(!a).b`, or `a == b || c` as
// `a == (b || c)`. The first node of an expression groups all of it again, once,
// in the order of the source and from the ranks of its operators.
//
// The mapping gives kinds, the kinds that an expression goes through at its first
// or last child, the tokens of the operators from rank_1 up, right, those of them
// that group to the right. A prefix operator binds more than all of these
// unless it has a rank, and what comes after an operand, such as a member or a
// call, binds more than a prefix. What stands in parentheses stays together.
func group(c *converter, it item, given groups, rest *rule) []*Draft {
	if it.node.chained {
		return c.plain(it, rest) // the first node groups it
	}
	c.chain(it.node, given["kinds"])
	out := c.plain(it, rest)
	if len(out) == 1 {
		g := grouping{tight: c.tight(given)}
		g.add(out[0], out[0].Span)
		g.close(0, false)
		out[0] = g.operand
	}
	return out
}

// chain marks the nodes that the first or last child of a marked node reaches.
func (c *converter) chain(root *node, kinds []string) {
	for todo := []*node{root}; len(todo) > 0; {
		n := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if n.chained || !c.is(n, kinds) {
			continue
		}
		n.chained = true
		if last := len(n.kids) - 1; last >= 0 {
			todo = append(todo, n.kids[0].node, n.kids[last].node)
		}
	}
}

// tight holds how tight the operators of a language bind, by their names in the
// tree and by their tokens.
type tight struct {
	source         []byte
	ranks          map[string]int
	right          map[string]bool
	nestedComments bool
}

const (
	rankPrefix = 10_000 + iota
	rankSuffix
	rankName // the dot of `.a`, which has no operand in front
)

// prefixes are the operators with one operand. Their tokens can have another
// meaning between two.
var prefixes = []string{string(OpNeg), string(OpPos), string(OpNot), string(OpBitNot), string(OpTypeTag), string(OpVoid), string(OpAddress), string(OpDereference)}

func (c *converter) tight(given groups) tight {
	key := reflect.ValueOf(given).Pointer()
	if t, ok := c.tights[key]; ok {
		return t
	}
	if c.tights == nil {
		c.tights = map[uintptr]tight{}
	}
	t := tight{source: c.source, ranks: map[string]int{}, right: map[string]bool{}, nestedComments: c.grammar.name == "rust"}
	var operators []table
	for _, name := range given["kinds"] {
		kinds := c.groups[name]
		if kinds == nil {
			kinds = []string{name}
		}
		for _, kind := range kinds {
			for _, r := range append(slices.Clone(c.kinds[kind].Cases), c.kinds[kind]) {
				if ops := r.Set["ops"]; ops != nil && ops.Values != nil {
					operators = append(operators, ops.Values)
				}
			}
		}
	}
	for i := 1; given[fmt.Sprintf("rank_%d", i)] != nil; i++ {
		for _, name := range given[fmt.Sprintf("rank_%d", i)] {
			text, token := tokenText(name)
			if !token {
				text = name
			}
			t.set(text, 10*i, slices.Contains(given["right"], name))
			for _, ops := range operators {
				if ops[text] != "" && !slices.Contains(prefixes, ops[text]) {
					t.set(ops[text], 10*i, slices.Contains(given["right"], name))
				}
			}
		}
	}
	c.tights[key] = t
	return t
}

func (t tight) set(name string, rank int, right bool) { t.ranks[name], t.right[name] = rank, right }

// link is an operator node with the operands at its two ends. A prefix has none
// at its start, and `x as T` none at its end.
type link struct {
	node        *Draft
	first, last **Draft
	starts      []*Draft // the nodes that start where the first operand does
	ends        []*Draft // the nodes that end where the last operand does
	rank        int
	right       bool
}

// linked has the part that link reads from each kind.
var linked = map[Kind]Part{Await: PartValue, Conversion: PartValue, Index: PartObject}

func (t tight) link(d *Draft) (l link, ok bool) {
	l = link{node: d, starts: []*Draft{d}, ends: []*Draft{d}}
	only := func(from *Draft, p Part) *Draft {
		if len(from.Parts[p]) != 1 {
			return nil
		}
		return from.Parts[p][0]
	}
	infix := func(name string) {
		l.rank, l.right = t.ranks[name], t.right[name]
	}
	prefix := func(name string) {
		if l.rank = t.ranks[name]; l.rank == 0 {
			l.rank = rankPrefix
		}
	}
	// A part is the last operand if the operator stands before it, or the first.
	after := func(x **Draft) bool {
		before := t.code(d.Span.Start, (*x).Span.Start)
		return strings.Trim(before, "( \t\r\n") != ""
	}

	// Incomplete source leaves out what a node needs.
	if need := linked[d.Kind]; need != "" && len(d.Parts[need]) == 0 {
		return l, false
	}
	form := d.Attrs[AttrForm]
	switch d.Kind {
	case OperatorNode:
		operands := d.Parts[PartOperands]
		switch {
		case len(operands) == 2:
			infix(d.Attrs[AttrOps])
			l.first, l.last = &operands[0], &operands[1]
		case len(operands) == 1 && after(&operands[0]):
			prefix(d.Attrs[AttrOps])
			l.last = &operands[0]
		case len(operands) == 1: // x?
			l.rank, l.first = rankSuffix, &operands[0]
		}
	case Conversion:
		value := d.Parts[PartValue]
		switch {
		case only(d, PartType) != nil && after(&value[0]): // (T)x
			prefix("")
			l.last = &value[0]
		case only(d, PartType) != nil && form == "test":
			infix("instanceof")
			l.first = &value[0]
			if of := only(d, PartType); t.ranks["instanceof"] > 0 && only(of, PartName) != nil { // an expression gives the class
				l.ends, l.last = append(l.ends, of), &of.Parts[PartName][0]
			}
		case only(d, PartType) != nil:
			infix("as")
			l.first = &value[0]
		case form == "present" && !after(&value[0]):
			l.rank, l.first = rankSuffix, &value[0]
		}
	case Await:
		if value := &d.Parts[PartValue][0]; after(value) {
			prefix("await")
			l.last = value
		} else { // x.await
			l.rank, l.first = rankSuffix, value
		}
	case Member:
		if only(d, PartObject) != nil {
			l.rank, l.first = rankSuffix, &d.Parts[PartObject][0]
		} else if only(d, PartName) != nil {
			l.rank, l.last = rankName, &d.Parts[PartName][0]
		}
	case Index:
		l.rank, l.first = rankSuffix, &d.Parts[PartObject][0]
	case Call:
		if only(d, PartCallee) != nil && !after(&d.Parts[PartCallee][0]) {
			l.rank, l.first = rankSuffix, &d.Parts[PartCallee][0]
		}
	case Range:
		infix("..")
		if from := d.Parts[PartFrom]; from != nil {
			l.first = &from[0]
		}
		if to := d.Parts[PartTo]; to != nil {
			l.last = &to[0]
		}
	case Template:
		if only(d, PartTag) != nil {
			l.rank, l.first = rankSuffix, &d.Parts[PartTag][0]
		}
	case Binding:
		targets, values := d.Parts[PartTargets], d.Parts[PartValues]
		if len(targets) == 1 && (len(values) == 1 && values[0].Span == d.Span || slices.Contains(d.Flags, IsRemoves)) { // ++x, x++, delete x
			if after(&targets[0]) {
				l.rank, l.last, l.ends = rankPrefix, &targets[0], append(l.ends, values...)
			} else {
				l.rank, l.first, l.starts = rankSuffix, &targets[0], append(l.starts, values...)
			}
			return l, true
		}
		if only(d, PartTargets) != nil && only(d, PartValues) != nil && !after(&d.Parts[PartTargets][0]) && d.Parts[PartValues][0].Span.Start > d.Parts[PartTargets][0].Span.End {
			infix("=")
			l.first, l.last = &d.Parts[PartTargets][0], &d.Parts[PartValues][0]
		}
	}
	return l, l.rank > 0
}

// grouping reads the operators and operands of an expression in the order of the
// source. open has the operators that still wait for their last operand.
type grouping struct {
	tight
	open    []link
	operand *Draft
	at      Span // of the operand, with its parentheses
}

// add reads an expression that has a span. If the span holds parentheses around
// the node, what they hold stays together.
func (g *grouping) add(d *Draft, at Span) {
	l, ok := g.link(d)
	if !ok || g.has(at.Start, d.Span.Start, "(") || g.has(at.Start, d.Span.Start, "<") || // <T as Trait>::name
		g.has(d.Span.End, at.End, ")") {
		g.operand, g.at = d, at
		return
	}
	if l.first != nil {
		first := *l.first
		g.add(first, Span{at.Line, at.Column, at.Start, first.Span.End})
		g.close(l.rank, l.right)
		*l.first = g.operand
		for _, d := range l.starts {
			if d != l.node && d.Span.End <= g.operand.Span.End { // it only holds the operand
				d.Span = g.operand.Span
				continue
			}
			d.Span = Span{g.at.Line, g.at.Column, g.at.Start, d.Span.End}
		}
		if last := g.ends(l); last != nil {
			g.add(last, Span{last.Span.Line, last.Span.Column, first.Span.End, at.End})
			return
		}
	}
	if l.last == nil {
		g.operand, g.at = l.node, l.node.Span
		return
	}
	g.open = append(g.open, l)
	g.add(*l.last, g.around((*l.last).Span, at.End))
}

// around widens the place of an operand to an end, and to the parentheses that
// close before that end.
func (t tight) around(operand Span, end int) Span {
	closed := strings.Count(t.code(operand.End, end), ")")
	at := operand.Start
	for i := at - 1; i >= 0 && closed > 0 && strings.IndexByte("( \t\r\n", t.source[i]) >= 0; i-- {
		if t.source[i] == '(' {
			at, closed = i, closed-1
		}
	}
	s := t.place(at, operand)
	s.End = end
	return s
}

// place is an offset shortly before a node, with its line and column.
func (t tight) place(at int, before Span) Span {
	line := before.Line - strings.Count(string(t.source[at:before.Start]), "\n")
	return Span{Line: line, Column: at - bytes.LastIndexByte(t.source[:at], '\n'), Start: at}
}

// ends gives an open range its end. A grammar can read `a..(b)` as `(a..)(b)`
// and `a..-b` as `(a..) - b`. It returns what is left to read.
func (g *grouping) ends(l link) *Draft {
	from, d := g.operand, l.node
	if from.Kind != Range || len(from.Parts[PartTo]) > 0 || g.at != from.Span {
		return nil
	}
	var end *Draft
	switch arguments, operands := d.Parts[PartArguments], d.Parts[PartOperands]; {
	case d.Kind == Call && len(arguments) == 1 && len(arguments[0].Parts[PartValue]) == 1:
		end = arguments[0].Parts[PartValue][0]
	case d.Kind == OperatorNode && len(operands) == 2 && signs[d.Attrs[AttrOps]] != "":
		at := operands[1].Span
		sign := g.tokenBefore(from.Span.End, at)
		end = &Draft{Kind: OperatorNode, Span: Span{sign.Line, sign.Column, sign.Start, d.Span.End}, Attrs: map[Attr]string{AttrOps: signs[d.Attrs[AttrOps]]}, Parts: map[Part][]*Draft{PartOperands: {operands[1]}}}
	default:
		return nil
	}
	from.put(PartTo, []*Draft{end})
	open := link{node: from, last: &from.Parts[PartTo][0], ends: []*Draft{from}, rank: g.ranks[".."]}
	g.open = append(g.open, open)
	return end
}

// signs has the operator that a token is without an operand before it.
var signs = map[string]string{string(OpSub): string(OpNeg), string(OpAdd): string(OpPos), string(OpMul): string(OpDereference), string(OpBitAnd): string(OpAddress)}

// blankComments overwrites line comments and block comments with spaces,
// preserving byte offsets. Languages with nested block comments (Rust) track
// nesting depth; others close at the first "*/".
func blankComments(raw []byte, nested bool) {
	for i := 0; i < len(raw); {
		if i+1 < len(raw) && raw[i] == '/' && raw[i+1] == '/' {
			for i < len(raw) && raw[i] != '\n' {
				raw[i] = ' '
				i++
			}
			continue
		}
		if i+1 < len(raw) && raw[i] == '/' && raw[i+1] == '*' {
			depth := 1
			raw[i], raw[i+1] = ' ', ' '
			i += 2
			for i < len(raw) && depth > 0 {
				if nested && i+1 < len(raw) && raw[i] == '/' && raw[i+1] == '*' {
					depth++
					raw[i], raw[i+1] = ' ', ' '
					i += 2
					continue
				}
				if i+1 < len(raw) && raw[i] == '*' && raw[i+1] == '/' {
					depth--
					raw[i], raw[i+1] = ' ', ' '
					i += 2
					continue
				}
				raw[i] = ' '
				i++
			}
			continue
		}
		i++
	}
}

// tokenBefore returns the place of the last token between from and an operand,
// where only parentheses may follow it.
func (t tight) tokenBefore(from int, operand Span) Span {
	raw := slices.Clone(t.source[from:operand.Start])
	blankComments(raw, t.nestedComments)
	text := strings.TrimRight(string(raw), "( \t\r\n")
	at := from + max(len(text)-1, 0)
	s := t.place(at, operand)
	s.End = at + 1
	return s
}

// close gives the open operators that bind more than the next one their operand.
func (g *grouping) close(rank int, right bool) {
	for len(g.open) > 0 {
		l := g.open[len(g.open)-1]
		if l.rank < rank || l.rank == rank && right {
			return
		}
		g.open = g.open[:len(g.open)-1]
		*l.last = g.operand
		for _, d := range l.ends {
			if d != l.node && d.Span.Start >= g.operand.Span.Start { // it only holds the operand
				d.Span = g.operand.Span
				continue
			}
			d.Span.End = g.at.End
		}
		g.operand, g.at = l.node, l.node.Span
	}
}

func (t tight) has(from, to int, text string) bool {
	return strings.Contains(t.code(from, to), text)
}

// code is the source between two operands without its comments.
func (t tight) code(from, to int) string {
	raw := slices.Clone(t.source[from:max(from, to)])
	blankComments(raw, t.nestedComments)
	return string(raw)
}
