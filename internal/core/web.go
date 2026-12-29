package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// WebConfig holds project-level test framework declarations that authorize
// importless jest/vitest globals (expect, test, it, describe).
type WebConfig struct {
	HasJest   bool
	HasVitest bool
}

// detectWebConfig checks test configuration files in root for jest or vitest.
func detectWebConfig(root string) WebConfig {
	var cfg WebConfig
	entries, err := os.ReadDir(root)
	if err != nil {
		return cfg
	}
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		switch {
		case strings.HasPrefix(name, "jest.config."):
			cfg.HasJest = true
		case strings.HasPrefix(name, "vitest.config."):
			cfg.HasVitest = true
		case name == "package.json":
			data, err := os.ReadFile(filepath.Join(root, e.Name()))
			if err != nil {
				continue
			}
			var pkg struct {
				Jest            any               `json:"jest"`
				Dependencies    map[string]string `json:"dependencies"`
				DevDependencies map[string]string `json:"devDependencies"`
				Scripts         map[string]string `json:"scripts"`
			}
			if json.Unmarshal(data, &pkg) != nil {
				continue
			}
			if pkg.Jest != nil {
				cfg.HasJest = true
			}
			for _, m := range []map[string]string{pkg.Dependencies, pkg.DevDependencies} {
				if _, ok := m["jest"]; ok {
					cfg.HasJest = true
				}
				if _, ok := m["vitest"]; ok {
					cfg.HasVitest = true
				}
			}
			for _, sc := range pkg.Scripts {
				if strings.Contains(sc, "jest") {
					cfg.HasJest = true
				}
				if strings.Contains(sc, "vitest") {
					cfg.HasVitest = true
				}
			}
		case name == "tsconfig.json":
			data, err := os.ReadFile(filepath.Join(root, e.Name()))
			if err != nil {
				continue
			}
			var ts struct {
				CompilerOptions struct {
					Types []string `json:"types"`
				} `json:"compilerOptions"`
			}
			if json.Unmarshal(data, &ts) != nil {
				continue
			}
			for _, t := range ts.CompilerOptions.Types {
				switch strings.ToLower(t) {
				case "jest":
					cfg.HasJest = true
				case "vitest", "vitest/globals":
					cfg.HasVitest = true
				}
			}
		}
	}
	return cfg
}

type webEnv struct {
	assertAliases map[string]string // local name -> "node:assert" or "chai"
	expectAliases map[string]string // local name -> "jest" | "vitest" | "chai"
}

func collectWebEnv(root syntax.Node, cfg WebConfig) webEnv {
	env := webEnv{
		assertAliases: map[string]string{},
		expectAliases: map[string]string{},
	}
	// Importless jest/vitest globals only when declared in project config.
	if cfg.HasVitest {
		env.expectAliases["expect"] = "vitest"
	} else if cfg.HasJest {
		env.expectAliases["expect"] = "jest"
	}

	for _, item := range root.All(syntax.PartItems) {
		if item.Kind() != syntax.Import {
			continue
		}
		mod := ""
		if p := item.One(syntax.PartPath); p.Valid() && p.Kind() == syntax.Literal {
			mod = p.Literal().Value
		}
		lib := classifyWebModule(mod)
		if lib == "" {
			continue
		}
		form := item.Attr(syntax.AttrForm)
		if form == "whole" || form == "default" {
			for _, entry := range item.All(syntax.PartNames) {
				local := entry.One(syntax.PartValue)
				if !local.Valid() || local.Kind() != syntax.Name {
					continue
				}
				if lib == "node:assert" {
					env.assertAliases[local.Name()] = lib
				}
			}
			continue
		}
		for _, entry := range item.All(syntax.PartNames) {
			if entry.Kind() != syntax.Entry {
				continue
			}
			orig := entry.One(syntax.PartKey)
			local := entry.One(syntax.PartValue)
			if !local.Valid() || local.Kind() != syntax.Name {
				continue
			}
			origName := local.Name()
			if orig.Valid() && orig.Kind() == syntax.Name {
				origName = orig.Name()
			}
			switch {
			case origName == "default" && lib == "node:assert":
				env.assertAliases[local.Name()] = lib
			case origName == "default" && lib == "chai":
				env.assertAliases[local.Name()] = lib
			case origName == "expect" && (lib == "jest" || lib == "vitest" || lib == "chai"):
				env.expectAliases[local.Name()] = lib
			case origName == "assert" && (lib == "chai" || lib == "node:assert"):
				env.assertAliases[local.Name()] = lib
			case origName == "ok" && lib == "node:assert":
				env.assertAliases[local.Name()] = lib
			}
		}
	}
	return env
}

func classifyWebModule(mod string) string {
	switch mod {
	case "node:assert", "node:assert/strict", "assert", "assert/strict":
		return "node:assert"
	case "chai":
		return "chai"
	case "@jest/globals", "jest":
		return "jest"
	case "vitest":
		return "vitest"
	default:
		return ""
	}
}

