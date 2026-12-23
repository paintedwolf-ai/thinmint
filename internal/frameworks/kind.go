package frameworks

import "slices"

// Kind is what a check requires of its subject. The set is closed.
type Kind string

const (
	Equal       Kind = "equal"
	NotEqual    Kind = "not_equal"
	Identity    Kind = "identity"
	Nonidentity Kind = "nonidentity"
	Truthy      Kind = "truthy"
	Falsy       Kind = "falsy"
	Absent      Kind = "absent"
	Present     Kind = "present"
	Empty       Kind = "empty"
	Nonempty    Kind = "nonempty"
	Lt          Kind = "lt"
	Ge          Kind = "ge"
	Le          Kind = "le"
	Gt          Kind = "gt"
	Within      Kind = "within"
	Outside     Kind = "outside"
	Contains    Kind = "contains"
	Excludes    Kind = "excludes"
	HasKey      Kind = "has_key"
	LacksKey    Kind = "lacks_key"
	OneOf       Kind = "one_of"
	NoneOf      Kind = "none_of"
	Subset      Kind = "subset"
	Superset    Kind = "superset"
	Prefix      Kind = "prefix"
	Suffix      Kind = "suffix"
	Pattern     Kind = "pattern"
	Type        Kind = "type"
	Variant     Kind = "variant"
	Predicate   Kind = "predicate"
	Throws      Kind = "throws"
	EndsProcess Kind = "ends_process"
	Interaction Kind = "interaction"
	Snapshot    Kind = "snapshot"
	Unmodeled   Kind = "unknown" // a check that can fail, of which no more is known
)

// opposites pairs the kinds that negation exchanges. The others have none.
var opposites = [][2]Kind{
	{Equal, NotEqual}, {Identity, Nonidentity}, {Truthy, Falsy}, {Absent, Present}, {Empty, Nonempty},
	{Lt, Ge}, {Le, Gt}, {Within, Outside}, {Contains, Excludes}, {HasKey, LacksKey}, {OneOf, NoneOf},
}

var unpaired = []Kind{Subset, Superset, Prefix, Suffix, Pattern, Type, Variant, Predicate, Throws, EndsProcess, Interaction, Snapshot, Unmodeled}

// Values lists every kind.
func (Kind) Values() []string {
	var out []string
	for _, p := range opposites {
		out = append(out, string(p[0]), string(p[1]))
	}
	for _, k := range unpaired {
		out = append(out, string(k))
	}
	return out
}

// Negate returns the kind that accepts what k rejects. It is false if there is
// none, and the check then stays as it is and is marked negated.
func (k Kind) Negate() (Kind, bool) {
	for _, p := range opposites {
		if k == p[0] {
			return p[1], true
		}
		if k == p[1] {
			return p[0], true
		}
	}
	return k, false
}

// Ordered reports whether NaN is on neither side of the kind, so that what k
// rejects is more than its opposite accepts.
func (k Kind) Ordered() bool {
	return slices.Contains([]Kind{Lt, Le, Gt, Ge, Within, Outside}, k)
}

// Comparison says how a check matches elements or values, where that is not by
// the equality of the language.
type Comparison string

// Values lists every comparison.
func (Comparison) Values() []string {
	return []string{"loose", "close", "ignores_case", "ignores_space", "ignores_order", "in_order", "parsed", "normalized", "deep", "partial", "ignores_absent", "same_type", "same_size", "identical", "own", "method", "elements", "culture"}
}

// ArgumentType limits an operand to arguments of one established type.
type ArgumentType string

const (
	// AnyType accepts every argument.
	AnyType ArgumentType = "any"
	// CallableType is a function.
	CallableType ArgumentType = "callable"
	// FailureType is a class of the failure types, or an instance of one. Only an
	// option asks for it.
	FailureType ArgumentType = "failure"
	// MatcherType is a value with a row in the group that the operand at its place
	// names, or one that holds such a value.
	MatcherType ArgumentType = "matcher"
	// NoArgument is a parameter without an argument. Only an alternative asks for
	// it.
	NoArgument ArgumentType = "none"
)

// Values lists every argument type.
func (ArgumentType) Values() []string {
	return []string{"text", "integer", "real", "callable", "pattern", "class", "object", "list", "bool", "matcher", "failure", "any", "none"}
}
