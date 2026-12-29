package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestResultRevisionAcrossAdapters(t *testing.T) {
	base := map[string]string{
		"go.mod": "module demo\n\ngo 1.23\n",
		"render.go": `package demo
func render(n int) string { return "ab" }`,
		"render_test.go": `package demo
import "testing"
func TestRender(t *testing.T){ old := render(1); if old != "ab" { t.Fatal() } }
func TestChanged(t *testing.T){ old := render(1); if old != "ab" { t.Fatal() } }
func TestUnresolved(t *testing.T){ old := unknownRender(1); if old != "ab" { t.Fatal() } }`,
		"prod.py":        "def render(n):\n    return 'ab'\n",
		"test_render.py": "from prod import render\ndef test_render():\n    old = render(1)\n    assert old == 'ab'\ndef test_changed():\n    old = render(1)\n    assert old == 'ab'\ndef test_unresolved():\n    old = unknown_render(1)\n    assert old == 'ab'\n",
		"render.rs": `#[test] fn render_test(){let old = render(1); assert_eq!(old,"ab");}
#[test] fn changed(){let old = render(1); assert_eq!(old,"ab");}`,
	}
	now := map[string]string{
		"go.mod":    base["go.mod"],
		"render.go": base["render.go"],
		"render_test.go": `package demo
import "testing"
func TestRender(t *testing.T){ value := render(1); if len(value) != 2 { t.Fatal() } }
func TestChanged(t *testing.T){ value := render(2); if len(value) != 2 { t.Fatal() } }
func TestUnresolved(t *testing.T){ value := unknownRender(1); if len(value) != 2 { t.Fatal() } }`,
		"prod.py":        base["prod.py"],
		"test_render.py": "from prod import render\ndef test_render():\n    value = render(1)\n    assert len(value) == 2\ndef test_changed():\n    value = render(2)\n    assert len(value) == 2\ndef test_unresolved():\n    value = unknown_render(1)\n    assert len(value) == 2\n",
		"render.rs": `#[test] fn render_test(){let value: String = render(1); assert_eq!(value.len(),2);}
#[test] fn changed(){let value: String = render(2); assert_eq!(value.len(),2);}`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		file := "render.test." + ext
		if ext == "js" {
			base[file] = `it("render",()=>{const old=String("ab"); expect(old).toEqual("ab")})
it("changed",()=>{const old=String("ab"); expect(old).toEqual("ab")})`
			now[file] = `it("render",()=>{const value=String("ab"); expect(value.length).toBe(2)})
it("changed",()=>{const value=String("cd"); expect(value.length).toBe(2)})`
		} else {
			base[file] = `it("render",()=>{const old=render(1); expect(old).toEqual("ab")})
it("changed",()=>{const old=render(1); expect(old).toEqual("ab")})`
			now[file] = `it("render",()=>{const value: string = render(1); expect(value.length).toBe(2)})
it("changed",()=>{const value: string = render(2); expect(value.length).toBe(2)})`
		}
	}
	r := scanRevisions(t, base, now, "T654")
	supported := map[string]struct {
		spanLine    int
		relatedLine []int
	}{
		"render_test.go": {spanLine: 3, relatedLine: []int{3}},
		"test_render.py": {spanLine: 4, relatedLine: []int{2, 3, 4}},
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			want, ok := supported[g.Declaration.Path]
			if !strings.Contains(strings.ToLower(g.Test), "render") || !ok || f.Witness == nil || len(f.Related) == 0 {
				t.Fatalf("unexpected finding in %s: %+v", g.Test, f)
			}
			if f.Witness.CallName != "render" {
				t.Errorf("%s: CallName = %q, want render", g.Test, f.Witness.CallName)
			}
			if f.Span.Line != want.spanLine {
				t.Errorf("%s: Span.Line = %d, want %d", g.Test, f.Span.Line, want.spanLine)
			}
			var gotLines []int
			for _, rel := range f.Related {
				if rel.Path != g.Declaration.Path {
					t.Errorf("%s: related span path = %q, want %q", g.Test, rel.Path, g.Declaration.Path)
				}
				if !slices.Contains(gotLines, rel.Line) {
					gotLines = append(gotLines, rel.Line)
				}
			}
			slices.Sort(gotLines)
			if !slices.Equal(gotLines, want.relatedLine) {
				t.Errorf("%s: related lines = %v, want %v", g.Test, gotLines, want.relatedLine)
			}
			if f.Witness.RejectingKind != "equality" || f.RecommendedCheck != "equality" {
				t.Errorf("%s: missing prior equality in revision guidance: %+v", g.Test, f)
			}
			delete(supported, g.Declaration.Path)
			var alt string
			if json.Unmarshal([]byte(f.Witness.Value), &alt) != nil || len(alt) != 2 || alt == "ab" {
				t.Errorf("%s: invalid witness %+v", g.Test, f.Witness)
			}
		}
	}
	requireAnalyzedSurfaces(t, r.Run.Languages, "rs", "js", "ts", "tsx")
	for file := range supported {
		t.Errorf("missing length replacement in %s, run %+v", file, r.Run)
	}
}

