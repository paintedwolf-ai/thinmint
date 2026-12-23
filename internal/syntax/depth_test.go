package syntax

import (
	"runtime/debug"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// around puts an expression where each language allows one.
var around = map[string][2]string{
	"cpp":   {"void f() { x = ", "; }"},
	"cs":    {"class A { void F() { x = ", "; } }"},
	"go":    {"package p\n\nfunc F() { x = ", " }"},
	"java":  {"class A { void f() { x = ", "; } }"},
	"js":    {"x = ", ";"},
	"kt":    {"fun f() { x = ", " }"},
	"php":   {"<?php $x = ", ";"},
	"py":    {"x = ", "\n"},
	"rb":    {"x = ", "\n"},
	"rs":    {"fn f() { x = ", "; }"},
	"swift": {"func f() { x = ", " }"},
	"ts":    {"x = ", ";"},
	"tsx":   {"x = ", ";"},
}

// eachSurface runs a test for every surface that has a mapping.
func eachSurface(t *testing.T, run func(t *testing.T, parse func(expression string) *Tree)) {
	for _, s := range language.Surfaces() {
		if mappings[s.Name+".yaml"] == nil {
			continue
		}
		t.Run(s.Name, func(t *testing.T) {
			w, ok := around[s.Name]
			if !ok {
				t.Fatal("no source to put an expression in")
			}
			run(t, func(expression string) *Tree {
				t.Helper()
				tree, err := Parse("x"+s.Extensions[0], s, []byte(w[0]+expression+w[1]))
				if err != nil {
					t.Fatal(err)
				}
				return tree
			})
		})
	}
}

func depths(t *Tree) (deepest int, cut bool) {
	depth := make([]int, len(t.nodes))
	for i := range t.nodes {
		n := Node{t, int32(i)}
		if p := n.Parent(); p.Valid() {
			depth[i] = depth[p.at] + 1
		}
		deepest = max(deepest, depth[i]+1)
		cut = cut || n.Kind() == Opaque && n.Attr(AttrReason) == tooDeepReason && !n.Has(IsComplete)
	}
	return deepest, cut
}

// Source can nest or chain as deep as a file is long. The tree stays shallow
// enough to recurse over, and says where it stops. With this stack, a walk that
// follows the source down ends the test.
func TestDeepSource(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(32 << 20))
	eachSurface(t, func(t *testing.T, parse func(string) *Tree) {
		n := 100_000
		calls := n
		if t.Name() == "TestDeepSource/java" || t.Name() == "TestDeepSource/rb" {
			calls = 5 * maxDepth // these two grammars take a quadratic time themselves
		}
		not := strings.Repeat("!", n) + "a"
		if t.Name() == "TestDeepSource/swift" { // !! is one operator, of which this language knows no meaning
			not = strings.Repeat("!(", n) + "a" + strings.Repeat(")", n)
		}
		for name, source := range map[string]string{
			"operators": "a" + strings.Repeat("+a", n),
			"calls":     "a" + strings.Repeat("()", calls),
			"members":   "a" + strings.Repeat(".b", n),
			"lists":     strings.Repeat("[", n) + strings.Repeat("]", n),
			"not":       not,
			"brackets":  strings.Repeat("(", n) + "a" + strings.Repeat(")", n),
			"braces":    strings.Repeat("{", n) + strings.Repeat("}", n),
			"unclosed":  strings.Repeat("(", n),
		} {
			tree := parse(source)
			deepest, cut := depths(tree)
			if deepest > maxDepth {
				t.Errorf("%s: %d levels", name, deepest)
			}
			if !cut && len(tree.Losses()) == 0 {
				t.Errorf("%s: %d levels, and nothing says that the tree is incomplete", name, deepest)
			}
		}
	})
}

// The limit cuts nothing that is less deep, and what it cuts is still there up
// to the limit.
func TestDepthLimit(t *testing.T) {
	eachSurface(t, func(t *testing.T, parse func(string) *Tree) {
		if deepest, cut := depths(parse("a" + strings.Repeat("+a", maxDepth/2))); cut || deepest < maxDepth/2 {
			t.Errorf("half the limit: %d levels, cut %v", deepest, cut)
		}
		if deepest, cut := depths(parse("a" + strings.Repeat("+a", 2*maxDepth))); !cut || deepest < maxDepth/2 {
			t.Errorf("twice the limit: %d levels, cut %v", deepest, cut)
		}
	})
}
