package resolve

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

type needed struct {
	path, source string
	has, without []string
}

func checkNeeds(t *testing.T, tracked []string, support map[string]string, cases []needed) {
	t.Helper()
	data := map[string][]byte{}
	for name, text := range support {
		if !Support(name) {
			t.Errorf("%s is not read", name)
		}
		tracked, data[name] = append(tracked, name), []byte(text)
	}
	files := NewFiles(tracked, data)
	for _, c := range cases {
		tree, err := syntax.Parse(c.path, surfaceOf(c.path), []byte(c.source))
		if err != nil {
			t.Fatal(err)
		}
		got := files.Needs(tree)
		for _, name := range c.has {
			if !slices.Contains(got, name) {
				t.Errorf("%s: %q needs %s, got %v", c.path, c.source, name, got)
			}
		}
		for _, name := range c.without {
			if slices.Contains(got, name) {
				t.Errorf("%s: %q does not need %s, got %v", c.path, c.source, name, got)
			}
		}
	}
}

func TestNeeds(t *testing.T) {
	t.Parallel()
	checkNeeds(t, []string{
		"cart/cart.go", "cart/sum.go", "cart/cart_test.go", "other/other.go",
		"shop/__init__.py", "shop/tax.py", "shop/cart.py", "tests/test_cart.py", "tests/conftest.py",
	}, map[string]string{"go.mod": "module example.com/shop\n"}, []needed{
		{"cart/cart_test.go", "package cart\nimport \"fmt\"\n", []string{"cart/cart.go", "cart/sum.go"}, []string{"other/other.go"}},
		{"cart/cart_test.go", "package cart\nimport \"example.com/shop/other\"\n", []string{"cart/cart.go", "other/other.go"}, nil},
		{"tests/test_cart.py", "from shop.cart import total\n", []string{"shop/cart.py", "shop/__init__.py"}, []string{"shop/tax.py"}},
		{"tests/test_cart.py", "from shop import tax\n", []string{"shop/tax.py", "shop/__init__.py"}, []string{"shop/cart.py"}},
		// Text with a slash is no name of a module, and can lead back to its package.
		{"tests/test_cart.py", "import shop\nshop.tax\nsplit('/', './', '../shop')\n", []string{"shop/tax.py"}, []string{"shop/cart.py"}},
	})
}

func TestNeedsOfPackagesInTheSameCheckout(t *testing.T) {
	t.Parallel()
	files := []string{
		"packages/core/src/index.ts", "packages/core/src/query.ts", "packages/react/src/use.tsx", "packages/react/src/use.test.ts",
		"app/lib/price.ts", "app/deep/tax.ts", "app/page.ts",
	}
	core := []string{"packages/core/src/index.ts", "packages/core/src/query.ts"}
	test := "packages/react/src/use.test.ts"
	for _, manifest := range []string{"@shop/core", "core"} {
		checkNeeds(t, slices.Clone(files), map[string]string{"packages/core/package.json": `{"name": "` + manifest + `"}`}, []needed{
			{test, "import { q } from '" + manifest + "'\n", core, []string{"packages/react/src/use.tsx"}},
			{test, "import { q } from '" + manifest + "/query'\n", core, nil},
			{test, "const q = require('" + manifest + "')\n", core, nil},
			{test, "jest.mock('" + manifest + "')\n", core, nil},
			{test, "import { q } from '" + manifest + "-tools'\n", nil, core},
			{test, "import { q } from './use'\n", []string{"packages/react/src/use.tsx"}, core},
			{test, "jest.mock('./use')\n", []string{"packages/react/src/use.tsx"}, core},
		})
	}
	config := `{ // comments and a last comma are allowed
	  "compilerOptions": {"baseUrl": "./app", "paths": {"#money": ["lib/price.ts"], "@app/*": ["deep/*"],}},
	}`
	checkNeeds(t, slices.Clone(files), map[string]string{"tsconfig.json": config}, []needed{
		{"app/page.ts", "import { p } from '#money'\n", []string{"app/lib/price.ts"}, []string{"app/deep/tax.ts"}},
		{"app/page.ts", "import { p } from '@app/tax.js'\n", []string{"app/deep/tax.ts"}, []string{"app/lib/price.ts"}},
	})
	// What the configuration of a bundler maps is not known. The end of the path says enough.
	checkNeeds(t, slices.Clone(files), nil, []needed{
		{"app/page.ts", "import { p } from '@/lib/price'\n", []string{"app/lib/price.ts"}, []string{"app/deep/tax.ts"}},
		{"app/page.ts", "import { p } from 'lib/price'\n", []string{"app/lib/price.ts"}, []string{"app/deep/tax.ts"}},
		{"app/page.ts", "import { p } from 'react'\n", nil, files},
	})
}
