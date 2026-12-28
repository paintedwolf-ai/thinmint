// Package frameworks holds the tables that say what a library or framework
// name means. docs/frontend.md describes each field.
package frameworks

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// Set is the tables of one scan.
type Set struct {
	tables []*Table
	places map[string]map[string][]place // by surface and the last part of a name
	digest string
}

// Digest identifies the content of the tables. Nil means the built-in ones.
func (s *Set) Digest() string {
	if s == nil {
		s = defaults
	}
	return s.digest
}

// Table binds rows to the names of one framework. It holds check rows or
// lifecycle rows, by the directory it is in.
type Table struct {
	bundled   bool
	Name      string // of its file
	kind      string // checks or lifecycle
	Framework string
	Surfaces  []string
	Bind      []Binding
	Throws    string                 // the type that a failing check raises
	Derives   map[string][]string    // the bases of the framework's own failure types, and of what it provides
	Settings  []SettingsFile         // one table of a framework states them
	Marks     *MarkReaders           // and these
	Checks    map[string][]*CheckRow // more than one are alternatives
	Lifecycle map[string][]*LifecycleRow
}

// Tables returns every table in the order of their files.
func (s *Set) Tables() []*Table { return s.tables }

type header struct {
	Framework string              `doc:"framework,required"`
	Surfaces  []string            `doc:"surfaces,required"`
	Like      string              `doc:"like"` // the file, without its ending, of an earlier table whose rows this one takes
	Bind      []Binding           `doc:"bind,required"`
	Throws    string              `doc:"throws"` // for the rows of checks that throw and do not say what
	Derives   map[string][]string `doc:"derives"`
	Settings  []SettingsFile      `doc:"settings"`
	Marks     *MarkReaders        `doc:"marks"`
	Failure   *docload.Node       `doc:"failure"`  // for what can fail and does not say
	Recorded  *docload.Node       `doc:"recorded"` // beside failure
	Names     *docload.Node       `doc:"names"`    // with like, only the rows that differ
}

// body is what a table gives to one that is like it.
type body struct {
	names, failure, recorded *docload.Node
	throws                   string
	derives                  map[string][]string
}

//go:embed tables
var builtin embed.FS

var defaults = func() *Set {
	s, err := load(builtin, "tables")
	if err != nil {
		panic(err)
	}
	for _, t := range s.tables {
		t.bundled = true
	}
	return s
}()

// Builtin returns the tables that come with thinmint.
func Builtin() *Set { return defaults }

var kinds = []string{"checks", "lifecycle"}

// load reads checks/*.yaml and lifecycle/*.yaml under root.
func load(files fs.FS, root string) (*Set, error) {
	sources, err := under(files, root)
	if err != nil {
		return nil, err
	}
	return build(sources)
}

// under returns the files of each kind of table.
func under(files fs.FS, root string) (map[string][]docload.Source, error) {
	out := map[string][]docload.Source{}
	for _, kind := range kinds {
		sources, err := read(files, path.Join(root, kind))
		if err != nil {
			return nil, err
		}
		out[kind] = sources
	}
	return out, nil
}

func build(sources map[string][]docload.Source) (*Set, error) {
	s := &Set{}
	var errs []error // one for each file, so that its author sees them all
	h := sha256.New()
	for _, kind := range kinds {
		known := map[string]body{} // by the name of the file, for like
		for _, src := range sources[kind] {
			fmt.Fprintf(h, "%q%d:%s", path.Join(kind, path.Base(src.Name)), len(src.Data), src.Data)
			t, err := table(src, kind, known)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			s.tables = append(s.tables, t)
		}
	}
	if errs == nil {
		errs = s.unbound()
	}
	if errs != nil {
		return nil, errors.Join(errs...)
	}
	if err := s.settle(); err != nil {
		return nil, err
	}
	s.index()
	s.digest = hex.EncodeToString(h.Sum(nil))
	return s, nil
}

