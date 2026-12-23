package conformance_test

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// without lists, for a surface, the facts that its language cannot have, with
// the reason.
var without = map[string]map[string]string{
	"py": {
		"Region.SettledUnknown": "Python starts code beside the test by a call, and no table has a row for one",
		"Test.Elsewhere":        noPart,
		"Test.HasSubtests":      noPart,
		"Value.TestingHandle":   "Python has no object that a test gets to fail through",
	},
	"go": {
		"Check.ExpectedFailures":    "Go expects a panic by its value and not by a type",
		"Loop.Truncating":           noPairs,
		"Operation.AsyncResponse":   "Go has no calls that wait to be awaited",
		"Operation.Configuration":   noDouble,
		"Operation.FailureTypes":    "Go throws a value, and its type is not looked at",
		"Operation.Replacement":     noDouble,
		"Test.MayNotFit":            "the compiler counts the values that an assignment gets",
		"Test.Parameters":           "a row of Go is an element of a loop, or an input that the engine makes",
		"Value.Awaited":             "Go has no calls that wait to be awaited",
		"Value.Double":              noDouble,
		"Value.DoubleAutoMembers":   noDouble,
		"Value.DoubleConfigured":    noDouble,
		"Value.IterKind":            noPairs,
		"Value.IterSources":         noPairs,
		"ValueSemantics.ApproxKind": "a tolerance of Go is an argument of the check and no value",
		"ValueSemantics.NeedsKey":   "a key that a map of Go does not have gives the zero value",
	},
}

const (
	noPart   = "no table has a row by which a test of Python starts another"
	noPairs  = "no table has a row for a function of Go that goes through several values side by side"
	noDouble = "a double of testify is a type that the test declares, and no row makes one"
)

// TestLoweringGivesEveryFact guards the readers of facts. One that lowering
// never sets reads as a no, so a rule that needs it would find nothing and say
// nothing. The examples of the rules and the pairs show what a finished surface
// must give. Set THINMINT_CORE_SURFACE to see one that is not finished.
func TestLoweringGivesEveryFact(t *testing.T) {
	surfaces := finished
	if only := os.Getenv("THINMINT_CORE_SURFACE"); only != "" {
		surfaces = map[string]bool{only: true}
	}
	bySurface := map[string]*given{}
	for surface, sources := range allSources(t) {
		if !surfaces[surface] {
			continue
		}
		bySurface[surface] = &given{fields: map[string]bool{}, seen: map[any]bool{}}
		for _, files := range sources {
			bySurface[surface].example(t, files)
		}
	}
	for surface := range surfaces {
		g := bySurface[surface]
		if g == nil {
			t.Errorf("%s has no example", surface)
			continue
		}
		var names []string
		for name := range g.fields {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			set, reason := g.fields[name], without[surface][name]
			switch {
			case set && !graph.Given(name) && !graph.GivenInPart(name):
				t.Errorf("%s: %s is given, so its readers need no unknown", surface, name)
			case set && reason != "":
				t.Errorf("%s: %s is given, and the list says %q", surface, name, reason)
			case !set && reason == "" && (graph.Given(name) || graph.GivenInPart(name)):
				t.Errorf("%s: no example gives %s", surface, name)
			}
		}
	}
}

// given collects the exported fields of the facts, and whether one was set.
type given struct {
	fields map[string]bool
	seen   map[any]bool
}

// allSources lists for each surface the files of the examples and the pairs, and
// those that are written for these tests.
func allSources(t *testing.T) map[string][]map[string]string {
	t.Helper()
	out := map[string][]map[string]string{}
	for _, r := range pairPlan(t).Rules {
		for _, ex := range r.Examples {
			out[ex.Surface] = append(out[ex.Surface], ex.Files)
		}
	}
	for _, o := range loadPairs(t) {
		for _, p := range o.Pairs {
			for _, c := range p.cases() {
				out[p.Surface] = append(out[p.Surface], c.files)
			}
		}
	}
	for surface, more := range spoken {
		out[surface] = append(out[surface], more...)
	}
	return out
}

