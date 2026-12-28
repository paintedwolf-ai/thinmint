package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestLiteralRowObservations(t *testing.T) {
	const header = `package p
import "testing"
type Detail struct { code, count int }
type Row struct { amount, tax int; inner Detail }
func produce() int { return 1 }
func TestInvoice(t *testing.T) {
`
	const rows = `{amount:produce(),tax:1},{tax:2,amount:produce()}`
	const selected = `if row.amount==0{t.Fatal()}`
	const nested = `{inner:Detail{count:produce(),code:3}},{inner:Detail{count:produce(),code:4}}`
	for _, tc := range []struct {
		name, table, body string
		links             int
		open              bool
	}{
		{"selected", rows, selected, 1, false},
		{"sibling", rows, `if row.tax==0{t.Fatal()}`, 0, false},
		{"break", rows, selected + ";break", 0, true},
		{"return", rows, selected + ";return", 0, true},
		{"continue", rows, "if row.tax==2{continue};" + selected, 0, true},
		{"conditional", rows, "if row.tax==1{" + selected + "}", 0, true},
		{"alias", rows, "p:=&row;p.amount=0;" + selected, 0, true},
		{"overwritten", rows, "row.amount=0;" + selected, 0, true},
		{"repeated", `{tax:1},{amount:produce(),amount:produce()}`, selected, 0, true},
		{"omitted", `{tax:produce()},{amount:produce()}`, selected, 0, true},
		{"nested", nested, "if row.inner.code==0{t.Fatal()}", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, g := traceTest(t, "invoice_test.go", header+"for _,row:=range []Row{"+tc.table+"}{"+tc.body+"}}")
			calls := 0
			for _, op := range g.Operations {
				if op.Name != "produce" {
					continue
				}
				calls++
				n := a.wrap(op)
				links, _ := n.Fields["observations"].([]*node)
				if len(links) != tc.links || n.Incomplete("observations") != tc.open {
					t.Fatalf("producer %d has %d links, open=%v", calls, len(links), n.Incomplete("observations"))
				}
				for _, link := range links {
					o := link.Data.(*constraintObservation)
					if o.check != g.Checks[0] || o.operation != op || o.direct || o.independent != query.True || o.uncertain {
						t.Fatalf("wrong relationship for producer %d: %+v", calls, o)
					}
				}
			}
			if calls != 2 {
				t.Fatalf("got %d producers", calls)
			}
		})
	}
}

func TestRowIndexBudget(t *testing.T) {
	value := &graph.Value{Kind: "number"}
	field := &graph.Value{Kind: "pair", Name: "cost", Args: []*graph.Value{value}}
	row := &graph.Value{Kind: "collection", Args: []*graph.Value{field}}
	list := &graph.Value{Kind: "collection", Name: "list", ValueSemantics: graph.ValueSemantics{ItemsComplete: true}, Args: []*graph.Value{row, row}}
	item := &graph.Value{}
	item.Representative = true
	check := &graph.Check{}
	step := observationStep{v: &graph.Value{Name: "cost"}, kind: "equality", direct: true}
	for _, budget := range []int{5, 10} {
		b := observer{budget: budget}
		b.indexRows([]*graph.Loop{{Guard: list, Element: item, Closed: true, Checks: []*graph.Check{check}}})
		for range 3 {
			if got := b.column(item, step, check); (len(got) == 2) != (budget > 5) || b.budget != budget-5 {
				t.Fatalf("budget %d gave %d rows, %d left", budget, len(got), b.budget)
			}
		}
	}
}

func TestMalformedRowColumns(t *testing.T) {
	for _, row := range []*graph.Value{
		nil,
		{Kind: "collection", Args: []*graph.Value{nil}},
		{Kind: "collection", Args: []*graph.Value{{Kind: "pair", Name: "cost", Args: []*graph.Value{nil}}}},
	} {
		b := observer{budget: 100}
		if got := b.columns(&graph.Value{Kind: "collection", Name: "list", ValueSemantics: graph.ValueSemantics{ItemsComplete: true}, Args: []*graph.Value{row}}); got != nil {
			t.Errorf("accepted malformed row %+v", row)
		}
	}
}