// table reads one file and adds its body to known.
func table(src docload.Source, dir string, known map[string]body) (*Table, error) {
	doc, err := docload.Decode(src)
	if err == nil {
		err = stated(doc, "")
	}
	if err != nil {
		return nil, err
	}
	t, b, err := open(doc, known)
	if err != nil {
		return nil, err
	}
	t.Name, t.kind = named(src), dir
	if _, taken := known[t.Name]; taken {
		return nil, doc.Errorf("there is another table %s/%s", dir, t.Name)
	}
	known[t.Name] = b
	switch {
	case dir == "checks":
		t.Checks, err = decodeRows[CheckRow](b.stated())
	case b.failure != nil || b.recorded != nil || b.throws != "":
		err = doc.Errorf("failure, recorded and throws are about checks")
	default:
		t.Lifecycle, err = decodeRows[LifecycleRow](b.names)
	}
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(t.Bind, func(b Binding) bool { return b.Provided == "" }) {
		for _, rows := range t.Lifecycle {
			if slices.ContainsFunc(rows, func(r *LifecycleRow) bool { return r.FixedMethod }) {
				return nil, doc.Object["bind"].Errorf("fixed_method requires a provided receiver")
			}
		}
	}
	for _, bind := range t.Bind {
		if name := bind.Callable; name != "" && len(t.Checks[name])+len(t.Lifecycle[name]) == 0 {
			return nil, doc.Object["bind"].Errorf("callable names an absent row %q", name)
		}
	}
	for _, name := range sortedNames(t.Checks) {
		for _, r := range t.Checks[name] {
			r.raises(t.Throws)
		}
	}
	return t, nil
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

// stated rejects what is written and says nothing: an empty list, object or
// text. Only a constant can be an empty text, and only not can list nothing.
func stated(n *docload.Node, key string) error {
	text, isText := n.Text()
	switch {
	case key == "not" && n.IsList() && len(n.List) == 0:
		return nil
	case n.Object != nil && len(n.Object) == 0, n.List != nil && len(n.List) == 0:
		return n.Errorf("this is empty")
	case isText && text == "" && !slices.Contains([]string{"value", "default", "is", "not"}, key):
		return n.Errorf("this text is empty")
	}
	for _, x := range n.List {
		if err := stated(x, key); err != nil {
			return err
		}
	}
	for _, k := range n.Keys() {
		if err := stated(n.Object[k], k); err != nil {
			return err
		}
	}
	return nil
}

// open reads a table's header and returns its body, merged with that of the
// table it is like. That table must come first.
func open(doc *docload.Node, known map[string]body) (*Table, body, error) {
	var h header
	if err := docload.Into(doc, &h); err != nil {
		return nil, body{}, err
	}
	for _, name := range h.Surfaces {
		if !slices.ContainsFunc(language.Surfaces(), func(s *language.Surface) bool { return s.Name == name }) {
			return nil, body{}, doc.Object["surfaces"].Errorf("there is no surface %q", name)
		}
	}
	if h.Recorded != nil && h.Failure == nil {
		return nil, body{}, h.Recorded.Errorf("recorded stands beside failure")
	}
	if h.Names != nil && !slices.ContainsFunc(h.Bind, func(b Binding) bool { return b.Chain == "" }) {
		for _, name := range h.Names.Keys() {
			if strings.Contains(name, ".") {
				return nil, body{}, h.Names.Object[name].Errorf("a chain is read one name at a time, so %q never matches", name)
			}
		}
	}
	b := body{h.Names, h.Failure, h.Recorded, h.Throws, h.Derives}
	switch base, ok := known[h.Like]; {
	case h.Like == "" && h.Names == nil:
		return nil, body{}, doc.Errorf("a table needs names, or another table that it is like")
	case h.Like == "":
	case !ok:
		return nil, body{}, doc.Object["like"].Errorf("no file before this one is %q", h.Like)
	default:
		b = b.over(base)
	}
	for _, surface := range h.Surfaces {
		if err := derived(doc, surface, h.Bind, b.derives); err != nil {
			return nil, body{}, err
		}
	}
	return &Table{Framework: h.Framework, Surfaces: h.Surfaces, Bind: h.Bind, Throws: b.throws, Derives: b.derives, Settings: h.Settings, Marks: h.Marks}, b, nil
}

// derived checks that every type with bases leads to a failure type that the
// language lists, or to a provided type that the table binds.
func derived(doc *docload.Node, name string, bind []Binding, derives map[string][]string) error {
	i := slices.IndexFunc(language.Surfaces(), func(s *language.Surface) bool { return s.Name == name })
	listed := language.Surfaces()[i].Rules.FailureTypes
	ends := map[string]bool{listed.Root: true}
	for t := range listed.Parents {
		ends[t] = true
	}
	for _, b := range bind {
		ends[b.Provided] = true
	}
	for range derives { // each round settles one type at least
		for t, bases := range derives {
			if !slices.ContainsFunc(bases, func(b string) bool { return !ends[b] }) {
				ends[t] = true
			}
		}
	}
	for _, t := range slices.Sorted(maps.Keys(derives)) {
		if !ends[t] {
			return doc.Errorf("%s does not lead to a failure type that %s lists, or to a provided type of this table", t, name)
		}
	}
	return nil
}

// over returns base with what b restates.
func (b body) over(base body) body {
	if b.names == nil {
		b.names = base.names
	} else {
		b.names = merge(base.names, b.names)
	}
	if b.failure == nil {
		b.failure, b.recorded = base.failure, base.recorded
	}
	if b.throws == "" {
		b.throws = base.throws
	}
	if b.derives == nil {
		b.derives = base.derives
	}
	return b
}

// stated returns the rows, where each check and failure that does not say how it
// fails has what the header says.
func (b body) stated() *docload.Node {
	if b.failure == nil || !b.names.IsObject() {
		return b.names
	}
	out := &docload.Node{Span: b.names.Span, Object: map[string]*docload.Node{}}
	for name, row := range b.names.Object {
		if !row.IsList() {
			out.Object[name] = b.state(row)
			continue
		}
		list := *row
		list.List = nil
		for _, x := range row.List {
			list.List = append(list.List, b.state(x))
		}
		out.Object[name] = &list
	}
	return out
}

func (b body) state(row *docload.Node) *docload.Node {
	effect, ok := row.Field("effect")
	if !ok {
		return row
	}
	if word, _ := effect.Text(); word != "check" && word != "failure" && word != "verify" {
		return row
	}
	header := map[string]*docload.Node{"failure": b.failure}
	if _, own := row.Field("failure"); !own && b.recorded != nil {
		header["recorded"] = b.recorded
	}
	return replace(&docload.Node{Span: row.Span, Object: header}, row)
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
