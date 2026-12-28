package conformance_test

import (
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

var webUnsaid = map[string]string{
	"OperatorKind prefix":  "a replaceable String prototype leaves startsWith identity unproven",
	"OperatorKind suffix":  "a replaceable String prototype leaves endsWith identity unproven",
	"OperatorKind variant": "no enum pattern matcher is registered",
	"RegionKind detached":  "tasks start with ordinary calls",
	"QuantifierKind all":   "no row proves the identity of Array.prototype.every",
	"QuantifierKind any":   "no row identifies the receiver of Array.prototype.some",
}

// unsaid lists the facts each surface cannot emit with the built-in tables.
var unsaid = map[string]map[string]string{
	"js":  webUnsaid,
	"ts":  webUnsaid,
	"tsx": webUnsaid,
	"rs": {
		"CheckVariant same_value":  "Rust does not use ECMAScript SameValue",
		"OperatorKind variant":     "built-in patterns lower to presence, equality or an unresolved condition",
		"OperatorKind interaction": "no Rust mock verification table is registered",
		"OperatorKind pattern":     "no Rust regex assertion is registered",
		"QuantifierKind all":       "no row proves which iterator implements Iterator::all",
		"QuantifierKind any":       "no row resolves Iterator::any",
		"RegionKind cleanup":       "no defer or finally statement, and Drop is not a test hook",
		"RegionKind handler":       "the ? operator propagates failure and catch_unwind takes a protected body without a handler block",
		"RegionKind detached":      "threads start with ordinary calls",
		"OperatorKind identity":    "Rust equality uses PartialEq and the bundled macros do not assert pointer identity",
	},
	"py": {
		"CheckVariant same_value": "the is operator tests object identity",
		"OperatorKind variant":    "Python has no variants",
		"RegionKind detached":     "Python starts code beside the test by a call, and no table has a row for one",
	},
	"go": {
		"CheckVariant same_value": "Testify Same compares pointers",
		"OperatorKind variant":    "Go has no variants",
		"RegionKind handler":      "Go has no handlers, and code that recovers is a deferred call",
		"QuantifierKind all":      "the standard library has no function that asks this of every element",
	},
}

func webWords(ext string) []map[string]string {
	return []map[string]string{{
		"words.test." + ext: `import { test, expect } from 'vitest'
import { assert } from 'chai'

test('bounds', () => {
    const x = measure()
    assert(x !== null)
    expect(x).not.toStrictEqual(0)
    assert(x >= 1)
    assert(x <= 5)
    assert(x < 6)
})

test('items', () => {
    expect(true).toBeTruthy()
    const items = fetchItems()
    for (const item of items) {
        if (item.hidden) continue
        if (item.done) break
        expect(item.error).toBeFalsy()
        expect(item.name).not.toMatch(/bad/)
    }
})

test.skipIf(disabled())('resource', () => {
    try {
        expect(read()).toMatch(/ok/)
    } finally {
        close()
    }
})

test.each(rows())('row', row => expect(row).toBeTruthy())
`,
		"partial.test." + ext: `import { test, expect } from 'vitest'

test('partial', () => {
    const x = = read()
    expect(x).toBeTruthy()
})
`,
	}}
}

// spoken are sources for words that the examples and pairs do not need.
var spoken = map[string][]map[string]string{
	"js":  webWords("js"),
	"ts":  webWords("ts"),
	"tsx": webWords("tsx"),
	"rs": {
		{"src/lib.rs": `#[test]
fn ranges() {
    assert!(true);
    assert!(std::env::args().len() > 0 || true);
    assert!(!"abc".contains("!"));
    let rows = std::env::args().collect::<Vec<_>>();
    assert!(rows.len() <= 5);
    assert!(rows.len() < 6);
    for row in rows {
        if row.is_empty() { continue; }
        if row == "end" { break; }
    }
}

#[test]
fn alternative() {
    let value = std::env::args().next();
    assert!(!matches!(value, None));
}
`},
	},
	"py": {
		{"test_a.py": `import unittest


class TestA(unittest.TestCase):
    def test_a(self):
        got = compute()
        self.assertLessEqual(got, 3)
        self.assertIs(got, self)
        self.assertRegex(str(got), "^1")
`},
		{"test_a.py": `def test_a():
    text = str(compute())
    assert text.startswith("a")
    assert text.endswith("c")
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
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestA(t *testing.T) {
	want := map[string]int{"a": 1}
	assert.Regexp(t, regexp.MustCompile("^a"), compute())
	assert.Greater(t, compute(), want["a"])
	assert.Same(t, &want, &want)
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
// rule that asks for a word that built-in tables never emit would find nothing and say
// nothing. The examples of the rules and the pairs show what each surface
// must say.
func TestLoweringSaysEveryWord(t *testing.T) {
	only := os.Getenv("THINMINT_CORE_SURFACE")
	if err := validateCoreSurface(only); err != nil {
		t.Fatal(err)
	}
	sources := map[string][]map[string]string{}
	for _, r := range pairPlan(t).Rules {
		for _, ex := range r.Examples {
			sources[ex.Surface] = append(sources[ex.Surface], ex.Files)
		}
	}
	for _, o := range slices.Concat(loadPairs(t, "pairs"), loadPairs(t, "patches")) {
		for _, p := range o.Pairs {
			for _, c := range p.cases() {
				sources[p.Surface] = append(sources[p.Surface], c.files)
			}
		}
	}
	checked := 0
	for _, s := range language.Surfaces() {
		surface := s.Name
		if only != "" && surface != only {
			continue
		}
		checked++
		sources[surface] = append(sources[surface], spoken[surface]...)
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
	if checked == 0 {
		t.Fatalf("THINMINT_CORE_SURFACE=%q selected 0 surfaces", only)
	}
}

// asked lists the words that a rule can ask for.
func asked() []string {
	var out []string
	for list, words := range engine.Registry().Choices {
		if slices.Contains([]string{"OperatorKind", "CheckVariant", "QuantifierKind", "RegionKind", "ExitKind", "UnknownExtent"}, list) {
			for _, w := range words {
				out = append(out, list+" "+w)
			}
		}
	}
	out = append(out, "IndexAccess")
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
	case *graph.Unknown:
		w.said["UnknownExtent "+map[graph.Extent]string{graph.CallExtent: "call", graph.VariableExtent: "variable", graph.ConstructExtent: "construct", graph.DeclarationExtent: "declaration"}[f.Extent]] = true
	case *graph.Value:
		if f.Kind == "quantifier" {
			w.said["QuantifierKind "+f.Name] = true
		}
		if f.IndexAccess {
			w.said["IndexAccess"] = true
		}
	}
}
