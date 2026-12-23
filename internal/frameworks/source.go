package frameworks

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Source says where a call holds something. In a table it is a word, such as
// block, or a place with its value, such as {argument: 1}.
type Source struct {
	From     string   // argument, rest, type_argument, link, value or one of sourceWords
	Position int      // for argument, rest and type_argument
	Label    string   // for argument and link, instead of a position
	Value    Constant // for value
	Member   string   // for argument: this member of an object that is written there
	Applied  bool     // the arguments after this one are passed to it
	Several  bool     // for rest, every argument from the position on, and not the statements that follow
	Called   bool     // it is called if it is a function, and is a value if not
}

var sourceWords = []string{"receiver", "block", "rest", "none", "stream", "labeled", "assigned"}

// DecodeDoc reads a source from a table.
func (s *Source) DecodeDoc(n *docload.Node) error {
	if word, ok := n.Text(); ok {
		if !slices.Contains(sourceWords, word) {
			return n.Errorf("%q is not one of %s", word, strings.Join(sourceWords, ", "))
		}
		s.From = word
		return nil
	}
	if !n.IsObject() {
		return n.Errorf("expected a source")
	}
	for _, key := range n.Keys() {
		v := n.Object[key]
		if key == "applied" {
			if word, ok := v.Text(); ok && word == "known" {
				s.Called = true
			} else if err := docload.Into(v, &s.Applied); err != nil {
				return err
			}
			continue
		}
		if key == "member" {
			if s.Member, _ = v.Text(); s.Member == "" {
				return v.Errorf("a member has a name")
			}
			continue
		}
		if s.From != "" {
			return v.Errorf("a source is one place, and this has %q and %q", s.From, key)
		}
		if err := s.place(key, v); err != nil {
			return err
		}
	}
	if s.From == "" || (s.Applied || s.Called || s.Member != "") && s.From != "argument" {
		return n.Errorf("only an argument can be applied or have a member")
	}
	if (s.Applied || s.Called) && s.Member != "" {
		return n.Errorf("a member is not applied to the arguments after it")
	}
	return nil
}

func (s *Source) place(key string, v *docload.Node) error {
	s.From = key
	label, labeled := v.Text()
	position, counted := v.Count()
	switch {
	case labeled && (key == "argument" || key == "link"):
		s.Label = label
	case counted && (key == "argument" || key == "rest" || key == "type_argument"):
		s.Position, s.Several = position, key == "rest"
	case key == "value":
		if v.IsObject() {
			return v.Errorf("only an option asks for a constant by name")
		}
		return s.Value.DecodeDoc(v)
	default:
		return v.Errorf("%q does not name a place in a call this way", key)
	}
	return nil
}

// Receiver is what a block runs on, so that its members have bare names there: a
// value of a type that the row names, or what stands at a place of the call.
type Receiver struct {
	Type string // a full name
	At   Source
}

// DecodeDoc reads the full name of a type, the word receiver or a place.
func (r *Receiver) DecodeDoc(n *docload.Node) error {
	word, isText := n.Text()
	if isText && !slices.Contains(sourceWords, word) {
		r.Type = word
		return nil
	}
	if err := r.At.DecodeDoc(n); err != nil {
		return err
	}
	if !slices.Contains([]string{"receiver", "argument", "type_argument"}, r.At.From) || r.At.Applied || r.At.Called {
		return n.Errorf("a block runs on the receiver of the call, an argument or a type argument")
	}
	return nil
}

// Operand is an input of a row with its role. A number or label alone is an
// argument: {expected: 0}.
type Operand struct {
	Role     Role
	At       []Source // the first one present is used
	Type     ArgumentType
	Pattern  bool     // the same source read as a pattern
	Refers   bool     // a text that names a declaration
	Group    string   // of a matcher, or of the arguments of a call: the group of matchers it can be
	Included *bool    // of a bound: whether the bound itself is inside
	Unit     string   // of a tolerance: absolute, relative, places or ulps
	Default  Constant // the documented value when the argument is left out
	Format   string   // the codec that reads the names inside a format text
	Counts   string   // of a count: least or most, or exactly if empty
	Path     bool     // of a key: a text that names a key inside a key, with dots
}

// Role says what a check does with an operand. The set is closed.
type Role string

const (
	AsExpected  Role = "expected"
	AsTolerance Role = "tolerance"
	AsMessage   Role = "message"
	AsFailure   Role = "failure"
	AsBound     Role = "bound"
	AsCondition Role = "condition"
	AsHandler   Role = "handler"
	AsMatcher   Role = "matcher"
	AsOperator  Role = "operator"
	AsPredicate Role = "predicate"
	AsArguments Role = "arguments"
	AsCall      Role = "call"
	AsHandle    Role = "handle"
	AsKey       Role = "key"
	AsCount     Role = "count"
	AsPosition  Role = "position"
	AsLimit     Role = "limit"
	AsResult    Role = "result" // what a double is set to give
)

