package lower

import (
	"cmp"
	"maps"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// A slot holds a value that code can replace: a variable of one activation, or
// a member of one object.
type slot struct {
	at     int // the order in which slots were first used
	frame  *frame
	name   resolve.Binding
	object *graph.Value
	member string

	first   *graph.Value // what it holds on a path that has not written it
	written bool         // the walk has seen a write
}

// env is what the slots hold. A change is made in the newest layer, so that a
// copy for another path costs nothing.
type env struct {
	below *env
	depth int
	cells map[*slot]*graph.Value
}

// flattenAt bounds how many layers a lookup passes.
const flattenAt = 24

func (e *env) push() *env {
	if e.depth < flattenAt {
		return &env{below: e, depth: e.depth + 1}
	}
	flat := &env{cells: map[*slot]*graph.Value{}, below: nil}
	for l := e; l != nil; l = l.below {
		for s, v := range l.cells {
			if _, ok := flat.cells[s]; !ok {
				flat.cells[s] = v
			}
		}
	}
	return &env{below: flat, depth: 1}
}

func (e *env) get(s *slot) *graph.Value {
	for ; e != nil; e = e.below {
		if v, ok := e.cells[s]; ok {
			return v
		}
	}
	return s.first
}

func (e *env) set(s *slot, v *graph.Value) {
	if e.cells == nil {
		e.cells = map[*slot]*graph.Value{}
	}
	e.cells[s] = v
}

// changedSlots lists what the flows set after base, in the order of first use.
// A flow whose layers were flattened no longer passes base and gives all of its
// slots, which are then compared one by one.
func changedSlots(base *env, flows []flow) []*slot {
	seen := map[*slot]bool{}
	for _, f := range flows {
		for e := f.env; e != nil && e != base; e = e.below {
			for s := range e.cells {
				seen[s] = true
			}
		}
	}
	return slices.SortedFunc(maps.Keys(seen), func(a, b *slot) int { return cmp.Compare(a.at, b.at) })
}

// slotOf returns the slot of a variable in the activation that owns it.
func (w *state) slotOf(b resolve.Binding) *slot {
	return w.slot(slot{frame: w.owner(b), name: b})
}

func (m *memory) memberSlot(object *graph.Value, member string) *slot {
	return m.slot(slot{object: object, member: member})
}

func (m *memory) slot(key slot) *slot {
	s := m.slots[key]
	if s == nil {
		s = &slot{at: m.nextSlot(), frame: key.frame, name: key.name, object: key.object, member: key.member}
		m.slots[key] = s
		if s.object != nil {
			m.byObject[s.object] = append(m.byObject[s.object], s)
		} else {
			m.byFrame[s.frame] = append(m.byFrame[s.frame], s)
		}
	}
	return s
}

// put stores a value and notes where it is, so that a choice about a value that
// is gone can be forgotten.
func (m *memory) put(e *env, s *slot, v *graph.Value) {
	e.set(s, v)
	m.hold(holder{s, v}, v, 0)
}

// discover gives a slot the value of its first read. It had that value before
// every branch, unless code may have changed the object.
func (w *state) discover(s *slot, v *graph.Value) {
	if s.object != nil && s.object.Mutated {
		w.put(w.now.env, s, v)
		return
	}
	s.first = v
	w.hold(holder{s, v}, v, 0)
}

func (w *state) set(s *slot, v *graph.Value) {
	s.written = true
	w.put(w.now.env, s, v)
	w.changed(s)
}

// holder is a slot and what it held when the note was made.
type holder struct {
	slot *slot
	root *graph.Value
}

// hold also notes the values that a condition on v looks at.
func (m *memory) hold(h holder, v *graph.Value, depth int) {
	if v == nil || depth > 4 || slices.Contains(m.holders[v], h) {
		return
	}
	m.holders[v] = append(m.holders[v], h)
	if v.Kind == joinKind || v.Kind == expressionKind {
		for _, d := range v.Deps {
			m.hold(h, d, depth+1)
		}
	}
}

func (m *memory) held(e *env, v *graph.Value) bool {
	return slices.ContainsFunc(m.holders[v], func(h holder) bool { return e.get(h.slot) == h.root })
}

// temporary returns a slot for the value of a branch inside an expression. It
// is cleared when the statement ends.
func (m *memory) temporary() *slot {
	s := &slot{at: m.nextSlot()}
	m.temps = append(m.temps, s)
	return s
}

func (m *memory) nextSlot() int {
	m.used++
	return m.used
}

// memory is what the walk keeps about slots and values.
type memory struct {
	readFrom         *slot // where the last member was read
	history, choices *history
	slots            map[slot]*slot
	byFrame          map[*frame][]*slot
	byObject         map[*graph.Value][]*slot
	containers       map[*graph.Value][]*graph.Value // the literals that a value is an element of
	someOf           map[*graph.Value]*graph.Value   // the object that a value is an unknown element of
	used             int                             // the number of slots made
	temps            []*slot                         // the temporary ones of the current statement
	holders          map[*graph.Value][]holder
	globals          *frame
	closures         []*closure
	postponed        []*postponed
	lazy             map[string]*lifecycle.Input // values that are made when they are first read
	standing         standing
	hooked           bool // the code of the test registered something for its end
}

// about is what the walk knows of a value and the facts do not say.
type about struct {
	literal  *syntax.LiteralValue
	written  bool          // the literal stands where the value is used, and no name leads to it
	sides    []syntax.Node // the two operands of a comparison
	outside  bool          // of a variable that is written outside the test
	bound    int           // how often a name was given it
	read     bool          // a name that holds it was read
	record   bool          // a literal of a structure
	sized    *extents      // how many elements it has, though they may have changed
	results  []syntax.Node // the types that the function declares for each result
	ordered  bool          // every two values of its type have an order
	runs     *closure
	class    syntax.Node
	instance *resolve.Identity   // the type it has in this activation
	address  *slot               // where a pointer leads
	failure  *failure            // of a value that was thrown or can be
	later    func() *graph.Value // the call that runs when it is awaited
	chain    checks.Chain        // what a check on it continues
	subject  *graph.Value        // what that chain is about
	verdict  *verdictOf          // how a comparison ended
	matcher  *verdictOf          // what an equality asks of the other side
	from     syntax.Node         // the call or member that gave it
	double   *double             // it puts something in the place of something else
	answers  bool                // it is a double, and answers when it is called
	given    *response           // it says what a double gives
}

func newMemory() memory {
	return memory{
		history: newHistory(), choices: newHistory(),
		slots: map[slot]*slot{}, byFrame: map[*frame][]*slot{}, byObject: map[*graph.Value][]*slot{}, containers: map[*graph.Value][]*graph.Value{}, someOf: map[*graph.Value]*graph.Value{}, holders: map[*graph.Value][]holder{},
		lazy:     map[string]*lifecycle.Input{},
		standing: standing{in: map[*slot][]*double{}},
		globals:  &frame{},
	}
}
