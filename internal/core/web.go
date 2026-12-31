package core

import (
	"encoding/json"
	"maps"
	"os"
	"path"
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

// detectWebConfig walks upward from relFile's directory to root (inclusive)
// and reads the nearest package.json, jest.config.*, vitest.config.*, and
// tsconfig.json using the protected regular-file reader.
// No heuristic substring checks on scripts.
func detectWebConfig(root string) WebConfig {
	return detectWebConfigForFile(root, ".")
}

func detectWebConfigForFile(root, relFile string) WebConfig {
	var cfg WebConfig
	dir := path.Dir(filepath.ToSlash(relFile))
	if dir == "" {
		dir = "."
	}
	for {
		absDir := root
		if dir != "." {
			absDir = filepath.Join(root, filepath.FromSlash(dir))
		}
		entries, err := os.ReadDir(absDir)
		if err == nil {
			for _, e := range entries {
				name := strings.ToLower(e.Name())
				rel := e.Name()
				if dir != "." {
					rel = dir + "/" + e.Name()
				}
				switch {
				case strings.HasPrefix(name, "jest.config."):
					cfg.HasJest = true
				case strings.HasPrefix(name, "vitest.config."):
					cfg.HasVitest = true
				case name == "package.json":
					// Keep searching upward until a file that actually names a runner is found.
					data, err := readRegularFile(root, rel)
					if err != nil {
						continue
					}
					var pkg struct {
						Jest            any               `json:"jest"`
						Dependencies    map[string]string `json:"dependencies"`
						DevDependencies map[string]string `json:"devDependencies"`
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
				case name == "tsconfig.json":
					data, err := readRegularFile(root, rel)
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
		}
		if dir == "." || (cfg.HasJest && cfg.HasVitest) {
			break
		}
		next := path.Dir(dir)
		if next == dir {
			break
		}
		dir = next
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
	if cfg.HasVitest {
		env.expectAliases["expect"] = "vitest"
	} else if cfg.HasJest {
		env.expectAliases["expect"] = "jest"
	}

	for _, item := range root.All(syntax.PartItems) {
		switch item.Kind() {
		case syntax.Import:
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
					if lib == "node:assert" || lib == "chai" {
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
				case origName == "default" && (lib == "node:assert" || lib == "chai"):
					env.assertAliases[local.Name()] = lib
				case origName == "expect" && (lib == "jest" || lib == "vitest" || lib == "chai" || lib == "playwright"):
					env.expectAliases[local.Name()] = lib
				case origName == "assert" && (lib == "chai" || lib == "node:assert"):
					env.assertAliases[local.Name()] = lib
				case origName == "ok" && lib == "node:assert":
					env.assertAliases[local.Name()] = lib
				}
			}
		case syntax.Binding:
			// CommonJS `const assert = require('assert')` and `const assert = require('chai').assert`.
			collectWebRequireBinding(item, &env)
		case syntax.Function, syntax.Class:
			if name := item.Name(); name != "" {
				delete(env.assertAliases, name)
				delete(env.expectAliases, name)
			}
		}
	}
	return env
}

func tryApplyWebRequireBinding(b syntax.Node, env *webEnv) bool {
	val := b.One(syntax.PartValues)
	if !val.Valid() {
		return false
	}
	if matchRequireCall(val) == "" {
		if val.Kind() != syntax.Member || matchRequireCall(val.One(syntax.PartObject)) == "" {
			return false
		}
	}
	collectWebRequireBinding(b, env)
	return true
}

func collectWebRequireBinding(b syntax.Node, env *webEnv) {
	target := b.One(syntax.PartTargets)
	val := b.One(syntax.PartValues)
	if !target.Valid() || !val.Valid() {
		return
	}
	// `const assert = require('node:assert')`
	if lib := matchRequireCall(val); lib != "" {
		if target.Kind() == syntax.Name {
			if lib == "node:assert" || lib == "chai" {
				env.assertAliases[target.Name()] = lib
			}
		} else if target.Kind() == syntax.Pattern {
			for _, part := range target.All(syntax.PartParts) {
				if part.Kind() == syntax.Entry {
					k := part.One(syntax.PartKey)
					v := part.One(syntax.PartValue)
					if k.Valid() && v.Valid() && v.Kind() == syntax.Name {
						switch k.Name() {
						case "expect":
							if lib == "jest" || lib == "vitest" || lib == "chai" || lib == "playwright" {
								env.expectAliases[v.Name()] = lib
							}
						case "assert":
							if lib == "chai" || lib == "node:assert" {
								env.assertAliases[v.Name()] = lib
							}
						case "ok":
							if lib == "node:assert" {
								env.assertAliases[v.Name()] = lib
							}
						}
					}
				} else if part.Kind() == syntax.Name {
					switch part.Name() {
					case "expect":
						if lib == "jest" || lib == "vitest" || lib == "chai" || lib == "playwright" {
							env.expectAliases[part.Name()] = lib
						}
					case "assert":
						if lib == "chai" || lib == "node:assert" {
							env.assertAliases[part.Name()] = lib
						}
					}
				}
			}
		}
		return
	}
	// `const assert = require('chai').assert`
	if val.Kind() == syntax.Member && target.Kind() == syntax.Name {
		obj := val.One(syntax.PartObject)
		member := val.One(syntax.PartName)
		if lib := matchRequireCall(obj); lib != "" && member.Valid() {
			switch member.Name() {
			case "assert":
				if lib == "chai" || lib == "node:assert" {
					env.assertAliases[target.Name()] = lib
				}
			case "expect":
				if lib == "jest" || lib == "vitest" || lib == "chai" || lib == "playwright" {
					env.expectAliases[target.Name()] = lib
				}
			case "strict":
				if lib == "node:assert" {
					env.assertAliases[target.Name()] = lib
				}
			}
		}
	}
}

func matchRequireCall(n syntax.Node) string {
	if !n.Valid() || n.Kind() != syntax.Call {
		return ""
	}
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Name || callee.Name() != "require" {
		return ""
	}
	args := n.All(syntax.PartArguments)
	if len(args) != 1 {
		return ""
	}
	v := argValue(args[0])
	if !v.Valid() || v.Kind() != syntax.Literal || v.Literal().Form != "text" {
		return ""
	}
	return classifyWebModule(v.Literal().Value)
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
	case "@playwright/test":
		return "playwright"
	default:
		return ""
	}
}

func extractWebChecks(tree *syntax.Tree, lang string, cfg WebConfig) []Check {
	root := tree.Root()
	env := collectWebEnv(root, cfg)
	hasVitest := cfg.HasVitest
	for _, lib := range env.expectAliases {
		if lib == "vitest" {
			hasVitest = true
			break
		}
	}
	var out []Check
	tracker := newHandlerTracker()
	w := &webWalker{
		tree:      tree,
		lang:      lang,
		hasVitest: hasVitest,
		tracker:   tracker,
		out:       &out,
	}
	w.walkNode(root, "", env, testScope{})
	out = append(out, tracker.evaluate(tree)...)
	return out
}

type webWalker struct {
	tree      *syntax.Tree
	lang      string
	hasVitest bool
	tracker   *handlerTracker
	out       *[]Check
	localFns  localFnIndex
}

func (w *webWalker) fileLocalFns() localFnIndex {
	if w.localFns == nil {
		w.localFns = collectLocalFns(w.tree.Root())
	}
	return w.localFns
}

func shadowWebTarget(t syntax.Node, env *webEnv) {
	if !t.Valid() {
		return
	}
	switch t.Kind() {
	case syntax.Name:
		delete(env.assertAliases, t.Name())
		delete(env.expectAliases, t.Name())
	case syntax.Entry:
		shadowWebTarget(t.One(syntax.PartValue), env)
	case syntax.Pattern:
		if t.Attr(syntax.AttrForm) == "bind" && t.Name() != "" {
			delete(env.assertAliases, t.Name())
			delete(env.expectAliases, t.Name())
		}
		for _, part := range t.All(syntax.PartParts) {
			shadowWebTarget(part, env)
		}
		if v := t.One(syntax.PartValue); v.Valid() {
			shadowWebTarget(v, env)
		}
	}
}

func isVitestTestCallback(fn syntax.Node) bool {
	arg := fn.Parent()
	if !arg.Valid() || arg.Kind() != syntax.Argument {
		return false
	}
	call := arg.Parent()
	if !call.Valid() || call.Kind() != syntax.Call {
		return false
	}
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return false
	}
	if callee.Kind() == syntax.Name && (callee.Name() == "test" || callee.Name() == "it") {
		return true
	}
	if callee.Kind() == syntax.Call {
		if mc := callee.One(syntax.PartCallee); mc.Valid() && mc.Kind() == syntax.Member {
			obj := mc.One(syntax.PartObject)
			name := mc.One(syntax.PartName)
			return obj.Valid() && obj.Kind() == syntax.Name && (obj.Name() == "test" || obj.Name() == "it") &&
				name.Valid() && name.Name() == "each"
		}
	}
	return false
}

func (w *webWalker) walkNode(n syntax.Node, fnName string, env webEnv, tc testScope) {
	if !n.Valid() {
		return
	}
	switch n.Kind() {
	case syntax.Function, syntax.Lambda:
		name := n.Name()
		if name == "" {
			name = fnName
		}
		fnEnv := webEnv{
			assertAliases: maps.Clone(env.assertAliases),
			expectAliases: maps.Clone(env.expectAliases),
		}
		// Shadow imported/global names if rebound as a parameter (including destructuring patterns).
		// Documented Vitest exception: test("x", ({ expect }) => ...) provides Vitest's real expect.
		isTestCb := isVitestTestCallback(n)
		vitestCb := w.hasVitest && isTestCb
		paramIdx := 0
		for _, p := range n.All(syntax.PartParameters) {
			if p.Kind() != syntax.Parameter {
				continue
			}
			t := p.One(syntax.PartTarget)
			if vitestCb && paramIdx == 0 && t.Valid() && t.Kind() == syntax.Pattern && t.Attr(syntax.AttrForm) == "record" {
				for _, part := range t.All(syntax.PartParts) {
					if part.Kind() == syntax.Entry {
						k := part.One(syntax.PartKey)
						v := part.One(syntax.PartValue)
						keyName := ""
						if k.Valid() {
							if k.Kind() == syntax.Literal {
								keyName = k.Literal().Value
							} else {
								keyName = k.Name()
							}
						}
						if keyName == "expect" && v.Valid() && (v.Kind() == syntax.Name || (v.Kind() == syntax.Pattern && v.Attr(syntax.AttrForm) == "bind")) && v.Name() != "" {
							fnEnv.expectAliases[v.Name()] = "vitest"
							continue
						}
						shadowWebTarget(v, &fnEnv)
						continue
					}
					shadowWebTarget(part, &fnEnv)
				}
			} else {
				shadowWebTarget(t, &fnEnv)
			}
			paramIdx++
		}
		sub := tc
		if isTestCb {
			sub = testScope{testID: w.tracker.newTestID(), testRoot: n}
		} else if tc.testID != 0 {
			sub.inNested = true
		}
		sub.panicScope = tc.panicScope || isInsideExpectArg(n, env)
		if body := n.One(syntax.PartBody); body.Valid() {
			if !sub.panicScope && n.Kind() == syntax.Lambda && body.Kind() != syntax.Block && isTestCb {
				if c, ok := w.matchDiscardedExpectStmt(body, name, fnEnv); ok {
					*w.out = append(*w.out, c)
					return
				}
			}
			w.walkNode(body, name, fnEnv, sub)
		}
		return
	case syntax.Try:
		tryBody := n.One(syntax.PartBody)
		w.walkNode(tryBody, fnName, env, tc)
		for _, h := range n.All(syntax.PartHandlers) {
			if h.Kind() == syntax.Handler && tc.testID != 0 {
				if errName := extractHandlerErrName(h); errName != "" {
					if body := h.One(syntax.PartBody); body.Valid() {
						hi := w.tracker.addHandler(&errorHandler{
							testID:     tc.testID,
							testRoot:   tc.testRoot,
							stmt:       n,
							handler:    h,
							body:       body,
							tryBody:    tryBody,
							errName:    errName,
							lang:       w.lang,
							fnName:     fnName,
							inNestedFn: tc.inNested || tc.active != nil,
						})
						sub := tc
						sub.active = hi
						w.walkNode(body, fnName, env, sub)
						continue
					}
				}
			}
			w.walkNode(h, fnName, env, tc)
		}
		w.walkNode(n.One(syntax.PartFinally), fnName, env, tc)
		return
	case syntax.Block:
		// Clone bindings per block so bindings apply in order from their
		// declaration to the end of the block, and leaving the block restores outer state.
		blockEnv := webEnv{
			assertAliases: maps.Clone(env.assertAliases),
			expectAliases: maps.Clone(env.expectAliases),
		}
		for _, ch := range n.Children() {
			if (ch.Kind() == syntax.Function || ch.Kind() == syntax.Class) && ch.Name() != "" {
				delete(blockEnv.assertAliases, ch.Name())
				delete(blockEnv.expectAliases, ch.Name())
			}
			if !tc.panicScope {
				if c, ok := w.matchDiscardedExpectStmt(ch, fnName, blockEnv); ok {
					*w.out = append(*w.out, c)
					continue
				}
			}
			w.walkNode(ch, fnName, blockEnv, tc)
		}
		return
	case syntax.Binding:
		// Walk RHS before applying the new/shadowing binding in this block.
		for _, v := range n.All(syntax.PartValues) {
			w.walkNode(v, fnName, env, tc)
		}
		if tryApplyWebRequireBinding(n, &env) {
			return
		}
		for _, t := range n.All(syntax.PartTargets) {
			shadowWebTarget(t, &env)
		}
		return
	case syntax.Call:
		if c, ok := w.matchExpectMatcher(n, fnName, env); ok {
			*w.out = append(*w.out, c)
			posErr := tc.active != nil && webExpectReadsErrPositively(n, tc.active.errName)
			w.tracker.recordCheck(tc.testID, n.Span(), tc.active, posErr)
			if webExpectAlwaysFails(n, w.lang) {
				w.tracker.recordFailCall(tc.active, n.Span())
			}
			return
		}
		if c, ok := w.matchAssertCall(n, fnName, env); ok {
			*w.out = append(*w.out, c)
			posErr := tc.active != nil && webAssertReadsErrPositively(n, tc.active.errName)
			w.tracker.recordCheck(tc.testID, n.Span(), tc.active, posErr)
			if webCallFailsTest(n, env) || webAssertAlwaysFailsInHandler(n, w.lang, env, tc.active) {
				w.tracker.recordFailCall(tc.active, n.Span())
			}
			return
		}
		if tc.testID != 0 && isWebTrackerOnlyCheck(n, env, tc.active == nil) {
			w.tracker.recordCheck(tc.testID, n.Span(), tc.active, false)
			if webCallFailsTest(n, env) {
				w.tracker.recordFailCall(tc.active, n.Span())
			}
		}
	}
	for _, ch := range n.Children() {
		w.walkNode(ch, fnName, env, tc)
	}
}

func webCallIsCheckChain(call syntax.Node, env webEnv) bool {
	if !call.Valid() || call.Kind() != syntax.Call {
		return false
	}
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return false
	}
	if callee.Kind() == syntax.Name {
		return strings.HasPrefix(callee.Name(), "assert")
	}
	if callee.Kind() != syntax.Member {
		return false
	}
	cur := callee
	for cur.Valid() && cur.Kind() == syntax.Member {
		if m := cur.One(syntax.PartName); m.Valid() && (strings.HasPrefix(m.Name(), "assert") || m.Name() == "should") {
			return true
		}
		cur = cur.One(syntax.PartObject)
	}
	if !cur.Valid() {
		return false
	}
	if cur.Kind() == syntax.Name && strings.HasPrefix(cur.Name(), "assert") {
		return true
	}
	if cur.Kind() == syntax.Call {
		if ec := cur.One(syntax.PartCallee); ec.Valid() && ec.Kind() == syntax.Name {
			if ec.Name() == "expect" {
				return true
			}
			if _, ok := env.expectAliases[ec.Name()]; ok {
				return true
			}
		}
	}
	return false
}

func webExpectAlwaysFails(call syntax.Node, lang string) bool {
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Member {
		return false
	}
	matcher := callee.One(syntax.PartName)
	obj := callee.One(syntax.PartObject)
	if !matcher.Valid() || matcher.Name() != "toBe" || !obj.Valid() || obj.Kind() != syntax.Call {
		return false
	}
	expectArgs := obj.All(syntax.PartArguments)
	matcherArgs := call.All(syntax.PartArguments)
	if len(expectArgs) == 0 || len(matcherArgs) == 0 {
		return false
	}
	a, b := argValue(expectArgs[0]), argValue(matcherArgs[0])
	return (isLitBool(lang, a, true) && isLitBool(lang, b, false)) ||
		(isLitBool(lang, a, false) && isLitBool(lang, b, true))
}

func webAssertAlwaysFailsInHandler(call syntax.Node, lang string, env webEnv, active *errorHandler) bool {
	if active == nil {
		return false
	}
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return false
	}
	args := call.All(syntax.PartArguments)
	if len(args) == 0 {
		return false
	}
	if callee.Kind() == syntax.Name {
		if _, ok := env.assertAliases[callee.Name()]; ok {
			return isLitBool(lang, argValue(args[0]), false)
		}
		return false
	}
	if callee.Kind() == syntax.Member {
		obj := callee.One(syntax.PartObject)
		name := callee.One(syntax.PartName)
		if !obj.Valid() || obj.Kind() != syntax.Name || !name.Valid() {
			return false
		}
		lib, ok := env.assertAliases[obj.Name()]
		if !ok {
			return false
		}
		switch name.Name() {
		case "ok":
			return isLitBool(lang, argValue(args[0]), false)
		case "ifError":
			v := argValue(args[0])
			return lib == "node:assert" && v.Valid() && v.Kind() == syntax.Name && v.Name() == active.errName
		}
	}
	return false
}

