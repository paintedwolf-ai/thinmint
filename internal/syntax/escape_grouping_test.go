package syntax

import (
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// term is an expression as a programmer means it. In form each % is an operand,
// and ranks has the least rank that each may have without parentheses.
type term struct {
	form     string
	rank     int
	ranks    []int
	operands []term
}

const atom = 100

// In parentheses a path can be the type of a cast.
var plain = regexp.MustCompile(`^[a-z.]+$`)

// write gives the source with the parentheses that are needed, or with all.
func (x term) write(all bool) string {
	out := x.form
	for i, o := range x.operands {
		s := o.write(all)
		if o.operands != nil && (all && x.ranks[i] > 0 && !plain.MatchString(s) || o.rank < x.ranks[i]) {
			s = "(" + s + ")"
		}
		out = strings.Replace(out, "%", s, 1)
	}
	return out
}

// forms is what the expressions of a language are made of.
type forms struct {
	atoms []string
	forms []term
	// pattern is how the form at that place has an operand made of other forms.
	pattern *forms
}

func (f *forms) make(r *rand.Rand, depth int) term {
	if depth == 0 || r.Intn(5) == 0 {
		return term{form: f.atoms[r.Intn(len(f.atoms))], rank: atom}
	}
	x := f.forms[r.Intn(len(f.forms))]
	x.operands = nil
	for i := range x.ranks {
		if i == 1 && f.pattern != nil && strings.HasSuffix(x.form, " is %") {
			x.operands = append(x.operands, f.pattern.make(r, depth-1))
			continue
		}
		x.operands = append(x.operands, f.make(r, depth-1))
	}
	return x
}

func infix(op string, rank int) term {
	return term{form: "% " + op + " %", rank: rank, ranks: []int{rank, rank + 1}}
}

var csharpForms = forms{
	atoms: []string{"a", "b.c", "f(d)", "1"},
	forms: []term{
		{form: "% is %", rank: 5, ranks: []int{5, 0}},
		{form: "% is %", rank: 5, ranks: []int{5, 0}},
		{form: "% as T", rank: 5, ranks: []int{5}},
		{form: "% ?? %", rank: 1, ranks: []int{2, 1}},
		infix("||", 2), infix("&&", 3), infix("==", 4), infix("<", 5), infix("+", 6), infix("*", 7),
		{form: "!%", rank: 8, ranks: []int{8}},
		{form: "-%", rank: 8, ranks: []int{8}},
		{form: "(T)%", rank: 8, ranks: []int{8}},
		{form: "%.m", rank: 9, ranks: []int{9}},
		{form: "%?.m", rank: 9, ranks: []int{9}},
		{form: "%.g(h)", rank: 9, ranks: []int{9}},
	},
	pattern: &forms{
		atoms: []string{"1", "null", "> 2", "< 3 + d"},
		forms: []term{
			{form: "not %", rank: 3, ranks: []int{3}},
			infix("and", 2), infix("or", 1),
		},
	},
}

// grouped writes a tree with every group in parentheses. A chain that ends at a
// parenthesis says so, which is no difference here.
func grouped(n Node) string {
	parts := []string{string(n.Kind())}
	for _, a := range []Attr{AttrForm, AttrOps, AttrOp, AttrText, AttrValue, AttrName} {
		if v := n.Attr(a); v != "" {
			parts = append(parts, v)
		}
	}
	for _, c := range n.Children() {
		parts = append(parts, grouped(c))
	}
	return "(" + strings.Join(parts, " ") + ")"
}

func TestGrouping(t *testing.T) {
	checkGrouping(t, "x.cs", "class C { void F() { x = ", "; } }", func(r *rand.Rand) term {
		return csharpForms.make(r, 1+r.Intn(4))
	})
	// The grammar puts each link of a chain inside the one before.
	surface, _ := language.ForPath("x.cs")
	tests := slices.Repeat([]string{"a is 1"}, 300)
	tree, err := Parse("x.cs", surface, []byte("class C { bool F() => "+strings.Join(tests, " || ")+"; }"))
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Repeat("(operator or ", len(tests)-1) + "(conversion test"; !strings.Contains(grouped(tree.Root()), want) {
		t.Errorf("a chain of %d tests is not grouped from the left", len(tests))
	}
}

// checkGrouping reads each expression with the parentheses it needs, and again
// with all of them.
func checkGrouping(t *testing.T, path, before, after string, next func(*rand.Rand) term) {
	t.Helper()
	surface, _ := language.ForPath(path)
	read := func(source string) (string, bool) {
		tree, err := Parse(path, surface, []byte(before+source+after))
		if err != nil {
			t.Fatal(err)
		}
		got := grouped(tree.Root())
		return got, !strings.Contains(got, "(loss")
	}
	r := rand.New(rand.NewSource(1))
	parsed := 0
	for range 2000 {
		x := next(r)
		short, full := x.write(false), x.write(true)
		if strings.Contains(short, "--") {
			continue // an operator of its own
		}
		got, ok := read(short)
		want, also := read(full)
		if !ok || !also {
			continue
		}
		if parsed++; got != want {
			t.Errorf("%s\n got %s\nwant %s\nfrom %s", short, got, want, full)
		}
	}
	if parsed < 1700 {
		t.Errorf("only %d expressions parse", parsed)
	}
}

var kotlinForms = forms{
	atoms: []string{"a", "b.c", "f(d)", "1"},
	forms: []term{
		infix("||", 1), infix("&&", 2), infix("==", 3), infix("<", 4), infix("to", 7), infix("+", 9), infix("*", 10),
		{form: "% ?: %", rank: 6, ranks: []int{6, 7}},
		{form: "%..%", rank: 8, ranks: []int{8, 9}},
		{form: "% is T", rank: 5, ranks: []int{5}},
		{form: "% as T", rank: 11, ranks: []int{11}},
		{form: "% as? T", rank: 11, ranks: []int{11}},
		{form: "!%", rank: 12, ranks: []int{12}},
		{form: "-%", rank: 12, ranks: []int{12}},
		{form: "%!!", rank: 13, ranks: []int{13}},
		{form: "%.m", rank: 13, ranks: []int{13}},
		{form: "%?.m", rank: 13, ranks: []int{13}},
		{form: "%.g(h)", rank: 13, ranks: []int{13}},
		{form: "%[i]", rank: 13, ranks: []int{13}},
	},
}

func TestGroupingOfKotlin(t *testing.T) {
	checkGrouping(t, "x.kt", "fun f() { val x = ", " }", func(r *rand.Rand) term { return kotlinForms.make(r, 1+r.Intn(4)) })
}

var typescriptForms = forms{
	atoms: []string{"a", "b.c", "f(d)", "1"},
	forms: []term{
		infix("||", 2), infix("&&", 3), infix("^", 5), infix("===", 7), infix("<", 8), infix("in", 8), {form: "% instanceof T", rank: 8, ranks: []int{8}}, {form: "void %", rank: 13, ranks: []int{13}}, infix("<<", 9), {form: "% ** %", rank: 12, ranks: []int{13, 12}}, infix("+", 10), infix("*", 11),
		{form: "% as T", rank: 8, ranks: []int{8}},
		{form: "% satisfies T", rank: 8, ranks: []int{8}},
		{form: "!%", rank: 13, ranks: []int{13}},
		{form: "typeof %", rank: 13, ranks: []int{13}},
		{form: "-%", rank: 13, ranks: []int{13}},
		{form: "%!", rank: 14, ranks: []int{14}},
		{form: "%.m", rank: 14, ranks: []int{14}},
		{form: "%?.m", rank: 14, ranks: []int{14}},
		{form: "%.g(h)", rank: 14, ranks: []int{14}},
		{form: "%`t`", rank: 14, ranks: []int{14}}, {form: "%[i]", rank: 14, ranks: []int{14}},
	},
}

func TestGroupingOfTypeScript(t *testing.T) {
	for _, path := range []string{"x.ts", "x.tsx"} {
		checkGrouping(t, path, "x = ", ";", func(r *rand.Rand) term { return typescriptForms.make(r, 1+r.Intn(4)) })
	}
}
