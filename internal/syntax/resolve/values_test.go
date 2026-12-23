package resolve

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// shown writes a constant, or what a name is if it is none.
func shown(c Constant, ok bool) string {
	switch {
	case !ok:
		return "unknown"
	case c.Items == nil:
		return c.Literal.Value
	}
	var parts []string
	for i, item := range c.Items {
		s := shown(item, true)
		if i < len(c.Keys) {
			s = shown(c.Keys[i], true) + ":" + s
		}
		parts = append(parts, s)
	}
	out := "[" + strings.Join(parts, " ") + "]"
	if len(c.Shared) > 0 {
		out += " shared"
	}
	return out
}

func expectConstants(t *testing.T, p *Program, file string, wants []want) {
	t.Helper()
	for _, w := range wants {
		if got := shown(p.Constant(at(t, p, file, w.mark, w.text))); got != w.is {
			t.Errorf("%s %s %s: got %s, want %s", file, w.mark, w.text, got, w.is)
		}
	}
}

func expectKinds(t *testing.T, p *Program, file string, wants []want) {
	t.Helper()
	for _, w := range wants {
		kinds, _ := p.Kinds(at(t, p, file, w.mark, w.text))
		if got := strings.Join(kinds, " "); got != w.is {
			t.Errorf("%s %s %s: got %q, want %q", file, w.mark, w.text, got, w.is)
		}
	}
}

func TestPythonConstants(t *testing.T) {
	p := project(t, rows{}, map[string]string{
		"rates.py": "LOW = -5\nNAMES = ['a', 'b']\nTWICE = 1\nTWICE = 2\nGROWS = ['a']\nGROWS[0] = 'z'\n",
		"test_rates.py": `from rates import LOW, NAMES, TWICE, GROWS

def test_values(given):
    use(LOW)  #1
    use(TWICE)  #2
    use(GROWS)  #3
    joined = "a" + "b"
    use(joined)  #4
    mixed = "a" + given
    use(mixed)  #5
    again = 1
    again += 1
    use(again)  #6
    rows = {"x": 1, "y": [2, 3]}
    print(rows["x"])
    assert rows == 1  #7
    kept = [1, 2]
    fill(kept)
    assert kept == 1  #8
    alias = [1, 2]
    other = alias
    other.append(3)
    assert alias == 1  #9
    spread = [1, *given]
    use(spread)  #10
    for each in [1, 2]:
        use(each)  #11
    first, second = 1, 2
    use(second)  #12
    use(given)  #13
`,
	})
	expectConstants(t, p, "test_rates.py", []want{
		{"#1", "LOW", "-5"}, {"#2", "TWICE", "unknown"}, {"#3", "GROWS", "unknown"},
		{"#4", "joined", "ab"}, {"#5", "mixed", "unknown"}, {"#6", "again", "unknown"},
		{"#7", "rows", "[x:1 y:[2 3]]"}, {"#8", "kept", "[1 2] shared"}, {"#9", "alias", "[1 2] shared"},
		{"#10", "spread", "unknown"}, {"#11", "each", "unknown"}, {"#13", "given", "unknown"},
	})
}

// An assignment that is a value itself gives its list to whatever takes that value.
func TestConstantsAssignedInsideAnExpression(t *testing.T) {
	t.Parallel()
	p := project(t, rows{}, map[string]string{
		"test_rows.py": `def test_rows(on):
    grow(given := [1])
    assert given == 1  #1
    rows = [inside := [1]]
    rows[0].append(2)
    assert inside == 1  #2
    on and grow(tested := [1])
    assert tested == 1  #3
    one = two = [1]
    one.append(2)
    assert two == 1  #4
    three = four = [1]
    three[0] = 2
    assert four == 1  #5
    five = six = [1]
    assert six == 1  #6
    print((alone := [1]) == 2)
    assert alone == 1  #7
    only = [1]
    assert only == 1  #8

def gives():
    def reads():
        assert result == 1  #9
    keep(reads)
    return (result := [1])

def gives_nothing():
    def reads():
        assert quiet == 1  #10
    keep(reads)
    quiet = [1]
`,
		"rows.test.js": `function rows() {
  let given;
  grow(given = [1]);
  check(given == 1);  //1
}
`,
	})
	expectConstants(t, p, "test_rows.py", []want{
		{"#1", "given", "[1] shared"}, {"#2", "inside", "unknown"}, {"#4", "two", "[1] shared"}, {"#5", "four", "unknown"},
		{"#6", "six", "[1]"}, {"#7", "alone", "[1]"}, {"#8", "only", "[1]"}, {"#9", "result", "unknown"}, {"#10", "quiet", "[1]"},
	})
	for _, w := range []want{{"test_rows.py", "#3", "tested"}, {"rows.test.js", "//1", "given"}} {
		if got := shown(p.Constant(at(t, p, w.mark, w.text, w.is))); got == "[1]" {
			t.Errorf("%s %s: %s is given away, and nothing says so", w.mark, w.text, w.is)
		}
	}
}

