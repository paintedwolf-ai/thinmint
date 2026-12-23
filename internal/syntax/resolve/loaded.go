package resolve

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

const (
	elsewhere = "a library with the name of the file is loaded"
)

// reopens reports whether files run into one program one after another, and each
// can open the classes of the others.
func (f *file) reopens() bool {
	return f.rules.ScopeFiles == language.Loaded && f.rules.ImportPath.By == language.Root
}

// arrival is when a file runs, seen from one that loads it: the places of the
// calls that lead to it.
type arrival struct {
	path  []int
	maybe bool
}

// arrivals gives what a file loads. A file runs only the first time. It is
// remembered even where it relied on a question that is still open, so in a
// circle of files that load each other by names it can depend on the order.
func (q *importing) arrivals(f *file) map[*file]arrival {
	if got, ok := q.loads.Load(f); ok {
		return got.(map[*file]arrival)
	}
	out := aside(q.asker, func() map[*file]arrival { return q.running(f) })
	q.loads.Store(f, out)
	return out
}

func (q *importing) running(f *file) map[*file]arrival {
	out := map[*file]arrival{f: {}}
	var follow func(*file)
	follow = func(from *file) {
		here := out[from]
		for _, call := range from.loads {
			id, ok := q.loaded(from, call)
			if !ok || id.Outcome != Definite {
				continue
			}
			to := q.fileOf(id.Decl)
			maybe := here.maybe || q.mayRun(from, call)
			if got, ok := out[to]; ok && (!got.maybe || maybe) {
				continue
			}
			out[to] = arrival{append(slices.Clone(here.path), int(call.Span().End)), maybe}
			follow(to)
		}
	}
	follow(f)
	return out
}

// mayRun reports whether a node of a file may not run when the file is loaded.
func (q *importing) mayRun(f *file, n syntax.Node) bool {
	d := &decl{from: n, home: f.root}
	return d.elsewhere() || d.conditional(syntax.Node{})
}

// arrive leaves the declarations of a function or constant that a place can
// meet, in the order in which they run. gone is true if there were some and all
// are removed again, or run only later.
func (q *importing) arrive(f *file, ds []*decl, at syntax.Node) (kept []*decl, assumed []Assumption, gone bool) {
	if len(ds) == 0 {
		return nil, nil, false
	}
	when := q.arrivals(f)
	type event struct {
		*decl
		at    []int
		maybe bool
	}
	var events []event
	var outside []*decl
	for _, d := range ds {
		home := q.fileOf(d.node)
		here, ok := when[home]
		if !ok {
			outside = append(outside, d)
			continue
		}
		events = append(events, event{d, append(slices.Clone(here.path), int(d.ends())), here.maybe || q.mayRun(home, d.from)})
	}
	slices.SortStableFunc(events, func(a, b event) int { return slices.Compare(a.at, b.at) })
	straight, inBlock := runsAt(at)
	now := []int{int(at.Span().Start)}
	take := func(until bool) (out []*decl) {
		var last event
		for _, e := range events {
			if until && slices.Compare(e.at, now) > 0 {
				break
			}
			if !e.maybe && (last.decl == nil || !q.fileOf(e.node).calls().between(last.decl, e.decl)) {
				out = out[:0:0]
			}
			if e.kind != removal {
				out = append(out, e.decl)
			}
			last = e
		}
		return out
	}
	kept = take(straight)
	if inBlock {
		for _, d := range take(true) {
			if !slices.Contains(kept, d) {
				kept = append(kept, d)
			}
		}
	}
	if len(events) > 0 && len(kept) == 0 {
		return nil, nil, true
	}
	switch {
	case len(outside) == 0:
	case len(kept) > 0:
		assumed = []Assumption{{Reason: FileNotLoaded, Name: ds[0].name, At: outside[0].node}}
	default:
		kept = outside
		if one := q.fileOf(outside[0].node); all(outside, func(d *decl) bool { return q.fileOf(d.node) == one }) && all(outside, func(d *decl) bool { return !q.mayRun(one, d.from) }) {
			kept = outside[len(outside)-1:]
		}
		assumed = []Assumption{{Reason: FileLoaded, Name: ds[0].name, At: q.fileOf(outside[0].node).root}}
	}
	return kept, assumed, false
}

// runsAt reports whether a place runs while its file is loaded, and whether it
// is in a block, which may run then or later.
func runsAt(n syntax.Node) (straight, inBlock bool) {
	for ; n.Valid(); n = n.Parent() {
		switch n.Kind() {
		case syntax.Function:
			return false, false
		case syntax.Lambda:
			inBlock = true
		}
	}
	return !inBlock, inBlock
}

// misplaced reports whether a file loads a library by the path that ends the
// path of another file which it does not load.
func (q *importing) misplaced(f *file, d *decl) bool {
	home := q.fileOf(d.node)
	for from := range q.arrivals(f) {
		if from == home {
			return false
		}
		for _, call := range from.loads {
			given := call.All(syntax.PartArguments)
			if len(given) == 1 && given[0].One(syntax.PartValue).Kind() == syntax.Literal &&
				slices.ContainsFunc(f.rules.ImportPath.Suffixes, func(s string) bool {
					return strings.HasSuffix("/"+home.path, "/"+given[0].One(syntax.PartValue).Literal().Value+s)
				}) {
				return true
			}
		}
	}
	return false
}
