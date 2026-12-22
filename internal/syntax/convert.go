package syntax

import (
	"errors"
	"maps"
	"slices"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// converter turns one parsed file into drafts.
type converter struct {
	*mapping
	path    string
	source  []byte
	parser  *ts.Parser
	trees   []*ts.Tree // what parse made, kept until the file is converted
	item    *item      // what every is looking at
	tights  map[uintptr]tight
	chained map[uintptr]bool    // nodes that the first one of their chain groups
	read    map[uintptr]bool    // nodes that a rule read whole
	passed  map[uintptr]bool    // nodes a selector went through
	claimed map[uintptr]uintptr // siblings that a node takes, with that node
	listed  map[uintptr]bool    // nodes whose children were searched for claims
	depth   int                 // how many times an escape parsed the source around again
	lines   []int               // where each line starts, for an escape that parses again
	left    *int                // the work that parsing again may still take
	looking bool                // a condition is tested, which reads and takes nothing
	soFar   []*Draft            // what the fold being read has made
	root    string              // the kind that holds a whole file
	top     *rule               // the case of its entry that takes an error
}

// item is a grammar node, or a run of siblings.
type item struct {
	node *ts.Node // nil for a group made by split
	kids []kid
	hole bool // an empty group, which holds only the token after it
}

type kid struct {
	node  *ts.Node
	field string
}

// parse reads source with the file's grammar. An escape can parse the file again
// with some of it blanked out. The offsets must stay those of the file.
func (c *converter) parse(source []byte) (item, error) {
	if !c.spend(len(source)) {
		return item{}, errors.New(overWork)
	}
	t := c.parser.Parse(source, nil)
	if t == nil {
		return item{}, errors.New("the parser gave no tree")
	}
	c.trees = append(c.trees, t)
	return c.open(t.RootNode()), nil
}

// The work of one file is counted in bytes parsed, and each parse costs as much
// as some bytes. It is a count and no time, so that a file has the same tree on
// every machine. Source nested on purpose could otherwise take any time.
const (
	parseWork   = 1000
	leastWork   = 2_000_000
	workPerByte = 64
	overWork    = "parsing this file again takes more than its limit"
)

// spend takes the work of one parse. It is false when none is left.
func (c *converter) spend(size int) bool {
	*c.left -= size + parseWork
	return *c.left >= 0
}

func (c *converter) open(n *ts.Node) item {
	it := item{node: n}
	for i := range n.ChildCount() {
		it.kids = append(it.kids, kid{n.Child(i), n.FieldNameForChild(uint32(i))})
	}
	if !c.listed[n.Id()] {
		c.listed[n.Id()] = true
		c.claim(it.kids)
	}
	return it
}

// claim finds the children that a sibling takes. The nearest sibling before a
// node wins, so of two that take what follows, the inner one holds it.
func (c *converter) claim(kids []kid) {
	for i, k := range kids {
		if !c.claims[kindName(k.node)] {
			continue
		}
		it := c.open(k.node)
		r := c.resolve(it, c.kinds[kindName(k.node)])
		before, after := c.reach(r, kids, i)
		for _, s := range slices.Concat(before, after) {
			c.claimed[s.node.Id()] = k.node.Id()
		}
	}
}

// reach returns the siblings that r takes on both sides of kids[i].
func (c *converter) reach(r *rule, kids []kid, i int) (before, after []kid) {
	before, after = c.run(r, kids, i)
	for _, x := range r.inner() {
		b, a := c.reach(x, kids, i)
		before, after = longest(before, b), longest(after, a)
	}
	return before, after
}

// run returns the siblings next to kids[i] that leading or following names.
func (c *converter) run(r *rule, kids []kid, i int) (before, after []kid) {
	start, end := i, i+1
	if r.Leading != nil {
		for start > 0 && (between(kids[start-1].node) || c.is(kids[start-1].node, r.Leading)) {
			start--
		}
	}
	if r.Following != nil {
		every := slices.Equal(r.Following, []string{"any"})
		for end < len(kids) && (every || between(kids[end].node) || c.is(kids[end].node, r.Following)) {
			end++
		}
	}
	return kids[start:i], kids[i+1 : end]
}

// between holds for what can stand between siblings without parting them.
func between(n *ts.Node) bool { return n.IsExtra() || n.Kind() == ";" }

// broken reports whether the parser did not understand all of n.
func broken(n *ts.Node) bool { return n.HasError() || n.IsError() || n.IsMissing() }

func longest(a, b []kid) []kid {
	if len(b) > len(a) {
		return b
	}
	return a
}

// resolve returns the case of r that applies.
func (c *converter) resolve(it item, r *rule) *rule {
	for r.Cases != nil && r.Every == nil && r.Start == nil {
		i := slices.IndexFunc(r.Cases, func(x *rule) bool { return c.holds(it, x.When) })
		r = r.Cases[i] // the last has no condition
	}
	return r
}

func kindName(n *ts.Node) string {
	if n.IsNamed() {
		return n.Kind()
	}
	return "'" + n.Kind() + "'"
}

// is reports whether n is one of the kinds, groups or tokens.
func (c *converter) is(n *ts.Node, names []string) bool {
	kind := kindName(n)
	return slices.ContainsFunc(names, func(k string) bool { return k == kind || slices.Contains(c.groups[k], kind) })
}

// convert reads a node whole. Every child is taken by a rule or kept as unread.
func (c *converter) convert(it item) []*Draft {
	n := it.node
	c.read[n.Id()] = true
	switch {
	case n.IsMissing():
		return []*Draft{{Kind: Loss, Span: spanOf(it), Attrs: map[Attr]string{AttrForm: "missing"}}}
	case n.IsError() && n.Parent() == nil && c.top != nil:
		cases := c.kinds[c.root].Cases
		return escapeNamed(c.top.Escape)(c, it, c.top.Given, cases[len(cases)-1])
	case n.IsError():
		return []*Draft{{Kind: Loss, Span: spanOf(it), Attrs: map[Attr]string{AttrForm: "error"}, Parts: map[Part][]*Draft{PartInside: c.children(it)}}}
	}
	r := c.kinds[kindName(n)]
	if r == nil {
		return []*Draft{c.opaque(it, "no entry for "+kindName(n), nil)}
	}
	cases := r.Cases
	r = c.resolve(it, r)
	ignored := c.ignored(r)
	var rest *rule // how the node reads without the escape
	if r.Escape != "" {
		i := slices.IndexFunc(cases, func(x *rule) bool { return x.Escape == "" && c.holds(it, x.When) })
		rest = cases[i] // the last has no condition and no escape
		maps.Copy(ignored, c.ignored(rest))
	}
	for _, k := range it.kids {
		if (ignored[k.field] || ignored[kindName(k.node)]) && !broken(k.node) {
			c.read[k.node.Id()] = true
		}
	}
	var out []*Draft
	switch {
	case r.Transparent == "none":
		return c.losses(it)
	case r.Transparent != "":
		out = c.children(it)
	case r.Opaque != "":
		d := c.opaque(it, r.Opaque, c.children(it))
		if r.Jumps {
			d.Flags = append(d.Flags, IsJumps)
		}
		out = []*Draft{d}
	case r.Escape != "":
		out = escapeNamed(r.Escape)(c, it, r.Given, rest)
	default:
		out = c.make(it, r)
	}
	return keep(out, c.unread(it, ignored))
}

// keep adds what no rule read to the last node made.
func keep(out, unread []*Draft) []*Draft {
	if len(unread) == 0 || len(out) == 0 {
		return append(out, unread...)
	}
	out[len(out)-1].put(PartUnread, unread)
	return out
}

func (d *Draft) put(p Part, children []*Draft) {
	if d.Parts == nil {
		d.Parts = map[Part][]*Draft{}
	}
	d.Parts[p] = append(d.Parts[p], children...)
}

// children converts every child that no sibling takes.
func (c *converter) children(it item) []*Draft {
	var out []*Draft
	for _, k := range it.kids {
		if _, taken := c.claimed[k.node.Id()]; !taken && !c.read[k.node.Id()] && (k.node.IsNamed() || c.kinds[kindName(k.node)] != nil) {
			out = append(out, c.convert(c.open(k.node))...)
		}
	}
	return out
}

// ignored returns the fields, kinds and tokens that r says have no meaning. They
// may be children of a node that a selector went through.
func (c *converter) ignored(r *rule) map[string]bool {
	out := map[string]bool{}
	for name := range r.Ignores {
		out[name] = true
		for _, k := range c.groups[name] {
			out[k] = true
		}
	}
	for _, x := range r.inner() {
		maps.Copy(out, c.ignored(x))
	}
	return out
}

// unread returns the children that no rule read, below every node that a
// selector went through.
func (c *converter) unread(it item, ignored map[string]bool) []*Draft {
	var out []*Draft
	for _, k := range it.kids {
		n := k.node
		r := c.kinds[kindName(n)]
		switch {
		case c.read[n.Id()]:
		case c.passed[n.Id()]:
			out = append(out, c.unread(c.open(n), ignored)...)
		case ignored[k.field] || ignored[kindName(n)] || r == nil || r.Transparent == "none" || !n.IsNamed():
			out = append(out, c.losses(item{kids: []kid{k}})...)
		default:
			it := c.open(n)
			out = append(out, c.opaque(it, "unread "+n.Kind(), c.convert(it)))
		}
	}
	return append(out, hidden(it)...)
}

// hidden returns a loss for an error in it that no child shows, such as a
// missing line end.
func hidden(it item) []*Draft {
	if it.node == nil || !it.node.HasError() || slices.ContainsFunc(it.kids, func(k kid) bool { return broken(k.node) }) {
		return nil
	}
	return []*Draft{{Kind: Loss, Span: spanOf(it), Attrs: map[Attr]string{AttrForm: "missing"}}}
}

// losses returns the parse errors inside it, for source that has no other
// meaning.
func (c *converter) losses(it item) []*Draft {
	var out []*Draft
	for _, k := range it.kids {
		switch {
		case c.read[k.node.Id()] || !broken(k.node):
		case k.node.IsError() || k.node.IsMissing():
			out = append(out, c.convert(c.open(k.node))...)
		default:
			out = append(out, c.losses(c.open(k.node))...)
		}
	}
	return append(out, hidden(it)...)
}

// everyChild is why an opaque node that the converter makes is accounted for.
const everyChild = "its children were converted or are unread parts"

func (c *converter) opaque(it item, reason string, inside []*Draft) *Draft {
	return opaque(spanOf(it), reason, inside)
}

func opaque(span Span, reason string, inside []*Draft) *Draft {
	return &Draft{Kind: Opaque, Span: span, Attrs: map[Attr]string{AttrReason: reason}, Parts: map[Part][]*Draft{PartInside: inside}, whole: everyChild}
}

func spanOf(it item) Span {
	if it.node == nil {
		first, last := spanOf(item{node: it.kids[0].node}), spanOf(item{node: it.kids[len(it.kids)-1].node})
		first.End = last.End
		return first
	}
	start, end := it.node.ByteRange()
	at := it.node.StartPosition()
	return Span{int(at.Row) + 1, int(at.Column) + 1, int(start), int(end)}
}

func (c *converter) text(it item) string {
	s := spanOf(it)
	return string(c.source[s.Start:s.End])
}

// find returns what a selector matches. It marks the nodes on the way, so that
// what they hold besides can be reported as unread.
func (c *converter) find(it item, r *rule) []item {
	it.kids = c.limit(it.kids, r)
	var out []item
	free := func(k kid) bool { _, taken := c.claimed[k.node.Id()]; return !taken }
	switch {
	case r.Self:
		out = []item{it}
	case r.Item:
		out = []item{*c.item}
	case r.Field != "":
		held := func(k kid) bool { return k.field == r.Field && free(k) }
		named := slices.ContainsFunc(it.kids, func(k kid) bool { return held(k) && k.node.IsNamed() })
		for _, k := range it.kids {
			if held(k) && k.node.IsNamed() == named {
				out = append(out, c.open(k.node))
			}
		}
	case r.Child != nil:
		for _, k := range it.kids {
			if k.field == "" && c.is(k.node, r.Child) && free(k) {
				out = append(out, c.open(k.node))
			}
		}
	case r.Leading != nil || r.Following != nil:
		out = c.siblings(it, r)
	case r.Split != "":
		out = c.split(it, r)
	case r.Nested != nil:
		for next := c.find(it, r.Nested); len(next) > 0; next = c.find(next[0], r.Nested) {
			if len(out) > 0 {
				c.passed[out[len(out)-1].node.Id()] = true
			}
			out = append(out, next[0])
		}
	case r.In != nil:
		out = []item{it}
		for _, step := range r.In {
			var next []item
			for _, x := range out {
				if x.node != nil && x.node != it.node {
					c.passed[x.node.Id()] = true
				}
				next = append(next, c.find(x, step)...)
			}
			out = next
		}
	case r.Any != nil:
		for _, x := range r.Any {
			if out = c.find(it, x); len(out) > 0 {
				break
			}
		}
	case r.All != nil:
		for _, x := range r.All {
			out = append(out, c.find(it, x)...)
		}
	}
	if r.Where != nil {
		out = slices.DeleteFunc(out, func(x item) bool { return !c.holds(x, r.Where) })
	}
	switch {
	case r.At < 0 && len(out) > 0:
		return out[len(out)-1:]
	case r.At > 0 && int(r.At) > len(out):
		return nil
	case r.At > 0:
		return out[r.At-1 : r.At]
	}
	return out
}

// limit applies after and before.
func (c *converter) limit(kids []kid, r *rule) []kid {
	at := func(name string) int {
		return slices.IndexFunc(kids, func(k kid) bool { return c.is(k.node, []string{name}) })
	}
	if r.After != "" {
		i := at(r.After)
		if i < 0 {
			return nil
		}
		kids = kids[i+1:]
	}
	if r.Before != "" {
		if i := at(r.Before); i >= 0 {
			kids = kids[:i]
		}
	}
	return kids
}

// siblings returns what leading or following finds. A condition sees every
// sibling next to the node, whichever node takes it.
func (c *converter) siblings(it item, r *rule) []item {
	parent := it.node.Parent()
	if parent == nil {
		return nil
	}
	kids := c.open(parent).kids
	i := slices.IndexFunc(kids, func(k kid) bool { return k.node.Id() == it.node.Id() })
	before, after := c.run(r, kids, i)
	var out []item
	for _, k := range slices.Concat(before, after) {
		if k.node.IsNamed() && !k.node.IsExtra() && (c.looking || c.claimed[k.node.Id()] == it.node.Id()) {
			out = append(out, c.open(k.node))
		}
	}
	return out
}

func (c *converter) split(it item, r *rule) []item {
	var out []item
	var group []kid
	for i, k := range it.kids {
		end := c.is(k.node, []string{r.Split})
		if !end {
			group = append(group, k)
		}
		switch {
		case !end && i < len(it.kids)-1:
			continue
		case slices.ContainsFunc(group, func(k kid) bool { return k.node.IsNamed() && !k.node.IsExtra() }):
			out = append(out, item{kids: group})
		case end && r.Holes:
			out = append(out, item{kids: []kid{k}, hole: true})
		}
		group = nil
	}
	return out
}

func (c *converter) holds(it item, tests []*test) bool {
	return !slices.ContainsFunc(tests, func(t *test) bool { return !c.test(it, t) })
}

func (c *converter) test(it item, t *test) bool {
	// Looking does not read, so the marks that find leaves are dropped.
	passed, looking := c.passed, c.looking
	c.passed, c.looking = map[uintptr]bool{}, true
	defer func() { c.passed, c.looking = passed, looking }()
	found := []item{it}
	if t.Of != nil {
		found = c.find(it, t.Of)
	}
	if t.Count != nil && len(found) != *t.Count {
		return false
	}
	if len(found) == 0 {
		return t.Count != nil
	}
	x := found[0]
	switch {
	case t.Has != nil && len(c.find(x, t.Has)) == 0,
		t.Lacks != nil && len(c.find(x, t.Lacks)) > 0,
		t.Kind != nil && (x.node == nil || !c.is(x.node, t.Kind)),
		t.Word != nil && !slices.Contains(t.Word, c.text(x)),
		t.Parent != nil && (x.node == nil || x.node.Parent() == nil || !c.is(x.node.Parent(), t.Parent)),
		t.Nearest != nil && (x.node == nil || !c.nearest(x.node, t.Nearest)):
		return false
	}
	return true
}

func (c *converter) nearest(n *ts.Node, want *nearest) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if c.is(p, want.Of) {
			return c.is(p, want.Is)
		}
	}
	return false
}

