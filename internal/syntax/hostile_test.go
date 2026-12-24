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

	ts "github.com/tree-sitter/go-tree-sitter"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// pairSources returns the sources of the conformance pairs by surface.
func pairSources(t *testing.T) map[string][]string {
	t.Helper()
	files, err := filepath.Glob("../graph/conformance/pairs/*.txt")
	if err != nil || len(files) == 0 {
		t.Fatal("no pairs", err)
	}
	section := regexp.MustCompile(`(?m)^-- ([a-z]+)/\S+ --\n`)
	out := map[string][]string{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		at := section.FindAllSubmatchIndex(data, -1)
		for i, m := range at {
			end := len(data)
			if i+1 < len(at) {
				end = at[i+1][0]
			}
			surface := string(data[m[2]:m[3]])
			out[surface] = append(out[surface], string(data[m[1]:end]))
		}
	}
	return out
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
				_, err := guarded("a"+s.Extensions[0], func() (*Tree, error) { return parse("a"+s.Extensions[0], s, []byte(src)) })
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
		"kt":  {"val x = a to", "val x = a to b +", "val x = a to (", "val x = !(a to )"},
		"ts":  {"x = a! + ", "x = typeof ", "x = await"},
		"rs":  {"fn f() { a .. ; !; }", "fn f() { &mut }"},
		"cs":  {"class A { int x = a is ; }"},
		"cpp": {"int x = a < ;"},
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
	c := &converter{mapping: m, path: "a" + s.Extensions[0], source: []byte(src), left: &left, parser: ts.NewParser()}
	if err := c.parser.SetLanguage(m.grammar.language); err != nil {
		return nil, item{}, err
	}
	root, err := c.parse(c.source)
	return c, root, err
}

// codecPanic runs each codec on what its entry reads, without its guard.
func codecPanic(s *language.Surface, src string) error {
	c, root, err := opened(s, src)
	if err != nil {
		return err
	}
	defer c.parser.Close()
	for n := root.node; n != nil; n = n.after(root.node, true) {
		r := c.kinds[kindName(n)]
		if r == nil || n.depth > maxDepth {
			continue
		}
		if r = c.resolve(c.open(n), r); r.Decode == "" || r.finds() > 0 {
			continue
		}
		if err := func() (err error) {
			defer func() {
				if p := recover(); p != nil {
					err = fmt.Errorf("the codec %s fails: %v", r.Decode, p)
				}
			}()
			codecs[r.Decode].read(literal{text: c.text(item{node: n}), node: n, source: c.source})
			return nil
		}(); err != nil {
			return err
		}
	}
	return nil
}