func TestSequenceRevisionRequiresPreservation(t *testing.T) {
	base := map[string]string{"prod.py": "def render(n):\n    return [n, n + 1]\n\ndef other(n):\n    return [n, n + 1]\n"}
	now := map[string]string{"prod.py": base["prod.py"]}
	for name, body := range map[string]string{
		"membership":   "assert 1 in x",
		"presence":     "assert x is not None",
		"reversed":     "assert 2 == len(x)\n    assert 1 in x",
		"joint":        "assert 1 in x\n    assert len(x)==2",
		"changed":      "assert 3 in x",
		"incompatible": "assert len(x)==3",
		"retained":     "assert len(x)==2\n    assert x == [1,2]",
		"escaped":      "verify(x)\n    assert len(x)==2",
		"other":        "x = other(1)\n    assert len(x)==2",
		"ambiguous":    "y = render(1)\n    assert len(y)==2",
		"guarded":      "if enabled():\n        assert len(x)==2",
	} {
		file := "test_" + name + ".py"
		head := "from prod import render, other\ndef test_" + name + "():\n    x = render(1)\n    "
		base[file] = head + "assert x == [1,2]\n"
		now[file] = head + body + "\n"
	}
	want := map[string]struct {
		spanLine    int
		relatedLine []int
	}{
		"test_membership": {spanLine: 4, relatedLine: []int{2, 3, 4}},
		"test_presence":   {spanLine: 4, relatedLine: []int{2, 3, 4}},
		"test_joint":      {spanLine: 4, relatedLine: []int{2, 3, 4, 5}},
		"test_reversed":   {spanLine: 4, relatedLine: []int{2, 3, 4, 5}},
	}
	r := scanRevisions(t, base, now, "T501", "T504", "T654")
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			spec, ok := want[g.Test]
			if !ok || f.Rule.ID != "T654" || f.Witness == nil || len(f.Related) == 0 {
				t.Fatalf("unexpected %s %+v", g.Test, f)
			}
			if f.Witness.CallName != "render" {
				t.Errorf("%s: CallName = %q, want render", g.Test, f.Witness.CallName)
			}
			if f.Span.Line != spec.spanLine {
				t.Errorf("%s: Span.Line = %d, want %d", g.Test, f.Span.Line, spec.spanLine)
			}
			var gotLines []int
			for _, rel := range f.Related {
				if rel.Path != g.Declaration.Path {
					t.Errorf("%s: related path = %q, want %q", g.Test, rel.Path, g.Declaration.Path)
				}
				if !slices.Contains(gotLines, rel.Line) {
					gotLines = append(gotLines, rel.Line)
				}
			}
			slices.Sort(gotLines)
			if !slices.Equal(gotLines, spec.relatedLine) {
				t.Errorf("%s: related lines = %v, want %v", g.Test, gotLines, spec.relatedLine)
			}
			delete(want, g.Test)
			var alt []int
			if json.Unmarshal([]byte(f.Witness.Value), &alt) != nil || alt == nil || slices.Equal(alt, []int{1, 2}) || g.Test != "test_presence" && !slices.Contains(alt, 1) || (g.Test == "test_joint" || g.Test == "test_reversed") && len(alt) != 2 {
				t.Errorf("invalid admitted sequence for %s: %+v", g.Test, f.Witness)
			}
		}
	}
	if len(want) != 0 {
		t.Errorf("missing %v, run %+v", want, r.Run)
	}
}

