package resolve

import (
	"fmt"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// What one part of the source touches does not take more work because more files
// use the same variable or the same name.
func TestTouchesBesideManyUses(t *testing.T) {
	work := func(files int) (shared, local float64) {
		source := map[string]string{
			"go.mod": "module ex.com/m\n",
			"a.go":   "package m\n\nvar table = map[string]int{}\n\nfunc set(k string) { table[k] = 1 }\n",
			"b.go":   "package m\n\nfunc own() {\n\ttable := map[string]int{}\n\ttable[\"a\"] = 1\n}\n",
		}
		for i := range files {
			source[fmt.Sprintf("a%d_test.go", i)] = fmt.Sprintf("package m\n\nfunc use%d() {\n\ttable[\"k\"] = %d\n\tset(\"a\")\n\tif table[\"k\"] != %d {\n\t\tpanic(table)\n\t}\n}\n\nfunc other%d() {\n\ttable := 1\n\t_ = table\n}\n", i, i, i, i)
		}
		p := project(t, nil, source)
		ask := func(file, name string) float64 {
			tree, _ := p.Tree(file)
			fn := tree.Root().All(syntax.PartItems)[slices.IndexFunc(tree.Root().All(syntax.PartItems), func(n syntax.Node) bool { return n.Name() == name })]
			got := p.Touches(fn)
			if name != "own" && (len(got.Writes) != 1 || got.Writes[0].Name != "table") || name == "own" && len(got.Writes) != 0 {
				t.Errorf("%s writes %v", name, got.Writes)
			}
			return testing.AllocsPerRun(5, func() { p.Touches(fn) })
		}
		return ask("a.go", "set"), ask("b.go", "own")
	}
	fewShared, fewLocal := work(20)
	manyShared, manyLocal := work(200)
	if manyShared > 1.5*fewShared || manyLocal > 1.5*fewLocal {
		t.Errorf("a shared variable takes %.0f and then %.0f allocations, a local one %.0f and then %.0f", fewShared, manyShared, fewLocal, manyLocal)
	}
}

// Every place that reads a table gets the calls that received it, excluding the
// surrounding call when the place cannot run again, without mutating the cached
// receipt across question orders.
func TestTableReadInManyPlaces(t *testing.T) {
	t.Parallel()
	callAround := func(n syntax.Node) syntax.Node {
		for up := n.Parent(); up.Valid(); up = up.Parent() {
			if up.Kind() == syntax.Call {
				return up
			}
		}
		t.Fatalf("no enclosing call around %v", n)
		return syntax.Node{}
	}

	// Repeating-scope control: rows is module-level and read inside functions,
	// so again() is true and both reads retain the receiving call.
	repeating := map[string]string{"t.py": "rows = [1, 2]\ndef first():\n    take(rows)  #1\ndef second():\n    rows  #2\nkept = [3]\nkept  #3\n"}
	for _, order := range [][]string{{"#1", "#2", "#1"}, {"#2", "#1", "#2"}} {
		p := project(t, nil, repeating)
		takeCall := callAround(at(t, p, "t.py", "#1", "rows"))
		for _, mark := range order {
			c, ok := p.Constant(at(t, p, "t.py", mark, "rows"))
			if !ok || len(c.Items) != 2 || !slices.Equal(c.Shared, []syntax.Node{takeCall}) {
				t.Errorf("repeating %v: at %s: ok=%v, items=%d, shared=%v (want [%v])", order, mark, ok, len(c.Items), c.Shared, takeCall)
			}
		}
		if c, ok := p.Constant(at(t, p, "t.py", "#3", "kept")); !ok || len(c.Shared) != 0 {
			t.Errorf("a list that no call gets: %v, received by %d calls", ok, len(c.Shared))
		}
	}

	// Non-repeating scope: one cached declaration with two call sites and a
	// separate read. Each call site excludes only its own surrounding call, and
	// the separate read sees both, in every question order.
	nonRepeating := map[string]string{"t.py": "def run():\n    rows = [1, 2]\n    first(rows)  #1\n    second(rows)  #2\n    rows  #3\n"}
	for _, order := range [][]string{{"#1", "#2", "#3", "#1"}, {"#3", "#1", "#2", "#3"}, {"#2", "#3", "#1", "#2"}} {
		p := project(t, nil, nonRepeating)
		firstCall := callAround(at(t, p, "t.py", "#1", "rows"))
		secondCall := callAround(at(t, p, "t.py", "#2", "rows"))
		want := map[string][]syntax.Node{
			"#1": {secondCall},
			"#2": {firstCall},
			"#3": {firstCall, secondCall},
		}
		for _, mark := range order {
			c, ok := p.Constant(at(t, p, "t.py", mark, "rows"))
			if !ok || len(c.Items) != 2 || !slices.Equal(c.Shared, want[mark]) {
				t.Errorf("non-repeating %v: at %s: ok=%v, items=%d, shared=%v (want %v)", order, mark, ok, len(c.Items), c.Shared, want[mark])
			}
		}
	}
}

func fnNamed(t *testing.T, p *Program, file, name string) syntax.Node {
	t.Helper()
	tree, ok := p.Tree(file)
	if !ok {
		t.Fatalf("missing tree %s", file)
	}
	items := tree.Root().All(syntax.PartItems)
	i := slices.IndexFunc(items, func(n syntax.Node) bool { return n.Name() == name })
	if i < 0 {
		t.Fatalf("missing function %s in %s", name, file)
	}
	return items[i]
}

// Assumptions gathered while resolving unrelated bindings with the same spelling
// (such as DirectorySearched or wildcard ImportSupplies) do not contaminate
// Touch.Assumed on cold or warm lookups, while a binding's own assumptions
// gathered through the cached passing() path are preserved.
func TestPassesIsolatesAssumptionsByBinding(t *testing.T) {
	t.Parallel()
	source := map[string]string{
		"a.py":                        "table = [1]\ndef touch_a():\n    table[0] = 2\n",
		"third_party/kit/__init__.py": "table = [1]\ndef touch_kit():\n    table[0] = 2\n",
		"b.py":                        "import kit\nalias = kit.table\n",
		"c.py":                        "from ext import *\nother = table\n",
	}
	hasReason := func(list []Assumption, reason Assumes) bool {
		return slices.ContainsFunc(list, func(a Assumption) bool { return a.Reason == reason })
	}

	for _, order := range [][]string{{"a", "kit", "a", "kit"}, {"kit", "a", "kit", "a"}} {
		p := project(t, nil, source)
		fnA := fnNamed(t, p, "a.py", "touch_a")
		fnKit := fnNamed(t, p, "third_party/kit/__init__.py", "touch_kit")
		for step, which := range order {
			if which == "a" {
				got := p.Touches(fnA)
				if len(got.Writes) != 1 || got.Writes[0].Name != "table" {
					t.Errorf("order %v step %d (a): writes=%v", order, step, got.Writes)
				}
				if len(got.Assumed) != 0 {
					t.Errorf("order %v step %d (a): unexpected assumptions %v", order, step, got.Assumed)
				}
			} else {
				got := p.Touches(fnKit)
				if !slices.ContainsFunc(got.Writes, func(b Binding) bool { return b.Name == "table" }) ||
					!slices.ContainsFunc(got.Writes, func(b Binding) bool { return b.Name == "alias" }) {
					t.Errorf("order %v step %d (kit): expected table and alias in writes=%v", order, step, got.Writes)
				}
				if !hasReason(got.Assumed, DirectorySearched) {
					t.Errorf("order %v step %d (kit): expected DirectorySearched in %v", order, step, got.Assumed)
				}
				if hasReason(got.Assumed, ImportSupplies) {
					t.Errorf("order %v step %d (kit): contaminated with ImportSupplies in %v", order, step, got.Assumed)
				}
			}
		}
	}
}

// Touches deduplicates repeated reads, writes and captures of the same outer
// binding in encounter order, preserves assumptions on cached lookups, and
// returns an empty Touch for invalid nodes.
func TestTouchesDeduplicatesAndCaches(t *testing.T) {
	t.Parallel()
	source := map[string]string{
		"a.py": "x = 1\ny = 2\ndef work():\n    global x, y\n    a = x + y + x\n    x = a\n    x = x + 1\n    y = x\n    def inner():\n        return x + x\n    return inner\n",
	}
	p := project(t, nil, source)
	if empty := p.Touches(syntax.Node{}); len(empty.Reads) != 0 || len(empty.Writes) != 0 || len(empty.Captures) != 0 || empty.Complete {
		t.Fatalf("invalid node: got %+v", empty)
	}
	fn := fnNamed(t, p, "a.py", "work")
	cold := p.Touches(fn)
	warm := p.Touches(fn)

	names := func(bs []Binding) []string {
		out := make([]string, len(bs))
		for i, b := range bs {
			out[i] = b.Name
		}
		return out
	}
	if got := names(cold.Reads); !slices.Equal(got, []string{"x", "y"}) {
		t.Errorf("reads = %v, want [x y]", got)
	}
	if got := names(cold.Writes); !slices.Equal(got, []string{"x", "y"}) {
		t.Errorf("writes = %v, want [x y]", got)
	}
	if got := names(cold.Captures); !slices.Equal(got, []string{"x", "y"}) {
		t.Errorf("captures = %v, want [x y]", got)
	}
	if !slices.Equal(warm.Reads, cold.Reads) || !slices.Equal(warm.Writes, cold.Writes) ||
		!slices.Equal(warm.Captures, cold.Captures) || !slices.Equal(warm.Assumed, cold.Assumed) ||
		warm.Complete != cold.Complete {
		t.Errorf("warm cache mismatch: cold=%+v warm=%+v", cold, warm)
	}
}

func TestIdentityFastPathMatchesColdQuery(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"tests/a.py":  "from ext import helper\nfrom pkg.util import check\nfrom cycle import a\na()  #1\ndef ok():\n    return helper  #2\ncheck()  #3\n",
		"pkg/util.py": "def check(): pass\n",
		"cycle.py":    "from other import a\n",
		"other.py":    "from cycle import a\n",
	})
	if inv := p.Identity(syntax.Node{}); inv.Outcome != Unknown || inv.Reason == "" {
		t.Fatalf("invalid node: got %+v", inv)
	}

	for _, tc := range []struct {
		mark, name string
		want       Outcome
	}{
		{"#1", "a", Unknown},
		{"#2", "helper", External},
		{"#3", "check", Definite},
	} {
		node := at(t, p, "tests/a.py", tc.mark, tc.name)
		cold := p.Identity(node)
		warm := p.Identity(node)
		if cold.Outcome != tc.want || cold.Binding.Name != tc.name {
			t.Errorf("%s: got %+v, want outcome %v bound to %s", tc.mark, cold, tc.want, tc.name)
		}
		switch tc.want {
		case Unknown:
			if cold.Reason == "" {
				t.Errorf("%s: missing reason for unresolved binding", tc.mark)
			}
		case External:
			if cold.FullName() != "ext.helper" {
				t.Errorf("%s: external name = %q, want ext.helper", tc.mark, cold.FullName())
			}
		case Definite:
			if cold.Decl.Name() != "check" || !cold.assumes(DirectorySearched) {
				t.Errorf("%s: expected check via directory search, got %+v", tc.mark, cold)
			}
		}
		if !cold.equal(warm) {
			t.Errorf("%s: cold=%+v warm=%+v", tc.mark, cold, warm)
		}
	}
}

