package engine

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	graphlower "github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// factsOf serializes lowered graph facts (including unexported fields such as
// Test.checkOrder and Value.iterationBound) using stable in-process pointer
// identity and sorted map keys. Unexpected key or value kinds fail loudly.
func factsOf(t *testing.T, tests any) string {
	t.Helper()
	visited := map[uintptr]bool{}
	var out strings.Builder
	var write func(v reflect.Value)
	write = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer:
			if v.IsNil() {
				out.WriteString("nil ")
				return
			}
			ptr := v.Pointer()
			fmt.Fprintf(&out, "p(0x%x) ", ptr)
			if !visited[ptr] {
				visited[ptr] = true
				write(v.Elem())
			}
		case reflect.Slice:
			if v.IsNil() {
				out.WriteString("nil[] ")
				return
			}
			fmt.Fprintf(&out, "s(0x%x,%d)[", v.Pointer(), v.Len())
			for i := range v.Len() {
				write(v.Index(i))
			}
			out.WriteString("] ")
		case reflect.Array:
			out.WriteString("[")
			for i := range v.Len() {
				write(v.Index(i))
			}
			out.WriteString("] ")
		case reflect.Struct:
			out.WriteString("{")
			for i := range v.NumField() {
				write(v.Field(i))
			}
			out.WriteString("} ")
		case reflect.Map:
			if v.IsNil() {
				out.WriteString("nilmap ")
				return
			}
			type entry struct {
				key string
				val reflect.Value
			}
			var entries []entry
			for iter := v.MapRange(); iter.Next(); {
				k := iter.Key()
				var ks string
				switch {
				case k.Type() == reflect.TypeFor[graph.Span]():
					ks = fmt.Sprintf("%#v", k)
				case k.Kind() == reflect.String:
					ks = fmt.Sprintf("%q", k.String())
				case k.Kind() == reflect.Pointer:
					ks = fmt.Sprintf("0x%x", k.Pointer())
				case k.Kind() == reflect.Int || k.Kind() == reflect.Int64:
					ks = fmt.Sprintf("%d", k.Int())
				default:
					t.Fatalf("factsOf: unexpected map key kind %s (%s)", k.Kind(), k.Type())
				}
				entries = append(entries, entry{ks, iter.Value()})
			}
			slices.SortFunc(entries, func(a, b entry) int { return cmp.Compare(a.key, b.key) })
			fmt.Fprintf(&out, "m(0x%x)[", v.Pointer())
			for _, e := range entries {
				out.WriteString(e.key + "=")
				write(e.val)
				out.WriteString("; ")
			}
			out.WriteString("] ")
		case reflect.Interface:
			if v.IsNil() {
				out.WriteString("nil ")
				return
			}
			write(v.Elem())
		case reflect.Func:
			fmt.Fprintf(&out, "fn(0x%x) ", v.Pointer())
		case reflect.Bool:
			fmt.Fprintf(&out, "%t ", v.Bool())
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			fmt.Fprintf(&out, "%d ", v.Int())
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			fmt.Fprintf(&out, "%d ", v.Uint())
		case reflect.Float32, reflect.Float64:
			fmt.Fprintf(&out, "%g ", v.Float())
		case reflect.String:
			fmt.Fprintf(&out, "%q ", v.String())
		default:
			t.Fatalf("factsOf: unexpected value kind %s (%s)", v.Kind(), v.Type())
		}
	}
	write(reflect.ValueOf(tests))
	return out.String()
}

func TestSpanKeyFacts(t *testing.T) {
	a := graph.Span{Path: "src/lib.rs", Line: 1, Column: 2, Start: 1, End: 4}
	b := a
	b.End++
	// Use a private field like the compile-time check set on graph.Test.
	facts := struct{ sites map[graph.Span]int }{map[graph.Span]int{a: 1, b: 2}}
	before := factsOf(t, &facts)
	for range 20 {
		if factsOf(t, &facts) != before {
			t.Fatal("unchanged span map was unstable")
		}
	}
	facts.sites[a], facts.sites[b] = 2, 1
	if factsOf(t, &facts) == before {
		t.Fatal("span value swap went undetected")
	}
	facts.sites[a] = 1
	delete(facts.sites, b)
	b.Path = "tests/lib.rs"
	facts.sites[b] = 2
	if factsOf(t, &facts) == before {
		t.Fatal("different span at the same offsets went undetected")
	}
}

func evaluateRows(t *testing.T, plan *query.Plan, opts Options, path string, tests []*graph.Test) *Report {
	t.Helper()
	s := &snapshot{read: func(path string, consume graphlower.Consumer) ([]*graph.Test, error) {
		live := &graphlower.Retention{Path: path, Limit: graph.FileLimit}
		if err := consume([]graphlower.DeclarationRows{{Tests: tests}}, live); err != nil {
			return nil, err
		}
		return nil, nil
	}}
	r, lost, err := s.fullFile(path, plan, opts)
	if err != nil || lost || r == nil {
		t.Fatalf("%s: lost=%t, error %v", path, lost, err)
	}
	return r
}

