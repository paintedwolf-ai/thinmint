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
func checkTransfers(t *testing.T, p *Program, b Binding, scoped bool) ([]passed, []Assumption) {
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
	relied := q.relied.Items()
	if !reflect.DeepEqual(got, want.value) || !slices.Equal(relied, want.relied) {
		t.Fatalf("%s: scoped transfers %v, %v, full lookup %v", b.Name, got, relied, want)
	}
	return got, relied
}

func transferNodes(entries []passed) []syntax.Node {
	var out []syntax.Node
	for _, entry := range entries {
		for _, tk := range entry.whole {
			out = append(out, tk.node)
		}
		for _, tk := range entry.parts {
			out = append(out, tk.node)
		}
	}
	return out
}

func requireTargets(t *testing.T, label string, entries []passed, want ...syntax.Node) {
	t.Helper()
	got := transferNodes(entries)
	if len(got) != len(want) {
		t.Fatalf("%s: got %d transfer targets %v, want %d (%v)", label, len(got), got, len(want), want)
	}
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Fatalf("%s: transfer targets %v missing %v", label, got, w)
		}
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
	firstTarget := at(t, p, "lib.rs", "// before", "first")
	secondTarget := at(t, p, "lib.rs", "// after", "second")
	before, after := p.Identity(early).Binding, p.Identity(late).Binding
	if before == after || before.Scope == after.Scope {
		t.Fatal("two declarations must retain separate identities")
	}
	closure := early
	for closure.Valid() && closure.Kind() != syntax.Lambda {
		closure = closure.Parent()
	}
	for _, tc := range []struct {
		name   string
		b      Binding
		target syntax.Node
	}{
		{"before_first", before, firstTarget},
		{"after", after, secondTarget},
		{"before_cached", before, firstTarget},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, relied := checkTransfers(t, p, tc.b, true)
			requireTargets(t, tc.name, got, tc.target)
			if len(relied) != 0 {
				t.Errorf("%s: unexpected assumptions %v", tc.name, relied)
			}
			touched := p.Touches(closure)
			if !slices.Contains(touched.Writes, before) || slices.Contains(touched.Writes, after) {
				t.Errorf("closure wrote %v, want the original items only", touched.Writes)
			}
		})
	}

	// Deterministic serial warm-order check complementary to concurrent runs,
	// contrasting the same-spelling binding in other.rs and verifying whole vs
	// holder transfer classification.
	t.Run("serial_warm_order_and_whole_vs_holder", func(t *testing.T) {
		otherEarly := at(t, p, "other.rs", "// before", "items")
		otherBefore := p.Identity(otherEarly).Binding
		otherFirst := at(t, p, "other.rs", "// before", "first")
		for _, step := range []struct {
			label  string
			b      Binding
			target syntax.Node
		}{
			{"before_cold", before, firstTarget},
			{"after_shadow", after, secondTarget},
			{"other_file", otherBefore, otherFirst},
			{"before_warm", before, firstTarget},
		} {
			got, relied := checkTransfers(t, p, step.b, true)
			requireTargets(t, step.label, got, step.target)
			if len(relied) != 0 {
				t.Errorf("%s: unexpected assumptions %v", step.label, relied)
			}
			if len(got) != 1 || len(got[0].whole) != 1 || !got[0].whole[0].whole || got[0].whole[0].node != step.target || len(got[0].parts) != 0 {
				t.Errorf("%s: expected direct whole transfer to %v, got %+v", step.label, step.target, got)
			}
		}

		const nestedCode = `fn hold() {
    let mut items = [1];
    let bag = [items]; // holder
    let _ = bag;
}`
		np := project(t, nil, map[string]string{"hold.rs": nestedCode})
		srcNode := at(t, np, "hold.rs", "// holder", "items")
		bagNode := at(t, np, "hold.rs", "// holder", "bag")
		got, relied := checkTransfers(t, np, np.Identity(srcNode).Binding, true)
		requireTargets(t, "nested_holder", got, bagNode)
		if len(relied) != 0 {
			t.Errorf("nested_holder: unexpected assumptions %v", relied)
		}
		if len(got) != 1 || len(got[0].whole) != 1 || got[0].whole[0].whole || got[0].whole[0].node != bagNode {
			t.Errorf("nested_holder: expected holder transfer (whole=false) to %v, got %+v", bagNode, got)
		}
	})
}

