// Package frameworks holds the tables that say what a library or framework
// name means. docs/frontend.md describes each field.
package frameworks

import (
	"embed"
	"io/fs"
	"maps"
	"path"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// Set is the tables of one scan.
type Set struct {
	tables []*Table
	places map[string]map[string][]place // by surface and the last part of a name
}

// Table binds rows to the names of one framework. It holds check rows or
// lifecycle rows, by the directory it is in.
type Table struct {
	Framework string
	Surfaces  []string
	Bind      []Binding
	Throws    string                 // the type that a failing check raises
	Checks    map[string][]*CheckRow // more than one are alternatives
	Lifecycle map[string][]*LifecycleRow
}

// Tables returns every table in the order of their files.
func (s *Set) Tables() []*Table { return s.tables }

type header struct {
	Framework string        `doc:"framework,required"`
	Surfaces  []string      `doc:"surfaces,required"`
	Like      string        `doc:"like"` // a table of the same directory whose rows this one takes
	Bind      []Binding     `doc:"bind,required"`
	Throws    string        `doc:"throws"` // for the rows of checks that throw and do not say what
	Names     *docload.Node `doc:"names,required"`
}

//go:embed tables
var builtin embed.FS

var defaults = func() *Set {
	s, err := load(builtin, "tables")
	if err != nil {
		panic(err)
	}
	return s
}()

// Builtin returns the tables that come with thinmint.
func Builtin() *Set { return defaults }

// load reads checks/*.yaml and lifecycle/*.yaml under root.
func load(files fs.FS, root string) (*Set, error) {
	s := &Set{}
	for _, dir := range []string{"checks", "lifecycle"} {
		sources, err := read(files, path.Join(root, dir))
		if err != nil {
			return nil, err
		}
		known := map[string]*docload.Node{} // the rows of each framework, for like
		for _, src := range sources {
			doc, err := docload.Decode(src)
			if err != nil {
				return nil, err
			}
			t, rows, err := open(doc, known)
			if err != nil {
				return nil, err
			}
			if dir == "checks" {
				t.Checks, err = decodeRows[CheckRow](rows)
			} else {
				t.Lifecycle, err = decodeRows[LifecycleRow](rows)
			}
			if err != nil {
				return nil, err
			}
			for _, name := range sortedNames(t.Checks) {
				for _, r := range t.Checks[name] {
					r.raises(t.Throws)
				}
			}
			s.tables = append(s.tables, t)
		}
	}
	s.index()
	return s, nil
}

func read(files fs.FS, dir string) ([]docload.Source, error) {
	entries, err := fs.ReadDir(files, dir)
	if err != nil {
		return nil, err
	}
	var out []docload.Source
	for _, e := range entries {
		data, err := fs.ReadFile(files, path.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, docload.Source{Name: path.Join(dir, e.Name()), Data: data})
	}
	return out, nil
}

// open reads a table's header and returns its rows, merged with those of the
// table it is like. That table must come first.
func open(doc *docload.Node, known map[string]*docload.Node) (*Table, *docload.Node, error) {
	var h header
	if err := docload.Into(doc, &h); err != nil {
		return nil, nil, err
	}
	for _, name := range h.Surfaces {
		if !slices.ContainsFunc(language.Surfaces(), func(s *language.Surface) bool { return s.Name == name }) {
			return nil, nil, doc.Object["surfaces"].Errorf("there is no surface %q", name)
		}
	}
	rows := h.Names
	if h.Like != "" {
		base := known[h.Like]
		if base == nil {
			return nil, nil, doc.Object["like"].Errorf("no table before this one describes %q", h.Like)
		}
		rows = merge(base, rows)
	}
	if known[h.Framework] == nil {
		known[h.Framework] = rows
	}
	return &Table{Framework: h.Framework, Surfaces: h.Surfaces, Bind: h.Bind, Throws: h.Throws}, rows, nil
}

// merge returns base with the fields that over restates.
func merge(base, over *docload.Node) *docload.Node {
	if !base.IsObject() || !over.IsObject() {
		return over
	}
	out := &docload.Node{Span: over.Span, Object: maps.Clone(base.Object)}
	for key, v := range over.Object {
		if old := base.Object[key]; old != nil {
			v = merge(old, v)
		}
		out.Object[key] = v
	}
	return out
}

func sortedNames[R any](rows map[string][]*R) []string { return slices.Sorted(maps.Keys(rows)) }
