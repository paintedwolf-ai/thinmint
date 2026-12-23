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

const mockTest = `package shop

import (
	"github.com/acme/acme"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
)

const three = 3

type Box struct{ size int }
type Small struct {
	Box
	depth int
}
type Busy struct{ size int }
type Late struct{ Busy }
type Far struct{ acme.Base }
type Store struct{ mock.Mock }

func (b Busy) Matches(x any) bool { return true }
func count() int                  { return 3 }
func float32(n int) int           { return n }

func check(m *Store, box Box, text string, other any, s *suite.Suite) {
	m.On("Get", HERE)
}
`

// TestAssumesNoMatcher reads values that are made in place and whose types show that
// they are no matchers, and others that could be one.
func TestAssumesNoMatcher(t *testing.T) {
	t.Parallel()
	set := frameworks.Builtin()
	for source, assumed := range map[string]bool{
		`3`:              false,
		`three`:          false,
		`"a" + "b"`:      false,
		`[]int{3}`:       false,
		`Box{size: 1}`:   false,
		`&Box{size: 1}`:  false,
		`new(Box)`:       false,
		`Small{}`:        false,
		`int64(count())`: false,
		`Busy{}`:         true,
		`&Late{}`:        true,
		`Far{}`:          true,
		`acme.Base{}`:    true,
		`other`:          true,
		`text`:           true,
		`box`:            true,
		`count()`:        true,
		`s.T()`:          true, // a row says its type, and not that it is no matcher
		`acme.Three()`:   true,
		`any(count())`:   true,
		`float32(3)`:     true, // a function of the project that hides the type
	} {
		tree, err := syntax.Parse("shop_test.go", st.Surface(t, "go"), []byte(strings.Replace(mockTest, "HERE", source, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if len(tree.Losses()) > 0 {
			t.Fatalf("%s does not parse", source)
		}
		p := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
		e, ok := Read(Context{Program: p, Set: set}, expressionAt(tree.Root(), strings.Index(mockTest, "m.On(")))
		if !ok || len(e.Steps) == 0 || e.Steps[len(e.Steps)-1].Row.Effect != "check" {
			t.Errorf("%s: not read: %+v", source, e)
			continue
		}
		s := e.Steps[len(e.Steps)-1]
		if len(s.Gaps)+len(s.Unknown) > 0 {
			t.Errorf("%s: %v %v", source, s.Gaps, s.Unknown)
		}
		if got := slices.ContainsFunc(s.Assumed, func(a resolve.Assumption) bool { return a.Reason == NoMatcher }); got != assumed {
			t.Errorf("%s: assumes that it is no matcher: %v", source, got)
		}
	}
}

// loaded is a program that knows types only if some file is loaded.
type loaded struct{ fake }

var onLoad = []resolve.Assumption{{Reason: resolve.FileLoaded, Name: "shop"}}

func (loaded) Kinds(n syntax.Node) ([]string, []resolve.Assumption) {
	callee := n.One(syntax.PartCallee)
	if callee.Valid() && callee.Kind() == syntax.Member {
		callee = callee.One(syntax.PartName)
	}
	if n.Kind() == syntax.Call && callee.Name() == "made" {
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
		"value of a type outside":     {then(on("chain.expect", x()), "matches", on("m.is", on("call.made"))), true},
		"value of a function unknown": {then(on("chain.expect", x()), "matches", on("m.is", st.Call(st.Name("made")))), false}, // its type does not count
		"value whose type is written": {then(on("chain.expect", x()), "matches", on("m.is", text("y"))), false},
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