func webCallFailsTest(call syntax.Node, env webEnv) bool {
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return false
	}
	if callee.Kind() == syntax.Name && callee.Name() == "fail" {
		return env.expectAliases["expect"] == "jest"
	}
	if callee.Kind() == syntax.Member {
		obj := callee.One(syntax.PartObject)
		name := callee.One(syntax.PartName)
		if obj.Valid() && obj.Kind() == syntax.Name && name.Valid() {
			if _, ok := env.assertAliases[obj.Name()]; ok && name.Name() == "fail" {
				return true
			}
			if _, ok := env.expectAliases[obj.Name()]; ok && (name.Name() == "fail" || name.Name() == "unreachable") {
				return true
			}
		}
	}
	return false
}

func isWebTrackerOnlyCheck(call syntax.Node, env webEnv, outsideHandler bool) bool {
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return false
	}
	if callee.Kind() == syntax.Name && (callee.Name() == "fail" || callee.Name() == "assert") {
		return true
	}
	if callee.Kind() == syntax.Member {
		obj := callee.One(syntax.PartObject)
		name := callee.One(syntax.PartName)
		if obj.Valid() && obj.Kind() == syntax.Name && name.Valid() {
			if obj.Name() == "assert" {
				return true
			}
			if _, ok := env.expectAliases[obj.Name()]; ok {
				switch name.Name() {
				case "fail", "unreachable", "assertions", "hasAssertions":
					return true
				}
			}
			if obj.Name() == "done" && name.Name() == "fail" {
				return true
			}
			if obj.Name() == "t" && name.Name() == "plan" {
				return true
			}
		}
	}
	return outsideHandler && webCallIsCheckChain(call, env)
}

