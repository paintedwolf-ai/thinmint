package lifecycle

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// wordSource uses the name word in each way that a row can apply to.
const wordSource = `import plugin
import sys

@plugin.give
def a():
    pass

@plugin.give
def b():
    pass

def word():
    pass

@plugin.word("t", lambda a, b: a, sys.windows, [[1, 2]], "a, b")
class Mine:
    pass

@plugin.word("t", lambda a, b: a, sys.windows, [[1, 2]], "a, b")
class Other(plugin.Suite):
    def __init__(self):
        pass

    @plugin.case
    def five(self, a, b):
        pass

class Shop(plugin.Suite):
    def __init__(self):
        pass

    @plugin.before
    def early(self):
        pass

    @plugin.after
    def late(self):
        pass

    @plugin.word("t", lambda a, b: a, sys.windows, [[1, 2]], "a, b")
    def one(self, a, b):
        yield

    @plugin.word("t", lambda a, b: a, sys.windows, [[1, 2]], "a, b")
    def ten(self, a, b):
        yield

    def word(self):
        pass

    @plugin.give
    def b(self):
        pass

    @plugin.case
    @plugin.word("t", lambda a, b: a, sys.windows, [[1, 2]], "a, b")
    def three(self, a, b):
        pass

    @plugin.fed
    def four(self, one):
        pass

    @plugin.case
    @Mine
    def seven(self):
        pass

    @plugin.case
    @plugin.word.slow
    def eight(self):
        pass

class Loose:
    def __init__(self):
        pass

    @plugin.case
    def nine(self):
        pass

class Third(plugin.word):
    @plugin.case
    def six(self):
        pass

plugin.word("t", lambda a, b: a, sys.windows, [[1, 2]], "a, b")
plugin.word.quick("q", lambda: 0, sys.windows)
made = plugin.word("m", lambda: 0, sys.windows)
made("n", lambda: 0)
`

type values = map[string]any

var (
	argument = func(i int) values { return values{"argument": i} }
	filling  = values{"source": "values", "at": argument(3), "reach": "position"}
)

// wordNames are the other names of the framework, and wordLinks what stands
// after a chain.
var (
	wordNames = values{
		"Suite":  values{"registers": "suite", "by": "base"},
		"case":   values{"registers": "test", "by": "annotation"},
		"fed":    values{"registers": "test", "by": "annotation", "through": "parameter", "matched": "name", "searched": []string{"class", "file"}},
		"give":   values{"registers": "provider", "by": "annotation", "through": "parameter", "matched": "name"},
		"before": values{"registers": "hook", "by": "annotation", "when": "before", "each": "test"},
		"after":  values{"registers": "hook", "by": "annotation", "when": "after", "each": "test"},
	}
	wordLinks = values{
		"quick": values{"modifies": []string{"tag"}},
		"()":    values{"registers": "test", "by": "call", "title": argument(0), "body": argument(1)},
	}
)

// wordBases are the rows that each word is added to.
var wordBases = map[string]values{
	"test by call":       {"registers": "test", "by": "call", "title": argument(0), "body": argument(1), "yields": "next"},
	"suite by call":      {"registers": "suite", "by": "call", "title": argument(0), "body": argument(1)},
	"test by mark":       {"registers": "test", "by": "annotation"},
	"test with fixtures": {"registers": "test", "by": "annotation", "through": "parameter", "matched": "name", "searched": []string{"file"}},
	"test with a handle": {"registers": "test", "by": "annotation", "through": "parameter", "matched": "position", "provides": "handle"},
	"test by convention": {"registers": "test", "by": "convention", "convention": values{"kind": "function"}},
	"suite by mark":      {"registers": "suite", "by": "annotation"},
	"suite by base":      {"registers": "suite", "by": "base"},
	"hook":               {"registers": "hook", "by": "annotation", "when": "before", "each": "test"},
	"hook after":         {"registers": "hook", "by": "annotation", "when": "after", "each": "test"},
	"provider":           {"registers": "provider", "by": "annotation", "through": "parameter", "matched": "name"},
	"lazy value":         {"registers": "provider", "by": "annotation", "through": "lazy"},
	"skip":               {"by": "annotation", "modifies": []string{"skip"}, "condition": argument(2), "skip_when": "true"},
	"tag":                {"by": "annotation", "modifies": []string{"tag"}},
	"rows":               {"by": "annotation", "modifies": []string{"rows"}, "rows": filling},
}

