package lower

import "testing"

func TestLoadedAssertion(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"js", "ts", "tsx"} {
		for _, module := range []string{"assert", "node:assert", "assert/strict", "node:assert/strict"} {
			t.Run(lang+"/"+module, func(t *testing.T) {
				check := func(binding, call string, want int) {
					t.Helper()
					g := branchTest(t, lang, "loaded.test."+lang, "import {it} from 'vitest'\n"+binding+"\nit('unit',()=>{ "+call+" })")
					if len(g.Checks) != want {
						t.Fatalf("%s %s: %d checks, want %d", binding, call, len(g.Checks), want)
					}
					for _, c := range g.Checks {
						if c.Kind != "constant" || len(c.Operands) != 1 || !c.Fatal {
							t.Errorf("%s %s: want a fatal constant check on one value, got %+v", binding, call, c)
						}
					}
				}
				load := "const verify = require('" + module + "')"
				check(load, "verify(true)", 1)
				check(load, "verify.ok(true)", 1)
				check("import * as verify from '"+module+"'", "verify(true)", 0)
				check("import * as verify from '"+module+"'", "verify.ok(true)", 1)
				check("import {read as require} from 'external'; "+load, "verify(true)", 0)
			})
		}
	}
}

func TestImportedVitestChecks(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, runner := range []string{"vitest", "vite-plus/test"} {
			g := branchTest(t, ext, "example.test."+ext, `import {it, expect as check, assert} from '`+runner+`'
it('reads', () => {
    check(read()).toBe(3)
    assert.isOk(available())
    {
        const check = () => ({toBe() {}})
        check(read()).toBe(4)
    }
})`)
			if len(g.Checks) != 2 || g.Checks[0].Line != 3 || g.Checks[0].Kind != "identity" ||
				g.Checks[0].Variant != "same_value" || !g.Checks[0].Fatal ||
				g.Checks[1].Line != 4 || g.Checks[1].Kind != "truthy" {
				t.Errorf("%s %s: expected only the imported identity and truth checks, got %+v", ext, runner, g.Checks)
			}
		}
	}
}
