package resolve

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// An include puts the text of a file in its place. So what a name means depends
// on what stands before it, in its own file and in those it includes, and the
// macros of a file that includes this one also hold here.

// opens finds the namespaces that the text of a macro opens. It is seldom a
// whole declaration, so there is no tree of it.
var opens = regexp.MustCompile(`\bnamespace\s+(\w+)`)

// textual reports whether an import puts a file in its place.
func (f *file) textual() bool { return f.rules.ImportPath.By == language.Include }

// texts holds what the files of the tree give to those that include them.
type texts struct {
	of     map[*file]*text
	names  map[string][]*spot // declarations that stand in no function or class
	spaces map[string][]*spot // namespaces, by their full names
	macros map[string][]*spot
	usings map[string][]*spot // using namespace, by the namespace around it
	extra  map[string][]*spot // functions defined by a full name, by the last part of it
	veiled map[string]bool    // namespaces that the text of a macro opens
	open   []string           // the paths of includes that lead out of the tree
}

// spot is one place that gives a name a meaning.
type spot struct {
	file  *file
	d     *decl
	space string // the full name of the namespace around it
	local bool   // no other program can name it
}

// text is one file as others include it.
type text struct {
	file     *file
	includes []*inclusion // in order
	by       []*inclusion // those that name this file
	guard    syntax.Node  // the arm around the whole file that keeps it from being read twice
	reach    func() *reach
}

type inclusion struct {
	in   *file
	d    *decl
	path string
	to   *file
	many []*file // the files it could be
	open string  // why it is not known, or empty
}

// way is one route to a file or to a header that is not in the tree.
type way struct {
	steps []*inclusion
	maybe bool // the build decides one of the steps after the first
}

type reach struct {
	files   map[*file][]*way
	outside []*way // to headers that are not in the tree, or not known
}

func (p *Program) readTexts() {
	t := &texts{
		of: map[*file]*text{}, names: map[string][]*spot{}, spaces: map[string][]*spot{},
		macros: map[string][]*spot{}, usings: map[string][]*spot{}, extra: map[string][]*spot{},
		veiled: map[string]bool{},
	}
	p.texts = t
	for _, f := range p.order {
		if !f.textual() {
			continue
		}
		one := &text{file: f, guard: f.guarded()}
		one.reach = sync.OnceValue(func() *reach { return p.reached(f) })
		t.of[f] = one
		t.collect(f)
	}
	for _, f := range p.order {
		if t.of[f] == nil {
			continue
		}
		for _, d := range f.imports {
			if at := d.from.One(syntax.PartPath); at.Valid() && at.Kind() == syntax.Literal {
				in := p.includes(f, d, at.Literal())
				if in.to == nil && !slices.Contains(t.open, in.path) {
					t.open = append(t.open, in.path)
				}
				t.of[f].includes = append(t.of[f].includes, in)
				if in.to != nil && t.of[in.to] != nil {
					t.of[in.to].by = append(t.of[in.to].by, in)
				}
			}
		}
	}
}

func (p *Program) includes(f *file, d *decl, at syntax.LiteralValue) *inclusion {
	in := &inclusion{in: f, d: d, path: at.Value}
	found := p.paths.included(f.rules.ImportPath, f.path, at.Value, at.Form == "symbol")
	switch {
	case found.reason != "":
		in.open = found.reason
	case found.file != "":
		if in.to = p.files[found.file]; in.to == nil {
			in.open = unloaded
		}
	case len(found.many) > 0:
		in.open = "the path could name several files"
		for _, name := range found.many {
			if other := p.files[name]; other != nil {
				in.many = append(in.many, other)
			}
		}
	}
	return in
}

// included finds the file that an include names: beside the file if the path is
// in quotes, else under any directory, since the build says which are searched.
func (ps *paths) included(rule language.ImportPath, from, text string, angled bool) found {
	if beside := path.Join(path.Dir(from), text); !angled && ps.files[beside] {
		return found{file: beside}
	}
	if strings.HasPrefix(text, ".") {
		return found{}
	}
	got := ps.below(rule, text)
	if !got.none() && slices.Contains(rule.Library.Modules, text) {
		return found{reason: library}
	}
	return got
}

