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

// factsOf serializes the exported graph facts and pointer identity of lowered
// tests. Two calls agree only if nothing mutated the graph in between.
func factsOf(tests map[string][]*graph.Test) string {
	var out strings.Builder
	seen := map[uintptr]int{}
	var write func(v reflect.Value)
	write = func(v reflect.Value) {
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
			fmt.Fprintf(&out, "#%d ", n)
			if !known {
				write(v.Elem())
			}
		case reflect.Slice, reflect.Array:
			out.WriteString("[")
			for i := range v.Len() {
				write(v.Index(i))
			}
			out.WriteString("] ")
		case reflect.Struct:
			for i := range v.NumField() {
				if v.Type().Field(i).IsExported() {
					write(v.Field(i))
				}
			}
		case reflect.Map:
			keys := v.MapKeys()
			if v.Type().Key().Kind() != reflect.String {
				fmt.Fprintf(&out, "%d entries ", len(keys))
				return
			}
			slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
			for _, k := range keys {
				out.WriteString(k.String() + ": ")
				write(v.MapIndex(k))
			}
		case reflect.Interface, reflect.Func:
			fmt.Fprintf(&out, "%t ", v.IsNil())
		default:
			fmt.Fprintf(&out, "%v ", v)
		}
	}
	write(reflect.ValueOf(tests))
	return out.String()
}

// TestRuleEvaluationDoesNotMutateFacts verifies that rule, predicate, and
// evidence evaluation never writes into lowered *graph.Test objects across all
// bundled rule examples on live surfaces, paired with a defeating mutation
// control that proves factsOf detects writes.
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

	lowerFiles := func(raw map[string]string) (map[string][]*graph.Test, map[string]bool, []*graph.Test) {
		tracked := map[string]bool{}
		paths := make([]string, 0, len(raw))
		norm := make(map[string]string, len(raw))
		for rawPath, content := range raw {
			fpath := query.NormalizeExamplePath(rawPath)
			norm[fpath] = content
			tracked[fpath] = true
			paths = append(paths, fpath)
		}
		slices.Sort(paths)
		idx := index.New(tracked, conventions)
		for _, fpath := range paths {
			idx.Add(fpath, []byte(norm[fpath]))
		}
		open := idx.Open()
		byFile := map[string][]*graph.Test{}
		var all []*graph.Test
		for _, fpath := range paths {
			ft := open.Tests(fpath)
			byFile[fpath] = ft
			all = append(all, ft...)
		}
		return byFile, tracked, all
	}

	checked := 0
	var controlTests map[string][]*graph.Test
	for _, rule := range plan.Rules {
		for _, ex := range rule.Examples {
			if waiting[ex.Surface] {
				continue
			}
			byFile, tracked, allTests := lowerFiles(ex.Files)
			if len(allTests) == 0 {
				continue
			}
			if controlTests == nil {
				controlTests = byFile
			}
			before := factsOf(byFile)
			dummy := &Report{Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}}}
			switch rule.Scope {
			case "test":
				for _, test := range allTests {
					if test.Skipped {
						continue
					}
					a := newArena()
					a.domains = fileDomains(byFile[test.Path])
					a.fileTests = byFile[test.Path]
					a.tracked = tracked
					root := a.wrap(test)
					g := &Group{Declaration: test.Span, Test: test.Name}
					res, err := plan.EvalRule(rule.ID, "test", fields{"test": root}, a.fact)
					if err != nil {
						t.Fatalf("%s/%s: EvalRule failed: %v", rule.ID, ex.Name, err)
					}
					dummy.collect(g, a, res)
				}
			case "family":
				families := map[string][]*graph.Test{}
				for _, test := range allTests {
					if key := bucket(test); key != "" {
						families[key] = append(families[key], test)
					}
				}
				for _, key := range slices.Sorted(mapsKeys(families)) {
					famTests := families[key]
					if len(famTests) < 2 {
						continue
					}
					a := newArena()
					a.fileTests = famTests
					a.tracked = tracked
					family := a.family(famTests)
					g := &Group{Declaration: famTests[0].Span, Test: famTests[0].Name}
					res, err := plan.EvalRule(rule.ID, "family", fields{"family": family, "families": []*node{family}}, a.fact)
					if err != nil {
						t.Fatalf("%s/%s: EvalRule(family) failed: %v", rule.ID, ex.Name, err)
					}
					dummy.collect(g, a, res)
				}
			case "change":
				if len(ex.Before) == 0 {
					continue
				}
				baseByFile, _, baseAll := lowerFiles(ex.Before)
				beforeBase := factsOf(baseByFile)
				baseByName := map[string]*graph.Test{}
				for _, bt := range baseAll {
					baseByName[bt.Path+"::"+bt.Name] = bt
				}
				for _, cur := range allTests {
					prev := baseByName[cur.Path+"::"+cur.Name]
					if prev == nil {
						continue
					}
					a := newArena()
					a.fileTests = byFile[cur.Path]
					a.tracked = tracked
					ch := a.change(prev, cur, nil, nil)
					g := &Group{Declaration: cur.Span, Test: cur.Name}
					res, err := plan.EvalRule(rule.ID, "change", fields{"change": ch}, a.fact)
					if err != nil {
						t.Fatalf("%s/%s: EvalRule(change) failed: %v", rule.ID, ex.Name, err)
					}
					dummy.collect(g, a, res)
				}
				if afterBase := factsOf(baseByFile); afterBase != beforeBase {
					t.Fatalf("%s/%s: evaluating rule mutated base graph facts", rule.ID, ex.Name)
				}
			}
			if after := factsOf(byFile); after != before {
				t.Fatalf("%s/%s: evaluating rule mutated graph facts", rule.ID, ex.Name)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("expected at least one bundled rule example to be checked")
	}

	// Defeating mutation control: writing into a lowered test must change factsOf.
	if controlTests == nil {
		t.Fatal("missing control test graph")
	}
	beforeControl := factsOf(controlTests)
	for _, list := range controlTests {
		if len(list) > 0 {
			list[0].Name += "_mutated"
			break
		}
	}
	if afterControl := factsOf(controlTests); afterControl == beforeControl {
		t.Fatal("mutation control failed: factsOf did not detect a write to lowered test facts")
	}
}