func TestGoConstants(t *testing.T) {
	p := project(t, rows{}, map[string]string{
		"go.mod": "module example.com/shop\n",
		"a.go": `package shop

const Low = -5
const (
	First = iota
	Second
)

func use(int) {}

func run(given int) {
	use(Low) //1
	use(Second) //2
	once := 3
	use(once) //3
	twice := 3
	twice = given
	use(twice) //4
	moved := 3
	moved++
	use(moved) //5
	held := 3
	fill(&held)
	use(held) //6
	other := 3
	{
		other := 4
		fill(&other)
	}
	use(other) //7
}
`,
	})
	expectConstants(t, p, "a.go", []want{
		{"//1", "Low", "-5"}, {"//2", "Second", "unknown"}, {"//3", "once", "3"},
		{"//4", "twice", "unknown"}, {"//5", "moved", "unknown"}, {"//6", "held", "unknown"}, {"//7", "other", "3"},
	})
}

func TestPythonKinds(t *testing.T) {
	p := project(t, rows{}, map[string]string{
		"test_kinds.py": `from typing import Optional

class Money:
    pass

def total() -> int:
    return 1

async def later() -> int:
    return 1

def test_kinds(given, n: int, s: str = None, u: int | str = 1, m: Money = None):
    use(given)  #1
    use(n)  #2
    use(s)  #3
    use(u)  #4
    use(m)  #5
    half = 1.5
    use(half)  #6
    both = 1
    both = "a"
    use(both)  #7
    mixed = 1
    mixed = given
    use(mixed)  #8
    called = total()
    use(called)  #9
    waits = later()
    use(waits)  #10
    made = dict()
    use(made)  #11
    asks = given == 1
    use(asks)  #12
    known = half == 1
    use(known)  #13

def shadowed(int):
    made = int("1")
    use(made)  #14
`,
	})
	expectKinds(t, p, "test_kinds.py", []want{
		{"#1", "given", ""}, {"#2", "n", "bool integer"}, {"#3", "s", "null text"}, {"#4", "u", "bool integer text"},
		{"#5", "m", ""}, {"#6", "half", "float"}, {"#7", "both", "integer text"}, {"#8", "mixed", ""},
		{"#9", "called", "bool integer"}, {"#10", "waits", ""}, {"#11", "made", "map"},
		{"#12", "asks", ""}, {"#13", "known", "bool"}, {"#14", "made", ""},
	})
}

func TestGoKinds(t *testing.T) {
	p := project(t, rows{}, map[string]string{
		"go.mod": "module example.com/shop\n",
		"a.go": `package shop

type Cents int
type Item struct{ Price Cents; Tags []string }

func pair() (int, error) { return 1, nil }

func float32(n int) error { return nil }

func run(given interface{}, i Item, f float64) {
	use(given) //1
	use(i.Price) //2
	use(i.Tags) //3
	use(f) //4
	n, err := pair()
	use(n) //5
	use(err) //6
	same := given == nil
	use(same) //7
	switch v := given.(type) {
	case string:
		use(v) //8
	default:
		use(v) //9
	}
	use(i) //10
	long := int64(len(i.Tags))
	use(long) //11
	either := any(long)
	use(either) //12
	hidden := float32(3)
	use(hidden) //13
	size := len(i.Tags)
	use(size) //14
}
`,
	})
	expectKinds(t, p, "a.go", []want{
		{"//1", "given", ""}, {"//2", "i.Price", "integer"}, {"//3", "i.Tags", "list"}, {"//4", "f", "float"},
		{"//5", "n", "integer"}, {"//6", "err", ""}, {"//7", "same", "bool"}, {"//8", "v", "text"},
		{"//9", "v", ""}, {"//11", "long", "integer"}, {"//12", "either", ""}, {"//13", "hidden", ""}, {"//14", "size", ""},
	})
}

