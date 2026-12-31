package syntax

import (
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	ts "github.com/odvcencio/gotreesitter"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// outline prints the kinds and names below n.
func outline(n Node) string {
	out := string(n.Kind())
	if n.Name() != "" {
		out += " " + n.Name()
	}
	if r := n.Attr(AttrReason); r != "" {
		out += " <" + r + ">"
	}
	for _, f := range []Flag{IsRemoves, IsComplete} {
		if n.Has(f) && n.Kind() != Literal {
			out += " " + string(f)
		}
	}
	children := n.Children()
	if len(children) == 0 {
		return out
	}
	out += "("
	for i, c := range children {
		if i > 0 {
			out += ", "
		}
		out += outline(c)
	}
	return out + ")"
}

// Each entry replaces one of the Go mapping to use what Go itself does not need.
func TestShared(t *testing.T) {
	const used = "kinds:\n  go_statement: {is: spawn, parts: {body: {use: what}}}\n"
	surface, _ := language.ForPath("x.go")
	base := "grammar: go\nlike: go\nshared: {what: {child: [_expression]}}\n" + used
	load := func(files map[string]string) (*mapping, error) {
		return loadMapping("x.yaml", func(name string) (docload.Source, error) {
			if name == "go.yaml" {
				return readMapping(name)
			}
			return docload.Source{Name: name, Data: []byte(files[name])}, nil
		})
	}
	m, err := load(map[string]string{"x.yaml": base})
	if err != nil {
		t.Fatal(err)
	}
	tree, err := m.parse("x.go", surface, []byte("package p\n\nfunc F() { go f() }\n"), fileBudget(ArrayLimit))
	if err != nil {
		t.Fatal(err)
	}
	if got := outline(tree.Root().One(PartItems).One(PartBody)); got != "block(spawn(call(name f)))" {
		t.Errorf("got %s", got)
	}
	chosen := strings.Replace(base, "{is: spawn, parts: {body: {use: what}}}", "{cases: [{when: [{has: {child: [index_expression]}}], opaque: an index}, {when: [{has: {child: [call_expression]}}], use: what}, {is: spawn, parts: {body: {use: what}}}]}", 1)
	if m, err = load(map[string]string{"x.yaml": chosen}); err != nil {
		t.Fatal(err)
	}
	if tree, err = m.parse("x.go", surface, []byte("package p\n\nfunc F() { go f(); go a }\n"), fileBudget(ArrayLimit)); err != nil {
		t.Fatal(err)
	}
	if got := outline(tree.Root().One(PartItems).One(PartBody)); got != "block(call(name f), spawn(name a))" {
		t.Errorf("a case that uses a shared selector: got %s", got)
	}
	for name, tc := range map[string]struct{ text, want string }{
		"unknown name":    {strings.Replace(base, "use: what", "use: who", 1), `there is no shared selector "who"`},
		"unused":          {strings.Replace(base, "{use: what}", "{child: [_expression]}", 1), "nothing uses what"},
		"use beside more": {strings.Replace(base, "{use: what}", "{use: what, at: first}", 1), "only when can stand beside use"},
		"use in shared":   {strings.Replace(base, "{child: [_expression]}", "{in: [{use: what}]}", 1), "a shared selector uses no other"},
		"wrong selector":  {strings.Replace(base, "[_expression]", "[_expressions]", 1), "the grammar has no kind _expressions"},
	} {
		_, err := load(map[string]string{"x.yaml": tc.text})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got err %v, want %q", name, err, tc.want)
		}
	}
}

