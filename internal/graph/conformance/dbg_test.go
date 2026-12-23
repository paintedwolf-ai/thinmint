package conformance_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestDebugDump(t *testing.T) {
	want := strings.Fields(`fake-behind-interface/go/control expected-failure-asks-for-message/py/positive swallowed-assertion-checks-nothing/py/unknown closure-uncalled/py/control only-match-other/py/unknown unreachable/py/control match-member-name/py/control interval-yield-fixture/py/positive handler-that-an-annotation-takes/py/control handler-that-an-annotation-takes/py/unknown member-length/go/positive go-panics-any-value/go/positive testify-return-value/go/control helper-reports-through-handle-interface/go/control inherited-class-mark/py/control`)
	for _, o := range loadPairs(t) {
		for _, w := range want {
			p := strings.Split(w, "/")
			if o.file != p[0] {
				continue
			}
			for _, q := range o.Pairs {
				if q.Surface == p[1] {
					r, err := readCore(q.cases()[p[2]].files)
					fmt.Println("######", w, err)
					for _, ts := range r.tests {
						for _, x := range ts {
							dump(x)
						}
					}
				}
			}
		}
	}
}

func TestDebugExamples(t *testing.T) {
	want := strings.Fields(`T409/py_handler_unknown T621/go_match T638/py_literal_sequences_control`)
	for _, r := range pairPlan(t).Rules {
		for _, ex := range r.Examples {
			for _, w := range want {
				if w == r.ID+"/"+ex.Name {
					got, err := readCore(ex.Files)
					fmt.Println("######", w, err)
					for _, ts := range got.tests {
						for _, x := range ts {
							dump(x)
						}
					}
				}
			}
		}
	}
}

func dump(x *graph.Test) {
	vi, oi := map[*graph.Value]int{}, map[*graph.Operation]int{}
	for i, v := range x.Values {
		vi[v] = i
	}
	for i, o := range x.Operations {
		oi[o] = i
	}
	ids := func(vs []*graph.Value) (s []string) {
		for _, v := range vs {
			if n, ok := vi[v]; ok {
				s = append(s, fmt.Sprint(n))
			} else {
				s = append(s, "?")
			}
		}
		return
	}
	fmt.Printf("test %s writes=%v skipped=%v incomplete=%v\n", x.Name, x.HasWrites, x.Skipped, x.Incomplete())
	for i, v := range x.Values {
		on := -1
		if v.Origin != nil {
			if n, ok := oi[v.Origin]; ok {
				on = n
			} else {
				on = -2
			}
		}
		raw := v.Raw
		if len(raw) > 40 {
			raw = raw[:40]
		}
		fmt.Printf(" v%d %s %q raw=%q type=%s unk=%v killed=%v op=%d args=%v deps=%v shape=%d iter=%d sizek=%d sizeof=%v\n", i, v.Kind, v.Name, raw, v.Type, v.Unknown, v.Killed, on, ids(v.Args), ids(v.Deps), v.ShapeKind, v.IterKind, v.SizeKind, ids([]*graph.Value{v.SizeOf}))
	}
	for i, o := range x.Operations {
		fmt.Printf(" o%d %s target=%q prod=%v/%v pure=%v total=%v unk=%v disc=%v args=%v res=%v ret=%v sum=%v\n", i, o.Name, o.Target, o.Production, o.MayBeProduction, o.Pure, o.Total, o.Unknown, o.Discarded, ids(o.Arguments), ids(o.Results), ids([]*graph.Value{o.Returned}), o.Summary)
	}
	for i, c := range x.Checks {
		fmt.Printf(" c%d %s/%s ops=%v orig=%q controls=%d idle=%v\n", i, c.Kind, c.Variant, ids(c.Operands), c.Original, len(c.Controls), x.IsIdle(c))
	}
	for i, p := range x.Paths {
		guard := "-"
		if p.Guard != nil {
			guard = fmt.Sprintf("%q=%v ambient=%v", p.Guard.Raw, p.TookThen, p.Guard.Ambient)
		}
		var exits []string
		for _, e := range p.Exits {
			exits = append(exits, fmt.Sprintf("%s implicit=%v caught=%v", e.Kind, e.Implicit, e.Caught))
		}
		fmt.Printf(" p%d unk=%v merged=%v checks=%d exits=%v ok=%v guard=%s visits=%d\n", i, p.Unknown, p.Merged, len(p.Checks), exits, x.IsPathSuccessful(p), guard, len(p.Visits))
	}
	for i, l := range x.Loops {
		fmt.Printf(" l%d trunc=%v guard=%v\n", i, l.Truncating, ids([]*graph.Value{l.Guard}))
	}
	for _, u := range x.Unknowns {
		fmt.Printf(" unknown %s extent=%v reach=%v\n", u.Reason, u.Extent, ids(u.Reach))
	}
}

func TestDebugProvider(t *testing.T) {
	fmt.Println("###### provider")
	dump(lowered(t, python("import pytest\n\n@pytest.fixture\ndef base():\n    v = make()\n    yield v\n\n@pytest.fixture\ndef left(base):\n    return base\n\n@pytest.fixture\ndef right(base):\n    return base\n\ndef test_total(left, right):\n    assert left == right\n")))
	fmt.Println("###### deferred")
	dump(lowered(t, golang("import \"testing\"\n\nfunc TestTotal(t *testing.T) {\n\tn := 0\n\tdefer func() {\n\t\tif n != 1 {\n\t\t\tt.Error(n)\n\t\t}\n\t}()\n\tif bad() {\n\t\treturn\n\t}\n\tn = 1\n}\n")))
}
