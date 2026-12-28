package lifecycle

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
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

plugin.word("t", lambda a, b: plugin.unit("in", lambda: 0), sys.windows, [[1, 2]], "a, b")
choices = ["first", "second"]
plugin.word("rows", lambda a: a, sys.windows, choices, "a", choices)
plugin.word.quick("q", lambda: 0, sys.windows)
plugin.word([[1]])("table", lambda x, context: context)
plugin.word("r", lambda run: run(), sys.windows)
made = plugin.word("m", lambda: 0, sys.windows)
made("n", lambda: 0)

@plugin.case
@plugin.word(detail="item")
def missing():
    pass

@plugin.case
async def later():
    pass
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
		"unit":   values{"registers": "test", "by": "call", "title": argument(0), "body": argument(1)},
		"case":   values{"registers": "test", "by": "annotation"},
		"fed":    values{"registers": "test", "by": "annotation", "through": "parameter", "matched": "name", "searched": []string{"class", "file"}},
		"give":   values{"registers": "provider", "by": "annotation", "through": "parameter", "matched": "name"},
		"before": values{"registers": "hook", "by": "annotation", "when": "before", "each": "test"},
		"after":  values{"registers": "hook", "by": "annotation", "when": "after", "each": "test"},
	}
	wordLinks = values{
		"quick": values{"modifies": []string{"tag"}},
		"()":    values{"registers": "test", "by": "call", "title": argument(0), "body": argument(1), "through": "parameter", "matched": "position", "provides": "handle"},
	}
)

// marks reads the marks of a type that no source names, and in conftest.py.
func marks(more values) values {
	out := values{"read_by": []string{"asked"}, "objects": []string{"plugin.None"}, "files": []string{"conftest.py"}}
	maps.Copy(out, more)
	return out
}

// wordBases are the rows that each word is added to.
var wordBases = map[string]values{
	"failure":            {"by": "annotation", "modifies": []string{"must_fail"}},
	"test by call":       {"registers": "test", "by": "call", "title": argument(0), "body": argument(1), "yields": "next"},
	"suite by call":      {"registers": "suite", "by": "call", "title": argument(0), "body": argument(1)},
	"context binding":    {"by": "annotation", "through": "context", "matched": "position", "provides": "handle"},
	"test by mark":       {"registers": "test", "by": "annotation"},
	"test with fixtures": {"registers": "test", "by": "annotation", "through": "parameter", "matched": "name", "searched": []string{"file"}},
	"test with a handle": {"registers": "test", "by": "annotation", "through": "parameter", "matched": "position", "provides": "handle"},
	"test by convention": {"registers": "test", "by": "convention", "convention": values{"kind": "function"}},
	"suite by mark":      {"registers": "suite", "by": "annotation"},
	"suite by base":      {"registers": "suite", "by": "base"},
	"hook":               {"registers": "hook", "by": "annotation", "when": "before", "each": "test"},
	"settling hook":      {"registers": "hook", "by": "annotation", "when": "before", "each": "test", "result": "settles"},
	"hook around":        {"registers": "hook", "by": "call", "when": "around", "each": "test", "body": argument(1)},
	"hook after":         {"registers": "hook", "by": "annotation", "when": "after", "each": "test"},
	"provider":           {"registers": "provider", "by": "annotation", "through": "parameter", "matched": "name"},
	"unasked":            {"registers": "provider", "by": "annotation", "through": "parameter", "matched": "name", "when": "before"},
	"skip":               {"by": "annotation", "modifies": []string{"skip"}, "condition": argument(2), "skip_when": "true"},
	"tag":                {"by": "annotation", "modifies": []string{"tag"}},
	"row link":           {"registers": "rows", "by": "call", "rows": values{"source": "values", "at": argument(0), "reach": "position"}, "yields": "next"},
	"rows":               {"by": "annotation", "modifies": []string{"rows"}, "rows": filling},
}

// wordSamples are values for the keys that do not list their own.
var wordSamples = map[string][]any{
	"completion_parameter": {0},
	"message_argument":     {"detail"},
	"title":                {argument(4)}, "body": {argument(0)}, "within": {argument(0)}, "yields": {"other"}, "condition": {argument(3)},
	"convention": {values{"kind": "member"}},
	"asks":       {argument(0)}, "searched": {[]string{"class", "file"}}, "provides": {"other"},
	"marks":   {values{"declared": values{"option": "marks"}}},
	"rows":    {filling},
	"options": {[]values{{"at": argument(0), "not": []any{}, "then": values{"registers": "suite"}}}},
	"takes":   {values{"count": 1}},
}

