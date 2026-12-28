package engine

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Translate each declaration through its own file transfer. A helper
// can move without its calling test, or vice versa.
type registrationFile struct {
	owner         string
	moves         fileMoves
	before        bool
	source, other *snapshot
	aligned       map[syntax.Span]syntax.Span
}

type siteKey struct {
	path            string
	start, end      int
	fixed, repeated bool
}

func (f registrationFile) siteKey(path string, span syntax.Span) siteKey {
	transfer := f.moves.at(path)
	peer, relative := transfer.from, transfer.from
	if f.before {
		peer, relative = transfer.to, path
	}
	if relative == "" {
		relative = path
	}
	if path == f.owner {
		if at, ok := f.aligned[span]; ok {
			if at == (syntax.Span{}) {
				return siteKey{path: relative, repeated: true}
			}
			return siteKey{path: relative, start: at.Start, end: at.End, fixed: true}
		}
	}
	loc := siteKey{path: relative}
	if f.source != nil && f.source.files[path] != "" && f.source.files[path] == f.other.files[peer] {
		loc.start, loc.end, loc.fixed = span.Start, span.End, true
	}
	return loc
}

// A nested registration can start several levels below the test
// that invokes its helper. Discovery marks unlisted and empty loops
// RowsUnknown. Known inputs need no parent ordinal to prove enrollment.
func (f registrationFile) caller(reg *lifecycle.Test) (siteKey, bool) {
	root := reg
	for {
		if root.Provisional || root.RowsUnknown {
			return siteKey{}, true
		}
		if root.Parent == nil {
			break
		}
		root = root.Parent
	}
	n := root.Declaration
	site := f.siteKey(n.Tree().Path(), n.Span())
	return site, site.repeated
}

type registrationSites struct{ before, after registrationFile }

// Edited owners can contain calls that only one revision registers.
// Compare complete top-level declarations, including those not enrolled,
// without guessing from a title, adjacent statements or statement order.
func (moves fileMoves) sitesBetween(old, current *snapshot, from, path string) registrationSites {
	s := moves.files(old, current, from, path)
	s.align(false)
	return s
}

func (moves fileMoves) files(old, current *snapshot, from, path string) registrationSites {
	return registrationSites{
		before: registrationFile{owner: from, before: true, moves: moves, source: old, other: current},
		after:  registrationFile{owner: path, moves: moves, source: current, other: old},
	}
}

// Routes also need the calls inside a helper that still has the same syntax.
func (s *registrationSites) align(routes bool) {
	old, current, from, path := s.before.source, s.after.source, s.before.owner, s.after.owner
	if old.files[from] == "" || old.files[from] == current.files[path] || old.sourceLoss(from) || current.sourceLoss(path) {
		return
	}
	calls, parents := routes, routes
	for _, f := range []registrationFile{s.before, s.after} {
		for _, t := range f.source.code[f.owner].Registrations {
			calls = calls || t.Declaration.Kind() == syntax.Call
			parents = parents || t.Parent != nil
		}
	}
	if !calls && !parents {
		return
	}
	left, right := s.before.statements(calls, parents), s.after.statements(calls, parents)
	s.before.aligned = map[syntax.Span]syntax.Span{}
	s.after.aligned = map[syntax.Span]syntax.Span{}
	for key, a := range left {
		b := right[key]
		if len(b) == 0 {
			continue
		}
		var at syntax.Span
		if len(a) == 1 && len(b) == 1 {
			at = a[0].Span()
			if routes {
				alignCalls(s.after.aligned, a[0], b[0])
			}
		}
		for _, n := range a {
			s.before.aligned[n.Span()] = at
		}
		for _, n := range b {
			s.after.aligned[n.Span()] = at
		}
	}
}

func (f registrationFile) statements(calls, parents bool) map[string][]syntax.Node {
	out := map[string][]syntax.Node{}
	if f.source.index == nil {
		return out
	}
	root := f.source.index.Root(f.owner)
	if root.Valid() {
		for _, n := range root.All(syntax.PartItems) {
			if calls && n.Kind() == syntax.Call || parents && n.Kind() == syntax.Function {
				key := lifecycle.SyntaxHash(n)
				out[key] = append(out[key], n)
			}
		}
	}
	return out
}

// Only descend inside a unique, complete pair of identical statements.
// Position within the statement then distinguishes even identical calls.
func alignCalls(into map[syntax.Span]syntax.Span, before, after syntax.Node) {
	if before.Kind() != after.Kind() {
		return
	}
	if after.Kind() == syntax.Call {
		into[after.Span()] = before.Span()
	}
	a, b := before.Children(), after.Children()
	if len(a) == len(b) {
		for i := range a {
			alignCalls(into, a[i], b[i])
		}
	}
}

// Compare routes only for unchanged owners. A shared helper may have changed
// separately. Align each such file once for the whole coverage pass.
type openRoutes struct {
	registrationFile
	helpers map[string]registrationFile
}

func (r *openRoutes) previous(n syntax.Node) siteKey {
	path := n.Tree().Path()
	at := r.siteKey(path, n.Span())
	if at.fixed {
		return at
	}
	f, ok := r.helpers[path]
	if !ok {
		if r.helpers == nil {
			r.helpers = map[string]registrationFile{}
		}
		pair := r.moves.files(r.other, r.source, r.moves.at(path).from, path)
		pair.align(true)
		f = pair.after
		r.helpers[path] = f
	}
	return f.siteKey(path, n.Span())
}

// Walk from the gap back to its enclosing test, borrowing the same
// helper calls and parent chain as a registered child.
func (r *openRoutes) key(u *lifecycle.Unclassified, current bool) string {
	if u.Parent == nil {
		return "file"
	}
	var key strings.Builder
	write := func(n syntax.Node) bool {
		path, span := n.Tree().Path(), n.Span()
		if current {
			at := r.previous(n)
			if !at.fixed {
				return false
			}
			path, span.Start, span.End = at.path, at.start, at.end
		}
		fmt.Fprintf(&key, "%q:%d:%d;", path, span.Start, span.End)
		return true
	}
	for parent, via := u.Parent, u.Via; parent != nil; parent, via = parent.Parent, parent.Via {
		if !write(parent.Declaration) {
			return ""
		}
		for _, n := range via {
			if !write(n) {
				return ""
			}
		}
		key.WriteByte('/')
	}
	return key.String()
}

func (r *openRoutes) change(path string) string {
	old, next := r.other.code[path], r.source.code[path]
	// A file can lose its last proof of test code and remain unclassifiable
	// because its syntax is incomplete, without any open registration.
	if len(next.OpenSites) == 0 && old.Tests && !next.Tests && r.source.index.Losses(path) > 0 {
		return next.Why
	}
	order := func(a, b index.Location) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), cmp.Compare(a.Start, b.Start), cmp.Compare(a.End, b.End))
	}
	for _, loc := range slices.SortedFunc(maps.Keys(next.OpenSites), order) {
		site := next.OpenSites[loc]
		at := r.previous(site.Declaration)
		prior := old.OpenSites[index.Location{Path: at.path, Start: at.start, End: at.end}]
		if !at.fixed || prior == nil {
			return site.Reason
		}
		known := make(map[string]bool, len(prior.Routes))
		for _, u := range prior.Routes {
			known[r.key(u, false)] = true
		}
		for _, u := range site.Routes {
			if !known[r.key(u, true)] {
				return site.Reason
			}
		}
	}
	return ""
}
