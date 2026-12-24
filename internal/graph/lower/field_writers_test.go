package lower_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// The writer and observer can refer to the same object through different
// package variables. A callback on a sibling branch cannot see that write.
func TestCapturedFieldWriters(t *testing.T) {
	const observe = "sink.Read(func(){ if A.N != 0 { t.Error(A.N) } })"
	const prod = `package example
type Item struct{ N int }
var shared Item
var A = &shared
var B = &shared
func change(x *Item){x.N = 1}
`
	for _, tc := range []struct {
		name, body, writer string
		sees               []bool
	}{
		{"before and after", observe + "; change(B); " + observe, "change", []bool{false, true}},
		{"then arm", "if source.Flag(){ change(B); " + observe + " }else{ " + observe + " }", "change", []bool{true, false}},
		{"else arm", "if source.Flag(){ " + observe + " }else{ change(B); " + observe + " }", "change", []bool{false, true}},
		{"branch rejoins", "if source.Flag(){ change(B) }; " + observe, "change", []bool{true}},
		{"branch exits", "if source.Flag(){ change(B); return }; " + observe, "change", []bool{false}},
		{"escaped writer", "source.Escape(func(){ B.N=1 }); " + observe, "source.Escape", []bool{true}},
		{"outside writer", "change(B); source.Other(); " + observe, "source.Other", []bool{true}},
		// In incomplete input a selector can resolve to the declaration itself.
		{"first read on sibling", "if source.Flag(){ change(B) }else{ _=Item.N }; " + observe, "change", []bool{true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			test := fieldTest(t, prod, tc.body)
			var result *graph.Value
			for _, op := range test.Operations {
				if op.Name == tc.writer {
					if result != nil || len(op.Results) != 1 {
						t.Fatalf("ambiguous writer %s", tc.writer)
					}
					result = op.Results[0]
				}
			}
			if result == nil {
				t.Fatal("missing writer")
			}
			var reached []bool
			for _, u := range test.Unknowns {
				if u.Call != nil && u.Call.Name == "sink.Read" {
					yes, open := u.Reaches(result)
					if open || !u.MayCheck {
						t.Fatalf("unresolved callback effects at %v", u.Site)
					}
					reached = append(reached, yes)
				}
			}
			if !slices.Equal(reached, tc.sees) {
				t.Fatalf("callback reach = %v, want %v", reached, tc.sees)
			}
		})
	}
}

// Updating more fields through the same pointer must not multiply the
// graph of a test that only reads one field.
func TestFieldWritesAcrossBranches(t *testing.T) {
	run := func(n int) *graph.Test {
		var fields, writes strings.Builder
		for i := range n {
			fmt.Fprintf(&fields, "F%d int\n", i)
			fmt.Fprintf(&writes, "p.F%d = 1\n", i)
		}
		prod := "package example\ntype State struct {\n" + fields.String() + "}\nfunc set(p *State){\n" + writes.String() + "}"
		return fieldTest(t, prod, `v:=State{}
 v.F0 = 0
 if source.Flag(){ set(&v) }
 for source.Next(){ set(&v) }
 if v.F0==0{return}
 t.Error("changed")`)
	}
	small, large := run(2), run(96)
	for _, test := range []*graph.Test{small, large} {
		if len(test.Cost.Limits) != 0 || !slices.ContainsFunc(test.Paths, test.IsPathSuccessful) ||
			!slices.ContainsFunc(test.Paths, func(p *graph.Path) bool { return !test.IsPathSuccessful(p) }) {
			t.Fatalf("missing mutation alternative or incomplete test: %d paths, cost %+v", len(test.Paths), test.Cost)
		}
	}
	if len(large.Values) > 2*len(small.Values) {
		t.Fatalf("unused fields multiplied values from %d to %d", len(small.Values), len(large.Values))
	}
}

func fieldTest(t *testing.T, prod, body string) *graph.Test {
	t.Helper()
	tests := lowerSource(t, map[string]string{
		"state.go": prod,
		"state_test.go": `package example
import ("testing";"opaque/source";"opaque/sink")
func TestState(t *testing.T) {
` + body + "\n}\n",
	})
	if len(tests) != 1 {
		t.Fatalf("got %d tests", len(tests))
	}
	return tests[0]
}

// A possible write to a local field does not give the parent a reference
// to its child's result. Storing the result on a shared object does.
func TestSubtestFieldResults(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		shared     bool
	}{
		{"local", `t.Run("row",func(t *testing.T){ x:=produce(1); if x!=1{ t.Error(x) } })`, false},
		{"shared", `var box Item
 t.Run("row",func(t *testing.T){ box.N=produce(1) })
 if box.N!=1{ t.Error(box.N) }`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			family := lowerSource(t, map[string]string{
				"item.go": `package example
type Item struct{ N int }
func produce(n int)int{ var x Item; x.N=n; return x.N }`,
				"item_test.go": `package example
import ("testing"; "opaque/source")
func TestItem(t *testing.T){
 if source.Flag(){
 ` + tc.body + `
 }
}`,
			})
			if len(family) != 2 || family[0].Name != "TestItem" || family[1].Name != "TestItem/row" {
				t.Fatal("missing parent or child")
			}
			parent, child := family[0], family[1]
			if len(child.Operations) != 1 || child.Operations[0].Name != "produce" {
				t.Fatal("missing child call")
			}
			if slices.Contains(parent.Operations, child.Operations[0]) != tc.shared {
				t.Fatalf("unexpected parent access to child result, shared=%v", tc.shared)
			}
			if len(parent.Checks)+len(child.Checks) != 1 || (len(parent.Checks) == 1) != tc.shared || len(parent.Elsewhere) != 0 {
				t.Fatalf("wrong check ownership, parent %d child %d borrowed %d", len(parent.Checks), len(child.Checks), len(parent.Elsewhere))
			}
		})
	}
}
