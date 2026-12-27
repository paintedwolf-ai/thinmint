package checks

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// step reads the first of these links by its row and adds it to the chain. It
// returns how many links it used.
func (r *reader) step(c *chain, rest []link, m frameworks.Match, assumed []resolve.Assumption) int {
	outer := r.relied
	r.relied = assumed
	defer func() { r.relied = outer }()
	in, row, unknown := r.choose(c, rest, m)
	if in == nil {
		return 1 // leave the expansion to the caller
	}
	if row == nil {
		c.stop(rest[0].node, "no row of this name takes these arguments")
		return 1
	}
	s := Step{At: rest[0].node, Row: row, Unknown: unknown, Kind: row.Kind, Compares: row.Compares}
	if row.During == "provider" {
		s.Row, s.Unknown = r.provided(row, rest[0].object, s.Unknown)
	}
	if c.compile {
		link := *s.Row
		link.Evaluated = "compile"
		s.Row = &link
	}
	if s.Kind == frameworks.Unmodeled {
		s.Kind = ""
		s.Unknown = append(slices.Clone(s.Unknown), "kind")
	}
	s.Subject = in.subject(&s, c)
	s.Each = row.Each
	in.replaces(&s)
	for _, last := range []bool{false, true} {
		for _, o := range row.Operands { // the labels that are left come last
			if slices.Contains(o.At, frameworks.Source{From: "labeled"}) == last {
				in.operand(&s, o)
			}
		}
	}
	s.inOrder()
	for _, o := range s.Operands {
		if slices.Contains(s.Subject.Applied, o.Node) {
			s.gap(o.Node, "this argument goes to the subject as well")
		}
	}
	if row.Sets != "" && row.Sets != "original" && !slices.ContainsFunc(row.Operands, func(o frameworks.Operand) bool { return o.Role == frameworks.AsResult }) {
		s.gap(in.node, "the value that is set is not known")
	}
	if len(row.Subject) > 0 {
		in.eitherSide(&s)
	}
	in.leftovers(&s)
	s.combined()
	if row.Effect == "check" || row.Effect == "comparison" {
		s.others = c.others
		c.doubtful(&s)
		s.Joined, c.joined = c.joined, ""
		negated := c.negated(row)
		c.look(&s)
		r.settle(&s, negated)
		c.every(&s)
	}
	if row.Effect == "step" && row.Joins != "" && c.notEach {
		c.together(s.At)
	}
	s.rely(r.relied)
	c.doubt(&s, c.name == "")
	c.follow(row, s.Subject)
	if row.Effect == "double" && (row.Returns == "given" || row.Replaces == nil && !c.subject.Node.Valid()) {
		c.subject = Subject{Node: in.node} // the call itself gives the double
	}
	s.Gives = c.gives(row)
	switch {
	case c.expects > 0 && row.Effect != "check":
		c.Steps[c.expects-1].limit(s)
	default:
		c.Steps = append(c.Steps, s)
		if row.Effect == "check" && row.Yields != "" && (row.Evaluated == "end" || row.Evaluated == "verified" || s.has(frameworks.AsCall) || s.Kind == frameworks.Interaction) {
			c.expects = len(c.Steps)
			if slices.ContainsFunc(s.Operands, func(o Operand) bool { return slices.Contains(o.Row.At, frameworks.Source{From: "replaced"}) }) {
				c.already()
			}
		}
	}
	c.Value = Returned{Is: returned(row, c.name), Step: len(c.Steps) - 1, Chain: c.Chain}
	return 1 + len(in.later)
}

// provided gives a row that holds as long as the value it is reached through the
// end of that value: the test, if the caller knows it.
func (r *reader) provided(row *frameworks.CheckRow, through syntax.Node, unknown []string) (*frameworks.CheckRow, []string) {
	ends := *row
	if ends.During = "test"; !r.perTest(through) {
		ends.During, unknown = "", append(slices.Clone(unknown), "during")
	}
	return &ends, unknown
}

func (r *reader) perTest(n syntax.Node) bool {
	for ; n.Valid(); n = n.One(syntax.PartObject) {
		if v, ok := r.known(n); ok {
			return v.PerTest
		}
	}
	return false
}

