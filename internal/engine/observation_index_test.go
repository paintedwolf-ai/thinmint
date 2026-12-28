package engine

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"slices"
	"strings"
	"testing"
)

func traceTest(t *testing.T, path, source string) (*arena, *graph.Test) {
	t.Helper()
	i := index.New(nil, nil)
	if err := i.Add(path, []byte(source)); err != nil {
		t.Fatal(err)
	}
	open := i.Open()

	tests, readErr := open.Tests(path, graph.FileLimit)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(tests) != 1 {
		t.Fatalf("%d declarations", len(tests))
	}
	a := newArena()
	a.wrap(tests[0])
	return a, tests[0]
}

func TestObservationIdentity(t *testing.T) {
	cases := map[string]string{
		"test_order.py": "def test_order():\n x=load()\n y=x\n assert y is not None\n assert y.id == 2\n assert x == y\n",
		"order_test.go": "package order; import \"testing\"\nfunc TestOrder(t *testing.T){x:=load(); y:=x; if y==nil{t.Fatal()};if y.id!=2{t.Fatal()};if x!=y{t.Fatal()}}",
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		cases["order.test."+ext] = "test('order',()=>{const x=load();const y=x;expect(y).not.toBeNull();expect(y.id).toBe(2);expect(x).toBe(y);expect(x).toStrictEqual(y)})"
	}
	for path, source := range cases {
		t.Run(path, func(t *testing.T) {
			a, g := traceTest(t, path, source)
			if len(g.Operations) != 1 {
				t.Fatalf("%d operations", len(g.Operations))
			}
			op := g.Operations[0]
			rows := a.wrap(op).Fields["observations"].([]*node)
			kinds := []string{"presence", "projection", "equality"}
			if strings.HasPrefix(path, "order.test.") {
				kinds = []string{"presence", "projection", "relationship", "equality"}
			}
			if len(rows) != len(kinds) {
				t.Fatalf("links %d checks %+v", len(rows), g.Checks)
			}
			for i, k := range kinds {
				o := rows[i].Data.(*constraintObservation)
				if o.result != op.Results[0] || o.check != g.Checks[i] || o.kind != k || o.direct != (i != 1) || o.independent != truth(i < 2) {
					t.Errorf("link %d = %+v", i, o)
				}
			}
		})
	}
}

func TestObservationScope(t *testing.T) {
	for _, tc := range []struct {
		src    string
		target string
		closed bool
	}{
		{" setup()\n x=load(1)\n assert x is not None", "load", true},
		{" x=unseen(1)\n assert x is not None", "unseen", false},
		{" x=load(1)\n assert x is not None\n consume(x)", "load", false},
		{" x=load(1)\n assert x is not None\n assert opaque(x)==3", "load", false},
		{" x=load(1)\n assert x is not None\n assert opaque(x.id)==3", "load", false},
		{" x=load(1)\n if enabled:\n  assert x is not None", "load", false},
	} {
		a, g := traceTest(t, "test_output.py", "def load(n):\n return n\n\ndef test_read():\n"+tc.src+"\n")
		found := false
		for _, op := range g.Operations {
			if op.Name == tc.target {
				found = true
				info := a.insights(g)[op]
				if len(info.observations) != 1 || info.complete() != tc.closed || a.wrap(op).Incomplete("observations") == tc.closed {
					t.Errorf("%s: %+v %v", tc.src, info, g.Reasons)
				}
			}
		}
		if !found {
			t.Fatal(tc.src)
		}
	}
}

func TestPossibleWriteCannotProveAConstraint(t *testing.T) {
	a, g := traceTest(t, "read_test.go", "package read; import \"testing\"\nfunc TestRead(t *testing.T){x:=box{};fill(&x);if x.id!=2{t.Fatal()}}")
	for _, op := range g.Operations {
		if op.Name == "fill" {
			info := a.insights(g)[op]
			if info.complete() || len(info.observations) != 2 {
				t.Fatalf("%+v", info)
			}
			for _, o := range info.observations {
				if a.fact("establishes", []any{a.wrap(o), o.kind}) != query.Unknown {
					t.Fatal(o.kind)
				}
			}
			return
		}
	}
	t.Fatal("missing writer")
}