// wordSamples are values for the keys that do not list their own.
var wordSamples = map[string][]any{
	"title": {argument(4)}, "body": {argument(0)}, "within": {argument(0)}, "yields": {"other"}, "condition": {argument(3)},
	"convention": {values{"kind": "member"}},
	"asks":       {argument(0)}, "searched": {[]string{"class", "file"}}, "provides": {"other"},
	"marks":   {values{"read_by": []string{"marked"}, "files": []string{"conftest.py"}}},
	"rows":    {filling},
	"options": {[]values{{"at": argument(0), "set": values{"registers": "suite"}}}},
	"takes":   {values{"count": 1}},
}

// parts are the keys inside a key of a row, each with a value and what stands
// beside it.
var parts = []struct {
	row    values
	key    string
	beside values
	add    values
}{
	{wordBases["test by convention"], "convention", values{"kind": "function"}, values{"prefix": "no"}},
	{wordBases["test by convention"], "convention", values{"kind": "function"}, values{"pattern": "^no"}},
	{wordBases["test by convention"], "convention", values{"kind": "function"}, values{"kind": "member"}},
	{wordBases["test by convention"], "convention", values{"kind": "function"}, values{"kind": "class"}},
	{wordBases["test by convention"], "convention", values{"kind": "function"}, values{"kind": "field"}},
	{wordBases["test by convention"], "convention", values{"kind": "member"}, values{"kind": "function"}},
	{wordBases["test by convention"], "convention", values{"kind": "function"}, values{"files": []string{"b.py"}}},
	{wordBases["test by convention"], "convention", values{"kind": "function"}, values{"parameter": "handle"}},
	{wordBases["test by convention"], "convention", values{"kind": "function"}, values{"escape": "go_example_output"}},
	{values{"registers": "suite", "by": "convention", "instance": "test"}, "convention", values{"kind": "class", "prefix": "Loo"}, values{"without": []string{"nine"}}},
	{wordBases["rows"], "rows", filling, values{"at": argument(4)}},
	{wordBases["rows"], "rows", filling, values{"reach": "value"}},
	{wordBases["rows"], "rows", values{"source": "values", "at": argument(3), "reach": "value"}, values{"reach": "position"}},
	{wordBases["rows"], "rows", filling, values{"reach": "names"}},
	{wordBases["rows"], "rows", values{"source": "values", "at": argument(3), "reach": "names"}, values{"names": argument(4)}},
	{wordBases["rows"], "rows", values{"source": "text", "at": argument(4)}, values{"separator": ","}},
	{wordBases["rows"], "rows", filling, values{"source": "text"}},
	{wordBases["rows"], "rows", filling, values{"source": "member"}},
	{wordBases["rows"], "rows", filling, values{"source": "loop"}},
	{wordBases["rows"], "rows", filling, values{"source": "attached"}},
	{wordBases["rows"], "rows", filling, values{"source": "generated"}},
	{wordBases["rows"], "rows", values{"source": "loop"}, values{"source": "values", "at": argument(3)}},
	{wordBases["tag"], "marks", values{"read_by": []string{"asked"}, "files": []string{"conftest.py"}}, values{"read_by": []string{"marked"}}},
	{wordBases["tag"], "marks", values{"read_by": []string{"asked"}, "files": []string{"conftest.py"}}, values{"files": []string{"plugin.py"}}},
	{wordBases["tag"], "marks", values{"read_by": []string{"asked"}, "files": []string{"conftest.py"}}, values{"option": "-m", "configured": []string{"setup.cfg"}}},
}