// marked is a row whose marks a project can read.
var marked = values{"by": "annotation", "modifies": []string{"tag"}, "marks": values{"declared": values{"option": "marks"}}}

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
	{wordBases["test by convention"], "convention", values{"kind": "function", "files": []string{"b.py"}}, values{"file_option": "cases"}},
	{wordBases["test by convention"], "convention", values{"kind": "function"}, values{"parameter": "handle"}},
	{wordBases["test by convention"], "convention", values{"kind": "function"}, values{"escape": "go_example_output"}},
	{values{"registers": "suite", "by": "convention", "instance": "test"}, "convention", values{"kind": "class", "prefix": "Loo"}, values{"without": []string{"nine"}}},
	{wordBases["test by convention"], "convention", values{"kind": "function"}, values{"configured": []string{"opts"}}},
	{wordBases["test by call"], "rows", filling, values{"labels": argument(5)}},
	{wordBases["rows"], "rows", filling, values{"at": argument(4)}},
	{wordBases["rows"], "rows", filling, values{"reach": "value"}},
	{wordBases["rows"], "rows", values{"source": "values", "at": argument(3), "reach": "value"}, values{"reach": "position"}},
	{wordBases["rows"], "rows", values{"source": "values", "at": argument(3), "reach": "value"}, values{"reach": "arrays"}},
	{wordBases["rows"], "rows", filling, values{"reach": "names"}},
	{wordBases["rows"], "rows", values{"source": "values", "at": argument(3), "reach": "names"}, values{"names": argument(4)}},
	{wordBases["rows"], "rows", filling, values{"source": "generated"}},
	{wordBases["rows"], "rows", values{"source": "generated"}, values{"source": "values", "at": argument(3)}},
	{marked, "read", marks(nil), values{"read_by": []string{"marked"}}},
	{marked, "read", marks(nil), values{"configured": []string{"-m"}}},
	{wordBases["tag"], "marks", values{"given": values{"option": "mode", "value": "off"}}, values{"declared": values{"option": "marks"}}},
	{marked, "read", marks(nil), values{"objects": []string{"plugin.Case"}}},
	{marked, "read", marks(nil), values{"files": []string{"helper.py"}}},
	{marked, "read", marks(nil), values{"hooks": "later"}},
	{values{"by": "annotation", "modifies": []string{"tag"}, "result": "settles"}, "marks", values{"declared": values{"option": "marks"}}, values{"given": values{"option": "mode", "value": "enabled", "override": values{"arguments": "opts", "flag": "--activate"}}}},
}

// wordFiles stand beside wordSource.
var wordFiles = map[string]string{
	"conftest.py": "def f(item):\n    return item.marked('slow')\n",
	"helper.py":   "import plugin\n\ndef typed(x: plugin.Case):\n    return x.asked('slow')\n\ndef later(y):\n    return y.asked('slow')\n",
	"setup.cfg":   "[tool]\ncases = a.py\nopts = -m slow --activate enabled\nmode = on\nmarks =\n  slow(why): takes long\n",
}

// said are words that say what holds without them too.
var said = map[string]string{
	"runs all": "each test in a suite runs once", "skip_when false": "TestWhetherATestRuns",
	"order reversed": "hooks after a test run so without it", "each test": "a hook runs for each test without it",
	"registers rows":    "TestRows",
	"fixed_method true": "conformance.TestBoundCleanup and TestCleanupMemberSelection compare a fixed and a mutable callback after handoff",
}