func TestWriteWithUncertainTarget(t *testing.T) {
	for name, effect := range map[string]*graph.Effect{
		"open":       {},
		"identified": {Subject: &graph.Value{Kind: "object"}},
	} {
		t.Run(name, func(t *testing.T) {
			op := &graph.Operation{Span: graph.Span{Line: 4}, Name: "update", Production: true, Discarded: true, Effects: []*graph.Effect{effect}}
			path := &graph.Path{Operations: []*graph.Operation{op}}
			test := &graph.Test{Name: "test_update", Lang: "py", Operations: path.Operations, Paths: []*graph.Path{path}}
			a := newArena()
			a.wrap(test)
			gaps := attributeEntityUnknowns(a, test, inspectItem{kind: "Operation", raw: op})
			open := effect.Subject == nil
			told := slices.ContainsFunc(gaps, func(e UnknownEntry) bool {
				return e.Span == op.Span && e.Reason != ""
			})
			if a.insights(test)[op].complete() == open || told != open {
				t.Errorf("target open %t, gaps %v", open, gaps)
			}
		})
	}
}

// The reasons come in the order in which the analysis met them: what is said of
// the call, then of the test, then of each unknown, then what no check shows.
func TestReasonsKeepTheirOrder(t *testing.T) {
	load := &graph.Value{Kind: "call", Name: "load"}
	op := &graph.Operation{Name: "compute", Production: true}
	op.Results = []*graph.Value{{Kind: "call", Origin: op, Unknown: true, Deps: []*graph.Value{load}}}
	test := &graph.Test{Name: "test_compute", Lang: "py", HasWrites: true, Operations: []*graph.Operation{op}, Unknowns: []*graph.Unknown{
		{Reason: "far", Extent: graph.CallExtent, Reach: []*graph.Value{{Kind: "call", Name: "other"}}},
		{Reason: "near", Extent: graph.CallExtent, Reach: []*graph.Value{load}},
		{Reason: "wide", Extent: graph.ConstructExtent},
	}}
	a := newArena()
	info := a.insights(test)[op]
	var got []string
	for _, e := range info.reasons(op) {
		got = append(got, e.Reason)
	}
	want := []string{"what the call returns is not known", "what the call changes is not known", "the test writes to its own values", "inconclusive dependency reach (far)", "no check of what the call returns is known"}
	if !slices.Equal(got, want) {
		t.Errorf("reasons %q, want %q", got, want)
	}
	for i, held := range []bool{false, true, true} {
		if info.heldOpenBy(i, test.Unknowns[i]) != held {
			t.Errorf("unknown %q is a cause: %v, want %v", test.Unknowns[i].Reason, !held, held)
		}
	}
}

// TestConstraintsCompletenessIgnoresUnrelatedKnownNonProductionCalls verifies
// that a known non-production operation with no observations of its own (such
// as AssertionError or t.Run) does not mark test.constraints incomplete when
// every production operation's insight is complete, while unresolved calls,
// state-mutating writes, or incomplete production operations still do.
func TestConstraintsCompletenessIgnoresUnrelatedKnownNonProductionCalls(t *testing.T) {
	prodOp := &graph.Operation{
		Name:       "compute",
		Production: true,
		Pure:       true,
		Total:      true,
		Summary:    &graph.Summary{Complete: true},
	}
	res := &graph.Value{Kind: "call", Name: "compute", Origin: prodOp}
	prodOp.Results = []*graph.Value{res}
	exact := &graph.Check{Kind: "equal", Operands: []*graph.Value{res, {Kind: "text", Raw: `"ok"`}}}

	for _, tc := range []struct {
		name           string
		extraOp        *graph.Operation
		hasWrites      bool
		unknowns       []*graph.Unknown
		wantIncomplete bool
	}{
		{
			name:           "unrelated known non-production call keeps constraints complete",
			extraOp:        &graph.Operation{Name: "AssertionError", Production: false, MayBeProduction: false, Unknown: false},
			wantIncomplete: false,
		},
		{
			name:           "unresolved call receiving checked result keeps constraints incomplete",
			extraOp:        &graph.Operation{Name: "verify_elsewhere", Unknown: true, MayBeProduction: true, Arguments: []*graph.Value{res}},
			unknowns:       []*graph.Unknown{{Reason: "unresolved call", Extent: graph.CallExtent, Reach: []*graph.Value{res}}},
			wantIncomplete: true,
		},
		{
			name:           "unrelated unresolved call keeps constraints incomplete",
			extraOp:        &graph.Operation{Name: "unknown_setup", Unknown: true, MayBeProduction: true},
			wantIncomplete: true,
		},
		{
			name:           "test writes make production insight and constraints incomplete",
			extraOp:        &graph.Operation{Name: "AssertionError", Production: false, MayBeProduction: false, Unknown: false},
			hasWrites:      true,
			wantIncomplete: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			test := &graph.Test{
				Name:       "test_case",
				Lang:       "py",
				HasWrites:  tc.hasWrites,
				Operations: []*graph.Operation{prodOp, tc.extraOp},
				Values:     []*graph.Value{res},
				Checks:     []*graph.Check{exact},
				Paths:      []*graph.Path{{Checks: []*graph.Check{exact}}},
				Unknowns:   tc.unknowns,
			}
			a := newArena()
			n := a.wrap(test)
			if got := n.Incomplete("constraints"); got != tc.wantIncomplete {
				t.Errorf("test.constraints incomplete = %v, want %v", got, tc.wantIncomplete)
			}
		})
	}
}

