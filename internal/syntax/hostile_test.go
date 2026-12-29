package syntax

import (
	"fmt"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// pairSources returns minimal seed sources for each supported surface.
func pairSources(t *testing.T) map[string][]string {
	t.Helper()
	_ = os.ReadFile
	_ = filepath.Glob
	_ = regexp.MustCompile
	return map[string][]string{
		"py": {
			"import pytest\ndef test_a(x):\n    with pytest.raises(ValueError) as exc:\n        f(x)\n    assert exc.value\n    assert (x == 1, 'msg')\n    match x:\n        case 1:\n            assert True\n",
		},
		"go": {
			"package p\nimport (\"testing\"; \"github.com/stretchr/testify/assert\")\nfunc TestA(t *testing.T) {\n\ta := assert.New(t)\n\ta.Equal(1, 1)\n\tif x == 1 { t.Fatal(\"bad\") }\n}\n",
		},
		"js": {
			"import assert from 'node:assert';\ntest('a', () => {\n  assert.ok(x ? a : 4);\n  assert.strictEqual(1, 1);\n});\n",
		},
		"ts": {
			"import { expect } from 'vitest';\ntest('a', () => {\n  const v: number = 1;\n  expect(v).toBe(1);\n});\n",
		},
		"tsx": {
			"import { expect } from 'vitest';\ntest('a', () => {\n  const el = <div>hi</div>;\n  expect(el).toBeTruthy();\n});\n",
		},
		"rs": {
			"#[cfg(test)]\nmod tests {\n    #[test]\n    fn a() {\n        assert_eq!(1, 1);\n        assert!(true);\n    }\n}\n",
		},
	}
}

var hostile = []string{"(", ")", "{", "}", "[", "]", "\"", "'", "`", "\\", "$", "#", "@", "?", ":", ";", ",", "<", ">", "/", "/*", "*/", "//", "\n", "\r", "\x00", "\xff",
	"0x", "1e", "'''", "\"\"\"", "${", "#{", "\\{", "..", "r#\"", "R\"(", "%w(", "?\\", "\\u", "<<~X\n", "<<<X\n", "f\"{", "$\"{", "macro_rules! m {", "#define M(", "#[cfg(", "//go:build ", "/** @a */"}

// mutated cuts, removes, inserts and splices parts of a source.
func mutated(rng *rand.Rand, all []string) string {
	s := all[rng.Intn(len(all))]
	for range 1 + rng.Intn(3) {
		if s == "" {
			break
		}
		at := rng.Intn(len(s))
		switch rng.Intn(4) {
		case 0:
			s = s[:at]
		case 1:
			s = s[:at] + s[min(len(s), at+1+rng.Intn(12)):]
		case 2:
			s = s[:at] + hostile[rng.Intn(len(hostile))] + s[at:]
		case 3:
			o := all[rng.Intn(len(all))]
			from := rng.Intn(len(o) + 1)
			s = s[:at] + o[from:min(len(o), from+rng.Intn(40))] + s[at:]
		}
	}
	return s
}

// A scanned file can hold anything, so every source has a tree.
func TestEverySourceHasATree(t *testing.T) {
	t.Parallel()
	sources := pairSources(t)
	for _, s := range language.Surfaces() {
		if mappings[s.Name+".yaml"] == nil {
			continue
		}
		t.Run(s.Name, func(t *testing.T) {
			t.Parallel()
			all := sources[s.Name]
			if len(all) == 0 {
				t.Fatal("no pair has this surface")
			}
			rng := rand.New(rand.NewSource(1))
			failed := map[string]bool{}
			for range 1500 {
				src := mutated(rng, all)
				tree, err := guarded("a"+s.Extensions[0], func() (*Tree, error) {
					return parse("a"+s.Extensions[0], s, []byte(src), fileBudget(ArrayLimit))
				})
				if err == nil && (tree == nil || !tree.Root().Valid()) {
					err = fmt.Errorf("missing tree root")
				}
				if err == nil {
					err = codecPanic(s, src)
				}
				if err != nil && !failed[err.Error()] {
					failed[err.Error()] = true
					t.Errorf("%v in %q", err, src)
				}
			}
		})
	}
}

// An operand can be missing where the grammar mends the source.
func TestMissingOperands(t *testing.T) {
	t.Parallel()
	for surface, sources := range map[string][]string{
		"ts": {"x = a! + ", "x = typeof ", "x = await"},
		"rs": {"fn f() { a .. ; !; }", "fn f() { &mut }"},
	} {
		for _, src := range sources {
			if x := surfaceTree(t, surface, src); !has(x.Root(), func(n Node) bool { return n.Kind() == Loss }) {
				t.Errorf("%s %q shows no loss", surface, src)
			}
		}
	}
}

// opened parses a source without converting it.
func opened(s *language.Surface, src string) (*converter, item, error) {
	m, err := mappings[s.Name+".yaml"]()
	if err != nil {
		return nil, item{}, err
	}
	left := leastWork
	c := &converter{mapping: m, path: "a" + s.Extensions[0], source: []byte(src), budget: &parseBudget{work: left, bytes: ArrayLimit}, parser: ts.NewParser(m.grammar.language)}
	root, err := c.parse(c.source)
	return c, root, err
}

// codecPanic runs each node and attribute codec on what its entry reads,
// without its guard.
func codecPanic(s *language.Surface, src string) error {
	return visitCodecs(s, src, func(name string, l literal) {
		codecs[name].read(l)
	})
}

func visitCodecs(s *language.Surface, src string, visit func(name string, l literal)) error {
	return visitCodecsWithOrigin(s, src, func(_ string, name string, l literal) { visit(name, l) })
}

func visitCodecsWithOrigin(s *language.Surface, src string, visit func(origin, name string, l literal)) error {
	c, root, err := opened(s, src)
	if err != nil {
		return err
	}
	var currentOrigin string
	runCodec := func(name string, it item) (err error) {
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("the codec %s fails: %v", name, p)
			}
		}()
		visit(currentOrigin, name, literal{text: c.text(it), node: it.node, source: c.source})
		return nil
	}
	var checkRule func(it item, r *rule) error
	checkRule = func(it item, r *rule) error {
		if r == nil {
			return nil
		}
		r = c.resolve(it, r)
		if r.Decode != "" {
			if r.finds() == 0 {
				if err := runCodec(r.Decode, it); err != nil {
					return err
				}
			} else {
				for _, x := range c.find(it, r) {
					if err := runCodec(r.Decode, x); err != nil {
						return err
					}
				}
			}
		}
		if r.Every != nil {
			outer := c.item
			for _, x := range c.find(it, r.Every) {
				if x.hole && r.Cases == nil {
					continue
				}
				c.item = &x
				from := it
				if x.node == nil {
					from = x
				}
				one := r
				if r.Cases != nil {
					one = r.Cases[slices.IndexFunc(r.Cases, func(k *rule) bool { return c.holds(from, k.When) })]
				}
				for _, attr := range one.Set {
					if attr.Decode == "" || attr.From == nil {
						continue
					}
					for _, y := range c.find(from, attr.From) {
						if err := runCodec(attr.Decode, y); err != nil {
							c.item = outer
							return err
						}
					}
				}
				for _, sub := range one.Parts {
					if err := checkRule(from, sub); err != nil {
						c.item = outer
						return err
					}
				}
			}
			c.item = outer
			return nil
		}
		for _, attr := range r.Set {
			if attr.Decode == "" || attr.From == nil {
				continue
			}
			for _, x := range c.find(it, attr.From) {
				if err := runCodec(attr.Decode, x); err != nil {
					return err
				}
			}
		}
		for _, sub := range r.Parts {
			if err := checkRule(it, sub); err != nil {
				return err
			}
		}
		for _, sub := range r.Any {
			if err := checkRule(it, sub); err != nil {
				return err
			}
		}
		for _, sub := range r.All {
			if err := checkRule(it, sub); err != nil {
				return err
			}
		}
		return nil
	}
	for n := root.node; n != nil; n = n.after(root.node, true) {
		r := c.kinds[kindName(n)]
		if r == nil || n.depth > maxDepth {
			continue
		}
		currentOrigin = kindName(n)
		if err := checkRule(c.open(n), r); err != nil {
			return err
		}
	}
	return nil
}

