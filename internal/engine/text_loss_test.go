package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
)

func TestTextSizeRevision(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		read := func(result, input, check string) *graph.Test {
			t.Helper()
			i := index.New(nil, nil)
			if err := i.Add("values."+ext, []byte("export function render(n){return "+result+"}")); err != nil {
				t.Fatal(err)
			}
			path := "sample.test." + ext
			src := "import {render} from './values';test('sample',()=>{let x=render(" + input + ");" + check + "})"
			if err := i.Add(path, []byte(src)); err != nil {
				t.Fatal(err)
			}
			lowered, readErr := i.Open().Tests(path, graph.FileLimit)
			if readErr != nil {
				t.Fatal(readErr)
			}
			return lowered[0]
		}
		const size = "expect(x.length).toBe(2)"
		for _, tc := range []struct {
			result, expected, input, check string
			loss                           bool
			partial                        bool
		}{
			{"'ab'", "'ab'", "1", size, true, false},
			{"'ab'", "'ab'", "2", size, false, true},
			{"'ab'", "'ab'", "1", size + "; expect(x).toBe('ab')", false, false},
			{"'ab'", "'ab'", "1", "expect(x.length).toBe(2n)", false, true},
			{"'🐳'", "'🐳'", "1", size, false, true},
			{"{get length(){ return 2 }}", "'ab'", "1", size, false, true},
			{"'ab'", "'ab'", "1", "x='cd';" + size, false, true},
		} {
			before, after := read(tc.expected, "1", "expect(x).toBe("+tc.expected+")"), read(tc.result, tc.input, tc.check)
			a := newArena()
			c, known := a.delta(before, after)
			if !known || c == nil {
				t.Fatalf("%s %+v: expected known delta pair, got known=%v c=%v", ext, tc, known, c)
			}
			losses, partial := a.lostObservations(c)
			if (len(losses) > 0) != tc.loss || (partial != 0) != tc.partial {
				t.Errorf("%s %+v: got %d losses (partial=%v), want loss=%v partial=%v", ext, tc, len(losses), partial, tc.loss, tc.partial)
				continue
			}
			if tc.loss {
				l := losses[0].Data.(*loss)
				if l.candidate != `"xb"` || l.reference != `"ab"` || l.before.kind != "relationship" || len(l.after) != 1 || l.after[0].kind != "cardinality" {
					t.Errorf("%s: evidence %s", ext, l.evidence())
				}
			}
		}
	}
}
