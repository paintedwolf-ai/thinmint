package syntax

import (
	"slices"
	"strings"
	"testing"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func readWith(t *testing.T, file string, left int, source string) *Draft {
	t.Helper()
	m, err := mappings[file]()
	if err != nil {
		t.Fatal(err)
	}
	c := &converter{mapping: m, source: []byte(source), budget: &parseBudget{work: left, bytes: arrayLimit}, parser: ts.NewParser()}
	defer c.parser.Close()
	if err := c.parser.SetLanguage(m.grammar.language); err != nil {
		t.Fatal(err)
	}
	root, err := c.parse(c.source)
	if err != nil {
		t.Fatal(err)
	}
	return c.convert(root)[0]
}

func each(d *Draft, visit func(*Draft)) {
	visit(d)
	for _, children := range d.Parts {
		for _, x := range children {
			each(x, visit)
		}
	}
}

// A reference to a function is not a read of what the function returns.
func TestFunctionReferencesAreCallable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		file, before, after string
		sources             map[string]bool
	}{
		{"java.yaml", "class A { void f() { g(", "); } }", map[string]bool{"x::ready": true, "T::new": true, "x.ready": false}},
		{"kt.yaml", "fun f() { g(", ") }", map[string]bool{"x::ready": true, "::ready": true, "x.ready": false, "ready": false}},
	} {
		for source, want := range tc.sources {
			got := false
			each(readWith(t, tc.file, leastWork, tc.before+source+tc.after), func(d *Draft) { got = got || slices.Contains(d.Flags, IsCallable) })
			if got != want {
				t.Errorf("%s: %s: got %v", tc.file, source, got)
			}
		}
	}
}

// A test runner that takes only public methods must see what the language
// assumes when nothing is written.
func TestPublicFollowsTheLanguage(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]bool{
		"java.yaml class A { public void f() {} }":             true,
		"java.yaml class A { void f() {} }":                    false,
		"java.yaml class A { protected void f() {} }":          false,
		"java.yaml interface A { void f(); }":                  true,
		"java.yaml interface A { private void f() {} }":        false,
		"kt.yaml class A { fun f() {} }":                       true,
		"kt.yaml class A { public fun f() {} }":                true,
		"kt.yaml class A { internal fun f() {} }":              false,
		"kt.yaml class A { protected fun f() {} }":             false,
		"cs.yaml class A { public void F() {} }":               true,
		"cs.yaml class A { void F() {} }":                      false,
		"cs.yaml class A { internal void F() {} }":             false,
		"cs.yaml interface A { void F(); }":                    true,
		"cs.yaml interface A { private void F() {} }":          false,
		"php.yaml <?php class A { function f() {} }":           true,
		"php.yaml <?php class A { public function f() {} }":    true,
		"php.yaml <?php class A { protected function f() {} }": false,
		"php.yaml <?php class A { private function f() {} }":   false,
	} {
		file, text, _ := strings.Cut(source, " ")
		found := false
		each(readWith(t, file, leastWork, text), func(d *Draft) {
			if d.Kind == Function {
				found = true
				if got := slices.Contains(d.Flags, IsPublic); got != want {
					t.Errorf("%s: got %v", source, got)
				}
			}
		})
		if !found {
			t.Errorf("%s: no function", source)
		}
	}
}

// Records are equal by what they hold and other instances by identity.
func TestRecordsHaveEqualMembers(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]bool{
		"java.yaml record P(int x) {}":                 true,
		"java.yaml class P { int x; }":                 false,
		"kt.yaml data class P(val x: Int)":             true,
		"kt.yaml @JvmInline value class P(val x: Int)": true,
		"cs.yaml record P(int X);":                     true,
		"cs.yaml struct P { int X; }":                  true,
		"cs.yaml class P { int X; }":                   false,
		"kt.yaml open class P(val x: Int)":             false,
	} {
		file, text, _ := strings.Cut(source, " ")
		got := false
		each(readWith(t, file, leastWork, text), func(d *Draft) { got = got || slices.Contains(d.Flags, IsEqualMembers) })
		if got != want {
			t.Errorf("%s: got %v", source, got)
		}
	}
}

// A macro inside a macro is read once at each depth, whatever its tokens are.
func TestNestedMacrosGrowWithTheSource(t *testing.T) {
	t.Parallel()
	for _, around := range [][2]string{{"a!(", ")"}, {"a!((", ") if x)"}, {"a!(x => ", ")"}, {"a!(k: ", ", b)"}} {
		size := func(depth int) (n int) {
			source := "fn f() { " + strings.Repeat(around[0], depth) + "1" + strings.Repeat(around[1], depth) + "; }"
			each(readWith(t, "rs.yaml", leastWork, source), func(*Draft) { n++ })
			return n
		}
		if few, many := size(8), size(16); many > 3*few {
			t.Errorf("%s: %d nodes at depth 8 and %d at 16", around[0], few, many)
		}
	}
}

// Past the limit the tokens are kept, and nobody can take them for the whole.
func TestParsingAgainHasALimit(t *testing.T) {
	t.Parallel()
	const source = "fn f() { a!(1, g(2)); }"
	read := func(left int) (reasons []string) {
		root := readWith(t, "rs.yaml", left, source)
		each(root, func(d *Draft) {
			if d.Kind == Opaque {
				reasons = append(reasons, d.Attrs[AttrReason])
				if new(treeSize).settle(d) {
					t.Error("the tokens count as complete")
				}
			}
		})
		return reasons
	}
	if got := read(leastWork); got != nil {
		t.Errorf("within the limit: got %q", got)
	}
	if got := read(parseWork + len(source)); !slices.Contains(got, overWork) {
		t.Errorf("past the limit: got %q", got)
	}
}
