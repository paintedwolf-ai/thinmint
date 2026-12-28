package lower

import (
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

	first    *graph.Value // what it holds on a path that has not written it
	written  int          // the point of the walk of its first write, or 0
	stood    int          // the point from which a double can stand in it, or 0
	changes  rewriting    // whether the project may write it, asked once
	declared bool         // the first write is its declaration, and nothing reads it before

	since  int       // from which point of the walk first is known
	losses *slot     // what the object lost, or everything outside the functions
	also   *others   // what functions lost that write it
	ofLoss bool      // it is a slot of losses
	wrote  *writings // of what one function writes

	// A field declaration can connect a writer to an escaped closure
	// through an alias. Each instance keeps its own value separately.
	fieldWrites *writings
}

// others is a list of slots of losses.
type others struct {
	slot *slot
	next *others
}

// rewriting says whether a function of the project may write a variable.
type rewriting int

const (
	notAsked rewriting = iota
	unwritten
	mayChange
)

// slotOf returns the slot of a variable in the activation that owns it.
func (w *scope) slotOf(b resolve.Binding) *slot {
	return w.frameSlot(w.owner(b), b)
}

func (w *scope) liveSlotOf(b resolve.Binding) *slot {
	return w.slotFrom(w.frame, b)
}

func (w *scope) slotFrom(start *frame, b resolve.Binding) *slot {
	owner := w.ownerFrom(start, b)
	if owner == nil {
		return nil
	}
	return w.frameSlot(owner, b)
}

func (w *scope) frameSlot(owner *frame, b resolve.Binding) *slot {
	s := w.slot(slot{frame: owner, name: b})
	if owner == w.globals && s.fieldWrites == nil && b.Scope.Valid() && b.Scope.Kind() == syntax.Class && w.names.InstanceField(b) {
		s.fieldWrites = &writings{}
	}
	return s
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
			s.losses = m.lossOf(s.object)
			m.byObject[s.object] = append(m.byObject[s.object], s)
		} else {
			m.byFrame[s.frame] = append(m.byFrame[s.frame], s)
			if s.frame == m.globals {
				s.losses = m.outside
			}
		}
	}
	return s
}

// put stores a value and notes where it is, so that a choice about a value that
// is gone can be forgotten.
func (m *ways) put(e *env, s *slot, v *graph.Value) {
	e.set(s, v, m.tick())
	m.hold(holder{s, v}, v, 0)
}

// discover gives a slot the value of its first read. It had that value before
// every branch unless code may already have changed the object or field.
func (w *ways) discover(s *slot, v *graph.Value) {
	if s.object != nil && s.object.Mutated || s.fieldWrites != nil && s.written != 0 {
		w.put(w.now.env, s, v)
		return
	}
	w.initial(s, v, w.tick())
}

func (w *ways) initial(s *slot, v *graph.Value, since int) {
	s.first, s.since = v, since
	w.hold(holder{s, v}, v, 0)
}

func (w *ways) set(s *slot, v *graph.Value) {
	if s.written == 0 {
		s.written = w.tick()
	}
	if v != nil && (s.object != nil || s.frame == w.globals) {
		w.stored[v] = true
	}
	w.put(w.now.env, s, v)
	w.changed(s)
}

// holder is a slot and what it held when the note was made.
type holder struct {
	slot *slot
	root *graph.Value
}

// hold also notes the values that a condition on v looks at.
func (m *ways) hold(h holder, v *graph.Value, depth int) {
	if v == nil || depth > 4 || slices.Contains(m.holders[v], h) {
		return
	}
	m.holders[v] = append(m.holders[v], h)
	// A projected collection remains an alias of its underlying storage.
	if held := m.about[v].stands; held != nil && held.Kind == collectionKind {
		m.hold(h, held, depth+1)
	}
	if v.Kind == graph.JoinKind || v.Kind == expressionKind {
		for _, d := range v.Deps {
			m.hold(h, d, depth+1)
		}
	}
}

func (h holder) live(e *env) bool {
	return h.slot != nil && !h.slot.over() && e.kept(h.slot) == h.root
}

func (m *memory) directHolder(e *env, v *graph.Value) holder {
	for _, h := range m.holders[v] {
		if h.live(e) {
			return h
		}
	}
	return holder{}
}