// A file that is like another drops what its grammar lacks from the entries it
// inherits, and not from its own.
func TestInheritedMentions(t *testing.T) {
	src, err := readMapping("go.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const old, more = "{body: {child: [_expression]}}", "{body: {any: [{field: absent}, {child: [macro]}, {child: [_expression]}]}}"
	whole := string(src.Data)
	base := strings.Replace(whole, "  go_statement: {is: spawn, parts: "+old, "  go_statement: {is: spawn, parts: "+more, 1)
	if base == whole {
		t.Fatal("the entry to replace is gone")
	}
	load := func(own string) error {
		_, err := loadMapping("x.yaml", func(name string) (docload.Source, error) {
			if name == "go.yaml" {
				return docload.Source{Name: name, Data: []byte(base)}, nil
			}
			return docload.Source{Name: name, Data: []byte("grammar: go\nlike: go\nkinds:\n" + own)}, nil
		})
		return err
	}
	if err := load("  dot: {transparent: none}\n"); err != nil {
		t.Error(err)
	}
	const wantErr = `the grammar has no field "absent"`
	if err := load("  go_statement: {is: spawn, parts: " + more + "}\n"); err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Errorf("an own mention of what the grammar lacks: got err %v, want %q", err, wantErr)
	}
}

// Whatever is cut out of a file, a parse error in it reaches the tree.
func TestEveryErrorIsALoss(t *testing.T) {
	src, err := os.ReadFile("escapes.go")
	if err != nil {
		t.Fatal(err)
	}
	surface, _ := language.ForPath("x.go")
	m, err := mappings["go.yaml"]()
	if err != nil {
		t.Fatal(err)
	}
	p := ts.NewParser(m.grammar.language)
	broken := 0
	for i := 0; i < len(src); i += 3 {
		cut := slices.Concat(src[:i], src[i+1:])
		parsed, err := p.Parse(cut)
		if err != nil {
			t.Fatal(err)
		}
		bad := parsed.RootNode().HasError()
		parsed.Release()
		tree, err := m.parse("x.go", surface, cut, fileBudget(ArrayLimit))
		if err != nil {
			t.Fatalf("without byte %d: %v", i, err)
		}
		if bad != (len(tree.Losses()) > 0) {
			t.Errorf("without byte %d (%q): the parser reports an error: %v, losses: %d", i, src[max(0, i-20):min(len(src), i+20)], bad, len(tree.Losses()))
		}
		if bad {
			broken++
		}
	}
	if broken == 0 {
		t.Error("no cut broke the file")
	}
}

