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
	HasWrites                    bool
	lost                         bool
	Framework                    string
	ReasonSites                  map[string]Span
	ReasonShapes                 map[string]*CallShape
	Span
	Name, Lang                        string
	Skipped, LenientMark, HasSubtests bool
	Unknowns                          []*Unknown
	Reasons, Dependencies             []string
	Checks                            []*Check
	Values                            []*Value
	Operations                        []*Operation
	Loops                             []*Loop
	Paths                             []*Path
	Regions                           []*Region
	Exits                             []*Exit
	Flows                             []*FlowEdge
	Parameters                        []*Value
	idleChecks                        map[*Check]bool
	unsettledChecks                   map[*Check]bool
	failureScopes                     map[*Check]*FailureScope
	checkOrder                        map[*Check]int
}

// FailureScope records primitive expected-failure scope metadata for a check
// without storing detector flags on Check.
type FailureScope struct {
	Broad          bool
	Ambiguous      bool
	CompetingSpan  *Span
	CompetingLabel string
}

// Region is a lexical or dynamic scope inside a test declaration.
type Region struct {
	Kind       string // body, branch, loop, handler, cleanup, helper, uninvoked
	Parent     *Region
	Span       Span
	Order      int
	Checks     []*Check
	Operations []*Operation
	Exits      []*Exit
}

// Exit is a control transfer leaving a region.
type Exit struct {
	Kind          string // return, throw, fail, skip, break, continue
	Region        *Region
	Span          Span
	Order         int
	Unconditional bool
}

// FlowEdge is a direct value-flow edge between two tracked values.
type FlowEdge struct {
	From, To *Value
	Kind     string // def_use, arg_param, receiver_member, result_consumer
}

// MarkIdle records c inside an uninvoked region so it is excluded from active
// control paths without storing detector state on Check.
func (t *Test) MarkIdle(c *Check) {
	if t == nil || c == nil {
		return
	}
	if t.idleChecks == nil {
		t.idleChecks = map[*Check]bool{}
	}
	t.idleChecks[c] = true
	t.Regions = append(t.Regions, &Region{
		Kind:   "uninvoked",
		Span:   c.Span,
		Order:  len(t.Regions),
		Checks: []*Check{c},
	})
}

// IsIdle reports whether c belongs to an uninvoked or post-exit idle region.
func (t *Test) IsIdle(c *Check) bool {
	return t != nil && t.idleChecks[c]
}

// CheckOrder returns the pre-order sequence position of c inside its region, or -1.
func (t *Test) CheckOrder(c *Check) int {
	if t == nil || t.checkOrder == nil {
		return -1
	}
	if pos, ok := t.checkOrder[c]; ok {
		return pos
	}
	return -1
}

func (t *Test) MarkUnsettled(c *Check) {
	if t == nil || c == nil {
		return
	}
	if t.unsettledChecks == nil {
		t.unsettledChecks = map[*Check]bool{}
	}
	t.unsettledChecks[c] = true
}

func (t *Test) MarkSettled(c *Check) {
	if t == nil || t.unsettledChecks == nil {
		return
	}
	delete(t.unsettledChecks, c)
}

func (t *Test) IsUnsettled(c *Check) bool {
	return t != nil && t.unsettledChecks[c]
}

func (t *Test) failureScope(c *Check) *FailureScope {
	if t.failureScopes == nil {
		t.failureScopes = map[*Check]*FailureScope{}
	}
	fs := t.failureScopes[c]
	if fs == nil {
		fs = &FailureScope{}
		t.failureScopes[c] = fs
	}
	return fs
}

func (t *Test) SetBroadFailure(c *Check, broad bool) {
	if t == nil || c == nil {
		return
	}
	if !broad && (t.failureScopes == nil || t.failureScopes[c] == nil) {
		return
	}
	t.failureScope(c).Broad = broad
}

func (t *Test) IsBroadFailure(c *Check) bool {
	return t != nil && t.failureScopes != nil && t.failureScopes[c] != nil && t.failureScopes[c].Broad
}

func (t *Test) SetAmbiguousFailure(c *Check, amb bool) {
	if t == nil || c == nil {
		return
	}
	if !amb && (t.failureScopes == nil || t.failureScopes[c] == nil) {
		return
	}
	t.failureScope(c).Ambiguous = amb
}

func (t *Test) IsAmbiguousFailure(c *Check) bool {
	return t != nil && t.failureScopes != nil && t.failureScopes[c] != nil && t.failureScopes[c].Ambiguous
}

func (t *Test) SetCompetingFailure(c *Check, sp Span, label string) {
	if t == nil || c == nil {
		return
	}
	fs := t.failureScope(c)
	copySpan := sp
	fs.CompetingSpan = &copySpan
	fs.CompetingLabel = label
}

func (t *Test) CompetingFailure(c *Check) (*Span, string) {
	if t == nil || t.failureScopes == nil || t.failureScopes[c] == nil {
		return nil, ""
	}
	fs := t.failureScopes[c]
	return fs.CompetingSpan, fs.CompetingLabel
}