func TestDeclaredResultObservations(t *testing.T) {
	const body = `package catalog
import "testing"
func TestLookup(t *testing.T) {
	n, entry, err := lookup()
	if n != 2 { t.Fatal() }
	if entry == nil { t.Fatal() }
	if entry.ID != 7 { t.Fatal() }
	if err != nil { t.Fatal() }
}`
	for name, tc := range map[string]struct {
		decl    string
		matches bool
	}{
		"declared":         {"func lookup() (int, *item, error) { return fetch() }", true},
		"named":            {"func lookup() (count int, row *item, err error) { return fetch() }", true},
		"grouped":          {"func lookup() (count int, row, other *item) { return fetch() }", true},
		"unresolved":       {},
		"mismatch":         {"func lookup() (int, *item) { return fetch() }", false},
		"grouped mismatch": {"func lookup() (count int, row, other *item, err error) { return fetch() }", false},
	} {
		t.Run(name, func(t *testing.T) {
			i := index.New(nil, nil)
			if err := i.Add("catalog.go", []byte("package catalog\ntype item struct { ID int }\n"+tc.decl)); err != nil {
				t.Fatal(err)
			}
			if err := i.Add("catalog_test.go", []byte(body)); err != nil {
				t.Fatal(err)
			}
			tests, readErr := i.Open().Tests("catalog_test.go", graph.FileLimit)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(tests) != 1 || len(tests[0].Checks) != 4 || len(tests[0].Operations) != 1 {
				t.Fatalf("unexpected declarations: %+v", tests)
			}
			g := tests[0]
			a := newArena()
			a.wrap(g)
			op := g.Operations[0]
			links := a.insights(g)[op].observations
			if !op.Unknown || len(op.Results) != 3 {
				t.Fatalf("expected open call with three targets: %+v", op)
			}
			for _, fact := range []string{"observations_complete", "pure", "total"} {
				if a.fact(fact, []any{a.wrap(op)}) != query.Unknown {
					t.Errorf("opaque call gained certainty about %s", fact)
				}
			}
			if !tc.matches {
				if !op.Results[1].Unknown || !op.Results[2].Unknown || len(links) != 1 || links[0].result != op.Results[0] {
					t.Errorf("unproven outputs received links: %+v", links)
				}
				return
			}
			if len(links) != len(g.Checks) {
				t.Fatalf("got %d links for %d checks", len(links), len(g.Checks))
			}
			kinds := []string{"equality", "presence", "projection", "equality"}
			for j, slot := range []int{0, 1, 1, 2} {
				o := links[j]
				if o.result != op.Results[slot] || o.check != g.Checks[j] || o.kind != kinds[j] || o.direct != (j != 2) {
					t.Errorf("check %d should observe result %d: %+v", j, slot, o)
				}
			}
		})
	}
}

func TestUnpackedIterableIsNotSeparateResults(t *testing.T) {
	for _, annotation := range []string{"tuple[int, int]", "list[int]"} {
		t.Run(annotation, func(t *testing.T) {
			a, g := traceTest(t, "test_pair.py", "def pair() -> "+annotation+":\n    return fetch()\n\ndef test_pair():\n    a, b = pair()\n    assert b == 7\n")
			if len(g.Operations) != 1 || len(g.Checks) != 1 {
				t.Fatalf("got %d operations, %d checks", len(g.Operations), len(g.Checks))
			}
			op := g.Operations[0]
			info := a.insights(g)[op]
			if !op.Unknown || info.complete() || len(op.Results) != 1 || len(info.observations) != 1 {
				t.Fatalf("expected a single open result with one check: %+v, %+v", op, info)
			}
			o := info.observations[0]
			if o.direct || o.result != op.Results[0] || o.kind != "projection" || o.check != g.Checks[0] {
				t.Errorf("expected a projection of the iterable: %+v", o)
			}
		})
	}
}

