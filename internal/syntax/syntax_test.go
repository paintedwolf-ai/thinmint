package syntax_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	. "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func parse(t *testing.T, src string) *syntax.Tree {
	t.Helper()
	tree, err := syntax.Parse("x.go", Surface(t, "go"), []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// Each source is read as the tree written beside it.
func TestGoReadsAsTheCommonTree(t *testing.T) {
	one := func() *syntax.Draft { return Number("integer", "1") }
	add := func(a, b *syntax.Draft) *syntax.Draft {
		return N(syntax.OperatorNode, A(syntax.AttrOps, "add"), P(syntax.PartOperands, a, b))
	}
	div := func(a, b *syntax.Draft) *syntax.Draft {
		return N(syntax.OperatorNode, A(syntax.AttrOps, "div"), P(syntax.PartOperands, a, b))
	}
	index := func(object, key *syntax.Draft) *syntax.Draft {
		return N(syntax.Index, P(syntax.PartObject, object), P(syntax.PartKeys, key))
	}
	entry := func(options ...Option) *syntax.Draft { return N(syntax.Entry, options...) }
	for name, c := range map[string]struct {
		body string
		want []*syntax.Draft
	}{
		"call":             {`f(1, "a\n")`, []*syntax.Draft{Call(Name("f"), Number("integer", "1"), Lit("text", "a\n"))}},
		"parentheses":      {`((f))((1))`, []*syntax.Draft{Call(Name("f"), one())}},
		"number":           {`f(0x1)`, []*syntax.Draft{Call(Name("f"), one())}},
		"division":         {`f(7/2)`, []*syntax.Draft{Call(Name("f"), div(Number("integer", "7"), Number("integer", "2")))}},
		"real division":    {`f(7.0/2)`, []*syntax.Draft{Call(Name("f"), div(Number("real", "7"), Number("integer", "2")))}},
		"rune":             {`f('a')`, []*syntax.Draft{Call(Name("f"), Number("character", "97"))}},
		"spread":           {`f(a...)`, []*syntax.Draft{Call(Name("f"), N(syntax.Argument, A(syntax.AttrSpread, "list"), P(syntax.PartValue, Name("a"))))}},
		"member":           {`a.b.c()`, []*syntax.Draft{Call(Dot(Dot(Name("a"), "b"), "c"))}},
		"index twice":      {`f(a[b.c][d.e])`, []*syntax.Draft{Call(Name("f"), index(index(Name("a"), Dot(Name("b"), "c")), Dot(Name("d"), "e")))}},
		"index with names": {`f(a[b][c])`, []*syntax.Draft{Call(Name("f"), index(index(Name("a"), Name("b")), Name("c")))}},
		"type argument": {`f[int](1)`, []*syntax.Draft{N(syntax.Call, A(syntax.AttrForm, "plain"), P(syntax.PartCallee, Name("f")),
			P(syntax.PartTypeArguments, N(syntax.Type, A(syntax.AttrForm, "named"), P(syntax.PartName, Name("int")))), P(syntax.PartArguments, N(syntax.Argument, P(syntax.PartValue, one()))))}},
		"declare":      {`x := a + 1`, []*syntax.Draft{N(syntax.Binding, F(syntax.IsDeclares), P(syntax.PartValues, add(Name("a"), one())), P(syntax.PartTargets, Name("x")))}},
		"blank target": {`_ = a`, []*syntax.Draft{N(syntax.Binding, P(syntax.PartValues, Name("a")), P(syntax.PartTargets, N(syntax.Pattern, A(syntax.AttrForm, "any"))))}},
		"update":       {`x += 1`, []*syntax.Draft{N(syntax.Binding, A(syntax.AttrOp, "add"), P(syntax.PartValues, one()), P(syntax.PartTargets, Name("x")))}},
		"increment":    {`x++`, []*syntax.Draft{N(syntax.Binding, A(syntax.AttrOp, "add"), P(syntax.PartValues, one()), P(syntax.PartTargets, Name("x")))}},
		"else if": {`if a { f() } else if b { g() }`, []*syntax.Draft{N(syntax.Branch, P(syntax.PartArms,
			N(syntax.Arm, P(syntax.PartTest, Name("a")), P(syntax.PartBody, Block(Call(Name("f"))))),
			N(syntax.Arm, P(syntax.PartBody, Block(N(syntax.Branch, P(syntax.PartArms, N(syntax.Arm, P(syntax.PartTest, Name("b")), P(syntax.PartBody, Block(Call(Name("g")))))))))),
		))}},
		"return two": {`return 1, a`, []*syntax.Draft{N(syntax.Exit, A(syntax.AttrForm, "return"), P(syntax.PartValue,
			N(syntax.Collection, A(syntax.AttrForm, "tuple"), P(syntax.PartEntries, entry(P(syntax.PartValue, one())), entry(P(syntax.PartValue, Name("a")))))))}},
		"defer": {`defer f()`, []*syntax.Draft{N(syntax.Defer, P(syntax.PartBody, Call(Name("f"))))}},
	} {
		t.Run(name, func(t *testing.T) {
			got := parse(t, "package p\n\nfunc F() {\n\t"+c.body+"\n}\n").Root().All(syntax.PartItems)
			want := File(t, Surface(t, "go"), "x.go", Func("F", c.want...)).Root().All(syntax.PartItems)
			if len(got) != 1 || String(got[0]) != String(want[0]) {
				t.Errorf("got\n%s\nwant\n%s", String(got[0]), String(want[0]))
			}
		})
	}
}

func walk(n syntax.Node, visit func(syntax.Node)) {
	visit(n)
	for _, c := range n.Children() {
		walk(c, visit)
	}
}

// Nothing in this repository's own source is left out of the tree.
func TestGoReadsEveryChild(t *testing.T) {
	stated := []string{
		"a jump to a label",
		"it repeats the expression of the constant before it",
		"its value is the place of the constant in its group",
	}
	surface, files := Surface(t, "go"), make(chan string)
	read := 0
	var readers sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		readers.Go(func() {
			for path := range files {
				src, err := os.ReadFile(path)
				if err != nil {
					t.Error(err)
					continue
				}
				tree, err := syntax.Parse("x.go", surface, src)
				if err != nil {
					t.Errorf("%s: %v", path, err)
					continue
				}
				walk(tree.Root(), func(n syntax.Node) {
					reason := n.Attr(syntax.AttrReason)
					if n.Kind() == syntax.Loss || len(n.All(syntax.PartUnread)) > 0 || n.Kind() == syntax.Opaque && !slices.Contains(stated, reason) {
						t.Errorf("%s:%d: %s %q: %q", path, n.Span().Line, n.Kind(), reason, tree.Source(n.Span()))
					}
				})
			}
		})
	}
	err := filepath.WalkDir("../..", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		read++
		files <- path
		return nil
	})
	close(files)
	readers.Wait()
	if err != nil || read == 0 {
		t.Fatal(read, err)
	}
}