// touched writes what the function of a name does to bindings around it.
func touched(t *testing.T, p *Program, file, function string) string {
	t.Helper()
	tree, _ := p.Tree(file)
	var fn syntax.Node
	var walk func(syntax.Node)
	walk = func(n syntax.Node) {
		if n.Kind() == syntax.Function && n.Name() == function {
			fn = n
		}
		for _, c := range n.Children() {
			walk(c)
		}
	}
	walk(tree.Root())
	got := p.Touches(fn)
	names := func(bs []Binding) string {
		var out []string
		for _, b := range bs {
			out = append(out, b.Name)
		}
		slices.Sort(out)
		return strings.Join(slices.Compact(out), ",")
	}
	out := "r:" + names(got.Reads) + " w:" + names(got.Writes)
	if !got.Complete {
		out += " incomplete"
	}
	return out
}

func TestTouches(t *testing.T) {
	p := project(t, rows{}, map[string]string{
		"go.mod": "module example.com/shop\n",
		"a.go": `package shop

var count int
var table map[string]int

func reads() int { return count }
func sets() { count = 1 }
func adds() { count += 1 }
func item() { table["a"] = 1 }
func local() { count := 0; count = 1; _ = count }
`,
		"a.py": `count = 0
table = {}

def reads():
    return count

def local():
    count = 1

def sets():
    global count
    count = 1

def item():
    table["a"] = 1

def unclear(thing):
    missing.x = 1
`,
		"held.py": `class Box:
    def __init__(self, of): self.of = of
def count(of) -> int: return 1
def view(of): return of
class Keeper: pass

listed, boxed, viewed, looped = {}, {}, {}, {}
keyed, chained, stored, named = {}, {}, {}, {}
free, counted, passed = {}, {}, {}
listed_in = [listed]
in_list_too = listed_in
boxed_in = Box(boxed)
viewed_in = view(viewed)
for looped_in in (looped, 1): pass
keyed_in = {}
keyed_in["k"] = keyed
first = second = [chained]
keeper = Keeper()
keeper.kept = Box(stored)
other = [free]
number = count(counted)
view(passed)
whole = {}
part = whole["b"]
second_part = part
class Bag: items = Keeper()
bag = Bag()
bag_items = bag.items
twin = mate = {}
outer = keeper.row = inner = {}
sole = {}
lone = {}
rows_in = [walrus := {}]
viewed_too = view(shown := {})
number_too = count(tried := {})

def writes_twin(): twin["a"] = 1
def writes_mate(): mate["a"] = 1
def writes_outer(): outer["a"] = 1
def writes_inner(): inner["a"] = 1
def writes_sole(): sole["a"] = 1
def writes_walrus(): walrus["a"] = 1
def writes_shown(): shown["a"] = 1
def writes_tried(): tried["a"] = 1
def writes_listed(): listed["a"] = 1
def writes_boxed(): boxed["a"] = 1
def writes_viewed(): viewed["a"] = 1
def writes_looped(): looped["a"] = 1
def writes_keyed(): keyed["a"] = 1
def writes_chained(): chained["a"] = 1
def writes_stored(): stored["a"] = 1
def writes_named(): named["a"] = 1
def writes_counted(): counted["a"] = 1
def writes_passed(): passed["a"] = 1
def writes_a_part(): whole["b"]["a"] = 1
def writes_an_item(): whole["b"] = 1
def writes_a_member(): bag.items.x = 1
`,
		"one.py": `def one():
    local = {}
    kept_in_one = [local]
    def writes_one(): local["a"] = 1
    def other():
        local = {}
        kept_in_other = [local]
        def writes_other(): local["a"] = 1
`,
		"two.py": `def two():
    local = {}
    kept_in_two = [local]
    def writes_two(): local["a"] = 1
`,
		"held.go": `package shop

type box struct{ of map[string]int }

func boxOf(m map[string]int) box { return box{m} }
func size(m map[string]int) int  { return len(m) }

var inBox, inCall, sized map[string]int
var literal = box{inBox}
var called = boxOf(inCall)
var number = size(sized)

func writesInBox()  { inBox["a"] = 1 }
func writesInCall() { inCall["a"] = 1 }
func writesSized()  { sized["a"] = 1 }
`,
	})
	for _, w := range []want{
		{"held.py", "writes_listed", "r:listed w:in_list_too,listed,listed_in"},
		{"held.py", "writes_twin", "r:twin w:mate,twin"}, {"held.py", "writes_mate", "r:mate w:mate,twin"},
		{"held.py", "writes_outer", "r:outer w:inner,keeper,outer,row incomplete"}, {"held.py", "writes_inner", "r:inner w:inner,keeper,outer,row incomplete"},
		{"held.py", "writes_sole", "r:sole w:sole"},
		{"held.py", "writes_walrus", "r:walrus w:rows_in,walrus"},
		{"held.py", "writes_shown", "r:shown w:shown,viewed_too"}, {"held.py", "writes_tried", "r:tried w:tried"},
		{"held.py", "writes_boxed", "r:boxed w:boxed,boxed_in"},
		{"held.py", "writes_viewed", "r:viewed w:viewed,viewed_in"},
		{"held.py", "writes_looped", "r:looped w:looped,looped_in"},
		{"held.py", "writes_keyed", "r:keyed w:keyed,keyed_in"},
		{"held.py", "writes_chained", "r:chained w:chained,first,second"},
		{"held.py", "writes_stored", "r:stored w:keeper,kept,stored"},
		{"held.py", "writes_named", "r:named w:named"},
		{"held.py", "writes_counted", "r:counted w:counted"},
		{"held.py", "writes_passed", "r:passed w:passed"},
		{"held.py", "writes_a_part", "r:whole w:part,second_part,whole incomplete"},
		{"held.py", "writes_an_item", "r:whole w:whole"},
		{"held.py", "writes_a_member", "r:bag,items w:bag,bag_items,items incomplete"},
		{"one.py", "writes_one", "r:local w:kept_in_one,local"}, {"one.py", "writes_other", "r:local w:kept_in_other,local"},
		{"two.py", "writes_two", "r:local w:kept_in_two,local"},
		{"held.go", "writesInBox", "r:inBox w:inBox,literal"},
		{"held.go", "writesInCall", "r:inCall w:called,inCall"},
		{"held.go", "writesSized", "r:sized w:sized"},
		{"a.go", "reads", "r:count w:"}, {"a.go", "sets", "r: w:count"}, {"a.go", "adds", "r:count w:count"},
		{"a.go", "item", "r:table w:table"}, {"a.go", "local", "r: w:"},
		{"a.py", "reads", "r:count w:"}, {"a.py", "local", "r: w:"}, {"a.py", "sets", "r: w:count"},
		{"a.py", "item", "r:table w:table"}, {"a.py", "unclear", "r: w: incomplete"},
	} {
		if got := touched(t, p, w.mark, w.text); got != w.is {
			t.Errorf("%s %s: got %s, want %s", w.mark, w.text, got, w.is)
		}
	}
}