// make returns the nodes that a rule finds or makes for a part.
func (c *converter) make(it item, r *rule) []*Draft {
	var out []*Draft
	switch {
	case r.Every != nil:
		outer := c.item
		for _, x := range c.find(it, r.Every) {
			if x.hole {
				out = append(out, &Draft{Kind: Pattern, Span: spanOf(x), Attrs: map[Attr]string{AttrForm: "any"}})
				continue
			}
			c.item = &x
			from := it
			if x.node == nil {
				from = x // a group is read like a node
			}
			var made []*Draft
			if r.Cases != nil {
				i := slices.IndexFunc(r.Cases, func(k *rule) bool { return c.holds(from, k.When) })
				made = c.make(from, r.Cases[i])
			} else {
				made = []*Draft{c.build(from, spanOf(x), r)}
			}
			if x.node == nil {
				made = keep(made, c.unread(x, c.ignored(r)))
			}
			out = append(out, made...)
		}
		c.item = outer
	case r.Start != nil:
		outer, before := c.item, c.soFar
		made := c.make(it, r.Start)
		for _, x := range c.find(it, r.Fold) {
			c.item, c.soFar = &x, made
			if x.node != nil {
				c.passed[x.node.Id()] = true
			}
			i := slices.IndexFunc(r.Cases, func(k *rule) bool { return c.holds(it, k.When) })
			made = c.make(it, r.Cases[i])
		}
		c.item, c.soFar = outer, before
		out = append(out, made...)
	case r.SoFar:
		out = append(out, c.soFar...)
	case r.Fold != nil:
		if d := c.fold(it, r.Fold); d != nil {
			out = append(out, d)
		}
	case r.Decode != "":
		found := []item{it}
		if r.finds() > 0 {
			found = c.find(it, r)
		}
		for _, x := range found {
			out = append(out, c.decode(x, r)...)
		}
	case r.Is != "":
		out = append(out, c.build(it, spanOf(it), r))
	case r.All != nil:
		for _, x := range r.All {
			out = append(out, c.make(it, x)...)
		}
	case r.Any != nil:
		for _, x := range r.Any {
			if out = c.make(it, x); len(out) > 0 {
				break
			}
		}
	default:
		for _, x := range c.find(it, r) {
			out = append(out, c.convert(x)...)
		}
	}
	if r.Is == "" && r.Set != nil {
		for i, d := range out {
			out[i] = c.set(it, d, r)
		}
	}
	return wrap(out, r.As)
}