type Check struct {
	CallSite Span
	Fatal    bool
	Caught   *Value
	// State changes at a possible write or effectful call.
	State int
	Span
	Kind, Expr, Variant string
	Operands, Controls  []*Value
	Message             *Value
	Original            []string
}

// IsInert reports whether c is a discarded comparison or auto-member call.
func (c *Check) IsInert() bool { return c != nil && c.Kind == "inert" }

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
	Kind, Raw, Name, Type, Tracked, Constructed                                                                              string
	Args, Deps                                                                                                               []*Value
	Origin                                                                                                                   *Operation
	Unknown, Killed, Used, Reversible, Awaited, AlwaysTruthy, Double, DoubleAutoMembers, DoubleConfigured, Wildcard, Ambient bool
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
	WriteState       int
	goResults        []string
	Membership       *Membership
	Summary          *Summary
	Returned         *Value
	Configuration    *Operation
	AsyncResponse    bool
	Span
	Name, Target, PatchTarget                                           string
	Results, Arguments                                                  []*Value
	Effects                                                             []*Effect
	Production, Pure, Total, Transforms, MockSetup, ReturnsSet, Unknown bool
}

type Effect struct {
	Span
	Kind    string
	Subject *Value
	Escapes bool
}
type Path struct {
	// Guard identifies the sole dynamic branch when a path has just one.
	Guard *Value
	// Assumptions are the unknown calls the path passes. The path holds
	// only if each of them returns.
	Assumptions []*Operation
	// Construct marks a path that passes a construct unknown. It is unknown
	// from that construct onward.
	Construct                                                                 bool
	TookThen                                                                  bool
	Checks                                                                    []*Check
	Visits                                                                    []*Visit
	Operations                                                                []*Operation
	Successful, EarlyReturn, CaughtFailure, HandlerPath, Conditional, Unknown bool
	Steps                                                                     []Span
}
type Visit struct {
	Loop       *Loop
	Iterations int
}
type Loop struct {
	Items      bool
	Truncating bool
	Collection *Span
	Span
	Guard   *Value
	Element *Value
	Checks  []*Check
}

// Extent bounds what an unknown can affect, from narrowest to widest.
type Extent int

const (
	// CallExtent is a call without a summary or table row. It may check or
	// change its receiver, its non-literal arguments and anything reachable
	// from them, return a fresh value that depends on them, or fail.
	CallExtent Extent = iota + 1
	// VariableExtent covers later reads of a local that a closure assigns.
	VariableExtent
	// ConstructExtent covers its block and the rest of the path.
	ConstructExtent
	// DeclarationExtent covers the whole declaration.
	DeclarationExtent
)

func (e Extent) String() string {
	switch e {
	case CallExtent:
		return "call"
	case VariableExtent:
		return "variable"
	case ConstructExtent:
		return "construct"
	case DeclarationExtent:
		return "declaration"
	}
	return "none"
}

// CallShape records the parsed shape of a call that caused an unknown.
type CallShape struct {
	Result         string `json:"result,omitempty"`
	Receiver       string `json:"receiver,omitempty"`
	TargetResolved bool   `json:"target_resolved,omitempty"`
	CalleeTracked  bool   `json:"callee_tracked,omitempty"`
}

// String formats a compact, deterministic key for grouping diagnostics.
func (s *CallShape) String() string {
	if s == nil {
		return ""
	}
	res := s.Result
	if res == "" {
		res = "used"
	}
	recv := s.Receiver
	if recv == "" {
		recv = "none"
	}
	target := "unresolved"
	if s.TargetResolved {
		target = "resolved"
	}
	callee := "external"
	if s.CalleeTracked {
		callee = "tracked"
	}
	return res + "," + recv + "," + target + "," + callee
}

// Unknown is a construct thinmint could not type. Reach lists the values a
// call or variable unknown may touch. Values that depend on them are reached
// too. A call cannot rebind a caller's local, touch a value it was not
// given or suppress the failure of a later check.
type Unknown struct {
	Reason string
	Site   Span
	Extent Extent
	Call   *Operation
	Reach  []*Value
	Shape  *CallShape
}

// ParseLoss reports a declaration that contains or reads parse loss. It is
// not lowered and is never paired across revisions.
func (t *Test) ParseLoss() bool { return t.lost }

// Incomplete reports any unknown of any extent.
func (t *Test) Incomplete() bool { return len(t.Unknowns) > 0 }

// Widest returns the widest extent among the unknowns, or zero.
func (t *Test) Widest() Extent {
	var widest Extent
	for _, u := range t.Unknowns {
		widest = max(widest, u.Extent)
	}
	return widest
}

// Unresolvable records a declaration unknown found outside lowering.
func (t *Test) Unresolvable(reason string) { t.declarationUnknown(reason, t.Span) }

