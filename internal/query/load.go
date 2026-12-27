package query

import (
	"fmt"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// LoadModules reads only explicitly selected regular files, without descending into subdirectories.
func LoadModules(path string) ([]Source, error) {
	raw, err := docload.Load(path)
	if err != nil {
		return nil, err
	}
	out := make([]Source, len(raw))
	for i, s := range raw {
		out[i] = Source{Name: s.Name, Data: s.Data}
	}
	return out, nil
}

// Both decoders produce the same lossless syntax with source positions.
type syntax struct {
	Span
	object map[string]*syntax
	list   []*syntax
	scalar any
}

func (s *syntax) plain() any {
	if s.object != nil {
		m := map[string]any{}
		for k, v := range s.object {
			m[k] = v.plain()
		}
		return m
	}
	if s.list != nil {
		v := make([]any, len(s.list))
		for i, x := range s.list {
			v[i] = x.plain()
		}
		return v
	}
	return s.scalar
}

type issue struct {
	Span
	msg string
}

func (s *syntax) fail(format string, args ...any) { panic(issue{s.Span, fmt.Sprintf(format, args...)}) }

// located runs fn and returns the first issue it raises with its position.
func located(fn func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			i, ok := r.(issue)
			if !ok {
				panic(r)
			}
			err = fmt.Errorf("%s:%d:%d: %s", i.File, i.Line, i.Column, i.msg)
		}
	}()
	fn()
	return nil
}

type reader struct {
	Source
}

func (r *reader) parse() *syntax {
	root, err := docload.Decode(docload.Source{Name: r.Name, Data: r.Data})
	if err != nil {
		if e, ok := err.(docload.Error); ok {
			panic(issue{Span{e.File, e.Line, e.Column}, e.Message})
		}
		panic(issue{Span{r.Name, 1, 1}, err.Error()})
	}
	return convertDocNode(root)
}

func convertDocNode(n *docload.Node) *syntax {
	if n == nil {
		return nil
	}
	s := &syntax{
		Span:   Span{File: n.File, Line: n.Line, Column: n.Column},
		scalar: n.Scalar,
	}
	if n.Object != nil {
		s.object = make(map[string]*syntax, len(n.Object))
		for k, v := range n.Object {
			s.object[k] = convertDocNode(v)
		}
	}
	if n.List != nil {
		s.list = make([]*syntax, len(n.List))
		for i, v := range n.List {
			s.list[i] = convertDocNode(v)
		}
	}
	return s
}
