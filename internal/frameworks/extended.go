package frameworks

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// Extended adds the tables of a trusted file, or of the files of a directory, to
// those that come with thinmint. Without a path it returns only these.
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
	return build(sources)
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
