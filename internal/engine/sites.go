package engine

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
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
	s := registrationSites{
		before: registrationFile{owner: from, before: true, moves: moves, source: old, other: current},
		after:  registrationFile{owner: path, moves: moves, source: current, other: old},
	}
	if old.files[from] == "" || old.files[from] == current.files[path] || old.sourceLoss(from) || current.sourceLoss(path) {
		return s
	}
	calls, parents := false, false
	for _, f := range []registrationFile{s.before, s.after} {
		for _, t := range f.source.code[f.owner].Registrations {
			calls = calls || t.Declaration.Kind() == syntax.Call
			parents = parents || t.Parent != nil
		}
	}
	if !calls && !parents {
		return s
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
			at = a[0]
		}
		for _, n := range a {
			s.before.aligned[n] = at
		}
		for _, n := range b {
			s.after.aligned[n] = at
		}
	}
	return s
}

func (f registrationFile) statements(calls, parents bool) map[string][]syntax.Span {
	out := map[string][]syntax.Span{}
	if f.source.index == nil {
		return out
	}
	root := f.source.index.Root(f.owner)
	if root.Valid() {
		for _, n := range root.All(syntax.PartItems) {
			if calls && n.Kind() == syntax.Call || parents && n.Kind() == syntax.Function {
				key := lifecycle.SyntaxHash(n)
				out[key] = append(out[key], n.Span())
			}
		}
	}
	return out
}