func TestDispatchedResultInputs(t *testing.T) {
	const src = `class Label(str):
    def __str__(self):
        self.read = True
        return '1'
    def __iter__(self):
        self.read = True
        return iter('1')
    def __bool__(self):
        self.read = True
        return True

def load(n: str):
    return n

def test_read():
    x = load(Label('1'))
    assert `
	for _, tc := range []struct {
		condition string
		link      string
		closed    bool
	}{
		{"str(x) == '1'", "relationship", false},
		{"any([x])", "relationship", false},
		{"all(item for item in x)", "relationship", false},
		{"zip([1], x) is not None", "relationship", false},
		{"opaque(x) == '1'", "", false},
		{"x == '1'", "equality", true},
	} {
		t.Run(tc.condition, func(t *testing.T) {
			a, g := traceTest(t, "test_output.py", src+tc.condition+"\n")
			i := slices.IndexFunc(g.Operations, func(op *graph.Operation) bool { return op.Name == "load" })
			if len(g.Checks) != 1 || i < 0 {
				t.Fatalf("expected a checked load, got %+v", g)
			}
			source := g.Operations[i]
			info := a.insights(g)[source]
			if info.complete() != tc.closed {
				t.Errorf("observations complete=%t, want %t", info.complete(), tc.closed)
			}
			links := info.observations
			if tc.link == "" {
				if len(links) != 0 {
					t.Errorf("opaque call implied %d links", len(links))
				}
				return
			}
			if len(links) != 1 || links[0].check != g.Checks[0] || links[0].result != source.Results[0] || links[0].kind != tc.link || links[0].direct != tc.closed {
				t.Fatalf("wanted %s link to load, got %+v", tc.link, links)
			}
			if !tc.closed {
				call := g.Operations[len(g.Operations)-1]
				if call.Pure || call.Total || inlinedHelper(call) {
					t.Errorf("dispatch upgraded to a known effect or inlined helper: %+v", call)
				}
			}
		})
	}
}