// choose picks the row for a link. A row can ask for links after its own, which
// are known only when there is a row, so it is picked once without them.
func (r *reader) choose(c *chain, rest []link, m frameworks.Match) (*call, *frameworks.CheckRow, []string) {
	in := newCall(r, rest[0])
	if c.name != "" {
		in.receiver = c.subject.Node
		if i := c.replacing(); i >= 0 {
			in.double = &c.Steps[i]
		}
	}
	in.optional = m.Optional()
	row, unknown := m.Check(in.facts())
	if row == nil {
		return in, nil, nil
	}
	in.named(row)
	places := slices.Clone(row.Subject)
	for _, o := range row.Operands {
		places = append(places, o.At...)
	}
	for _, at := range places {
		if in.mayAssign(at) {
			return nil, nil, nil
		}
		if at.From == "link" || at.From == "stream" {
			in.at(at)
		}
	}
	for i, l := range rest[1:] {
		if !slices.Contains(in.asked, l.name) && (i > 0 || !slices.Contains(in.asked, "*")) {
			break
		}
		in.later = append(in.later, l)
	}
	if in.later != nil {
		in.parameters = nil
		row, unknown = m.Check(in.facts())
		in.named(row)
	}
	if _, _, twice := in.placed(); twice && row != nil {
		bare := *row
		bare.Operands = nil
		unknown = append(slices.Clone(unknown), "operands")
		if len(row.Subject) > 0 {
			unknown = append(unknown, "subject")
		}
		return in, &bare, unknown
	}
	return in, row, unknown
}

// named places the arguments by the names that a row gives its parameters.
func (c *call) named(row *frameworks.CheckRow) {
	if row.Takes != nil {
		c.parameters = row.Takes.Names
	}
}

// subject finds what a row looks at. A link without one of its own looks at the
// subject of the chain.
func (c *call) subject(s *Step, on *chain) Subject {
	out := Subject{View: s.Row.View, Use: s.Row.Use}
	if len(s.Row.Subject) == 0 {
		out.Source, out.Node, out.Applied, out.Called = on.subject.Source, on.subject.Node, on.subject.Applied, on.subject.Called
		return out
	}
	for _, at := range s.Row.Subject {
		out.Source = at
		if at.From == "none" || at.From == "rest" && !at.Several { // the statements that follow
			return out
		}
		f := c.at(at)
		if f.open {
			return out // the argument that hides it has no meaning either
		}
		if !f.present || len(f.nodes) == 0 {
			continue
		}
		c.claim(f)
		out.Node = f.nodes[0]
		if at.Several {
			out.Others = f.nodes[1:]
		}
		if at.Applied {
			out.Applied = c.after(f.from[0])
		}
		switch {
		case at.Called:
			out.Called = c.function(out.Node)
		case at.From == "block":
			out.Called = s.Row.Kind != "" && (out.Use == "" || out.Use == "value")
		}
		return out
	}
	s.gap(c.node, "the subject is missing")
	return out
}

// replaces finds the binding that a double replaces.
func (c *call) replaces(s *Step) {
	t := s.Row.Replaces
	if t == nil {
		return
	}
	for _, x := range []struct {
		at frameworks.Source
		to *syntax.Node
	}{{t.Path, &s.Replaces.Path}, {t.Object, &s.Replaces.Object}, {t.Member, &s.Replaces.Member}} {
		if x.at.From == "" {
			continue
		}
		f := c.at(x.at)
		if len(f.nodes) != 1 {
			s.gap(c.node, "what is replaced is missing")
			continue
		}
		c.claim(f)
		*x.to = f.nodes[0]
	}
}

// after claims the arguments that follow one.
func (c *call) after(a syntax.Node) []syntax.Node {
	from := c.arguments[slices.Index(c.arguments, a)+1:]
	c.claim(found{from: from})
	out := make([]syntax.Node, len(from))
	for i, n := range from {
		out[i] = value(n)
	}
	return out
}

