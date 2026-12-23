package lower

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// onlyOutput gives the variant of a condition whose arm does nothing but write
// something. It is empty if the arm does more, or if the test compares that.
func (w chooser) onlyOutput(arm syntax.Node) string {
	items := []syntax.Node{arm.One(syntax.PartBody)}
	if items[0].Valid() && items[0].Kind() == syntax.Block {
		items = items[0].All(syntax.PartItems)
	}
	variant := ""
	for _, i := range items {
		if !i.Valid() || i.Kind() != syntax.Call {
			return ""
		}
		switch w.onlyWrites(i) {
		case no:
			return ""
		case perhaps:
			variant = graph.PerhapsInert
		case yes:
			if variant == "" {
				variant = "output_only"
			}
		}
	}
	return variant
}

// onlyWrites says that a call only writes something, and that nothing in the test
// compares what it writes.
func (w chooser) onlyWrites(call syntax.Node) verdict {
	if row := w.output(call); row != nil {
		return w.unseen(row, call)
	}
	return no
}

// unseen says that nothing in the test compares what code writes.
func (w chooser) unseen(row *frameworks.CheckRow, at syntax.Node) verdict {
	switch {
	case row.Stream == "stdout" && w.outer.Prints != nil:
		return no
	case row.Stream == "given" || w.captures(row, at) || w.replaced(row):
		return perhaps
	}
	return yes
}

// replaced says that a file that runs with the test sets where code writes. If
// one may that is not known to run with it, or that was not read, the answer
// relies on it not doing so.
func (w chooser) replaced(row *frameworks.CheckRow) bool {
	if len(row.SeenBy) == 0 {
		return false
	}
	test := w.outer.Declaration.Tree()
	places, unread := w.setters(test, row.SeenBy), w.Unread(test.Path())
	if len(places) == 0 && !unread {
		return false
	}
	with, complete := w.together(test)
	var open []resolve.Assumption
	for _, at := range places {
		runs, lost := with[at.Tree().Path()], at.Kind() == syntax.Loss
		if runs && !lost {
			return true
		}
		if runs || !complete {
			open = append(open, resolve.Assumption{Reason: resolve.StreamKept, Name: row.SeenBy[0], At: at})
		}
	}
	if unread && !complete {
		open = append(open, resolve.Assumption{Reason: resolve.StreamKept, Name: row.SeenBy[0]})
	}
	if len(open) > 0 {
		w.relies.add(open[0]) // one is enough to say that it is not certain
	}
	return false
}

// setting asks for the places that set one of some names, in the files that some
// language can load.
type setting struct{ surface, names string }

func (w chooser) setters(t *syntax.Tree, names []string) []syntax.Node {
	key := setting{t.Surface().Name, strings.Join(names, " ")}
	if known, ok := w.namings.Load(key); ok {
		return known.([]syntax.Node)
	}
	out := []syntax.Node{}
	var walk func(syntax.Node)
	walk = func(n syntax.Node) {
		if n.Kind() == syntax.Loss {
			out = append(out, n)
		} else if w.Replaces(n, names) && !w.writes(n) {
			out = append(out, n)
			return
		}
		for _, c := range n.Children() {
			walk(c)
		}
	}
	walk(t.Root())
	for _, name := range w.Dependencies(t.Path()) {
		if other, ok := w.Tree(name); ok {
			walk(other.Root())
		}
	}
	w.namings.Store(key, out)
	return out
}

// writes says that a node calls a function that only writes.
func (w chooser) writes(n syntax.Node) bool {
	if n.Kind() != syntax.Call {
		return false
	}
	row := w.bare().Row(n.One(syntax.PartCallee))
	return row != nil && row.Effect == "output"
}

type company struct {
	files    map[string]bool
	complete bool
}

func (w chooser) together(t *syntax.Tree) (files map[string]bool, complete bool) {
	known, ok := w.namings.Load(t)
	if !ok {
		var c company
		c.files, c.complete = w.Together(append(w.Around(t), t.Path())...)
		known, _ = w.namings.LoadOrStore(t, c)
	}
	c := known.(company)
	return c.files, c.complete
}

// output is the row of a call that a table describes as output.
func (w chooser) output(call syntax.Node) *frameworks.CheckRow {
	e, ok := w.Read(w.runners, w.holds, call)
	if ok && len(e.Gaps) == 0 && len(e.Steps) == 1 && e.Steps[0].Row != nil && e.Steps[0].Row.Effect == "output" {
		return e.Steps[0].Row
	}
	return nil
}

// captures says that code of the test can get what code writes.
func (w chooser) captures(row *frameworks.CheckRow, at syntax.Node) bool {
	if len(row.SeenBy) == 0 {
		return false
	}
	trees := []*syntax.Tree{at.Tree(), w.outer.Declaration.Tree()}
	inputs := slices.Clone(w.outer.Inputs)
	for _, h := range slices.Concat(w.outer.Before, w.outer.After) {
		inputs = append(inputs, h.Inputs...)
	}
	for len(inputs) > 0 {
		in := inputs[0]
		inputs = slices.Concat(inputs[1:], in.Inputs)
		if in.Provided != "" && slices.Contains(row.SeenBy, in.Provided) {
			return true
		}
	}
	return slices.ContainsFunc(trees, func(t *syntax.Tree) bool { return w.names(t, row.SeenBy) })
}

// naming asks whether a file uses one of some full names.
type naming struct {
	tree  *syntax.Tree
	names string
}

// names says that a file uses one of the names otherwise than to write.
func (w chooser) names(t *syntax.Tree, names []string) bool {
	key := naming{t, strings.Join(names, " ")}
	if known, ok := w.namings.Load(key); ok {
		return known.(bool)
	}
	out := w.uses(t.Root(), names)
	w.namings.Store(key, out)
	return out
}

func (w chooser) uses(n syntax.Node, names []string) bool {
	switch n.Kind() {
	case syntax.Name, syntax.Member:
		id := w.bare().Identity(n)
		if slices.ContainsFunc(names, func(name string) bool {
			rest, ok := id.In(name)
			return ok && len(rest) == 0
		}) {
			return true
		}
	case syntax.Literal: // a double can be given the name as text
		if slices.Contains(names, n.Literal().Value) {
			return true
		}
	case syntax.Call:
		if w.output(n) != nil {
			return slices.ContainsFunc(n.All(syntax.PartArguments), func(a syntax.Node) bool { return w.uses(a, names) })
		}
	}
	return slices.ContainsFunc(n.Children(), func(c syntax.Node) bool { return w.uses(c, names) })
}
