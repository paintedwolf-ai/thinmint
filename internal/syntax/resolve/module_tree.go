package resolve

import (
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func (p *Program) grow() {
	m := &modules{files: map[syntax.Node]string{}, above: map[*file][]syntax.Node{}, roots: map[*file]bool{}, macros: map[*file]map[string]bool{}}
	p.modules = m
	var all []*file
	for _, f := range p.order {
		if f.rules.ImportPath.By == language.Module {
			all = append(all, f)
		}
	}
	m.link(p, all)
	p.indexMacros(all)
	p.indexLibraries()
}

// A root or explicit path looks beside the source. An ordinary module
// looks in its own directory, which may already contain the source.
func moduleDir(f *file) string {
	if slices.Contains(f.rules.ImportPath.Suffixes, "/"+path.Base(f.path)) {
		return path.Dir(f.path)
	}
	return strings.TrimSuffix(f.path, path.Ext(f.path))
}

// A visited file records its first search directory, or empty once
// both directories have been visited. Only needed while linking.
type moduleDirs map[*file]string

func (seen moduleDirs) visit(p *Program, f *file, dir string) {
	m := p.modules
	first, ok := seen[f]
	if ok && (first == dir || first == "") {
		return
	}
	// At most two search directories. Keep every possible parent for
	// macro and library reach, but only a unanimous forward lookup.
	if ok {
		seen[f] = ""
	} else {
		seen[f] = dir
	}
	for _, n := range f.outlines() {
		at := p.fileOfModule(f, n, dir)
		if prior, linked := m.files[n]; !linked {
			m.files[n] = at
		} else if prior == at {
			continue
		} else {
			m.files[n] = ""
		}
		child := p.files[at]
		if child == nil {
			continue
		}
		m.above[child] = append(m.above[child], n)
		if stated, _ := f.pathOf(n); stated != "" {
			seen.visit(p, child, path.Dir(at))
		} else {
			seen.visit(p, child, moduleDir(child))
		}
	}
}

func (m *modules) link(p *Program, all []*file) {
	seen := moduleDirs{}
	for _, pkg := range p.paths.cargo {
		if f := p.files[pkg.library]; f != nil && f.rules.ImportPath.By == language.Module {
			m.roots[f] = true
		}
	}
	for _, f := range all {
		if m.roots[f] || moduleDir(f) == path.Dir(f.path) {
			p.linking = f.path
			seen.visit(p, f, path.Dir(f.path))
		}
	}

	// Infer additional roots only where no remaining declaration can
	// name them, considering both possible search directories.
	named := map[string]bool{}
	for _, f := range all {
		if _, ok := seen[f]; ok {
			continue
		}
		p.linking = f.path
		beside, under := path.Dir(f.path), moduleDir(f)
		for _, n := range f.outlines() {
			named[p.fileOfModule(f, n, beside)] = true
			named[p.fileOfModule(f, n, under)] = true
		}
	}
	for _, f := range all {
		if _, ok := seen[f]; !ok && !named[f.path] {
			p.linking = f.path
			seen.visit(p, f, path.Dir(f.path))
		}
	}
	// Remaining components have no established entry (e.g. a cycle).
	// Do not choose a root by traversal order.
	var open []*file
	for _, f := range all {
		if _, ok := seen[f]; !ok {
			m.roots[f] = true
			open = append(open, f)
		}
	}
	for _, f := range open {
		p.linking = f.path
		seen.visit(p, f, path.Dir(f.path))
		seen.visit(p, f, moduleDir(f))
	}
}
