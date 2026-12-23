package engine

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"testing"
)

// endIfWaiting ends a case if the language of its test file is not supported yet. No
// test is found in the file then. What a scan reports is for the cases that scan.
func endIfWaiting(t *testing.T, open *index.Revision, path string) {
	t.Helper()
	u, off := language.WaitingFor(path)
	if !off {
		return
	}
	if tests := open.Tests(path); len(tests) != 0 {
		t.Fatalf("%s: %d tests in a language that is not supported yet", path, len(tests))
	}
	t.Skipf("waits for %s", u.Name)
}

func traceTest(t *testing.T, path, source string) (*arena, *graph.Test) {
	t.Helper()
	i := index.New(nil, nil)
	if err := i.Add(path, []byte(source)); err != nil {
		t.Fatal(err)
	}
	open := i.Open()
	endIfWaiting(t, open, path)
	tests := open.Tests(path)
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
		"order.rs":      "#[test] fn order(){let x=load(); let y=x; assert!(y.is_some()); assert_eq!(y.id,2); assert_eq!(x,y);}",
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		cases["order.test."+ext] = "test('order',()=>{const x=load();const y=x;expect(y).not.toBeNull();expect(y.id).toBe(2);expect(x).toBe(y)})"
	}
	for path, source := range cases {
		t.Run(path, func(t *testing.T) {
			a, g := traceTest(t, path, source)
			if len(g.Operations) != 1 {
				t.Fatalf("%d operations", len(g.Operations))
			}
			op := g.Operations[0]
			rows := a.wrap(op).Fields["observations"].([]*node)
			if len(rows) != 3 {
				t.Fatalf("links %d checks %+v", len(rows), g.Checks)
			}
			for i, k := range []string{"presence", "projection", "equality"} {
				o := rows[i].Data.(*constraintObservation)
				if o.result != op.Results[0] || o.check != g.Checks[i] || o.kind != k || o.direct != (i != 1) || o.independent != truth(i != 2) {
					t.Errorf("link %d = %+v", i, o)
				}
			}
		})
	}
}

func TestObservationScope(t *testing.T) {
	for _, tc := range []struct {
		src    string
		closed bool
	}{
		{" setup()\n x=load(1)\n assert x is not None", true},
		{" x=load(1)\n assert x is not None\n consume(x)", false},
		{" x=load(1)\n assert x is not None\n assert opaque(x)==3", false},
		{" x=load(1)\n assert x is not None\n assert opaque(x.id)==3", false},
		{" x=load(1)\n if enabled:\n  assert x is not None", false},
	} {
		a, g := traceTest(t, "test_output.py", "def test_read():\n"+tc.src+"\n")
		found := false
		for _, op := range g.Operations {
			if op.Name == "load" {
				found = true
				info := a.insights(g)[op]
				if len(info.observations) != 1 || info.complete != tc.closed || a.wrap(op).Incomplete["observations"] == tc.closed {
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
			if info.complete || len(info.observations) != 2 {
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
