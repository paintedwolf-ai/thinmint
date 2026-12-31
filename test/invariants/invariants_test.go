package invariants_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/snib/snibtest"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"github.com/paintedwolf-ai/thinmint/test/invariants/architecture"
	"github.com/paintedwolf-ai/thinmint/test/invariants/readonly"
)

var families = []invariants.Family{
	readonly.Family,
	architecture.Family,
}

func TestMain(m *testing.M) {
	code := m.Run()
	if corpus, err := invariants.Shared(); err == nil {
		maxTypeChecks := int64(max(1, len(invariants.Layout.Contexts)))
		if stats := corpus.Stats(); stats.GoParses > 1 || stats.TypeChecks > maxTypeChecks {
			println("invariants: Go corpus loaded more than once:", stats.GoParses, "parses,", stats.TypeChecks, "type-checks")
			code = 1
		}
		if err := corpus.Close(); err != nil {
			println("invariants:", err.Error())
			code = 1
		}
	}
	os.Exit(code)
}

func TestInvariants(t *testing.T) {
	corpus, err := invariants.Shared()
	if err != nil {
		t.Fatalf("invariants.Shared failed: %v", err)
	}
	snibtest.Check(t, corpus, families...)
}

var cardOwnerPattern = regexp.MustCompile(`^(permanent|(FC|LC|SI|RC|RM|WB|FM|RL|DR|WE|YP)[0-9]{2}):\s+\S`)

func TestEveryExemptionHasCardOwner(t *testing.T) {
	for _, family := range families {
		for _, rule := range family.Invariants {
			for _, ex := range rule.Exempt {
				if !cardOwnerPattern.MatchString(ex.Reason) {
					t.Errorf("%s/%s exemption %q reason %q must start with '<CARD>:' or 'permanent:'", family.Name, rule.Name, ex.Key, ex.Reason)
				}
			}
		}
	}
}

func TestEveryFamilyRegistered(t *testing.T) {
	root, err := snib.FindRoot("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	invDir := filepath.Join(root, "test", "invariants")
	entries, err := os.ReadDir(invDir)
	if err != nil {
		t.Fatal(err)
	}
	registered := make([]string, len(families))
	for i, f := range families {
		registered[i] = f.Name
	}
	fset := token.NewFileSet()
	found := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(invDir, entry.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if file.IsDir() || !strings.HasSuffix(file.Name(), ".go") || strings.HasSuffix(file.Name(), "_test.go") {
				continue
			}
			parsed, err := parser.ParseFile(fset, filepath.Join(dir, file.Name()), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, decl := range parsed.Decls {
				gd, ok := decl.(*ast.GenDecl)
				if !ok || gd.Tok != token.VAR {
					continue
				}
				for _, spec := range gd.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for i, ident := range vs.Names {
						if ident.Name != "Family" {
							continue
						}
						found++
						name := familyLiteralName(vs, i)
						if name == "" {
							t.Errorf("test/invariants/%s/%s: var Family must declare a literal Name", entry.Name(), file.Name())
							continue
						}
						if !slices.Contains(registered, name) {
							t.Errorf("family %q in test/invariants/%s is not registered in families", name, entry.Name())
						}
					}
				}
			}
		}
	}
	if found == 0 {
		t.Fatal("discovered 0 family packages under test/invariants")
	}
}

func familyLiteralName(vs *ast.ValueSpec, i int) string {
	if i >= len(vs.Values) {
		return ""
	}
	cl, ok := vs.Values[i].(*ast.CompositeLit)
	if !ok {
		return ""
	}
	for _, elt := range cl.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok || key.Name != "Name" {
			continue
		}
		lit, ok := kv.Value.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			continue
		}
		s, err := strconv.Unquote(lit.Value)
		if err != nil {
			return ""
		}
		return s
	}
	return ""
}
