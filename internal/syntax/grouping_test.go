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
var plainName = regexp.MustCompile(`^[a-z.]+$`)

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
	allowLoss     []lossRule              // documented grammar/mapping loss patterns permitted on a specific failing side
	absent        map[string]string       // operators of the mapping that no form has, with the reason
}

type lossKind int

const (
	lossEither lossKind = iota
	lossOpaqueOnly
	lossSyntaxOnly
)

type lossRule struct {
	pattern string
	kind    lossKind
}

func (r lossRule) matches(src, tree string) bool {
	if !regexp.MustCompile(r.pattern).MatchString(src) {
		return false
	}
	hasOpaque := strings.Contains(tree, "(opaque")
	hasLoss := strings.Contains(tree, "(loss")
	switch r.kind {
	case lossOpaqueOnly:
		return hasOpaque && !hasLoss
	case lossSyntaxOnly:
		return hasLoss && !hasOpaque
	default:
		return hasOpaque || hasLoss
	}
}

type lossOutcome int

const (
	lossNone lossOutcome = iota
	lossAllowedBoth
	lossAllowedShortOnly
	lossAllowedFullOnly
	lossUnexpectedBoth
	lossUnexpectedShortOnly
	lossUnexpectedFullOnly
)

// classifyPairLoss checks each failing rendering independently against
// documented side-specific loss rules so a passing rendering can never excuse
// an unrelated loss on the other side.
func classifyPairLoss(short, shortTree string, shortOK bool, full, fullTree string, fullOK bool, rules []lossRule) lossOutcome {
	if shortOK && fullOK {
		return lossNone
	}
	sideAllowed := func(src, tree string) bool {
		for _, r := range rules {
			if r.matches(src, tree) {
				return true
			}
		}
		return false
	}
	switch {
	case !shortOK && !fullOK:
		if sideAllowed(short, shortTree) && sideAllowed(full, fullTree) {
			return lossAllowedBoth
		}
		return lossUnexpectedBoth
	case !shortOK:
		if sideAllowed(short, shortTree) {
			return lossAllowedShortOnly
		}
		return lossUnexpectedShortOnly
	default:
		if sideAllowed(full, fullTree) {
			return lossAllowedFullOnly
		}
		return lossUnexpectedFullOnly
	}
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
		means:     `&&\S|\+\+|--`,
		allowLoss: []lossRule{{pattern: `\*g\[int, T\]\(d\)`, kind: lossOpaqueOnly}}, // go.yaml marks *g[A, B](x) opaque (parsed as conversion)
	},
	// ECMAScript, 13.4 to 13.14. ?? does not mix with || and &&, and ** takes no
	// prefix operator on its left.
	"js": {path: "x.js", before: "async function f() { x = ", after: "; }", atoms: []string{"a", "b.c", "f(d)", "1"}, forms: webForms, means: `\+\+|--`},
	// TypeScript handbook, Type Assertions, for as and satisfies: like <.
	"ts": {
		path: "x.ts", before: "async function f() { x = ", after: "; }",
		atoms:     []string{"a", "b.c", "f(d)", "1", "g<T>(d)"},
		forms:     slices.Concat(webForms, unary(8, 8, "· as T", "· satisfies T"), unary(14, 14, "·!", "·.g<T>(h)")),
		means:     `\+\+|--|<[^<>()&|=]*> ?\(|! =|(as|satisfies) T [&|<]`,
		allowLoss: []lossRule{{pattern: `< \(-1\)`, kind: lossEither}}, // tree-sitter-typescript parses < (-1) === as ambiguous generic
	},
	"tsx": {
		path: "x.tsx", before: "async function f() { x = ", after: "; }",
		atoms:     []string{"a", "b.c", "f(d)", "1", "g<T>(d)"},
		forms:     slices.Concat(webForms, unary(8, 8, "· as T", "· satisfies T"), unary(14, 14, "·!", "·.g<T>(h)")),
		means:     `\+\+|--|<[^<>()&|=]*> ?\(|! =|(as|satisfies) T [&|<]`,
		allowLoss: []lossRule{{pattern: `< \(-1\)`, kind: lossEither}}, // tree-sitter-tsx parses < (-1) === as ambiguous generic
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
		allowLoss: []lossRule{
			{pattern: `await (?:\((?:[^()\n]|\([^()\n]*\))*\)|[^+\-*/%&|^<>=!,\n]+) \*\*`, kind: lossEither}, // tree-sitter-python grammar limit on await **
			{pattern: `& ~g\[T\]\(d\)`, kind: lossEither},                                                    // tree-sitter-python grammar limit on ~ after &
		},
		absent: map[string]string{"<>": "only Python 2 has it"},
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
		allowLoss: []lossRule{
			{pattern: `\.\. <T as D>::e\(a\)`, kind: lossEither},
			{pattern: `\.\. &mut `, kind: lossEither},
		},
	},
}

