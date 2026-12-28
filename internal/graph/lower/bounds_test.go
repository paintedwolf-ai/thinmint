package lower

import (
	"fmt"
	"math"
	"strconv"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestBoundedSizeAndWholeCycles(t *testing.T) {
	k := &knowledge{maker: &maker{about: map[*graph.Value]about{}}}

	// Self-cycle via stands returns unknown instead of recursing forever.
	self := &graph.Value{Kind: "id"}
	k.about[self] = about{stands: self}
	if l, m := k.size(self); l != 0 || m != -1 {
		t.Fatalf("self stands cycle size = (%d, %d), want (0, -1)", l, m)
	}
	if n, ok := k.whole(self); ok {
		t.Fatalf("self stands cycle whole = (%d, true), want unknown", n)
	}

	// Two-node cycle via Origin.Returned returns unknown.
	a, b := &graph.Value{Kind: "call"}, &graph.Value{Kind: "call"}
	a.Origin = &graph.Operation{Returned: b}
	b.Origin = &graph.Operation{Returned: a}
	if l, m := k.size(a); l != 0 || m != -1 {
		t.Fatalf("returned cycle size = (%d, %d), want (0, -1)", l, m)
	}
	if n, ok := k.whole(a); ok {
		t.Fatalf("returned cycle whole = (%d, true), want unknown", n)
	}

	// Cycle via IterSources returns unknown.
	it := &graph.Value{Kind: "call", IterKind: graph.IteratorPreserving}
	it.Cardinality = &graph.CardinalityInputs{Sources: []*graph.Value{it}}
	if l, m := k.size(it); l != 0 || m != -1 {
		t.Fatalf("iter cycle size = (%d, %d), want (0, -1)", l, m)
	}

	// Chain exceeding maxSizeWalk withholds as unknown.
	leaf := &graph.Value{Kind: "number"}
	k.about[leaf] = about{literal: &syntax.LiteralValue{Form: "number", Value: "3", Complete: true}}
	cur := leaf
	for range maxSizeWalk + 5 {
		next := &graph.Value{Kind: "call", Origin: &graph.Operation{Returned: cur}}
		cur = next
	}
	if n, ok := k.whole(cur); ok {
		t.Fatalf("deep whole chain = (%d, true), want unknown", n)
	}
	colLeaf := &graph.Value{Kind: collectionKind, Name: "list", Args: []*graph.Value{leaf}}
	cur = colLeaf
	for range maxSizeWalk + 5 {
		next := &graph.Value{Kind: "call", Origin: &graph.Operation{Returned: cur}}
		cur = next
	}
	if l, m := k.size(cur); l != 0 || m != -1 {
		t.Fatalf("deep size chain = (%d, %d), want (0, -1)", l, m)
	}
}

func TestBetweenOverflowAndStepControls(t *testing.T) {
	k := &knowledge{maker: &maker{about: map[*graph.Value]about{}}}
	num := func(n int) *graph.Value {
		v := &graph.Value{Kind: "number"}
		k.about[v] = about{literal: &syntax.LiteralValue{Form: "number", Value: strconv.Itoa(n), Complete: true}}
		return v
	}
	neg10 := -10
	largeStepWant := int((uint64(math.MaxInt)-uint64(neg10)-1)/2 + 1)

	cases := []struct {
		name   string
		bounds []*graph.Value
		want   int
		wantOK bool
	}{
		{"modest_single", []*graph.Value{num(4)}, 4, true},
		{"modest_step", []*graph.Value{num(0), num(10), num(3)}, 4, true},
		{"empty_range", []*graph.Value{num(5), num(5), num(1)}, 0, true},
		{"reversed_range", []*graph.Value{num(10), num(2), num(1)}, 0, true},
		{"step_zero_withheld", []*graph.Value{num(0), num(10), num(0)}, 0, false},
		{"negative_step_withheld", []*graph.Value{num(0), num(10), num(-1)}, 0, false},
		{"step_near_maxint", []*graph.Value{num(0), num(math.MaxInt), num(math.MaxInt)}, 1, true},
		{"span_overflow_withheld", []*graph.Value{num(neg10), num(math.MaxInt), num(1)}, 0, false},
		{"large_span_large_step_fits", []*graph.Value{num(neg10), num(math.MaxInt), num(2)}, largeStepWant, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := k.between(tc.bounds)
			if ok != tc.wantOK || (ok && got != tc.want) {
				t.Fatalf("between(%s) = (%d, %v), want (%d, %v)", tc.name, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestRepeatListAndRangeOverflowThroughPythonLowering(t *testing.T) {
	maxStr := strconv.Itoa(math.MaxInt)
	cases := []struct {
		name         string
		body         string
		wantPossible bool
		wantKnown    bool
	}{
		{"modest_repeat_left", "xs = [1, 2] * 3\nfor i in range(len(xs)):\n    assert i >= 0\n", false, true},
		{"modest_repeat_right", "xs = 3 * [1, 2]\nfor i in range(len(xs)):\n    assert i >= 0\n", false, true},
		{"zero_repeat", "xs = [1, 2] * 0\nfor i in range(len(xs)):\n    assert i >= 0\n", true, true},
		{"overflow_repeat", fmt.Sprintf("xs = [1, 2] * %s\nfor i in range(len(xs)):\n    assert i >= 0\n", maxStr), false, false},
		{"spread_repeat", "xs = [1, *other] * 2\nfor i in range(len(xs)):\n    assert i >= 0\n", false, true},
		{"unsupported_repeat_operand", "xs = [1, 2] * \"a\"\nfor i in range(len(xs)):\n    assert i >= 0\n", false, false},
		{"range_step_zero", "for i in range(0, 10, 0):\n    assert i >= 0\n", false, false},
		{"range_spread", "for i in range(*args):\n    assert i >= 0\n", false, false},
		{"range_len_plus_overflow", fmt.Sprintf("xs = [1, 2]\nfor i in range(len(xs) + %s):\n    assert i >= 0\n", maxStr), false, false},
		{"range_len_plus_modest", "xs = [1, 2]\nfor i in range(len(xs) + 1):\n    assert i >= 0\n", false, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			test := testOf(t, "py", tc.body, "")
			if len(test.Loops) != 1 {
				t.Fatalf("%s: expected 1 loop, got %d", tc.name, len(test.Loops))
			}
			g := test.Loops[0].Guard
			if g == nil {
				t.Fatalf("%s: loop has nil guard", tc.name)
			}
			possible, known := graph.EmptyIteration(g)
			if possible != tc.wantPossible || known != tc.wantKnown {
				t.Fatalf("%s: EmptyIteration = (possible=%v, known=%v), want (%v, %v)", tc.name, possible, known, tc.wantPossible, tc.wantKnown)
			}
		})
	}
}

func TestDecodedLiteralBounds(t *testing.T) {
	k := &knowledge{maker: &maker{test: &graph.Test{}, about: map[*graph.Value]about{}}}
	for _, text := range []string{"", "a", "a\"\\\n${b}", "雪"} {
		at := st.File(t, st.Surface(t, "py"), "test", st.Lit("text", text)).Root().One(syntax.PartItems)
		value := k.literal(at, at.Literal())
		if got, ok := value.StringValue(); !ok || got != text || value.Raw != "\""+text+"\"" {
			t.Errorf("text %q became %q, %v with raw %q", text, got, ok, value.Raw)
		}
		if least, most := k.size(value); (text == "" && (least != 0 || most != 0)) || (text != "" && (least != 1 || most != -1)) {
			t.Errorf("size of %q: %d..%d", text, least, most)
		}
		if hasSizeProperty(value) != graph.IsASCII(text) {
			t.Errorf("wrong size property for %q", text)
		}
		other := &graph.Value{Kind: "text", Type: "text", Span: value.Span, Raw: value.Raw}
		if least, most := k.size(other); least != 0 || most != -1 || hasSizeProperty(other) {
			t.Errorf("unproved %q acquired literal bounds", text)
		}
		if graph.SameFacts(&graph.Test{Values: []*graph.Value{value}}, &graph.Test{Values: []*graph.Value{other}}) {
			t.Errorf("lost decoding proof for %q", text)
		}
		incomplete := at.Literal()
		incomplete.Complete = false
		if v := k.literal(at, incomplete); !v.Unknown || hasSizeProperty(v) {
			t.Errorf("partial %q treated as complete", text)
		}
	}
}

func TestCounterVisits(t *testing.T) {
	for _, c := range []struct {
		lang, body string
		unique     bool
	}{
		{"go", "x := 1; y := 2\nfor x < y + margin { x = 3; y = 4; if x == margin { t.Fatal() } }", false},
		{"go", "x := 1; y := 2\nfor x < y + margin { x = 3; x = 4; if x == margin { t.Fatal() } }", true},
		{"py", "x = 1\ny = 2\nwhile x < y + margin:\n    x = 3\n    y = 4\n    assert x", false},
		{"py", "x = 1\ny = 2\nwhile x < y + margin:\n    x = 3\n    x = 4\n    assert x", true},
	} {
		rest := "var margin int"
		if c.lang == "py" {
			rest = "margin = read()"
		}
		test := testOf(t, c.lang, c.body, rest)
		if len(test.Loops) != 1 || len(test.Checks) != 1 {
			t.Fatalf("%s: lost loop or check", c.body)
		}
		loop := test.Loops[0]
		if v := loop.Element; (v != nil) != c.unique || v != nil && v.Raw != "1" {
			t.Errorf("%s: unexpected element %+v", c.body, v)
		}
		var zero, body bool
		for _, path := range test.Paths {
			for _, visit := range path.Visits {
				if visit.Loop == loop {
					zero = zero || visit.Iterations == 0
					body = body || visit.Iterations > 0
				}
			}
		}
		if !zero || !body {
			t.Errorf("%s: zero visit=%t, body visit=%t", c.body, zero, body)
		}
	}
}

// The order in which helpers first contribute writes must not choose a counter.
func TestCounterAcrossHelperWarmups(t *testing.T) {
	surface := st.Surface(t, "go")
	set := frameworks.Builtin()
	var trees []*syntax.Tree
	for i, src := range []string{
		"var x int\nvar y int\nfunc first(n int) { if n > 0 { second(n-1) }; x = 7 }\nfunc second(n int) { if n > 0 { first(n-1) }; y = 8 }",
		"import \"testing\"\nfunc TestFirst(t *testing.T) { first(1) }",
		"import \"testing\"\nfunc TestSecond(t *testing.T) { second(1) }",
		"import \"testing\"\nfunc TestBoth(t *testing.T) { x=1; y=2; for x<y { first(2); if x==0 { t.Error(x) } } }",
		"import \"testing\"\nfunc TestOne(t *testing.T) { x=1; y=2; for x<9 { first(2); if x==0 { t.Error(x) } } }",
	} {
		path := fmt.Sprintf("p%d_test.go", i)
		if i == 0 {
			path = "p.go"
		}
		tree, err := syntax.Parse(path, surface, []byte("package p\n"+src+"\n"))
		if err != nil || tree.HasLoss() {
			t.Fatalf("parse %s: %v", path, err)
		}
		trees = append(trees, tree)
	}
	for _, order := range [][]int{{1, 2}, {2, 1}} {
		l := New(resolve.New(trees, nil, set, nil), set, nil)
		lower := func(i int) *graph.Test {
			got, open, err := l.File(trees[i], graph.FileLimit)
			if err != nil || len(open) != 0 || len(got) != 1 || got[0].Failed() {
				t.Fatalf("file %d: tests=%d open=%d err=%v", i, len(got), len(open), err)
			}
			return got[0]
		}
		for _, i := range order {
			lower(i)
		}
		for _, i := range []int{3, 4} {
			got := lower(i)
			if len(got.Loops) != 1 || len(got.Checks) != 1 {
				t.Fatalf("lost loop or check after %v", order)
			}
			if v := got.Loops[0].Element; (v != nil) != (i == 4) || v != nil && v.Raw != "1" {
				t.Errorf("%s after %v: unexpected counter %+v", got.Name, order, v)
			}
		}
	}
}