// guarded is the arm that holds a whole file if the arm defines the macro whose
// absence it tests.
func (f *file) guarded() syntax.Node {
	var arm syntax.Node
	for _, n := range f.root.All(syntax.PartItems) {
		if n.Kind() != syntax.Branch || n.Attr(syntax.AttrDecided) != "build" {
			continue
		}
		arms := n.All(syntax.PartArms)
		if len(arms) != 1 || arm.Valid() {
			return syntax.Node{}
		}
		arm = arms[0]
	}
	if !arm.Valid() {
		return arm
	}
	name := absentMacro(arm.One(syntax.PartTest))
	items := arm.One(syntax.PartBody).All(syntax.PartItems)
	if name == "" || len(items) == 0 || items[0].Kind() != syntax.Binding || len(items[0].All(syntax.PartValues)) > 0 {
		return syntax.Node{}
	}
	if target := first(items[0].All(syntax.PartTargets)); isMacro(target) && target.Name() == name {
		return arm
	}
	return syntax.Node{}
}

// absentMacro is the name in a test for a macro that is not defined.
func absentMacro(test syntax.Node) string {
	if !test.Valid() || test.Kind() != syntax.OperatorNode || !slices.Equal(test.Ops(), []syntax.Operator{syntax.OpNot}) {
		return ""
	}
	call := first(test.All(syntax.PartOperands))
	if !call.Valid() || call.Kind() != syntax.Call || call.One(syntax.PartCallee).Attr(syntax.AttrSpace) != "keyword" {
		return ""
	}
	given := first(call.All(syntax.PartArguments))
	if !given.Valid() || given.Kind() != syntax.Argument || given.One(syntax.PartValue).Kind() != syntax.Name {
		return ""
	}
	return given.One(syntax.PartValue).Name()
}

func isMacro(n syntax.Node) bool { return n.Valid() && n.Attr(syntax.AttrSpace) == "macro" }

func isNamespace(n syntax.Node) bool {
	return n.Valid() && n.Kind() == syntax.Class && n.Attr(syntax.AttrForm) == "namespace"
}

// collect lists what a file declares outside its functions and classes.
func (t *texts) collect(f *file) {
	for n, own := range f.scopes {
		home, ok := f.spaceAround(n)
		if !ok {
			continue
		}
		spaces, hidden := f.spacesOf(home)
		for name, ds := range own.names {
			for _, d := range ds {
				if d.name != name || d.macro || isMacro(d.said) {
					continue
				}
				for _, space := range spaces {
					one := &spot{f, d, space, hidden || d.from.Has(syntax.IsStatic)}
					if !isNamespace(d.node) {
						t.names[name] = append(t.names[name], one)
						continue
					}
					parts := f.splitName(space)
					for _, part := range f.splitName(name) {
						parts = append(parts, part)
						t.spaces[f.join(parts)] = append(t.spaces[f.join(parts)], one)
					}
				}
			}
		}
		for _, d := range own.wilds {
			if path := d.from.One(syntax.PartPath); path.Valid() && path.Kind() != syntax.Literal {
				for _, space := range spaces {
					t.usings[space] = append(t.usings[space], &spot{f, d, space, hidden})
				}
			}
		}
	}
	for _, d := range f.added {
		if d.kind == function {
			t.extra[d.name] = append(t.extra[d.name], &spot{file: f, d: d})
		}
	}
	var walk func(syntax.Node)
	walk = func(n syntax.Node) {
		switch {
		case n.Kind() == syntax.Function && isMacro(n):
			t.macros[n.Name()] = append(t.macros[n.Name()], &spot{file: f, d: &decl{kind: function, name: n.Name(), node: n, from: n, home: f.root, macro: true}})
		case n.Kind() == syntax.Binding:
			target := first(n.All(syntax.PartTargets))
			if !isMacro(target) {
				break
			}
			d := &decl{kind: constant, name: target.Name(), node: target, said: target, from: n, home: f.root, value: only(n.All(syntax.PartValues)), macro: true}
			if n.Has(syntax.IsRemoves) {
				d.kind = removal
			}
			t.macros[d.name] = append(t.macros[d.name], &spot{file: f, d: d})
			for _, opened := range opens.FindAllStringSubmatch(f.tree.Source(n.Span()), -1) {
				t.veiled[opened[1]] = true
			}
		}
		for _, c := range n.Children() {
			walk(c)
		}
	}
	walk(f.root)
}

// spaceAround is the file or namespace that the names of a node belong to. It is
// false for a node in a function or class.
func (f *file) spaceAround(n syntax.Node) (syntax.Node, bool) {
	for ; n.Valid(); n = n.Parent() {
		switch n.Kind() {
		case syntax.Module:
			return n, true
		case syntax.Class:
			return n, isNamespace(n)
		case syntax.Block, syntax.Arm, syntax.Branch:
		default:
			return n, false
		}
	}
	return n, false
}

