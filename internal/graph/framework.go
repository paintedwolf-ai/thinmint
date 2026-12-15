package graph

import (
	"slices"
	"strings"
)

// Framework is a module-level grouping label. Multiple imported frameworks
// are retained together, never used to infer the behavior of a call.
func (s source) framework(root *node) string {
	if s.lang == "rs" {
		return "rust-test"
	}
	var labels []string
	add := func(name string) {
		if !slices.Contains(labels, name) {
			labels = append(labels, name)
		}
	}
	for _, stmt := range children(root) {
		switch kind(stmt) {
		case "import_declaration":
			if s.lang != "go" {
				continue
			}
			traverse(stmt, func(n *node) bool {
				if kind(n) == "import_spec" {
					switch trim(s.text(field(n, "path"))) {
					case "github.com/stretchr/testify/assert", "github.com/stretchr/testify/require", "github.com/stretchr/testify/suite":
						add("testify")
					}
				}
				return true
			})
		case "import_from_statement", "import_statement":
			if s.lang == "py" {
				for _, n := range children(stmt) {
					if kind(stmt) == "import_from_statement" {
						mod := field(stmt, "module_name")
						if mod == nil || mod.Id() != n.Id() {
							continue
						}
					}
					if kind(n) == "aliased_import" {
						n = field(n, "name")
					}
					base, _, _ := strings.Cut(s.text(n), ".")
					if base == "unittest" || base == "pytest" || base == "numpy" {
						add(base)
					}
				}
			} else {
				mod := trim(s.text(field(stmt, "source")))
				switch mod {
				case "vitest", "node:test", "@jest/globals", "@playwright/test", "mocha", "bun:test":
					add(mod)
				}
			}
		}
	}
	if s.bindings != nil && s.bindings.web != nil && s.bindings.web.tape {
		add("tape")
	}
	if len(labels) > 0 {
		slices.Sort(labels)
		return strings.Join(labels, "+")
	}
	switch s.lang {
	case "py":
		return "python-test"
	case "go":
		return "testing"
	default:
		return "js-test"
	}
}