// Shared setup retains writes to imported state, while only local test
// helpers contribute more declarations to visit.
func TestSharedSetupWrites(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		file, code      string
		external, local bool
	}{
		{"test_store.py", "import foreign\nstate = 0\ndef apply():\n    global state\n    foreign.count += 1\n    state = 1\n", true, true},
		{"test_store.py", "import foreign\nstate = 0\ndef apply():\n    return foreign.count + state\n", false, false},
		{"store_test.go", "package app\nvar state int\nfunc change() { state++ }\nfunc apply() { change() }", false, true},
		{"store_test.go", "package app\nvar state int\nfunc change() { state++ }\nfunc apply() int { return state }", false, false},
	} {
		p := project(t, nil, map[string]string{tc.file: tc.code})
		fn := fnNamed(t, p, tc.file, "apply")
		writes, complete := p.TestWrites([]syntax.Node{fn})
		external := writes[Binding{Module: "foreign", Name: "count"}]
		local := writes[Binding{Scope: fn.Tree().Root(), Name: "state"}]
		if !complete || external != tc.external || local != tc.local {
			t.Errorf("writes %v, complete %v for %s", writes, complete, tc.code)
		}
	}
}

// Local searches and project-wide searches use the same occurrences, with
// separate file boundaries even when declarations shadow a shared name.
func TestNameIndexWindows(t *testing.T) {
	t.Parallel()
	trees, support := parsed(t, map[string]string{
		"go.mod": "module ex.com/m\n",
		"a.go":   "package m\nfunc first() {\n _ = &item //1\n item++ //2\n}\nfunc second(item int) {\n item++\n}\n",
		"b.go":   "package m\nvar item int\n",
		"c.go":   "package m\nfunc last() {\n item--\n _ = &item //5\n}\n",
	})
	slices.Reverse(trees)
	p := New(trees, support, nil, nil)
	w := p.words()
	all := w.that(Binding{Name: "item"})
	if len(all) != cap(all) {
		t.Fatalf("project index has %d spare entries", cap(all)-len(all))
	}
	start := 0
	for _, file := range []string{"a.go", "b.go", "c.go"} {
		tree, _ := p.Tree(file)
		nodes := w.in[tree]["item"]
		if len(nodes) == 0 || cap(nodes) != len(nodes) || start >= len(all) || &nodes[0] != &all[start] {
			t.Fatalf("%s does not own a bounded window at %d", file, start)
		}
		for i, n := range nodes {
			if n.Tree() != tree || i > 0 && nodes[i-1].Span().Start >= n.Span().Start {
				t.Fatalf("%s has an out-of-order occurrence at %d", file, i)
			}
		}
		start += len(nodes)
	}
	if start != len(all) {
		t.Fatalf("file lookups cover %d of %d occurrences", start, len(all))
	}
	first := at(t, p, "a.go", "//1", "item")
	last := at(t, p, "c.go", "//5", "item")
	if !slices.Equal(w.taken["item"], []syntax.Node{first, last}) {
		t.Error("address lookup must include only the two address operands in file order")
	}
	block := first.Parent()
	for block.Valid() && block.Kind() != syntax.Block {
		block = block.Parent()
	}
	got := w.that(Binding{Scope: block, Name: "item"})
	if !slices.Equal(got, []syntax.Node{first, at(t, p, "a.go", "//2", "item")}) {
		t.Error("block lookup must exclude the other function and files")
	}
}