// Values lists every role.
func (Role) Values() []string {
	return []string{string(AsExpected), string(AsTolerance), string(AsMessage), string(AsFailure), string(AsBound), string(AsCondition), string(AsHandler), string(AsMatcher), string(AsOperator), string(AsPredicate), string(AsArguments), string(AsCall), string(AsHandle), string(AsKey), string(AsCount), string(AsPosition), string(AsLimit), string(AsResult)}
}

// DecodeDoc reads an operand from a table.
func (o *Operand) DecodeDoc(n *docload.Node) error {
	if !n.IsObject() {
		return n.Errorf("expected a role and a source")
	}
	for _, key := range n.Keys() {
		v := n.Object[key]
		var err error
		switch {
		case key == "type":
			if err = docload.Into(v, &o.Type); err == nil && o.Type == FailureType {
				err = v.Errorf("only an option asks whether an argument is a failure")
			}
		case key == "pattern":
			err = docload.Into(v, &o.Pattern)
		case key == "counts":
			if o.Counts, _ = v.Text(); !slices.Contains([]string{"exactly", "least", "most"}, o.Counts) {
				err = v.Errorf("a count is exactly, least or most")
			}
		case key == "path":
			err = docload.Into(v, &o.Path)
		case key == "group":
			err = docload.Into(v, &o.Group)
		case key == "included":
			o.Included = new(bool)
			err = docload.Into(v, o.Included)
		case key == "unit":
			if o.Unit, _ = v.Text(); !slices.Contains([]string{"absolute", "relative", "places", "ulps"}, o.Unit) {
				err = v.Errorf("a unit is absolute, relative, places or ulps")
			}
		case key == "default":
			err = docload.Into(v, &o.Default)
		case key == "refers":
			word, _ := v.Text()
			if o.Refers = word == "declaration"; !o.Refers {
				err = v.Errorf("a text can only refer to a declaration")
			}
		case key == "format":
			if err = docload.Into(v, &o.Format); err == nil && !syntax.IsCodec(o.Format) {
				err = v.Errorf("there is no codec %q", o.Format)
			}
		case !slices.Contains(o.Role.Values(), key):
			err = v.Errorf("%q is not one of %s", key, strings.Join(o.Role.Values(), ", "))
		case o.Role != "":
			err = v.Errorf("an operand has one role, and this has %q and %q", o.Role, key)
		default:
			o.Role = Role(key)
			err = o.source(v)
		}
		if err != nil {
			return err
		}
	}
	switch {
	case o.Role == "":
		return n.Errorf("an operand needs a role")
	case o.Type == AnyType:
		return n.Errorf("an operand without a type takes any")
	case o.Type == MatcherType:
		return n.Errorf("the role matcher takes a matcher")
	case o.Default.Form == "name":
		return n.Errorf("only an option asks for a constant by name")
	case o.Role == AsTolerance && o.Default.Form != "" && !o.Default.number():
		return n.Errorf("the default of a tolerance is a number")
	case o.Role != AsCount && o.Counts != "":
		return n.Errorf("counts belongs to a count")
	case o.Role != AsKey && o.Path:
		return n.Errorf("path belongs to a key")
	case !slices.Contains([]Role{AsMatcher, AsArguments, AsCall}, o.Role) && o.Group != "", o.Role != AsBound && o.Included != nil, o.Role != AsTolerance && o.Unit != "":
		return n.Errorf("group belongs to a matcher, arguments or a call, included to a bound and unit to a tolerance")
	}
	return nil
}

func (o *Operand) source(v *docload.Node) error {
	places := []*docload.Node{v}
	if v.IsList() {
		places = v.List
	}
	if slices.ContainsFunc(places, isPosition) && slices.ContainsFunc(places, isLabel) {
		return v.Errorf("names in takes gives the position of a label")
	}
	for _, v := range places {
		var at Source
		var err error
		word, text := v.Text()
		if _, counted := v.Count(); counted || text && !slices.Contains(sourceWords, word) {
			err = at.place("argument", v)
		} else {
			err = at.DecodeDoc(v)
		}
		if err != nil {
			return err
		}
		o.At = append(o.At, at)
	}
	return nil
}

func isPosition(n *docload.Node) bool { _, ok := n.Count(); return ok }

func isLabel(n *docload.Node) bool {
	word, ok := n.Text()
	return ok && !slices.Contains(sourceWords, word)
}

// Target is the binding that a double replaces: what a dotted path names, or a
// member of an object.
type Target struct {
	Path           Source
	Object, Member Source
}

// DecodeDoc reads a source, or an object and a member.
func (t *Target) DecodeDoc(n *docload.Node) error {
	if n.Object["object"] == nil {
		return t.Path.DecodeDoc(n)
	}
	for key, at := range map[string]*Source{"object": &t.Object, "member": &t.Member} {
		v := n.Object[key]
		if v == nil {
			return n.Errorf("an object and a member are replaced together")
		}
		var o Operand
		if err := o.source(v); err != nil {
			return err
		}
		if len(o.At) != 1 {
			return v.Errorf("expected one source")
		}
		*at = o.At[0]
	}
	if len(n.Object) != 2 {
		return n.Errorf("only an object and a member say what is replaced")
	}
	return nil
}
