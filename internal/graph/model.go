// Package graph lowers inert source into typed values and control paths.
// Object identity is scoped to one test invocation. No parser nodes escape Add.
package graph

import (
	"slices"
	"strings"
)

// Positions are one-based. Byte offsets are zero-based and half-open.
type Span struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
	Start  int    `json:"start"`
	End    int    `json:"end"`
}

type Test struct {
	DeclarationHash, ContextHash [32]byte
	LocalResult                  *Value
	opaqueUntil                  int
	HasWrites                    bool
	lost                         bool
	Framework                    string
	ReasonSites                  map[string]Span
	Span
	Name, Lang            string
	Skipped, Incomplete   bool
	Reasons, Dependencies []string
	Checks                []*Check
	Values                []*Value
	Operations            []*Operation
	Loops                 []*Loop
	Paths                 []*Path
	Parameters            []*Value
}

type Check struct {
	CallSite Span
	Fatal    bool
	// State changes at a possible write or effectful call.
	State int
	Span
	Kind, Expr, Variant string
	Bare                bool
	Operands, Controls  []*Value
	Original            []string
}

// Read connects a derived value to its static read site and tracked input.
type Read struct {
	At     Span
	Source string
}
type Value struct {
	// PossibleWriter links a later unknown load to a call that received
	// its address. The call need not have written to the storage.
	PossibleWriter *Operation
	addressed      *Value
	testingHandle  bool
	ShapeKind      ShapeKind
	MemberCall     bool
	textView       bool
	epoch          int
	iterationBound cardinality
	Reads          []Read
	Span
	Kind, Raw, Name, Type, Tracked    string
	Args, Deps                        []*Value
	Origin                            *Operation
	Unknown, Killed, Used, Reversible bool
}

// Summary binds a definition's transfer to one invocation. Positive facts
// can survive an incomplete transfer, but absence is then inconclusive.
type Summary struct {
	Span
	Outputs  []*Output
	Guards   []*Value
	Checks   []*Check
	Effects  []*Effect
	Complete bool
}

// Output separates result dependence from argument evaluation. Inputs include
// guard dependencies. Identity is set only for an unchanged formal parameter.
type Output struct {
	Span
	Result   *Value
	Inputs   []*Value
	Identity *Value
	Complete bool
}

type Operation struct {
	standardContains bool
	Discarded        bool
	goResults        []string
	Membership       *Membership
	Summary          *Summary
	Returned         *Value
	Configuration    *Operation
	AsyncResponse    bool
	Span
	Name, Target                                            string
	Results, Arguments                                      []*Value
	Effects                                                 []*Effect
	Production, Pure, Total, Transforms, MockSetup, Unknown bool
}

type Effect struct {
	Span
	Kind    string
	Subject *Value
	Escapes bool
}
type Path struct {
	// Guard identifies the sole dynamic branch when a path has just one.
	Guard                                                        *Value
	TookThen                                                     bool
	Checks                                                       []*Check
	Visits                                                       []*Visit
	Operations                                                   []*Operation
	Successful, EarlyReturn, CaughtFailure, Conditional, Unknown bool
	Steps                                                        []Span
}
type Visit struct {
	Loop       *Loop
	Iterations int
}
type Loop struct {
	Items      bool
	Collection *Span
	Span
	Element *Value
	Checks  []*Check
}

// ParseLoss reports a declaration that contains or reads parse loss. It is
// not lowered and is never paired across revisions.
func (t *Test) ParseLoss() bool { return t.lost }

func (t *Test) unknown(reason string) { t.unknownAt(reason, t.Span) }
func (t *Test) unknownAt(reason string, site Span) {
	t.Incomplete = true
	if site.Path != t.Path || site.End == 0 {
		t.opaqueUntil = t.End
	} else {
		t.opaqueUntil = max(t.opaqueUntil, site.End)
	}
	if !slices.Contains(t.Reasons, reason) {
		t.Reasons = append(t.Reasons, reason)
		if t.ReasonSites == nil {
			t.ReasonSites = map[string]Span{}
		}
		t.ReasonSites[reason] = site
	}
}

func (v *Value) StringValue() (string, bool) {
	if v == nil || v.Kind != "text" || len(v.Raw) < 2 {
		return "", false
	}
	q := v.Raw[0]
	if (q != 34 && q != 39 && q != 96) || v.Raw[len(v.Raw)-1] != q {
		return "", false
	}
	s := v.Raw[1 : len(v.Raw)-1]
	return s, !strings.ContainsAny(s, "\\\r\n") && !strings.Contains(s, "${") && !strings.Contains(s, string(q))
}
func (v *Value) Key() string   { return v.format(false) }
func (v *Value) Shape() string { return v.format(true) }
func (v *Value) format(shape bool) string {
	var b strings.Builder
	var add func(*Value, int)
	add = func(x *Value, depth int) {
		if x == nil || b.Len() > 4096 || depth > 16 {
			return
		}
		if shape && (x.Kind == "number" || x.Kind == "bool" || x.Kind == "text") {
			b.WriteString("<" + x.Kind + ">")
			return
		}
		if x.Kind != "call" {
			b.WriteString(x.Raw)
			return
		}
		b.WriteString(x.Name + "(")
		for i, a := range x.Args {
			if i > 0 {
				b.WriteString(", ")
			}
			add(a, depth+1)
		}
		b.WriteByte(')')
	}
	add(v, 0)
	return b.String()
}