func TestCodecPanicReadsNestedListItemAttributes(t *testing.T) {
	t.Parallel()
	s, ok := language.ForPath("x.rs")
	if !ok {
		t.Fatal("missing rs surface")
	}
	counts := map[string]int{}
	if err := visitCodecsWithOrigin(s, "enum E { Var = 1 }", func(origin, name string, l literal) {
		counts[origin+":"+name+":"+l.text]++
	}); err != nil {
		t.Fatal(err)
	}
	if counts["enum_variant:rust_name:Var"] < 1 || counts["identifier:rust_name:Var"] < 1 {
		t.Fatalf("expected nested enum_variant and identifier origins for rust_name on 'Var'; counts=%v", counts)
	}
}

// A codec that gives up says nothing of the values in its holes.
func TestHoleOfALiteralThatIsNotRead(t *testing.T) {
	t.Parallel()
	give := codecs["python_string"]
	for name, read := range map[string]func(literal) ([]piece, bool){
		"early":  func(literal) ([]piece, bool) { return []piece{{}}, false },
		"panics": func(literal) ([]piece, bool) { panic("out of range") },
		"reads": func(l literal) ([]piece, bool) {
			return []piece{{text: "a"}, {node: first(l.node, pythonHole)}}, true
		},
	} {
		i := slices.IndexFunc(language.Surfaces(), func(s *language.Surface) bool { return s.Name == "py" })
		c, root, err := opened(language.Surfaces()[i], `x = f"a{g}"`)
		if err != nil {
			t.Fatal(err)
		}
		give.read = read
		it := c.open(first(root.node, kindRef{"string"}))
		out := keep(c.decode(give, it, &rule{Decode: "python_string"}), c.unread(it, nil))
		count := 0
		var walk func(d *Draft)
		walk = func(d *Draft) {
			if d.Kind == Name && d.Attrs[AttrText] == "g" {
				count++
			}
			for _, children := range d.Parts {
				for _, x := range children {
					walk(x)
				}
			}
		}
		for _, d := range out {
			walk(d)
		}
		if count != 1 {
			t.Errorf("%s: g is in the tree %d times", name, count)
		}
	}
}

