package frameworks

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// CheckRow is what a name does to a value or a test: a check, a step of a
// chain, or another effect.
type CheckRow struct {
	Effect string `doc:"effect,required" oneof:"check comparison step verify failure skip output double wildcard ambient resource resource_factory scoped_state snapshot protects none size text message quantifier reversible nullable pure completes waits recovers"`
	Meaning

	Subject        []Source  `doc:"subject"` // the first one present is used
	View           string    `doc:"view" oneof:"message size type type_tag text status file"`
	Use            string    `doc:"use" oneof:"value must_fail must_not_fail must_have holds_checks"`
	Has            string    `doc:"has" oneof:"output change time result warning"` // for must_have
	OpenCompletion bool      `doc:"open_completion"`                               // for holds_checks: one attempt does not settle the caller
	Operands       []Operand `doc:"operands"`

	Failure   string `doc:"failure" oneof:"throw record end_function end_test end_process unknown"`
	Throws    string `doc:"throws"`   // the full name of the type that is thrown
	Recorded  bool   `doc:"recorded"` // the test has failed before the throw, so catching it does not help
	Evaluated string `doc:"evaluated" oneof:"run compile end verified"`

	Chaining

	MessageOnFailure bool `doc:"message_on_failure"`
	RuntimeFailure   bool `doc:"runtime_failure"` // the program throws independently of a test framework

	SkipWhen     string   `doc:"skip_when" oneof:"true false unknown"`
	ResultType   string   `doc:"result_type"` // the full name of the type of what a call gives, which another table provides
	Accepts      []string `doc:"accepts"`     // the failure types that protects handles
	Constrains   string   `doc:"constrains" oneof:"count some none ended"`
	Iterates     string   `doc:"iterates" oneof:"first shortest equal numbers"` // how the result goes through the arguments
	Dispatches   bool     `doc:"dispatches"`                                    // an operand may supply user code
	MayFail      bool     `doc:"may_fail"`                                      // for pure: side-effect free, yet may throw or panic on invalid inputs
	ProcessState bool     `doc:"process_state"`                                 // for scoped_state: updates process/environment state only, never callable bindings
	Decorator    string   `doc:"decorator" oneof:"identity factory_identity"`   // for effect: none: direct decorator or call factory returning its target unchanged
	Holds        string   `doc:"holds" oneof:"all any"`                         // for quantifier: of how many elements the condition must hold

	Doubling

	Takes   *Takes             `doc:"takes"`   // for one of several alternatives
	Options []Option[CheckRow] `doc:"options"` // what other arguments change
}

// ReturnsMembership distinguishes a Boolean lookup from an assertion that
// can fail or return a matcher object instead of returning the answer.
func (r *CheckRow) ReturnsMembership() bool {
	return (r.Kind == Contains || r.Kind == Excludes) && r.Effect == "comparison" && r.Returns == "passed"
}

// Meaning is what a check states of its subject.
type Meaning struct {
	Kind         Kind         `doc:"kind"`
	Compares     []Comparison `doc:"compares"`
	Proper       bool         `doc:"proper"`
	Whole        bool         `doc:"whole"`                                        // for pattern: it matches all of the text
	Syntax       string       `doc:"syntax" oneof:"regex wildcard"`                // for pattern
	TypeMatch    string       `doc:"accepts_type" oneof:"exact subtype supertype"` // for type
	Boxes        bool         `doc:"boxes"`                                        // for type: a primitive has the type of its wrapper
	Zero         bool         `doc:"zero"`                                         // for empty: null, false, zero and a text that is false are empty too
	Nulls        []string     `doc:"nulls" oneof:"null undefined"`
	Combines     string       `doc:"combines" oneof:"max sum"` // two tolerances
	Each         bool         `doc:"each"`                     // every element of the subject must pass
	NeverAccepts []string     `doc:"never_accepts"`            // for must_fail: failures that pass through
}

// Chaining is what a name does to the chain that it stands in.
type Chaining struct {
	Negates string   `doc:"negates" oneof:"next rest"`
	Negated string   `doc:"negated" oneof:"each unsupported"`
	Settles string   `doc:"settles" oneof:"value failure"` // with sets or on a double: the promise that it gives
	Joins   string   `doc:"joins" oneof:"and or"`
	Returns string   `doc:"returns" oneof:"chain subject failure matched nothing holder passed difference result given record"`
	Yields  string   `doc:"yields"`                     // the chain that continues here
	Gives   string   `doc:"gives"`                      // the chain of what a resource binds or a decorator passes on
	Members string   `doc:"members" oneof:"same fixed"` // a member without a row is another value of the chain that gives names, or yields
	Words   []string `doc:"words"`                      // links that pass the subject on
}

