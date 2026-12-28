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
