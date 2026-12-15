package graph

import (
	"os"
	"strings"
	"testing"
)

// The default test supplies the compiler's lexical decision explicitly.
// An external trusted TypeScript installation also exercises byte conversion.
func TestTypeScriptCallIdentity(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, suffix := range []string{"", ".map(fn)", "(arg)"} {
			t.Run(ext+suffix, func(t *testing.T) {
				name := "client.test." + ext
				source := `import {make} from "./factory";it("🦊",()=>{const build=make; expect(build(2)` + suffix + `).toBe(3)})`
				idx := Index{TypeScript: os.Getenv("THINMINT_TEST_TYPESCRIPT")}
				for path, code := range map[string]string{name: source, "factory." + ext: "export function make(n){return n+1}"} {
					if err := idx.Add(path, []byte(code)); err != nil {
						t.Fatal(err)
					}
				}
				if idx.TypeScript != "" {
					if err := idx.BindTypeScript(); err != nil {
						t.Fatal(err)
					}
				} else {
					start := strings.Index(source, "build(2)")
					m := idx.files[name]
					m.tsTargets = map[tsCall]string{{start, start + len("build(2)")}: "make"}
					idx.files[name] = m
				}
				test := idx.Lowerer(nil)(name)[0]
				call := test.Checks[0].Operands[0]
				if call.Origin == nil || (call.Origin.Target != "") != (suffix == "") {
					t.Errorf("incorrect target for %s: %+v", call.Raw, call.Origin)
				}
			})
		}
	}
}
