package syntax

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

func TestEmbeddedGrammars(t *testing.T) {
	var expected []string
	for _, source := range GrammarSources() {
		module, version, _ := strings.Cut(source, " ")
		name, ok := strings.CutPrefix(module, "github.com/tree-sitter/tree-sitter-")
		if !ok || name == "" || version == "" {
			t.Fatalf("invalid grammar source %q", source)
		}
		expected = append(expected, name)
		if name == "typescript" {
			expected = append(expected, "tsx")
		}
	}
	slices.Sort(expected)
	if got := slices.Sorted(maps.Keys(grammars)); !slices.Equal(got, expected) {
		t.Errorf("registered grammars %q, source inventory %q", got, expected)
	}
	files, err := tables.ReadDir("grammars")
	if err != nil {
		t.Fatal(err)
	}
	var embedded []string
	for _, file := range files {
		embedded = append(embedded, strings.TrimSuffix(file.Name(), ".bin"))
	}
	if !slices.Equal(embedded, expected) {
		t.Errorf("embedded tables %q, source inventory %q", embedded, expected)
	}
	var loaded []string
	for name, load := range mappings {
		m, err := load()
		if err != nil {
			t.Fatal(name, err)
		}
		loaded = append(loaded, m.grammar.language.Name)
	}
	slices.Sort(loaded)
	if !slices.Equal(loaded, expected) {
		t.Errorf("mapped grammars %q, source inventory %q", loaded, expected)
	}
}

func TestMappingsLoad(t *testing.T) {
	used := map[string]bool{}
	var visit func(*rule)
	visit = func(r *rule) {
		used[r.Decode] = true
		for _, attr := range r.Set {
			used[attr.Decode] = true
		}
		for _, child := range r.inner() {
			visit(child)
		}
	}
	for name, load := range mappings {
		m, err := load()
		if err != nil {
			t.Fatal(name, err)
		}
		for _, r := range m.kinds {
			visit(r)
		}
	}
	for name := range codecs {
		if !used[name] {
			t.Errorf("no mapping uses codec %s", name)
		}
	}
}