// inOrder puts the items of a list back in the order of the source, since those
// that are matchers have been read before the values.
func (s *Step) inOrder() {
	var at []int
	var items []Operand
	for i, o := range s.Operands {
		if o.Item && (o.Role == frameworks.AsMatcher || o.Role == frameworks.AsExpected) {
			at, items = append(at, i), append(items, o)
		}
	}
	slices.SortStableFunc(items, func(a, b Operand) int { return a.Node.Span().Start - b.Node.Span().Start })
	for i, o := range items {
		s.Operands[at[i]] = o
	}
}

func (s *Step) gap(at syntax.Node, reason string) { s.Gaps = append(s.Gaps, Gap{at, reason}) }

// byEquality lists the kinds that ask the equality of the language.
var byEquality = []frameworks.Kind{frameworks.Equal, frameworks.NotEqual, frameworks.Contains, frameworks.Excludes, frameworks.OneOf, frameworks.NoneOf}

// operand adds what a row's operand holds in this call.
func (c *call) operand(s *Step, o frameworks.Operand) {
	if number := (Operand{Role: o.Role, Row: o}); number.open() {
		s.Operands = append(s.Operands, number)
		return
	}
	plain := true // whether it is certain that the source has no such operand
	for _, at := range o.At {
		f := c.at(at)
		if !f.present {
			plain = plain && !f.open && slices.Contains(goesWithout, at.From)
			continue
		}
		if at.From == "value" {
			s.Operands = append(s.Operands, Operand{Role: o.Role, Row: o, Value: at.Value})
			return
		}
		if o.Type != "" && !c.typed(o, f) {
			continue
		}
		if o.Group != "" && (o.Role == frameworks.AsCount || o.Role == frameworks.AsTolerance) {
			c.given(s, o, f)
			return
		}
		if o.Role == frameworks.AsMatcher {
			c.matcher(s, o, f, at.From == "rest")
			return
		}
		c.claim(f)
		for i, n := range f.nodes {
			if c.matchers[n] {
				continue
			}
			v := Operand{Role: o.Role, Row: o, Node: n, Item: at.From == "rest" || at.From == "labeled"}
			if at.From == "labeled" {
				v.Label = label(f.from[i])
			}
			if o.Role == frameworks.AsCall && o.Refers {
				if k, ok := c.constant(n); !ok || k.Literal.Form != "text" {
					s.gap(n, "the name of the expected call is not constant")
				}
			}
			if o.Role == frameworks.AsExpected && slices.Contains(byEquality, s.Row.Kind) {
				c.accepts(s, &v)
			}
			if o.Role == frameworks.AsArguments {
				c.accepts(s, &v)
			}
			if by := c.double; at.From == "replaced" && by.has(frameworks.AsCall) {
				v = by.replaced() // its arguments were read there
				v.Row.At = o.At
				s.Gaps = append(s.Gaps, by.Gaps...)
				s.rely(by.Assumed)
			} else if o.Role == frameworks.AsCall && !o.Refers {
				v.Arguments = c.described(s, &v)
			}
			s.Operands = append(s.Operands, v)
		}
		return
	}
	switch {
	case o.Role == frameworks.AsMessage:
	case o.Default.Form != "" && plain:
		s.Operands = append(s.Operands, Operand{Role: o.Role, Row: o, Value: o.Default})
	case !plain || s.needs(o):
		s.gap(c.node, "the "+string(o.Role)+" that the row states is not found")
	}
}

// goesWithout lists the sources that a call can plainly lack. A row that names
// another one, and finds nothing there, does not fit the call.
var goesWithout = []string{"argument", "rest", "labeled", "link"}

// needs reports whether a check means something else without an operand.
func (s *Step) needs(o frameworks.Operand) bool {
	switch o.Role {
	case frameworks.AsTolerance, frameworks.AsLimit, frameworks.AsFailure, frameworks.AsArguments, frameworks.AsCount, frameworks.AsMember:
		return false
	case frameworks.AsExpected:
		return s.Row.Kind != ""
	case frameworks.AsCall:
		return s.Row.Yields == "" // a later link can still say it, and expected looks for it
	}
	return true
}