func TestRevisionWebOpaqueSort(t *testing.T) {
	base, now := map[string]string{}, map[string]string{}
	for _, ext := range []string{"js", "ts", "tsx"} {
		file := "list.test." + ext
		base[file] = `import { it, expect } from "vitest"; it("value",()=>{const x=sort([2,1]); expect(x).toEqual([1,2])})`
		now[file] = `import { it, expect } from "vitest"; it("value",()=>{const y=sort([2,1]); expect(y).toContain(1)})`
	}
	r := scanRevisions(t, base, now, "T654")
	if r.Run.Tests != 3 || len(r.Groups) != 0 {
		t.Fatalf("expected three tests and no claims about an opaque sort, got tests=%d groups=%d", r.Run.Tests, len(r.Groups))
	}
}

func TestRevisionReplaysAllTextChecks(t *testing.T) {
	base := map[string]string{"prod.py": "def render(n):\n    return 'good'\n"}
	now := map[string]string{"prod.py": base["prod.py"]}
	for name, checks := range map[string]string{
		"partial":   "assert len(s) == 4\n    assert 'oo' in s",
		"fixed":     "assert len(s) == 4\n    assert 'good' in s",
		"different": "assert len(s) == 4\n    assert 'ba' in s",
		"scalar":    "assert 'oo' in s",
		"retained":  "assert len(s) == 4\n    assert s == 'good'",
	} {
		file := "test_" + name + ".py"
		head := "from prod import render\ndef test_" + name + "():\n    s = render(1)\n    "
		base[file] = head + "assert s == 'good'\n"
		now[file] = head + checks + "\n"
	}
	want := map[string]string{"test_partial": "T654", "test_scalar": "T501"}
	r := scanRevisions(t, base, now, "T501", "T504", "T654")
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID != want[g.Test] || f.Witness == nil {
				t.Fatalf("unexpected %s %+v", g.Test, f)
			}
			delete(want, g.Test)
			alt := f.Witness.Value
			if g.Test == "test_partial" && (json.Unmarshal([]byte(f.Witness.Value), &alt) != nil || len(alt) != 4) {
				t.Fatalf("invalid length witness %+v", f.Witness)
			}
			if !strings.Contains(alt, "oo") || alt == "good" {
				t.Errorf("%s alternative %q violates the witness contract", g.Test, alt)
			}
		}
	}
	if len(want) > 0 {
		t.Errorf("missing %v, run %+v", want, r.Run)
	}
}

func TestReversedLengthRevision(t *testing.T) {
	files := func(edited bool) map[string]string {
		g := "package p\nimport \"testing\"\n"
		p := "from lib import render\n"
		for name, condition := range map[string]string{
			"Exact":    "2 == len(x)",
			"Minimum":  "1 < len(x)",
			"TooLong":  "3 == len(x)",
			"TooShort": "2 > len(x)",
			"Guarded":  "2 == len(x)",
			"Inexact":  "9007199254740992 > len(x)",
		} {
			if !edited {
				condition = `x == "ab"`
			}
			goCheck, pyCheck := "if !("+condition+") { t.Fatal() }", "assert "+condition
			if edited && name == "Guarded" {
				goCheck = "if enabled() {" + goCheck + "}"
				pyCheck = "if enabled():\n        " + pyCheck
			}
			g += "func Test" + name + "(t *testing.T){x:=render(1); " + goCheck + "}\n"
			p += "def test_" + name + "():\n    x=render(1)\n    " + pyCheck + "\n"
		}
		return map[string]string{
			"lib.go":      "package p\nfunc render(n int) string {return \"ab\"}\n",
			"lib.py":      "def render(n): return 'ab'\n",
			"lib_test.go": g,
			"test_lib.py": p,
		}
	}
	r := scanRevisions(t, files(false), files(true), "T654")
	want := map[string]bool{"TestExact": true, "test_Exact": true, "TestMinimum": true, "test_Minimum": true}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			var alt string
			if !want[g.Test] || f.Witness == nil || json.Unmarshal([]byte(f.Witness.Value), &alt) != nil || alt == "ab" || len(alt) < 2 || strings.HasSuffix(g.Test, "Exact") && len(alt) != 2 {
				t.Errorf("unexpected result in %s with witness %+v", g.Test, f.Witness)
			}
			delete(want, g.Test)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing weaker checks %v", want)
	}
}

