package graph

import (
	"path/filepath"
	"strings"
)

type rubyImportIndex struct {
	requires             []string
	relativeRequires     []string
	hasRSpec             bool
	hasMinitest          bool
	hasMinitestSpec      bool
	localMethods         map[string]bool
	methodMissingClasses map[string]bool
}

func (s source) buildRubyImports(root *node) *rubyImportIndex {
	idx := &rubyImportIndex{
		localMethods:         map[string]bool{},
		methodMissingClasses: map[string]bool{},
	}

	// Collect top-level requires and local methods, plus classes/modules that
	// define method_missing anywhere in the file.
	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "call":
			recv := field(n, "receiver")
			method := s.text(field(n, "method"))
			if recv == nil && (method == "require" || method == "require_relative") {
				args := children(field(n, "arguments"))
				if len(args) == 1 && kind(args[0]) == "string" {
					target := trim(s.text(args[0]))
					if target != "" {
						if method == "require_relative" {
							idx.relativeRequires = append(idx.relativeRequires, target)
						} else {
							idx.requires = append(idx.requires, target)
						}
						switch s.fw.Label(s.lang, target) {
						case "rspec":
							idx.hasRSpec = true
						case "minitest":
							idx.hasMinitest = true
						case "minitest-spec":
							idx.hasMinitestSpec = true
						}
					}
				}
			}
			if recv != nil && s.text(recv) == "RSpec" && (method == "describe" || method == "shared_examples" || method == "shared_context" || method == "configure") {
				idx.hasRSpec = true
			}
			if recv == nil && method == "define_method" {
				args := children(field(n, "arguments"))
				if len(args) >= 1 && trimRubySymbol(s.text(args[0])) == "method_missing" {
					if cls := rubyEnclosingClassOrModule(n); cls != nil {
						if cn := s.text(field(cls, "name")); cn != "" {
							idx.methodMissingClasses[cn] = true
						}
					}
				}
			}
		case "class":
			if sc := field(n, "superclass"); sc != nil {
				super := rubySuperclassName(s, sc)
				if isRubyMinitestBase(super) {
					idx.hasMinitest = true
				}
			}
		case "method":
			name := s.text(field(n, "name"))
			if name == "" {
				return true
			}
			if kind(n.Parent()) == "program" {
				idx.localMethods[name] = true
			}
			if name == "method_missing" {
				if cls := rubyEnclosingClassOrModule(n); cls != nil {
					if cn := s.text(field(cls, "name")); cn != "" {
						idx.methodMissingClasses[cn] = true
					}
				}
			}
		}
		return true
	})

	return idx
}

func trimRubySymbol(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, ":") {
		raw = strings.TrimPrefix(raw, ":")
	}
	return trim(raw)
}

func rubySuperclassName(s source, sc *node) string {
	if sc == nil {
		return ""
	}
	for _, c := range children(sc) {
		return strings.TrimPrefix(strings.TrimSpace(s.text(c)), "::")
	}
	return strings.TrimPrefix(strings.TrimSpace(strings.TrimPrefix(s.text(sc), "<")), "::")
}

func isRubyMinitestBase(super string) bool {
	switch super {
	case "Minitest::Test", "MiniTest::Test", "MiniTest::Unit::TestCase", "Minitest::Unit::TestCase",
		"Minitest::Spec", "MiniTest::Spec",
		"Test::Unit::TestCase", "ActiveSupport::TestCase":
		return true
	}
	return false
}

func rubyEnclosingClassOrModule(n *node) *node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if kind(p) == "class" || kind(p) == "module" {
			return p
		}
	}
	return nil
}

func rubyFrameworkLabels(s source, root *node, add func(string)) {
	idx := s.buildRubyImports(root)
	for _, req := range idx.requires {
		if lbl := s.fw.Label(s.lang, req); lbl != "" {
			add(lbl)
		}
	}
	for _, rel := range idx.relativeRequires {
		base := strings.TrimSuffix(filepath.Base(rel), ".rb")
		if lbl := s.fw.Label(s.lang, base); lbl != "" {
			add(lbl)
		}
	}
	if idx.hasRSpec {
		add("rspec")
	}
	if idx.hasMinitest {
		add("minitest")
	}
	if idx.hasMinitestSpec {
		add("minitest-spec")
	}
}

func rubyRelativeImports(s source, root *node) map[string]string {
	out := map[string]string{}
	// Only unconditional top-level require_relative statements establish file
	// imports; requires nested inside methods, blocks, or conditionals do not.
	for _, stmt := range children(root) {
		if kind(stmt) != "call" || field(stmt, "receiver") != nil || s.text(field(stmt, "method")) != "require_relative" {
			continue
		}
		args := children(field(stmt, "arguments"))
		if len(args) != 1 || kind(args[0]) != "string" {
			continue
		}
		rel := trim(s.text(args[0]))
		if rel == "" {
			continue
		}
		target := rel
		if !strings.HasSuffix(target, ".rb") {
			target += ".rb"
		}
		resolved := filepath.ToSlash(filepath.Clean(filepath.Join(filepath.Dir(s.path), target)))
		if resolved != "" {
			out[resolved] = resolved + "\x00*"
		}
	}
	return out
}
