package syntax

import (
	"slices"
	"strings"
)

// part says what a kind may hold in one of its parts.
type part struct {
	name     Part
	many     bool
	required bool
	kind     Kind // the only kind allowed, apart from opaque and loss
}

// takes allows what a file may hold anywhere: source that was not modeled and,
// in a list, a branch that the build decides.
func (p part) takes(d *Draft) bool {
	return p.kind == "" || d.Kind == p.kind || d.Kind == Opaque || d.Kind == Loss || p.many && d.conditional()
}

type shape struct {
	parts []part // in the order they are evaluated
	flags []Flag
	attrs map[Attr][]string // the values allowed, nil for any text
}

const modifiers = " async generator static abstract override open private public lazy test_only const"

// The node set. In a part, * is a list, ! is required and :k allows only the
// kind k. An attribute without values is a flag, and =text takes any text.
var shapes = parseShapes(map[Kind][2]string{
	Module:     {"items*", "name=text"},
	Import:     {"path names*:entry", "reexport everywhere space=type form=named|whole|loaded|wildcard|static"},
	Function:   {"annotations*:annotation receiver:parameter type_parameters*:parameter parameters*:parameter result body", "name=text space=macro own_self" + modifiers},
	Class:      {"annotations*:annotation type_parameters*:parameter bases* underlying extends:type parameters*:parameter members*", "name=text form=class|interface|enum|object|alias|namespace|extension unscoped copied equal_members external" + modifiers},
	Field:      {"annotations*:annotation type value getter setter", "name=text delegated" + modifiers},
	Parameter:  {"annotations*:annotation target type default", "label=text member variadic=list|map by=value|reference|name|position"},
	Annotation: {"value!", "target=declaration|enclosing"},

	Block:    {"items*", "label=text"},
	Binding:  {"type values* targets*!", "declares static removes scope=block|function|module|enclosing constant delegated typed_order op=operator gives=before|after"},
	Branch:   {"subject arms*:arm", "breakable binds_after must_match label=text order=written|any decided=run|build"},
	Arm:      {"build patterns*:pattern test body!", "falls"},
	Loop:     {"init* over test target body step* otherwise", "form=each|while|until|forever tests=before|after binds=default|key label=text async"},
	Exit:     {"value cause", "form=return|throw|break|continue label=text leaves=function|lambda"},
	Try:      {"body! handlers*:handler otherwise finally", ""},
	Handler:  {"types* target test body!", ""},
	Resource: {"items* body!", "async"},
	Defer:    {"body!", "until=block|function"},
	Yield:    {"value", "form=one|each"},

	Call:          {"callee type_arguments* arguments*:argument block", "form=plain|construct|element|macro optional closed forwards"},
	Argument:      {"value! pattern:pattern test", "label=text spread=list|map"},
	Lambda:        {"name:name captures*:entry parameters*:parameter result body!", "value=last|explicit returns=self|enclosing others=copy|reference own_self parameters_only" + modifiers},
	Member:        {"object name!", "static optional closed callable"},
	Index:         {"object! keys*!", "optional closed"},
	Name:          {"", "callable text=text space=value|type|macro|instance|global|keyword"},
	Literal:       {"", "form=text|bytes|number|bool|null|pattern|symbol value=text number=integer|real|character|imaginary|decimal type=text complete"},
	Template:      {"parts* tag", "form=text|pattern|symbol"},
	Collection:    {"type entries*:entry", "form=list|map|set|tuple|record"},
	Entry:         {"key value!", "spread=list|map by=reference|copy space=function|type|value"},
	OperatorNode:  {"operands*!", "ops=operator"},
	Conversion:    {"value! type pattern:pattern spec", "form=cast|checked|present|test|format erased"},
	Range:         {"from to step", "inclusive"},
	Comprehension: {"clauses* entry:entry", "form=list|map|set|lazy"},
	Await:         {"value!", ""},
	Spawn:         {"body!", ""},

	Pattern: {"parts* type value", "form=any|bind|value|list|record|type|alternatives|all|not|present op=eq|ne|same|loose_eq|lt|le|gt|ge|in|matches name=text"},
	Type:    {"name arguments*", "nullable form=named|list|array|map|tuple|record|function|pointer|reference|channel|union|intersection"},

	Opaque: {"inside*", "reason=text complete jumps"},
	Loss:   {"inside*", "form=error|missing"},
})

func parseShapes(in map[Kind][2]string) map[Kind]shape {
	out := map[Kind]shape{}
	for kind, text := range in {
		s := shape{attrs: map[Attr][]string{}}
		for _, w := range strings.Fields(text[0]) {
			p := part{}
			w, only, _ := strings.Cut(w, ":")
			p.kind = Kind(only)
			w, p.required = strings.CutSuffix(w, "!")
			w, p.many = strings.CutSuffix(w, "*")
			p.name = Part(w)
			s.parts = append(s.parts, p)
		}
		s.parts = append(s.parts, part{name: PartUnread, many: true})
		for _, w := range strings.Fields(text[1]) {
			name, values, valued := strings.Cut(w, "=")
			switch {
			case !valued:
				s.flags = append(s.flags, Flag(name))
			case values == "text":
				s.attrs[Attr(name)] = nil
			case values == "operator":
				for _, op := range Operators {
					s.attrs[Attr(name)] = append(s.attrs[Attr(name)], string(op))
				}
			default:
				s.attrs[Attr(name)] = strings.Split(values, "|")
			}
		}
		out[kind] = s
	}
	return out
}

// Parts lists the parts of a kind in the order they are evaluated.
func (k Kind) Parts() []Part {
	var out []Part
	for _, p := range shapes[k].parts {
		out = append(out, p.name)
	}
	return out
}

func (s shape) part(name Part) (part, bool) {
	i := slices.IndexFunc(s.parts, func(p part) bool { return p.name == name })
	if i < 0 {
		return part{}, false
	}
	return s.parts[i], true
}

// accepts reports whether the attribute may have the value. Only ops takes a
// list, written with spaces.
func (s shape) accepts(name Attr, value string) bool {
	values, ok := s.attrs[name]
	if !ok || values == nil {
		return ok
	}
	fields := []string{value}
	if name == AttrOps {
		fields = strings.Fields(value)
	}
	return len(fields) > 0 && !slices.ContainsFunc(fields, func(v string) bool { return !slices.Contains(values, v) })
}