const sequenceLibrary = `package demo
import "external"
type Pair [2]int
type Alias = Pair
type Items []int
func fixed(x int) [2]int{return [2]int{x}}
func single(x int) [1]int{return [1]int{x}}
func unknown(x int) [external.Width]int{return [external.Width]int{x}}
func named(x int) Pair{return Pair{x,x}}
func alias(x int) Alias{return Alias{x,x}}
func zero(x int) [0]int{return [0]int{}}
func list(x int) []int{return []int{x}}
func variable(x int) Items{return Items{x}}
func render(x any) string{return "ab"}
`

func sequenceTests(source string) map[string]string {
	return map[string]string{
		"go.mod":  "module demo\n\ngo 1.23\n",
		"prod.go": sequenceLibrary,
		"prod_test.go": `package demo
import ("testing"; "github.com/stretchr/testify/assert")
` + source,
	}
}

func decodeIntSlice(raw string) ([]int, bool) {
	var ptrs []*int
	if err := json.Unmarshal([]byte(raw), &ptrs); err != nil || ptrs == nil {
		return nil, false
	}
	out := make([]int, len(ptrs))
	for i, p := range ptrs {
		if p == nil {
			return nil, false
		}
		out[i] = *p
	}
	return out, true
}

func TestDeclaredSequenceWitnesses(t *testing.T) {
	var old, now, loops string
	for _, tc := range []struct{ name, fn, lit, check string }{
		{"Short", "fixed", "[2]int{1}", "assert.Len(t,got,1)"},
		{"Partial", "fixed", "[2]int{1}", "assert.Len(t,got,2)"},
		{"Explicit", "fixed", "[2]int{1,0}", "assert.Len(t,got,2)"},
		{"Keyed", "fixed", "[2]int{0:1}", "assert.Len(t,got,1)"},
		{"Unknown", "unknown", "[1]int{1}", "assert.Contains(t,got,1)"},
		{"Single", "single", "[1]int{1}", "assert.Contains(t,got,1)"},
		{"Named", "named", "Pair{1,1}", "assert.Contains(t,got,1)"},
		{"Alias", "alias", "Alias{1,1}", "assert.Contains(t,got,1)"},
		{"List", "list", "[]int{1}", "assert.Contains(t,got,1)"},
		{"Variable", "variable", "Items{1}", "assert.Len(t,got,1)"},
		{"Zero", "zero", "[0]int{}", "assert.Len(t,got,0)"},
	} {
		start := "func Test" + tc.name + "(t *testing.T){got:=" + tc.fn + "(1);"
		old += start + "want:=" + tc.lit + ";assert.Equal(t,want,got)}\n"
		now += start + tc.check + "}\n"
		loops += start + "for _,x:=range got {assert.Equal(t,1,x)}}\n"
	}
	t.Run("changed", func(t *testing.T) {
		r := scanRevisions(t, sequenceTests(old), sequenceTests(now), "T654")
		want := map[string]struct {
			callName string
			orig     []int
			admits   func([]int) bool
		}{
			"TestExplicit": {"fixed", []int{1, 0}, func(v []int) bool { return len(v) == 2 }},
			"TestNamed":    {"named", []int{1, 1}, func(v []int) bool { return len(v) == 2 && slices.Contains(v, 1) }},
			"TestAlias":    {"alias", []int{1, 1}, func(v []int) bool { return len(v) == 2 && slices.Contains(v, 1) }},
			"TestList":     {"list", []int{1}, func(v []int) bool { return slices.Contains(v, 1) }},
			"TestVariable": {"variable", []int{1}, func(v []int) bool { return len(v) == 1 }},
		}
		for _, g := range r.Groups {
			for _, f := range g.Findings {
				w, ok := want[g.Test]
				if !ok {
					t.Errorf("%s: unexpected revision finding %+v", g.Test, f)
					continue
				}
				if f.Witness == nil || f.Witness.Type != "revision_pair" || !f.Witness.Validated ||
					f.Witness.ValidatedValue != f.Witness.Value || f.Witness.RejectingKind != "equality" {
					t.Errorf("%s: invalid witness evidence %+v", g.Test, f.Witness)
					delete(want, g.Test)
					continue
				}
				if f.Witness.CallName != w.callName || f.Span.Path != g.Declaration.Path || f.Span.Line != g.Declaration.Line || len(f.Related) == 0 {
					t.Errorf("%s: unexpected attribution span=%+v related=%+v call=%q want=%q", g.Test, f.Span, f.Related, f.Witness.CallName, w.callName)
				}
				for _, rel := range f.Related {
					if rel.Path != g.Declaration.Path || rel.Line != g.Declaration.Line {
						t.Errorf("%s: related span %+v outside test line %d", g.Test, rel, g.Declaration.Line)
					}
				}
				alt, validInts := decodeIntSlice(f.Witness.Value)
				if !validInts || slices.Equal(alt, w.orig) || !w.admits(alt) {
					t.Errorf("%s: invalid replacement %+v", g.Test, f.Witness)
				}
				delete(want, g.Test)
			}
		}
		if len(want) > 0 {
			t.Errorf("missing revisions %v", want)
		}
	})
	t.Run("empty", func(t *testing.T) {
		assertRC15Results(t, scanRC15Files(t, sequenceTests(loops)), []string{"TestZero", "TestList", "TestVariable"},
			[]string{"TestSingle", "TestNamed", "TestAlias", "TestExplicit"}, []string{"TestUnknown"})
	})
}