func TestPassesAssumesOnlyPossibleTransfers(t *testing.T) {
	t.Parallel()
	const kit = "third_party/kit/__init__.py"
	for _, tc := range []struct {
		use     string
		assumed bool
		written []string
	}{
		{"kit.table", false, nil},
		{"wrap(kit.table)", false, nil},
		{"number = count(kit.table)", true, nil},
		{"alias = wrap(kit.table)", true, []string{"alias"}},
		{"left = right = [kit.table]", true, []string{"left", "right"}},
	} {
		for _, readFirst := range []bool{false, true} {
			p := project(t, nil, map[string]string{
				kit:       "table = [1]\ndef update():\n    table[0] = 2\n",
				"peer.py": "table = [2]\nother = table\n",
				"use.py":  "import kit\nfrom ext import wrap\ndef count(x) -> int: return 1\ndef read(): return kit.table\n" + tc.use + "\n",
			})
			read := fnNamed(t, p, "use.py", "read")
			update := fnNamed(t, p, kit, "update")
			for _, direct := range []bool{readFirst, !readFirst, readFirst, !readFirst} {
				fn := update
				if direct {
					fn = read
				}
				got := p.Touches(fn)
				assumed := slices.ContainsFunc(got.Assumed, func(a Assumption) bool { return a.Reason == DirectorySearched })
				if assumed != (direct || tc.assumed) {
					t.Errorf("%s, direct=%t: assumptions %v", tc.use, direct, got.Assumed)
				}
				if direct {
					continue
				}
				var writes []string
				for _, b := range got.Writes {
					writes = append(writes, b.Name)
				}
				slices.Sort(writes)
				want := append(slices.Clone(tc.written), "table")
				if !got.Complete || !slices.Equal(writes, want) {
					t.Errorf("%s: writes %v, complete %t, want %v", tc.use, writes, got.Complete, want)
				}
			}
		}
	}
}