var webForms = slices.Concat(
	choice(1, "· ? · : ·", 2, 0, 1), left(2, "||"), left(3, "&&"), left(4, "|"), left(5, "^"), left(6, "&"), left(7, "==, !=, ===, !=="),
	left(8, "<, <=, >, >=, in, instanceof"), left(9, "<<, >>, >>>"), left(10, "+, -"), left(11, "*, /, %"), infixes(12, "**", 14, 12), infixes(2, "??", 4, 4),
	unary(13, 13, "!·", "-·", "+·", "~·", "typeof ·", "void ·", "await ·"), unary(14, 14, "·.m", "·?.m", "·.g(h)", "·[i]", "·`h`"),
)

// grouped writes a tree with every group and named part role in parentheses.
func grouped(n Node) string {
	parts := []string{string(n.Kind())}
	for _, a := range []Attr{AttrReason, AttrForm, AttrOps, AttrOp, AttrText, AttrValue, AttrName} {
		if v := n.Attr(a); v != "" {
			parts = append(parts, v)
		}
	}
	for _, part := range n.Kind().Parts() {
		children := n.All(part)
		if len(children) == 0 {
			continue
		}
		rendered := make([]string, len(children))
		for i, c := range children {
			rendered[i] = grouped(c)
		}
		parts = append(parts, string(part)+"=["+strings.Join(rendered, " ")+"]")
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
var afterNumber = regexp.MustCompile(`\b1(\??\.|\[)`)

func (e *expressions) check(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	means := regexp.MustCompile(e.means)
	parsed, differ := 0, map[string]int{}
	allowedBoth, allowedOne := map[string]int{}, map[string]int{}
	unexpectedBoth, unexpectedOne := map[string]int{}, map[string]int{}
	seen := map[string]int{}
	for tries := 0; parsed < 2000 && tries < 10_000; tries++ {
		x := e.make(r, 1+r.Intn(3))
		short, full := x.write(false), x.write(true)
		if afterNumber.MatchString(short) || e.means != "" && means.MatchString(short) {
			continue
		}
		got, ok := e.read(t, short)
		want, also := e.read(t, full)
		if outcome := classifyPairLoss(short, got, ok, full, want, also, e.allowLoss); outcome != lossNone {
			switch outcome {
			case lossAllowedBoth:
				allowedBoth[x.form]++
			case lossAllowedShortOnly, lossAllowedFullOnly:
				allowedOne[x.form]++
			case lossUnexpectedShortOnly, lossUnexpectedFullOnly:
				if unexpectedOne[x.form]++; unexpectedOne[x.form] <= 2 {
					t.Errorf("unexpected one-sided loss for %s: %s (ok=%v) | %s (ok=%v)", x.form, short, ok, full, also)
				}
			case lossUnexpectedBoth:
				if unexpectedBoth[x.form]++; unexpectedBoth[x.form] <= 2 {
					t.Errorf("unexpected paired loss for %s: %s | %s", x.form, short, full)
				}
			}
			continue
		}
		seen[x.form]++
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
	for _, f := range e.forms {
		if seen[f.form] == 0 && (e.means == "" || !means.MatchString(f.form)) {
			t.Errorf("form %s was never read in both renderings", f.form)
		}
	}
	if len(unexpectedBoth) > 0 || len(unexpectedOne) > 0 {
		t.Errorf("unexpected losses: both=%v one=%v", unexpectedBoth, unexpectedOne)
	}
	t.Logf("%d parsed, differ %v, allowedBoth %v, allowedOne %v", parsed, differ, allowedBoth, allowedOne)
}

func TestGroupingLossClassifier(t *testing.T) {
	t.Parallel()
	tsRules := surfaces["ts"].allowLoss
	pyRules := surfaces["py"].allowLoss
	goRules := surfaces["go"].allowLoss

	// Full-only allowed loss: full matches < (-1) while short succeeds.
	if got := classifyPairLoss("a < -1", "(ok)", true, "a < (-1)", "(loss)", false, tsRules); got != lossAllowedFullOnly {
		t.Fatalf("full-only allowed TS loss = %v, want lossAllowedFullOnly", got)
	}
	// Asymmetric direction guard: short failing when only full matches < (-1) must NOT be excused!
	if got := classifyPairLoss("a < -1", "(loss)", false, "a < (-1)", "(ok)", true, tsRules); got != lossUnexpectedShortOnly {
		t.Fatalf("short-only TS loss excused by full = %v, want lossUnexpectedShortOnly", got)
	}
	// Unrelated short/full loss after allowed ones stays unexpected.
	if got := classifyPairLoss("a < -a", "(loss)", false, "a < (-a)", "(loss)", false, tsRules); got != lossUnexpectedBoth {
		t.Fatalf("unqualified paired loss = %v, want lossUnexpectedBoth", got)
	}
	// Python await ** allowed only for direct await/power, not broad await ... + ... **.
	if got := classifyPairLoss("await a ** a", "(opaque)", false, "(await a) ** a", "(ok)", true, pyRules); got != lossAllowedShortOnly {
		t.Fatalf("direct py await ** short loss = %v, want lossAllowedShortOnly", got)
	}
	if got := classifyPairLoss("await a + a ** a", "(opaque)", false, "(await a) + (a ** a)", "(ok)", true, pyRules); got != lossUnexpectedShortOnly {
		t.Fatalf("broad py await + ** must not be excused = %v, want lossUnexpectedShortOnly", got)
	}
	// Category guard: Go *g[int, T](d) allows opaque only, not syntax loss.
	if got := classifyPairLoss("*g[int, T](d)", "(opaque)", false, "*(g[int, T](d))", "(ok)", true, goRules); got != lossAllowedShortOnly {
		t.Fatalf("go opaque *g[int, T](d) = %v, want lossAllowedShortOnly", got)
	}
	if got := classifyPairLoss("*g[int, T](d)", "(loss)", false, "*(g[int, T](d))", "(ok)", true, goRules); got != lossUnexpectedShortOnly {
		t.Fatalf("go syntax loss on *g[int, T](d) must not be excused = %v, want lossUnexpectedShortOnly", got)
	}
}

// Supported cast and conversion forms must survive both compact and fully
// parenthesized renderings with identical trees and explicit named part roles.
func TestSupportedConversionsSurviveBothRenderings(t *testing.T) {
	t.Parallel()
	for surface, pairs := range map[string][][2]string{
		"go":  {{"-a.(T)", "-(a.(T))"}},
		"ts":  {{"a as T + b", "(a as T) + b"}, {"a satisfies T + b", "(a satisfies T) + b"}, {"a! + b", "(a!) + b"}, {"a.g<T>(h) + b", "(a.g<T>(h)) + b"}},
		"tsx": {{"a as T + b", "(a as T) + b"}, {"a satisfies T + b", "(a satisfies T) + b"}, {"a! + b", "(a!) + b"}, {"a.g<T>(h) + b", "(a.g<T>(h)) + b"}},
		"rs":  {{"a as T * b", "(a as T) * b"}, {"a as T + b", "(a as T) + b"}},
	} {
		e := surfaces[surface]
		for _, pair := range pairs {
			got, ok := e.read(t, pair[0])
			want, also := e.read(t, pair[1])
			if !ok || !also || got != want {
				t.Errorf("%s %q vs %q: ok=(%v,%v)\n got %s\nwant %s", surface, pair[0], pair[1], ok, also, got, want)
			}
			// Anchor explicit Conversion named roles (value + type, not spec) on cast pairs.
			if strings.Contains(pair[0], " as T") || strings.Contains(pair[0], ".(T)") {
				if !strings.Contains(got, "(conversion ") || !strings.Contains(got, "value=[") || !strings.Contains(got, "type=[") || strings.Contains(got, "spec=[") {
					t.Errorf("%s %q: expected explicit Conversion value+type roles without spec, got %s", surface, pair[0], got)
				}
			}
		}
	}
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
