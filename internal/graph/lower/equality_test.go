package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// How the result of a call compares with itself follows from the class of the
// object that its function makes, if every way through makes one of that class.
func TestEqualityOfWhatACallMakes(t *testing.T) {
	t.Parallel()
	const plain, own = "class Plain: pass\n", "class Own:\n    def __eq__(self, other): return False\n"
	for name, c := range map[string]struct {
		source string
		want   graph.Equality
	}{
		"a class":                {plain + "def make(on): return Plain()\n", graph.EqualityIdentity},
		"one that defines it":    {own + "def make(on): return Own()\n", graph.EqualityDefined},
		"one whose base does":    {own + "class Below(Own): pass\ndef make(on): return Below()\n", graph.EqualityDefined},
		"through a function":     {plain + "def inner(): return Plain()\ndef make(on): return inner()\n", graph.EqualityIdentity},
		"on two ways":            {plain + "def make(on):\n    if on:\n        return Plain()\n    return Plain()\n", graph.EqualityIdentity},
		"two classes":            {plain + own + "def make(on):\n    if on:\n        return Own()\n    return Plain()\n", graph.EqualityUnknown},
		"nothing on one way":     {plain + "def make(on):\n    if on:\n        return Plain()\n", graph.EqualityUnknown},
		"a generator":            {plain + "def make(on):\n    yield 1\n    return Plain()\n", graph.EqualityUnknown},
		"what it is given":       {"def make(on): return on\n", graph.EqualityUnknown},
		"a base from outside":    {"from lib import Base\nclass Below(Base): pass\ndef make(on): return Below()\n", graph.EqualityUnknown},
		"a decorated function":   {"from lib import mark\n" + plain + "@mark\ndef make(on): return Plain()\n", graph.EqualityUnknown},
		"itself, without an end": {"def make(on): return make(on)\n", graph.EqualityUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			tree, err := syntax.Parse("test_a.py", st.Surface(t, "py"), []byte(c.source+"def test_a(on):\n    value = make(on)\n    assert value == value\n"))
			if err != nil || len(tree.Losses()) > 0 {
				t.Fatal(err, tree.Losses())
			}
			set := frameworks.Builtin()
			tests, _, err := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil).File(tree)
			if err != nil || len(tests) != 1 || len(tests[0].Checks) != 1 || len(tests[0].Checks[0].Operands) != 2 {
				t.Fatalf("%d tests and %v", len(tests), err)
			}
			if got := tests[0].Checks[0].Operands[0].Equality; got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}
