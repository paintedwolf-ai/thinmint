package frameworks

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// Does is what a function of a library does besides checking. A field that is
// left out is not stated, which is never a no.
type Does struct {
	Total   *bool         `doc:"total"`  // it completes and throws nothing
	Fails   []string      `doc:"fails"`  // full names of failures that it can throw. There can be others.
	Gives   []Given       `doc:"gives"`  // one of these
	Holds   *Places       `doc:"holds"`  // what is in the value that it gives
	Writes  *Places       `doc:"writes"` // whose contents it can change
	Keeps   *Places       `doc:"keeps"`  // what later code can reach without the caller
	Outside *Surroundings `doc:"outside"`
	Runs    *Runs         `doc:"runs"` // whose code it runs. The other fields are about its own.
}

func (d *Does) validate(n *docload.Node) error {
	if d.Total != nil && *d.Total && d.Fails != nil {
		return n.Errorf("what is total does not fail")
	}
	return nil
}

// nothing says for certain that a list is empty.
const nothing = "nothing"

// Place is an argument or the receiver of a call, or the elements of it.
type Place struct {
	At       Source
	Elements bool
}

// DecodeDoc reads a source, a number or a label alone, or {elements: source}.
func (p *Place) DecodeDoc(n *docload.Node) error {
	if v, ok := n.Field("elements"); ok {
		if len(n.Object) != 1 {
			return n.Errorf("elements stands alone")
		}
		p.Elements, n = true, v
	}
	var o Operand
	if err := o.source(n); err != nil {
		return err
	}
	if len(o.At) != 1 || !slices.Contains([]string{"argument", "rest", "labeled", "receiver"}, o.At[0].From) || o.At[0] == (Source{From: "rest"}) {
		return n.Errorf("expected one argument, the receiver or a list of arguments")
	}
	p.At = o.At[0]
	return nil
}

// Places is a list that is stated, and can be stated to be empty.
type Places struct{ At []Place }

// DecodeDoc reads places, or the word nothing.
func (p *Places) DecodeDoc(n *docload.Node) error {
	if word, _ := n.Text(); word == nothing {
		return nil
	}
	return docload.Into(n, &p.At)
}

// Surroundings is what a function reads or changes besides its arguments and what the
// code that it runs does.
type Surroundings struct{ Reads, Changes []string }

// things are what is outside a call. The state is that of the library itself,
// such as a list of what it made before.
var things = []string{"environment", "files", "network", "state", "streams", "time"}

// DecodeDoc reads {reads: ..., changes: ...}, or the word nothing.
func (o *Surroundings) DecodeDoc(n *docload.Node) error {
	if word, _ := n.Text(); word == nothing {
		return nil
	}
	if !n.IsObject() {
		return n.Errorf("expected nothing, or what it reads and changes")
	}
	for _, key := range n.Keys() {
		to := map[string]*[]string{"reads": &o.Reads, "changes": &o.Changes}[key]
		if to == nil {
			return n.Object[key].Errorf("%q is not reads or changes", key)
		}
		if err := docload.Into(n.Object[key], to); err != nil {
			return err
		}
		for _, thing := range *to {
			if !slices.Contains(things, thing) {
				return n.Object[key].Errorf("%q is not one of %s", thing, strings.Join(things, ", "))
			}
		}
	}
	return nil
}

// Given is what a function gives: something new, something that other calls get
// too, or a place of the call.
type Given struct {
	New, Shared bool
	Place       Place
}

// DecodeDoc reads new, shared or a place.
func (g *Given) DecodeDoc(n *docload.Node) error {
	switch word, _ := n.Text(); word {
	case "new":
		g.New = true
		return nil
	case "shared":
		g.Shared = true
		return nil
	}
	return g.Place.DecodeDoc(n)
}

// Runs lists the code of its arguments that a function runs.
type Runs struct{ Code []Run }

// DecodeDoc reads runs, or the word nothing.
func (r *Runs) DecodeDoc(n *docload.Node) error {
	if word, _ := n.Text(); word == nothing {
		return nil
	}
	return docload.Into(n, &r.Code)
}

// Run is code of an argument: the argument itself, or a method that the language
// or the function asks it for.
type Run struct {
	How    string // one of ways
	Of     Place
	Times  string // of a call: once, each or when. If empty, any number of times, or never.
	Later  bool   // not in the call, but when what it gives is used
	Caught bool   // a failure of that code does not come out
}

// ways are how a function runs code of an argument. With any it can be every
// method.
var ways = []string{"call", "iterate", "text", "hash", "compare", "size", "member", "convert", "operate", "any"}

// DecodeDoc reads a way with its place: {iterate: 0}.
func (r *Run) DecodeDoc(n *docload.Node) error {
	if !n.IsObject() {
		return n.Errorf("expected how the code of an argument runs")
	}
	for _, key := range n.Keys() {
		v := n.Object[key]
		var err error
		switch {
		case key == "later":
			err = docload.Into(v, &r.Later)
		case key == "caught":
			err = docload.Into(v, &r.Caught)
		case key == "times":
			if r.Times, _ = v.Text(); !slices.Contains([]string{"once", "each", "when"}, r.Times) {
				err = v.Errorf("times is once, each or when")
			}
		case !slices.Contains(ways, key):
			err = v.Errorf("%q is not one of %s", key, strings.Join(ways, ", "))
		case r.How != "":
			err = v.Errorf("code runs in one way, and this has %q and %q", r.How, key)
		default:
			r.How = key
			err = r.Of.DecodeDoc(v)
		}
		if err != nil {
			return err
		}
	}
	if r.How == "" || r.Times != "" && r.How != "call" {
		return n.Errorf("code runs in one way, and times belongs to a call")
	}
	return nil
}