// wrappers names the part that holds what as wraps.
var wrappers = map[Kind]Part{Argument: PartValue, Entry: PartValue, Pattern: PartValue, Block: PartItems}

func wrap(in []*Draft, as Kind) []*Draft {
	if as == "" || len(in) == 0 {
		return in
	}
	if as == Block {
		if len(in) == 1 && in[0].Kind == Block {
			return in
		}
		span := in[0].Span
		span.End = in[len(in)-1].Span.End
		return []*Draft{{Kind: Block, Span: span, Parts: map[Part][]*Draft{PartItems: in}}}
	}
	for i, d := range in {
		if d.Kind != as && d.Kind != Opaque && d.Kind != Loss && !d.conditional() {
			in[i] = &Draft{Kind: as, Span: d.Span, Parts: map[Part][]*Draft{wrappers[as]: {d}}}
			if as == Pattern {
				in[i].Attrs = map[Attr]string{AttrForm: "value"}
			}
		}
	}
	return in
}

// build makes one common node from it. What does not have the shape of its kind
// becomes opaque and keeps what was read.
func (c *converter) build(it item, span Span, r *rule) *Draft {
	d := &Draft{Kind: r.Is, Span: span, Parts: map[Part][]*Draft{}}
	reason := ""
	for _, p := range shapes[r.Is].parts {
		if r.Parts[p.name] == nil {
			continue
		}
		children := c.make(it, r.Parts[p.name])
		switch wrong := slices.IndexFunc(children, func(x *Draft) bool { return !p.takes(x) }); {
		case len(children) == 0 && p.required:
			reason = "missing " + string(p.name)
		case len(children) > 1 && !p.many:
			reason = "several " + string(p.name)
		case wrong >= 0:
			reason = string(children[wrong].Kind) + " as " + string(p.name)
		}
		d.put(p.name, children)
	}
	if reason != "" {
		var inside []*Draft
		for _, p := range shapes[r.Is].parts {
			inside = append(inside, d.Parts[p.name]...)
		}
		return opaque(span, reason, inside)
	}
	if d.Kind == Opaque {
		d.whole = everyChild
	}
	if d.Kind == Literal {
		d.Flags = append(d.Flags, IsComplete) // the mapping states its value
	}
	return c.set(it, d, r)
}