// spacesOf lists the full names under which others find the names of a
// namespace. An inline one also lends them to the namespace around it. hidden is
// true if one of them has no name.
func (f *file) spacesOf(n syntax.Node) (spaces []string, hidden bool) {
	spaces = []string{f.join(f.fullOf(n))}
	inline := true
	for ; n.Valid(); n = n.Parent() {
		if n.Kind() != syntax.Class {
			continue
		}
		hidden = hidden || n.Name() == ""
		inline = inline && n.Has(syntax.IsUnscoped)
		if parts := f.fullOf(n); inline && n.Name() != "" {
			spaces = append(spaces, f.join(parts[:len(parts)-1]))
		}
	}
	return spaces, hidden
}

func (f *file) join(parts []string) string { return strings.Join(parts, f.rules.NamePath.Separator) }

// reached lists the files that a file includes, with those that they include.
func (p *Program) reached(f *file) *reach {
	r := &reach{files: map[*file][]*way{}}
	var visit func(*file, []*inclusion, bool)
	visit = func(at *file, steps []*inclusion, maybe bool) {
		for _, in := range p.texts.of[at].includes {
			w := &way{append(slices.Clone(steps), in), maybe}
			unsure := maybe
			if len(steps) > 0 {
				w.maybe = maybe || p.optional(in.in, in.d.from)
				unsure = w.maybe
			} else {
				unsure = p.optional(in.in, in.d.from)
			}
			if in.to == nil || p.texts.of[in.to] == nil {
				r.outside = append(r.outside, w)
				continue
			}
			known := r.files[in.to]
			if in.to == f || slices.ContainsFunc(known, func(other *way) bool { return !other.doubtful(p) }) || unsure && len(known) > 0 {
				continue
			}
			r.files[in.to] = append(known, w)
			visit(in.to, w.steps, w.maybe)
		}
	}
	visit(f, nil, false)
	return r
}

func (w *way) doubtful(p *Program) bool {
	return w.maybe || p.optional(w.steps[0].in, w.steps[0].d.from)
}

// optional reports whether the build decides if a place is read at all.
func (p *Program) optional(f *file, n syntax.Node) bool {
	maybe, _ := p.stands(f, n, syntax.Node{})
	return maybe
}

// stands says whether the build may leave out a place that another one sees, and
// whether it always does so because the two are in different arms.
func (p *Program) stands(f *file, n, at syntax.Node) (maybe, never bool) {
	for ; n.Valid(); n = n.Parent() {
		up := n.Parent()
		if n.Kind() != syntax.Arm || up.Attr(syntax.AttrDecided) != "build" || n == p.texts.of[f].guard || within(at, n) {
			continue
		}
		maybe = true
		never = never || within(at, up)
	}
	return maybe, never
}

// sighted is a spot as one place sees it.
type sighted struct {
	*spot
	key   []int // where it stands in the text that the includes make
	maybe bool
	steps []*inclusion
}

// view is a place whose text before it counts. whole takes the text after it too.
type view struct {
	file  *file
	at    syntax.Node
	whole bool
}

// see gives the places at which a view shows a spot.
func (q *query) see(v view, s *spot) (out []sighted) {
	at := v.at.Span().Start
	if s.file == v.file {
		if from := s.d.from.Span().Start; from <= at || v.whole {
			if maybe, never := q.stands(v.file, s.d.from, v.at); !never {
				out = append(out, sighted{s, []int{from}, maybe, nil})
			}
		}
		return out
	}
	own := q.texts.of[v.file]
	for _, w := range own.reach().files[s.file] {
		if start := w.steps[0].d.from.Span().Start; start > at && !v.whole {
			continue
		}
		maybe, never := q.stands(v.file, w.steps[0].d.from, v.at)
		if !never {
			out = append(out, sighted{s, append(w.key(), s.d.from.Span().Start), maybe || w.maybe || q.optional(s.file, s.d.from), w.steps})
		}
	}
	return out
}

func (w *way) key() []int {
	var out []int
	for _, in := range w.steps {
		out = append(out, in.d.from.Span().Start)
	}
	return out
}

// beyond lists the headers before a place that are not in the tree.
func (q *query) beyond(v view) []*way {
	var out []*way
	for _, w := range q.texts.of[v.file].reach().outside {
		if v.whole || w.steps[0].d.from.Span().Start <= v.at.Span().Start {
			if _, never := q.stands(v.file, w.steps[0].d.from, v.at); !never {
				out = append(out, w)
			}
		}
	}
	return out
}

func (w *way) last() *inclusion { return w.steps[len(w.steps)-1] }