func TestConverter(t *testing.T) {
	const deferred, spawn, ret = "  defer_statement: ", "  go_statement: ", "  return_statement: "
	surface, _ := language.ForPath("x.go")
	for name, c := range map[string]struct{ entry, body, want string }{
		"following": {deferred + "{is: resource, parts: {items: {child: [_expression]}, body: {following: any, as: block}}}",
			"a; defer f; b; defer g; c", "block(name a, resource(name f, block(name b, resource(name g, block(name c)))))"},
		"leading": {deferred + "{is: resource, parts: {items: {leading: [expression_statement]}, body: {child: [_expression]}}}",
			"f(); /* c */ a; defer b", "block(resource(call(name f), name a, name b))"},
		"condition on what leads": {deferred + "{cases: [{when: [{has: {leading: [expression_statement]}}], is: resource, parts: {items: {leading: [expression_statement]}, body: {child: [_expression]}}}, {is: spawn, parts: {body: {child: [_expression]}}}]}",
			"f(); defer b", "block(resource(call(name f), name b))"},
		"condition when nothing leads": {deferred + "{cases: [{when: [{has: {leading: [expression_statement]}}], is: resource, parts: {items: {leading: [expression_statement]}, body: {child: [_expression]}}}, {is: spawn, parts: {body: {child: [_expression]}}}]}",
			"defer b", "block(spawn(name b))"},
		"error inside an attribute": {spawn + "{is: exit, set: {form: return, label: {from: {child: [call_expression]}}}}",
			"go f(a b)", "block(exit(opaque <unread call_expression>(call(name f, argument(name a), loss(name b)))))"},
		"fold": {ret + "{is: exit, set: {form: return}, parts: {value: {is: member, fold: {in: [{child: [expression_list]}, {child: [_expression]}]}}}}",
			"return a, b, c", "block(exit(member(member(name a, name b), name c)))"},
		"fold of one": {ret + "{is: exit, set: {form: return}, parts: {value: {is: member, fold: {in: [{child: [expression_list]}, {child: [_expression]}]}}}}",
			"return a", "block(exit(name a))"},
		"holes": {"  expression_list: {every: {split: \"','\", holes: true}, is: spawn, parts: {body: {child: [_expression]}}}\n" + ret + "{child: [expression_list]}",
			"return a, b", "block(spawn(name a), spawn(name b))"},
		"split": {"  expression_list: {every: {split: \"','\"}, is: spawn, parts: {body: {child: [_expression]}}}\n" + ret + "{child: [expression_list]}",
			"return a, b", "block(spawn(name a), spawn(name b))"},
		"set on what is found": {"  var_declaration: {child: [var_spec], set: {removes: true}}", "var a = b", "block(binding removes(name b, name a))"},
		"unread child":         {spawn + "{is: exit, set: {form: return}}", "go f(a)", "block(exit(opaque <unread call_expression> complete(call(name f, argument(name a)))))"},
		"ignored child":        {spawn + "{is: exit, set: {form: return}, ignores: {_expression: the test says so}}", "go f(a)", "block(exit)"},
		"ignored inside": {spawn + "{is: spawn, parts: {body: {in: [{child: [call_expression]}, {field: function}], ignores: {argument_list: the test says so}}}}",
			"go f(a)", "block(spawn(name f))"},
		"unread inside": {spawn + "{is: spawn, parts: {body: {in: [{child: [call_expression]}, {field: function}]}}}",
			"go f(a)", "block(spawn(name f, opaque <unread argument_list> complete(name a)))"},
		"missing part": {spawn + "{is: spawn, parts: {body: {child: [identifier]}}}", "go f(a)", "block(opaque <missing body>(opaque <unread call_expression> complete(call(name f, argument(name a)))))"},
		"several":      {ret + "{is: spawn, parts: {body: {in: [{child: [expression_list]}, {child: [_expression]}]}}}", "return a, b", "block(opaque <several body> complete(name a, name b))"},
		"condition does not read": {spawn + "{cases: [{when: [{has: {child: [call_expression]}}], is: exit, set: {form: return}}, {is: exit}]}",
			"go f(a)", "block(exit(opaque <unread call_expression> complete(call(name f, argument(name a)))))"},
		"value outside the table": {"  unary_expression: {is: operator, set: {ops: {from: {field: operator}, values: {\"-\": neg}}}, parts: {operands: {field: operand}}}",
			"f(-a, !b)", "block(call(name f, argument(operator(name a)), opaque <token !> complete(operator(name b))))"},
	} {
		t.Run(name, func(t *testing.T) {
			m, err := loadMapping("x.yaml", func(name string) (docload.Source, error) {
				if name == "go.yaml" {
					return readMapping(name)
				}
				return docload.Source{Name: name, Data: []byte("grammar: go\nlike: go\nkinds:\n" + c.entry + "\n")}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			tree, err := m.parse("x.go", surface, []byte("package p\n\nfunc F() { "+c.body+" }\n"), fileBudget(ArrayLimit))
			if err != nil {
				t.Fatal(err)
			}
			if got := outline(tree.Root().One(PartItems).One(PartBody)); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

// An invalid attribute leaves the draft with only the earlier attributes.
func TestAttributeOrder(t *testing.T) {
	m := &mapping{}
	c := &converter{mapping: m}
	for _, tc := range []struct {
		binds, form string
		kept        map[Attr]string
		kind        Kind
	}{
		{"unknown", "unknown", nil, Opaque},
		{"key", "unknown", map[Attr]string{"binds": "key"}, Opaque},
		{"key", "each", map[Attr]string{"binds": "key", "form": "each", "label": "l"}, Loop},
	} {
		r := &rule{Is: Loop, Set: map[string]*with{
			"label": {constant: "l"},
			"form":  {constant: tc.form},
			"binds": {constant: tc.binds},
		}}
		m.prepare(r)
		d := &Draft{Kind: Loop}
		got := c.set(item{}, d, r)
		if got.Kind != tc.kind || !maps.Equal(d.Attrs, tc.kept) || got.Kind == Opaque && !slices.Equal(got.Parts[PartInside], []*Draft{d}) {
			t.Errorf("binds %q, form %q: got %s with attributes %v", tc.binds, tc.form, got.Kind, d.Attrs)
		}
	}
}

// What a codec returns decides the node: text of the form it names, a template
// for a hole, and nothing without pieces.
func TestDecode(t *testing.T) {
	m, err := mappings["go.yaml"]()
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		pieces []piece
		ok     bool
		want   string
	}{
		"text":     {[]piece{{text: "a"}, {text: "b"}}, true, "text ab complete"},
		"own form": {[]piece{{text: "a", form: "bytes"}}, true, "bytes a complete"},
		"unread":   {[]piece{{text: "a"}}, false, "text a"},
		"nothing":  {nil, true, ""},
	} {
		codecs["test"] = codec{form: "text", read: func(literal) ([]piece, bool) { return c.pieces, c.ok }}
		left := leastWork
		conv := &converter{mapping: m, source: []byte("x"), budget: &parseBudget{work: left, bytes: ArrayLimit}, parser: ts.NewParser(m.grammar.language)}
		it, err := conv.parse(conv.source)
		if err != nil {
			t.Fatal(err)
		}
		var show func([]*Draft) string
		show = func(list []*Draft) string {
			var out []string
			for _, d := range list {
				switch d.Kind {
				case Template:
					out = append(out, strings.TrimSpace("template("+show(d.Parts[PartParts])+") "+d.Attrs[AttrForm]))
				case Name:
					out = append(out, "name "+d.Attrs[AttrText])
				default:
					text := d.Attrs[AttrForm] + " " + d.Attrs[AttrValue]
					if slices.Contains(d.Flags, IsComplete) {
						text += " complete"
					}
					out = append(out, text)
				}
			}
			return strings.Join(out, ", ")
		}
		if got := show(conv.decode(codecs["test"], it, &rule{Decode: "test"})); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
	delete(codecs, "test")
}

// A list keeps its empty places, so that what comes after one does not move.
func TestEmptyPlacesCount(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		surface, source string
		part            Part
		places          int
	}{
		"names in js":  {"js", "const [, a, , b] = all()", PartParts, 4},
		"values in js": {"js", "f([, a, , b])", PartEntries, 4},
		"none empty":   {"js", "f([a, b])", PartEntries, 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if !has(surfaceTree(t, c.surface, c.source).Root(), func(n Node) bool { return len(n.All(c.part)) == c.places }) {
				t.Errorf("no list with %d places", c.places)
			}
		})
	}
}

func TestIncompleteErasedReceivers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		part  Part
		child *Draft
	}{
		{"missing type", PartType, nil},
		{"missing operand", PartValue, nil},
		{"unread content", PartUnread, &Draft{Kind: Opaque}},
		{"damaged type", PartType, &Draft{Kind: Opaque, Parts: map[Part][]*Draft{PartInside: {{Kind: Loss}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cast := &Draft{Kind: Conversion, Flags: []Flag{IsErased}, Attrs: map[Attr]string{AttrForm: "cast"},
				Parts: map[Part][]*Draft{PartValue: {{Kind: Name}}, PartType: {{Kind: Name}}}}
			delete(cast.Parts, tc.part)
			if tc.child != nil {
				cast.put(tc.part, []*Draft{tc.child})
			}
			normalize(cast)
			if cast.Kind != Opaque || cast.Attrs[AttrReason] == "" {
				t.Fatalf("incomplete receiver still usable: %v", cast)
			}
			if tc.child != nil && !slices.Contains(cast.Parts[PartInside], tc.child) {
				t.Error("lost incomplete source")
			}
		})
	}
}