// over says that nothing reads a slot any more.
func (s *slot) over() bool { return s.frame != nil && s.frame.over }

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
	readFrom   *slot // where the last member was read
	history    *history
	choices    numbers
	removable  map[*graph.Value]bool // ever given a choice that forget can remove
	slots      map[slot]*slot
	byFrame    map[*frame][]*slot
	byObject   map[*graph.Value][]*slot
	storedBy   map[*graph.Value][]*graph.Value // values written into an object at a dynamic key
	storedPrev map[*graph.Value]*graph.Value   // prior renewed revision carrying earlier storedBy entries
	stored     map[*graph.Value]bool           // values written into a member, element, or global slot
	containers map[*graph.Value][]*graph.Value // the literals that a value is an element of
	projected  map[*graph.Value][]*slot        // sources of live selections, with any displaced elements still reachable
	someOf     map[*graph.Value]*graph.Value   // source of a selection within unknown elements
	views      map[*graph.Value]*viewGroup     // backing storage and its projections
	losses     map[*graph.Value]*slot          // where the last loss of an object is
	wrote      map[*summary]*writings
	outside    *slot   // where the last loss of what is outside the functions is
	ticks      int     // how far the walk is
	used       int     // the number of slots made
	temps      []*slot // the temporary ones of the current statement
	holders    map[*graph.Value][]holder
	globals    *frame
	closures   []*closure
	postponed  []*postponed
	standing   standing
	depends    map[*graph.Value]bool // values that depend on how the code before them ended
	hooked     bool                  // the code of the test registered something for its end
}

// about is what the walk knows of a value and the facts do not say.
type about struct {
	stands   *graph.Value // what it stands for, as the result of a call that was entered
	literal  *syntax.LiteralValue
	written  bool          // the literal stands where the value is used, and no name leads to it
	handed   bool          // a collection of literals, written as an argument: only the call has it
	forwards bool          // requests elements of a source, not just its size
	iterated bool          // a loop requested elements of this deferred value
	sides    []syntax.Node // written operands of a comparison or logical expression
	anySize  bool          // whoever starts the test decides how many elements it has
	bound    int           // how often a name was given it
	read     bool          // a name that holds it was read
	storage  storageKind   // assignment semantics survive a change to the contents
	sized    *extents      // how many elements it has, though they may have changed
	results  []syntax.Node // the types that the function declares for each result
	element  syntax.Node   // the declared element type of a list or array
	ordered  bool          // every two values of its type have an order
	runs     *closure
	owner    *resolve.Identity  // a resolved namespace or class held as a value
	above    *graph.Value       // the object that this names as one of a class above its own
	declared *resolve.Identity  // the type outside the project that a function states for it
	instance *resolve.Identity  // the type it has in this activation
	address  *slot              // where a pointer leads
	failure  *failure           // of a value that was thrown or can be
	textOf   *graph.Value       // value converted by a built-in text constructor (e.g. str(e))
	later    *observation       // observe the pending result here
	chain    checks.Chain       // what a check on it continues
	subject  *graph.Value       // what that chain is about
	verdict  *verdictOf         // how a comparison ended
	matcher  *verdictOf         // what an equality asks of the other side
	from     syntax.Node        // the call or member that gave it
	double   *double            // it puts something in the place of something else
	answers  bool               // it is a double, and answers when it is called
	given    *response          // it says what a double gives
	perTest  bool               // the framework makes it anew for each test
	supplier lifecycle.Supplier // shared owner of replacements in the same trial
	resource bool               // a resource row made it; its block lets failures go on
}

func newMemory() *memory {
	return &memory{
		history: newHistory(), choices: numbers{},
		slots: map[slot]*slot{}, byFrame: map[*frame][]*slot{}, byObject: map[*graph.Value][]*slot{}, storedBy: map[*graph.Value][]*graph.Value{}, storedPrev: map[*graph.Value]*graph.Value{}, stored: map[*graph.Value]bool{}, losses: map[*graph.Value]*slot{}, containers: map[*graph.Value][]*graph.Value{}, someOf: map[*graph.Value]*graph.Value{}, holders: map[*graph.Value][]holder{},
		standing: standing{in: map[*slot][]*double{}, promises: map[*graph.Value]verdict{}, loose: map[*graph.Value]bool{}},
		globals:  &frame{},
		wrote:    map[*summary]*writings{},
		outside:  &slot{ofLoss: true},
		depends:  map[*graph.Value]bool{},
	}
}
