package checks

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

const hamcrestTest = `package shop;
import static org.hamcrest.MatcherAssert.assertThat;
import static org.hamcrest.Matchers.is;
class Box { int size; }
class Small extends Box { int depth; }
class Busy { int size; boolean matches(Object o) { return true; } }
class Late extends Busy { int depth; }
class Far extends com.acme.Base { int size; }
interface Shape { int SIDES = 3; }
class ShopTest {
  Box made() { return null; }
  void test(Object x, Box box, Shape shape, String text, Object any) {
    HERE;
  }
}
`

const mockkTest = `package shop
import io.mockk.verify
fun count(): Int = 3
fun test(m: Shop, n: Int) {
    HERE
}
`

// typed gets the names of a framework from what a file imports, and the types from
// the resolver.
type typed struct {
	Names
	program *resolve.Program
}

func (w typed) Type(n syntax.Node) resolve.Identity { return w.program.Type(n) }
func (w typed) Kinds(n syntax.Node) ([]string, []resolve.Assumption) {
	return w.program.Kinds(n)
}
func (w typed) Declares(class syntax.Node) []syntax.Node { return w.program.Declares(class) }
func (w typed) Lineage(class syntax.Node) ([]syntax.Node, []resolve.Base, []resolve.Assumption) {
	return w.program.Lineage(class)
}

// TestAssumesNoMatcher reads values whose types show that they are no matchers,
// and others that a matcher could still be.
func TestAssumesNoMatcher(t *testing.T) {
	t.Parallel()
	names := map[string]Names{
		"java": through("java", "", "org.hamcrest.MatcherAssert", "org.hamcrest.Matchers"),
		"kt":   extended("kt", "io.mockk", "io.mockk.MockKVerificationScope", "io.mockk.MockKMatcherScope"),
	}
	for _, c := range []struct {
		surface, file, source string
		assumed               bool
	}{
		{"java", hamcrestTest, `assertThat(x, is(3))`, false},
		{"java", hamcrestTest, `assertThat(x, is(text))`, false},
		{"java", hamcrestTest, `assertThat(x, is(new Box()))`, false},
		{"java", hamcrestTest, `assertThat(x, is(new Small()))`, false},
		{"java", hamcrestTest, `assertThat(x, is(box))`, false},
		{"java", hamcrestTest, `assertThat(x, is(made()))`, false},
		{"java", hamcrestTest, `assertThat(x, is(any))`, true},
		{"java", hamcrestTest, `assertThat(x, is(shape))`, true},
		{"java", hamcrestTest, `assertThat(x, is(new Busy()))`, true},
		{"java", hamcrestTest, `assertThat(x, is(new Late()))`, true},
		{"java", hamcrestTest, `assertThat(x, is(new Far()))`, true},
		{"java", hamcrestTest, `assertThat(x, is(new com.acme.Box()))`, true},
		// The result of any() has the type of the argument that it stands for.
		{"kt", mockkTest, `verify { m.save(3) }`, false},
		{"kt", mockkTest, `verify { m.save(count()) }`, true},
		{"kt", mockkTest, `verify { m.save(n) }`, true},
	} {
		set := frameworks.Builtin()
		tree, err := syntax.Parse("shop/x."+c.surface, st.Surface(t, c.surface), []byte(strings.Replace(c.file, "HERE", c.source, 1)))
		if err != nil {
			t.Fatal(err)
		}
		e, ok := Read(Context{Program: typed{names[c.surface], resolve.New([]*syntax.Tree{tree}, nil, set, nil)}, Set: set}, expressionAt(tree.Root(), strings.Index(c.file, "HERE")))
		if !ok || len(e.Steps) != 1 {
			t.Errorf("%s: not read: %+v", c.source, e)
			continue
		}
		s := e.Steps[0]
		if len(s.Gaps)+len(s.Unknown) > 0 {
			t.Errorf("%s: %v %v", c.source, s.Gaps, s.Unknown)
		}
		if got := slices.ContainsFunc(s.Assumed, func(a resolve.Assumption) bool { return a.Reason == NoMatcher }); got != c.assumed {
			t.Errorf("%s: assumes that it is no matcher: %v", c.source, got)
		}
	}
}

// loaded is a program that knows types only if some file is loaded.
type loaded struct{ fake }

var onLoad = []resolve.Assumption{{Reason: resolve.FileLoaded, Name: "shop"}}

func (loaded) Kinds(n syntax.Node) ([]string, []resolve.Assumption) {
	if n.Kind() == syntax.Name && n.Name() == "y" {
		return []string{"text"}, onLoad
	}
	return fake{}.Kinds(n)
}

// TestReliesOnTheResolver follows what the resolver assumes to the step whose
// reading uses the answer, and to no other.
func TestReliesOnTheResolver(t *testing.T) {
	t.Parallel()
	x := func() draft { return st.Name("x") }
	for name, c := range map[string]struct {
		source draft
		want   bool
	}{
		"value that could be a matcher": {then(on("chain.expect", x()), "matches", on("m.is", st.Name("y"))), true},
		"value whose type is written":   {then(on("chain.expect", x()), "matches", on("m.is", text("y"))), false},
	} {
		tree := st.File(t, st.Surface(t, "py"), "x", c.source)
		e, ok := Read(Context{Program: loaded{}, Set: load(t)}, tree.Root().One(syntax.PartItems))
		if !ok || len(e.Steps) == 0 {
			t.Fatalf("%s: not read", name)
		}
		if got := slices.Contains(e.Steps[len(e.Steps)-1].Assumed, onLoad[0]); got != c.want {
			t.Errorf("%s: relies on the file: %v", name, got)
		}
	}
	one := st.File(t, st.Surface(t, "py"), "x", on("call.differs", num("3"), st.Name("y"))).Root().One(syntax.PartItems)
	f, relied := Facts(Context{Program: loaded{}, Set: load(t)}, one)
	if f.Type(0); len(relied()) != 0 {
		t.Errorf("the type of a number relies on %v", relied())
	}
	if f.Type(1); !slices.Equal(relied(), onLoad) {
		t.Errorf("the type of y relies on %v", relied())
	}
}