func TestRecordFieldInputs(t *testing.T) {
	const prefix = `package sample
import ("testing"; "github.com/stretchr/testify/assert")
type Pair struct { Left, Right int }
type Outer struct { *Pair; Extra int }
type View struct { Items []int }
func (v View) Copy(){ v.Items[1]=v.Items[0] }
type Holder struct { P *Pair }
func (h Holder) Copy(){ h.P.Right=h.P.Left }
func (p *Pair) Copy(){ p.Right=p.Left }
func (p Pair) CopyLocal(){ p.Right=p.Left }
func load() int { return 7 }
func pair() *Pair { return &Pair{} }
func TestState(t *testing.T) {
`
	for _, tc := range []struct {
		setup, field, producer string
		want                   query.Truth
	}{
		{"p:=&Pair{}; p.Left=load()", "p.Left", "load", query.True},
		{"p:=&Pair{}; p.Left=load()", "p.Right", "load", query.False},
		{"p:=&Pair{Left:load()}; saved:=p.Left; p.Left=3", "saved", "load", query.True},
		{"p:=&Pair{Left:load()}; p.Left=3", "p.Left", "load", query.False},
		{"p:=&Pair{Left:load()}; p.Right=p.Left+1", "p.Right", "load", query.True},
		{"p:=&Outer{Pair:pair()}", "p.Left", "pair", query.True},
		{"p:=&Outer{Pair:pair()}", "p.Extra", "pair", query.False},
		{"p:=&Pair{}; p.Left=load(); dst:=&p.Right; *dst=p.Left", "p.Right", "load", query.Unknown},
		{"p:=&Pair{}; dst:=&p.Right; p.Left=load(); *dst=p.Left", "p.Right", "load", query.Unknown},
		{"p:=&Pair{Right:0}; dst:=&(p.Right); p.Left=load(); *dst=p.Left", "p.Right", "load", query.Unknown},
		{"p:=&Pair{}; p.Right=0; p.Left=load(); update(&p.Right,p.Left)", "p.Right", "load", query.Unknown},
		{"p:=&Pair{Right:0}; saved:=p.Right; p.Left=load(); dst:=&p.Right; *dst=p.Left", "saved", "load", query.False},
		{"items:=[]int{0,0}; v:=View{Items:items}; install(v.Copy); items[0]=load(); fire()", "items[1]", "load", query.Unknown},
		{"items:=[]int{0,0}; v:=View{Items:items}; install(v.Copy); items[0]=load(); fire()", "items[0]", "load", query.True},
		{"h:=Holder{P:&Pair{}}; install(h.Copy); h.P.Left=load(); fire()", "h.P.Right", "load", query.Unknown},
		{"h:=Holder{P:&Pair{}}; saved:=h.Copy; h.P.Left=load(); saved()", "h.P.Right", "load", query.True},
		{"h:=Holder{P:&Pair{}}; saved:=h.Copy; h.P=&Pair{}; install(saved); h.P.Left=load(); fire()", "h.P.Right", "load", query.False},
		{"p:=&Pair{}; copy:=p.Copy; p.Left=load(); copy()", "p.Right", "load", query.True},
		{"p:=&Pair{}; copy:=p.CopyLocal; p.Left=load(); copy()", "p.Right", "load", query.False},
		{"p:=&Pair{}; install(p.Copy); p.Left=load(); fire()", "p.Right", "load", query.Unknown},
		{"p:=&Pair{}; install(p.Copy); p.Left=load(); fire()", "p.Left", "load", query.True},
		{"p:=&Pair{}; install(p.CopyLocal); p.Left=load(); fire()", "p.Right", "load", query.False},
	} {
		t.Run(tc.setup+" "+tc.field, func(t *testing.T) {
			a, g := traceTest(t, "state_test.go", prefix+tc.setup+"\nassert.Equal(t, 7, "+tc.field+")\n}\n")
			checkFieldInput(t, a, g, tc.producer, tc.want)
		})
	}
}

func TestBoundMethodInputs(t *testing.T) {
	const prefix = `class Pair:
    def copy(self): self.right=self.left

def test_state():
    p = Pair()
    p.right = 0
    `
	for _, tc := range []struct {
		body string
		want query.Truth
	}{
		{"install(p.copy); p.left=load(); fire()", query.Unknown},
		{"copy=p.copy; p.left=load(); copy()", query.True},
		{"install(Pair().copy); p.left=load(); fire()", query.False},
	} {
		t.Run(tc.body, func(t *testing.T) {
			a, g := traceTest(t, "test_state.py", prefix+tc.body+"\n    assert p.right == 7\n")
			checkFieldInput(t, a, g, "load", tc.want)
		})
	}
}

func checkFieldInput(t *testing.T, a *arena, g *graph.Test, producer string, want query.Truth) {
	t.Helper()
	c := g.Checks[0]
	for _, op := range g.Operations {
		if op.Name != producer {
			continue
		}
		value := c.Operands[0]
		if got := a.depends(value, op.Results[0]); got != want {
			t.Errorf("dependency = %s, want %s", got, want)
		}
		checked := slices.Contains(a.wrap(g).Fields["checked_operations"].([]*node), a.wrap(op))
		observed := slices.ContainsFunc(a.insights(g)[op].observations, func(o *constraintObservation) bool { return o.check == c && !o.uncertain })
		if checked != (want == query.True) || observed != (want == query.True) {
			t.Errorf("checked=%t observed=%t, want %s", checked, observed, want)
		}
		return
	}
	t.Fatalf("missing producer %s", producer)
}

func TestPartConstraintNeedsIndependentSizeCheck(t *testing.T) {
	for _, tc := range []struct {
		check string
		want  query.Truth
	}{
		{"len(cart.items)==2", query.True},
		{"len(cart.items)==cart.total", query.False},
		{"cart.items==2", query.False},
		{"cart.items==cart.total", query.False},
	} {
		a, g := traceTest(t, "test_cart.py", "def test_cart():\n cart=load()\n assert "+tc.check+"\n")
		i := slices.IndexFunc(g.Operations, func(op *graph.Operation) bool { return op.Name == "load" })
		if i < 0 {
			t.Fatalf("%s: missing load operation", tc.check)
		}
		links := a.wrap(g.Operations[i]).Fields["observations"].([]*node)
		if len(links) != 1 {
			t.Fatalf("%s: %d links", tc.check, len(links))
		}
		link := links[0]
		if a.fact("direct_observation", []any{link}) != query.False || a.fact("establishes", []any{link, "projection"}) != query.True {
			t.Errorf("%s did not preserve the projection", tc.check)
		}
		if got := a.fact("constraint_kind", []any{link, "cardinality"}); got != tc.want {
			t.Errorf("%s: cardinality %v, want %v", tc.check, got, tc.want)
		}
	}
}