// wordFiles stand beside wordSource. The marks of one directory say nothing
// about the tests of another.
var wordFiles = map[string]string{
	"conftest.py":       "def f(item):\n    return item.marked('slow')\n",
	"other/conftest.py": "def f(item):\n    return item.asked('slow')\n",
	"setup.cfg":         "[tool]\nopts = -m slow\n",
}

// said are words that say what holds without them too.
var said = map[string]string{
	"runs all": "each test in a suite runs once", "skip_when false": "TestWhetherATestRuns",
	"order reversed": "hooks after a test run so without it", "by base": "TestRegistration",
}

// TestEveryWord goes through all that a row can say, on parsed source. Each word
// changes what is found or leaves a gap, so none is passed over in silence.
func TestEveryWord(t *testing.T) {
	t.Parallel()
	plain := map[string]string{}
	for name, base := range wordBases {
		got, err := wordFacts(t, base)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		plain[name] = got
	}
	eachWord(t, func(key string, word any) {
		if _, ok := said[fmt.Sprint(key, " ", first(word))]; ok {
			return
		}
		loaded := false
		for name, base := range wordBases {
			row := maps.Clone(base)
			row[key] = word
			got, err := wordFacts(t, row)
			if loaded = loaded || err == nil; err == nil && got != plain[name] {
				return
			}
		}
		t.Errorf("%s: %v changes nothing, and nothing is unknown (a table takes it: %v)", key, word, loaded)
	})
}

// TestEveryPart does the same for the keys inside a key.
func TestEveryPart(t *testing.T) {
	t.Parallel()
	tried := map[string]bool{}
	for _, c := range parts {
		row, inner := maps.Clone(c.row), maps.Clone(c.beside)
		row[c.key] = c.beside
		plain, err := wordFacts(t, row)
		if err != nil {
			t.Fatalf("%s: %v", c.key, err)
		}
		maps.Copy(inner, c.add)
		row[c.key] = inner
		got, err := wordFacts(t, row)
		if err != nil {
			t.Fatalf("%s: %v", c.key, err)
		}
		if got == plain {
			t.Errorf("%s: %v changes nothing beside %v, and nothing is unknown", c.key, c.add, c.beside)
		}
		for k, v := range c.add {
			tried[c.key+"."+k] = true
			tried[fmt.Sprint(c.key, ".", k, " ", v)] = true
		}
	}
	for key, in := range map[string]reflect.Type{
		"convention": reflect.TypeFor[frameworks.Convention](), "rows": reflect.TypeFor[frameworks.Rows](), "marks": reflect.TypeFor[frameworks.Marks](),
	} {
		for i := range in.NumField() {
			part, _, _ := strings.Cut(in.Field(i).Tag.Get("doc"), ",")
			if !tried[key+"."+part] {
				t.Errorf("%s.%s is not tried", key, part)
			}
			for _, w := range strings.Fields(in.Field(i).Tag.Get("oneof")) {
				if w != "product" && !tried[key+"."+part+" "+w] { // TestRows
					t.Errorf("%s.%s: %s is not tried", key, part, w)
				}
			}
		}
	}
}

// TestEveryUnknownWord gives the name a second row that differs in one word.
// What the two do not share is unknown, so the result cannot be that of either.
func TestEveryUnknownWord(t *testing.T) {
	t.Parallel()
	eachWord(t, func(key string, word any) {
		if key == "convention" || key == "options" || key == "takes" {
			return // each row by convention applies by itself, and the others choose a row
		}
		for name, base := range wordBases {
			row := maps.Clone(base)
			row[key] = word
			one, err := wordFacts(t, base)
			other, wrong := wordFacts(t, row)
			if err != nil || wrong != nil || one == other || base["by"] != row["by"] {
				continue
			}
			got, err := wordFacts(t, base, row)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if got == one || got == other {
				t.Errorf("%s with %s: %v is read as if one of the two rows were alone", name, key, word)
			}
		}
	})
}

