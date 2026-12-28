package lower

import (
	"errors"
	"fmt"
	"strings"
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
	l := with(broken{newWritten(tree.Root())})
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
		var stop *FileRefusal
		if seen != 2 || kept == 1 && err != nil || kept == 2 && (!errors.As(err, &stop) || stop.Path != path || stop.Limit != size+2 || stop.Unit != "bytes" || stop.Reservation != 0) {
			t.Fatalf("kept %d: seen %d, %v", kept, seen, err)
		}
	}
	if _, err := l.blocks(found[:2], path, size+2, nil); !errors.Is(err, graph.ErrFileLimit) {
		t.Fatalf("materialized both graphs: %v", err)
	}
	// The same graph exactly exhausts turnover, even after releasing it.
	live := Retention{Path: path, Limit: graph.FileLimit}
	f := fileWalk{Lowerer: l.running(found), effort: &effort{live: &live, remaining: fileSpace(size), work: maxFileWork}}
	n, err := f.readBlock(found[0], 0, &live)
	if err != nil || n != size || f.effort.work != maxFileWork-f.block[0].Tests[0].Cost.Work {
		t.Fatalf("first charge: %d %v", n, err)
	}
	live.used -= n
	var stop *FileRefusal
	if _, err := f.readBlock(found[1], 1, &live); !errors.As(err, &stop) || stop.Limit != maxTurnover || stop.Unit != "bytes" || stop.Reservation != 0 {
		t.Fatalf("turnover: %v", err)
	}
	// The body summary can fail before any statement runs. Complete a
	// setup hook first so the failed walk has a measured prefix.
	found[2].Before = []lifecycle.Hook{{Body: found[0].Body}}
	f.effort = &effort{live: &live, remaining: maxTurnover, work: maxWork}
	if n, err := f.readBlock(found[2], 2, &live); err == nil || n == 0 || !f.block[0].Tests[0].Failed() || f.effort.remaining != maxTurnover-fileSpace(n) || f.effort.work <= 0 || f.effort.work >= maxWork {
		t.Fatalf("recovered walk: %d bytes, %+v, %v", n, f.effort, err)
	}
	if _, err := f.readBlock(found[1], 1, &live); !errors.As(err, &stop) || stop.Limit != maxFileWork || stop.Unit != "work units" || stop.Reservation != maxWork {
		t.Fatalf("work reset after recovery: %v", err)
	}
}

// A defect in a common dependency can affect more rows than the number
// of maximum-cost walks a file can afford. Keep evaluating healthy rows.
func TestRecoveriesSpendOnlyRecordedWork(t *testing.T) {
	const count = maxFileWork/maxWork + 1
	var functions []draft
	for i := range count {
		functions = append(functions, st.Func(fmt.Sprintf("failed_%02d", i), on("check", "a")))
	}
	functions = append(functions, st.Func("healthy", on("check", "a")), st.Func("teardown", on("check", "bad")))
	tree := st.File(t, st.Surface(t, "py"), "suite", functions...)
	var tests []*lifecycle.Test
	for _, fn := range tree.Root().All(syntax.PartItems) {
		tests = append(tests, &lifecycle.Test{Name: fn.Name(), Declaration: fn, Body: fn.One(syntax.PartBody), Runs: lifecycle.Verdict{Runs: true}})
	}
	hook := lifecycle.Hook{Body: tests[count+1].Body}
	tests = tests[:count+1]
	for _, test := range tests[:count] {
		test.After = []lifecycle.Hook{hook}
	}
	l := with(broken{newWritten(tree.Root())})
	var seen int
	_, err := l.blocks(tests, tree.Path(), graph.FileLimit, func(block []DeclarationRows, _ *Retention) error {
		row := block[0].Tests[0]
		if row.Name != tests[seen].Name || row.Failed() != (seen < count) || seen == count && len(row.Checks) != 1 {
			t.Fatalf("row %d: %s, failed=%t, checks=%d", seen, row.Name, row.Failed(), len(row.Checks))
		}
		seen++
		return nil
	})
	if seen != len(tests) || err == nil || errors.Is(err, graph.ErrFileLimit) || strings.Count(err.Error(), brokenScope) != count {
		t.Fatalf("read %d of %d, %v", seen, len(tests), err)
	}
	// A genuine refusal still stops the file and identifies the earlier defect.
	_, err = l.blocks(tests, tree.Path(), graph.FileLimit, func(block []DeclarationRows, r *Retention) error {
		if block[0].Index == 1 {
			return r.Keep(graph.FileLimit)
		}
		return nil
	})
	var stop *FileRefusal
	if !errors.As(err, &stop) || !errors.Is(err, graph.ErrFileLimit) || !strings.Contains(stop.FirstDefect, tests[0].Name) || !strings.Contains(stop.FirstDefect, brokenScope) || strings.Contains(err.Error(), tests[1].Name) || strings.ContainsAny(err.Error(), "\r\n") {
		t.Fatalf("lost failure before refusal: %v", err)
	}
}