func TestProjectionThroughUnresolvedConstructor(t *testing.T) {
	const tickets = `from dataclasses import dataclass
@dataclass
class Ticket:
    ready: bool = False
    @staticmethod
    def make(doc) -> "Ticket":
        return Ticket(ready=doc.ready)
    def update(self, other):
        if other.ready:
            self.ready = True
`
	for _, tc := range []struct {
		name, setup string
		projection  bool
	}{
		{"ordinary", "base = tickets.Ticket()", true},
		{"aliased", "factory = tickets.Ticket; base = factory()", true},
		{"static", "base = tickets.Ticket.make(other)", true},
		{"static patch", "with patch('tickets.Ticket.make', new=other):\n        base = tickets.Ticket.make(other)", false},
		{"replaced", "with patch('tickets.Ticket', new=other):\n        base = tickets.Ticket()", false},
		{"joined", "base = tickets.Ticket()\n    if flag:\n        with patch('tickets.Ticket', new=other):\n            base = tickets.Ticket()", false},
	} {
		for _, action := range []string{"", "base.update(tickets.Ticket(ready=True))\n    "} {
			t.Run(tc.name+"/"+action, func(t *testing.T) {
				files := map[string]string{"tickets.py": tickets, "test_ticket.py": `from unittest.mock import patch
from settings import other, flag
import tickets
def test_ticket():
    ` + tc.setup + "\n    " + action + "assert base.ready\n"}
				constructor := "tickets.Ticket"
				switch tc.name {
				case "aliased":
					constructor = "factory"
				case "static", "static patch":
					constructor = "tickets.Ticket.make"
				}
				a, g, op := testedOperation(t, files, "test_ticket.py", constructor)
				if len(g.Checks) != 1 || len(g.Checks[0].Operands) == 0 || !op.Unknown {
					t.Fatalf("expected an unresolved constructor and a field check: %+v", op)
				}
				o := a.insights(g)[op]
				unknown := !tc.projection || tc.name == "static"
				if o.complete() || g.Checks[0].Operands[0].Unknown != unknown {
					t.Fatalf("unexpected projection or complete observation: %+v", o)
				}
				projected := slices.ContainsFunc(o.observations, func(row *constraintObservation) bool {
					if row.kind != "projection" || row.direct || row.check != g.Checks[0] {
						return false
					}
					if unknown {
						link := a.wrap(row)
						if !row.uncertain || row.independent != query.Unknown || a.fact("establishes", []any{link, row.kind}) != query.Unknown || a.fact("direct_observation", []any{link}) != query.Unknown {
							t.Fatal("unknown field supplied a fact")
						}
						if _, _, ok := replayConstraintObservation(a, row); ok {
							t.Fatal("unknown field supplied a replay constraint")
						}
					}
					return true
				})
				if projected != tc.projection {
					t.Fatalf("projection = %v, want %v", projected, tc.projection)
				}
			})
		}
	}
}

func TestPossibleWriterThroughOpaqueAttribute(t *testing.T) {
	for _, tc := range []struct{ action, writer string }{
		{"super().setUp()", "setUp"},
		{"super().setUp(); change(self)", "change"},
		{"super().setUp(); self.box = Box()", ""},
		{"change(None)", ""},
	} {
		t.Run(tc.action, func(t *testing.T) {
			a, g := traceTest(t, "test_box.py", `import unittest
from settings import change, opaque
class Box:
    pass
@opaque
class TestBox(unittest.TestCase):
    def setUp(self):
        self.box = Box()
        `+tc.action+`
    def test_box(self):
        assert self.box.child.size == 3
`)
			if len(g.Checks) != 1 || len(g.Checks[0].Operands) == 0 || !g.Checks[0].Operands[0].Unknown {
				t.Fatal("opaque attribute was not checked as unknown")
			}
			var writer string
			for op, info := range a.insights(g) {
				for _, o := range info.observations {
					if o.check != g.Checks[0] || o.kind != "effect" {
						continue
					}
					if writer != "" || op != g.Checks[0].Operands[0].PossibleWriter || info.complete() || !o.uncertain || o.direct || o.independent != query.Unknown {
						t.Fatalf("unexpected write evidence for %s: %+v", op.Name, o)
					}
					writer = op.Name
				}
			}
			if writer != tc.writer {
				t.Fatalf("possible writer %q, want %q", writer, tc.writer)
			}
		})
	}
}