func (g *given) example(t *testing.T, files map[string]string) {
	x := index.New(nil, nil)
	for path, text := range files {
		if err := x.Add(query.NormalizeExamplePath(path), []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	open := x.Open()
	for path := range files {
		for _, test := range open.Tests(query.NormalizeExamplePath(path)) {
			g.walk(reflect.ValueOf(test))
		}
	}
}

func (g *given) walk(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() || g.seen[v.Interface()] {
			return
		}
		g.seen[v.Interface()] = true
		g.walk(v.Elem())
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			g.walk(v.Index(i))
		}
	case reflect.Map:
		for i := v.MapRange(); i.Next(); {
			g.walk(i.Key())
			g.walk(i.Value())
		}
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if !f.IsExported() {
				continue
			}
			if !f.Anonymous {
				name := v.Type().Name() + "." + f.Name
				g.fields[name] = g.fields[name] || !v.Field(i).IsZero()
			}
			g.walk(v.Field(i))
		}
	}
}

// unsaid lists, for a surface, the words of the facts that lowering never says
// there, each with the reason. A rule may ask for one only where the language or
// its libraries have no such thing.
var unsaid = map[string]map[string]string{
	"py": {
		"CheckVariant expect_type":     "Python has no check that only a type checker makes",
		"CheckVariant pattern_message": noRow,
		"CheckVariant snapshot":        noRow,
		"OperatorKind variant":         "Python has no variants",
		"ValueType array":              listType,
		"ValueType pattern":            "Python has no literal of a pattern",
		"ValueType symbol":             "Python has no symbols",
		"RegionKind detached":          "Python starts code beside the test by a call, and no table has a row for one",
	},
	"go": {
		"CheckVariant expect_type":     "Go has no check that only a type checker makes",
		"CheckVariant pattern_message": noRow,
		"CheckVariant snapshot":        noRow,
		"OperatorKind variant":         "Go has no variants",
		"ValueType array":              listType,
		"ValueType bytes":              "Go has no literal of bytes",
		"ValueType pattern":            "Go has no literal of a pattern",
		"ValueType symbol":             "Go has no symbols",
		"RegionKind handler":           "Go has no handlers, and code that recovers is a deferred call",
		"QuantifierKind all":           "the standard library has no function that asks this of every element",
	},
}

const (
	noRow    = "no table has a row that says it, and no rule asks for it"
	listType = "lowering gives no type to a value of which only a list type is declared, and that reads as unknown"
)

// spoken are sources for words that the examples and pairs do not need.
var spoken = map[string][]map[string]string{
	"py": {
		{"test_a.py": `import pytest
from unittest.mock import AsyncMock

from lib import fetch
from shop import price


def test_caught():
    with pytest.raises(ValueError) as e:
        price(0)
    assert str(e.value) == "zero"


def test_not_awaited():
    load = AsyncMock(return_value=5)
    got = load()
    assert got == 5


@pytest.mark.asyncio
async def test_awaited():
    assert await fetch() == price(1)
`, "shop.py": `def price(x):
    if x == 0:
        raise ValueError("zero")
    return x * 2


rate = = 2
`},
		{"test_a.py": `import unittest


class TestA(unittest.TestCase):
    def test_a(self):
        got = compute()
        self.assertLessEqual(got, 3)
        self.assertRegex(str(got), "^1")
`},
		{"test_a.py": `def test_a():
    text = str(compute())
    assert text.startswith("a")
    assert text.endswith("c")
    assert text != b"abc"
    for x in fetch():
        if x:
            continue
        assert x == 0
`},
		{"test_a.py": `def test_a():
    got = = compute()
    return
    assert got == 1
`},
	},
	"go": {
		{"a_test.go": `package a

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/suite"
)

type PriceSuite struct{ suite.Suite }

func (s *PriceSuite) TestPrice() { s.Equal(4, price(2)) }

func TestPrices(t *testing.T) { suite.Run(t, new(PriceSuite)) }

func TestA(t *testing.T) {
	rates := map[string]int{}
	rates["a"] = 1
	assert.Equal(t, 2, price(rates["a"]), "the price of a")
}
`, "price.go": `package a

func price(x int) int { return x * 2 }

var rate = = 2
`},
		{"a_test.go": `package a

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestA(t *testing.T) {
	want := map[string]int{"a": 1}
	assert.Regexp(t, regexp.MustCompile("^a"), compute())
	assert.Greater(t, compute(), want["a"])
	assert.True(t, true)
	assert.True(t, compute() == 1 || true)
	assert.Panics(t, func() { compute() })
	t.Cleanup(func() { compute() })
	for _, x := range fetch() {
		if x == 1 {
			continue
		}
		if x == 2 {
			break
		}
		assert.Equal(t, 3, x)
	}
}

func TestB(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("no panic")
		}
	}()
	go func() { compute() }()
	panic(fetch())
}
`},
		{"a_test.go": `package a

import (
	"testing"

	"github.com/stretchr/testify/mock"
)

type store struct{ mock.Mock }

func TestA(t *testing.T) {
	s := new(store)
	s.On("Put", 1).Return(nil)
	run(s)
	s.AssertCalled(t, "Put", 1)
	s.AssertNumberOfCalls(t, "Put", 1)
}
`},
	},
}