// itemsOf shows what Entries gives. An item that is no constant is its source.
func itemsOf(c Constant, ok bool) string {
	switch {
	case !ok:
		return "unknown"
	case c.Items == nil && c.Literal.Form == "":
		return "<" + c.At.Tree().Source(c.At.Span()) + ">"
	case c.Items == nil:
		return c.Literal.Value
	}
	var parts []string
	for i, item := range c.Items {
		s := itemsOf(item, true)
		if i < len(c.Keys) {
			s = shown(c.Keys[i], true) + ":" + s
		}
		parts = append(parts, s)
	}
	out := "[" + strings.Join(parts, " ") + "]"
	if len(c.Shared) > 0 {
		out += " shared"
	}
	return out
}

func TestEntriesOfAList(t *testing.T) {
	t.Parallel()
	for file, c := range map[string]struct {
		source string
		wants  []want
	}{
		"t.py": {`class Shop: pass
LIMIT = 3
CLASSES = [Shop, make(1), LIMIT, [2, Shop]]
NAMED = {"a": Shop, "b": 1}
EMPTY = []
BADKEY = {Shop: 1}
COMPKEY = {(Shop, 1): 2}
CONSTCOMPKEY = {(1, 2): Shop}
GROWS = [Shop]
GROWS.append(1)
SWAPPED = [Shop, 1]
SWAPPED[0] = 2
GIVEN = [Shop]
unknown(GIVEN)
TWICE = [Shop]
TWICE = [1]
SPREAD = [Shop, *others]
ALIAS = [Shop]
OTHER = ALIAS
OTHER[0] = 1
INNER = [[Shop], 1]
INNER[0][0] = 1
AGAIN = [Shop]
use(CLASSES)  #1
use(NAMED)  #2
use(GROWS)  #3
use(SWAPPED)  #4
use(GIVEN)  #5
use(TWICE)  #6
use(SPREAD)  #7
use(ALIAS)  #8
use(INNER)  #9
use(LIMIT)  #10
for n in range(2):
    use(AGAIN)  #11
use(EMPTY)  #12
use(BADKEY)  #13
use(COMPKEY)  #14
use(CONSTCOMPKEY)  #15
`, []want{
			{"#1", "CLASSES", "[<Shop> <make(1)> 3 [2 <Shop>]]"}, {"#2", "NAMED", "[a:<Shop> b:1]"},
			{"#3", "GROWS", "[<Shop>] shared"}, {"#4", "SWAPPED", "unknown"}, {"#5", "GIVEN", "[<Shop>] shared"},
			{"#6", "TWICE", "unknown"}, {"#7", "SPREAD", "unknown"}, {"#8", "ALIAS", "unknown"}, {"#9", "INNER", "unknown"},
			{"#10", "LIMIT", "unknown"}, {"#11", "AGAIN", "[<Shop>] shared"},
			{"#12", "EMPTY", "[]"}, {"#13", "BADKEY", "unknown"},
			{"#14", "COMPKEY", "unknown"}, {"#15", "CONSTCOMPKEY", "[[1 2]:<Shop>]"},
		}},
		"t.js": {`class Shop {}
const kept = [Shop, make(1), 2];
const grows = [Shop];
grows.push(1);
const swapped = [Shop, 1];
swapped[0] = 2;
let twice = [Shop];
twice = [1];
for (const x of kept) {}  //1
if (grows) {}  //2
if (swapped) {}  //3
if (twice) {}  //4
`, []want{
			{"//1", "kept", "[<Shop> <make(1)> 2]"}, {"//2", "grows", "[<Shop>] shared"},
			{"//3", "swapped", "unknown"}, {"//4", "twice", "unknown"},
		}},
	} {
		p := project(t, rows{}, map[string]string{file: c.source})
		for _, w := range c.wants {
			n := at(t, p, file, w.mark, w.text)
			if got := itemsOf(p.Entries(n)); got != w.is {
				t.Errorf("%s %s %s: got %s, want %s", file, w.mark, w.text, got, w.is)
			}
			if k, ok := p.Constant(n); ok && strings.Contains(w.is, "<") {
				t.Errorf("%s %s %s: a constant with an item that is none: %s", file, w.mark, w.text, shown(k, ok))
			}
		}
	}
}

