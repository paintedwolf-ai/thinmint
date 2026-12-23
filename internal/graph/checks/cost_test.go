package checks

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// BenchmarkRead reads one call again and again, as the walk of a test does.
func BenchmarkRead(b *testing.B) {
	for _, c := range []struct{ name, surface, file, source string }{
		{"assert", "py", "import pytest\n\ndef test_it(x):\n    HERE\n", "assert x.f == 1"},
		{"approx", "py", "import pytest\n\ndef test_it(x):\n    assert x.f == HERE\n", "pytest.approx(3, abs=y)"},
		{"no row", "py", "import shop\n\ndef test_it(x):\n    HERE\n", "shop.price(x, 1)"},
		{"testify", "go", "package p\n\nimport (\n\t\"testing\"\n\n\t\"github.com/stretchr/testify/assert\"\n)\n\nfunc TestIt(t *testing.T) {\n\tHERE\n}\n", "assert.Equal(t, 1, f(2))"},
	} {
		b.Run(c.name, func(b *testing.B) {
			set, s := frameworks.Builtin(), st.Surface(b, c.surface)
			tree, err := syntax.Parse("x"+s.Extensions[0], s, []byte(strings.Replace(c.file, "HERE", c.source, 1)))
			if err != nil {
				b.Fatal(err)
			}
			in := Context{Program: resolve.New([]*syntax.Tree{tree}, nil, set, nil), Set: set}
			call := expressionAt(tree.Root(), strings.Index(c.file, "HERE"))
			if !call.Valid() {
				b.Fatal("no call there")
			}
			b.ReportAllocs()
			for b.Loop() {
				Read(in, call)
			}
		})
	}
}