// typed reports whether the arguments have the type that an operand takes. One
// whose type is not established has no meaning, since it can be another operand.
func (c *call) typed(o frameworks.Operand, f found) bool {
	for _, n := range f.nodes {
		have := c.typeOf(n)
		widened := o.Type == "real" && have == "integer"
		if o.Type != frameworks.AnyType && have != o.Type && !widened {
			return false
		}
	}
	return true
}

// leftovers records the arguments that nothing in the row gives a meaning. Any
// of them could change what the check accepts.
func (c *call) leftovers(s *Step) {
	arguments := slices.Clone(c.arguments)
	for _, l := range c.later {
		arguments = append(arguments, l.arguments...)
	}
	if b := c.node; b.Kind() == syntax.Call && b.One(syntax.PartBlock).Valid() {
		arguments = append(arguments, b.One(syntax.PartBlock))
	}
	for i := 0; i < len(arguments); i++ {
		a := arguments[i]
		if v := value(a); c.opened[a] && !c.claimed[a] && v.Kind() == syntax.Collection {
			arguments = append(arguments, v.All(syntax.PartEntries)...)
			continue
		}
		if !c.claimed[a] {
			s.gap(value(a), "the row gives this argument no meaning")
		}
	}
}

// negated reports whether a check is negated, by the links before it and by its
// own row.
func (c *chain) negated(row *frameworks.CheckRow) bool {
	out := c.next != c.rest
	c.next = false
	return out != (row.Negates != "")
}

// look gives a check the view that a link before it chose.
func (c *chain) look(s *Step) {
	if c.view == "" {
		return
	}
	if s.Subject.View != "" {
		s.gap(s.At, "this looks at a part of what an earlier link chose")
	}
	s.Subject.View = c.view
}

// every asks a check of each element, if a link before it says so.
func (c *chain) every(s *Step) {
	if !c.each {
		return
	}
	if s.Each || s.Negated {
		s.gap(s.At, "what every element must pass has no meaning here")
	}
	s.Each, s.Negated = true, c.notEach
}

// together leaves the checks open that one element must fail as a whole.
func (c *chain) together(at syntax.Node) {
	const reason = "one element must fail these checks together"
	for i := range c.Steps {
		if s := &c.Steps[i]; s.Each && s.Row.Effect == "check" {
			s.gap(at, reason)
		}
	}
	c.stop(at, reason)
}

// gives is what a resource binds or a decorator passes on. A name that is replaced
// by a value itself gives that value, and no chain.
func (c *chain) gives(row *frameworks.CheckRow) Chain {
	if row.Gives == "" || c.given == nil {
		return Chain{}
	}
	return *c.given
}

// follow moves the chain on from a row.
func (c *chain) follow(row *frameworks.CheckRow, subject Subject) {
	settles := row.Settles
	if row.Sets != "" || row.Effect == "double" {
		settles = "" // it is about what the double gives, and not about the subject
	}
	if row.Effect == "step" {
		if settles != "" {
			c.Settles = settles
		}
		if row.Joins != "" {
			c.view = ""
		}
		if row.View != "" {
			c.view = row.View
		}
		if row.Each {
			c.each, c.notEach, c.next, c.rest = true, c.next != c.rest, false, false
		}
		c.next = c.next != (row.Negates == "next")
		c.rest = c.rest != (row.Negates == "rest")
		if row.Joins != "" {
			c.joined = Join(row.Joins)
		}
	}
	if row.Effect == "step" && len(row.Subject) > 0 || c.name == "" {
		c.Settles, c.view, c.each, c.notEach = settles, row.View, row.Each, false
		c.subject = Subject{Source: subject.Source, Node: subject.Node, Applied: subject.Applied, Called: subject.Called}
	}
	if row.Use == "must_fail" && settles != "" {
		c.Settles = settles
	}
	if row.Others != "" {
		c.others = row.Others
	}
	given := c.given
	if row.Gives != "" && row.Sets != "binding" {
		given = &Chain{name: row.Gives, members: row.Members == "same"}
		defer func() { c.given = given }()
	}
	switch {
	case row.Returns == "given" && given != nil:
		c.Chain = *given
	case row.Returns == "nothing":
		c.Chain = Chain{}
	case row.Yields != "":
		c.compile = c.compile || row.Evaluated == "compile"
		c.name, c.words, c.members, c.given = row.Yields, strings.Join(row.Words, " "), row.Members == "same", nil
		if row.Gives != "" {
			c.members = false
		}
	case row.Returns != "" && row.Returns != "chain":
		c.Chain = Chain{}
	case row.Words != nil:
		c.words = strings.Join(row.Words, " ")
	}
}

