package engine

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// factsOf serializes all graph facts — including unexported fields such as
// Test.checkOrder and Value.iterationBound, pointer identity, and non-string
// map entries — without calling reflect.Value.Interface() on unexported values.
// Two calls agree only if nothing mutated the graph in between.
func factsOf(tests map[string][]*graph.Test) string {
	seen := map[uintptr]int{}
	var write func(out *strings.Builder, v reflect.Value)
	write = func(out *strings.Builder, v reflect.Value) {
		if !v.IsValid() {
			out.WriteString("invalid ")
			return
		}
		switch v.Kind() {
		case reflect.Pointer:
			if v.IsNil() {
				out.WriteString("nil ")
				return
			}
			n, known := seen[v.Pointer()]
			if !known {
				n = len(seen)
				seen[v.Pointer()] = n
			}
			fmt.Fprintf(out, "#%d ", n)
			if !known {
				write(out, v.Elem())
			}
		case reflect.Slice, reflect.Array:
			out.WriteString("[")
			for i := range v.Len() {
				write(out, v.Index(i))
			}
			out.WriteString("] ")
		case reflect.Struct:
			out.WriteString("{")
			for i := range v.NumField() {
				write(out, v.Field(i))
			}
			out.WriteString("} ")
		case reflect.Map:
			if v.IsNil() {
				out.WriteString("nilmap ")
				return
			}
			var entries []string
			iter := v.MapRange()
			for iter.Next() {
				var kb, vb strings.Builder
				k := iter.Key()
				if k.Kind() == reflect.Pointer && !k.IsNil() {
					if n, known := seen[k.Pointer()]; known {
						fmt.Fprintf(&kb, "#%d", n)
					} else {
						write(&kb, k)
					}
				} else {
					write(&kb, k)
				}
				write(&vb, iter.Value())
				entries = append(entries, kb.String()+"="+vb.String())
			}
			slices.Sort(entries)
			out.WriteString("map[")
			for _, e := range entries {
				out.WriteString(e)
				out.WriteString("; ")
			}
			out.WriteString("] ")
		case reflect.Interface:
			if v.IsNil() {
				out.WriteString("nil ")
				return
			}
			write(out, v.Elem())
		case reflect.Func:
			fmt.Fprintf(out, "func(%t) ", !v.IsNil())
		case reflect.Bool:
			fmt.Fprintf(out, "%t ", v.Bool())
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			fmt.Fprintf(out, "%d ", v.Int())
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			fmt.Fprintf(out, "%d ", v.Uint())
		case reflect.Float32, reflect.Float64:
			fmt.Fprintf(out, "%g ", v.Float())
		case reflect.String:
			fmt.Fprintf(out, "%q ", v.String())
		default:
			fmt.Fprintf(out, "%s ", v.Kind())
		}
	}
	var out strings.Builder
	write(&out, reflect.ValueOf(tests))
	return out.String()
}