func TestReplacementResultObservation(t *testing.T) {
	for _, patch := range []string{"patch('app.limit',new=made)", "patch.object(app,'limit',new=made)"} {
		t.Run(patch, func(t *testing.T) {
			a, g, op := testedOperation(t, map[string]string{
				"app.py": "limit=0\n",
				"test_limit.py": `import app
from unittest.mock import patch
def build(): return 3
def test_limit():
    made=build()
    assert made==3
    with ` + patch + `:
        saved=app.limit
        assert app.limit==3
    assert saved==3
`,
			}, "test_limit.py", "build")
			rows := a.wrap(op).Fields["observations"].([]*node)
			if g.Failed() || len(g.Checks) != 3 || len(rows) != 3 {
				t.Fatalf("checks=%d observations=%d", len(g.Checks), len(rows))
			}
			for i, row := range rows {
				o := row.Data.(*constraintObservation)
				v := g.Checks[i].Operands[0]
				if v != op.Results[0] || ofProduction(v, map[*graph.Value]bool{}) != query.False {
					t.Errorf("check %d lost the test helper's result", i)
				}
				if o.check != g.Checks[i] || o.result != v || !o.direct || o.kind != "equality" {
					t.Errorf("observation %d = %+v", i, o)
				}
			}
		})
	}
}

func TestObservationLimitAtTheConsumer(t *testing.T) {
	const policy = `schema: thinmint.rules/v1
rules:
- {id: ALL, title: t, severity: high, claim: cannot_fail, gate: true, scope: test, risk: r, advice: a, witness: source_span, select: {from: test.operations, as: op, where: {fact: [observations_complete, op]}}}
- {id: READ, title: t, severity: high, claim: cannot_fail, gate: true, scope: test, risk: r, advice: a, witness: source_span, select: {from: test.operations, as: op, where: {none: {from: op.observations, as: x, where: {not: {fact: [same, x, x]}}}}}}
`
	plan, err := query.Compile([]query.Source{{Name: "observation.yaml", Data: []byte(policy)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, count := range []int{1, 65536} {
		op := &graph.Operation{Name: "get", Production: true, Pure: true, Total: true, Summary: &graph.Summary{Complete: true}}
		v := &graph.Value{Kind: "call", Origin: op}
		op.Results = []*graph.Value{v}
		leaf := &graph.Value{Kind: "number", Raw: "2"}
		list := &graph.Value{Kind: "collection", Deps: slices.Repeat([]*graph.Value{leaf}, count)}
		checks := []*graph.Check{{Kind: "equal", Operands: []*graph.Value{v, leaf}}, {Kind: "truthy", Operands: []*graph.Value{list}}}
		test := &graph.Test{Operations: []*graph.Operation{op}, Values: []*graph.Value{v, list}, Checks: checks, Paths: []*graph.Path{{Checks: checks}}}
		a := newArena()
		n := a.wrap(test)
		r := plan.Eval("test", fields{"test": n}, a.fact)
		if count == 1 {
			if len(r.Matches) != 2 || len(r.Cuts) != 0 || n.Incomplete("constraints") {
				t.Fatalf("complete result: %+v", r)
			}
			continue
		}
		if !a.observationLimit || n.Gaps["constraints"]&query.ObservationBound == 0 || r.Unknown != 2 || len(r.Cuts) != 2 {
			t.Fatalf("bounded result: %+v gaps %v", r, n.Gaps)
		}
		report := newReport("")
		report.collect(&Group{ID: "sample"}, a, r)
		if report.Run.Truncated != 2 || len(report.Run.GateCuts) != 2 || report.Run.GateCuts[0].Rule == report.Run.GateCuts[1].Rule {
			t.Fatalf("expected one observation and one slice limit, both rules blocked by observations: %+v", report.Run)
		}
	}
}