func TestDeclarationForwardAliasTransfer(t *testing.T) {
	const aliased = `fn change() {
    let mut items = [1];
    let alias = items; // alias
    let mut edit = || {
        items[0] = 3; // write
    };
    edit();
    let mut items = [4];
    let later = items; // after
}`
	const unaliased = `fn change() {
    let mut items = [1];
    let alias = [9]; // alias
    let mut edit = || {
        items[0] = 3; // write
    };
    edit();
    let mut items = [4];
    let later = items; // after
}`
	p := project(t, nil, map[string]string{"lib.rs": aliased, "other.rs": aliased})
	orig := p.Identity(at(t, p, "lib.rs", "// write", "items")).Binding
	aliasNode := at(t, p, "lib.rs", "// alias", "alias")
	aliasBinding := p.Identity(aliasNode).Binding
	shadow := p.Identity(at(t, p, "lib.rs", "// after", "items")).Binding
	otherOrig := p.Identity(at(t, p, "other.rs", "// write", "items")).Binding
	otherAlias := p.Identity(at(t, p, "other.rs", "// alias", "alias")).Binding

	got, relied := checkTransfers(t, p, orig, true)
	requireTargets(t, "forward alias", got, aliasNode)
	if len(relied) != 0 {
		t.Errorf("forward alias: unexpected assumptions %v", relied)
	}
	closure := at(t, p, "lib.rs", "// write", "items")
	for closure.Valid() && closure.Kind() != syntax.Lambda {
		closure = closure.Parent()
	}
	touched := p.Touches(closure)
	if !slices.Contains(touched.Writes, orig) || !slices.Contains(touched.Writes, aliasBinding) {
		t.Fatalf("closure writes %v must include original %v and forward alias %v", touched.Writes, orig, aliasBinding)
	}
	for _, excluded := range []Binding{shadow, otherOrig, otherAlias} {
		if slices.Contains(touched.Writes, excluded) {
			t.Errorf("closure writes %v must exclude %v", touched.Writes, excluded)
		}
	}

	ctrl := project(t, nil, map[string]string{"lib.rs": unaliased})
	ctrlOrig := ctrl.Identity(at(t, ctrl, "lib.rs", "// write", "items")).Binding
	ctrlAlias := ctrl.Identity(at(t, ctrl, "lib.rs", "// alias", "alias")).Binding
	ctrlGot, _ := checkTransfers(t, ctrl, ctrlOrig, true)
	requireTargets(t, "no-alias control", ctrlGot)
	ctrlClosure := at(t, ctrl, "lib.rs", "// write", "items")
	for ctrlClosure.Valid() && ctrlClosure.Kind() != syntax.Lambda {
		ctrlClosure = ctrlClosure.Parent()
	}
	ctrlTouched := ctrl.Touches(ctrlClosure)
	if !slices.Contains(ctrlTouched.Writes, ctrlOrig) || slices.Contains(ctrlTouched.Writes, ctrlAlias) {
		t.Fatalf("no-alias control writes %v, want %v without %v", ctrlTouched.Writes, ctrlOrig, ctrlAlias)
	}
}

func TestDeclarationTransferBoundaries(t *testing.T) {
	p := project(t, nil, map[string]string{
		"Cargo.toml":   "[package]\nname = 'demo'\nedition = '2021'\n",
		"src/lib.rs":   "pub mod data;\nuse crate::data::ITEMS;\nfn read() { let one = ITEMS; } // use\n",
		"src/data.rs":  "pub const ITEMS: [i32; 1] = [1];\nfn read() { let two = ITEMS; } // own\n",
		"src/other.rs": "fn read() {\n    #[cfg(test)]\n    let items = [3];\n    let view = items; // later\n}\n",
	})
	useID := p.Identity(at(t, p, "src/lib.rs", "// use", "ITEMS"))
	ownID := p.Identity(at(t, p, "src/data.rs", "// own", "ITEMS"))
	if useID.Binding == ownID.Binding {
		t.Fatalf("import and defining bindings must remain distinct: %+v", useID.Binding)
	}
	if !useID.Decl.Valid() || useID.Decl != ownID.Decl {
		t.Fatalf("import decl %v must resolve to defining decl %v", useID.Decl, ownID.Decl)
	}
	oneTarget := at(t, p, "src/lib.rs", "// use", "one")
	twoTarget := at(t, p, "src/data.rs", "// own", "two")

	useTransfers, useRelied := checkTransfers(t, p, useID.Binding, false)
	requireTargets(t, "imported ITEMS", useTransfers, oneTarget)
	if len(useRelied) != 0 {
		t.Errorf("imported ITEMS: unexpected assumptions %v", useRelied)
	}

	ownTransfers, ownRelied := checkTransfers(t, p, ownID.Binding, false)
	requireTargets(t, "own ITEMS", ownTransfers, twoTarget)
	if len(ownRelied) != 0 {
		t.Errorf("own ITEMS: unexpected assumptions %v", ownRelied)
	}

	later := p.Identity(at(t, p, "src/other.rs", "// later", "items"))
	viewTarget := at(t, p, "src/other.rs", "// later", "view")
	laterTransfers, laterRelied := checkTransfers(t, p, later.Binding, true)
	requireTargets(t, "cfg-gated items", laterTransfers, viewTarget)
	if len(laterRelied) != 0 {
		t.Errorf("cfg-gated items: unexpected assumptions %v", laterRelied)
	}
}

func TestDamagedDeclarationTree(t *testing.T) {
	surface, _ := language.ForPath("lib.rs")
	tree, err := syntax.Parse("lib.rs", surface, []byte("fn read() { let items = [1]; let copy = items; } // use\nfn bad() { let = ; }"))
	if err != nil || !tree.HasLoss() {
		t.Fatalf("expected recoverable parse loss, err=%v", err)
	}
	p := New([]*syntax.Tree{tree}, nil, nil, nil)
	id := p.Identity(at(t, p, "lib.rs", "// use", "items"))
	copyTarget := at(t, p, "lib.rs", "// use", "copy")
	got, relied := checkTransfers(t, p, id.Binding, false)
	requireTargets(t, "damaged tree items", got, copyTarget)
	if len(relied) != 0 {
		t.Errorf("damaged tree items: unexpected assumptions %v", relied)
	}
}
