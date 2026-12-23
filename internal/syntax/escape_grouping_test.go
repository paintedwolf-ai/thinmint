package syntax

import (
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// term is an expression as a programmer means it. In form each · is an operand,
// and ranks has the least rank that each may have without parentheses.
type term struct {
	form     string
	rank     int
	ranks    []int
	operands []term
}

const (
	hole = "·"
	atom = 100
)

// A name in parentheses can be the type of a cast.
var plainName = regexp.MustCompile(`^[a-z.$>-]+$`)

// write gives the source with the parentheses that are needed, or with all.
func (x term) write(all bool) string {
	parts := strings.Split(x.form, hole)
	var out strings.Builder
	out.WriteString(parts[0])
	for i, o := range x.operands {
		s := o.write(all)
		if o.operands != nil && (all && x.ranks[i] > 0 && !plainName.MatchString(s) || o.rank < x.ranks[i]) {
			s = "(" + s + ")"
		}
		out.WriteString(s + parts[i+1])
	}
	return out.String()
}

// expressions is what the expressions of a surface are made of.
type expressions struct {
	path          string
	before, after string // around the expression in a file
	atoms         []string
	forms         []term
	operand       map[string]*expressions // by a form, for its second operand
	means         string                  // source that means something else than its term, in the language itself
	absent        map[string]string       // operators of the mapping that no form has, with the reason
}

func (e *expressions) make(r *rand.Rand, depth int) term {
	if depth == 0 || r.Intn(5) == 0 {
		return term{form: e.atoms[r.Intn(len(e.atoms))], rank: atom}
	}
	x := e.forms[r.Intn(len(e.forms))]
	x.operands = nil
	for i := range x.ranks {
		from := e
		if o := e.operand[x.form]; i == 1 && o != nil {
			from = o
		}
		x.operands = append(x.operands, from.make(r, depth-1))
	}
	return x
}

// The next three make a form for each operator of a list. A left operator takes
// one of its own rank on its left, a right one on its right, and an operator
// that is alone on neither side.
func left(rank int, ops string) []term  { return infixes(rank, ops, rank, rank+1) }
func right(rank int, ops string) []term { return infixes(rank, ops, rank+1, rank) }
func alone(rank int, ops string) []term { return infixes(rank, ops, rank+1, rank+1) }

func infixes(rank int, ops string, a, b int) (out []term) {
	for _, op := range strings.Split(ops, ", ") {
		out = append(out, term{form: hole + " " + op + " " + hole, rank: rank, ranks: []int{a, b}})
	}
	return out
}

// unary makes forms with one operand of the given rank or more.
func unary(rank, operand int, forms ...string) (out []term) {
	for _, f := range forms {
		out = append(out, term{form: f, rank: rank, ranks: []int{operand}})
	}
	return out
}

func choice(rank int, form string, ranks ...int) []term {
	return []term{{form: form, rank: rank, ranks: ranks}}
}

// The ranks are those of each language's own reference.
var surfaces = map[string]*expressions{
	// Go specification, Operator precedence.
	"go": {
		path: "x.go", before: "package p\nfunc f() { x = ", after: " }",
		atoms: []string{"a", "b.c", "f(d)", "1", "g[int, T](d)"},
		forms: slices.Concat(
			left(1, "||"), left(2, "&&"), left(3, "==, !=, <, <=, >, >="), left(4, "+, -, |, ^"), left(5, "*, /, %, <<, >>, &, &^"),
			unary(6, 6, "!·", "-·", "+·", "^·", "*·", "&·", "<-·"), unary(7, 7, "·.m", "·.g(h)", "·[i]", "·.(T)", "·.g[int, T](h)"),
		),
		means: `&&\S|\+\+|--`,
	},
	// Java Language Specification, chapter 15.
	"java": {
		path: "x.java", before: "class C { void f() { x = ", after: "; } }",
		atoms: []string{"a", "b.c", "f(d)", "1", "C.<T>g(d)"},
		forms: slices.Concat(
			choice(1, "· ? · : ·", 2, 0, 1), left(2, "||"), left(3, "&&"), left(4, "|"), left(5, "^"), left(6, "&"), left(7, "==, !="),
			left(8, "<, <=, >, >="), unary(8, 8, "· instanceof T", "· instanceof List<?>"), left(9, "<<, >>, >>>"), left(10, "+, -"), left(11, "*, /, %"),
			unary(12, 12, "!·", "-·", "+·", "~·", "(int)·"), unary(13, 13, "·.m", "·.g(h)", "·.<T>g(h)", "·[i]"),
		),
		means: `\+\+|--`,
	},
	// Kotlin specification, Expressions, in the order of its grammar. Between a
	// name in < > and a parenthesis the language always reads a call.
	"kt": {
		path: "x.kt", before: "fun f() { val x = ", after: " }",
		atoms: []string{"a", "b.c", "f(d)", "1", "g<T>()", "g<T>(d)", "g<A, B<T>>(d)", "every { h(1) }"},
		forms: slices.Concat(
			left(1, "||"), left(2, "&&"), left(3, "==, !=, ===, !=="), left(4, "<, <=, >, >="), left(5, "in, !in"), unary(5, 5, "· is T", "· !is T"),
			left(6, "?:"), left(7, "to, should"), left(8, "..<, .."), left(9, "+, -"), left(10, "*, /, %"), unary(11, 11, "· as T", "· as? T"),
			unary(12, 12, "!·", "-·", "+·"), unary(13, 13, "·!!", "·.m", "·?.m", "·.g(h)", "·[i]", "·.g<T>(h)", "·.g<T>()", "·.g { h }"),
		),
		means: `\+\+|--|as\?? T <|<[^<>()&|=]*> ?\(`,
	},
	// C# specification, 12.4.2 and 11.2.
	"cs": {
		path: "x.cs", before: "class C { async void F() { x = ", after: "; } }",
		atoms: []string{"a", "b.c", "f(d)", "1", "g<T>(d)"},
		forms: slices.Concat(
			choice(1, "· ? · : ·", 2, 0, 1), right(2, "??"), left(3, "||"), left(4, "&&"), left(5, "|"), left(6, "^"), left(7, "&"), left(8, "==, !="),
			left(9, "<, <=, >, >="), choice(9, "· is ·", 9, 0), choice(9, "· is ·", 9, 0), unary(9, 9, "· as T"), left(10, "<<, >>, >>>"), left(11, "+, -"), left(12, "*, /, %"),
			unary(13, 13, "!·", "-·", "+·", "~·", "(T)·", "await ·"), unary(14, 14, "·.m", "·?.m", "·.g(h)", "·[i]", "·.g<T>(h)"),
		),
		operand: map[string]*expressions{"· is ·": {
			atoms: []string{"1", "null", "> 2", "< 3 + d"},
			forms: slices.Concat(left(1, "or"), left(2, "and"), unary(3, 3, "not ·")),
		}},
		means: `\+\+|--|as T [<?]`,
	},
	// ECMAScript, 13.4 to 13.14. ?? does not mix with || and &&, and ** takes no
	// prefix operator on its left.
	"js": {path: "x.js", before: "async function f() { x = ", after: "; }", atoms: []string{"a", "b.c", "f(d)", "1"}, forms: webForms, means: `\+\+|--`},
	// TypeScript handbook, Type Assertions, for as and satisfies: like <.
	"ts": {
		path: "x.ts", before: "async function f() { x = ", after: "; }",
		atoms: []string{"a", "b.c", "f(d)", "1", "g<T>(d)"},
		forms: slices.Concat(webForms, unary(8, 8, "· as T", "· satisfies T"), unary(14, 14, "·!", "·.g<T>(h)")),
		means: `\+\+|--|<[^<>()&|=]*> ?\(|!=* *=|(as|satisfies) T [&|<]`,
	},
	"tsx": {
		path: "x.tsx", before: "async function f() { x = ", after: "; }",
		atoms: []string{"a", "b.c", "f(d)", "1", "g<T>(d)"},
		forms: slices.Concat(webForms, unary(8, 8, "· as T", "· satisfies T"), unary(14, 14, "·!", "·.g<T>(h)")),
		means: `\+\+|--|<[^<>()&|=]*> ?\(|!=* *=|(as|satisfies) T [&|<]`,
	},
	// Python reference, 6.17. Comparisons form a chain, so a second one needs
	// parentheses.
	"py": {
		path: "x.py", before: "async def f():\n    x = ", after: "\n",
		atoms: []string{"a", "b.c", "f(d)", "1", "g[T](d)"},
		forms: slices.Concat(
			choice(1, "· if · else ·", 2, 2, 1), left(2, "or"), left(3, "and"), unary(4, 4, "not ·"),
			alone(5, "<, <=, >, >=, ==, !=, in, not in, is, is not"), left(6, "|"), left(7, "^"), left(8, "&"), left(9, "<<, >>"), left(10, "+, -"),
			left(11, "*, /, //, %, @"), unary(12, 12, "-·", "+·", "~·"), infixes(13, "**", 14, 12), unary(14, 15, "await ·"), unary(15, 15, "·.m", "·.g(h)", "·[i]"),
		),
		absent: map[string]string{"<>": "only Python 2 has it"},
	},
	// Ruby, doc/syntax/precedence.rdoc.
	"rb": {
		path: "x.rb", before: "x = (", after: ")\n",
		atoms: []string{"a", "b.c", "f(d)", "1"},
		forms: slices.Concat(
			left(2, "and, or"), unary(3, 3, "not ·"), choice(7, "· ? · : ·", 8, 7, 7), alone(8, ".., ..."), left(9, "||"), left(10, "&&"),
			alone(11, "<=>, ==, ===, !=, =~, !~"), left(12, "<, <=, >, >="), left(13, "|, ^"), left(14, "&"), left(15, "<<, >>"), left(16, "+, -"), left(17, "*, /, %"),
			unary(18, 18, "-·"), infixes(19, "**", 20, 18), unary(20, 20, "!·", "~·", "+·"), unary(21, 21, "·.m", "·&.m", "·.g(h)", "·[i]"),
		),
		means: `-1|not \(`, // the sign is part of the number, and not (a) + b is (not (a)) + b
	},
	// Rust reference, Expression precedence.
	"rs": {
		path: "x.rs", before: "async fn f() { x = ", after: "; }",
		atoms: []string{"a", "b.c", "f(d)", "1", "g::<T>(d)", "<T as D>::e(a)"},
		forms: slices.Concat(
			alone(2, ".., ..="), left(3, "||"), left(4, "&&"), alone(5, "==, !=, <, <=, >, >="), left(6, "|"), left(7, "^"), left(8, "&"), left(9, "<<, >>"),
			left(10, "+, -"), left(11, "*, /, %"), unary(12, 12, "· as T"), unary(13, 13, "-·", "*·", "!·", "&·", "&mut ·"),
			unary(14, 14, "·?", "·.m", "·.g(h)", "·[i]", "·.g::<T>(h)", "·.await"),
		),
		means: `as T <|&&\S`,
	},
	// PHP manual, Operator Precedence.
	"php": {
		path: "x.php", before: "<?php\nfunction f() { $x = (", after: "); }",
		atoms: []string{"$a", "$b->c", "f($d)", "1", "C::g($d)"},
		forms: slices.Concat(
			left(1, "or"), left(2, "xor"), left(3, "and"), choice(4, "· ? · : ·", 5, 4, 5), right(5, "??"), left(6, "||"), left(7, "&&"), left(8, "|"), left(9, "^"), left(10, "&"),
			alone(11, "==, !=, ===, !==, <>, <=>"), alone(12, "<, <=, >, >="), left(13, "|>"), left(14, "."), left(15, "<<, >>"), left(16, "+, -"), left(17, "*, /, %"), unary(18, 18, "!·"),
			unary(19, 19, "· instanceof T"), unary(20, 20, "-·", "+·", "~·", "(int)·"), infixes(21, "**", 22, 21), unary(22, 22, "·->m", "·?->m", "·->g($h)", "·[$i]"),
		),
		means: `\+\+|--`,
	},
	// C++ standard, [expr], in the order of its grammar.
	// Swift standard library, operator declarations.
	"swift": {
		path: "x.swift", before: "func f() { x = ", after: " }",
		atoms: []string{"a", "b.c", "f(d)", "1", ".e", "g<T>(d)", "[T]()"},
		forms: slices.Concat(
			unary(1, 1, "try ·", "try? ·", "try! ·", "await ·"), choice(2, "· ? · : ·", 3, 0, 2), left(3, "||"), left(4, "&&"), alone(5, "==, !=, ===, !==, <, <=, >, >=, ~="),
			infixes(6, "??", 7, 6), unary(7, 7, "· as? T", "· as! T", "· as T", "· is T"), alone(8, "..<, ..."), left(9, "+, -, |, ^, &+, &-"), left(10, "*, /, %, &, &*"), alone(11, "<<, >>, &<<, &>>"),
			unary(12, 13, "!·", "-·", "+·", "~·"), unary(13, 13, "·.m", "·?.m", "·!", "·.g(h)", "·[h]", "·.g<T>(h)"),
		),
		// -.a is a member of an operator to the grammar, and !! one operator to the language.
		means: `[-+~!]\.e|![!?]`,
	},
	"cpp": {
		path: "x.cpp", before: "void f() { x = ", after: "; }",
		atoms: []string{"a", "b.c", "f(d)", "1", "g<T>(d)", "N::g<T>(d)"},
		forms: slices.Concat(
			choice(2, "· ? · : ·", 3, 0, 2), left(3, "||, or"), left(4, "&&, and"), left(5, "|, bitor"), left(6, "^, xor"), left(7, "&, bitand"), left(8, "==, !=, not_eq"), left(9, "<, <=, >, >="), alone(10, "<=>"),
			left(11, "<<, >>"), left(12, "+, -"), left(13, "*, /, %"), unary(15, 15, "-·", "+·", "!·", "not ·", "~·", "compl ·", "*·", "&·", "(int)·"),
			unary(16, 16, "·.m", "·->m", "·.g(h)", "·[i]", "·.g<T>(h)"), unary(16, 0, "static_cast<T>(·)"),
		),
		// a < (b) > (c) and a < b > c depend on what a is. A shift there is opaque.
		means: `\+\+|--|&&\S|<[^<>()&|=]*> ?\(|< (.*[^>-])?> `,
	},
}

var webForms = slices.Concat(
	choice(1, "· ? · : ·", 2, 0, 1), left(2, "||"), left(3, "&&"), left(4, "|"), left(5, "^"), left(6, "&"), left(7, "==, !=, ===, !=="),
	left(8, "<, <=, >, >=, in, instanceof"), left(9, "<<, >>, >>>"), left(10, "+, -"), left(11, "*, /, %"), infixes(12, "**", 14, 12), infixes(2, "??", 4, 4),
	unary(13, 13, "!·", "-·", "+·", "~·", "typeof ·", "void ·", "await ·"), unary(14, 14, "·.m", "·?.m", "·.g(h)", "·[i]", "·`h`"),
)

// grouped writes a tree with every group in parentheses. A chain that ends at a
// parenthesis says so, which is no difference here.
func grouped(n Node) string {
	parts := []string{string(n.Kind())}
	for _, a := range []Attr{AttrReason, AttrForm, AttrOps, AttrOp, AttrText, AttrValue, AttrName} {
		if v := n.Attr(a); v != "" {
			parts = append(parts, v)
		}
	}
	for _, c := range n.Children() {
		parts = append(parts, grouped(c))
	}
	return "(" + strings.Join(parts, " ") + ")"
}

// Each expression is read with the parentheses that it needs, and again with all
// of them. Both must give one tree.
func TestExpressions(t *testing.T) {
	for name := range mappings {
		surface := strings.TrimSuffix(name, ".yaml")
		t.Run(surface, func(t *testing.T) {
			t.Parallel()
			e := surfaces[surface]
			if e == nil {
				t.Fatal("no expressions for this surface")
			}
			e.check(t)
		})
	}
}

func (e *expressions) read(t *testing.T, source string) (tree string, ok bool) {
	t.Helper()
	surface, _ := language.ForPath(e.path)
	x, err := Parse(e.path, surface, []byte(e.before+source+e.after))
	if err != nil {
		t.Fatal(err)
	}
	tree = grouped(x.Root())
	if strings.Contains(tree, "(loss") || strings.Contains(tree, "(opaque") {
		return tree, false
	}
	places(t, x, x.Root())
	return tree, true
}

// places fails for a node whose place is not whole or not inside its parent.
func places(t *testing.T, x *Tree, n Node) {
	t.Helper()
	at, text := n.Span(), x.Source(n.Span())
	if strings.Count(text, "(") != strings.Count(text, ")") {
		t.Errorf("%s has the place %q in %s", n.Kind(), text, x.Source(x.Root().Span()))
	}
	for _, c := range n.Children() {
		if in := c.Span(); in.Start < at.Start || in.End > at.End {
			t.Errorf("%s at %q is outside of %s at %q", c.Kind(), x.Source(in), n.Kind(), text)
		}
		places(t, x, c)
	}
}

// The dot after a number is part of it in many languages.
var afterNumber = regexp.MustCompile(`\b1(\??\.|\[|\??->)`)

func (e *expressions) check(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	means := regexp.MustCompile(e.means)
	parsed, differ, lost := 0, map[string]int{}, map[string]int{}
	for tries := 0; parsed < 2000 && tries < 10_000; tries++ {
		x := e.make(r, 1+r.Intn(3))
		short, full := x.write(false), x.write(true)
		if afterNumber.MatchString(short) || e.means != "" && means.MatchString(short) {
			continue
		}
		got, ok := e.read(t, short)
		want, also := e.read(t, full)
		if !ok || !also {
			if lost[x.form]++; lost[x.form] == 1 {
				t.Logf("not read: %s | %s", short, full)
			}
			continue
		}
		if parsed++; got == want {
			continue
		}
		if differ[x.form]++; differ[x.form] <= 2 {
			t.Errorf("%s\nmeans %s\n got %s\nwant %s", short, full, got, want)
		}
	}
	if parsed < 2000 {
		t.Errorf("only %d expressions parse", parsed)
	}
	t.Logf("%d parsed, differ %v, lost %v", parsed, differ, lost)
}

// Every operator that a mapping gives a meaning is part of the expressions.
func TestExpressionsHaveEveryOperator(t *testing.T) {
	for name, load := range mappings {
		m, err := load()
		if err != nil {
			t.Fatal(err)
		}
		e := surfaces[strings.TrimSuffix(name, ".yaml")]
		if e == nil {
			continue
		}
		have := map[string]bool{}
		for _, f := range slices.Concat(e.forms, slices.Collect(func(yield func(term) bool) {
			for _, o := range e.operand {
				for _, f := range o.forms {
					yield(f)
				}
			}
		})) {
			for _, op := range strings.Split(f.form, hole) {
				have[strings.TrimSpace(op)] = true
			}
		}
		for op := range m.operators() {
			if !have[op] && e.absent[op] == "" {
				t.Errorf("%s: no form has %s", name, op)
			}
		}
	}
}

// operators returns the tokens that a mapping turns into operators of the tree.
func (m *mapping) operators() map[string]bool {
	out := map[string]bool{}
	var walk func(r *rule)
	walk = func(r *rule) {
		if ops := r.Set["ops"]; ops != nil {
			for op := range ops.Values {
				out[op] = true
			}
		}
		for _, x := range r.inner() {
			walk(x)
		}
	}
	for _, r := range m.kinds {
		walk(r)
	}
	return out
}
