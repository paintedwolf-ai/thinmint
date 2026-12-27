package lifecycle

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestLoadedModuleRegistration(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"js", "ts", "tsx"} {
		t.Run(lang, func(t *testing.T) {
			surf := *st.Surface(t, lang)
			surf.Unresolved = ""
			parse := func(name, source string) *syntax.Tree {
				t.Helper()
				tree, err := syntax.Parse(name+"."+lang, &surf, []byte(source))
				if err != nil || len(tree.Losses()) != 0 {
					t.Fatalf("parse %s: %v", source, err)
				}
				return tree
			}
			var support map[string][]byte
			check := func(binding, bridge, want string) {
				t.Helper()
				test := parse("entry.test", binding+"\nrun('sample', t => { t.end() })")
				set := frameworks.Builtin()
				s := New(resolve.New([]*syntax.Tree{test, parse("bridge", bridge)}, support, set, nil), set, nil)
				tests, open, err := s.Discover(test)
				if err != nil || under(tests) != want || want != "" && len(open) != 0 {
					t.Errorf("%s via %s: %q, open %v, err %v; want %q", binding, bridge, under(tests), open, err, want)
				}
			}
			for _, module := range []string{"tape", "node:test"} {
				load := "require('" + module + "')"
				check("const run = "+load, "", "sample runs")
				check("const start = "+load+"; const run = start", "", "sample runs")
				check("const {test: run} = "+load, "", "sample runs")
				check("import * as run from '"+module+"'", "", "")
				check("import run from '"+module+"'", "", "sample runs")
				check("function require(name) { return x=>x }; const run = "+load, "", "")
				check("import * as require from 'require'; const run = "+load, "", "")
				check("import {load as require} from 'other'; const run = "+load, "", "")
				check("import {run} from './bridge'", "export const run = "+load, "sample runs")
				check("const run = require('./bridge')", "module.exports = "+load, "sample runs")
				check("import * as run from './bridge'", "module.exports = "+load, "")
				check("import * as run from './bridge'", "module.exports = "+load+".test", "")
				check("import * as ns from './bridge'; const run = ns.test", "module.exports = "+load, "sample runs")
				check("import run from './bridge'", "module.exports = "+load, "sample runs")
				check("import {run} from './bridge'", "import * as run from '"+module+"'; export {run}", "")
				check("import * as ns from '"+module+"'; let run = "+load+"; if (flag) run = ns", "", "")
				check("import * as ns from '"+module+"'; let run = ns; if (flag) run = "+load, "", "")
				check("let run = "+load+"; run = another", "", "")
				if lang != "js" {
					check("import run = "+load, "", "sample runs")
					check("import type run = "+load, "", "")
				}
			}
			check("const run = require('vitest')", "", "")
			check("const run = require(...'tape')", "", "")
			check("const run = require()", "", "")
			check("const run = require(source)", "", "")
			check("const run = require('tape', extra)", "", "")
			check("const run = require('./bridge')", "module.exports = function(){}", "")
			support = map[string][]byte{"package.json": []byte(`{"name":"tape","exports":{"import":"./esm.js","require":"./cjs.js"}}`)}
			check("const run = require('tape')", "", "")
			if lang != "js" {
				check("import run = require('tape')", "", "")
			}
		})
	}
}
