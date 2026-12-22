// Package frontend holds invariants that keep language knowledge in the places
// docs/frontend.md gives it.
package frontend

import (
	_ "embed"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

// ledger lists every part of the graph package's front end that
// docs/frontend.md has no place for, with where its meaning goes and the card
// that removes it. A row whose item is gone fails as a stale exemption.
//
//go:embed ledger.tsv
var ledger string

// LedgerRow is one accounted item.
type LedgerRow struct {
	Item, Destination, Into, Card string
}

var (
	destinations = []string{"mapping", "engine", "rule", "row", "escape"}
	escapes      = []string{"rust_token_tree", "cpp_macro_body", "php_doc_tag", "go_example_output"}
	cards        = []string{"LC07", "LC08"}
)

// ParseLedger reads and checks the ledger.
func ParseLedger(data string) ([]LedgerRow, error) {
	var rows []LedgerRow
	for i, line := range strings.Split(strings.TrimSpace(data), "\n") {
		cells := strings.Split(line, "\t")
		if len(cells) != 4 {
			return nil, fmt.Errorf("line %d has %d cells, want 4", i+1, len(cells))
		}
		if i == 0 {
			continue
		}
		row := LedgerRow{cells[0], cells[1], cells[2], cells[3]}
		switch {
		case !slices.Contains(destinations, row.Destination):
			return nil, fmt.Errorf("line %d: unknown destination %q", i+1, row.Destination)
		case row.Destination == "escape" && !slices.Contains(escapes, row.Into):
			return nil, fmt.Errorf("line %d: %q is not an escape in the contract", i+1, row.Into)
		case strings.TrimSpace(row.Into) == "":
			return nil, fmt.Errorf("line %d: %s names no place in the contract", i+1, row.Item)
		case !slices.Contains(cards, row.Card):
			return nil, fmt.Errorf("line %d: unknown card %q", i+1, row.Card)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func exemptions(prefixes ...string) []invariants.Exemption {
	rows, err := ParseLedger(ledger)
	if err != nil {
		panic("ledger.tsv: " + err.Error())
	}
	var out []invariants.Exemption
	for _, row := range rows {
		prefix, _, _ := strings.Cut(row.Item, ":")
		if slices.Contains(prefixes, prefix) {
			reason := row.Card + ": " + row.Destination + ", " + row.Into
			out = append(out, invariants.Exemption{Key: row.Item, Reason: reason})
		}
	}
	return out
}

// recordTypes hold per-language state or behavior. Each field is one item.
var recordTypes = []string{"adapter", "source", "builder", "unit", "module"}

// contractKeys are the fields a table, binding or entry keeps. Any other field
// is a table key that the contract replaces.
var contractKeys = map[string][]string{
	"Table":   {"Framework", "FailureMode", "Surfaces", "Bindings", "Names", "Source"},
	"Binding": {"Kind", "Value"},
	"Entry":   {"Effect", "Kind", "Variant", "FailureMode", "RootTypes"},
}

// joinFields connect one table to another. Only tables give them meaning.
var joinFields = []string{"role", "chain", "matcher", "yields"}

// Family is the front-end invariant table.
var Family = invariants.Family{Name: "frontend", Invariants: []invariants.Invariant{
	{
		Name:   "front-end-parts-have-a-destination",
		Claim:  "Each adapter field, per-language record field, front-end file, table key and test of them has one destination in the ledger, so nothing is dropped or kept by default.",
		Exempt: exemptions("field", "type", "file", "test", "key"),
		Anchors: []invariants.Anchor{
			invariants.Decl("internal/graph", "adapter"),
			invariants.Decl("internal/graph/frameworks", "Entry"),
		},
		Check: checkParts,
	},
	{
		Name:   "code-does-not-branch-on-a-surface",
		Claim:  "Go code compares no value with a surface name, so a difference between languages is a declared rule every stage reads the same way.",
		Exempt: exemptions("branch"),
		Anchors: []invariants.Anchor{
			invariants.Package("internal/graph"),
			invariants.Package("internal/engine"),
		},
		Check: checkSurfaceBranches,
	},
	{
		Name:   "table-links-are-not-interpreted",
		Claim:  "Go code names no role that joins framework tables, so a new framework needs rows and no code.",
		Exempt: exemptions("role"),
		Anchors: []invariants.Anchor{
			invariants.Decl("internal/graph/frameworks", "Binding"),
		},
		Check: checkJoinNames,
	},
}}

func structFields(t types.Type) (*types.Struct, bool) {
	s, ok := t.Underlying().(*types.Struct)
	return s, ok
}

func reportFields(r *invariants.Run, kind string, name string, s *types.Struct, keep []string) int {
	for i := range s.NumFields() {
		f := s.Field(i)
		if !slices.Contains(keep, f.Name()) {
			key := kind + ":" + name + "." + f.Name()
			r.ReportAt(f.Pos(), key, "%s.%s has no destination in ledger.tsv", name, f.Name())
		}
	}
	return s.NumFields()
}

func checkParts(r *invariants.Run) {
	pkg := r.TypedPackage("internal/graph")
	scope := pkg.Types.Scope()

	records := map[*types.TypeName]bool{}
	var record func(name string)
	record = func(name string) {
		obj, ok := scope.Lookup(name).(*types.TypeName)
		if !ok {
			r.Fatalf("internal/graph.%s is not a type", name)
		}
		s, ok := structFields(obj.Type())
		if !ok {
			r.Fatalf("internal/graph.%s is not a struct", name)
		}
		if records[obj] {
			return
		}
		records[obj] = true
		r.Expect(reportFields(r, "field", name, s, nil), name+" fields")
		// An embedded struct of the same package is part of the record.
		for i := range s.NumFields() {
			f := s.Field(i)
			named, ok := f.Type().(*types.Named)
			if ok && f.Embedded() && named.Obj().Pkg() == pkg.Types && !named.Obj().Exported() {
				record(named.Obj().Name())
			}
		}
	}
	for _, name := range recordTypes {
		record(name)
	}

	front := frontendTypes(pkg.Types, records)
	for obj := range front {
		if !records[obj] {
			r.ReportAt(obj.Pos(), "type:"+obj.Name(), "front-end type %s has no destination in ledger.tsv", obj.Name())
		}
	}
	files := 0
	for _, dir := range []string{"internal/graph", "internal/graph/settlement"} {
		p := r.TypedPackage(dir)
		for i, f := range p.Files {
			if usesFrontend(p.Info, p.Syntax()[i], front) {
				files++
				r.ReportAt(p.Syntax()[i].Package, "file:"+f.Rel, "front-end file has no destination in ledger.tsv")
			}
		}
	}
	r.Expect(files, "front-end files")
	for _, f := range r.GoFiles(func(f *snib.GoFile) bool { return f.IsTest && f.PkgName == "graph" }, "internal/graph") {
		r.ReportAt(f.Syntax().Package, "test:"+f.Rel, "test of unexported front-end code has no destination in ledger.tsv")
	}

	tables := r.TypedPackage("internal/graph/frameworks").Types.Scope()
	for _, name := range []string{"Table", "Binding", "Entry"} {
		s, ok := structFields(tables.Lookup(name).Type())
		if !ok {
			r.Fatalf("frameworks.%s is not a struct", name)
		}
		r.Expect(reportFields(r, "key", name, s, contractKeys[name]), name+" keys")
	}
}

func isParserType(obj types.Object) bool {
	return obj.Pkg() != nil && strings.Contains(obj.Pkg().Path(), "tree-sitter")
}

// frontendTypes returns the unexported types that hold a parser node or a
// record, directly or through another such type.
func frontendTypes(pkg *types.Package, records map[*types.TypeName]bool) map[*types.TypeName]bool {
	front := map[*types.TypeName]bool{}
	for obj := range records {
		front[obj] = true
	}
	holds := func(t types.Type) bool {
		seen, found := map[types.Type]bool{}, false
		var visit func(types.Type)
		visit = func(t types.Type) {
			if t == nil || seen[t] || found {
				return
			}
			seen[t] = true
			switch t := types.Unalias(t).(type) {
			case *types.Named:
				found = found || front[t.Obj()] || isParserType(t.Obj())
			case *types.Pointer:
				visit(t.Elem())
			case *types.Slice:
				visit(t.Elem())
			case *types.Array:
				visit(t.Elem())
			case *types.Map:
				visit(t.Key())
				visit(t.Elem())
			case *types.Struct:
				for i := range t.NumFields() {
					visit(t.Field(i).Type())
				}
			case *types.Signature:
				for i := range t.Params().Len() {
					visit(t.Params().At(i).Type())
				}
				for i := range t.Results().Len() {
					visit(t.Results().At(i).Type())
				}
			}
		}
		visit(t)
		return found
	}
	for changed := true; changed; {
		changed = false
		for _, name := range pkg.Scope().Names() {
			obj, ok := pkg.Scope().Lookup(name).(*types.TypeName)
			if ok && !obj.Exported() && !front[obj] && (obj.IsAlias() && holds(obj.Type()) || holds(obj.Type().Underlying())) {
				front[obj], changed = true, true
			}
		}
	}
	return front
}

func usesFrontend(info *types.Info, file *ast.File, front map[*types.TypeName]bool) bool {
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && !found {
			for _, obj := range []types.Object{info.Uses[id], info.Defs[id]} {
				if name, ok := obj.(*types.TypeName); ok && (front[name] || isParserType(name)) {
					found = true
				}
			}
		}
		return !found
	})
	return found
}

// constString returns the value of a constant string expression, named or not.
func constString(p *snib.TypedPackage, expr ast.Expr) (string, bool) {
	value := p.Info.Types[expr].Value
	if value == nil || value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(value), true
}

// comparisons visits each constant string that a file compares with another
// expression, in a condition or a switch.
func comparisons(p *snib.TypedPackage, file *ast.File, visit func(pos token.Pos, value string, other ast.Expr)) {
	pair := func(a, b ast.Expr) {
		if value, ok := constString(p, a); ok {
			visit(a.Pos(), value, b)
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BinaryExpr:
			if n.Op == token.EQL || n.Op == token.NEQ {
				pair(n.X, n.Y)
				pair(n.Y, n.X)
			}
		case *ast.SwitchStmt:
			for _, stmt := range n.Body.List {
				for _, value := range stmt.(*ast.CaseClause).List {
					if n.Tag != nil {
						pair(value, n.Tag)
					}
				}
			}
		}
		return true
	})
}

func surfaceNames(r *invariants.Run) map[string]bool {
	surfaces := map[string]bool{}
	for _, s := range graph.Surfaces() {
		surfaces[s.Name] = true
	}
	r.Expect(len(surfaces), "registered surfaces")
	return surfaces
}

func checkSurfaceBranches(r *invariants.Run) {
	surfaces := surfaceNames(r)
	files := 0
	for _, p := range r.TypedPackages("internal") {
		for i, f := range p.Files {
			files++
			comparisons(p, p.Syntax()[i], func(pos token.Pos, value string, _ ast.Expr) {
				if surfaces[value] {
					r.ReportAt(pos, "branch:"+f.Site(pos), "code compares a value with the surface name %q", value)
				}
			})
		}
	}
	r.Expect(files, "production files")
}

func checkJoinNames(r *invariants.Run) {
	surfaces := surfaceNames(r)
	joins := func(expr ast.Expr) bool {
		if call, ok := expr.(*ast.CallExpr); ok {
			expr = call.Fun
		}
		name := ""
		switch x := expr.(type) {
		case *ast.Ident:
			name = x.Name
		case *ast.SelectorExpr:
			name = x.Sel.Name
		}
		return slices.Contains(joinFields, strings.ToLower(name))
	}
	files := 0
	for _, p := range r.TypedPackages("internal/graph") {
		for i, f := range p.Files {
			files++
			report := func(pos token.Pos, value string) {
				if value != "" {
					r.ReportAt(pos, "role:"+f.Rel+":"+value, "code interprets the table role %q", value)
				}
			}
			comparisons(p, p.Syntax()[i], func(pos token.Pos, value string, other ast.Expr) {
				if joins(other) {
					report(pos, value)
				}
			})
			ast.Inspect(p.Syntax()[i], func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok && joins(call) {
					for _, arg := range call.Args {
						if value, ok := constString(p, arg); ok && !surfaces[value] {
							report(arg.Pos(), value)
						}
					}
				}
				return true
			})
		}
	}
	r.Expect(files, "graph files")
}