func TestExternalMemberStorage(t *testing.T) {
	p := project(t, nil, map[string]string{"a.go": `package shop
import lib "example.com/tool"
func edit(input any) {
    switch item := input.(type) {
    case *lib.Order:
        item.Price.Amount = 1 //1
    }
}
func shared() {
    lib.Stock.Price.Amount = 2 //2
}
func delayed(item *lib.Order) func() {
    return func() {
        price := item.Price
        price.Amount = 3 //3
    }
}
`})
	for _, tc := range []struct{ mark, target, path string }{
		{"//1", "item.Price.Amount", "example.com/tool.Order.Price.Amount"},
		{"//2", "lib.Stock.Price.Amount", "example.com/tool.Stock.Price.Amount"},
		{"//3", "price.Amount", "example.com/tool.Order.Price.Amount"},
	} {
		n := at(t, p, "a.go", tc.mark, tc.target)
		for range 2 {
			id := p.Identity(n)
			if id.Outcome != External || id.FullName() != tc.path || (id.Binding.Module != "") != (tc.mark == "//2") {
				t.Errorf("%s: %s, storage %v", tc.target, said(id), id.Binding)
			}
		}
	}
	local := p.Touches(fnNamed(t, p, "a.go", "edit"))
	if local.Complete || len(local.Writes) != 0 {
		t.Errorf("untracked parameter write reached %v, complete=%t", local.Writes, local.Complete)
	}
	global := p.Touches(fnNamed(t, p, "a.go", "shared"))
	if !slices.Contains(global.Writes, Binding{Module: "example.com/tool.Stock.Price", Name: "Amount"}) {
		t.Errorf("lost module mutation: %v", global.Writes)
	}
	n := at(t, p, "a.go", "//3", "price.Amount")
	for n.Valid() && n.Kind() != syntax.Lambda {
		n = n.Parent()
	}
	later := p.Touches(n)
	if later.Complete || len(later.Writes) != 1 || later.Writes[0].Name != "item" || !later.Writes[0].Scope.Valid() {
		t.Errorf("captured receiver write reached %v, complete=%t", later.Writes, later.Complete)
	}
}