// A name can stand for a struct or for a map, so only a written type decides.
func TestGoCollectionForms(t *testing.T) {
	type entrySpec struct {
		key   string
		value string
	}
	for _, tc := range []struct {
		source   string
		wantForm string
		wantType string
		entries  []entrySpec
	}{
		{"M{k: 1}", "", "M", []entrySpec{{"k", "1"}}},
		{"p.M{k: 1}", "", "p.M", []entrySpec{{"k", "1"}}},
		{"M[int]{k: 1}", "", "M[int]", []entrySpec{{"k", "1"}}},
		{"struct{ k int }{k: 1}", "record", "struct{ k int }", []entrySpec{{"k", "1"}}},
		{"map[string]int{k: 1}", "map", "map[string]int", []entrySpec{{"k", "1"}}},
		{"[]int{k: 1}", "list", "[]int", []entrySpec{{"k", "1"}}},
		{"[...]int{k: 1}", "list", "[...]int", []entrySpec{{"k", "1"}}},
		{"map[string]struct{}{k: x}", "map", "map[string]struct{}", []entrySpec{{"k", "x"}}},
		{"[]int{1, 2}", "list", "[]int", []entrySpec{{"", "1"}, {"", "2"}}},
		{"[]int{2: 9}", "list", "[]int", []entrySpec{{"2", "9"}}},
	} {
		src := "package p\n\nvar x = " + tc.source + "\n"
		textOf := func(n syntax.Node) string {
			sp := n.Span()
			return src[sp.Start:sp.End]
		}
		tree := parse(t, src)
		if losses := tree.Losses(); len(losses) != 0 {
			t.Errorf("%s: got %d parse losses, want 0", tc.source, len(losses))
		}
		var found int
		walk(tree.Root(), func(n syntax.Node) {
			if n.Kind() != syntax.Collection {
				return
			}
			found++
			typ := n.One(syntax.PartType)
			if !typ.Valid() {
				t.Errorf("%s: collection missing retained type", tc.source)
			} else if gotType := textOf(typ); gotType != tc.wantType {
				t.Errorf("%s: retained type = %q, want %q", tc.source, gotType, tc.wantType)
			}
			if n.Attr(syntax.AttrForm) != tc.wantForm {
				t.Errorf("%s: got the form %q, want %q", tc.source, n.Attr(syntax.AttrForm), tc.wantForm)
			}
			entries := n.All(syntax.PartEntries)
			if len(entries) != len(tc.entries) {
				t.Errorf("%s: collection has %d entries, want %d", tc.source, len(entries), len(tc.entries))
				return
			}
			for i, wantEntry := range tc.entries {
				e := entries[i]
				keyNode := e.One(syntax.PartKey)
				valNode := e.One(syntax.PartValue)
				if wantEntry.key == "" {
					if keyNode.Valid() {
						t.Errorf("%s entry %d: unexpected key %q", tc.source, i, textOf(keyNode))
					}
				} else if !keyNode.Valid() || textOf(keyNode) != wantEntry.key {
					t.Errorf("%s entry %d: key = %q (valid=%v), want %q", tc.source, i, textOf(keyNode), keyNode.Valid(), wantEntry.key)
				}
				if !valNode.Valid() || textOf(valNode) != wantEntry.value {
					t.Errorf("%s entry %d: value = %q (valid=%v), want %q", tc.source, i, textOf(valNode), valNode.Valid(), wantEntry.value)
				}
			}
		})
		if found != 1 {
			t.Errorf("%s: found %d Collection nodes, want 1", tc.source, found)
		}
	}
}