func TestRowIndexEvidence(t *testing.T) {
	const prefix = `def produce():
    return 1

def test_rows():
    for row in `
	for _, tc := range []struct {
		loop string
		open bool
	}{
		{`[{'cost':produce(),'fee':1},{'cost':produce(),'fee':2}]:
        assert row['fee'] > 0`, true},
		{`[produce(),produce()]:
        assert row > 0`, false},
	} {
		a, g := traceTest(t, "test_rows.py", prefix+tc.loop+"\n")
		if len(g.Operations) != 2 || len(g.Checks) != 1 {
			t.Fatalf("got %d operations and %d checks", len(g.Operations), len(g.Checks))
		}
		for _, op := range g.Operations {
			n := a.wrap(op)
			links, _ := n.Fields["observations"].([]*node)
			if n.Incomplete("observations") != tc.open || (len(links) == 0) != tc.open {
				t.Errorf("%s: got %d links, open=%v", tc.loop, len(links), n.Incomplete("observations"))
			}
		}
	}
}

func TestRowColumnsRequireAllElements(t *testing.T) {
	const header = `package p
import "testing"
type Row struct{amount int}
type Pair [2]Row
type Alias = Pair
type Rows []Row
func produce() int {return 1}
func TestRows(t *testing.T) {`
	for _, tc := range []struct {
		table string
		open  bool
	}{
		{"[2]Row{{amount:produce()}}", true},
		{"[2]Row{{amount:produce()},{}}", true},
		{"[2]Row{0:{amount:produce()}}", true},
		{"[count]Row{{amount:produce()}}", true},
		{"[2]Row{{amount:produce()},{amount:0}}", false},
		{"Pair{{amount:produce()},{amount:0}}", false},
		{"Alias{{amount:produce()},{amount:0}}", false},
		{"Rows{{amount:produce()},{amount:0}}", false},
	} {
		a, g := traceTest(t, "rows_test.go", header+"rows:="+tc.table+"; for _,row:=range rows{if row.amount==0{t.Fatal()}}}")
		if len(g.Checks) != 1 {
			t.Fatalf("%s: got %d checks", tc.table, len(g.Checks))
		}
		count := 0
		for _, op := range g.Operations {
			if op.Name == "produce" {
				count++
				n := a.wrap(op)
				obs, _ := n.Fields["observations"].([]*node)
				if n.Incomplete("observations") != tc.open || tc.open && len(obs) != 0 || !tc.open && len(obs) != 1 {
					t.Errorf("%s: got %d links, open=%v", tc.table, len(obs), n.Incomplete("observations"))
				}
			}
		}
		if count != 1 {
			t.Fatalf("%s: got %d producers", tc.table, count)
		}
	}
}

func TestSequenceAliasTargetChangeRefusesSameSequenceType(t *testing.T) {
	findRender := func(g *graph.Test) *graph.Value {
		for _, v := range g.Values {
			if v.Kind == "call" && v.Name == "render" && len(v.Args) == 1 {
				return v
			}
		}
		return nil
	}
	for _, tc := range []struct {
		name, defA, defB string
	}{
		{"array_alias", "type A [2]int", "type B [2]int"},
		{"slice_alias", "type A []int", "type B []int"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldSrc := "package demo\nimport \"testing\"\n" + tc.defA + "\n" + tc.defB + `
type Input = A
func render(x any) string { return "ab" }
func TestAliasChange(t *testing.T) {
	arg := Input{1, 1}
	s := render(arg)
	if s != "ab" { t.Fatal() }
}
`
			nowSrc := "package demo\nimport \"testing\"\n" + tc.defA + "\n" + tc.defB + `
type Input = B
func render(x any) string { return "ab" }
func TestAliasChange(t *testing.T) {
	arg := Input{1, 1}
	s := render(arg)
	if len(s) != 2 { t.Fatal() }
}
`
			_, gOld := traceTest(t, "alias_test.go", oldSrc)
			_, gNow := traceTest(t, "alias_test.go", nowSrc)
			vOld, vNow := findRender(gOld), findRender(gNow)
			if vOld == nil || vNow == nil {
				t.Fatalf("render call not found (old=%t now=%t)", vOld != nil, vNow != nil)
			}
			aOld, aNow := vOld.Args[0], vNow.Args[0]
			if _, ok := sequenceItems(aOld); !ok {
				t.Fatalf("old sequenceItems not reached for %+v", aOld)
			}
			if _, ok := sequenceItems(aNow); !ok {
				t.Fatalf("new sequenceItems not reached for %+v", aNow)
			}
			if sameSequenceType(aOld, aNow) {
				t.Fatalf("sameSequenceType unexpectedly accepted distinct defined targets (%+v vs %+v)", aOld.Cardinality, aNow.Cardinality)
			}
			if identicalArguments(vOld, vNow) {
				t.Fatalf("identicalArguments unexpectedly matched distinct defined targets")
			}
		})
	}
}