// TestRuleEvaluationDoesNotMutateFacts runs the production Report.analyze
// boundary over lowered *graph.Test objects for all bundled live-surface rule
// examples and verifies that neither current nor base graph facts change,
// paired with defeating mutation controls for exported fields, unexported
// Value.iterationBound, and swapped entries in non-string map Test.checkOrder.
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
	waiting := map[string]bool{}
	for _, w := range language.Waiting() {
		waiting[w.Name] = true
	}
	conventions := frameworks.Builtin()

	buildSnapshot := func(raw map[string]string) (*snapshot, map[string][]*graph.Test) {
		tracked := map[string]bool{}
		selected := map[string]bool{}
		files := map[string]string{}
		paths := make([]string, 0, len(raw))
		for rawPath, content := range raw {
			fpath := query.NormalizeExamplePath(rawPath)
			files[fpath] = content
			tracked[fpath] = true
			selected[fpath] = true
			paths = append(paths, fpath)
		}
		slices.Sort(paths)
		idx := index.New(tracked, conventions)
		for _, fpath := range paths {
			idx.Add(fpath, []byte(files[fpath]))
		}
		open := idx.Open()
		byFile := map[string][]*graph.Test{}
		for _, fpath := range paths {
			if ft := open.Tests(fpath); len(ft) > 0 {
				byFile[fpath] = ft
			}
		}
		snap := &snapshot{
			files:    files,
			selected: selected,
			tracked:  tracked,
			index:    idx,
			lower:    func(p string) []*graph.Test { return byFile[p] },
			failed:   open.Failed,
		}
		return snap, byFile
	}

	checked := 0
	for _, rule := range plan.Rules {
		for _, ex := range rule.Examples {
			if waiting[ex.Surface] {
				continue
			}
			curSnap, byFile := buildSnapshot(ex.Files)
			if len(byFile) == 0 {
				continue
			}
			var oldSnap *snapshot
			var baseByFile map[string][]*graph.Test
			var beforeBase string
			if len(ex.Before) > 0 {
				oldSnap, baseByFile = buildSnapshot(ex.Before)
				beforeBase = factsOf(baseByFile)
			}
			before := factsOf(byFile)

			rep := &Report{Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}}}
			opts := Options{Rules: []string{rule.ID}, Diagnostics: true}
			for _, fpath := range slices.Sorted(mapsKeys(byFile)) {
				tests := byFile[fpath]
				var prevTests []*graph.Test
				var paired map[*graph.Test]*graph.Test
				if oldSnap != nil {
					prevTests = baseByFile[fpath]
					paired = map[*graph.Test]*graph.Test{}
					byKey := map[string][]*graph.Test{}
					for _, bt := range prevTests {
						byKey[pairKey(bt)] = append(byKey[pairKey(bt)], bt)
					}
					for _, cur := range tests {
						if list := byKey[pairKey(cur)]; len(list) == 1 {
							paired[cur] = list[0]
						}
					}
				}
				rep.analyze(plan, opts, curSnap, oldSnap, tests, prevTests, paired, nil, false)
			}
			if after := factsOf(byFile); after != before {
				t.Fatalf("%s/%s: Report.analyze mutated current graph facts", rule.ID, ex.Name)
			}
			if oldSnap != nil {
				if afterBase := factsOf(baseByFile); afterBase != beforeBase {
					t.Fatalf("%s/%s: Report.analyze mutated base graph facts", rule.ID, ex.Name)
				}
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("expected at least one bundled rule example to be checked")
	}

	// Defeating mutation controls on a real lowered test with two checks.
	_, ctrlFiles := buildSnapshot(map[string]string{
		"test_ctrl.py": "def test_ctrl():\n    xs = [1, 2]\n    assert xs[0] == 1\n    assert xs[1] == 2\n",
	})
	ctrlAll := ctrlFiles["test_ctrl.py"]
	if len(ctrlAll) != 1 || len(ctrlAll[0].Checks) < 2 || len(ctrlAll[0].Values) == 0 {
		t.Fatalf("control fixture expected 1 test with >=2 checks and values, got %d tests", len(ctrlAll))
	}
	ctrlTest := ctrlAll[0]

	// 1. Exported field write must be detected.
	beforeName := factsOf(ctrlFiles)
	ctrlTest.Name += "_mutated"
	if factsOf(ctrlFiles) == beforeName {
		t.Fatal("exported mutation control failed: factsOf did not detect Test.Name write")
	}

	// 2. Unexported Value.iterationBound write via Iterates must be detected.
	beforeBound := factsOf(ctrlFiles)
	ctrlTest.Values[0].Iterates(3, 5)
	if factsOf(ctrlFiles) == beforeBound {
		t.Fatal("unexported iterationBound control failed: factsOf did not detect Value.Iterates write")
	}

	// 3. Swapping two existing entries in non-string map Test.checkOrder (same map length) must be detected.
	c0, c1 := ctrlTest.Checks[0], ctrlTest.Checks[1]
	ord0, ord1 := ctrlTest.CheckOrder(c0), ctrlTest.CheckOrder(c1)
	if ord0 == ord1 {
		ctrlTest.SetOrder(c0, 1)
		ctrlTest.SetOrder(c1, 2)
		ord0, ord1 = 1, 2
	}
	beforeOrder := factsOf(ctrlFiles)
	ctrlTest.SetOrder(c0, ord1)
	ctrlTest.SetOrder(c1, ord0)
	if factsOf(ctrlFiles) == beforeOrder {
		t.Fatal("non-string map checkOrder swap control failed: factsOf did not detect swapped check orders")
	}
}
