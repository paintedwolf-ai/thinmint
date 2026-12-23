package syntax_test

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	. "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// line prints a tree in one line, with the parts that a node has.
func line(n syntax.Node) string {
	out := strings.Trim(strings.Join(strings.Fields(string(n.Kind())+n.Attributes()), " "), " ")
	for _, p := range n.Parts() {
		var in []string
		for _, c := range n.All(p) {
			in = append(in, line(c))
		}
		out += " " + string(p) + "(" + strings.Join(in, ", ") + ")"
	}
	return out
}

func TestSwiftShapes(t *testing.T) {
	t.Parallel()
	for _, c := range swiftShapes {
		tree, err := syntax.Parse("x.swift", Surface(t, "swift"), []byte(c.src))
		if err != nil {
			t.Fatal(err)
		}
		items := tree.Root().Children()
		if len(items) != 1 {
			t.Errorf("%s: %d items", c.src, len(items))
			continue
		}
		if got := line(items[0]); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.src, got, c.want)
		}
	}
}
