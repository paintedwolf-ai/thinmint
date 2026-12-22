package frameworks

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// CheckRow is what a name does to a value or a test: a check, a step of a
// chain, or another effect.
type CheckRow struct {
	Effect    string       `doc:"effect,required" oneof:"check step failure skip output double wildcard ambient scoped_state snapshot protects none size text message quantifier reversible nullable pure completes waits"`
	Kind      Kind         `doc:"kind"`
	Compares  []Comparison `doc:"compares"`
	Proper    bool         `doc:"proper"`
	Whole     bool         `doc:"whole"`                                        // for pattern: it matches all of the text
	Syntax    string       `doc:"syntax" oneof:"regex wildcard"`                // for pattern
	TypeMatch string       `doc:"accepts_type" oneof:"exact subtype supertype"` // for type
	Boxes     bool         `doc:"boxes"`                                        // for type: a primitive has the type of its wrapper
	Nulls     []string     `doc:"nulls" oneof:"null undefined"`

	Subject  []Source  `doc:"subject"` // the first one present is used
	View     string    `doc:"view" oneof:"message size type text status file"`
	Use      string    `doc:"use" oneof:"value must_fail must_not_fail must_end must_have holds_checks"`
	Has      string    `doc:"has" oneof:"output symbol change time result warning"` // for must_have
	Operands []Operand `doc:"operands"`

	Failure   string `doc:"failure" oneof:"throw record end_function end_test end_process unknown"`
	Throws    string `doc:"throws"` // the full name of the type that is thrown
	Block     string `doc:"block" oneof:"function inline"`
	Evaluated string `doc:"evaluated" oneof:"run compile"`

	Negates string   `doc:"negates" oneof:"next rest"`
	Negated string   `doc:"negated" oneof:"each"` // for contains: when negated, none of the values is present
	Settles string   `doc:"settles" oneof:"value failure"`
	Joins   string   `doc:"joins" oneof:"and or"`
	Returns string   `doc:"returns" oneof:"chain subject failure matched nothing holder passed"`
	Yields  string   `doc:"yields"` // the chain that continues here
	Words   []string `doc:"words"`  // links that pass the subject on

	SkipWhen   string   `doc:"skip_when" oneof:"true false unknown"`
	Accepts    []string `doc:"accepts"` // the failure types that protects handles
	CallsBack  string   `doc:"calls_back" oneof:"once each when"`
	Constrains string   `doc:"constrains" oneof:"count some none ended"`

	Replaces *Source `doc:"replaces"`
	During   string  `doc:"during" oneof:"block test until open"`
	Ends     string  `doc:"ends" oneof:"this all"`
	Original string  `doc:"original" oneof:"called not_called by"`
	Sets     string  `doc:"sets" oneof:"value once implementation failure"`

	Takes   *Takes             `doc:"takes"`   // for one of several alternatives
	Options []Option[CheckRow] `doc:"options"` // what other arguments change
}

// raises fills in the type that a failing check throws, where the row and its
// options do not say.
func (r *CheckRow) raises(name string) {
	if r.Failure == "throw" && r.Throws == "" {
		r.Throws = name
	}
	for i, o := range r.Options {
		o.row.raises(name)
		if slices.Contains(o.sets, "failure") && !slices.Contains(o.sets, "throws") {
			r.Options[i].sets = append(slices.Clone(o.sets), "throws")
		}
	}
}

func (r *CheckRow) takes() *Takes               { return r.Takes }
func (r *CheckRow) options() []Option[CheckRow] { return r.Options }

func (r *CheckRow) validate(n *docload.Node) error {
	matches := slices.ContainsFunc(r.Operands, func(o Operand) bool { return o.Role == "matcher" })
	var bounds []Operand
	for _, o := range r.Operands {
		if o.Role == "bound" && (r.Kind == Within || r.Kind == Outside || o.Included != nil) {
			bounds = append(bounds, o)
		}
	}
	switch {
	case r.Effect == "check" && r.Kind == "" && r.Use == "" && r.Constrains == "" && !matches:
		return n.Errorf("a check needs a kind, a use, a matcher or what it constrains")
	case r.Effect != "check" && r.Kind != "":
		return n.Errorf("only a check has a kind")
	case r.Kind != Pattern && (r.Whole || r.Syntax != ""):
		return n.Errorf("whole and syntax belong to kind: pattern")
	case r.Kind != Type && r.TypeMatch != "":
		return n.Errorf("accepts_type belongs to kind: type")
	case r.Kind != Type && r.Boxes:
		return n.Errorf("boxes belongs to kind: type")
	case r.Kind != Contains && r.Negated != "":
		return n.Errorf("negated belongs to kind: contains")
	case (r.Kind == Within || r.Kind == Outside) != (len(bounds) == 2) || slices.ContainsFunc(bounds, func(o Operand) bool { return o.Included == nil }):
		return n.Errorf("within and outside take two bounds, each with included, and nothing else does")
	case r.Throws != "" && r.Failure != "throw":
		return n.Errorf("throws belongs to failure: throw")
	case r.Returns == "holder" && r.Yields == "":
		return n.Errorf("returns: holder needs yields")
	case (r.Has != "") != (r.Use == "must_have"):
		return n.Errorf("use: must_have needs has, and nothing else takes it")
	}
	return nil
}