func first(word any) any {
	if list, ok := word.([]string); ok {
		return list[0]
	}
	return word
}

// eachWord visits every value that a key of a row lists, or its samples.
func eachWord(t *testing.T, visit func(key string, word any)) {
	in := reflect.TypeFor[frameworks.LifecycleRow]()
	for i := range in.NumField() {
		f := in.Field(i)
		key, _, _ := strings.Cut(f.Tag.Get("doc"), ",")
		words := wordSamples[key]
		for _, w := range strings.Fields(f.Tag.Get("oneof")) {
			if f.Type.Kind() == reflect.Slice {
				words = append(words, []string{w})
			} else {
				words = append(words, w)
			}
		}
		if f.Type.Kind() == reflect.Bool {
			words = append(words, true)
		}
		if len(words) == 0 {
			t.Errorf("%s has no word to try", key)
		}
		for _, w := range words {
			visit(key, w)
		}
	}
}

// wordFacts writes all that is found in wordSource when word has these rows.
func wordFacts(t *testing.T, rows ...values) (string, error) {
	t.Helper()
	dir := t.TempDir()
	table := func(name string, bind values, names values) {
		text, err := json.Marshal(values{"framework": "one", "surfaces": []string{"py"}, "bind": []values{bind}, "names": names})
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, "lifecycle", name+".yaml"), text, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"checks", "lifecycle"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	table("names", values{"import": "plugin"}, wordNames)
	table("links", values{"chain": "next"}, wordLinks)
	for i, row := range rows {
		table(fmt.Sprint("word", i), values{"import": "plugin"}, values{"word": row})
	}
	set, err := frameworks.Load(dir)
	if err != nil {
		return "", err
	}
	files := maps.Clone(wordFiles)
	files["a.py"] = wordSource
	tests, open, err := discoverIn(t, set, "a.py", files)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, x := range tests {
		out = append(out, facts(x)...)
	}
	for _, u := range open {
		out = append(out, "open "+written(u.Declaration)+" at "+written(u.At))
	}
	return strings.Join(out, "\n"), nil
}

// facts writes a test with everything it holds.
func facts(x *Test) []string {
	out := []string{fmt.Sprint(summary([]*Test{x}), " ", x.Framework, " ", written(x.Body), " result ", x.Result, " expects ", len(x.Expects), " prints ", x.Prints != nil)}
	if x.Lenient != nil {
		out = append(out, "lenient "+state(*x.Lenient))
	}
	for _, h := range x.Before {
		out = append(out, fmt.Sprint("before ", h.Scope, h.Shared, h.Ordered, written(h.Around), written(h.Body.Parent()), inputFacts(h.Inputs)))
	}
	for _, h := range x.After {
		out = append(out, fmt.Sprint("after ", h.Scope, h.Shared, h.Ordered, written(h.Around), written(h.Body.Parent()), inputFacts(h.Inputs)))
	}
	out = append(out, inputFacts(x.Inputs)...)
	for _, r := range x.Rows {
		for _, c := range r.Cells {
			out = append(out, "cell "+written(c.Target)+written(c.Value)+c.Text)
		}
	}
	for _, g := range x.Gaps {
		out = append(out, "gap "+written(g.At)+" "+g.Reason)
	}
	return out
}

func inputFacts(inputs []Input) []string {
	var out []string
	for _, i := range inputs {
		out = append(out, fmt.Sprint("input ", i.Name, i.Through, i.Provided, i.Shared, i.Eager, written(i.Provider), written(i.Filled), inputFacts(i.Inputs)))
	}
	return out
}

func written(n syntax.Node) string {
	if !n.Valid() {
		return "-"
	}
	return n.Tree().Source(n.Span())
}