// TestRuleEvaluationDoesNotMutateFacts evaluates lowered
// *graph.Test objects for all bundled live-surface rule examples and verifies
// that neither current nor base graph facts change, paired with multi-file
// repeated stability and four defeating mutation controls.
func TestRuleEvaluationDoesNotMutateFacts(t *testing.T) {
	var src []query.Source
	for _, dir := range []string{"../../predicates", "../../rules"} {
		mods, err := query.LoadModules(filepath.FromSlash(dir))
		if err != nil {
			t.Fatal(err)
		}
		src = append(src, mods...)
	}
	plan, err := query.Compile(src, Registry())
	if err != nil {
		t.Fatal(err)
	}
	conventions := frameworks.Builtin()

	buildSnapshot := func(label string, raw map[string]string) (*snapshot, map[string][]*graph.Test) {
		tracked, selected, files := map[string]bool{}, map[string]bool{}, map[string]string{}
		paths := make([]string, 0, len(raw))
		for rawPath, content := range raw {
			fpath := query.NormalizeExamplePath(rawPath)
			files[fpath], tracked[fpath], selected[fpath] = content, true, true
			paths = append(paths, fpath)
		}
		slices.Sort(paths)
		idx := index.New(tracked, conventions)
		for _, fpath := range paths {
			if addErr := idx.Add(fpath, []byte(files[fpath])); addErr != nil {
				t.Fatalf("%s: add %s: %v", label, fpath, addErr)
			}
		}
		open := idx.Open()
		byFile := map[string][]*graph.Test{}
		for _, fpath := range paths {
			lowered, readErr := open.Tests(fpath, graph.FileLimit)
			if readErr != nil {
				t.Fatalf("%s: lower %s: %v", label, fpath, readErr)
			}
			if ft := lowered; len(ft) > 0 {
				byFile[fpath] = ft
			}
		}
		if failed := open.Failed(); len(failed) > 0 {
			t.Fatalf("%s: unexpected index failures: %+v", label, failed)
		}
		return &snapshot{
			files: files, selected: selected, tracked: tracked, index: idx,
			failed: open.Failed,
		}, byFile
	}

	verify := func(label string, r *Report, tests int) {
		t.Helper()
		if len(r.Run.Errors) != 0 || len(r.Diagnostics) != tests {
			t.Fatalf("%s: got %d diagnostics for %d tests, errors: %+v", label, len(r.Diagnostics), tests, r.Run.Errors)
		}
	}
	checked := 0
	for _, rule := range plan.Rules {
		for _, ex := range rule.Examples {
			label := rule.ID + "/" + ex.Name
			curSnap, byFile := buildSnapshot(label+" (current)", ex.Files)
			if len(byFile) == 0 {
				continue
			}
			var oldSnap *snapshot
			var baseByFile map[string][]*graph.Test
			var beforeBase string
			if len(ex.Before) > 0 {
				oldSnap, baseByFile = buildSnapshot(label+" (before)", ex.Before)
				beforeBase = factsOf(t, baseByFile)
			}
			before := factsOf(t, byFile)
			rep := newReport(plan.Digest)
			total := 0
			opts := Options{Rules: []string{rule.ID}, Diagnostics: true}
			for _, fpath := range slices.Sorted(maps.Keys(byFile)) {
				tests := byFile[fpath]
				if oldSnap == nil {
					verify(label, evaluateRows(t, plan, opts, fpath, tests), len(tests))
					continue
				}
				prevTests := baseByFile[fpath]
				paired := map[*graph.Test]*graph.Test{}
				byKey := map[caseIdentity][]*graph.Test{}
				for _, bt := range prevTests {
					byKey[pairKey(bt)] = append(byKey[pairKey(bt)], bt)
				}
				for _, cur := range tests {
					if list := byKey[pairKey(cur)]; len(list) == 1 {
						paired[cur] = list[0]
					}
				}
				rep.compareFile(plan, opts, curSnap, oldSnap, fpath, tests, priorEvidence{tests: prevTests, paired: paired})
				total += len(tests)
				verify(label, rep, total)
			}
			if factsOf(t, byFile) != before {
				t.Fatalf("%s/%s: evaluation mutated current graph facts", rule.ID, ex.Name)
			}
			if oldSnap != nil && factsOf(t, baseByFile) != beforeBase {
				t.Fatalf("%s/%s: evaluation mutated base graph facts", rule.ID, ex.Name)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("expected at least one bundled rule example to be checked")
	}

	// Direct positive evaluation controls: verify live test-scope evaluation
	// (evaluateRows) and base-paired change evaluation (compareFile) actually
	// emit real grouped findings, not merely empty reports and diagnostics.
	_, posFiles := buildSnapshot("positive test rule", map[string]string{
		"test_pos.py": "def test_pos():\n    assert True\n",
	})
	posRep := evaluateRows(t, plan, Options{Rules: []string{"T405"}, Diagnostics: true}, "test_pos.py", posFiles["test_pos.py"])
	if len(posRep.Run.Errors) != 0 || len(posRep.Diagnostics) != 1 || len(posRep.Groups) != 1 || len(posRep.Groups[0].Findings) != 1 || posRep.Groups[0].Findings[0].Rule.ID != "T405" || posRep.Groups[0].Findings[0].ID == "" {
		t.Fatalf("positive test-scope control did not emit T405 finding: errs=%v diags=%d groups=%+v", posRep.Run.Errors, len(posRep.Diagnostics), posRep.Groups)
	}

	baseSnap, baseFiles := buildSnapshot("positive change base", map[string]string{
		"prod.py":     "def score(n):\n    return n + 1\n",
		"test_chg.py": "from prod import score\ndef test_chg():\n    assert score(1) == 2\n",
	})
	curSnap, curFiles := buildSnapshot("positive change current", map[string]string{
		"prod.py":     "def score(n):\n    return n + 1\n",
		"test_chg.py": "from prod import score\ndef test_chg():\n    assert score(1) > 0\n",
	})
	chgRep := newReport(plan.Digest)
	chgRep.compareFile(plan, Options{Rules: []string{"T501"}, Diagnostics: true}, curSnap, baseSnap, "test_chg.py", curFiles["test_chg.py"], priorEvidence{
		tests:  baseFiles["test_chg.py"],
		paired: map[*graph.Test]*graph.Test{curFiles["test_chg.py"][0]: baseFiles["test_chg.py"][0]},
	})
	if len(chgRep.Run.Errors) != 0 || len(chgRep.Diagnostics) != 1 || len(chgRep.Groups) != 1 || len(chgRep.Groups[0].Findings) != 1 || chgRep.Groups[0].Findings[0].Rule.ID != "T501" || chgRep.Groups[0].Findings[0].ID == "" {
		t.Fatalf("positive change-scope control did not emit T501 finding: errs=%v diags=%d groups=%+v", chgRep.Run.Errors, len(chgRep.Diagnostics), chgRep.Groups)
	}

	// Stability control: repeated comparison on an unchanged multi-file graph
	// with a shared pointer across files must agree every time.
	_, multiFiles := buildSnapshot("stability", map[string]string{
		"prod.py":   "def double(n):\n    return n * 2\n",
		"test_a.py": "from prod import double\ndef test_a():\n    x = double(1)\n    assert x == 2\n    assert x > 0\n",
		"test_b.py": "from prod import double\ndef test_b():\n    y = double(2)\n    assert y == 4\n    assert y > 0\n",
	})
	multiFiles["test_b.py"][0].Values = append(multiFiles["test_b.py"][0].Values, multiFiles["test_a.py"][0].Values[0])
	multiBefore := factsOf(t, multiFiles)
	for i := range 20 {
		if factsOf(t, multiFiles) != multiBefore {
			t.Fatalf("iteration %d: factsOf was non-deterministic on unchanged multi-file shared graph", i)
		}
	}
	for _, fpath := range slices.Sorted(maps.Keys(multiFiles)) {
		verify(fpath, evaluateRows(t, plan, Options{Diagnostics: true}, fpath, multiFiles[fpath]), len(multiFiles[fpath]))
	}
	if factsOf(t, multiFiles) != multiBefore {
		t.Fatal("evaluation mutated multi-file shared graph facts")
	}

	// Four defeating mutation controls on a real lowered test with two checks.
	_, ctrlFiles := buildSnapshot("mutation controls", map[string]string{
		"test_ctrl.py": "def test_ctrl():\n    xs = [1, 2]\n    assert xs[0] == 1\n    assert xs[1] == 2\n",
	})
	ctrlTest := ctrlFiles["test_ctrl.py"][0]

	before := factsOf(t, ctrlFiles)
	ctrlTest.Name += "_mutated"
	if factsOf(t, ctrlFiles) == before {
		t.Fatal("exported field control failed: Test.Name write undetected")
	}

	before = factsOf(t, ctrlFiles)
	ctrlTest.Values[0].Iterates(3, 5)
	if factsOf(t, ctrlFiles) == before {
		t.Fatal("unexported iterationBound control failed: Value.Iterates write undetected")
	}

	c0, c1 := ctrlTest.Checks[0], ctrlTest.Checks[1]
	ord0, ord1 := ctrlTest.CheckOrder(c0), ctrlTest.CheckOrder(c1)
	if ord0 == ord1 {
		ctrlTest.SetOrder(c0, 1)
		ctrlTest.SetOrder(c1, 2)
		ord0, ord1 = 1, 2
	}
	before = factsOf(t, ctrlFiles)
	ctrlTest.SetOrder(c0, ord1)
	ctrlTest.SetOrder(c1, ord0)
	if factsOf(t, ctrlFiles) == before {
		t.Fatal("non-string map checkOrder swap control failed")
	}

	before = factsOf(t, ctrlFiles)
	copied := *ctrlTest.Checks[0]
	ctrlTest.Checks[0] = &copied
	if factsOf(t, ctrlFiles) == before {
		t.Fatal("pointer replacement control failed: structurally equal copy undetected")
	}
}