func (t *Test) record(u *Unknown) {
	t.Unknowns = append(t.Unknowns, u)
	if !slices.Contains(t.Reasons, u.Reason) {
		t.Reasons = append(t.Reasons, u.Reason)
		if t.ReasonSites == nil {
			t.ReasonSites = map[string]Span{}
		}
		t.ReasonSites[u.Reason] = u.Site
		if u.Shape != nil {
			if t.ReasonShapes == nil {
				t.ReasonShapes = map[string]*CallShape{}
			}
			t.ReasonShapes[u.Reason] = u.Shape
		}
	} else if u.Shape != nil {
		if t.ReasonShapes == nil {
			t.ReasonShapes = map[string]*CallShape{}
		}
		if t.ReasonShapes[u.Reason] == nil {
			t.ReasonShapes[u.Reason] = u.Shape
		}
	}
}

func (t *Test) truncateUnknowns(n int) {
	if n >= len(t.Unknowns) {
		return
	}
	t.Unknowns = t.Unknowns[:n]
	t.Reasons = nil
	t.ReasonSites = nil
	t.ReasonShapes = nil
	for _, u := range t.Unknowns {
		if !slices.Contains(t.Reasons, u.Reason) {
			t.Reasons = append(t.Reasons, u.Reason)
			if t.ReasonSites == nil {
				t.ReasonSites = map[string]Span{}
			}
			t.ReasonSites[u.Reason] = u.Site
			if u.Shape != nil {
				if t.ReasonShapes == nil {
					t.ReasonShapes = map[string]*CallShape{}
				}
				t.ReasonShapes[u.Reason] = u.Shape
			}
		} else if u.Shape != nil {
			if t.ReasonShapes == nil {
				t.ReasonShapes = map[string]*CallShape{}
			}
			if t.ReasonShapes[u.Reason] == nil {
				t.ReasonShapes[u.Reason] = u.Shape
			}
		}
	}
}

func (t *Test) declarationUnknown(reason string, site Span) {
	t.record(&Unknown{Reason: reason, Site: site, Extent: DeclarationExtent})
}

func (t *Test) constructUnknown(reason string, site Span) {
	t.record(&Unknown{Reason: reason, Site: site, Extent: ConstructExtent})
}

func (t *Test) variableUnknown(reason string, site Span, value *Value) {
	t.record(&Unknown{Reason: reason, Site: site, Extent: VariableExtent, Reach: []*Value{value}})
}

// callUnknown records a call under the default call model. Immutable
// literals cannot be changed, so they are never reached.
func (t *Test) callUnknown(reason string, site Span, op *Operation, inputs []*Value) {
	t.callUnknownWithShape(reason, site, op, inputs, nil)
}

func (t *Test) callUnknownWithShape(reason string, site Span, op *Operation, inputs []*Value, shape *CallShape) {
	u := &Unknown{Reason: reason, Site: site, Extent: CallExtent, Call: op, Shape: shape}
	for _, v := range inputs {
		if v != nil && !literal(v) && !slices.Contains(u.Reach, v) {
			u.Reach = append(u.Reach, v)
		}
	}
	t.record(u)
}

// Reached reports whether a call or variable unknown may have touched v.
// An unknown touches the values it reaches and anything reachable from
// them, and v is reached when it depends on a touched value. Construct and
// declaration unknowns act on paths and the whole declaration instead.
func (t *Test) Reached(v *Value) bool {
	touched := map[*Value]bool{}
	var mark func(*Value)
	mark = func(x *Value) {
		if x == nil || touched[x] || literal(x) {
			return
		}
		touched[x] = true
		for _, d := range x.Deps {
			mark(d)
		}
	}
	for _, u := range t.Unknowns {
		if u.Extent == CallExtent || u.Extent == VariableExtent {
			for _, r := range u.Reach {
				mark(r)
			}
		}
	}
	seen := map[*Value]bool{}
	var depends func(*Value) bool
	depends = func(x *Value) bool {
		if x == nil || seen[x] {
			return false
		}
		seen[x] = true
		if touched[x] {
			return true
		}
		return slices.ContainsFunc(x.Deps, depends)
	}
	return depends(v)
}

// Supports reports whether claims about every check on v can hold: no
// construct or declaration unknown, and no call or variable unknown reaches
// v or anything it depends on.
func (t *Test) Supports(v *Value) bool {
	if v == nil {
		return !t.Incomplete()
	}
	return t.Widest() <= VariableExtent && !t.Reached(v)
}

// ChecksClosed reports whether no unknown can hold a check on a value under
// test. Unknown calls may still receive the testing handle and literals.
func (t *Test) ChecksClosed() bool {
	if t.Widest() > VariableExtent {
		return false
	}
	for _, u := range t.Unknowns {
		for _, v := range u.Reach {
			if !v.testingHandle {
				return false
			}
		}
	}
	return true
}

func literal(v *Value) bool {
	switch v.Kind {
	case "number", "text", "bool", "null":
		return len(v.Args) == 0 && len(v.Deps) == 0
	}
	return false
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