// set gives d its attributes.
func (c *converter) set(it item, d *Draft, r *rule) *Draft {
	if d.Kind == Loss || d.Kind == Opaque && r.Is != Opaque {
		return d
	}
	s := shapes[d.Kind]
	for _, name := range sortedKeys(r.Set) {
		value, reason := c.value(it, r.Set[name])
		flag := slices.Contains(s.flags, Flag(name))
		switch {
		case value == "" && reason == "", flag && value == "false":
			continue
		case reason == "" && !flag && !s.accepts(Attr(name), value):
			reason = string(d.Kind) + " with " + name + " " + value
		}
		if reason != "" {
			return opaque(d.Span, reason, []*Draft{d})
		}
		if flag {
			d.Flags = append(d.Flags, Flag(name))
			continue
		}
		if d.Attrs == nil {
			d.Attrs = map[Attr]string{}
		}
		d.Attrs[Attr(name)] = value
	}
	return d
}

// value returns an attribute's value, or why there is none.
func (c *converter) value(it item, w *with) (value, reason string) {
	from := w.From
	if w.Has != nil {
		from = w.Has
	}
	if from == nil {
		return w.constant, ""
	}
	var words []string
	for _, x := range c.find(it, from) {
		if x.node != nil && broken(x.node) || slices.ContainsFunc(x.kids, func(k kid) bool { return broken(k.node) }) {
			continue // the text is not what was meant, and the error is kept as unread
		}
		if x.node != nil {
			c.read[x.node.Id()] = true
		}
		if w.Has != nil {
			return "true", ""
		}
		text := c.text(x)
		if w.Values != nil {
			v, ok := w.Values[text]
			if !ok {
				return "", "token " + text
			}
			text = v
		}
		if w.Decode != "" {
			pieces, ok := codecs[w.Decode].decode(literal{text: text, node: x.node, source: c.source})
			if !ok || len(pieces) > 1 || len(pieces) == 1 && pieces[0].hole {
				return "", "undecoded text"
			}
			text = ""
			if len(pieces) == 1 {
				text = pieces[0].text
			}
		}
		if text != "" {
			words = append(words, text)
		}
	}
	return strings.Join(words, " "), ""
}