// Doubling is what a name replaces, and for how long.
type Doubling struct {
	Replaces *Target `doc:"replaces"`
	During   string  `doc:"during" oneof:"block test provider until open"`
	Ends     string  `doc:"ends" oneof:"this all"`
	Original string  `doc:"original" oneof:"called not_called by"`
	Sets     string  `doc:"sets" oneof:"value results implementation failure binding original"`
	Once     bool    `doc:"once"`                                 // what is set holds for one call
	Others   string  `doc:"others" oneof:"fail expected ignored"` // what a call does that no expected call accepts
	Clears   bool    `doc:"clears"`                               // the calls made before it no longer count
}

// Resets reports a reset of both history and the configured answer.
func (r *CheckRow) Resets() bool {
	return r.Clears && r.Sets != "" && !r.has(AsResult)
}

// Assigned reports whether the row is about an assignment to its name, and means
// nothing where the name is read.
func (r *CheckRow) Assigned() bool {
	at := Source{From: "assigned"}
	return slices.ContainsFunc(r.Operands, func(o Operand) bool { return slices.Contains(o.At, at) }) ||
		slices.ContainsFunc(r.Options, func(o Option[CheckRow]) bool { return slices.Contains(o.At, at) })
}

// raises fills in the type that a failing check throws, where the row and its
// options do not say.
func (r *CheckRow) raises(name string) {
	if r.Failure == "throw" && r.Throws == "" && r.Effect != "skip" {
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

// compared lists the kinds that match elements or values.
var compared = []Kind{Equal, NotEqual, Lt, Le, Gt, Ge, Within, Outside, Contains, Excludes, HasKey, LacksKey, OneOf, NoneOf, Subset, Superset, Prefix, Suffix, Pattern, Interaction, Snapshot}

// fault is something that no row may state, with what to say of it.
type fault struct {
	found bool
	says  string
}

func (r *CheckRow) validate(n *docload.Node) error {
	for _, faults := range [][]fault{r.kindFaults(), r.subjectFaults(), r.chainFaults(), r.effectFaults()} {
		for _, f := range faults {
			if f.found {
				return n.Errorf("%s", f.says)
			}
		}
	}
	return nil
}

func (r *CheckRow) has(roles ...Role) bool {
	return slices.ContainsFunc(r.Operands, func(o Operand) bool { return slices.Contains(roles, o.Role) })
}

func (r *CheckRow) isNot(effects ...string) bool { return !slices.Contains(effects, r.Effect) }

func (r *CheckRow) kindFaults() []fault {
	var bounds []Operand
	tolerances := 0
	for _, o := range r.Operands {
		if o.Role == AsTolerance {
			tolerances++
		}
		if o.Role == AsBound && (r.Kind == Within || r.Kind == Outside || o.Included != nil) {
			bounds = append(bounds, o)
		}
	}
	open := slices.ContainsFunc(bounds, func(o Operand) bool { return o.Included == nil })
	return []fault{
		{r.Effect == "check" && r.Kind == "" && r.Use == "" && r.Constrains == "" && !r.has(AsMatcher), "a check needs a kind, a use, a matcher or what it constrains"},
		{r.isNot("check", "comparison") && r.Kind != "", "only a check or a comparison has a kind"},
		{slices.Contains(r.Compares, "same_value") && (r.Kind != Identity || len(r.Compares) != 1), "same_value belongs alone on identity"},
		{r.Compares != nil && !slices.Contains(compared, r.Kind) && !slices.Contains(r.Compares, "same_value"), "compares belongs to a kind that matches values"},
		{r.Effect == "comparison" && r.Kind == "", "a comparison needs a kind"},
		{slices.Contains(r.Compares, "partial") && r.Kind != Superset, "compares: partial belongs to kind: superset"},
		{count(r.Compares, "loose", "identical", "own", "method") > 1, "loose, identical, own and method exclude each other"},
		{count(r.Compares, "deep", "elements") > 1, "deep and elements exclude each other"},
		{slices.Contains(r.Compares, "same_size") && r.Kind != Superset && r.Kind != Subset, "compares: same_size belongs to kind: superset or subset"},
		{r.Zero && r.Kind != Empty && r.Kind != Nonempty, "zero belongs to kind: empty or nonempty"},
		{r.Proper && r.Kind != Subset && r.Kind != Superset, "proper belongs to kind: subset or superset"},
		{r.Nulls != nil && r.Kind != Absent && r.Kind != Present, "nulls belongs to kind: absent or present"},
		{r.Kind != Pattern && (r.Whole || r.Syntax != ""), "whole and syntax belong to kind: pattern"},
		{r.Kind != Type && r.Use != "must_fail" && r.TypeMatch != "", "accepts_type belongs to kind: type or use: must_fail"},
		{r.TypeMatch == "supertype" && r.Use == "must_fail", "a failure is of the class itself or of a subtype"},
		{r.Kind != Type && r.Boxes, "boxes belongs to kind: type"},
		{r.Kind != Contains && r.Negated == "each", "negated: each belongs to kind: contains"},
		{r.Kind != Snapshot && r.Negated == "unsupported", "negated: unsupported belongs to kind: snapshot"},
		{(r.Kind == Within || r.Kind == Outside) != (len(bounds) == 2) || open, "within and outside take two bounds, each with included, and nothing else does"},
		{r.Combines != "" && tolerances != 2, "combines belongs to a check with two tolerances"},
		{r.has(AsPosition) && r.Kind != Interaction, "position belongs to kind: interaction"},
		{r.has(AsCount) && r.Kind != Interaction && r.Constrains != "count" && r.isNot("step"), "count belongs to kind: interaction, a step or constrains: count"},
		{r.Constrains == "count" && !r.has(AsCount), "constrains: count needs a count"},
	}
}

// Open callbacks evaluate ordinary call arguments. A matcher, a block or
// a description of a call would require a different evaluation boundary.
func (r *CheckRow) callbackInputs() bool {
	for _, s := range r.Subject {
		if s.From != "argument" && s.From != "receiver" {
			return false
		}
	}
	for _, o := range r.Operands {
		if o.Pattern || !slices.Contains([]Role{AsLimit, AsMessage, AsHandle}, o.Role) {
			return false
		}
		for _, s := range o.At {
			if !slices.Contains([]string{"argument", "rest", "labeled", "value", "receiver"}, s.From) {
				return false
			}
		}
	}
	return true
}

func (r *CheckRow) subjectFaults() []fault {
	return []fault{
		{r.View != "" && r.isNot("check", "comparison", "step"), "only a check, a comparison or a step has a view"},
		{r.Use != "" && r.isNot("check", "comparison", "step", "protects"), "only a check, a step and what protects have a use"},
		{(r.Has != "") != (r.Use == "must_have"), "use: must_have needs has, and nothing else takes it"},
		{slices.ContainsFunc(r.Subject, func(s Source) bool { return s.From == "rest" && s.Several }) && r.Use != "holds_checks", "several functions belong to use: holds_checks"},
		{r.Each && r.isNot("check", "comparison", "step"), "only a check, a comparison or a step looks at each element"},
		{r.OpenCompletion && (r.Use != "holds_checks" || r.Effect != "check"), "open_completion belongs to a check with use: holds_checks"},
		{r.OpenCompletion && !r.callbackInputs(), "open_completion needs a callable subject and ordinary limit, handle or message operands"},
		{r.NeverAccepts != nil && r.Use != "must_fail", "never_accepts belongs to use: must_fail"},
		{r.has(AsMatcher) && r.isNot("check", "comparison", "step", "double", "wildcard"), "nothing asks a matcher here"},
		{r.has(AsKey) && r.isNot("check", "comparison"), "only a check compares a key"},
		{r.has(AsHandler) && r.isNot("protects"), "a handler belongs to effect: protects"},
		{r.has(AsCondition) && r.SkipWhen == "", "nothing asks the condition"},
	}
}

func (r *CheckRow) chainFaults() []fault {
	return []fault{
		{(r.Negates != "" || r.Evaluated != "") && r.isNot("check", "comparison", "step"), "negates and evaluated belong to a check or a step"},
		{(r.Evaluated == "end" || r.Evaluated == "verified") && r.isNot("check"), "evaluated: end and verified belong to a check"},
		{r.Effect == "verify" && len(r.Subject) == 0, "effect: verify needs the double as its subject, or none for every double"},
		{r.Settles != "" && r.isNot("check", "comparison", "step", "double"), "settles belongs to a check, a step or a double"},
		{r.Joins != "" && r.isNot("step") && !r.has(AsMatcher), "joins belongs to a step, or to a check of several matchers"},
		{(r.Returns != "" || r.Yields != "") && !r.isNot("skip", "failure"), "nothing uses what a skip or a failure returns"},
		{r.Effect == "comparison" && r.Returns != "passed" && r.Returns != "difference", "a comparison returns passed or difference"},
		{r.Effect != "comparison" && r.Returns == "difference", "only a comparison returns a difference"},
		{r.Returns == "holder" && r.Yields == "", "returns: holder needs yields"},
		{r.Returns == "result" && !slices.Contains([]string{"must_not_fail", "must_have", "holds_checks"}, r.Use), "returns: result belongs to a check that runs its subject"},
		{r.Members != "" && r.Yields == "" && r.Gives == "", "members needs yields or gives"},
		{r.Gives != "" && r.isNot("double", "scoped_state"), "gives belongs to what replaces a value for a while"},
		{r.Returns == "record" && r.isNot("step"), "only a step returns the record of a double"},
		{r.Words != nil && r.Yields == "" && r.isNot("step"), "words belong to a step or beside yields"},
	}
}

func (r *CheckRow) effectFaults() []fault {
	double := r.Replaces != nil || r.During != "" || r.Ends != "" || r.Original != "" || r.Sets != "" || r.Clears
	return []fault{
		{r.MessageOnFailure && (r.Effect != "check" || r.Failure != "throw" || !r.has(AsMessage) || r.Each || r.Kind == Interaction || r.Use != "" && r.Use != "value" || r.Evaluated != "" && r.Evaluated != "run"), "message_on_failure needs an immediate throwing check of a value with a message"},
		{r.Failure != "" && r.isNot("check", "failure", "skip", "verify"), "only a check, a failure or a verify fails, and a skip leaves in the same ways"},
		{r.Effect == "skip" && (r.Failure == "" || r.Failure == "record"), "a skip says by its failure how it leaves"},
		{r.RuntimeFailure && (r.Effect != "failure" || r.Failure != "throw" || r.Recorded), "runtime_failure requires a throw without a recorded test failure"},
		{r.Recorded && (r.Failure != "throw" || r.Effect == "skip"), "recorded belongs to what fails by a throw"},
		{r.Throws != "" && r.Failure != "throw", "throws belongs to failure: throw"},
		{r.Constrains != "" && r.isNot("check"), "only a check constrains"},
		{r.Iterates != "" && r.isNot("pure"), "iterates belongs to effect: pure"},
		{r.Dispatches && r.isNot("size", "text", "quantifier") && r.Iterates == "", "dispatches belongs to size, text, quantifier or an iterator"},
		{r.MayFail && r.isNot("pure"), "may_fail belongs to effect: pure"},
		{r.ProcessState && r.isNot("scoped_state"), "process_state belongs to effect: scoped_state"},
		{r.ProcessState && r.Replaces != nil, "process_state cannot replace a binding"},
		{r.Decorator != "" && r.isNot("none"), "decorator belongs to effect: none"},
		{r.Holds != "" && r.isNot("quantifier"), "holds belongs to effect: quantifier"},
		{r.Effect == "quantifier" && r.Holds == "", "a quantifier says by holds of how many elements"},
		{r.Accepts != nil && r.isNot("protects"), "accepts belongs to effect: protects"},
		{r.SkipWhen != "" && r.isNot("skip"), "skip_when belongs to effect: skip"},
		{(r.SkipWhen == "true" || r.SkipWhen == "false") && !r.has(AsCondition), "skip_when: true and false need a condition"},
		{r.has(AsResult) && r.Sets == "", "a result needs sets"},
		{r.has(AsMember) && r.isNot("double"), "only what makes a double sets its members"},
		{r.Others != "" && (r.isNot("double", "step") || r.Replaces != nil), "others belongs to a double that is a value, or to a step on it"},
		{r.Once && (r.Sets == "" || r.Sets == "results" || r.Sets == "binding"), "once belongs to what a double does when it is called"},
		{double && r.isNot("double", "step", "scoped_state", "ambient"), "only what replaces a value says what it replaces, and for how long"},
	}
}

// count returns how many of the words are present.
func count(in []Comparison, words ...Comparison) int {
	n := 0
	for _, w := range words {
		if slices.Contains(in, w) {
			n++
		}
	}
	return n
}