// TestEveryWord goes through all that a row can say, on parsed source. Each word
// changes what is found or leaves a gap, so none is passed over in silence.
func TestEveryWord(t *testing.T) {
	t.Parallel()
	plain := plainFacts(t)
	eachWord(t, func(key string, word any) {
		if _, ok := said[fmt.Sprint(key, " ", first(word))]; ok {
			return
		}
		loaded := false
		for name, base := range wordBases {
			row := maps.Clone(base)
			if fmt.Sprint(base[key]) == fmt.Sprint(word) {
				// Its own word: the row without it, or one that only tags.
				if delete(row, key); key == "registers" || key == "by" {
					row = wordBases["tag"]
				}
				if got, err := wordFacts(t, row); err == nil && got != plain[name] {
					return
				}
				continue
			}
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
		"convention": reflect.TypeFor[frameworks.Convention](), "rows": reflect.TypeFor[frameworks.Rows](), "marks": reflect.TypeFor[frameworks.Marks](), "read": reflect.TypeFor[frameworks.MarkReaders](),
	} {
		for i := range in.NumField() {
			part, _, _ := strings.Cut(in.Field(i).Tag.Get("doc"), ",")
			if in.Field(i).IsExported() && !tried[key+"."+part] {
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
// What the two do not share is unknown. So something is in doubt that is not in
// doubt with the first row alone.
func TestEveryUnknownWord(t *testing.T) {
	t.Parallel()
	plain := plainFacts(t)
	for name, base := range wordBases {
		if base["by"] == "convention" {
			continue // each row by convention applies by itself
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			eachWord(t, func(key string, word any) {
				switch key {
				case "by", "convention", "options", "takes":
					return // these choose a row
				case "order":
					return // the first row has no settled order either
				}
				row := maps.Clone(base)
				row[key] = word
				one := plain[name]
				if other, wrong := wordFacts(t, row); wrong != nil || one == other {
					return
				}
				got, err := wordFacts(t, base, row)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.ContainsFunc(strings.Split(got, "\n"), func(line string) bool {
					return !strings.Contains(one, line) && inDoubt.MatchString(line)
				}) {
					t.Errorf("%s: %v leaves nothing in doubt", key, word)
				}
			})
		})
	}
}

// inDoubt matches a line of facts that says that something is not known.
var inDoubt = regexp.MustCompile(`^gap |^open | unknown`)

func first(word any) any {
	if list, ok := word.([]string); ok {
		return list[0]
	}
	return word
}

// plainFacts are what each row gives by itself.
func plainFacts(t *testing.T) map[string]string {
	t.Helper()
	plain := map[string]string{}
	for name, base := range wordBases {
		got, err := wordFacts(t, base)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		plain[name] = got
	}
	return plain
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
		doc := values{"framework": "one", "surfaces": []string{"py"}, "bind": []values{bind}, "names": names}
		if name == "names" {
			doc["settings"], doc["marks"] = []values{{"file": "setup.cfg", "sections": []string{"tool"}}}, marks(nil)
			for i, row := range rows {
				if read, ok := row["read"]; ok { // it belongs to the table and not to the row
					doc["marks"], rows[i] = read, maps.Clone(row)
					delete(rows[i], "read")
				}
			}
		}
		text, err := json.Marshal(doc)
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
	scan, trees := scanOf(t, set, files)
	at := slices.IndexFunc(trees, func(t *syntax.Tree) bool { return t.Path() == "a.py" })
	tests, open, err := scan.Discover(trees[at])
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range scan.Settings() {
		out = append(out, "setting "+s.Path+" "+s.Name)
	}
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
	var when []string
	for _, c := range x.Runs.When {
		when = append(when, fmt.Sprint(written(c.At), " is ", c.Is))
	}
	out := []string{fmt.Sprint(summary([]*Test{x}), when, " ", x.Framework, " ", written(x.Body), " result ", x.Result, " expects ", len(x.Expects), " prints ", x.Prints != nil)}
	for _, step := range x.Expects {
		for _, op := range step.Operands {
			out = append(out, "expects "+string(op.Role)+" "+written(op.Node))
		}
		for _, gap := range step.Gaps {
			out = append(out, "gap "+written(gap.At)+" "+gap.Reason)
		}
	}
	for _, a := range x.Assumed {
		out = append(out, "assumes "+string(a.Reason))
	}
	if x.Lenient != nil {
		out = append(out, "lenient "+state(*x.Lenient))
	}
	for _, h := range x.Before {
		out = append(out, fmt.Sprint("before ", h.Shared, written(h.Around), written(h.Body.Parent()), inputFacts(h.Inputs)))
	}
	for _, h := range x.After {
		out = append(out, fmt.Sprint("after ", h.Shared, written(h.Around), written(h.Body.Parent()), inputFacts(h.Inputs)))
	}
	out = append(out, inputFacts(x.Inputs)...)
	for _, r := range x.Rows {
		for _, c := range r.Cells {
			out = append(out, "cell "+written(c.Target)+written(c.Value))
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
		out = append(out, fmt.Sprint("input ", i.Name, i.Through, i.Provided, i.Shared, written(i.Provider), written(i.Filled), inputFacts(i.Inputs)))
	}
	return out
}

func written(n syntax.Node) string {
	if !n.Valid() {
		return "-"
	}
	return n.Tree().Source(n.Span())
}