// fold turns a, b, c into the member c of the member b of a.
func (c *converter) fold(it item, r *rule) *Draft {
	var out *Draft
	for _, x := range c.find(it, r) {
		for _, d := range c.convert(x) {
			if out == nil {
				out = d
				continue
			}
			span := out.Span
			span.End = d.Span.End
			out = &Draft{Kind: Member, Span: span, Parts: map[Part][]*Draft{PartObject: {out}, PartName: {d}}}
		}
	}
	return out
}

// decode reads a literal's text. One with a hole is a template, and one without
// pieces is nothing.
func (c *converter) decode(it item, r *rule) []*Draft {
	span := spanOf(it)
	codec := codecs[r.Decode]
	pieces, ok := codec.decode(literal{text: c.text(it), node: it.node, source: c.source})
	for _, k := range it.kids {
		if !broken(k.node) {
			c.read[k.node.Id()] = true // the codec has read its text
		}
	}
	if ok && len(pieces) == 0 {
		return nil
	}
	form := codec.form
	if i := slices.IndexFunc(pieces, func(p piece) bool { return p.form != "" }); i >= 0 {
		form = pieces[i].form
	}
	d := &Draft{Kind: Literal, Span: span, Attrs: map[Attr]string{AttrForm: form}}
	if ok {
		d.Flags = []Flag{IsComplete}
	}
	if r.Is != "" {
		c.set(it, d, r)
	}
	if !slices.ContainsFunc(pieces, func(p piece) bool { return p.hole || p.node != nil }) {
		for _, p := range pieces {
			d.Attrs[AttrValue] += p.text
			p.describe(d)
		}
		return []*Draft{d}
	}
	t := &Draft{Kind: Template, Span: span}
	if form == "pattern" || form == "symbol" {
		t.Attrs, form = map[Attr]string{AttrForm: form}, "text"
	}
	for _, p := range pieces {
		if p.node != nil {
			t.put(PartParts, c.convert(c.open(p.node)))
			continue
		}
		part := &Draft{Kind: Name, Span: span, Attrs: map[Attr]string{AttrText: p.text}}
		if !p.hole {
			part = &Draft{Kind: Literal, Span: span, Flags: d.Flags, Attrs: map[Attr]string{AttrForm: form, AttrValue: p.text}}
		}
		t.put(PartParts, []*Draft{part})
	}
	return []*Draft{t}
}

