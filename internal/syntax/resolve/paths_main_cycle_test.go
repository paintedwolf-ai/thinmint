package resolve

import "testing"

func TestPackageMainResolutionBoundsCyclesAndPreservesPrecedence(t *testing.T) {
	t.Parallel()

	t.Run("mutual cycle without index stays unresolved", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"a/package.json": `{"main": "../b"}`,
			"b/package.json": `{"main": "../a"}`,
			"use.js":         "import { x } from './a'\nx() // #1\n",
		})
		id := p.Identity(at(t, p, "use.js", "#1", "x"))
		if id.Outcome != Unknown {
			t.Fatalf("expected Unknown identity for cyclic package main without index, got %+v", id)
		}
	})

	t.Run("three-hop cycle without index stays unresolved", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"a/package.json": `{"main": "../b"}`,
			"b/package.json": `{"main": "../c"}`,
			"c/package.json": `{"main": "../a"}`,
			"use.js":         "import { x } from './a'\nx() // #1\n",
		})
		id := p.Identity(at(t, p, "use.js", "#1", "x"))
		if id.Outcome != Unknown {
			t.Fatalf("expected Unknown identity for three-hop cyclic main without index, got %+v", id)
		}
	})

	t.Run("cyclic main falls back to directory index", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"a/package.json": `{"main": "../b"}`,
			"b/package.json": `{"main": "../a"}`,
			"a/index.js":     "export function x() { return 1 }\n",
			"use.js":         "import { x } from './a'\nx() // #1\n",
		})
		id := p.Identity(at(t, p, "use.js", "#1", "x"))
		if id.Outcome != Definite || !id.Decl.Valid() || id.Decl.Tree().Path() != "a/index.js" {
			t.Fatalf("expected fallback to a/index.js, got outcome=%v decl=%v reason=%q", id.Outcome, id.Decl.Valid(), id.Reason)
		}
	})

	t.Run("ordinary file main and index precedence preserved", func(t *testing.T) {
		t.Parallel()
		// 1. Sibling file a.js wins over directory a/package.json main and a/index.js.
		pFile := project(t, nil, map[string]string{
			"a/package.json": `{"main": "./entry.js"}`,
			"a.js":           "export function x() { return 1 }\n",
			"a/entry.js":     "export function x() { return 2 }\n",
			"a/index.js":     "export function x() { return 3 }\n",
			"use.js":         "import { x } from './a'\nx() // #1\n",
		})
		if id := pFile.Identity(at(t, pFile, "use.js", "#1", "x")); id.Outcome != Definite || id.Decl.Tree().Path() != "a.js" {
			t.Fatalf("file precedence: got %+v, want a.js", id)
		}

		// 2. Directory package.json main wins over directory index.js.
		pMain := project(t, nil, map[string]string{
			"a/package.json": `{"main": "./entry.js"}`,
			"a/entry.js":     "export function x() { return 2 }\n",
			"a/index.js":     "export function x() { return 3 }\n",
			"use.js":         "import { x } from './a'\nx() // #1\n",
		})
		if id := pMain.Identity(at(t, pMain, "use.js", "#1", "x")); id.Outcome != Definite || id.Decl.Tree().Path() != "a/entry.js" {
			t.Fatalf("main precedence: got %+v, want a/entry.js", id)
		}

		// 3. Broken acyclic main falls back to directory index.js.
		pFallback := project(t, nil, map[string]string{
			"a/package.json": `{"main": "./missing.js"}`,
			"a/index.js":     "export function x() { return 3 }\n",
			"use.js":         "import { x } from './a'\nx() // #1\n",
		})
		if id := pFallback.Identity(at(t, pFallback, "use.js", "#1", "x")); id.Outcome != Definite || id.Decl.Tree().Path() != "a/index.js" {
			t.Fatalf("broken main fallback: got %+v, want a/index.js", id)
		}
	})
}