func (w *webWalker) matchExpectMatcher(call syntax.Node, fnName string, env webEnv) (Check, bool) {
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Member {
		return Check{}, false
	}
	matcherNode := callee.One(syntax.PartName)
	obj := callee.One(syntax.PartObject)
	hasModifier := false
	for obj.Valid() && obj.Kind() == syntax.Member {
		mod := obj.One(syntax.PartName)
		if !mod.Valid() {
			return Check{}, false
		}
		switch mod.Name() {
		case "not", "resolves", "rejects":
			hasModifier = true
		default:
			return Check{}, false
		}
		obj = obj.One(syntax.PartObject)
	}
	if !matcherNode.Valid() || !obj.Valid() || obj.Kind() != syntax.Call {
		return Check{}, false
	}
	expectCallee := obj.One(syntax.PartCallee)
	if !expectCallee.Valid() || expectCallee.Kind() != syntax.Name {
		return Check{}, false
	}
	lib, ok := env.expectAliases[expectCallee.Name()]
	if !ok {
		return Check{}, false
	}
	expectArgs := obj.All(syntax.PartArguments)
	matcher := matcherNode.Name()
	constTrue := false
	constReason := ""
	if !hasModifier && matcher == "toBeTruthy" && len(expectArgs) >= 1 {
		constTrue, constReason = constantTrueForm(w.lang, argValue(expectArgs[0]), false)
	}
	return Check{
		Path:           w.tree.Path(),
		Function:       fnName,
		Span:           call.Span(),
		Text:           w.tree.Source(call.Span()),
		Library:        lib,
		Language:       w.lang,
		ConstantTrue:   constTrue,
		ConstantReason: constReason,
	}, true
}