// join gives one string the same tree however a grammar cuts it up. In a
// template, texts that stand next to each other become one and a template
// inside is taken in. With only text left it is a literal.
func join(d *Draft) {
	for _, children := range d.Parts {
		for _, x := range children {
			join(x)
		}
	}
	if d.Kind != Template {
		return
	}
	text := func(d *Draft) bool {
		return d.Kind == Literal && d.Attrs[AttrForm] == "text" && len(d.Parts[PartUnread]) == 0
	}
	var out []*Draft
	for _, x := range d.Parts[PartParts] {
		parts := []*Draft{x}
		if x.Kind == Template && x.Attrs[AttrForm] == d.Attrs[AttrForm] && len(x.Parts[PartTag])+len(x.Parts[PartUnread]) == 0 {
			parts = x.Parts[PartParts]
		}
		for _, p := range parts {
			if len(out) == 0 || !text(out[len(out)-1]) || !text(p) {
				out = append(out, p)
				continue
			}
			last := out[len(out)-1]
			last.Attrs[AttrValue] += p.Attrs[AttrValue]
			last.Span.End = p.Span.End
			if !slices.Contains(p.Flags, IsComplete) {
				last.Flags = nil
			}
		}
	}
	d.Parts[PartParts] = out
	if len(out) == 1 && text(out[0]) && len(d.Parts[PartTag])+len(d.Parts[PartUnread]) == 0 {
		span, form := d.Span, d.Attrs[AttrForm]
		*d = *out[0]
		d.Span = span
		if form != "" {
			d.Attrs[AttrForm] = form
		}
	}
}

// settle marks the opaque nodes that account for all of their source, and
// reports whether d does. An escape states it for the nodes it makes.
func settle(d *Draft) bool {
	all := d.Kind != Loss && len(d.Parts[PartUnread]) == 0 && (d.Kind != Opaque || d.whole != "") && (d.Kind != Literal || slices.Contains(d.Flags, IsComplete))
	for _, children := range d.Parts {
		for _, x := range children {
			all = settle(x) && all
		}
	}
	if d.Kind == Opaque && all {
		d.Flags = append(d.Flags, IsComplete)
	}
	return all
}
