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

type lossSummary struct {
	opaqueSpans []Span
	lossSpans   []Span
}

func (s lossSummary) hasOpaque() bool { return len(s.opaqueSpans) > 0 }
func (s lossSummary) hasLoss() bool   { return len(s.lossSpans) > 0 }
func (s lossSummary) ok() bool        { return !s.hasOpaque() && !s.hasLoss() }

func summarizeLoss(n Node, base int) lossSummary {
	var out lossSummary
	var walk func(Node)
	walk = func(cur Node) {
		sp := cur.Span()
		rel := Span{Start: sp.Start - base, End: sp.End - base}
		switch cur.Kind() {
		case Opaque:
			out.opaqueSpans = append(out.opaqueSpans, rel)
		case Loss:
			out.lossSpans = append(out.lossSpans, rel)
		}
		for _, ch := range cur.Children() {
			walk(ch)
		}
	}
	walk(n)
	return out
}

type lossRule struct {
	pattern string
	kind    lossKind
}

func (r lossRule) matches(src string, summary lossSummary) bool {
	matches := regexp.MustCompile(r.pattern).FindAllStringIndex(src, -1)
	if len(matches) == 0 {
		return false
	}
	switch r.kind {
	case lossOpaqueOnly:
		if !summary.hasOpaque() || summary.hasLoss() {
			return false
		}
	case lossSyntaxOnly:
		if !summary.hasLoss() || summary.hasOpaque() {
			return false
		}
	default:
		if summary.ok() {
			return false
		}
	}
	all := append(append([]Span(nil), summary.opaqueSpans...), summary.lossSpans...)
	for _, sp := range all {
		inside := false
		for _, m := range matches {
			if sp.Start >= m[0] && sp.End <= m[1] {
				inside = true
				break
			}
		}
		if !inside {
			return false
		}
	}
	return true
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
// documented side-specific loss rules using typed AST loss classes so a
// passing rendering can never excuse an unrelated loss on the other side.
func classifyPairLoss(short string, shortLoss lossSummary, full string, fullLoss lossSummary, rules []lossRule) lossOutcome {
	shortOK, fullOK := shortLoss.ok(), fullLoss.ok()
	if shortOK && fullOK {
		return lossNone
	}
	sideAllowed := func(src string, summary lossSummary) bool {
		for _, r := range rules {
			if r.matches(src, summary) {
				return true
			}
		}
		return false
	}
	switch {
	case !shortOK && !fullOK:
		if sideAllowed(short, shortLoss) && sideAllowed(full, fullLoss) {
			return lossAllowedBoth
		}
		return lossUnexpectedBoth
	case !shortOK:
		if sideAllowed(short, shortLoss) {
			return lossAllowedShortOnly
		}
		return lossUnexpectedShortOnly
	default:
		if sideAllowed(full, fullLoss) {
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
		allowLoss: []lossRule{{pattern: `\*+g\[int, T\]\(d\)`, kind: lossOpaqueOnly}}, // go.yaml marks *g[A, B](x) opaque (parsed as conversion)
	},
	// ECMAScript, 13.4 to 13.14. ?? does not mix with || and &&, and ** takes no
	// prefix operator on its left.
	"js": {path: "x.js", before: "async function f() { x = ", after: "; }", atoms: []string{"a", "b.c", "f(d)", "1"}, forms: webForms, means: `\+\+|--`},
	// TypeScript handbook, Type Assertions, for as and satisfies: like <.
	"ts": {
		path: "x.ts", before: "async function f() { x = ", after: "; }",
		atoms:     []string{"a", "b.c", "f(d)", "1", "g<T>(d)"},
		forms:     slices.Concat(webForms, unary(8, 8, "· as T", "· satisfies T"), unary(14, 14, "·!", "·.g<T>(h)")),
		means:     `\+\+|--| <[^<>()&|=]*> ?\(|(^|[^.])g<T>\(d\)|! =|(as|satisfies) T [&|<]`,
		allowLoss: []lossRule{{pattern: `< \(-1\)`, kind: lossEither}}, // tree-sitter-typescript parses < (-1) === as ambiguous generic
	},
	"tsx": {
		path: "x.tsx", before: "async function f() { x = ", after: "; }",
		atoms:     []string{"a", "b.c", "f(d)", "1", "g<T>(d)"},
		forms:     slices.Concat(webForms, unary(8, 8, "· as T", "· satisfies T"), unary(14, 14, "·!", "·.g<T>(h)")),
		means:     `\+\+|--| <[^<>()&|=]*> ?\(|(^|[^.])g<T>\(d\)|! =|(as|satisfies) T [&|<]`,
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
			{pattern: `await (?:\((?:[^()\n]|\([^()\n]*\))*\)|[^\s()+\-*/%&|^<>=!,]+(?:\([^()\n]*\))?) \*\* [~\-+]*[^\s()+\-*/%&|^<>=!,]+(?:\([^()\n]*\))?`, kind: lossEither}, // tree-sitter-python grammar limit on await ** (including unparenthesized calls and RHS)
			{pattern: `^1 \^ \(f\(d\) < g\[T\]\(d\)\) & ~g\[T\]\(d\)$`, kind: lossEither},                                                                                      // tree-sitter-python grammar limit on ~ after &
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
			{pattern: `(?:b\.c / 1|<T as D>::e\(a\)|g::<T>\(d\)|f\(d\)|[a-z0-9.]+) \.\. <T as D>::e\(a\)`, kind: lossEither},
			{pattern: `\.\. &mut \S+`, kind: lossEither},
		},
	},
}

var webForms = slices.Concat(
	choice(1, "· ? · : ·", 2, 0, 1), left(2, "||"), left(3, "&&"), left(4, "|"), left(5, "^"), left(6, "&"), left(7, "==, !=, ===, !=="),
	left(8, "<, <=, >, >=, in, instanceof"), left(9, "<<, >>, >>>"), left(10, "+, -"), left(11, "*, /, %"), infixes(12, "**", 14, 12), infixes(2, "??", 4, 4),
	unary(13, 13, "!·", "-·", "+·", "~·", "typeof ·", "void ·", "await ·"), unary(14, 14, "·.m", "·?.m", "·.g(h)", "·[i]", "·`h`"),
)

// equalAST compares two parsed nodes structurally by Kind, IsErased, selected
// Attrs, and every named Part slot from Kind.Parts(), without relying on
// rendered strings.
func equalAST(a, b Node) bool {
	if a.Kind() != b.Kind() || a.Has(IsErased) != b.Has(IsErased) {
		return false
	}
	for _, attr := range []Attr{AttrReason, AttrForm, AttrOps, AttrOp, AttrText, AttrValue, AttrName} {
		if a.Attr(attr) != b.Attr(attr) {
			return false
		}
	}
	for _, part := range a.Kind().Parts() {
		ac, bc := a.All(part), b.All(part)
		if len(ac) != len(bc) {
			return false
		}
		for i := range ac {
			if !equalAST(ac[i], bc[i]) {
				return false
			}
		}
	}
	return true
}

// grouped formats a tree for failure diagnostics only.
func grouped(n Node) string {
	parts := []string{string(n.Kind())}
	if n.Has(IsErased) {
		parts = append(parts, "erased")
	}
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

func (e *expressions) read(t *testing.T, source string) (root Node, loss lossSummary) {
	t.Helper()
	surface, _ := language.ForPath(e.path)
	x, err := Parse(e.path, surface, []byte(e.before+source+e.after))
	if err != nil {
		t.Fatal(err)
	}
	root = x.Root()
	loss = summarizeLoss(root, len(e.before))
	if !loss.ok() {
		return root, loss
	}
	places(t, x, root)
	return root, loss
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
		got, shortLoss := e.read(t, short)
		want, fullLoss := e.read(t, full)
		if outcome := classifyPairLoss(short, shortLoss, full, fullLoss, e.allowLoss); outcome != lossNone {
			switch outcome {
			case lossAllowedBoth:
				allowedBoth[x.form]++
			case lossAllowedShortOnly, lossAllowedFullOnly:
				allowedOne[x.form]++
			case lossUnexpectedShortOnly, lossUnexpectedFullOnly:
				if unexpectedOne[x.form]++; unexpectedOne[x.form] <= 2 {
					t.Errorf("unexpected one-sided loss for %s: %s (ok=%v) | %s (ok=%v)", x.form, short, shortLoss.ok(), full, fullLoss.ok())
				}
			case lossUnexpectedBoth:
				if unexpectedBoth[x.form]++; unexpectedBoth[x.form] <= 2 {
					t.Errorf("unexpected paired loss for %s: %s | %s", x.form, short, full)
				}
			}
			continue
		}
		seen[x.form]++
		if parsed++; equalAST(got, want) {
			continue
		}
		if differ[x.form]++; differ[x.form] <= 2 {
			t.Errorf("%s\nmeans %s\n got %s\nwant %s", short, full, grouped(got), grouped(want))
		}
	}
	if parsed < 2000 {
		t.Errorf("only %d expressions parse", parsed)
	}
	for _, f := range e.forms {
		if seen[f.form] == 0 {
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

	okLoss := lossSummary{}
	syntaxAt := func(start, end int) lossSummary {
		return lossSummary{lossSpans: []Span{{Start: start, End: end}}}
	}
	opaqueAt := func(start, end int) lossSummary {
		return lossSummary{opaqueSpans: []Span{{Start: start, End: end}}}
	}

	// Full-only allowed loss: full matches < (-1) while short succeeds.
	if got := classifyPairLoss("a < -1", okLoss, "a < (-1)", syntaxAt(2, 8), tsRules); got != lossAllowedFullOnly {
		t.Fatalf("full-only allowed TS loss = %v, want lossAllowedFullOnly", got)
	}
	// Asymmetric direction guard: short failing when only full matches < (-1) must NOT be excused.
	if got := classifyPairLoss("a < -1", syntaxAt(2, 6), "a < (-1)", okLoss, tsRules); got != lossUnexpectedShortOnly {
		t.Fatalf("short-only TS loss excused by full = %v, want lossUnexpectedShortOnly", got)
	}
	// Unrelated paired loss stays unexpected even after allowed ones.
	if got := classifyPairLoss("a < -a", syntaxAt(2, 6), "a < (-a)", syntaxAt(2, 8), tsRules); got != lossUnexpectedBoth {
		t.Fatalf("unqualified paired loss = %v, want lossUnexpectedBoth", got)
	}
	// Python await ** allowed only for direct await/power, not broad await ... + ... **.
	if got := classifyPairLoss("await a ** a", opaqueAt(0, 10), "(await a) ** a", okLoss, pyRules); got != lossAllowedShortOnly {
		t.Fatalf("direct py await ** short loss = %v, want lossAllowedShortOnly", got)
	}
	// Unparenthesized call operand before ** matches the same grammar limit.
	if got := classifyPairLoss("await f(d) ** a", opaqueAt(0, 13), "(await f(d)) ** a", okLoss, pyRules); got != lossAllowedShortOnly {
		t.Fatalf("py await f(d) ** short loss = %v, want lossAllowedShortOnly", got)
	}
	if got := classifyPairLoss("await g[T](d) ** a", opaqueAt(0, 16), "(await g[T](d)) ** a", okLoss, pyRules); got != lossAllowedShortOnly {
		t.Fatalf("py await g[T](d) ** short loss = %v, want lossAllowedShortOnly", got)
	}
	// Loss outside the matched await ** operand (on `+ c`), or spanning the whole expression, must not be excused.
	outsideLoss := lossSummary{opaqueSpans: []Span{{Start: 0, End: 12}, {Start: 15, End: 16}}}
	if got := classifyPairLoss("await a ** b + c", outsideLoss, "(await a) ** b + c", okLoss, pyRules); got != lossUnexpectedShortOnly {
		t.Fatalf("loss outside await ** region must not be excused = %v, want lossUnexpectedShortOnly", got)
	}
	if got := classifyPairLoss("await a ** b + c", opaqueAt(0, 16), "(await a) ** b + c", okLoss, pyRules); got != lossUnexpectedShortOnly {
		t.Fatalf("loss spanning whole await ** + c must not be excused = %v, want lossUnexpectedShortOnly", got)
	}
	if got := classifyPairLoss("await a + a ** a", opaqueAt(0, 14), "(await a) + (a ** a)", okLoss, pyRules); got != lossUnexpectedShortOnly {
		t.Fatalf("broad py await + ** must not be excused = %v, want lossUnexpectedShortOnly", got)
	}
	if got := classifyPairLoss("await a and b ** a", opaqueAt(0, 16), "(await a) and (b ** a)", okLoss, pyRules); got != lossUnexpectedShortOnly {
		t.Fatalf("keyword-operator py await and ** must not be excused = %v, want lossUnexpectedShortOnly", got)
	}
	if got := classifyPairLoss("await a ** a", opaqueAt(0, 10), "(await a) ** a", opaqueAt(0, 12), pyRules); got != lossUnexpectedBoth {
		t.Fatalf("both-fail with only short qualifying must not be excused = %v, want lossUnexpectedBoth", got)
	}
	// Category guard: Go *g[int, T](d) allows opaque only, not syntax loss or mixed loss.
	if got := classifyPairLoss("*g[int, T](d)", opaqueAt(0, 13), "*(g[int, T](d))", okLoss, goRules); got != lossAllowedShortOnly {
		t.Fatalf("go opaque *g[int, T](d) = %v, want lossAllowedShortOnly", got)
	}
	if got := classifyPairLoss("*g[int, T](d)", syntaxAt(0, 13), "*(g[int, T](d))", okLoss, goRules); got != lossUnexpectedShortOnly {
		t.Fatalf("go syntax loss on *g[int, T](d) must not be excused = %v, want lossUnexpectedShortOnly", got)
	}
	if got := classifyPairLoss("*g[int, T](d)", lossSummary{opaqueSpans: []Span{{Start: 0, End: 13}}, lossSpans: []Span{{Start: 0, End: 13}}}, "*(g[int, T](d))", okLoss, goRules); got != lossUnexpectedShortOnly {
		t.Fatalf("go mixed opaque+syntax loss on *g[int, T](d) must not be excused = %v, want lossUnexpectedShortOnly", got)
	}
}

func collectKind(root Node, kind Kind) []Node {
	var out []Node
	var walk func(Node)
	walk = func(n Node) {
		if n.Kind() == kind {
			out = append(out, n)
		}
		for _, ch := range n.Children() {
			walk(ch)
		}
	}
	walk(root)
	return out
}

// Supported cast, non-null, and generic call wrapper forms must survive both
// compact and fully parenthesized renderings with identical ASTs, explicit
// IsErased flags, and verified child Part slots on each rendering independently.
func TestSupportedConversionsSurviveBothRenderings(t *testing.T) {
	t.Parallel()
	type wrapperFixture struct {
		short       string
		full        string
		wantConv    bool
		wantForm    string
		wantErased  bool
		wantTypes   int
		wantGeneric bool
	}
	for surface, cases := range map[string][]wrapperFixture{
		"go": {
			{short: "-a.(T)", full: "-(a.(T))", wantConv: true, wantForm: "checked", wantErased: false, wantTypes: 1},
		},
		"ts": {
			{short: "a as T + b", full: "(a as T) + b", wantConv: true, wantForm: "cast", wantErased: true, wantTypes: 1},
			{short: "a satisfies T + b", full: "(a satisfies T) + b", wantConv: true, wantForm: "cast", wantErased: true, wantTypes: 1},
			{short: "a! + b", full: "(a!) + b", wantConv: true, wantForm: "present", wantErased: true, wantTypes: 0},
			{short: "a.g<T>(h) + b", full: "(a.g<T>(h)) + b", wantGeneric: true},
		},
		"tsx": {
			{short: "a as T + b", full: "(a as T) + b", wantConv: true, wantForm: "cast", wantErased: true, wantTypes: 1},
			{short: "a satisfies T + b", full: "(a satisfies T) + b", wantConv: true, wantForm: "cast", wantErased: true, wantTypes: 1},
			{short: "a! + b", full: "(a!) + b", wantConv: true, wantForm: "present", wantErased: true, wantTypes: 0},
			{short: "a.g<T>(h) + b", full: "(a.g<T>(h)) + b", wantGeneric: true},
		},
		"rs": {
			{short: "a as T * b", full: "(a as T) * b", wantConv: true, wantForm: "cast", wantErased: false, wantTypes: 1},
			{short: "a as T + b", full: "(a as T) + b", wantConv: true, wantForm: "cast", wantErased: false, wantTypes: 1},
		},
	} {
		e := surfaces[surface]
		for _, tc := range cases {
			got, shortLoss := e.read(t, tc.short)
			want, fullLoss := e.read(t, tc.full)
			if !shortLoss.ok() || !fullLoss.ok() || !equalAST(got, want) {
				t.Errorf("%s %q vs %q: ok=(%v,%v)\n got %s\nwant %s", surface, tc.short, tc.full, shortLoss.ok(), fullLoss.ok(), grouped(got), grouped(want))
				continue
			}
			for _, side := range []struct {
				label string
				root  Node
			}{{"short", got}, {"full", want}} {
				convs := collectKind(side.root, Conversion)
				if tc.wantConv {
					if len(convs) != 1 {
						t.Errorf("%s %s %q: expected 1 Conversion node, got %d (%s)", surface, side.label, tc.short, len(convs), grouped(side.root))
						continue
					}
					conv := convs[0]
					if conv.Attr(AttrForm) != tc.wantForm || conv.Has(IsErased) != tc.wantErased {
						t.Errorf("%s %s %q: Conversion form=%q erased=%v, want form=%q erased=%v",
							surface, side.label, tc.short, conv.Attr(AttrForm), conv.Has(IsErased), tc.wantForm, tc.wantErased)
					}
					vals := conv.All(PartValue)
					if len(vals) != 1 || vals[0].Kind() != Name || vals[0].Name() != "a" {
						t.Errorf("%s %s %q: Conversion PartValue = %s, want single Name(a)", surface, side.label, tc.short, grouped(conv))
					}
					if types := conv.All(PartType); len(types) != tc.wantTypes || len(conv.All(PartSpec)) != 0 {
						t.Errorf("%s %s %q: Conversion roles = (type=%d spec=%d), want (%d, 0)",
							surface, side.label, tc.short, len(conv.All(PartType)), len(conv.All(PartSpec)), tc.wantTypes)
					}
				} else if len(convs) != 0 {
					t.Errorf("%s %s %q: expected 0 Conversion nodes, got %d (%s)", surface, side.label, tc.short, len(convs), grouped(side.root))
				}
				if tc.wantGeneric {
					calls := collectKind(side.root, Call)
					if len(calls) != 1 {
						t.Errorf("%s %s %q: expected 1 Call node, got %d (%s)", surface, side.label, tc.short, len(calls), grouped(side.root))
						continue
					}
					call := calls[0]
					callees := call.All(PartCallee)
					if len(callees) != 1 || callees[0].Kind() != Member ||
						len(callees[0].All(PartObject)) != 1 || callees[0].All(PartObject)[0].Name() != "a" ||
						len(callees[0].All(PartName)) != 1 || callees[0].All(PartName)[0].Name() != "g" {
						t.Errorf("%s %s %q: generic Call callee = %s, want Member(a, g)", surface, side.label, tc.short, grouped(call))
					}
					targs := call.All(PartTypeArguments)
					args := call.All(PartArguments)
					if len(targs) != 1 || len(targs[0].All(PartName)) != 1 || targs[0].All(PartName)[0].Name() != "T" ||
						len(args) != 1 || len(args[0].All(PartValue)) != 1 || args[0].All(PartValue)[0].Name() != "h" {
						t.Errorf("%s %s %q: generic Call type_args/args = %s, want type_args=[T] args=[h]",
							surface, side.label, tc.short, grouped(call))
					}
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

func TestOpenRangeSignWithComment(t *testing.T) {
	t.Parallel()
	s, ok := language.ForPath("x.rs")
	if !ok {
		t.Fatal("missing rs surface")
	}
	for name, tc := range map[string]struct {
		src      string
		wantSpan string
		wantLine int
	}{
		"block comment":                   {"fn f() { let _ = a..- /* comment */ b; }", "- /* comment */ b", 1},
		"nested block comment":            {"fn f() { let _ = a..- /* outer /* inner */ still */ b; }", "- /* outer /* inner */ still */ b", 1},
		"nested block comment with paren": {"fn f() { let _ = a..- /* outer /* (inner) */ )still */ b; }", "- /* outer /* (inner) */ )still */ b", 1},
		"line comment":                    {"fn f() { let _ = a..- // comment\nb; }", "- // comment\nb", 1},
		"parens":                          {"fn f() { let _ = a..- /* comment */ (b); }", "- /* comment */ (b)", 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// First verify the raw grammar produces binary_expression(range_expression, '-', comment, operand).
			_, rawRoot, err := opened(s, tc.src)
			if err != nil {
				t.Fatalf("opened: %v", err)
			}
			var sawShape bool
			var findRaw func(*node)
			findRaw = func(n *node) {
				if kindName(n) == "binary_expression" && len(n.kids) >= 3 && kindName(n.kids[0].node) == "range_expression" {
					sawShape = true
				}
				for _, k := range n.kids {
					findRaw(k.node)
				}
			}
			findRaw(rawRoot.node)
			if !sawShape {
				t.Fatalf("raw grammar did not produce binary_expression(range_expression, ...)")
			}

			tree, err := Parse("x.rs", s, []byte(tc.src))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			ops := collectKind(tree.Root(), OperatorNode)
			if len(ops) != 1 || ops[0].Attr(AttrOps) != string(OpNeg) {
				t.Fatalf("got %d operator nodes (%v), want 1 neg", len(ops), ops)
			}
			sp := ops[0].Span()
			if got := tc.src[sp.Start:sp.End]; got != tc.wantSpan || sp.Line != tc.wantLine {
				t.Errorf("neg span = %q (line %d), want %q (line %d)", got, sp.Line, tc.wantSpan, tc.wantLine)
			}
		})
	}
}

func TestBlockCommentNestingInGrouping(t *testing.T) {
	t.Parallel()
	rs, ok := language.ForPath("x.rs")
	if !ok {
		t.Fatal("missing rs surface")
	}
	tsSurf, ok := language.ForPath("x.ts")
	if !ok {
		t.Fatal("missing ts surface")
	}

	// Rust nests block comments, so ')' between the inner and outer '*/' is
	// still hidden inside the outer comment (whereas non-nested rules would
	// close at the first '*/' and expose ')').
	rsTree, err := Parse("x.rs", rs, []byte("fn f() { let _ = !a /* /* */ ) */ .b; }"))
	if err != nil {
		t.Fatalf("Parse rs: %v", err)
	}
	rsOps := collectKind(rsTree.Root(), OperatorNode)
	if len(rsOps) != 1 || rsOps[0].Attr(AttrOps) != string(OpNot) {
		t.Fatalf("rs: got %d operator nodes, want 1 not", len(rsOps))
	}
	if opnd := rsOps[0].One(PartOperands); !opnd.Valid() || opnd.Kind() != Member {
		t.Fatalf("rs: operand of '!' = %v, want Member (nested comment hid ')')", opnd.Kind())
	}

	// TypeScript does not nest block comments, so '/* /* */' closes at the first '*/'
	// and the following ')' closes '(!a)' before '.b'.
	tsTree, err := Parse("x.ts", tsSurf, []byte("const x = (!a /* /* */ ).b;\n"))
	if err != nil {
		t.Fatalf("Parse ts: %v", err)
	}
	tsMembers := collectKind(tsTree.Root(), Member)
	if len(tsMembers) != 1 {
		t.Fatalf("ts: got %d member nodes, want 1", len(tsMembers))
	}
	if obj := tsMembers[0].One(PartObject); !obj.Valid() || obj.Kind() != OperatorNode {
		t.Fatalf("ts: object of '.b' = %v, want OperatorNode ('/* /* */' closed before ')')", obj.Kind())
	}
}