// A codec that gives up says nothing of the values in its holes.
func TestHoleOfALiteralThatIsNotRead(t *testing.T) {
	t.Parallel()
	give := codec{form: "text", knows: "string_content interpolation"}
	for name, read := range map[string]func(literal) ([]piece, bool){
		"early":  func(literal) ([]piece, bool) { return []piece{{}}, false },
		"panics": func(literal) ([]piece, bool) { panic("out of range") },
		"reads": func(l literal) ([]piece, bool) {
			return []piece{{text: "a"}, {node: first(l.node, rubyHole)}}, true
		},
	} {
		i := slices.IndexFunc(language.Surfaces(), func(s *language.Surface) bool { return s.Name == "rb" })
		c, root, err := opened(language.Surfaces()[i], `x = "a#{g}"`)
		if err != nil {
			t.Fatal(err)
		}
		defer c.parser.Close()
		give.read = read
		it := c.open(first(root.node, kindRef{"string"}))
		out := keep(c.decode(give, it, &rule{Decode: "ruby_string"}), c.unread(it, nil))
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

// The holes of a heredoc lie below its own children.
func TestHoleOfAHeredocWithABadEscape(t *testing.T) {
	t.Parallel()
	for surface, src := range map[string]string{
		"php": "<?php $x = <<<A\n\\u{110000} {$o->gone()} b\nA;\n",
		"rb":  "x = <<A\n\\cx #{gone} b\nA\n",
	} {
		root := surfaceTree(t, surface, src).Root()
		if n := tally(root, func(n Node) bool { return n.Kind() == Name && n.Name() == "gone" }); n != 1 {
			t.Errorf("%s: gone is in the tree %d times", surface, n)
		}
		if has(root, func(n Node) bool { return (n.Kind() == Literal || n.Kind() == Template) && n.Has(IsComplete) }) {
			t.Errorf("%s: a text with a bad escape is complete", surface)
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
	for surface, src := range map[string]string{
		"cpp":  "void run(int a, int b = a()) { int c = 1, d = 2; }",
		"cs":   "class A { void Run(int a, int b = 1) { int c = 1, d = 2; } }",
		"go":   "package a\nfunc run(a, b int, c ...string) {}\n",
		"java": "class A { void run(int a, int b) { int c = 1, d = 2; } }",
		"js":   "function run(a, b = a()) { let c = 1, d = 2 }",
		"kt":   "fun run(a: Int, b: Int = a()) {}",
		"php":  "<?php function run($a, $b = a()) {}",
		"py":   "def run(a, b=a()): pass",
		"rb":   "def run(a, b = a()); end",
		"rs":   "fn run(a: i32, b: i32) { let f = |a, b| a; }",
		"ts":   "function run(a: number, b = a()) { let c = 1, d = 2 }",
		"tsx":  "function run(a: number, b = a()) { let c = 1, d = 2 }",
	} {
		t.Run(surface, func(t *testing.T) {
			t.Parallel()
			root := surfaceTree(t, surface, src).Root()
			if !has(root, func(n Node) bool { return len(n.All(PartParameters)) > 1 }) {
				t.Error("no list of parameters")
			}
			told := map[string]bool{}
			for _, src := range append([]string{src}, sources[surface]...) {
				has(surfaceTree(t, surface, src).Root(), func(n Node) bool {
					for _, p := range n.Parts() {
						for i, x := range n.All(p) {
							for _, y := range n.All(p)[:i] {
								shape := fmt.Sprintf("%s: %s and %s in %s of %s", surface, y.Kind(), x.Kind(), p, n.Kind())
								if x.Span() != n.Span() && y.Span() != n.Span() && x.Span().Start < y.Span().End && y.Span().Start < x.Span().End && !told[shape] {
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
		{"php", "<?php namespace A\\B; f();", 0},
		{"kt", "class A @Inject constructor(val a: Int)", 0},
		{"kt", "class A @Inject internal constructor(val a: Int)", 0},
		{"py", "x = '(\\S*)'", 0},
		{"cpp", "extern unsigned A b;", 1},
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
		{"rb", "/*d/", "/*d"},
		{"rb", "x = ?a", "x = ?\\"},
		{"rb", "x = ?a", "x = ?"},
		{"java", "class A { char c = 'a'; }", "class A { char c = '; }"},
		{"kt", "val c = 'a'", "val c = '"},
		{"cs", "class A { char c = 'a'; }", "class A { char c = '; }"},
		{"rs", "const C: char = 'a';", "const C: char = b'"},
		{"cpp", "char c = 'a';", "char c = '"},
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

// What a node without a meaning holds is not lost.
func TestDroppedContentIsUnread(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ surface, src, name string }{
		{"cpp", "void f() noexcept(g());", "g"},
		{"cpp", "struct A { int b : h(); };", "h"},
		{"java", `class A { String s = "a\{g()}b"; }`, "g"},
		{"rb", "x = /a#{g}b/", "g"},
	} {
		if !has(surfaceTree(t, c.surface, c.src).Root(), func(n Node) bool { return n.Kind() == Name && n.Attr(AttrText) == c.name }) {
			t.Errorf("%s %q has no trace of %s", c.surface, c.src, c.name)
		}
	}
	for _, c := range [][2]string{{"cpp", "void f() noexcept;"}, {"cpp", "void f() noexcept(true);"}, {"cpp", "struct A { int b; };"}, {"rb", "x = /ab/i"}} {
		if has(surfaceTree(t, c[0], c[1]).Root(), func(n Node) bool { return n.Kind() == Opaque || n.Kind() == Loss }) {
			t.Errorf("%s %q is not read whole", c[0], c[1])
		}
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
		"right":         {codeNames{[]string{"block", "'{'"}, []string{"name"}, []string{"_expression"}}, true},
		"unknown kind":  {codeNames{kinds: []string{"blocks"}}, false},
		"unknown token": {codeNames{kinds: []string{"'@'"}}, false},
		"unknown field": {codeNames{fields: []string{"names"}}, false},
		"unknown group": {codeNames{groups: []string{"_expressions"}}, false},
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
						if r.Every == nil && r.Start == nil {
							check(kind, x)
						}
					}
					return
				}
				ignored := m.ignoredBy(r)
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
		"java_text of string_literal: string_interpolation":      "a preview that Java took back",
		"kotlin_text of string_literal: interpolation":           "a case above reads a string with a hole",
		"kotlin_text of multiline_string_literal: interpolation": "a case above reads a string with a hole",
		"js_string of string: html_character_reference":          "only an attribute of JSX has one",
		"js_template of template_string: template_substitution":  "a case above reads a text with a hole",
	}
	used := map[string]bool{}
	decoded := map[string]bool{}
	for name := range mappings {
		_, a := surveyed(t, name)
		for codec, kinds := range a.decoded {
			decoded[codec] = true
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
	for name := range codecs {
		if !decoded[name] {
			t.Errorf("no mapping uses codec %s", name)
		}
	}
	for x := range unknown {
		if !used[x] {
			t.Errorf("no grammar has %s", x)
		}
	}
}
