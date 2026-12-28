package resolve

import (
	"reflect"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Compare the actual cached answer, including assumptions, against resolving
// every occurrence of the spelling. The reference must use a fresh asker.
func checkTransfers(t *testing.T, p *Program, b Binding, scoped bool) {
	t.Helper()
	if b == (Binding{}) {
		t.Fatal("missing source binding")
	}
	q := &touching{query: p.query()}
	if home := q.passScope(b); home.Valid() != scoped {
		t.Fatalf("scope of %s: local=%v, want %v", b.Name, home.Valid(), scoped)
	}
	want := (&touching{query: p.query()}).passing(b, syntax.Node{})[b]
	got := q.passes(b)
	if !reflect.DeepEqual(got, want.value) || !slices.Equal(q.relied.Items(), want.relied) {
		t.Fatalf("%s: scoped transfers %v, %v, full lookup %v", b.Name, got, q.relied.Items(), want)
	}
}

func TestDeclarationTransfers(t *testing.T) {
	const code = `fn change() {
    let mut items = [1];
    items = [2];
    let mut edit = || {
        let first = &mut items; // before
        first[0] = 3;
    };
    edit();
    let mut items = [4];
    let second = &mut items; // after
    second[0] = 5;
}`
	p := project(t, nil, map[string]string{"lib.rs": code, "other.rs": code})
	early := at(t, p, "lib.rs", "// before", "items")
	late := at(t, p, "lib.rs", "// after", "items")
	before, after := p.Identity(early).Binding, p.Identity(late).Binding
	if before == after || before.Scope == after.Scope {
		t.Fatal("two declarations must retain separate identities")
	}
	closure := early
	for closure.Valid() && closure.Kind() != syntax.Lambda {
		closure = closure.Parent()
	}
	for _, b := range []Binding{before, after, before} {
		t.Run(b.Name, func(t *testing.T) {
			t.Parallel()
			checkTransfers(t, p, b, true)
			got := p.Touches(closure)
			if !slices.Contains(got.Writes, before) || slices.Contains(got.Writes, after) {
				t.Errorf("closure wrote %v, want the original items only", got.Writes)
			}
		})
	}
}

func TestDeclarationTransferBoundaries(t *testing.T) {
	p := project(t, nil, map[string]string{
		"Cargo.toml":   "[package]\nname = 'demo'\nedition = '2021'\n",
		"src/lib.rs":   "pub mod data;\nuse crate::data::ITEMS;\nfn read() { let one = ITEMS; } // use\n",
		"src/data.rs":  "pub const ITEMS: [i32; 1] = [1];\nfn read() { let two = ITEMS; } // own\n",
		"src/other.rs": "fn read() {\n    #[cfg(test)]\n    let items = [3];\n    let view = items; // later\n}\n",
	})
	for _, usage := range []struct{ file, mark string }{{"src/lib.rs", "// use"}, {"src/data.rs", "// own"}} {
		id := p.Identity(at(t, p, usage.file, usage.mark, "ITEMS"))
		checkTransfers(t, p, id.Binding, false)
	}
	later := p.Identity(at(t, p, "src/other.rs", "// later", "items"))
	checkTransfers(t, p, later.Binding, true)
}

func TestDamagedDeclarationTree(t *testing.T) {
	surface, _ := language.ForPath("lib.rs")
	tree, err := syntax.Parse("lib.rs", surface, []byte("fn read() { let items = [1]; let copy = items; } // use\nfn bad() { let = ; }"))
	if err != nil || !tree.HasLoss() {
		t.Fatalf("expected recoverable parse loss, err=%v", err)
	}
	p := New([]*syntax.Tree{tree}, nil, nil, nil)
	id := p.Identity(at(t, p, "lib.rs", "// use", "items"))
	checkTransfers(t, p, id.Binding, false)
}
