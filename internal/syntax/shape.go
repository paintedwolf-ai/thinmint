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

const modifiers = " async generator static abstract private public const"

// The node set. In a part, * is a list, ! is required and :k allows only the
// kind k. An attribute without values is a flag, and =text takes any text.
var shapes = parseShapes(map[Kind][2]string{
	Module:     {"items*", "name=text"},
	Import:     {"path names*:entry", "external reexport space=type form=named|whole|loaded|wildcard"},
	Function:   {"annotations*:annotation receiver:parameter type_parameters*:parameter parameters*:parameter result body", "name=text space=macro access=crate|restricted own_self" + modifiers},
	Class:      {"annotations*:annotation type_parameters*:parameter bases* underlying extends:type parameters*:parameter members*", "name=text space=value|members|type|open scope=self form=class|interface|enum|alias|namespace|extension external" + modifiers},
	Field:      {"annotations*:annotation type value getter setter", "name=text" + modifiers},
	Parameter:  {"annotations*:annotation target type default", "member variadic=list|map by=value|reference|mutable_reference|name|position"},
	Annotation: {"value!", "target=declaration|enclosing"},

	Block:    {"items*", "label=text discards_tail"},
	Binding:  {"type values* targets*!", "declares static removes scope=block|function|module|enclosing constant shared_mutable typed_order op=operator gives=before|after"},
	Branch:   {"subject arms*:arm", "breakable binds_after order=written|any decided=run|build"},
	Arm:      {"build patterns*:pattern test body!", "falls"},
	Loop:     {"init* over test target body step* otherwise", "form=each|while|forever tests=before|after binds=default|key label=text async"},
	Exit:     {"value cause", "form=return|throw|break|continue label=text"},
	Try:      {"body! handlers*:handler otherwise finally", ""},
	Handler:  {"types* target body!", ""},
	Resource: {"items* body!", "async"},
	Defer:    {"body!", ""},
	Yield:    {"value", "form=one|each"},

	Call:          {"callee type_arguments* arguments*:argument", "form=plain|construct|element|macro optional closed"},
	Argument:      {"value! pattern:pattern test", "label=text spread=list|map"},
	Lambda:        {"name:name parameters*:parameter result body!", "value=last|explicit others=copy own_self parameters_only" + modifiers},
	Member:        {"object name!", "static optional closed"},
	Index:         {"object! keys*!", "optional closed view=range|list"},
	Name:          {"", "text=text space=value|type|macro|attribute|keyword"},
	Literal:       {"", "form=text|bytes|number|bool|null|pattern value=text number=integer|real|character|imaginary type=text complete"},
	Template:      {"parts* tag", ""},
	Collection:    {"type entries*:entry", "form=list|map|set|tuple|record"},
	Entry:         {"key value!", "spread=list|map space=type computed"},
	OperatorNode:  {"operands*!", "ops=operator view=array"},
	Conversion:    {"value! type pattern:pattern spec", "form=cast|checked|present|test|format erased"},
	Range:         {"from to step", "inclusive"},
	Comprehension: {"clauses* entry:entry", "form=list|map|set|lazy"},
	Await:         {"value!", ""},
	Spawn:         {"body!", ""},

	Pattern: {"parts* type value", "form=any|bind|value|list|record|type|alternatives op=eq|same name=text"},
	Type:    {"name arguments*", "nullable space=value form=named|list|array|map|tuple|record|function|pointer|channel|union|intersection"},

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