// Each edit makes the Go mapping wrong in one way.
func TestMappingErrors(t *testing.T) {
	src, err := readMapping("go.yaml")
	if err != nil {
		t.Fatal(err)
	}
	whole := string(src.Data)
	load := func(files map[string]string) error {
		_, err := loadMapping("x.yaml", func(name string) (docload.Source, error) {
			text, ok := files[name]
			if !ok {
				return docload.Source{}, errors.New("no file " + name)
			}
			return docload.Source{Name: name, Data: []byte(text)}, nil
		})
		return err
	}
	if err := load(map[string]string{"x.yaml": whole}); err != nil {
		t.Fatal(err) // the edits below prove nothing
	}
	const deferred = "  defer_statement: {opaque: not modeled}\n"
	for name, c := range map[string]struct{ old, new string }{
		"unknown grammar":         {"grammar: go\n", "grammar: gone\n"},
		"no entry":                {deferred, ""},
		"no such kind":            {deferred, "  defer_expression: {opaque: not modeled}\n"},
		"unknown key":             {deferred, "  defer_statement: {makes: await, parts: {value: {child: [_expression]}}}\n"},
		"unknown node":            {deferred, "  defer_statement: {is: later, parts: {value: {child: [_expression]}}}\n"},
		"unknown part":            {deferred, "  defer_statement: {is: await, parts: {arms: {child: [_expression]}}}\n"},
		"required part":           {deferred, "  defer_statement: {is: await}\n"},
		"unknown value":           {deferred, "  defer_statement: {is: call, set: {form: stop}, parts: {callee: {child: [_expression]}}}\n"},
		"unknown field":           {deferred, "  defer_statement: {is: await, parts: {value: {field: bodies}}}\n"},
		"unknown child":           {deferred, "  defer_statement: {is: await, parts: {value: {child: [_expressions]}}}\n"},
		"two selectors":           {deferred, "  defer_statement: {is: await, parts: {value: {self: true, child: [_expression]}}}\n"},
		"item without every":      {deferred, "  defer_statement: {is: await, parts: {value: {item: true}}}\n"},
		"reason left out":         {deferred, "  defer_statement: {is: await, parts: {value: {child: [_expression]}}, ignores: {\"'defer'\": \"\"}}\n"},
		"condition on last case":  {deferred, "  defer_statement: {cases: [{when: [{has: {child: [_expression]}}], transparent: true}]}\n"},
		"group beside is":         {deferred, "  defer_statement: {group: {kinds: [block]}, is: await, parts: {value: {child: [_expression]}}}\n"},
		"unknown grouping kind":   {"        escape: go_build_line\n", "        group: {kinds: [blocks]}\n"},
		"word as a separator":     {"separators: [\",\"", "separators: [goto, \",\""},
		"unreserved word":         {"reserved: [\"_\", nil,", "reserved: [\"_\","},
		"kind twice in a group":   {"    - binary_expression\n", "    - binary_expression\n    - binary_expression\n"},
		"group in itself":         {"  _type: [_simple_type,", "  _type: [_simple_type, _type,"},
		"unknown shared selector": {deferred, "  defer_statement: {use: missing}\n"},
		"unknown shared in case":  {deferred, "  defer_statement: {cases: [{when: [{has: {child: [_expression]}}], use: missing}, {is: await, parts: {value: {child: [_expression]}}}]}\n"},
	} {
		if strings.Count(whole, c.old) != 1 {
			t.Fatalf("%s: the text to replace occurs %d times", name, strings.Count(whole, c.old))
		}
		if err := load(map[string]string{"x.yaml": strings.Replace(whole, c.old, c.new, 1)}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	own := "grammar: go\nlike: go\nkinds:\n" + deferred
	if err := load(map[string]string{"x.yaml": own, "go.yaml": whole}); err != nil {
		t.Error("like:", err)
	}
	if err := load(map[string]string{"x.yaml": own, "go.yaml": strings.Replace(whole, "grammar: go\n", "grammar: go\nlike: base\n", 1)}); err == nil {
		t.Error("like: a mapping that is itself like another is accepted")
	}
	if err := load(map[string]string{"x.yaml": own + "  macro: {transparent: true}\n", "go.yaml": whole}); err == nil {
		t.Error("like: an own entry for a kind the grammar lacks is accepted")
	}
	if err := load(map[string]string{"x.yaml": own, "go.yaml": whole + "  macro: {transparent: true}\n"}); err != nil {
		t.Error("like: an inherited entry for a kind the grammar lacks is not dropped:", err)
	}
}

// Each entry has a key that means nothing where it stands, or is empty where
// something is needed. The control beside it loads.
func TestKeysWithoutAMeaning(t *testing.T) {
	load := func(entry string) error {
		_, err := loadMapping("x.yaml", func(name string) (docload.Source, error) {
			if name == "go.yaml" {
				return readMapping(name)
			}
			return docload.Source{Name: name, Data: []byte("grammar: go\nlike: go\ngroups: {_few: [block]}\nkinds:\n" + entry + "\n")}, nil
		})
		return err
	}
	const (
		when = "when: [{has: {child: [_expression]}}]"
		rest = "is: await, parts: {value: {child: [_expression]}}"
		last = ", {" + rest + "}]}"
	)
	body := func(s string) string { return "{is: await, parts: {value: " + s + "}}" }
	file := func(c string) string { return "{cases: [{" + when + ", " + c + "}" + last }
	for name, c := range map[string]struct{ bad, good string }{
		"when on an entry":              {"{" + when + ", " + rest + "}", file(rest)},
		"when on a selector":            {body("{child: [_expression], " + when + "}"), body("{child: [_expression], where: [{has: {child: [_expression]}}]}")},
		"opaque on a selector":          {body("{child: [_expression], opaque: a}"), "{opaque: a}"},
		"transparent on a selector":     {body("{child: [_expression], transparent: none}"), "{transparent: none}"},
		"cases on a selector":           {body("{child: [_expression], cases: [{child: [_expression]}]}"), body("{every: {child: [_expression]}, cases: [{item: true}]}")},
		"escape on a selector":          {body("{child: [_expression], escape: go_build_line}"), body("{child: [_expression]}")},
		"unknown escape":                {file("escape: no_such_escape"), file("escape: go_build_line")},
		"jumps on a selector":           {body("{child: [_expression], jumps: true}"), body("{child: [_expression]}")},
		"unknown grouping field":        {file("group: {kinds: [block], kind: [block]}"), file("group: {kinds: [block]}")},
		"group beside escape":           {file("escape: go_build_line, group: {kinds: [block]}"), file("escape: go_build_line")},
		"empty expression kinds":        {file("group: {kinds: []}"), file("group: {kinds: [block]}")},
		"missing expression kinds":      {file("group: {rank_1: [block]}"), file("group: {kinds: [block], rank_1: [block]}")},
		"gap in grouping ranks":         {file("group: {kinds: [block], rank_2: [block]}"), file("group: {kinds: [block], rank_1: [block]}")},
		"unguarded group":               {"{group: {kinds: [block]}}", file("group: {kinds: [block]}")},
		"where beside is":               {"{" + rest + ", where: [{has: {child: [_expression]}}]}", "{" + rest + "}"},
		"at beside is":                  {"{" + rest + ", at: first}", "{" + rest + "}"},
		"before beside is":              {"{" + rest + ", before: block}", "{" + rest + "}"},
		"where beside all":              {body("{all: [{child: [_expression]}], where: [{kind: [block]}]}"), body("{all: [{child: [_expression], where: [{kind: [block]}]}]}")},
		"at beside all":                 {body("{all: [{child: [_expression]}], at: first}"), body("{in: [{all: [{child: [_expression]}], at: first}]}")},
		"after beside all":              {body("{all: [{child: [_expression]}], after: \"'defer'\"}"), body("{all: [{child: [_expression], after: \"'defer'\"}]}")},
		"where beside any":              {body("{any: [{child: [_expression]}], where: [{kind: [block]}]}"), body("{any: [{child: [_expression], where: [{kind: [block]}]}]}")},
		"at beside any":                 {body("{any: [{child: [_expression]}], at: first}"), body("{any: [{child: [_expression], at: first}]}")},
		"after beside item":             {body("{every: {child: [_expression]}, cases: [{item: true, after: block}]}"), body("{every: {child: [_expression]}, cases: [{item: true}]}")},
		"at beside every":               {body("{every: {child: [_expression]}, at: first, cases: [{item: true}]}"), body("{every: {child: [_expression], at: first}, cases: [{item: true}]}")},
		"set beside cases":              {"{set: {form: break}, cases: [{" + when + ", " + rest + "}" + last, file(rest)},
		"parts beside cases":            {"{parts: {body: {child: [_expression]}}, cases: [{" + when + ", " + rest + "}" + last, file(rest)},
		"ignores all of a node":         {"{transparent: true, ignores: {any: \"a reason\"}}", "{transparent: none, ignores: {any: \"a reason\"}}"},
		"ignores in a condition":        {"{cases: [{when: [{has: {child: [_expression], ignores: {block: \"a reason\"}}}], transparent: true}" + last, file("transparent: true")},
		"opaque without a reason":       {body("{is: opaque}"), body("{is: opaque, set: {reason: a}}")},
		"codec of another grammar":      {"{decode: rust_text}", "{decode: go_string}"},
		"set beside opaque":             {"{opaque: a, set: {form: break}}", "{opaque: a, jumps: true}"},
		"parts beside opaque":           {"{opaque: a, parts: {body: {child: [_expression]}}}", "{opaque: a}"},
		"as beside opaque":              {"{opaque: a, as: block}", "{opaque: a}"},
		"is beside every with cases":    {body("{every: {child: [_expression]}, is: nonsense, cases: [{item: true}]}"), body("{every: {child: [_expression]}, cases: [{item: true}]}")},
		"parts beside every with cases": {body("{every: {child: [_expression]}, parts: {body: {item: true}}, cases: [{item: true}]}"), body("{every: {child: [_expression]}, cases: [{item: true}]}")},
		"unknown set beside every":      {body("{every: {child: [_expression]}, set: {nonsense: a}, cases: [{item: true}]}"), body("{every: {child: [_expression]}, set: {removes: true}, cases: [{item: true}]}")},
		"set beside fold":               {body("{is: member, set: {removes: true}, fold: {child: [_expression]}}"), body("{is: member, fold: {child: [_expression]}}")},
		"empty test":                    {"{cases: [{when: [{}], transparent: true}" + last, file("transparent: true")},
		"empty when":                    {"{cases: [{when: [], transparent: true}" + last, file("transparent: true")},
		"empty cases":                   {"{cases: []}", "{" + rest + "}"},
		"empty in":                      {body("{in: []}"), body("{in: [{child: [_expression]}]}")},
		"empty child":                   {body("{child: []}"), body("{child: [_expression]}")},
		"empty values":                  {body("{child: [_expression], set: {name: {from: {child: [identifier]}, values: {}}}}"), body("{child: [_expression], set: {name: {from: {child: [identifier]}}}}")},
		"false":                         {body("{child: [_expression], self: false}"), body("{child: [_expression]}")},
		"in that stays at the node":     {body("{in: [{self: true}]}"), body("{in: [{self: true}, {child: [_expression]}]}")},
		"any that stays at the node":    {body("{in: [{any: [{child: [block]}, {self: true}]}]}"), body("{in: [{any: [{child: [block]}, {child: [_expression]}]}]}")},
		"every that stays at the node":  {body("{every: {self: true}, cases: [{item: true}]}"), body("{every: {self: true}, cases: [{in: [{item: true}, {child: [_expression]}]}]}")},
		"count of the node itself":      {"{cases: [{when: [{count: 1}], transparent: true}" + last, "{cases: [{when: [{of: {child: [_expression]}, count: 1}], transparent: true}" + last},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if err := load("  defer_statement: " + c.good); err != nil {
				t.Errorf("the control does not load: %v", err)
			}
			if err := load("  defer_statement: " + c.bad); err == nil {
				t.Error("no error")
			}
		})
	}
	t.Run("value that is never found", func(t *testing.T) {
		const unary = `  unary_expression: {is: operator, set: {ops: {from: {child: ["'!'", "'-'"]}, values: {"!": not, "-": neg}}}, parts: {operands: {field: operand}}}`
		if err := load(unary); err != nil {
			t.Fatal(err)
		}
		if err := load(strings.Replace(unary, `"-": neg`, `"-": neg, "!!": not`, 1)); err == nil {
			t.Error("accepted an operator the selector cannot find")
		}
	})
}

func TestNestedCommentsFromMapping(t *testing.T) {
	t.Parallel()
	rsMap, err := mappings["rs.yaml"]()
	if err != nil {
		t.Fatal(err)
	}
	if !rsMap.nestedComments {
		t.Fatal("rs.yaml must enable nested_comments in its mapping")
	}
	goMap, err := mappings["go.yaml"]()
	if err != nil {
		t.Fatal(err)
	}
	if goMap.nestedComments {
		t.Fatal("go.yaml must not enable nested_comments")
	}

	// Grouping must read nestedComments from the mapping, not the grammar name.
	rsWithoutNested := &mapping{grammar: rsMap.grammar, nestedComments: false}
	c := &converter{mapping: rsWithoutNested}
	if c.tight(groups{}).nestedComments {
		t.Fatal("tight(rs without nestedComments) = true, want false (must read mapping, not grammar name)")
	}
	goWithNested := &mapping{grammar: goMap.grammar, nestedComments: true}
	c2 := &converter{mapping: goWithNested}
	if !c2.tight(groups{}).nestedComments {
		t.Fatal("tight(go with nestedComments) = false, want true (must read mapping, not grammar name)")
	}
}
