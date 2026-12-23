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

const jestTest = `import {expect} from "@jest/globals";
import {Base} from "acme";
class Box { size = 0; }
class Small extends Box { depth = 0; }
class Busy { size = 0; asymmetricMatch(o: unknown): boolean { return true; } }
class Late extends Busy { depth = 0; }
class Far extends Base { size = 0; }
const three = 3;
function count(): number { return 3; }
function test(x: unknown, box: Box, text: string, other: unknown) {
  HERE;
}
`

const mockkTest = `package shop
import io.mockk.verify
fun count(): Int = 3
fun test(m: Shop, n: Int) {
    HERE
}
`

// typed gets the names of a framework from what a file imports, and everything else
// from the resolver.
type typed struct {
	Names
	program *resolve.Program
}

func (w typed) Identity(n syntax.Node) resolve.Identity {
	if id := w.Names.Identity(n); id.Outcome != resolve.Unknown {
		return id
	}
	return w.program.Identity(n)
}
func (w typed) Constant(n syntax.Node) (resolve.Constant, bool) { return w.program.Constant(n) }
func (w typed) Type(n syntax.Node) resolve.Identity             { return w.program.Type(n) }
func (w typed) Kinds(n syntax.Node) ([]string, []resolve.Assumption) {
	return w.program.Kinds(n)
}
func (w typed) Declares(class syntax.Node) []syntax.Node { return w.program.Declares(class) }
func (w typed) Lineage(class syntax.Node) ([]syntax.Node, []resolve.Base, []resolve.Assumption) {
	return w.program.Lineage(class)
}

// TestAssumesNoMatcher reads values that are made in place and whose types show that
// they are no matchers, and others that could be one.
func TestAssumesNoMatcher(t *testing.T) {
	t.Parallel()
	names := map[string]Names{
		"ts": through("ts", "", "@jest/globals"),
		"kt": extended("kt", "io.mockk", "io.mockk.MockKVerificationScope", "io.mockk.MockKMatcherScope"),
	}
	for _, c := range []struct {
		surface, file, source string
		assumed               bool
	}{
		{"ts", jestTest, `expect(x).toEqual(3)`, false},
		{"ts", jestTest, `expect(x).toEqual(three)`, false},
		{"ts", jestTest, `expect(x).toEqual("a" + "b")`, false},
		{"ts", jestTest, `expect(x).toEqual([3])`, false},
		{"ts", jestTest, `expect(x).toEqual(new Box())`, false},
		{"ts", jestTest, `expect(x).toEqual(new Small())`, false},
		{"ts", jestTest, `expect(x).toEqual(new Busy())`, true},
		{"ts", jestTest, `expect(x).toEqual(new Late())`, true},
		{"ts", jestTest, `expect(x).toEqual(new Far())`, true},
		{"ts", jestTest, `expect(x).toEqual(new Base())`, true},
		{"ts", jestTest, `expect(x).toEqual(other)`, true},
		{"ts", jestTest, `expect(x).toEqual(text)`, true},
		{"ts", jestTest, `expect(x).toEqual(box)`, true},
		{"ts", jestTest, `expect(x).toEqual(count())`, true},
		{"kt", mockkTest, `verify { m.save(3) }`, false},
		{"kt", mockkTest, `verify { m.save(count()) }`, true},
		{"kt", mockkTest, `verify { m.save(n) }`, true},
	} {
		set := frameworks.Builtin()
		tree, err := syntax.Parse("shop/x."+c.surface, st.Surface(t, c.surface), []byte(strings.Replace(c.file, "HERE", c.source, 1)))
		if err != nil {
			t.Fatal(err)
		}
		p := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
		if failed := p.Failed(); len(failed)+len(tree.Losses()) > 0 {
			t.Fatalf("the file is not linked: %v %v", failed, tree.Losses())
		}
		e, ok := Read(Context{Program: typed{names[c.surface], p}, Set: set}, expressionAt(tree.Root(), strings.Index(c.file, "HERE")))
		if !ok || len(e.Steps) == 0 || e.Steps[len(e.Steps)-1].Row.Effect != "check" {
			t.Errorf("%s: not read: %+v", c.source, e)
			continue
		}
		s := e.Steps[len(e.Steps)-1]
		if len(s.Gaps)+len(s.Unknown) > 0 {
			t.Errorf("%s: %v %v", c.source, s.Gaps, s.Unknown)
		}
		if got := slices.ContainsFunc(s.Assumed, func(a resolve.Assumption) bool { return a.Reason == NoMatcher }); got != c.assumed {
			t.Errorf("%s: assumes that it is no matcher: %v", c.source, got)
			for _, a := range s.Assumed {
				constant, ok := p.Constant(a.At)
				kinds, _ := p.Kinds(a.At)
				t.Logf("%s %s: %+v, type %+v, kinds %v, constant %v %v", a.At.Kind(), a.Reason, p.Identity(a.At), p.Type(a.At), kinds, ok, constant.Literal)
			}
		}
	}
}

// loaded is a program that knows types only if some file is loaded.
type loaded struct{ fake }

var onLoad = []resolve.Assumption{{Reason: resolve.FileLoaded, Name: "shop"}}

func (loaded) Kinds(n syntax.Node) ([]string, []resolve.Assumption) {
	if n.Kind() == syntax.Call && n.One(syntax.PartCallee).Name() == "made" {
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
		"value that could be a matcher": {then(on("chain.expect", x()), "matches", on("m.is", st.Call(st.Name("made")))), true},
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
	one := st.File(t, st.Surface(t, "py"), "x", on("call.differs", num("3"), st.Call(st.Name("made")))).Root().One(syntax.PartItems)
	f, relied := Facts(Context{Program: loaded{}, Set: load(t)}, one)
	if f.Type(0); len(relied()) != 0 {
		t.Errorf("the type of a number relies on %v", relied())
	}
	if f.Type(1); !slices.Equal(relied(), onLoad) {
		t.Errorf("the type of the call relies on %v", relied())
	}
}
