package syntax

import (
	"slices"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// A macro whose expansion supplies a declaration's head, NAME(args) { body }, is
// not C++ until the preprocessor runs. The grammar reads it as a statement with
// no ';' and a stray block, as a function without a type, or as an error that
// can take in the rest of the file. So each one is cut out of the source by its
// brackets, what remains is parsed without it, and its arguments and body are
// parsed on their own.

// cppMacro is one such place, in token positions of its text.
type cppMacro struct {
	name, open, shut   int // NAME ( )
	params, paramsShut int // a second list, as in NAME(a)(int x) { }, or 0
	body, bodyShut     int // { }, or 0
	needsEnd           bool
	bare               bool // the body is a statement without braces
	start, end         int  // in bytes
}

type cppToken struct {
	text       string
	start, end int
	word       bool
	match      int // the bracket that closes this one, or 0
	depth      int // how many #if are open
}

// cppWords can stand before '(' and are no macro.
var cppWords = strings.Fields(`alignas alignof and asm __asm __asm__ __attribute__ bitand bitor catch co_await co_return co_yield compl
	const_cast decltype delete __declspec do dynamic_cast else explicit for if new noexcept not operator or reinterpret_cast
	requires return sizeof static_assert static_cast switch template throw try typeid typeof __typeof__ typename using while xor
	const volatile final override constexpr consteval constinit static inline extern auto void bool char short int long float double
	signed unsigned this case default public private protected namespace class struct union enum friend virtual typedef goto`)

// cppTail can follow a parameter list or an operand, so NAME(x) before it is not a whole statement.
var cppTail = strings.Fields(`and or xor bitand bitor not_eq and_eq or_eq xor_eq const volatile noexcept override final throw try requires`)

func cppScan(src string) []cppToken {
	type frame = []int
	var out []cppToken
	var open frame
	var saved []frame
	line := true // only space since the line began
	add := func(start, end int, word bool) {
		out = append(out, cppToken{text: src[start:end], start: start, end: end, word: word, depth: len(saved)})
	}
	for i := 0; i < len(src); {
		ch := src[i]
		switch {
		case ch == '\n':
			line = true
			i++
			continue
		case ch == ' ' || ch == '\t' || ch == '\r' || ch == '\f' || ch == '\v':
			i++
			continue
		case ch == '\\' && i+1 < len(src) && (src[i+1] == '\n' || src[i+1] == '\r'):
			i += 2
			continue
		case strings.HasPrefix(src[i:], "//"):
			i = cppLine(src, i)
			continue
		case strings.HasPrefix(src[i:], "/*"):
			j := strings.Index(src[i+2:], "*/")
			if j < 0 {
				return out
			}
			i += j + 4
			continue
		case ch == '#' && line:
			end := cppLine(src, i)
			switch word := strings.TrimLeft(src[i+1:end], " \t"); {
			case strings.HasPrefix(word, "if"):
				saved = append(saved, slices.Clone(open))
			case strings.HasPrefix(word, "el") && len(saved) > 0:
				open = slices.Clone(saved[len(saved)-1])
			case strings.HasPrefix(word, "endif") && len(saved) > 0:
				saved = saved[:len(saved)-1]
			}
			i = end
			continue
		}
		line = false
		start := i
		switch {
		case ch == '"' || ch == '\'':
			i = cppQuoted(src, i, false)
			add(start, i, false)
		case ch >= '0' && ch <= '9':
			for i < len(src) && (cppLetter(src[i]) || src[i] == '.' || src[i] == '\'' && i+1 < len(src) && cppLetter(src[i+1]) || (src[i] == '+' || src[i] == '-') && strings.IndexByte("eEpP", src[i-1]) >= 0 && !strings.HasPrefix(src[start:], "0x")) {
				i++
			}
			add(start, i, false)
		case cppLetter(ch):
			for i < len(src) && cppLetter(src[i]) {
				i++
			}
			if i < len(src) && (src[i] == '"' || src[i] == '\'') && slices.Contains([]string{"R", "L", "u", "U", "u8", "LR", "uR", "UR", "u8R"}, src[start:i]) {
				i = cppQuoted(src, i, src[i-1] == 'R')
				add(start, i, false)
				continue
			}
			add(start, i, true)
		case strings.HasPrefix(src[i:], "::"):
			i += 2
			add(start, i, false)
		default:
			i++
			add(start, i, false)
			switch at := len(out) - 1; ch {
			case '(', '[', '{':
				open = append(open, at)
			case ')', ']', '}':
				// A bracket that does not fit closes nothing.
				if n := len(open); n > 0 && strings.Contains("()[]{}", out[open[n-1]].text+string(ch)) {
					out[open[n-1]].match = at
					open = open[:n-1]
				}
			}
		}
	}
	return out
}

func cppLetter(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80 || c == '$'
}

// cppLine returns the end of a line that a backslash can continue.
func cppLine(src string, i int) int {
	for i < len(src) && src[i] != '\n' {
		if src[i] == '\\' && i+1 < len(src) {
			if i++; src[i] == '\r' && i+1 < len(src) {
				i++
			}
		}
		i++
	}
	return i
}

// cppQuoted returns the end of the text that opens at i.
func cppQuoted(src string, i int, raw bool) int {
	if raw {
		if p := strings.IndexByte(src[i:], '('); p >= 0 {
			mark := ")" + src[i+1:i+p] + "\""
			if j := strings.Index(src[i+p:], mark); j >= 0 {
				return i + p + j + len(mark)
			}
		}
		return len(src)
	}
	quote := src[i]
	for i++; i < len(src) && src[i] != quote && src[i] != '\n'; i++ {
		if src[i] == '\\' {
			i++
		}
	}
	return min(i+1, len(src))
}

// cppFrame is what is known of the statement being read inside one bracket.
type cppFrame struct {
	start     bool // a statement can begin here
	first     string
	count     int
	class     bool     // the bracket holds members
	block     bool     // the bracket holds statements
	names     []string // the words of the class head, one of which names its constructors
	head      bool     // the statement so far is the head of a class
	headNames []string
	resumes   bool // after this bracket the parent can begin a statement
}

// cppLook asks the grammar about ranges of the source that a macro was found in.
type cppLook struct {
	broken   func(start, end int) bool // it failed to read a call there
	unended  func(at int) bool         // it missed a ';' there
	declares func(start, end int) bool // the statement there is a declaration
}

// find returns the outermost macros that begin at or after from.
func (s *cppSource) find(from int, look cppLook) []cppMacro {
	toks := s.toks
	var out []cppMacro
	stack := []cppFrame{{start: true}}
	at := func(i int) string {
		if i >= 0 && i < len(toks) {
			return toks[i].text
		}
		return ""
	}
	for i := 0; i < len(toks); i++ {
		t, f := toks[i], &stack[len(stack)-1]
		if f.start && t.start >= from && t.word && at(i+1) == "(" && toks[i+1].match > 0 && !slices.Contains(cppWords, t.text) && !(f.class && slices.Contains(f.names, t.text)) {
			if m, ok := cppMacroAt(toks, i, f, look); ok {
				out = append(out, m)
				last := max(m.shut, m.bodyShut)
				f.start, f.count, f.first = m.body > 0 || m.needsEnd, 0, ""
				if !f.start {
					f.count, f.first = 1, t.text
				}
				i = last
				continue
			}
		}
		switch t.text {
		case "(", "[", "{":
			next := cppFrame{}
			switch {
			case t.text == "{":
				next.start = true
				next.block = at(i-1) == ")" || f.first != "namespace" && f.first != "extern" && f.first != "inline"
				if f.head && at(i-1) != ")" {
					next.class, next.block, next.names = true, false, f.headNames
				}
				next.resumes = true
			case t.text == "(":
				next.resumes = i > 0 && (slices.Contains([]string{"if", "for", "while", "switch"}, at(i-1)) || at(i-1) == "constexpr" && at(i-2) == "if")
			default:
				next.resumes = f.start && at(i+1) == "["
			}
			if f.count == 0 {
				f.first = t.text
			}
			f.count++
			f.start = false
			if t.match == 0 {
				continue // it never closes, so what follows is read as if it were absent
			}
			stack = append(stack, next)
			continue
		case ")", "]", "}":
			if len(stack) > 1 {
				resumes := f.resumes
				stack = stack[:len(stack)-1]
				if resumes {
					p := &stack[len(stack)-1]
					*p = cppFrame{start: true, class: p.class, block: p.block, names: p.names, resumes: p.resumes}
				}
			}
			continue
		case ";":
			*f = cppFrame{start: true, class: f.class, block: f.block, names: f.names, resumes: f.resumes}
			continue
		case "else", "do", "try":
			f.start = true
			continue
		case ":":
			if f.count == 1 && cppIsWord(f.first) || slices.Contains([]string{"case", "default", "public", "private", "protected"}, f.first) {
				*f = cppFrame{start: true, class: f.class, block: f.block, names: f.names, resumes: f.resumes}
				continue
			}
			f.start = false
			f.count++
			if f.head {
				f.headNames = append(f.headNames, ":")
			}
			continue
		case "class", "struct", "union":
			if at(i-1) != "enum" {
				f.head = true
			}
		}
		if f.count == 0 {
			f.first = t.text
		}
		f.count++
		f.start = false
		if f.head && t.word && !slices.Contains(f.headNames, ":") {
			f.headNames = append(f.headNames, t.text)
		}
	}
	return out
}

func cppIsWord(s string) bool { return s != "" && cppLetter(s[0]) && (s[0] < '0' || s[0] > '9') }

// cppMacroAt reads the macro at token i, where a statement can begin.
func cppMacroAt(toks []cppToken, i int, f *cppFrame, look cppLook) (cppMacro, bool) {
	m := cppMacro{name: i, open: i + 1, shut: toks[i+1].match}
	next := cppToken{}
	if m.shut+1 < len(toks) {
		next = toks[m.shut+1]
	}
	if next.text == "(" && next.match > 0 && next.match+1 < len(toks) && toks[next.match+1].text == "{" {
		m.params, m.paramsShut = m.shut+1, next.match
		next = toks[m.paramsShut+1]
	}
	last := m.shut
	switch {
	case next.text == "{" && next.match > 0:
		m.body = max(m.shut, m.paramsShut) + 1
		m.bodyShut = next.match
		last = m.bodyShut
	case next.text == "{":
		return m, false
	case next.word && !slices.Contains(cppTail, next.text):
		// Without braces the next statement can be the body, as after SECTION("a").
		// A declaration is none, since its scope would end with it.
		if end := cppStatement(toks, m.shut+1); f.block && end > 0 && (toks[m.shut+2].text == "(" || !look.declares(next.start, toks[end].end)) {
			m.body, m.bodyShut, m.bare = m.shut+1, end, true
			last = end
		} else {
			m.needsEnd = true
		}
	case next.text == "" || next.text == "}" || next.text == "[" && toks[m.shut+1].match > 0:
		if !look.unended(toks[m.shut].end) {
			return m, false
		}
		m.needsEnd = true
	case f.class && next.text == ";":
	case !look.broken(toks[i].start, toks[m.shut].end):
		return m, false
	}
	m.start, m.end = toks[i].start, toks[last].end
	// A condition of the preprocessor that begins or ends inside cuts it apart.
	for _, t := range toks[i : last+1] {
		if t.depth < toks[i].depth {
			return m, false
		}
	}
	return m, toks[last].depth == toks[i].depth
}

// cppStatement returns the last token of the statement that begins at i, or 0.
func cppStatement(toks []cppToken, i int) int {
	at := func(i int) cppToken {
		if i < len(toks) {
			return toks[i]
		}
		return cppToken{}
	}
	t := at(i)
	switch t.text {
	case "{":
		return t.match
	case "if", "for", "while", "switch":
		if at(i+1).text == "constexpr" {
			i++
		}
		if at(i+1).match == 0 {
			return 0
		}
		end := cppStatement(toks, at(i+1).match+1)
		if end > 0 && t.text == "if" && at(end+1).text == "else" {
			return cppStatement(toks, end+2)
		}
		return end
	case "do":
		if end := cppStatement(toks, i+1); end > 0 && at(end+2).match > 0 && at(at(end+2).match+1).text == ";" {
			return at(end+2).match + 1
		}
		return 0
	case "try":
		end := at(i + 1).match
		for end > 0 && at(end+1).text == "catch" && at(end+2).match > 0 {
			end = at(at(end+2).match + 1).match
		}
		return end
	}
	if t.word && !slices.Contains(cppWords, t.text) && at(i+1).text == "(" && at(i+1).match > 0 {
		next := at(at(i+1).match + 1)
		if next.text == "{" || next.word && !slices.Contains(cppTail, next.text) {
			return cppStatement(toks, at(i+1).match+1)
		}
	}
	for ; i < len(toks); i++ {
		switch t := toks[i]; {
		case t.text == ";":
			return i
		case t.match > 0:
			i = t.match
		case strings.Contains(")]}{([", t.text):
			return 0
		}
	}
	return 0
}

// cppMask puts m() or m(); in place of each macro and keeps every other position.
func cppMask(src string, macros []cppMacro) (string, []cppMacro) {
	buf := []byte(src)
	var kept []cppMacro
	for _, m := range macros {
		short := "m()"
		if m.body > 0 || m.needsEnd {
			short = "m();"
		}
		if m.end-m.start < len(short) || strings.ContainsAny(src[m.start:m.start+len(short)], "\r\n") {
			continue
		}
		for i := m.start; i < m.end; i++ {
			if buf[i] != '\n' && buf[i] != '\r' {
				buf[i] = ' '
			}
		}
		copy(buf[m.start:], short)
		kept = append(kept, m)
	}
	return string(buf), kept
}

// cppSource is source with the macros taken out, and its tree.
type cppSource struct {
	text, masked string // of the same length
	toks         []cppToken
	macros       []cppMacro
	tree         *ts.Tree // nil when it takes too much work
}

// cppParse returns nil when the work that a file may take is spent.
func (c *converter) cppParse(text string) *ts.Tree {
	if !c.spend(len(text)) {
		return nil
	}
	return c.parser.Parse([]byte(text), nil)
}

// cppRead parses text without the macros that begin at or after from. A tree of
// the text as it is may be known.
func (c *converter) cppRead(text string, from int, root *ts.Node) *cppSource {
	s := &cppSource{text: text, toks: cppScan(text)}
	var own *ts.Tree
	// Only some questions need the tree of the unmasked text, which is slow to
	// parse when macros are nested in it.
	asIs := func() *ts.Node {
		if root == nil {
			if own = c.cppParse(text); own != nil {
				root = own.RootNode()
			}
		}
		return root
	}
	var missing map[int]bool
	s.masked, s.macros = cppMask(text, s.find(from, cppLook{
		broken: func(start, end int) bool {
			root := asIs()
			return root != nil && root.HasError() && c.cppBroken(s, root, start, end)
		},
		unended: func(at int) bool {
			if missing == nil {
				missing = map[int]bool{}
				if root := asIs(); root != nil {
					cppMissing(root, missing)
				}
			}
			return missing[at]
		},
		declares: func(start, end int) bool {
			t := c.cppParse("{" + text[start:end] + "}")
			if t == nil {
				return false
			}
			defer t.Close()
			first := cppOnly(t.RootNode(), "compound_statement")
			return first != nil && first.NamedChildCount() > 0 && !strings.HasSuffix(first.NamedChild(0).Kind(), "_statement")
		},
	}))
	if len(s.macros) == 0 && own != nil {
		s.tree = own
		return s
	}
	if own != nil {
		own.Close()
	}
	s.tree = c.cppParse(s.masked)
	return s
}

// cppBroken reports whether the grammar failed on the call there and reading its
// arguments one by one does better.
func (c *converter) cppBroken(s *cppSource, root *ts.Node, start, end int) bool {
	n := root.DescendantForByteRange(uint(start), uint(end))
	call := n != nil && n.Kind() == "call_expression" && int(n.StartByte()) == start && int(n.EndByte()) == end
	if call && !n.HasError() {
		return false
	}
	open := slices.IndexFunc(s.toks, func(t cppToken) bool { return t.start > start && t.text == "(" })
	pieces := c.cppArguments(s, open, s.toks[open].match)
	whole := !slices.ContainsFunc(pieces, func(p cppPiece) bool { return p.source == nil })
	only := len(pieces) == 1 && pieces[0].form == "arguments"
	for _, p := range pieces {
		if p.source != nil {
			p.source.tree.Close()
		}
	}
	return !only && (whole || !call)
}

func cppMissing(n *ts.Node, out map[int]bool) {
	if n.IsMissing() {
		out[int(n.StartByte())] = true
	}
	for i := range n.ChildCount() {
		if k := n.Child(i); k.HasError() || k.IsMissing() {
			cppMissing(k, out)
		}
	}
}

// cppOnly returns n's only named child if it has that kind.
func cppOnly(n *ts.Node, kind string) *ts.Node {
	if n == nil || n.NamedChildCount() != 1 || n.NamedChild(0).Kind() != kind {
		return nil
	}
	return n.NamedChild(0)
}

// cppPiece is a run of macro arguments that parses in one way.
type cppPiece struct {
	form       string
	start, end int
	source     *cppSource // nil for tokens that are no C++
	prefix     int
	held       *ts.Node // what the piece itself became
}

// The ways to read an argument, with the text put around it.
var cppReadings = []struct{ form, before, after string }{
	{"argument", "m(", ");"}, {"type", "using m=", ";"}, {"parameters", "void m", ";"}, {"block", "", ""}, {"statement", "{", ";}"},
}

func (c *converter) cppTry(text string, start, end int, form, before, after string) (cppPiece, bool) {
	text = text[start:end]
	brace, paren := strings.HasPrefix(text, "{"), strings.HasPrefix(text, "(")
	if form == "block" && !brace || form == "statement" && brace || form == "parameters" && !paren {
		return cppPiece{}, false
	}
	p := cppPiece{form: form, start: start, end: end, prefix: len(before), source: c.cppRead(before+text+after, len(before), nil)}
	if p.source.tree == nil {
		return cppPiece{}, false
	}
	root := p.source.tree.RootNode()
	switch form {
	case "arguments", "argument":
		call := cppOnly(cppOnly(root, "expression_statement"), "call_expression")
		if call == nil {
			break
		}
		list := call.ChildByFieldName("arguments")
		if list != nil && list.Kind() == "argument_list" && int(list.EndByte()) == len(p.source.masked)-1 && (form == "arguments" || list.NamedChildCount() == 1) {
			p.held = list
		}
	case "type":
		if a := cppOnly(root, "alias_declaration"); a != nil {
			p.held = a.ChildByFieldName("type")
		}
	case "parameters":
		if d := cppOnly(root, "declaration"); d != nil && d.ChildByFieldName("declarator").Kind() == "function_declarator" {
			p.held = d.ChildByFieldName("declarator").ChildByFieldName("parameters")
		}
	default:
		p.held = cppOnly(root, "compound_statement")
	}
	if root.HasError() || p.held == nil {
		p.source.tree.Close()
		return cppPiece{}, false
	}
	return p, true
}

// cppArguments splits what stands between a macro's brackets.
func (c *converter) cppArguments(s *cppSource, open, shut int) []cppPiece {
	if open+1 == shut {
		return nil
	}
	if p, ok := c.cppTry(s.text, s.toks[open+1].start, s.toks[shut-1].end, "arguments", "m(", ");"); ok {
		return []cppPiece{p}
	}
	var runs [][2]int
	begin := open + 1
	for i := open + 1; i <= shut; i++ {
		if i == shut || s.toks[i].text == "," {
			if i > begin {
				runs = append(runs, [2]int{s.toks[begin].start, s.toks[i-1].end})
			}
			begin = i + 1
		} else if s.toks[i].match > 0 {
			i = min(s.toks[i].match, shut-1)
		}
	}
	var out []cppPiece
	for i := 0; i < len(runs); {
		p, next := cppPiece{start: runs[i][0], end: runs[i][1]}, i+1
	search:
		// A comma between angle brackets does not end an argument.
		for j := i; j < len(runs) && j < i+8; j++ {
			for _, r := range cppReadings {
				if got, ok := c.cppTry(s.text, runs[i][0], runs[j][1], r.form, r.before, r.after); ok {
					p, next = got, j+1
					break search
				}
			}
		}
		out = append(out, p)
		i = next
	}
	return out
}

// cppMacroBody reads a file, or the text that a #define gives a name.
func cppMacroBody(c *converter, it item, _ groups, rest *rule) []*Draft {
	for _, k := range it.kids {
		c.read[k.node.Id()] = true // each is read again from the masked source
	}
	if k := it.node.Kind(); k == "preproc_def" || k == "preproc_function_def" {
		return c.cppDefine(it)
	}
	text := string(c.source)
	s := c.cppRead(text, 0, it.node)
	out := c.cppDrafts(s, func(root item) []*Draft {
		if root.node.IsError() {
			loss := &Draft{Kind: Loss, Span: spanOf(root), Attrs: map[Attr]string{AttrForm: "error"}}
			return []*Draft{{Kind: Module, Span: spanOf(root), Parts: map[Part][]*Draft{PartItems: c.children(root), PartUnread: {loss}}}}
		}
		return keep(c.make(root, rest), c.unread(root, c.ignored(rest)))
	})
	if s.tree == nil {
		out = []*Draft{{Kind: Module, Span: spanOf(it), Parts: map[Part][]*Draft{PartItems: out}}}
	}
	lines := []int{0}
	for i := range len(text) {
		if text[i] == '\n' {
			lines = append(lines, i+1)
		}
	}
	cppEach(out, func(d *Draft) {
		i, found := slices.BinarySearch(lines, d.Span.Start)
		if !found {
			i--
		}
		d.Span.Line, d.Span.Column = i+1, d.Span.Start-lines[i]+1
	})
	return out
}

func cppEach(in []*Draft, do func(*Draft)) {
	for _, d := range in {
		do(d)
		for _, children := range d.Parts {
			cppEach(children, do)
		}
	}
}

// cppDrafts converts what pick chooses from the masked source and puts the
// macros back. Its spans are those of the source's own text.
func (c *converter) cppDrafts(s *cppSource, pick func(root item) []*Draft) []*Draft {
	if s.tree == nil {
		return []*Draft{cppTokens(0, len(s.text), overWork)}
	}
	source, held := c.source, c.item
	c.source = []byte(s.masked)
	c.trees = append(c.trees, s.tree)
	out := pick(c.open(s.tree.RootNode()))
	c.source, c.item = source, held
	left := map[int]cppMacro{}
	for _, m := range s.macros {
		left[m.start] = m
	}
	var put func([]*Draft)
	put = func(in []*Draft) {
		for _, d := range in {
			if m, ok := left[d.Span.Start]; ok && d.isPlaceholder() {
				delete(left, d.Span.Start)
				*d = *c.cppCall(s, m)
				continue
			}
			for _, p := range d.Kind.Parts() {
				put(d.Parts[p])
			}
		}
	}
	put(out)
	for _, m := range s.macros {
		if _, lost := left[m.start]; lost {
			// Its place did not parse. It must not disappear.
			d := &Draft{Kind: Opaque, Span: Span{Start: m.start, End: m.end}, Attrs: map[Attr]string{AttrReason: "a macro where nothing could be read"}, Parts: map[Part][]*Draft{PartInside: {c.cppCall(s, m)}}}
			if len(out) == 0 {
				out = append(out, d)
				continue
			}
			cppHolder(out[len(out)-1], m).put(PartUnread, []*Draft{d})
		}
	}
	return out
}

// isPlaceholder holds for what m() or, among members, m(); becomes.
func (d *Draft) isPlaceholder() bool {
	if d.Kind == Function {
		return true
	}
	return d.Kind == Call && len(d.Parts[PartCallee]) == 1 && d.Parts[PartCallee][0].Attrs[AttrText] == "m" && len(d.Parts[PartArguments]) == 0
}

// cppHolder returns the innermost draft around a macro.
func cppHolder(d *Draft, m cppMacro) *Draft {
	for _, p := range d.Kind.Parts() {
		for _, x := range d.Parts[p] {
			if x.Span.Start <= m.start && x.Span.End >= m.end {
				return cppHolder(x, m)
			}
		}
	}
	return d
}

// cppMove turns spans of a wrapped piece into spans of the text it came from.
func cppMove(in []*Draft, prefix, start, end int) []*Draft {
	cppEach(in, func(d *Draft) {
		d.Span.Start = min(max(d.Span.Start-prefix+start, start), end)
		d.Span.End = min(max(d.Span.End-prefix+start, start), end)
	})
	return in
}

func cppTokens(start, end int, reason string) *Draft {
	return &Draft{Kind: Opaque, Span: Span{Start: start, End: end}, Attrs: map[Attr]string{AttrReason: reason}}
}

// cppCall makes the call for a macro.
func (c *converter) cppCall(s *cppSource, m cppMacro) *Draft {
	name := s.toks[m.name]
	d := &Draft{Kind: Call, Span: Span{Start: m.start, End: m.end}, Attrs: map[Attr]string{AttrForm: "macro"}}
	d.put(PartCallee, []*Draft{{Kind: Name, Span: Span{Start: name.start, End: name.end}, Attrs: map[Attr]string{AttrText: name.text}}})
	call := true
	for _, p := range c.cppArguments(s, m.open, m.shut) {
		d.put(PartArguments, c.cppArgument(p))
		call = call && (p.form == "argument" || p.form == "arguments")
	}
	if m.body == 0 {
		if call && !m.needsEnd && s.text[m.end-1] == ')' {
			d.Attrs[AttrForm] = "plain" // what the grammar would have made of it
		}
		return d
	}
	from, to := s.toks[m.body].start, s.toks[m.bodyShut].end
	if m.params > 0 {
		from = s.toks[m.params].start
		const before = "auto m=[]"
		r := c.cppRead(before+s.text[from:to]+";", len(before), nil)
		got := c.cppDrafts(r, func(root item) []*Draft {
			if n := cppFirst(root.node, "lambda_expression"); n != nil && !root.node.HasError() {
				return c.convert(c.open(n))
			}
			return nil
		})
		if len(got) == 1 && got[0].Kind == Lambda {
			d.put(PartBlock, cppMove(got, len(before), from, to))
			return d
		}
		d.put(PartUnread, []*Draft{cppTokens(from, s.toks[m.paramsShut].end, "a macro's second list that is no parameter list")})
		from = s.toks[m.body].start
	}
	before, after := "", ""
	if m.bare {
		before, after = "{", "}"
	}
	r := c.cppRead(before+s.text[from:to]+after, 1, nil)
	got := c.cppDrafts(r, func(root item) []*Draft {
		if root.node.IsError() {
			return c.convert(root)
		}
		return keep(c.children(root), c.losses(root))
	})
	if len(got) != 1 || got[0].Kind != Block {
		got = []*Draft{{Kind: Block, Span: Span{Start: 0, End: len(r.text)}, Parts: map[Part][]*Draft{PartItems: got}}}
	}
	d.put(PartBlock, cppMove(got, len(before), from, to))
	return d
}

func cppFirst(n *ts.Node, kind string) *ts.Node {
	if n.Kind() == kind {
		return n
	}
	for i := range n.NamedChildCount() {
		if x := cppFirst(n.NamedChild(i), kind); x != nil {
			return x
		}
	}
	return nil
}

func (c *converter) cppArgument(p cppPiece) []*Draft {
	if p.source == nil {
		reason := "macro arguments that are no C++"
		if *c.left < 0 {
			reason = overWork
		}
		return wrap([]*Draft{cppTokens(p.start, p.end, reason)}, Argument)
	}
	return wrap(cppMove(c.cppDrafts(p.source, func(item) []*Draft {
		got := c.convert(c.open(p.held))
		if p.form == "parameters" {
			return []*Draft{{Kind: Type, Span: Span{End: len(p.source.text)}, Attrs: map[Attr]string{AttrForm: "function"}, Parts: map[Part][]*Draft{PartArguments: got}}}
		}
		return got
	}), p.prefix, p.start, p.end), Argument)
}

// cppDefine gives a macro's definition the shape of what it stands for: a
// constant, or a function whose parameters are passed by name.
func (c *converter) cppDefine(it item) []*Draft {
	name, value := it.node.ChildByFieldName("name"), it.node.ChildByFieldName("value")
	span := spanOf(it)
	if len(c.source) >= span.End && span.End > span.Start && c.source[span.End-1] == '\n' {
		span.End--
	}
	label := &Draft{Kind: Name, Span: spanOf(item{node: name}), Attrs: map[Attr]string{AttrText: name.Utf8Text(c.source), AttrSpace: "macro"}}
	var body []*Draft
	if value != nil {
		body = c.cppValue(value)
	}
	if it.node.Kind() == "preproc_def" {
		d := &Draft{Kind: Binding, Span: span, Flags: []Flag{IsDeclares, IsConstant}, Attrs: map[Attr]string{AttrScope: "module"}, Parts: map[Part][]*Draft{PartTargets: {label}}}
		d.put(PartValues, body)
		return []*Draft{d}
	}
	d := &Draft{Kind: Function, Span: span, Attrs: map[Attr]string{AttrName: label.Attrs[AttrText], AttrSpace: "macro"}}
	params := it.node.ChildByFieldName("parameters")
	for i := range params.ChildCount() {
		k := params.Child(i)
		p := &Draft{Kind: Parameter, Span: spanOf(item{node: k}), Attrs: map[Attr]string{AttrBy: "name"}}
		switch k.Kind() {
		case "identifier":
			p.put(PartTarget, []*Draft{{Kind: Name, Span: p.Span, Attrs: map[Attr]string{AttrText: k.Utf8Text(c.source)}}})
		case "...":
			p.Attrs[AttrVariadic] = "list"
			p.put(PartTarget, []*Draft{{Kind: Name, Span: p.Span, Attrs: map[Attr]string{AttrText: "__VA_ARGS__"}}})
		default:
			continue
		}
		d.put(PartParameters, []*Draft{p})
	}
	if len(body) != 1 {
		body = []*Draft{{Kind: Block, Span: span, Parts: map[Part][]*Draft{PartItems: body}}}
	}
	d.put(PartBody, body)
	return []*Draft{d}
}

// cppValue reads the text of a definition as an expression, a type or statements.
func (c *converter) cppValue(n *ts.Node) []*Draft {
	from, to := int(n.StartByte()), int(n.EndByte())
	raw := []byte(string(c.source[from:to]))
	for i := range raw {
		if raw[i] == '\\' && i+1 < len(raw) && (raw[i+1] == '\n' || raw[i+1] == '\r') {
			raw[i] = ' ' // a continued line
		}
	}
	text := string(raw)
	toks := cppScan(text)
	if len(toks) == 0 {
		return nil
	}
	start, end := toks[0].start, toks[len(toks)-1].end
	for _, r := range cppReadings {
		if r.form == "parameters" {
			continue
		}
		if p, ok := c.cppTry(text, start, end, r.form, r.before, r.after); ok {
			got := cppMove(c.cppArgument(p), 0, from, to)
			return got[0].Parts[PartValue]
		}
	}
	return []*Draft{cppTokens(from+start, from+end, "the text of a macro that is no C++ by itself")}
}
