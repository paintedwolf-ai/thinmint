package lower

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// counting counts the names that are looked up, and gives up when they are too many.
type counting struct {
	meanings
	asked *int
	most  int
}

func (c counting) Identity(n syntax.Node) resolve.Identity {
	if *c.asked++; *c.asked > c.most {
		panic("too many questions")
	}
	return c.meanings.Identity(n)
}

// Every value is asked about once, however many ways lead to it. Only two variables
// that change places double the ways with each branch; one that may be set adds one.
func TestValuesThatManyWaysLeadTo(t *testing.T) {
	for name, line := range map[string]string{
		"two that change places": "\tif given() {\n\t\ta, b = b, a\n\t}\n",
		"one that may be set":    "\tif given() {\n\t\ta = other\n\t}\n",
	} {
		source := "package a\n\nimport \"testing\"\n\ntype box struct{ n int }\n\nvar first, other box\n\nfunc TestA(t *testing.T) {\n\ta, b := first, other\n" +
			strings.Repeat(line, 40) + "\ta.n = 1\n\tif b.n == 1 {\n\t\tt.Fatal()\n\t}\n}\n"
		surface, _ := language.ForPath("a_test.go")
		tree, err := syntax.Parse("a_test.go", surface, []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		set := frameworks.Builtin()
		l := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
		asked, scan := 0, l.scan
		l = with(counting{l.meanings, &asked, 20000})
		l.scan = scan
		tests, _, err := l.File(tree)
		if err != nil || len(tests) != 1 {
			t.Fatalf("%s: %d tests and %v", name, len(tests), err)
		}
		t.Logf("%s: %d names looked up", name, asked)
		if asked > 20000 {
			t.Errorf("%s: more than 20000 names looked up", name)
		}
	}
}