// What does not parse is kept, and valid parts beside it remain in the tree.
func TestLossIsKept(t *testing.T) {
	damaged := parse(t, "package p\n\nfunc Broken() {\n\tf(1\n}\n\nfunc Valid() {\n\tok(2)\n}\n")
	if losses := damaged.Losses(); len(losses) == 0 {
		t.Error("the missing parenthesis is not reported")
	}
	var sawValidFn, sawValidCall bool
	walk(damaged.Root(), func(n syntax.Node) {
		if n.Kind() == syntax.Function && n.Name() == "Valid" {
			sawValidFn = true
		}
		if n.Kind() == syntax.Call && n.One(syntax.PartCallee).Name() == "ok" {
			sawValidCall = true
		}
	})
	if !sawValidFn || !sawValidCall {
		t.Errorf("damaged code lost valid parts: validFn=%v validCall=%v", sawValidFn, sawValidCall)
	}
	if losses := parse(t, "package p\n\nfunc F() {\n\tf(1)\n}\n").Losses(); len(losses) != 0 {
		t.Errorf("got %d losses in a file that parses", len(losses))
	}
}

func TestBuildRejectsWrongShapes(t *testing.T) {
	for name, d := range map[string]*syntax.Draft{
		"kind":     {Kind: "verb"},
		"missing":  N(syntax.Await),
		"several":  N(syntax.Await, P(syntax.PartValue, Name("a"), Name("b"))),
		"wrong":    N(syntax.Branch, P(syntax.PartArms, Name("a"))),
		"flag":     N(syntax.Name, A(syntax.AttrText, "a"), F(syntax.IsDeclares)),
		"value":    N(syntax.Loop, A(syntax.AttrForm, "sometimes"), P(syntax.PartBody, Block())),
		"operator": N(syntax.OperatorNode, A(syntax.AttrOps, "add minus"), P(syntax.PartOperands, Name("a"))),
	} {
		if _, err := syntax.Build("x.go", Surface(t, "go"), "", d); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := syntax.Build("x.go", Surface(t, "go"), "", N(syntax.Await, P(syntax.PartValue, Name("a")))); err != nil {
		t.Error(err)
	}
}

func TestBuildKeepsEachChildOccurrence(t *testing.T) {
	t.Parallel()
	source := strings.Repeat(" ", 70000) + "x"
	x := Name("x")
	x.Span = syntax.Span{Line: 1, Column: 70001, Start: 70000, End: 70001}
	inner := Call(Name("g"), x)
	inner.Span = syntax.Span{Line: 1, Column: 1, End: len(source)}
	P(syntax.PartUnread, N(syntax.Loss, A(syntax.AttrForm, "missing")))(inner)
	call := Call(Name("f"), inner, x)
	A(syntax.AttrForm, "construct")(call)
	tree, err := syntax.Build("x.js", Surface(t, "js"), source, call)
	if err != nil {
		t.Fatal(err)
	}
	root := tree.Root()
	args := root.All(syntax.PartArguments)
	callee := root.One(syntax.PartCallee)
	if len(args) != 2 || callee.Name() != "f" || root.One(syntax.PartArguments) != args[0] ||
		!slices.Equal(root.Parts(), []syntax.Part{syntax.PartCallee, syntax.PartArguments}) ||
		!slices.Equal(root.Children(), []syntax.Node{callee, args[0], args[1]}) {
		t.Fatal("direct children or parts out of evaluation order")
	}
	nested := args[0].One(syntax.PartValue)
	first := nested.One(syntax.PartArguments).One(syntax.PartValue)
	last := args[1].One(syntax.PartValue)
	if first == last || first.Parent().Parent() != nested || last.Parent() != args[1] || root.Parent().Valid() {
		t.Fatal("reused draft lost its distinct parents")
	}
	if nested.Span() != inner.Span || first.Span() != x.Span || last.Span() != x.Span || tree.Source(last.Span()) != "x" {
		t.Fatal("overlapping source spans changed")
	}
	if root.Attr(syntax.AttrForm) != "construct" || nested.Attr(syntax.AttrForm) != "plain" || args[1].Attributes() != "" ||
		first.Name() != "x" || last.Name() != "x" || last.One(syntax.PartValue).Valid() {
		t.Fatal("attribute or child leaked across a sibling boundary")
	}
	losses := tree.Losses()
	if len(losses) != 1 || nested.One(syntax.PartUnread) != losses[0] || losses[0].Attr(syntax.AttrForm) != "missing" {
		t.Fatal("nested loss lost its owner or attributes")
	}
}

func TestReadSettingsTOMLContinuations(t *testing.T) {
	t.Parallel()
	const hdr = "[tool.pytest.ini_options]"
	for name, tc := range map[string]struct {
		input        string
		wantOK       bool
		wantKeys     []string
		wantHeadings []string
		wantAsync    string
		wantFirstVal string
	}{
		"basic quoted open bracket":    {hdr + "\nmarkers = [\"slow: [network\"]\nasyncio_mode = \"auto\"\n", true, []string{"markers", "asyncio_mode"}, []string{hdr}, `"auto"`, `["slow: [network"]`},
		"escaped quote with bracket":   {hdr + "\nmarkers = [\"say \\\"[hi\\\"\"]\nasyncio_mode = \"auto\"\n", true, []string{"markers", "asyncio_mode"}, []string{hdr}, `"auto"`, ""},
		"literal quoted open bracket":  {hdr + "\nmarkers = ['slow: [network']\nasyncio_mode = \"auto\"\n", true, []string{"markers", "asyncio_mode"}, []string{hdr}, `"auto"`, ""},
		"multiline comment bracket":    {hdr + "\nmarkers = [\n  \"slow\", # [todo\n]\nasyncio_mode = \"auto\"\n", true, []string{"markers", "asyncio_mode"}, []string{hdr}, `"auto"`, "[\n\"slow\", # [todo\n]"},
		"trailing comment bracket":     {hdr + "\nmarkers = [\"slow\"] # [note\nasyncio_mode = \"auto\"\n", true, []string{"markers", "asyncio_mode"}, []string{hdr}, `"auto"`, ""},
		"quoted close bracket in list": {hdr + "\nmarkers = [\n  \"a]b\",\n  \"c\",\n]\nasyncio_mode = \"auto\"\n", true, []string{"markers", "asyncio_mode"}, []string{hdr}, `"auto"`, "[\n\"a]b\",\n\"c\",\n]"},
		"nested arrays with brackets":  {hdr + "\nitems = [\n  [\"a[\", [\"b]\"]],\n  [\"c\"], # ]\n]\nasyncio_mode = \"auto\"\n", true, []string{"items", "asyncio_mode"}, []string{hdr}, `"auto"`, ""},
		"multiline string in array":    {hdr + "\nmarkers = [\n  \"\"\"\n  [\n  \"\"\",\n]\nasyncio_mode = \"auto\"\n", true, []string{"markers", "asyncio_mode"}, []string{hdr}, `"auto"`, ""},
		"triple literal fake assign":   {hdr + "\nmarkers = '''\n[\nasyncio_mode = \"strict\"\n'''\nasyncio_mode = \"auto\"\n", true, []string{"markers", "asyncio_mode"}, []string{hdr}, `"auto"`, "'''\n[\nasyncio_mode = \"strict\"\n'''"},
		"later project heading":        {hdr + "\nmarkers = [\"slow: [network\"]\n[project]\nname = \"shop\"\n", true, []string{"markers", "name"}, []string{hdr, "[project]"}, "", ""},
		"closed basic scalar escape":   {hdr + "\nmarkers = \"say \\\"hi\\\"\" # ok\nasyncio_mode = \"auto\"\n", true, []string{"markers", "asyncio_mode"}, []string{hdr}, `"auto"`, `"say \"hi\"" # ok`},
		"closed literal scalar":        {hdr + "\nmarkers = 'raw\\path' # ok\nasyncio_mode = \"auto\"\n", true, []string{"markers", "asyncio_mode"}, []string{hdr}, `"auto"`, `'raw\path' # ok`},
		"unclosed basic scalar":        {hdr + "\nasyncio_mode = \"auto\"\nmarkers = \"unclosed\n", false, nil, nil, "", ""},
		"unclosed literal scalar":      {hdr + "\nasyncio_mode = \"auto\"\nmarkers = 'unclosed\n", false, nil, nil, "", ""},
		"unclosed array":               {hdr + "\nmarkers = [\n  \"slow\"\nasyncio_mode = \"auto\"\n", false, nil, nil, "", ""},
		"unclosed multiline string":    {hdr + "\nmarkers = \"\"\"\nslow\nasyncio_mode = \"auto\"\n", false, nil, nil, "", ""},
		"unclosed quote in array":      {hdr + "\nmarkers = [\"slow\n]\nasyncio_mode = \"auto\"\n", false, nil, nil, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var keys, headings []string
			var gotAsync, gotFirstVal string
			ok := syntax.ReadSettings([]byte(tc.input), true, func(s syntax.Setting) {
				if s.Heading != "" {
					headings = append(headings, s.Heading)
				}
				if s.Key != "" {
					if len(keys) == 0 {
						gotFirstVal = s.Value
					}
					keys = append(keys, s.Key)
					if s.Key == "asyncio_mode" {
						gotAsync = s.Value
					}
				}
			})
			if ok != tc.wantOK {
				t.Fatalf("ReadSettings ok = %t, want %t (keys=%v headings=%v)", ok, tc.wantOK, keys, headings)
			}
			if !tc.wantOK {
				return
			}
			if !slices.Equal(headings, tc.wantHeadings) || !slices.Equal(keys, tc.wantKeys) || gotAsync != tc.wantAsync {
				t.Errorf("got headings=%v keys=%v async=%q, want headings=%v keys=%v async=%q",
					headings, keys, gotAsync, tc.wantHeadings, tc.wantKeys, tc.wantAsync)
			}
			if tc.wantFirstVal != "" && gotFirstVal != tc.wantFirstVal {
				t.Errorf("first value = %q, want %q", gotFirstVal, tc.wantFirstVal)
			}
		})
	}
}

