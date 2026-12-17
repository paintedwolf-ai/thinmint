package graph

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"strings"
)

// Only package-name objects are needed. Materializing an empty scope keeps
// all import resolution in memory, including for unsafe, cgo and stdlib.
type lexicalImports map[string]*types.Package

func (l lexicalImports) Import(name string) (*types.Package, error) {
	if p := l[name]; p != nil {
		return p, nil
	}
	base := path.Base(name)
	if !token.IsIdentifier(base) || base == "_" {
		return nil, fmt.Errorf("unknown package name")
	}
	p := types.NewPackage(name, base)
	p.MarkComplete()
	l[name] = p
	return p, nil
}

// Package qualifiers and local receivers have identical syntax. Ask the
// compiler which object each qualifier denotes, retaining byte offsets only.
// Missing definitions in the deliberately empty package scopes are expected.
func (s source) goQualifiers() (uses map[int]string, failure string) {
	if len(s.data) > 512<<10 {
		return nil, "Go binding byte limit"
	}
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, s.path, s.data, parser.SkipObjectResolution)
	if err != nil {
		return nil, "Go binding syntax error"
	}
	n := 0
	ast.Inspect(file, func(x ast.Node) bool { n++; return n <= 100000 })
	if n > 100000 {
		return nil, "Go binding node limit"
	}
	info := types.Info{Uses: map[*ast.Ident]types.Object{}}
	cfg := types.Config{Importer: lexicalImports{}, DisableUnusedImportCheck: true, Error: func(error) {}}
	// Do not retain or format errors containing project source.
	_, _ = cfg.Check("thinmint/local", fs, []*ast.File{file}, &info)
	uses = map[int]string{}
	for id, o := range info.Uses {
		if pkg, ok := o.(*types.PkgName); ok {
			uses[fs.PositionFor(id.Pos(), false).Offset] = pkg.Imported().Path()
		}
	}
	return uses, ""
}

func (f *frame) callTarget(v *Value) *unit {
	alias, symbol, qualified := strings.Cut(v.Name, ".")
	if f.u.lang == "go" && qualified {
		m := f.p.files[f.u.Path]
		if m.bindingFailure != "" && m.imports[alias] != "" {
			f.test.callUnknown(m.bindingFailure, v.Span, nil, v.Deps)
			return nil
		}
		if m.qualifiers != nil && m.qualifiers[v.Start] != m.imports[alias] {
			return nil
		}
		return f.importedTarget(alias, symbol, m.qualifiers != nil)
	}
	m := f.p.files[f.u.Path]
	if m.tsTargets != nil {
		if ref, ok := m.tsTargets[tsCall{v.Start, v.End}]; ok {
			return f.p.resolve(f.u, ref)
		}
		if _, imported := m.imports[alias]; imported {
			return nil
		}
	}
	if m.bindingFailure != "" && m.imports[alias] != "" {
		f.test.callUnknown(m.bindingFailure, v.Span, nil, v.Deps)
		return nil
	}
	if f.vars[alias] != nil && f.vars[alias].Kind != "id" {
		return nil
	}
	return f.p.resolve(f.u, v.Name)
}
