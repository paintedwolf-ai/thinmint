// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

package maintainability

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"path"
	"strings"

	"github.com/paintedwolf-ai/thinmint/test/invariants/internal/sizebudget"
)

type inventory struct {
	measured         sizebudget.Measurements
	directoryMembers map[string]map[string][]string
	// sources lists the files declaring each Go type artifact.
	sources map[string][]string
	// declarations and methodSpans locate each Go type's struct declaration and
	// receiver methods so a change touches a type's fields only when it edits
	// the declaration, and its methods only when it edits a method.
	declarations map[string][]span
	methodSpans  map[string][]span
	methods      map[string]map[string]bool
}

// span is an inclusive line range in one file.
type span struct {
	file        string
	first, last int
}

func measure(sources []source) (*inventory, error) {
	inv := &inventory{
		measured: newMeasurements(),
		directoryMembers: map[string]map[string][]string{
			"source_directories": {},
			"test_directories":   {},
		},
		sources:      map[string][]string{},
		declarations: map[string][]span{},
		methodSpans:  map[string][]span{},
		methods:      map[string]map[string]bool{},
	}
	for _, src := range sources {
		lines, err := inv.measureGo(src)
		if err != nil {
			return nil, fmt.Errorf("measure %s: %w", src.Path, err)
		}
		files, directories := "source_files", "source_directories"
		if src.Test {
			files, directories = "test_files", "test_directories"
		}
		inv.measured[files][src.Path] = len(lines)
		directory := path.Dir(src.Path)
		inv.measured[directories][directory]++
		inv.directoryMembers[directories][directory] = append(inv.directoryMembers[directories][directory], src.Path)
	}
	for id, names := range inv.methods {
		inv.measured["go_receiver_methods"][id] = len(names)
	}
	return inv, nil
}

// measureGo counts code-bearing lines using Go token positions and, for
// production files, accumulates struct fields and receiver methods by package
// type across files.
func (inv *inventory) measureGo(src source) (map[int]bool, error) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, src.Path, src.Body, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("parse Go source: %w", err)
	}
	file := fset.File(parsed.Pos())
	lines := map[int]bool{}
	var scan scanner.Scanner
	scan.Init(file, src.Body, nil, 0)
	for {
		pos, tok, literal := scan.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.SEMICOLON && literal == "\n" {
			continue
		}
		start := file.Line(pos)
		for row := start; row <= start+strings.Count(literal, "\n"); row++ {
			lines[row] = true
		}
	}
	if src.Test {
		return lines, nil
	}
	prefix := path.Dir(src.Path) + "/" + parsed.Name.Name + "."
	for _, declaration := range parsed.Decls {
		switch decl := declaration.(type) {
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				named, ok := spec.(*ast.TypeSpec)
				if !ok || named.Assign.IsValid() {
					continue
				}
				structure, ok := named.Type.(*ast.StructType)
				if !ok {
					continue
				}
				fields := 0
				for _, field := range structure.Fields.List {
					fields += max(1, len(field.Names))
				}
				id := prefix + named.Name.Name
				// Build-variant declarations of one type count once, at their largest.
				inv.measured["go_struct_fields"][id] = max(inv.measured["go_struct_fields"][id], fields)
				inv.addSource(id, src.Path)
				inv.declarations[id] = append(inv.declarations[id], span{src.Path, file.Line(named.Pos()), file.Line(named.End())})
			}
		case *ast.FuncDecl:
			if decl.Recv == nil || len(decl.Recv.List) == 0 {
				continue
			}
			recv := receiverName(decl.Recv.List[0].Type)
			if recv == "" {
				continue
			}
			id := prefix + recv
			if inv.methods[id] == nil {
				inv.methods[id] = map[string]bool{}
			}
			inv.methods[id][decl.Name.Name] = true
			for row := file.Line(decl.Pos()); row <= file.Line(decl.End()); row++ {
				if lines[row] {
					inv.measured["go_receiver_lines"][id]++
				}
			}
			inv.addSource(id, src.Path)
			inv.methodSpans[id] = append(inv.methodSpans[id], span{src.Path, file.Line(decl.Pos()), file.Line(decl.End())})
		}
	}
	return lines, nil
}

// addSource relies on sources arriving in path order.
func (inv *inventory) addSource(id, file string) {
	if files := inv.sources[id]; len(files) == 0 || files[len(files)-1] != file {
		inv.sources[id] = append(files, file)
	}
}

func receiverName(expr ast.Expr) string {
	for {
		switch e := expr.(type) {
		case *ast.Ident:
			return e.Name
		case *ast.StarExpr:
			expr = e.X
		case *ast.ParenExpr:
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.IndexListExpr:
			expr = e.X
		default:
			return ""
		}
	}
}