func TestReadSettingsINIIndentationPreserved(t *testing.T) {
	t.Parallel()
	got := map[string]string{}
	if !syntax.ReadSettings([]byte("[pytest]\naddopts = -q\n  --cov\nasyncio_mode = auto\n"), false, func(s syntax.Setting) {
		if s.Key != "" {
			got[s.Key] = s.Value
		}
	}) {
		t.Fatal("ReadSettings INI returned false")
	}
	if got["addopts"] != "-q\n--cov" || got["asyncio_mode"] != "auto" {
		t.Fatalf("INI settings = %v", got)
	}
}

func TestReadSettingsTOMLKeySegments(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		input string
		want  [][]string
	}{
		"dotted bare segments": {"[tool.pytest.ini_options]\nasyncio_mode = \"auto\"\n", [][]string{{"tool", "pytest", "ini_options"}, {"asyncio_mode"}}},
		"quoted literal dot":   {"[\"tool.pytest.ini_options\"]\n\"asyncio mode\" = \"auto\"\n", [][]string{{"tool.pytest.ini_options"}, {"asyncio mode"}}},
		"individually quoted":  {"[\"tool\".\"pytest\".'ini_options']\n'asyncio_mode' = \"auto\"\n", [][]string{{"tool", "pytest", "ini_options"}, {"asyncio_mode"}}},
		"escaped quote in key": {"[\"a\\\"b\".c] # comment\n'd.e'.f = 1\n", [][]string{{"a\"b", "c"}, {"d.e", "f"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var got [][]string
			if !syntax.ReadSettings([]byte(tc.input), true, func(s syntax.Setting) { got = append(got, s.Path) }) {
				t.Fatalf("ReadSettings returned false for valid TOML %q", tc.input)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("paths = %q, want %q", got, tc.want)
			}
			for i := range got {
				if !slices.Equal(got[i], tc.want[i]) {
					t.Errorf("path[%d] = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestModuleLossSkipsFunctionBodies(t *testing.T) {
	const head = "package shop\nfunc f() { call(1 +) }\n"
	for _, tail := range []string{"", "var x = call(2 +)\n"} {
		tree := parse(t, head+tail)
		losses := tree.Losses()
		if len(losses) == 0 || tree.LossCount() != len(losses) || losses[0].Span().Line != 2 {
			t.Fatalf("missing function loss: %v", losses)
		}
		at := tree.ModuleLoss()
		if tail == "" {
			if at.Valid() {
				t.Fatal("a function body damaged the module")
			}
		} else if !at.Valid() || at.Span().Line != 3 || !slices.Contains(losses, at) {
			t.Fatalf("did not locate the damaged initializer: %v", at)
		}
	}
}