func (w *webWalker) matchAssertCall(call syntax.Node, fnName string, env webEnv) (Check, bool) {
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return Check{}, false
	}
	args := call.All(syntax.PartArguments)
	if callee.Kind() == syntax.Name {
		lib, ok := env.assertAliases[callee.Name()]
		if !ok {
			return Check{}, false
		}
		constTrue := false
		constReason := ""
		if len(args) >= 1 {
			constTrue, constReason = constantTrueForm(w.lang, argValue(args[0]), hasNonLiteralArg(args[1:]))
		}
		return Check{
			Path:           w.tree.Path(),
			Function:       fnName,
			Span:           call.Span(),
			Text:           w.tree.Source(call.Span()),
			Library:        lib,
			Language:       w.lang,
			ConstantTrue:   constTrue,
			ConstantReason: constReason,
		}, true
	}
	if callee.Kind() == syntax.Member {
		obj := callee.One(syntax.PartObject)
		name := callee.One(syntax.PartName)
		if !obj.Valid() || obj.Kind() != syntax.Name || !name.Valid() {
			return Check{}, false
		}
		lib, ok := env.assertAliases[obj.Name()]
		if !ok {
			return Check{}, false
		}
		constTrue := false
		constReason := ""
		// Only truth tests (`assert(x)`, `assert.ok(x)`) are judged for T405.
		// `chai.assert.isTrue` requires strict `=== true`, not truthiness.
		if name.Name() == "ok" && len(args) >= 1 {
			constTrue, constReason = constantTrueForm(w.lang, argValue(args[0]), hasNonLiteralArg(args[1:]))
		}
		return Check{
			Path:           w.tree.Path(),
			Function:       fnName,
			Span:           call.Span(),
			Text:           w.tree.Source(call.Span()),
			Library:        lib,
			Language:       w.lang,
			ConstantTrue:   constTrue,
			ConstantReason: constReason,
		}, true
	}
	return Check{}, false
}