// Speculative constant folding of a partially evaluated non-constant item must
// roll back its assumptions cleanly (including from the promoted map index) so
// it neither leaks them nor suppresses a later successful reuse of the same
// assumption.
func TestEntriesTruncatesFailedItemAssumptions(t *testing.T) {
	t.Parallel()
	var shop, items strings.Builder
	for i := range 18 {
		fmt.Fprintf(&shop, "A%d = %d\n", i, i)
		fmt.Fprintf(&items, "shop.A%d, ", i)
	}
	shop.WriteString("TARGET = 99\n")
	prefix := items.String()
	p := project(t, nil, map[string]string{
		"shop.py": shop.String(),
		"t.py": fmt.Sprintf(`import shop
setattr(*pair)
WITHOUT_REUSE = [%sshop.TARGET + make(1)]
WITH_LATER_REUSE = [%sshop.TARGET + make(1), shop.TARGET]
REVERSED_ORDER = [shop.TARGET, %sshop.TARGET + make(1)]
use(WITHOUT_REUSE)  #1
use(WITH_LATER_REUSE)  #2
use(REVERSED_ORDER)  #3
`, prefix, prefix, prefix),
	})
	assumedNames := func(c Constant) map[string]bool {
		got := map[string]bool{}
		for _, a := range c.Assumed {
			if a.Reason == SetsElsewhere {
				got[a.Name] = true
			}
		}
		return got
	}
	without, ok := p.Entries(at(t, p, "t.py", "#1", "WITHOUT_REUSE"))
	if !ok || len(without.Items) != 19 {
		t.Fatalf("WITHOUT_REUSE: ok=%v len=%d", ok, len(without.Items))
	}
	withoutNames := assumedNames(without)
	for i := range 18 {
		name := fmt.Sprintf("A%d", i)
		if !withoutNames[name] {
			t.Errorf("WITHOUT_REUSE missing assumption for %s", name)
		}
	}
	if withoutNames["TARGET"] {
		t.Errorf("WITHOUT_REUSE leaked SetsElsewhere for TARGET from failed item")
	}

	later, ok := p.Entries(at(t, p, "t.py", "#2", "WITH_LATER_REUSE"))
	if !ok || len(later.Items) != 20 {
		t.Fatalf("WITH_LATER_REUSE: ok=%v len=%d", ok, len(later.Items))
	}
	laterNames := assumedNames(later)
	if !laterNames["TARGET"] {
		t.Errorf("WITH_LATER_REUSE suppressed SetsElsewhere for TARGET after failed item rollback (len=%d)", len(later.Assumed))
	}

	reversed, ok := p.Entries(at(t, p, "t.py", "#3", "REVERSED_ORDER"))
	if !ok || len(reversed.Items) != 20 {
		t.Fatalf("REVERSED_ORDER: ok=%v len=%d", ok, len(reversed.Items))
	}
	reversedNames := assumedNames(reversed)
	if !reversedNames["TARGET"] {
		t.Errorf("REVERSED_ORDER missing SetsElsewhere for TARGET")
	}
	for i := range 18 {
		name := fmt.Sprintf("A%d", i)
		if !laterNames[name] || !reversedNames[name] {
			t.Errorf("missing assumption for %s (later=%v reversed=%v)", name, laterNames[name], reversedNames[name])
		}
	}
}

