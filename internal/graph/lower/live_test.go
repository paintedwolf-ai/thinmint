package lower

import (
	"errors"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestFileBlockOwnership(t *testing.T) {
	tree := st.File(t, st.Surface(t, "py"), "suite", st.Func("one", on("check", "a")), st.Func("two", on("check", "a")), st.Func("broken", on("check", "bad")))
	var found []*lifecycle.Test
	for _, fn := range tree.Root().All(syntax.PartItems) {
		found = append(found, &lifecycle.Test{Name: fn.Name(), Declaration: fn, Body: fn.One(syntax.PartBody), Runs: lifecycle.Verdict{Runs: true}})
	}
	l := with(broken{written{tree.Root()}})
	path := tree.Path()
	var size uint64
	_, err := l.blocks(found[:1], path, graph.FileLimit, func(rows []DeclarationRows, r *Retention) error {
		size = r.used
		return nil
	})
	if err != nil || size == 0 {
		t.Fatalf("first block: %d, %v", size, err)
	}
	// Only completed graphs are reusable. Evidence remains live.
	for _, kept := range []uint64{1, 2} {
		seen := 0
		_, err := l.blocks(found[:2], path, size+2, func(rows []DeclarationRows, r *Retention) error {
			seen++
			return r.Keep(kept)
		})
		var stop *graph.FileRefusal
		if seen != 2 || kept == 1 && err != nil || kept == 2 && (!errors.As(err, &stop) || stop.Path != path || stop.Limit != size+2 || stop.Unit != "bytes" || stop.Reservation != 0) {
			t.Fatalf("kept %d: seen %d, %v", kept, seen, err)
		}
	}
	if _, err := l.blocks(found[:2], path, size+2, nil); !errors.Is(err, graph.ErrFileLimit) {
		t.Fatalf("materialized both graphs: %v", err)
	}
	// The same graph exactly exhausts turnover, even after releasing it.
	live := Retention{Path: path, Limit: graph.FileLimit}
	f := fileWalk{Lowerer: l.running(found), effort: &effort{path: path, remaining: fileSpace(size), work: maxFileWork}}
	n, err := f.readBlock(found[0], 0, &live)
	if err != nil || n != size || f.effort.work != maxFileWork-f.block[0].Tests[0].Cost.Work {
		t.Fatalf("first charge: %d %v", n, err)
	}
	live.used -= n
	var stop *graph.FileRefusal
	if _, err := f.readBlock(found[1], 1, &live); !errors.As(err, &stop) || stop.Limit != maxTurnover || stop.Unit != "bytes" || stop.Reservation != 0 {
		t.Fatalf("turnover: %v", err)
	}
	f.effort = &effort{path: path, remaining: maxTurnover, work: maxWork}
	if n, err := f.readBlock(found[2], 2, &live); err == nil || n == 0 || !f.block[0].Tests[0].Failed() || f.effort.remaining != maxTurnover-fileSpace(n) || f.effort.work != 0 {
		t.Fatalf("recovered walk: %d %v", n, err)
	}
	if _, err := f.readBlock(found[1], 1, &live); !errors.As(err, &stop) || stop.Limit != maxFileWork || stop.Unit != "work units" || stop.Reservation != maxWork {
		t.Fatalf("work reset after recovery: %v", err)
	}
}