func tally(n Node, ask func(Node) bool) int {
	sum := 0
	if ask(n) {
		sum++
	}
	for _, k := range n.Children() {
		sum += tally(k, ask)
	}
	return sum
}

// Each of several things has its own place, not that of the list that holds them.
// What an entry makes from the whole of its node, as both arms of `a ? b : c`,
// has the place of that node.
func TestSiblingsHaveTheirOwnPlace(t *testing.T) {
	t.Parallel()
	sources := pairSources(t)
	sharedParentSpan := func(kind Kind, part Part) bool {
		return (kind == Branch && part == PartArms) ||
			(kind == OperatorNode && part == PartOperands) ||
			(kind == Template && part == PartParts)
	}
	for surface, tc := range map[string]struct {
		src    string
		params []string
	}{
		"go":  {"package a\nfunc run(a, b int, c ...string) {}\n", []string{"a", "b", "c ...string"}},
		"js":  {"function run(a, b = a()) { let c = 1, d = 2 }", []string{"a", "b = a()"}},
		"py":  {"def run(a, b=a()): pass", []string{"a", "b=a()"}},
		"rs":  {"fn run(a: i32, b: i32) { let f = |a, b| a; }", []string{"a: i32", "b: i32"}},
		"ts":  {"function run(a: number, b = a()) { let c = 1, d = 2 }", []string{"a: number", "b = a()"}},
		"tsx": {"function run(a: number, b = a()) { let c = 1, d = 2 }", []string{"a: number", "b = a()"}},
	} {
		t.Run(surface, func(t *testing.T) {
			t.Parallel()
			root := surfaceTree(t, surface, tc.src).Root()
			var gotParams []string
			has(root, func(n Node) bool {
				if n.Kind() == Function && len(n.All(PartParameters)) > 0 {
					for _, p := range n.All(PartParameters) {
						gotParams = append(gotParams, tc.src[p.Span().Start:p.Span().End])
					}
					return true
				}
				return false
			})
			if !slices.Equal(gotParams, tc.params) {
				t.Errorf("parameters = %q, want %q", gotParams, tc.params)
			}
			told := map[string]bool{}
			for _, src := range append([]string{tc.src}, sources[surface]...) {
				has(surfaceTree(t, surface, src).Root(), func(n Node) bool {
					for _, p := range n.Parts() {
						for i, x := range n.All(p) {
							for _, y := range n.All(p)[:i] {
								shape := fmt.Sprintf("%s: %s and %s in %s of %s", surface, y.Kind(), x.Kind(), p, n.Kind())
								if (sharedParentSpan(n.Kind(), p) && (x.Span() == n.Span() || y.Span() == n.Span())) || told[shape] {
									continue
								}
								if x.Span().Start < y.Span().End && y.Span().Start < x.Span().End {
									told[shape] = true
									t.Errorf("%s overlap: %q and %q", shape, src[y.Span().Start:y.Span().End], src[x.Span().Start:x.Span().End])
								}
							}
						}
					}
					return false
				})
			}
		})
	}
}