// A call that sets a member may state neither the member nor its object. The
// value then has to say what it takes for granted.
func TestSetElsewhereIsAssumed(t *testing.T) {
	for name, c := range map[string]struct {
		source  string
		assumed bool
	}{
		"arguments from a list": {"setattr(*pair)", true},
		"another name":          {"put = setattr\nput(shop, name, 5)", true},
		"passed on":             {"run(setattr, shop, name, 5)", true},
		"neither is known":      {"def put(m, name): setattr(m, name, 5)", true},
		"the object is known":   {"class A: pass\nsetattr(A, name, 5)", false},
		"the name is known":     {"def put(m): setattr(m, 'OTHER', 5)", false},
		"names of an object":    {"def put(m): vars(m).update(more)", true},
		"names that are read":   {"def put(m): return vars(m)['LIMIT']", false},
		"names of the scope":    {"run(globals())", false},
		"another function":      {"def setattr(*a): pass\nsetattr(*pair)", false},
	} {
		p := project(t, nil, map[string]string{
			"shop.py": "LIMIT = 3\nOTHER = 4\n",
			"t.py":    "import shop\n" + c.source + "\nprint(shop.LIMIT) #1\n",
		})
		k, ok := p.Constant(at(t, p, "t.py", "#1", "shop.LIMIT"))
		if !ok || k.Literal.Value != "3" {
			t.Errorf("%s: got %s", name, shown(k, ok))
		}
		if got := slices.ContainsFunc(k.Assumed, func(a Assumption) bool { return a.Reason == SetsElsewhere }); got != c.assumed {
			t.Errorf("%s: assumed %v", name, got)
		}
	}
}