// TestLoweringSaysEveryWord guards the closed lists that rules choose from. A
// rule that asks for a word that lowering never says would find nothing and say
// nothing. The examples of the rules and the pairs show what a finished surface
// must say.
func TestLoweringSaysEveryWord(t *testing.T) {
	surfaces := finished
	if only := os.Getenv("THINMINT_CORE_SURFACE"); only != "" {
		surfaces = map[string]bool{only: true}
	}
	sources := allSources(t)
	ask := map[string]bool{}
	for _, asks := range pairPlan(t).Words() {
		fact, word, _ := strings.Cut(asks, " ")
		for _, list := range engine.Registry().Facts[fact] {
			ask[list+" "+word] = true
		}
	}
	for surface := range surfaces {
		for word, reason := range unsaid[surface] {
			if ask[word] && (reason == noRow || reason == listType) {
				t.Errorf("%s: a rule asks for %s, and the list says %q", surface, word, reason)
			}
		}
		said := words{said: map[string]bool{}, seen: map[any]bool{}}
		for _, files := range sources[surface] {
			r, err := readCore(files)
			if err != nil {
				t.Fatal(err)
			}
			for _, tests := range r.tests {
				said.walk(reflect.ValueOf(tests))
			}
		}
		for word := range said.said {
			if name, ok := strings.CutPrefix(word, "ValueType "); ok && name != "" && !slices.Contains(graph.ValueTypes(), name) {
				t.Errorf("%s: a value has the type %q, which no reader knows", surface, name)
			}
		}
		for _, word := range asked() {
			reason := unsaid[surface][word]
			if said.said[word] == (reason == "") {
				continue
			}
			if reason != "" {
				t.Errorf("%s: %s is said, and the list says %q", surface, word, reason)
			} else {
				t.Errorf("%s: no example says %s", surface, word)
			}
		}
	}
}

// asked lists the words that a rule can ask for. A shape is asked by the engine.
func asked() []string {
	var out []string
	for list, words := range engine.Registry().Choices {
		if slices.Contains([]string{"OperatorKind", "CheckVariant", "QuantifierKind", "RegionKind", "ExitKind", "FlowKind", "UnknownExtent"}, list) {
			for _, w := range words {
				out = append(out, list+" "+w)
			}
		}
	}
	for _, s := range []graph.ShapeKind{graph.SequenceLiteral, graph.MappingLiteral, graph.IndexAccess} {
		out = append(out, fmt.Sprint("ShapeKind ", s))
	}
	for _, word := range graph.ValueTypes() {
		out = append(out, "ValueType "+word)
	}
	slices.Sort(out)
	return out
}

// words collects the words that facts say.
type words struct {
	said map[string]bool
	seen map[any]bool
}

func (w words) walk(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() || w.seen[v.Interface()] {
			return
		}
		w.seen[v.Interface()] = true
		w.note(v.Interface())
		w.walk(v.Elem())
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			w.walk(v.Index(i))
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				w.walk(v.Field(i))
			}
		}
	}
}

func (w words) note(fact any) {
	switch f := fact.(type) {
	case *graph.Check:
		w.said["OperatorKind "+f.Kind], w.said["CheckVariant "+f.Variant] = true, true
	case *graph.Region:
		w.said["RegionKind "+f.Kind] = true
	case *graph.Exit:
		w.said["ExitKind "+f.Kind] = true
	case *graph.FlowEdge:
		w.said["FlowKind "+f.Kind] = true
	case *graph.Unknown:
		w.said["UnknownExtent "+map[graph.Extent]string{graph.CallExtent: "call", graph.VariableExtent: "variable", graph.ConstructExtent: "construct", graph.DeclarationExtent: "declaration"}[f.Extent]] = true
	case *graph.Value:
		w.said["ValueType "+f.Type] = true
		if f.Kind == "quantifier" {
			w.said["QuantifierKind "+f.Name] = true
		}
		w.said[fmt.Sprint("ShapeKind ", f.ShapeKind)] = true
	}
}