func TestReceiverAliasAgreement(t *testing.T) {
	p := project(t, nil, map[string]string{
		"main.js": `import * as api from "market"
const lib = api
const local = new api.Store()
const unit = local.rates //1
const shared = lib.Store.rates //2
const alias = unit
alias.price = 1 //3
shared.price = 2 //4
`,
		"loader.cjs": `const via = require("market")
const alias = via.Store.rates
alias.price = 3 //5
`,
	})
	local := p.Identity(at(t, p, "main.js", "//1", "local.rates"))
	shared := p.Identity(at(t, p, "main.js", "//2", "lib.Store.rates"))
	if local.Outcome != External || shared.Outcome != External || local.FullName() != shared.FullName() {
		t.Fatalf("expected the same external route, got %s and %s", said(local), said(shared))
	}
	for _, ids := range [][]Identity{{shared, local}, {local, shared}} {
		if got := agree(ids, reworked); got.Outcome != Unknown || got.Binding != (Binding{}) {
			t.Errorf("mixed storage resolved to %s with binding %v", said(got), got.Binding)
		}
	}
	if id := p.Identity(at(t, p, "main.js", "//3", "alias.price")); id.Outcome != External || id.Binding != (Binding{}) {
		t.Errorf("receiver alias: %s with binding %v", said(id), id.Binding)
	}
	for _, n := range []syntax.Node{at(t, p, "main.js", "//4", "shared.price"), at(t, p, "loader.cjs", "//5", "alias.price")} {
		if id := p.Identity(n); id.Binding != (Binding{Module: "market.Store.rates", Name: "price"}) {
			t.Errorf("module alias: %s with binding %v", said(id), id.Binding)
		}
	}
}

