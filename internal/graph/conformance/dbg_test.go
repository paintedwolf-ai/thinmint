package conformance_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestDebugDump(t *testing.T) {
	want := strings.Fields(`returned-size/py/positive returned-size/go/positive returned-size/go/control returned-type/py/positive returned-expression/py/positive iteration-stops-at-shortest/py/positive constant-check/py/unknown repeated-call-of-pure-function/py/positive discarded-comparison/go/positive condition-on-every-element/py/positive`)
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
		fmt.Printf(" p%d unk=%v checks=%d exits=%d ok=%v\n", i, p.Unknown, len(p.Checks), len(p.Exits), x.IsPathSuccessful(p))
	}
	for i, l := range x.Loops {
		fmt.Printf(" l%d trunc=%v guard=%v\n", i, l.Truncating, ids([]*graph.Value{l.Guard}))
	}
	for _, u := range x.Unknowns {
		fmt.Printf(" unknown %s extent=%v reach=%v\n", u.Reason, u.Extent, ids(u.Reach))
	}
}
