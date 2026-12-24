package frameworks

import (
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// Call is what the source says of the arguments of one call. The zero value is
// a name without a call.
type Call struct {
	Count  int                             // of the arguments without a trailing block, or -1 if it is not known
	Block  bool                            // there is a trailing block
	Labels []string                        // of the arguments that have one
	Type   func(position int) ArgumentType // empty if it is not established
	Value  func(at Source) Value
	// Matcher says whether an argument is a matcher of a group, or holds one.
	Matcher func(position int, group string) Settled
	// Assume notes that what stands there is taken for no function.
	Assume func(at Source)
	Named  func(names []string) Call // the call with each labelled argument at the position of its name
}

// by places the labelled arguments by the names of an alternative.
func (c Call) by(t *Takes) Call {
	if t == nil || t.Names == nil || len(c.Labels) == 0 {
		return c
	}
	return c.Named(t.Names)
}

// Value is what a call holds in one place.
type Value struct {
	Present  bool // something is there
	Known    bool // that is all there is to know: Constant is the value, or nothing is there
	Constant Constant
	Name     string       // the full name of a constant that no table and no source gives a value
	Type     ArgumentType // empty if it is not established
	Made     bool         // the expression makes a text, a list, a function or a class, and so never null or a boolean
	Failure  Settled      // whether it is a failure or a class of failures
}

// Settled is a yes or no that can be open.
type Settled uint8

const (
	Open Settled = iota
	Not
	Is
)

// Option changes fields of a row when a call holds something.
type Option[R any] struct {
	At   []Source     `doc:"at,required"`
	Is   []Constant   `doc:"is"`   // the values that select it
	Not  []Constant   `doc:"not"`  // the values that switch it off, where any other selects it
	Type ArgumentType `doc:"type"` // the type that selects it
	// Matches selects by a part of a text. It is only for a rule that a runner
	// documents, such as DISABLED_ before the name of a test.
	Matches string        `doc:"matches"`
	Then    *docload.Node `doc:"then,required"`

	row     *R       // the row with Then applied
	sets    []string // the keys in Then
	only    bool     // no option asks for another type there, so the row is for all others
	pattern *regexp.Regexp
}

// Row returns the resolved row with Then applied.
func (o Option[R]) Row() *R { return o.row }

// Takes is what an alternative needs of the arguments.
type Takes struct {
	Count []int          `doc:"count"`
	Types []ArgumentType `doc:"types"` // by position
	Block *bool          `doc:"block"` // whether there is a trailing block
	Names []string       `doc:"names"` // of the parameters, in order

	groups map[int]string // of the matchers, by position
}

// labeled is the position of a label, or -1 if the alternative does not list it.
func (t *Takes) labeled(label string) int {
	if t == nil {
		return -1
	}
	return slices.Index(t.Names, label)
}

type answer uint8

const (
	no answer = iota
	maybe
	yes
)

func (t *Takes) fits(c Call) answer {
	if t == nil {
		return yes
	}
	if t.Block != nil && *t.Block != c.Block {
		return no
	}
	if t.Names != nil && slices.ContainsFunc(c.Labels, func(l string) bool { return t.labeled(l) < 0 }) {
		return no
	}
	c = c.by(t)
	out := yes
	switch {
	case t.Count == nil:
	case c.Count < 0:
		out = maybe
	case !slices.Contains(t.Count, c.Count):
		return no
	}
	for i, want := range t.Types {
		if want == MatcherType {
			out = min(out, c.matches(i, t.groups[i]))
			continue
		}
		have := ArgumentType("")
		if c.Type != nil {
			have = c.Type(i)
		}
		if c.Count >= 0 && i >= c.Count && (t.Names == nil || len(c.Labels) == 0) {
			have = NoArgument
		}
		switch {
		case want == AnyType || have == want || want == "real" && have == "integer":
		case have == NoArgument:
			return no
		case have == "", (have == "map" || have == MatcherType) && want == "object": // a language can write its objects as maps
			out = maybe
		default:
			return no
		}
	}
	return out
}

func (c Call) matches(position int, group string) answer {
	switch {
	case c.Type != nil && c.Type(position) == NoArgument, c.Count >= 0 && position >= c.Count && len(c.Labels) == 0:
		return no
	case c.Matcher == nil:
		return maybe
	}
	return settled[c.Matcher(position, group)]
}

var settled = [...]answer{Open: maybe, Not: no, Is: yes}

// beats reports whether t states a type wherever o does, and at one more place
// where o takes anything. That is how a language chooses an overload.
func (t *Takes) beats(o *Takes) bool {
	more := false
	for i := range max(len(t.Types), len(o.Types)) {
		mine, other := t.at(i), o.at(i)
		if mine == AnyType && other != AnyType {
			return false
		}
		more = more || mine != AnyType && other == AnyType
	}
	return more
}

func (t *Takes) at(position int) ArgumentType {
	if position < len(t.Types) {
		return t.Types[position]
	}
	return AnyType
}

// places reports whether t puts these labels where o does.
func (t *Takes) places(o *Takes, labels []string) bool {
	return !slices.ContainsFunc(labels, func(l string) bool { return t.labeled(l) != o.labeled(l) })
}

// place is the first of the option's places that holds something.
func (o Option[R]) place(c Call) Value {
	if c.Value == nil {
		return Value{Known: true}
	}
	var v Value
	for _, at := range o.At {
		if v = c.Value(at); v.Present || !v.Known {
			break
		}
	}
	return v
}

func (o Option[R]) holds(c Call) answer {
	v := o.place(c)
	switch {
	case !v.Present && v.Known:
		return no
	case v.Present && o.Type == CallableType && o.only && v.Type == "":
		for _, at := range o.At {
			c.Assume(at)
		}
		return no
	case v.Present && o.Type != "":
		return v.has(o.Type)
	case v.Present && o.Is == nil && o.pattern == nil:
		on := yes
		for _, off := range o.Not {
			on = min(on, yes-off.selects(v))
		}
		return on
	case !v.Present:
		return maybe
	case o.pattern != nil && !v.Known:
		return maybe
	case o.pattern != nil:
		if v.Constant.Form == "text" && o.pattern.MatchString(v.Constant.Text) {
			return yes
		}
		return no
	}
	out := no
	for _, is := range o.Is {
		out = max(out, is.selects(v))
	}
	return out
}

// has reports whether a value is of a type. A failure is of no other type.
func (v Value) has(want ArgumentType) answer {
	switch {
	case want == FailureType:
		return settled[v.Failure]
	case v.Failure == Is || v.Type != "" && v.Type != want:
		return no
	case v.Failure == Open || v.Type == "":
		return maybe
	}
	return yes
}

// rowType is implemented by both kinds of row.
type rowType[R any] interface {
	*R
	validate(*docload.Node) error
	takes() *Takes
	options() []Option[R]
	receiver() Receiver
}

// fitting gives the alternatives of one name that a call can mean, and whether
// one of them fits for certain. Of two that do, the more exact one is meant.
func fitting[R any, P rowType[R]](alternatives []*R, c Call) (fit []*R, sure bool) {
	var certain []*R
	for _, r := range alternatives {
		if P(r).takes().fits(c) == yes {
			certain = append(certain, r)
		}
	}
	for _, r := range alternatives {
		switch P(r).takes().fits(c) {
		case maybe:
			fit = append(fit, r)
		case yes:
			if !slices.ContainsFunc(certain, func(o *R) bool { return o != r && P(o).takes().beats(P(r).takes()) }) {
				fit = append(fit, r)
			}
		}
	}
	return fit, certain != nil
}

// choose gives the row for one call: the alternatives that fit, with their
// options applied. It names the fields that the source leaves open or on which
// the rows differ, and leaves them empty, but for the operands that all have. It is nil if no row fits. If one row
// is left and it only may fit, the call can be an overload that the table does
// not list, and everything it says is unknown. names holds the alternatives of
// the name in each table that has it.
func choose[R any, P rowType[R]](names [][]*R, c Call) (*R, []string) {
	var fit []*R
	open := map[string]bool{}
	sure := false
	for _, alternatives := range names {
		rows, certain := fitting[R, P](alternatives, c)
		sure = sure || certain
		for _, r := range rows {
			r, unknown := apply[R, P](r, c.by(P(r).takes()))
			fit = append(fit, r)
			for _, key := range unknown {
				open[key] = true
			}
		}
	}
	if fit == nil {
		return nil, nil
	}
	out := *fit[0]
	var unknown []string
	placed := P(&out).takes()
	moved := slices.ContainsFunc(fit, func(r *R) bool { return !P(r).takes().places(placed, c.Labels) })
	if moved {
		open["subject"], open["operands"] = true, true
	}
	for _, f := range fields[R]() {
		key, at := f.key, f.at
		f := reflect.ValueOf(&out).Elem().FieldByIndex(at)
		differs := slices.ContainsFunc(fit, func(r *R) bool {
			return !reflect.DeepEqual(f.Interface(), reflect.ValueOf(r).Elem().FieldByIndex(at).Interface())
		})
		switch {
		case key == "takes": // only the names still say where the operands are
			f.SetZero()
			if placed != nil && placed.Names != nil {
				f.Set(reflect.ValueOf(&Takes{Names: placed.Names}))
			}
		case key == "options": // they have been used
			f.SetZero()
		case differs || open[key] || !sure && len(fit) == 1 && !f.IsZero():
			unknown = append(unknown, key)
			if key != "operands" || moved || !sure && len(fit) == 1 {
				f.SetZero()
				continue
			}
			var others []reflect.Value
			for _, r := range fit[1:] {
				others = append(others, reflect.ValueOf(r).Elem().FieldByIndex(at))
			}
			shared(f, others)
		}
	}
	if open["options"] {
		unknown = append(unknown, "options")
	}
	return &out, unknown
}

// apply returns r with the options that hold, and the fields that depend on one
// that may hold or on two that disagree. Of open operands it leaves those that
// stay whatever holds.
func apply[R any, P rowType[R]](r *R, c Call) (*R, []string) {
	out := *r
	var unknown []string
	for _, f := range fields[R]() {
		key, at := f.key, f.at
		field := func(r *R) reflect.Value { return reflect.ValueOf(r).Elem().FieldByIndex(at) }
		var set *R
		var others []reflect.Value
		for _, want := range []answer{yes, maybe} {
			for _, o := range P(r).options() {
				if !slices.Contains(o.sets, key) || o.holds(c) != want {
					continue
				}
				now := r
				if set != nil {
					now = set
				}
				same := reflect.DeepEqual(field(o.row).Interface(), field(now).Interface())
				if want == yes && set == nil {
					set = o.row
				} else if !same {
					others = append(others, field(o.row))
				}
			}
		}
		if set != nil {
			field(&out).Set(field(set))
		}
		if others != nil {
			unknown = append(unknown, key)
			if key == "operands" {
				shared(field(&out), others)
			}
		}
	}
	if untyped(P(r).options(), c) {
		unknown = append(unknown, "options")
	}
	return &out, unknown
}

// shared leaves in a list what each of the others has too.
func shared(list reflect.Value, others []reflect.Value) {
	out := reflect.Zero(list.Type())
	for _, x := range list.Seq2() {
		if !slices.ContainsFunc(others, func(o reflect.Value) bool {
			for _, y := range o.Seq2() {
				if reflect.DeepEqual(x.Interface(), y.Interface()) {
					return false
				}
			}
			return true
		}) {
			out = reflect.Append(out, x)
		}
	}
	list.Set(out)
}

// untyped reports whether an argument that is chosen by its type has none that
// an option names.
func untyped[R any](options []Option[R], c Call) bool {
	for _, o := range options {
		if o.Type == "" || o.only || o.holds(c) != no {
			continue
		}
		same := func(x Option[R]) bool { return x.Type != "" && slices.Equal(x.At, o.At) && x.holds(c) != no }
		if o.place(c).Present && !slices.ContainsFunc(options, same) {
			return true
		}
	}
	return false
}

// rowField is the key and the place of a field of a row.
type rowField struct {
	key string
	at  []int
}

var rowFields sync.Map // of each type of row, since every row that is chosen needs them

// fields lists the fields of a row in order.
func fields[R any]() []rowField {
	t := reflect.TypeFor[R]()
	if known, ok := rowFields.Load(t); ok {
		return known.([]rowField)
	}
	var out []rowField
	for _, f := range reflect.VisibleFields(t) {
		if key, _, _ := strings.Cut(f.Tag.Get("doc"), ","); key != "" {
			out = append(out, rowField{key, f.Index})
		}
	}
	rowFields.Store(t, out)
	return out
}

// decodeRow reads a row and the row that each of its options gives.
func decodeRow[R any, P rowType[R]](n *docload.Node) (*R, error) {
	r := new(R)
	if err := docload.Into(n, r); err != nil {
		return nil, err
	}
	if err := P(r).validate(n); err != nil {
		return nil, err
	}
	if t := P(r).takes(); t != nil && t.Count != nil && slices.Max(t.Count) < len(t.Types) {
		return nil, n.Errorf("takes has types for more arguments than it counts")
	}
	if t := P(r).takes(); t != nil && slices.Contains(t.Types, FailureType) {
		return nil, n.Errorf("only an option asks whether an argument is a failure")
	}
	if t := P(r).takes(); t != nil && t.Names != nil {
		if len(slices.Compact(slices.Sorted(slices.Values(t.Names)))) != len(t.Names) || len(t.Names) < len(t.Types) {
			return nil, n.Errorf("names holds every parameter once")
		}
	}
	if err := groups[R, P](r, n); err != nil {
		return nil, err
	}
	options := P(r).options()
	plain := &docload.Node{Span: n.Span, Object: map[string]*docload.Node{}}
	for key, v := range n.Object {
		if key != "options" {
			plain.Object[key] = v
		}
	}
	for i, o := range options {
		if o.Is != nil && o.Type != "" || o.Matches != "" && (o.Is != nil || o.Type != "") || o.Type == AnyType || o.Type == MatcherType || o.Type == NoArgument {
			return nil, o.Then.Errorf("an option asks for values, for one type or for a pattern")
		}
		asks := o.Is != nil || o.Type != "" || o.Matches != ""
		if o.Not != nil && asks {
			return nil, o.Then.Errorf("not belongs to an option that any other value selects")
		}
		if o.Not == nil && !asks && slices.ContainsFunc(o.At, func(at Source) bool { return at.From == "argument" }) {
			return nil, o.Then.Errorf("an option on an argument lists under not the values that switch it off")
		}
		if o.Matches != "" {
			pattern, err := regexp.Compile(o.Matches)
			if err != nil {
				return nil, n.Errorf("matches: %v", err)
			}
			options[i].pattern = pattern
		}
		if !o.Then.IsObject() {
			return nil, o.Then.Errorf("then holds the fields that the option changes")
		}
		for _, key := range []string{"options", "takes", "receiver", "result_type"} {
			if v, ok := o.Then.Field(key); ok {
				return nil, v.Errorf("an option cannot change %s", key)
			}
		}
		set, err := decodeRow[R, P](replace(plain, o.Then))
		if err != nil {
			return nil, err
		}
		options[i].row, options[i].sets = set, o.Then.Keys()
		options[i].only = o.Type == CallableType && !slices.ContainsFunc(options, func(x Option[R]) bool {
			return x.Type != "" && x.Type != o.Type && slices.Equal(x.At, o.At)
		})
	}
	return r, nil
}

// groups finds the group of each matcher that an alternative takes.
func groups[R any, P rowType[R]](r *R, n *docload.Node) error {
	t := P(r).takes()
	if t == nil || !slices.Contains(t.Types, MatcherType) {
		return nil
	}
	t.groups = map[int]string{}
	if row, ok := any(r).(*CheckRow); ok {
		for _, o := range row.Operands {
			for _, at := range o.At {
				if o.Group != "" && at.From == "argument" && at.Label == "" {
					t.groups[at.Position] = o.Group
				}
			}
		}
	}
	for i, want := range t.Types {
		if want == MatcherType && t.groups[i] == "" {
			return n.Errorf("a matcher in takes needs an operand there that names its group")
		}
	}
	return nil
}

// replace returns n with the keys that over states.
func replace(n, over *docload.Node) *docload.Node {
	out := &docload.Node{Span: over.Span, Object: map[string]*docload.Node{}}
	for _, from := range []*docload.Node{n, over} {
		for key, v := range from.Object {
			out.Object[key] = v
		}
	}
	return out
}

// decodeRows reads the rows of a table by name. A list holds alternatives, and a
// text is the name of the row that this one repeats.
func decodeRows[R any, P rowType[R]](n *docload.Node) (map[string][]*R, error) {
	if !n.IsObject() {
		return nil, n.Errorf("expected rows by name")
	}
	out := map[string][]*R{}
	same := map[string]string{}
	for _, name := range n.Keys() {
		if other, ok := n.Object[name].Text(); ok {
			same[name] = other
			continue
		}
		alternatives := []*docload.Node{n.Object[name]}
		if n.Object[name].IsList() {
			alternatives = n.Object[name].List
		}
		for _, x := range alternatives {
			r, err := decodeRow[R, P](x)
			if err != nil {
				return nil, err
			}
			if len(alternatives) > 1 && P(r).takes() == nil {
				return nil, x.Errorf("an alternative needs takes")
			}
			out[name] = append(out[name], r)
		}
	}
	for name, other := range same {
		if _, ok := same[other]; ok || n.Object[other] == nil {
			return nil, n.Object[name].Errorf("%q is not a row of this table", other)
		}
		out[name] = out[other]
	}
	return out, nil
}