// What another node states is not unread beside it.
func TestStatedOnceIsNotUnread(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		surface, src string
		opaque       int
	}{
		{"py", "x = '(\\S*)'", 0},
	} {
		root := surfaceTree(t, c.surface, c.src).Root()
		if n := tally(root, func(n Node) bool { return n.Kind() == Opaque || n.Kind() == Loss }); n != c.opaque {
			t.Errorf("%q has %d opaque nodes, not %d", c.src, n, c.opaque)
		}
		if has(root, func(n Node) bool { return n.Kind() == Literal && !n.Has(IsComplete) }) {
			t.Errorf("%q has a text that is not complete", c.src)
		}
	}
}

func surfaceTree(t *testing.T, surface, src string) *Tree {
	t.Helper()
	i := slices.IndexFunc(language.Surfaces(), func(s *language.Surface) bool { return s.Name == surface })
	s := language.Surfaces()[i]
	x, err := Parse("a"+s.Extensions[0], s, []byte(src))
	if err != nil {
		t.Fatalf("%s %q: %v", surface, src, err)
	}
	return x
}

// has reports whether the tree has a node for which ask holds.
func has(n Node, ask func(Node) bool) bool {
	return ask(n) || slices.ContainsFunc(n.Children(), func(c Node) bool { return has(c, ask) })
}

func TestLiteralsThatEndTooSoon(t *testing.T) {
	t.Parallel()
	complete := func(n Node) bool { return n.Kind() == Literal && n.Has(IsComplete) }
	for _, c := range []struct{ surface, whole, cut string }{
		{"rs", "const C: char = 'a';", "const C: char = b'"},
	} {
		if !has(surfaceTree(t, c.surface, c.whole).Root(), complete) {
			t.Errorf("%s %q has no complete literal", c.surface, c.whole)
		}
		if has(surfaceTree(t, c.surface, c.cut).Root(), complete) {
			t.Errorf("%s %q has a complete literal", c.surface, c.cut)
		}
	}
}

func TestPanicIsTheErrorOfItsFile(t *testing.T) {
	t.Parallel()
	x, err := guarded("dir/a.go", func() (*Tree, error) { panic("out of range") })
	if x != nil || err == nil || !strings.HasPrefix(err.Error(), "dir/a.go: ") || !strings.Contains(err.Error(), "out of range") {
		t.Errorf("got %v, %v", x, err)
	}
	want := &Tree{}
	if x, err := guarded("a.go", func() (*Tree, error) { return want, nil }); x != want || err != nil {
		t.Errorf("got %v, %v for a file that is read", x, err)
	}
}

