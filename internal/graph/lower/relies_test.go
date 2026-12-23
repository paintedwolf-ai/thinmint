package lower

import (
	"fmt"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// TestSubtestRelianceOwnership exercises the real subtest.run path through
// Lowerer.noting for: (1) subtest without captured writes (does not leak to
// parent, and parent reading the same assumption later still records it),
// (2) subtest with captured writes (propagates to parent), and (3) nested
// child subtests.
func TestSubtestRelianceOwnership(t *testing.T) {
	// Python package with wildcard import produces resolver assumptions on name lookup.
	// Use Go t.Run subtests with an external package import whose package name is assumed.
	source := `package demo

import (
	"testing"
	"example.com/ext/alpha"
	"example.com/ext/beta"
	"example.com/ext/gamma"
)

func TestParent(t *testing.T) {
	// Subtest without captured writes: beta assumption must not leak to parent.
	t.Run("no-write", func(t *testing.T) {
		_ = beta.Work()
	})
	// Subtest with captured write: gamma assumption must propagate to parent.
	x := 0
	t.Run("with-write", func(t *testing.T) {
		x = 1
		_ = gamma.Work()
	})
	// Nested child subtests: inner without write stays isolated; outer reads alpha.
	t.Run("outer", func(t *testing.T) {
		t.Run("inner-no-write", func(t *testing.T) {
			_ = alpha.Work()
		})
		_ = x
	})
	// Parent reading beta after no-write subtest must still record beta's assumption.
	_ = beta.Work()
}
`
	surface, ok := language.ForPath("demo_test.go")
	if !ok {
		t.Fatal("missing go surface")
	}
	tree, err := syntax.Parse("demo_test.go", surface, []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	set := frameworks.Builtin()
	prog := resolve.New([]*syntax.Tree{tree}, map[string][]byte{"go.mod": []byte("module demo\n")}, set, nil)
	l := New(prog, set, map[string][]byte{"go.mod": []byte("module demo\n")})
	tests, _, err := l.File(tree)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*graph.Test{}
	for _, tc := range tests {
		byName[tc.Name] = tc
	}
	hasName := func(tc *graph.Test, name string) bool {
		if tc == nil {
			return false
		}
		return slices.ContainsFunc(tc.Assumed, func(a graph.Assumption) bool { return a.Name == name })
	}

	parent := byName["TestParent"]
	noWrite := byName["TestParent/no-write"]
	withWrite := byName["TestParent/with-write"]
	outer := byName["TestParent/outer"]
	inner := byName["TestParent/outer/inner-no-write"]
	for _, want := range []string{"TestParent", "TestParent/no-write", "TestParent/with-write", "TestParent/outer", "TestParent/outer/inner-no-write"} {
		if byName[want] == nil {
			t.Fatalf("missing lowered test %q (got %v)", want, slices.Collect(func(yield func(string) bool) {
				for k := range byName {
					if !yield(k) {
						return
					}
				}
			}))
		}
	}

	if !hasName(noWrite, "beta") {
		t.Errorf("no-write subtest missing beta assumption: %v", noWrite.Assumed)
	}
	if !hasName(withWrite, "gamma") {
		t.Errorf("with-write subtest missing gamma assumption: %v", withWrite.Assumed)
	}
	if !hasName(inner, "alpha") {
		t.Errorf("inner-no-write subtest missing alpha assumption: %v", inner.Assumed)
	}
	if hasName(outer, "alpha") {
		t.Errorf("outer subtest leaked alpha assumption from inner-no-write: %v", outer.Assumed)
	}
	if hasName(parent, "alpha") {
		t.Errorf("parent leaked alpha assumption from nested inner-no-write: %v", parent.Assumed)
	}
	if !hasName(parent, "gamma") {
		t.Errorf("parent missing gamma assumption propagated from with-write: %v", parent.Assumed)
	}
	if !hasName(parent, "beta") {
		t.Errorf("parent missing beta assumption read after no-write subtest (seen map stale?): %v", parent.Assumed)
	}
}

func BenchmarkRelianceAdd(b *testing.B) {
	for _, n := range []int{16, 256, 2048} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			items := make([]resolve.Assumption, n)
			for i := range n {
				items[i] = resolve.Assumption{Reason: resolve.SetsElsewhere, Name: fmt.Sprintf("a%d", i)}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				var r reliance
				for i := range n {
					r.add(items[i], items[i])
				}
			}
		})
	}
}
