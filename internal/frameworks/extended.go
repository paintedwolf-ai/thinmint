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
		kind, err := tableKind(src, doc, sources)
		if err != nil {
			return nil, err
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
			rows[row.key] = t.Name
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
			if of, ok := rows[row.key]; ok {
				errs = append(errs, &rowConflictError{added: t.Name, builtin: of, row: row})
			}
		}
	}
	return errors.Join(errs...)
}

type rowConflictError struct {
	added   string
	builtin string
	row     reachedRow
}

func (e *rowConflictError) Error() string {
	return fmt.Sprintf("%s: the built-in table %s has this row already: %s", e.added, e.builtin, e.row.text)
}

type reachedRow struct {
	key    string
	text   string
	target string
}

// reached lists every effective lookup route to a row of the table, matching
// the routes evaluated by reaches (ordinary external import/base/provided
// bindings, loaded-value callable bindings, ambient, chain, and matcher).
func (t *Table) reached() []reachedRow {
	var out []reachedRow
	for _, surface := range t.Surfaces {
		sep := separator(surface)
		for _, b := range t.Bind {
			way, at := "ambient", ""
			for _, w := range [][2]string{{"import", b.Import}, {"base", b.Base}, {"provided", b.Provided}, {"chain", b.Chain}, {"matcher", b.Matcher}} {
				if w[1] != "" {
					way, at = w[0], w[1]
				}
			}
			extBase := b.externalBase()
			for _, name := range append(sortedNames(t.Checks), sortedNames(t.Lifecycle)...) {
				target := name
				keyWay := way
				if extBase != "" {
					target = extBase + sep + strings.ReplaceAll(name, ".", sep)
					keyWay = "external"
				} else if at != "" {
					target = at + " " + name
				}
				out = append(out, reachedRow{
					key:    strings.Join([]string{t.kind, surface, keyWay, target}, " "),
					text:   strings.Join([]string{t.kind, surface, way, target}, " "),
					target: target,
				})
				if b.Ambient && strings.Contains(name, ".") {
					extTarget := strings.ReplaceAll(name, ".", sep)
					out = append(out, reachedRow{
						key:    strings.Join([]string{t.kind, surface, "external", extTarget}, " "),
						text:   strings.Join([]string{t.kind, surface, way, target}, " "),
						target: extTarget,
					})
				}
				if b.Import != "" && b.Callable == name {
					loaded := strings.Join([]string{t.kind, surface, "callable", b.Import}, " ")
					out = append(out, reachedRow{key: loaded, text: loaded, target: b.Import})
				}
			}
		}
	}
	return out
}

// tableKind decides whether an added table defines check rows or lifecycle
// rows. When like names a table present in both built-in kinds (such as
// vitest, jest, pytest, or tape), it tests the file against each kind and
// picks the one that is valid, failing with a disambiguation message if both
// are valid.
func tableKind(src docload.Source, doc *docload.Node, sources map[string][]docload.Source) (string, error) {
	if n := doc.Object["like"]; n != nil {
		like, _ := n.Text()
		inChecks := slices.ContainsFunc(sources["checks"], func(s docload.Source) bool { return named(s) == like })
		inLifecycle := slices.ContainsFunc(sources["lifecycle"], func(s docload.Source) bool { return named(s) == like })
		switch {
		case inChecks && !inLifecycle:
			return "checks", nil
		case inLifecycle && !inChecks:
			return "lifecycle", nil
		case inChecks && inLifecycle:
			_, checksErr := table(src, "checks", knownBodies("checks", sources["checks"]))
			_, lifeErr := table(src, "lifecycle", knownBodies("lifecycle", sources["lifecycle"]))
			switch {
			case checksErr == nil && lifeErr != nil:
				return "checks", nil
			case lifeErr == nil && checksErr != nil:
				return "lifecycle", nil
			case checksErr == nil && lifeErr == nil:
				return "", fmt.Errorf("%s: like %q matches both a check table and a lifecycle table; add a check field (such as effect) or a lifecycle field (such as registers) to make the kind clear", src.Name, like)
			default:
				return "", fmt.Errorf("%s: like %q matches both a check table and a lifecycle table and is invalid as both:\n  checks: %w\n  lifecycle: %w", src.Name, like, checksErr, lifeErr)
			}
		}
	}
	if aboutChecks(doc) {
		return "checks", nil
	}
	return "lifecycle", nil
}

func knownBodies(kind string, srcs []docload.Source) map[string]body {
	known := map[string]body{}
	for _, s := range srcs {
		_, _ = table(s, kind, known)
	}
	return known
}

// aboutChecks reports whether a table's own names declare check rows.
func aboutChecks(doc *docload.Node) bool {
	names := doc.Object["names"]
	if names == nil {
		return false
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
