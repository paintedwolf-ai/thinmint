package syntax

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The grammars publish what each node can hold. The compiled form that the
// loader reads does not have it.
var published = map[string]struct{ module, dir string }{
	"cpp":        {"github.com/tree-sitter/tree-sitter-cpp", "src"},
	"csharp":     {"github.com/tree-sitter/tree-sitter-c-sharp", "src"},
	"go":         {"github.com/tree-sitter/tree-sitter-go", "src"},
	"java":       {"github.com/tree-sitter/tree-sitter-java", "src"},
	"javascript": {"github.com/tree-sitter/tree-sitter-javascript", "src"},
	"kotlin":     {"github.com/tree-sitter-grammars/tree-sitter-kotlin", "src"},
	"php":        {"github.com/tree-sitter/tree-sitter-php", "php/src"},
	"python":     {"github.com/tree-sitter/tree-sitter-python", "src"},
	"ruby":       {"github.com/tree-sitter/tree-sitter-ruby", "src"},
	"rust":       {"github.com/tree-sitter/tree-sitter-rust", "src"},
	"tsx":        {"github.com/tree-sitter/tree-sitter-typescript", "tsx/src"},
	"typescript": {"github.com/tree-sitter/tree-sitter-typescript", "typescript/src"},
}

type nodeRef struct {
	Type  string `json:"type"`
	Named bool   `json:"named"`
}

func (r nodeRef) name() string {
	if r.Named {
		return r.Type
	}
	return "'" + r.Type + "'"
}

type nodeSlot struct {
	Types []nodeRef `json:"types"`
}

type nodeType struct {
	nodeRef
	Subtypes []nodeRef           `json:"subtypes"`
	Fields   map[string]nodeSlot `json:"fields"`
	Children nodeSlot            `json:"children"`
}

// publishedFile reads a file that a grammar's module publishes.
func publishedFile(t *testing.T, grammar, file string, into any) {
	t.Helper()
	at, ok := published[grammar]
	if !ok {
		t.Fatalf("the grammar %s is not in published", grammar)
	}
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", at.module).Output()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), at.dir, file))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatal(err)
	}
}

func nodeTypes(t *testing.T, grammar string) map[string]nodeType {
	t.Helper()
	var list []nodeType
	publishedFile(t, grammar, "node-types.json", &list)
	out := map[string]nodeType{}
	for _, n := range list {
		out[n.name()] = n
	}
	return out
}

// kindsOf replaces the supertypes among refs with their members.
func kindsOf(types map[string]nodeType, refs []nodeRef) []string {
	var out []string
	for _, r := range refs {
		if sub := types[r.name()].Subtypes; sub != nil {
			out = append(out, kindsOf(types, sub)...)
		} else {
			out = append(out, r.name())
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// neverRead lists the fields and children that the grammar allows and no rule
// of the mapping names, and groups that differ from the supertype they are
// named after.
func neverRead(m *mapping, types map[string]nodeType) []string {
	var out []string
	for _, g := range sortedKeys(m.groups) {
		if sub := types[g].Subtypes; sub != nil {
			if have := slices.Compact(slices.Sorted(slices.Values(m.groups[g]))); !slices.Equal(have, kindsOf(types, sub)) {
				out = append(out, "the group "+g)
			}
		}
	}
	for _, kind := range sortedKeys(m.kinds) {
		seen := map[string]bool{}
		if !m.reads(m.kinds[kind], seen) {
			continue
		}
		missing := func(refs []nodeRef) []string {
			return slices.DeleteFunc(kindsOf(types, refs), func(k string) bool {
				return seen[k] || m.kinds[k] == nil || m.kinds[k].Transparent == "none"
			})
		}
		n := types[kind]
		for _, f := range sortedKeys(n.Fields) {
			if !seen["field "+f] && len(missing(n.Fields[f].Types)) > 0 {
				out = append(out, kind+": the field "+f)
			}
		}
		for _, k := range missing(n.Children.Types) {
			out = append(out, kind+": the child "+k)
		}
	}
	return out
}

// reads adds the fields and kinds that r names. It is false if r reads every
// child.
func (m *mapping) reads(r *rule, seen map[string]bool) bool {
	if r.Transparent != "" || r.Opaque != "" || r.Decode != "" {
		return false
	}
	if r.Field != "" {
		seen["field "+r.Field] = true
	}
	for name := range r.Ignores {
		seen["field "+name] = true
	}
	for _, k := range slices.Concat(sortedKeys(r.Ignores), r.Child) {
		seen[k] = true
		for _, x := range m.groups[k] {
			seen[x] = true
		}
	}
	all := true
	for _, x := range r.inner() {
		all = m.reads(x, seen) && all
	}
	for _, w := range r.Set {
		for _, x := range []*rule{w.From, w.Has, w.Lacks} {
			if x != nil {
				m.reads(x, seen)
			}
		}
	}
	return all
}

func TestMappingsReadWhatGrammarsAllow(t *testing.T) {
	used := map[string]bool{}
	for name, load := range mappings {
		t.Run(name, func(t *testing.T) {
			m, err := load()
			if err != nil {
				t.Fatal(err)
			}
			f, _, err := openMapping(name, readMapping)
			if err != nil {
				t.Fatal(err)
			}
			used[f.Grammar] = true
			types := nodeTypes(t, f.Grammar)
			for _, x := range neverRead(m, types) {
				t.Errorf("%s is never read", x)
			}
			if name != "go.yaml" {
				return
			}
			short := *m
			short.groups = map[string][]string{"_expression": m.groups["_expression"][1:]}
			short.kinds = map[string]*rule{
				"index_expression": {Is: Index, Parts: map[Part]*rule{PartObject: {Field: "operand"}}},
				"go_statement":     {Is: Spawn},
				"nil":              m.kinds["nil"], "call_expression": m.kinds["call_expression"],
			}
			if got, want := neverRead(&short, types), []string{"the group _expression", "go_statement: the child call_expression", "go_statement: the child index_expression", "go_statement: the child nil", "index_expression: the field index"}; !slices.Equal(got, want) {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
	for name := range grammars {
		if !used[name] {
			t.Errorf("no mapping uses grammar %s", name)
		}
	}
}
