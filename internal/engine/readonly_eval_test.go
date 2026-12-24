package engine

import (
	"cmp"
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
// Test.checkOrder and Value.iterationBound, stable in-process pointer identity,
// and deterministically sorted map entries — without calling
// reflect.Value.Interface() on unexported values. Two calls on the same
// in-process graph agree only if nothing mutated or replaced any object.
func factsOf(tests map[string][]*graph.Test) string {
	visited := map[uintptr]bool{}
	var writeKey func(out *strings.Builder, v reflect.Value)
	writeKey = func(out *strings.Builder, v reflect.Value) {
		if !v.IsValid() {
			out.WriteString("invalid")
			return
		}
		switch v.Kind() {
		case reflect.Pointer:
			if v.IsNil() {
				out.WriteString("nil")
			} else {
				fmt.Fprintf(out, "0x%x", v.Pointer())
			}
		case reflect.String:
			fmt.Fprintf(out, "%q", v.String())
		case reflect.Bool:
			fmt.Fprintf(out, "%t", v.Bool())
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			fmt.Fprintf(out, "%d", v.Int())
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			fmt.Fprintf(out, "%d", v.Uint())
		case reflect.Float32, reflect.Float64:
			fmt.Fprintf(out, "%g", v.Float())
		case reflect.Struct:
			out.WriteString("{")
			for i := range v.NumField() {
				if i > 0 {
					out.WriteString(",")
				}
				writeKey(out, v.Field(i))
			}
			out.WriteString("}")
		case reflect.Array:
			out.WriteString("[")
			for i := range v.Len() {
				if i > 0 {
					out.WriteString(",")
				}
				writeKey(out, v.Index(i))
			}
			out.WriteString("]")
		case reflect.Interface:
			if v.IsNil() {
				out.WriteString("nil")
			} else {
				writeKey(out, v.Elem())
			}
		default:
			fmt.Fprintf(out, "%s", v.Kind())
		}
	}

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
			ptr := v.Pointer()
			fmt.Fprintf(out, "ptr(0x%x) ", ptr)
			if !visited[ptr] {
				visited[ptr] = true
				write(out, v.Elem())
			}
		case reflect.Slice:
			if v.IsNil() {
				out.WriteString("nilslice ")
				return
			}
			fmt.Fprintf(out, "slice(0x%x,%d)[", v.Pointer(), v.Len())
			for i := range v.Len() {
				write(out, v.Index(i))
			}
			out.WriteString("] ")
		case reflect.Array:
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
			type entry struct {
				key string
				val reflect.Value
			}
			var entries []entry
			iter := v.MapRange()
			for iter.Next() {
				var kb strings.Builder
				writeKey(&kb, iter.Key())
				entries = append(entries, entry{key: kb.String(), val: iter.Value()})
			}
			slices.SortFunc(entries, func(a, b entry) int { return cmp.Compare(a.key, b.key) })
			fmt.Fprintf(out, "map(0x%x)[", v.Pointer())
			for _, e := range entries {
				out.WriteString(e.key)
				out.WriteString("=")
				write(out, e.val)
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
			fmt.Fprintf(out, "func(0x%x) ", v.Pointer())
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
// paired with repeated multi-file stability checks and defeating mutation
// controls for exported fields, unexported Value.iterationBound, swapped
// entries in non-string map Test.checkOrder, and structurally equal pointer
// replacement.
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

	// Stability control: repeated comparison on an unchanged multi-file graph
	// with shared graph pointers must always compare equal despite randomized
	// Go map iteration order.
	multiSnap, multiFiles := buildSnapshot(map[string]string{
		"prod.py":   "def double(n):\n    return n * 2\n",
		"test_a.py": "from prod import double\ndef test_a():\n    x = double(1)\n    assert x == 2\n    assert x > 0\n",
		"test_b.py": "from prod import double\ndef test_b():\n    y = double(2)\n    assert y == 4\n    assert y > 0\n",
	})
	if len(multiFiles["test_a.py"]) != 1 || len(multiFiles["test_b.py"]) != 1 {
		t.Fatalf("expected 1 test per file in multi-file fixture, got %d and %d", len(multiFiles["test_a.py"]), len(multiFiles["test_b.py"]))
	}
	// Share a value node across both files' tests to exercise cross-file pointer identity.
	shared := multiFiles["test_a.py"][0].Values[0]
	multiFiles["test_b.py"][0].Values = append(multiFiles["test_b.py"][0].Values, shared)
	multiBefore := factsOf(multiFiles)
	for i := range 20 {
		if got := factsOf(multiFiles); got != multiBefore {
			t.Fatalf("iteration %d: factsOf was non-deterministic on unchanged multi-file shared graph", i)
		}
	}
	multiRep := &Report{Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}}}
	for _, fpath := range slices.Sorted(mapsKeys(multiFiles)) {
		multiRep.analyze(plan, Options{Diagnostics: true}, multiSnap, nil, multiFiles[fpath], nil, nil, nil, false)
	}
	if got := factsOf(multiFiles); got != multiBefore {
		t.Fatal("Report.analyze mutated multi-file shared graph facts")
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

	// 4. Replacing a pointer with a structurally equal copy must be detected.
	beforeReplace := factsOf(ctrlFiles)
	copied := *ctrlTest.Checks[0]
	ctrlTest.Checks[0] = &copied
	if factsOf(ctrlFiles) == beforeReplace {
		t.Fatal("pointer replacement control failed: factsOf did not detect replacement by a structurally equal copy")
	}
}
