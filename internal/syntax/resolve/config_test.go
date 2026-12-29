package resolve

import (
	"fmt"
	"testing"
)

func TestSharedConfigurationBases(t *testing.T) {
	cost := func(depth int) float64 {
		support := map[string][]byte{"tsconfig0.json": []byte(`{"compilerOptions":{"baseUrl":"./src"}}`)}
		for i := 1; i <= depth; i++ {
			support[fmt.Sprintf("tsconfig%d.json", i)] = []byte(fmt.Sprintf(`{"extends":["./tsconfig%d", "./tsconfig%d"]}`, i-1, max(i-2, 0)))
		}
		top := fmt.Sprintf("tsconfig%d.json", depth)
		if got := newPaths(nil, support, false).configs[top].base; got != "src" {
			t.Fatalf("inherited base = %q", got)
		}
		return testing.AllocsPerRun(3, func() { newPaths(nil, support, false) })
	}
	small, large := cost(10), cost(20)
	if large > 3*small {
		t.Errorf("doubling shared configurations raised allocations from %.0f to %.0f", small, large)
	}
}

func TestPackageSearchIndexes(t *testing.T) {
	files := map[string]string{
		"src/fees.js": "export function fee() { return 1 }",
		"use.js":      "import {fee} from './src/fees'\nfee() // #1\n",
	}
	trees, support := parsed(t, files)
	unread := []string{"other/fees.py"}
	p := New(trees, support, nil, unread)
	if p.paths.byBase != nil || p.paths.byFolder != nil {
		t.Error("relative imports retained package search indexes")
	}
	expect(t, p, "use.js", []want{{"#1", "fee", "fees.js:1 function"}})

	files["use.py"] = "from fees import fee\nfee() #1\n"
	files["src/fees.py"] = "def fee(): return 2\n"
	trees, support = parsed(t, files)
	p = New(trees, support, nil, nil)
	expect(t, p, "use.py", []want{{"#1", "fee", "fees.py:1 function assumed"}})

	p = New(trees, support, nil, unread)
	expect(t, p, "use.py", []want{{"#1", "fee", "unknown"}})
	expect(t, p, "use.js", []want{{"#1", "fee", "fees.js:1 function"}})
}

func TestConfigPathsInheritance(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		child string
		want  string
	}{
		"missing paths inherits parent": {
			child: `{"extends": "./tsconfig.base.json"}`,
			want:  "parent.ts:1 function",
		},
		"empty paths clears parent": {
			child: `{"extends": "./tsconfig.base.json", "compilerOptions": {"paths": {}}}`,
			want:  "external @app/mod.fee",
		},
		"replaced paths overrides parent": {
			child: `{"extends": "./tsconfig.base.json", "compilerOptions": {"paths": {"@app/*": ["./child/*"]}}}`,
			want:  "mod.ts:1 function",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{
				"tsconfig.base.json": `{"compilerOptions": {"paths": {"@app/*": ["./base/*"]}}}`,
				"tsconfig.json":      tc.child,
				"base/mod.ts":        "export function fee() { return 1 }\n",
				"child/mod.ts":       "export function fee() { return 2 }\n",
				"use.ts":             "import {fee} from '@app/mod'\nfee() // #1\n",
			}
			// Rename base/mod.ts to distinguish parent vs child clearly.
			files["base/parent.ts"] = files["base/mod.ts"]
			delete(files, "base/mod.ts")
			files["tsconfig.base.json"] = `{"compilerOptions": {"paths": {"@app/mod": ["./base/parent.ts"]}}}`
			p := project(t, nil, files)
			expect(t, p, "use.ts", []want{{"#1", "fee", tc.want}})
		})
	}
}