func extractWebChecks(tree *syntax.Tree, lang string, cfg WebConfig) []Check {
	root := tree.Root()
	env := collectWebEnv(root, cfg)
	var out []Check
	w := &webWalker{
		tree: tree,
		lang: lang,
		env:  env,
		out:  &out,
	}
	w.walkNode(root, "")
	return out
}

type webWalker struct {
	tree *syntax.Tree
	lang string
	env  webEnv
	out  *[]Check
}

func (w *webWalker) walkNode(n syntax.Node, fnName string) {
	if !n.Valid() {
		return
	}
	switch n.Kind() {
	case syntax.Function:
		name := n.Name()
		if name == "" {
			name = fnName
		}
		if body := n.One(syntax.PartBody); body.Valid() {
			w.walkNode(body, name)
		}
		return
	case syntax.Call:
		if c, ok := w.matchExpectMatcher(n, fnName); ok {
			*w.out = append(*w.out, c)
			return
		}
		if c, ok := w.matchAssertCall(n, fnName); ok {
			*w.out = append(*w.out, c)
			return
		}
	}
	for _, ch := range n.Children() {
		w.walkNode(ch, fnName)
	}
}

// matchExpectMatcher recognizes `expect(actual).toBe(expected)` / `.toEqual` / `.toStrictEqual` / `.toBeTruthy()`.
func (w *webWalker) matchExpectMatcher(call syntax.Node, fnName string) (Check, bool) {
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Member {
		return Check{}, false
	}
	matcherNode := callee.One(syntax.PartName)
	obj := callee.One(syntax.PartObject)
	if !matcherNode.Valid() || !obj.Valid() || obj.Kind() != syntax.Call {
		return Check{}, false
	}
	expectCallee := obj.One(syntax.PartCallee)
	if !expectCallee.Valid() || expectCallee.Kind() != syntax.Name {
		return Check{}, false
	}
	lib, ok := w.env.expectAliases[expectCallee.Name()]
	if !ok {
		return Check{}, false
	}
	expectArgs := obj.All(syntax.PartArguments)
	matcherArgs := call.All(syntax.PartArguments)
	matcher := matcherNode.Name()
	constTrue := false
	switch matcher {
	case "toBeTruthy":
		if len(expectArgs) >= 1 {
			constTrue = isConstantTrue(w.lang, argValue(expectArgs[0]), false)
		}
	case "toBe", "toEqual", "toStrictEqual":
		if len(expectArgs) >= 1 && len(matcherArgs) >= 1 {
			constTrue = literalEqual(w.lang, argValue(expectArgs[0]), argValue(matcherArgs[0]))
		}
	}
	return Check{
		Path:         w.tree.Path(),
		Function:     fnName,
		Span:         call.Span(),
		Text:         w.tree.Source(call.Span()),
		Library:      lib,
		Language:     w.lang,
		ConstantTrue: constTrue,
	}, true
}

// matchAssertCall recognizes `assert(x)`, `assert.ok(x)`, `assert.equal(a, b)`, `assert.strictEqual(a, b)`, etc.
func (w *webWalker) matchAssertCall(call syntax.Node, fnName string) (Check, bool) {
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return Check{}, false
	}
	args := call.All(syntax.PartArguments)
	if callee.Kind() == syntax.Name {
		lib, ok := w.env.assertAliases[callee.Name()]
		if !ok {
			return Check{}, false
		}
		constTrue := false
		if len(args) >= 1 {
			constTrue = isConstantTrue(w.lang, argValue(args[0]), hasNonLiteralArg(args[1:]))
		}
		return Check{
			Path:         w.tree.Path(),
			Function:     fnName,
			Span:         call.Span(),
			Text:         w.tree.Source(call.Span()),
			Library:      lib,
			Language:     w.lang,
			ConstantTrue: constTrue,
		}, true
	}
	if callee.Kind() == syntax.Member {
		obj := callee.One(syntax.PartObject)
		name := callee.One(syntax.PartName)
		if !obj.Valid() || obj.Kind() != syntax.Name || !name.Valid() {
			return Check{}, false
		}
		lib, ok := w.env.assertAliases[obj.Name()]
		if !ok {
			return Check{}, false
		}
		constTrue := false
		switch name.Name() {
		case "ok", "isTrue":
			if len(args) >= 1 {
				constTrue = isConstantTrue(w.lang, argValue(args[0]), hasNonLiteralArg(args[1:]))
			}
		case "equal", "strictEqual", "deepEqual", "deepStrictEqual":
			if len(args) >= 2 {
				constTrue = literalEqual(w.lang, argValue(args[0]), argValue(args[1]))
			}
		case "notEqual", "notStrictEqual", "notDeepEqual", "notDeepStrictEqual":
			if len(args) >= 2 {
				constTrue = literalNotEqual(w.lang, argValue(args[0]), argValue(args[1]))
			}
		}
		return Check{
			Path:         w.tree.Path(),
			Function:     fnName,
			Span:         call.Span(),
			Text:         w.tree.Source(call.Span()),
			Library:      lib,
			Language:     w.lang,
			ConstantTrue: constTrue,
		}, true
	}
	return Check{}, false
}