func TestSequenceArgumentIdentity(t *testing.T) {
	var old, now string
	for _, tc := range []struct{ name, before, after string }{
		{"Array", "[1]int{1}", "[...]int{1}"},
		{"Slice", "[]int{1}", "[]int{1}"},
		{"Kind", "[1]int{1}", "[]int{1}"},
		{"Element", "[]int{1}", "[]int64{1}"},
		{"Shadow", "[]int{1}", "[]int{1}"},
		{"Extent", "[3]int{1}", "[2]int{1}"},
		{"Partial", "[2]int{1}", "[2]int{1}"},
		{"AliasArray", "Input{1,1}", "Input{1,1}"},
		{"AliasSlice", "SInput{1,1}", "SInput{1,1}"},
	} {
		start := "func Test" + tc.name + "(t *testing.T){"
		old += start + "arg:=" + tc.before + ";s:=render(arg);if s!=\"ab\"{t.Fatal()}}\n"
		if tc.name == "Shadow" {
			start += "type int int64;"
		}
		now += start + "arg:=" + tc.after + ";s:=render(arg);if len(s)!=2{t.Fatal()}}\n"
	}
	args := func(src, aliasDefs string) map[string]string {
		files := sequenceTests(src)
		files["prod.go"] += "\ntype DistinctA [2]int\ntype DistinctB [2]int\ntype DistinctSA []int\ntype DistinctSB []int\n"
		files["prod_test.go"] = "package demo\nimport \"testing\"\n" + aliasDefs + src
		return files
	}
	r := scanRevisions(t, args(old, "type Input = DistinctA\ntype SInput = DistinctSA\n"), args(now, "type Input = DistinctB\ntype SInput = DistinctSB\n"), "T654")
	var got []string
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			var alt string
			if f.Witness == nil || json.Unmarshal([]byte(f.Witness.Value), &alt) != nil || alt == "ab" || len(alt) != 2 {
				t.Errorf("%s: invalid replacement %+v", g.Test, f.Witness)
			}
			got = append(got, g.Test)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"TestArray", "TestSlice"}) {
		t.Errorf("comparable calls in %v", got)
	}
}

func TestLoopSequenceUniformity(t *testing.T) {
	files := sequenceTests(`
func TestPartial(t *testing.T){items:=[2]string{"a"};for _,x:=range items{y:=pick(x);assert.Contains(t,[]string{"red","blue"},y)}}
func TestWritten(t *testing.T){for _,x:=range [2]string{"a",""}{y:=pick(x);assert.Contains(t,[]string{"red","blue"},y)}}
func TestUniform(t *testing.T){for _,x:=range [2]string{"a","a"}{y:=pick(x);assert.Contains(t,[]string{"red","blue"},y)}}
`)
	files["prod.go"] += `var colors = map[string]string{"a":"red","":"blue"}
func pick(name string) string { return colors[name] }`
	r := scanTempFiles(t, files, "T309")
	var got []string
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Witness == nil || f.ReplayScope != "loop" {
				t.Errorf("%s: missing loop witness", g.Test)
			}
			got = append(got, g.Test)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"TestPartial", "TestWritten"}) {
		t.Errorf("varying inputs in %v", got)
	}
}
