package syntax

import (
	"errors"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

func TestMappingsLoad(t *testing.T) {
	for name, load := range mappings {
		if _, err := load(); err != nil {
			t.Error(name, err)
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
	const deferred = "  defer_statement: {is: defer, set: {until: function}, parts: {body: {child: [_expression]}}}\n"
	for name, c := range map[string]struct{ old, new string }{
		"unknown grammar":          {"grammar: go\n", "grammar: gone\n"},
		"no entry":                 {deferred, ""},
		"no such kind":             {deferred, strings.Replace(deferred, "defer_statement", "defer_expression", 1)},
		"unknown key":              {deferred, strings.Replace(deferred, "is:", "makes:", 1)},
		"unknown node":             {deferred, strings.Replace(deferred, "is: defer", "is: later", 1)},
		"unknown part":             {deferred, strings.Replace(deferred, "body:", "arms:", 1)},
		"required part":            {deferred, strings.Replace(deferred, ", parts: {body: {child: [_expression]}}", "", 1)},
		"unknown value":            {deferred, strings.Replace(deferred, "function", "module", 1)},
		"unknown field":            {deferred, strings.Replace(deferred, "child: [_expression]", "field: bodies", 1)},
		"unknown child":            {deferred, strings.Replace(deferred, "_expression", "_expressions", 1)},
		"two selectors":            {deferred, strings.Replace(deferred, "{child:", "{self: true, child:", 1)},
		"item without every":       {deferred, strings.Replace(deferred, "{child: [_expression]}", "{item: true}", 1)},
		"reason left out":          {deferred, "  defer_statement: {is: defer, parts: {body: {child: [_expression]}}, ignores: {\"'defer'\": \"\"}}\n"},
		"condition on last case":   {deferred, "  defer_statement: {cases: [{when: [{has: {child: [_expression]}}], transparent: true}]}\n"},
		"kinds given to no escape": {deferred, strings.Replace(deferred, "is:", "given: {a: [block]}, is:", 1)},
		"unknown kind given":       {"        escape: go_build_line\n", "        escape: go_build_line\n        given: {a: [blocks]}\n"},
		"unlisted token":           {"  - goto\n", ""},
		"unreserved word":          {"reserved: [\"_\", nil]", "reserved: [\"_\"]"},
		"kind twice in a group":    {"    - binary_expression\n", "    - binary_expression\n    - binary_expression\n"},
		"group in itself":          {"  _type: [_simple_type,", "  _type: [_simple_type, _type,"},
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
