package frameworks

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// Extended adds the tables of a trusted file, or of the files of a directory, to
// those that come with thinmint. Without a path it returns only these. An added
// table cannot take the framework, the file name or a row of a built-in one: two
// tables that say something else of one name would only make it unknown.
func Extended(path string) (*Set, error) {
	if path == "" {
		return Builtin(), nil
	}
	added, err := docload.Load(path)
	if err != nil {
		return nil, err
	}
	sources, err := under(builtin, "tables")
	if err != nil {
		return nil, err
	}
	for _, src := range added {
		doc, err := docload.Decode(src)
		if err != nil {
			return nil, err
		}
		kind := "lifecycle"
		if aboutChecks(doc, sources["checks"]) {
			kind = "checks"
		}
		sources[kind] = append(sources[kind], src)
	}
	s, err := build(sources)
	if err != nil {
		return nil, err
	}
	if err := s.taken(); err != nil {
		return nil, err
	}
	return s, nil
}

// taken reports what the added tables have in common with the built-in ones.
func (s *Set) taken() error {
	frameworks, files, rows := map[string]bool{}, map[string]bool{}, map[string]string{}
	for _, t := range Builtin().tables {
		frameworks[t.Framework], files[t.kind+"/"+t.Name] = true, true
		for _, row := range t.reached() {
			rows[row] = t.Name
		}
	}
	var errs []error
	for _, t := range s.tables {
		if files[t.kind+"/"+t.Name] {
			t.bundled = true
			continue
		}
		if frameworks[t.Framework] {
			errs = append(errs, fmt.Errorf("%s: %q is a framework that comes with thinmint, so an added table needs another name", t.Name, t.Framework))
		}
		for _, row := range t.reached() {
			if of, ok := rows[row]; ok {
				errs = append(errs, fmt.Errorf("%s: the built-in table %s has this row already: %s", t.Name, of, row))
			}
		}
	}
	return errors.Join(errs...)
}

// reached lists every way to a row of the table, as text.
func (t *Table) reached() []string {
	var out []string
	for _, surface := range t.Surfaces {
		for _, b := range t.Bind {
			way := "ambient"
			for _, w := range [][2]string{{"import", b.Import}, {"extension", b.Extension}, {"base", b.Base}, {"provided", b.Provided}, {"chain", b.Chain}, {"matcher", b.Matcher}} {
				if w[1] != "" {
					way = w[0] + " " + w[1]
				}
			}
			for _, name := range append(sortedNames(t.Checks), sortedNames(t.Lifecycle)...) {
				out = append(out, strings.Join([]string{t.kind, surface, way, name}, " "))
			}
		}
	}
	return out
}

// aboutChecks reports whether a table holds check rows. Each of them has an
// effect, and no lifecycle row has one. A table without rows is of the kind of
// the table that it is like.
func aboutChecks(doc *docload.Node, checks []docload.Source) bool {
	names := doc.Object["names"]
	if names == nil {
		like := ""
		if n := doc.Object["like"]; n != nil {
			like, _ = n.Text()
		}
		return slices.ContainsFunc(checks, func(src docload.Source) bool { return named(src) == like })
	}
	return slices.ContainsFunc(slices.Collect(maps.Values(names.Object)), func(row *docload.Node) bool {
		return slices.ContainsFunc(append([]*docload.Node{row}, row.List...), func(r *docload.Node) bool { return r.Object["effect"] != nil })
	})
}

// named is the name of a table: that of its file, without the ending.
func named(src docload.Source) string {
	base := filepath.Base(src.Name)
	return strings.TrimSuffix(base, filepath.Ext(base))
}