func returned(row *frameworks.CheckRow, chain string) string {
	switch {
	case row.Returns != "":
		return row.Returns
	case chain != "":
		return "chain"
	}
	return "nothing"
}

// settle takes in what a matcher says, and then the negation.
func (r *reader) settle(s *Step, negated bool) {
	s.fold()
	s.Negated = s.Negated != negated
	if !s.Negated || s.Subject.Use != "" && s.Subject.Use != "value" {
		return // to fail in no such way is more than to fail in another
	}
	if s.Each {
		return // that one element fails is not that every one does
	}
	states := s.Row
	if s.States != nil {
		states = s.States
	}
	if states.Negated == "each" {
		s.Kind, s.Negated = frameworks.Excludes, false
		return
	}
	several := 0
	for _, o := range s.Operands {
		switch {
		case o.Role == frameworks.AsTolerance, o.Role == frameworks.AsCount,
			o.Role == frameworks.AsExpected && s.Kind == frameworks.HasKey:
			return // {a: 4} has not the entry a: 3, and it does not lack the key
		case o.Role == frameworks.AsExpected:
			several++
		}
	}
	list := s.Kind == frameworks.Equal || s.Kind == frameworks.NotEqual
	if several > 1 && !list || slices.Contains(s.Compares, "close") {
		return
	}
	if s.Kind.Ordered() && !r.ordered(s.Subject) {
		return
	}
	if k, ok := s.Kind.Negate(); ok {
		s.Kind, s.Negated = k, false
	}
}

// ordered reports whether a subject is known to be a value that is on one side
// of every other, unlike NaN.
func (r *reader) ordered(s Subject) bool {
	switch s.View {
	case "size", "status", "message", "text", "type":
		return true
	case "":
		t := frameworks.ArgumentType("")
		if s.Node.Valid() {
			t = r.typeOf(s.Node)
		}
		return t == "integer" || t == "text"
	}
	return false
}

// combined marks a check with two tolerances whose row does not say which of
// them holds.
func (s *Step) combined() {
	tolerances := 0
	for _, o := range s.Operands {
		if o.Role == frameworks.AsTolerance {
			tolerances++
		}
	}
	if tolerances > 1 && s.Row.Combines == "" {
		s.Unknown = append(slices.Clone(s.Unknown), "combines")
	}
}

// doubt keeps what a link leaves open for the checks after it. Without that, a
// step that may negate would read as one that does not.
func (c *chain) doubt(s *Step, starts bool) {
	fields := []string{"effect", "negates", "settles", "joins", "subject", "view", "each", "others"}
	if s.Row.Effect == "check" {
		if !starts {
			return // it is over with this link
		}
		fields = []string{"subject"}
	}
	for _, f := range fields {
		if slices.Contains(s.Unknown, f) && !slices.Contains(c.doubts, f) {
			c.doubts = append(slices.Clone(c.doubts), f)
		}
	}
	r := s.Row
	if slices.Contains([]string{"double", "scoped_state", "ambient"}, r.Effect) || r.Sets != "" || r.Clears {
		return // what a double does says nothing of how it was called
	}
	if slices.Contains(s.Unknown, "options") && !slices.Contains(c.doubts, "options") {
		c.doubts = append(slices.Clone(c.doubts), "options")
	}
	c.gaps = slices.Concat(c.gaps, s.Gaps)
}

func (c *chain) doubtful(s *Step) {
	for _, f := range c.doubts {
		if f == "others" && s.Row.Evaluated != "end" && s.Row.Evaluated != "verified" {
			continue // the calls were made before the check
		}
		if !slices.Contains(s.Unknown, f) {
			s.Unknown = append(slices.Clone(s.Unknown), f)
		}
	}
	s.Gaps = slices.Concat(c.gaps, s.Gaps)
}
