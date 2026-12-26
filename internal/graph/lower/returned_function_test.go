package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestCallableResultSlots(t *testing.T) {
	const defs = `func mark(){}
func clearBox(){}
func pair()(a,b func()){return mark,clearBox}
func factory()func(){return mark}
func nested()(func()func(),func()){return factory,clearBox}`
	for _, tc := range []struct{ body, target string }{
		{"selected,_:=pair(); selected()", "mark"},
		{"a,b:=pair(); b,a=a,b; b()", "mark"},
		{"selectFn,_:=nested(); selected:=selectFn(); selected()", "mark"},
		{"selected:=factory(); selected=clearBox; selected()", "clearBox"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			gt := testOf(t, "go", tc.body+"\n"+tc.target+"()", defs)
			if len(gt.Operations) < 2 {
				t.Fatalf("calls: %+v", gt.Operations)
			}
			calls := gt.Operations
			actual, direct := calls[len(calls)-2], calls[len(calls)-1]
			if actual.Unknown || actual.Target == "" || actual.Target != direct.Target {
				t.Fatalf("indirect %+v, direct %+v", actual, direct)
			}
		})
	}
}

func TestUnknownCallableResults(t *testing.T) {
	for _, tc := range []struct{ name, lang, defs, body string }{
		{"second slot", "go", "func first(){}\nfunc other(){}\nfunc pair()(func(),func()){return first,other}", "_,selected:=pair(); selected()"},
		{"bound", "go", "type cell struct{}\nfunc (*cell) run(){}\nvar item=&cell{}\nfunc pick() func(){return item.run}", "selected:=pick(); selected()"},
		{"mixed", "py", "def one(): pass\ndef two(): pass\ndef pick(x):\n    if x: return one\n    return two", "selected=pick(True)\nselected()"},
		{"capture", "py", "def pick(x): return lambda: x", "selected=pick(1)\nselected()"},
		{"unresolved", "py", "from elsewhere import pick", "selected=pick()\nselected()"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call := operationNamed(t, testOf(t, tc.lang, tc.body, tc.defs), "selected")
			if call.Target != "" || !call.Unknown {
				t.Fatalf("call through unproven target: %+v", call)
			}
		})
	}
}

func TestReturnedArgumentSources(t *testing.T) {
	a, b := &graph.Value{Name: "x"}, &graph.Value{Name: "x"}
	result := &graph.Value{Deps: []*graph.Value{a}}
	c := call{arguments: []argument{{value: result}, {value: b}, {value: a}, {value: a}}}
	out := c.output(&graph.Value{}, result)
	if !out.Complete || out.Identity != result || !slices.Equal(out.Inputs, []*graph.Value{result, a, a}) {
		t.Fatalf("inputs lost identity, order or multiplicity: %+v", out)
	}
	result.Unknown = true
	if out := c.output(&graph.Value{}, result); out.Complete || out.Identity != nil || len(out.Inputs) != 0 {
		t.Fatalf("uncertain result claimed inputs: %+v", out)
	}
}