func TestReceiverHoldsCapturedValue(t *testing.T) {
	for _, tc := range []struct{ target, owner string }{
		{"left", "left"},
		{"right", "right"},
		{"choose(left, right)", ""},
	} {
		t.Run(tc.target, func(t *testing.T) {
			p := project(t, nil, map[string]string{"a.go": `package shop
import lib "example.com/tool"
func choose(a, b *lib.Order) *lib.Order
func edit(left, right *lib.Order, rate *lib.Price) func() {
    ` + tc.target + `.Price = rate
    return func() { rate.Amount = 1 } //1
}
`})
			n := at(t, p, "a.go", "//1", "rate.Amount")
			for n.Valid() && n.Kind() != syntax.Lambda {
				n = n.Parent()
			}
			got := p.Touches(n)
			var names []string
			for _, b := range got.Writes {
				if !b.Scope.Valid() {
					t.Errorf("invented global %v", b)
				}
				names = append(names, b.Name)
			}
			if got.Complete || !slices.Contains(names, "rate") {
				t.Errorf("mutation of escaped parameter: %+v", got)
			}
			for _, name := range []string{"left", "right"} {
				if slices.Contains(names, name) != (name == tc.owner) {
					t.Errorf("owner %s, got writes %v", tc.owner, names)
				}
			}
		})
	}
}

func TestKeyCapture(t *testing.T) {
	for _, c := range []struct {
		body          string
		capture, read bool
	}{
		{"_ = other.Flags{Key:true}", true, false},
		{"_ = other.Rows{{Key:true}}", true, false},
		{"_ = other.Flags{Key:true}; _ = Key", true, true},
		{"_ = map[string]bool{Key:true}", true, true},
		{"_ = Row{Key:true}", false, false},
		{`Key := "other"; _ = other.Flags{Key:true}`, false, false},
	} {
		p := project(t, nil, map[string]string{"go.mod": "module example.com/shop\n", "a.go": `package shop
import "example.org/other"
type Row struct{Key bool}
func example(result string){
 Key:=result
 _=Key //outer
 other.Check(func(){ ` + c.body + ` }) //inside
}`})
		outer := p.Identity(at(t, p, "a.go", "//outer", "Key")).Binding
		if !outer.Scope.Valid() {
			t.Fatal("missing outer binding")
		}
		key := at(t, p, "a.go", "//inside", "Key")
		for key.Valid() && key.Kind() != syntax.Lambda {
			key = key.Parent()
		}
		if !key.Valid() {
			t.Fatal("missing closure")
		}
		touch := p.Touches(key)
		if !touch.Complete || slices.Contains(touch.Reads, outer) != c.read || slices.Contains(touch.Captures, outer) != c.capture || len(touch.Writes) != 0 {
			t.Errorf("%s: outer %v, touches %+v", c.body, outer, touch)
		}
	}
}