// A child that the codec does not know can change the value.
func TestUnknownChildOfALiteral(t *testing.T) {
	t.Parallel()
	c := codecs["go_string"]
	child := func(name string, named bool) kid { return kid{node: &node{symbol: &symbol{name, name, named}}} }
	if !c.knowsAll([]kid{child("'\"'", false), child("escape_sequence", true)}) {
		t.Error("a child that is listed is unknown")
	}
	if c.knowsAll([]kid{child("escape_sequence", true), child("interpolation", true)}) {
		t.Error("a child that is not listed is known")
	}
}

func TestNamesInCodeAreOfTheGrammar(t *testing.T) {
	t.Parallel()
	m, err := mappings["go.yaml"]()
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		names codeNames
		ok    bool
	}{
		"right":         {codeNames{[]string{"block", "'{'"}, []string{"name"}}, true},
		"unknown kind":  {codeNames{kinds: []string{"blocks"}}, false},
		"unknown token": {codeNames{kinds: []string{"'@'"}}, false},
		"unknown field": {codeNames{fields: []string{"names"}}, false},
	} {
		if err := (&checker{mapping: m, doc: &docload.Node{}}).named(&c.names); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// surveyed runs every rule of a mapping through a teller.
func surveyed(t *testing.T, name string) (*mapping, *teller) {
	m, err := mappings[name]()
	if err != nil {
		t.Fatal(err)
	}
	f, _, err := openMapping(name, readMapping)
	if err != nil {
		t.Fatal(err)
	}
	a := newTeller(m, nodeTypes(t, f.Grammar))
	for _, kind := range sortedKeys(m.kinds) {
		a.read(m.kinds[kind], []string{kind})
	}
	return m, a
}

// children returns the named children of a kind that the grammar allows, with the
// field of each.
func (a *teller) children(kind string) map[string]string {
	n, out := a.types[kind], map[string]string{}
	for _, k := range kindsOf(a.types, n.Children.Types) {
		out[k] = ""
	}
	for f, slot := range n.Fields {
		for _, k := range kindsOf(a.types, slot.Types) {
			out[k] = f
		}
	}
	maps.DeleteFunc(out, func(k, _ string) bool { return strings.HasPrefix(k, "'") })
	return out
}

// A node that means nothing holds nothing, or the mapping says why that means
// nothing too. Another rule may also look into it.
func TestContentIsDroppedForAReason(t *testing.T) {
	t.Parallel()
	for name := range mappings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, a := surveyed(t, name)
			var check func(kind string, r *rule)
			check = func(kind string, r *rule) {
				if r.Transparent != "none" {
					for _, x := range r.Cases {
						if r.Every == nil {
							check(kind, x)
						}
					}
					return
				}
				ignored := r.plan.ignored
				for k, field := range a.children(kind) {
					e := m.kinds[k]
					if !ignored["any"] && !ignored[k] && !ignored[field] && !a.looked[kind][k] && !a.looked[kind][field] && (e == nil || e.Transparent != "none") && kind != "heredoc_body" { // the codec of its start reads it
						t.Errorf("%s drops %s without a reason", kind, k)
					}
				}
			}
			for _, kind := range sortedKeys(m.kinds) {
				check(kind, m.kinds[kind])
			}
		})
	}
}

// A new version of a grammar can put something new into a literal.
func TestCodecsKnowWhatGrammarsAllow(t *testing.T) {
	t.Parallel()
	unknown := map[string]string{
		"js_string of string: html_character_reference":         "only an attribute of JSX has one",
		"js_template of template_string: template_substitution": "a case above reads a text with a hole",
	}
	used := map[string]bool{}
	for name := range mappings {
		_, a := surveyed(t, name)
		for codec, kinds := range a.decoded {
			for kind := range kinds {
				for k := range a.children(kind) {
					if c := codecs[codec]; c.knows == holes || slices.Contains(strings.Fields(c.knows), k) {
						continue
					}
					x := fmt.Sprintf("%s of %s: %s", codec, kind, k)
					if used[x] = true; unknown[x] == "" {
						t.Errorf("%s: unknown child in %s", name, x)
					}
				}
			}
		}
	}
	for x := range unknown {
		if !used[x] {
			t.Errorf("no grammar has %s", x)
		}
	}
}
