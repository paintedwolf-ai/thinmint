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
	MayNotFit                    bool // it takes a value apart that may have another number of parts, and then fails
	lost                         bool
	Framework                    string
	ReasonSites                  map[string]Span
	ReasonShapes                 map[string]*CallShape
	Span
	Name, Lang            string
	Container             []string
	Syntax                string
	Skipped, HasSubtests  bool
	MaySkip               bool // some path skips it, or may
	Unknowns              []*Unknown
	Assumed               []Assumption
	Reasons, Dependencies []string
	Checks                []*Check
	Elsewhere             []*Check // of a result of this test, in its parent or in a subtest
	Values                []*Value
	Operations            []*Operation
	Loops                 []*Loop
	Paths                 []*Path
	Regions               []*Region
	Exits                 []*Exit
	Flows                 []*FlowEdge
	Parameters            []*Value
	Cost                  Cost
	checkOrder            map[*Check]int
}

// Cost is what it took to read a test. Work counts values and their inputs,
// events on paths, and compared choices. A test that another one starts has
// none of its own, since the two are read together.
type Cost struct {
	Work    int
	Entered int      // the part of it in functions that the test calls
	Limits  []string // the bounds that the test reached, in order of their names
	Unread  bool     // a row that was left out, since rows before it reached a bound
}

// Region is a lexical or dynamic scope inside a test declaration.
type Region struct {
	Kind           string // body, branch, loop, handler, cleanup, helper, expected_failure, detached, uninvoked
	Variant        string
	Settled        bool
	SettledUnknown bool
	MayBe          string // another kind that it perhaps is: a branch a handler, a function uninvoked
	Parent         *Region
	Span           Span
	Order          int
	Checks         []*Check
	Operations     []*Operation
	Exits          []*Exit
}

// Exit is a control transfer leaving a region.
type Exit struct {
	Kind          string // return, throw, fail, skip, break, continue
	Region        *Region
	Check         *Check // originating check for a synthesized assertion-failure throw
	Span          Span
	Order         int
	Unconditional bool
	Caught        bool
	Implicit      bool // raised by a call or expression, with no throw statement
	Certain       bool // it happens whenever control gets here
}

// FlowEdge is a direct value-flow edge between two tracked values.
type FlowEdge struct {
	From, To *Value
	Kind     string // def_use, arg_param, receiver_member, result_consumer
}

// bodyControlIncomplete reports whether t has a DeclarationExtent unknown that
// compromises body or control-flow modeling (parse loss, unsupported
// declaration, instruction/path budget, shadowed receiver/quantifier), as
// opposed to parameter-row metadata unknowns alone.
func (t *Test) bodyControlIncomplete() bool {
	if t == nil {
		return false
	}
	for _, u := range t.Unknowns {
		if u.Extent != DeclarationExtent {
			continue
		}
		switch u.Reason {
		case "dynamic rows", "ambiguous row binding", "parameter arity":
			continue
		default:
			return true
		}
	}
	return false
}

// OnModeledPath reports whether c executes on any modeled path of t before a
// construct unknown. Returns (false, false) when body/control-flow analysis is
// incomplete, no paths were modeled, or no path is known to reach c and one is
// unknown or reaches c only through a doubtful handler or a possible implicit
// throw.
func (t *Test) OnModeledPath(c *Check) (onPath, known bool) {
	if t == nil || c == nil || t.bodyControlIncomplete() || len(t.Paths) == 0 {
		return false, false
	}
	anyUnknown := false
	for _, p := range t.Paths {
		if slices.Contains(p.Checks, c) {
			if !t.inDoubt(p, c) {
				return true, true
			}
			anyUnknown = true
		}
		if p.Unknown || p.Construct {
			anyUnknown = true
		}
	}
	if anyUnknown {
		// If every modeled path is complete (neither unknown nor construct), has no
		// unresolved-throw doubt before c, and executes c regardless of which way
		// any branch went, then c is reached on every run.
		if !slices.ContainsFunc(t.Paths, func(p *Path) bool {
			return p.Unknown || p.Construct || !slices.Contains(p.Checks, c) || t.unresolvedThrowBefore(p, c)
		}) {
			return true, true
		}
		return false, false
	}
	return false, true
}

// ChecksNothingOn reports whether no check runs on p. It is unknown where the
// path makes an unknown call that gets a value a check could be about.
func (t *Test) ChecksNothingOn(p *Path) (nothing, known bool) {
	if t == nil || p == nil || t.Widest() > VariableExtent || p.Unknown {
		return false, false
	}
	if len(p.Checks) > 0 {
		return false, true
	}
	for _, u := range t.Unknowns {
		if u.Call != nil && !p.Merged && !slices.Contains(p.Operations, u.Call) {
			continue
		}
		if u.gotTested() {
			return false, false
		}
	}
	return true, true
}

// mayRun says that c is on a path that perhaps does not get to it.
func (t *Test) mayRun(c *Check) bool {
	return slices.ContainsFunc(t.Paths, func(p *Path) bool {
		return slices.Contains(p.Checks, c) && slices.Contains(p.Doubted, c) && !t.unresolvedThrowBefore(p, c)
	})
}

// inDoubt says that only code that is not in the source decides whether p gets to c.
func (t *Test) inDoubt(p *Path, c *Check) bool {
	return slices.Contains(p.Doubted, c) || t.unresolvedThrowBefore(p, c)
}

// unresolvedThrowBefore says that p gets to c only if an unresolved call throws.
func (t *Test) unresolvedThrowBefore(p *Path, c *Check) bool {
	return slices.ContainsFunc(p.Exits, func(ex *Exit) bool {
		return ex != nil && ex.Implicit && ex.Caught && ex.Order > 0 && ex.Order < t.checkOrder[c] &&
			slices.ContainsFunc(t.Unknowns, func(u *Unknown) bool { return u.Call != nil && u.Call.Span == ex.Span })
	})
}

// AllPathsExitBefore reports whether every modeled path of t terminates via
// return, fail, skip, or an uncaught throw with pre-order position before c.
// Returns (false, false) when body/control-flow analysis is incomplete, no
// paths were modeled, any path is unknown, or c has no recorded order.
func (t *Test) AllPathsExitBefore(c *Check) (exited, known bool) {
	if t == nil || c == nil || t.bodyControlIncomplete() || len(t.Paths) == 0 {
		return false, false
	}
	ord, hasOrd := t.checkOrder[c]
	if !hasOrd {
		return false, false
	}
	for _, p := range t.Paths {
		if p.Unknown || p.Construct || p.MayCatch || t.inDoubt(p, c) {
			return false, false
		}
	}
	for _, p := range t.Paths {
		exitedBefore := false
		for _, ex := range p.Exits {
			if ex == nil {
				continue
			}
			if ex.Order > 0 && (ex.Kind == "return" || (ex.Kind == "fail" && !ex.Caught) || ex.Kind == "skip" || (ex.Kind == "throw" && !ex.Caught)) && ex.Order < ord {
				exitedBefore = true
				break
			}
		}
		if !exitedBefore {
			return false, true
		}
	}
	return true, true
}

// ExplicitFailure reports whether any modeled path ends in an uncaught failure
// or throw statement of t or an inlined helper. Every branch arm is walked, so
// a path with unknown iterations still shows each failure it can reach. An
// exception that a call may raise is not an explicit failure.
func (t *Test) ExplicitFailure() (fails, known bool) {
	if t == nil || t.bodyControlIncomplete() || len(t.Paths) == 0 {
		return false, false
	}
	perhaps := false // a handler may take the failure
	for _, p := range t.Paths {
		for _, ex := range p.Exits {
			if !ex.Caught && !ex.Implicit && (ex.Kind == "fail" || ex.Kind == "throw" || ex.Kind == "end") {
				if !p.Unknown {
					return true, true
				}
				perhaps = true
			}
		}
	}
	if perhaps || t.MayNotFit || slices.ContainsFunc(t.Unknowns, func(u *Unknown) bool { return u.MayExit }) {
		return false, false
	}
	return false, true
}

// EnclosingRegions returns c's direct region followed by its active enclosing
// ancestor regions, stopping at handler or cleanup boundaries.
func (t *Test) EnclosingRegions(c *Check) []*Region {
	if t == nil || c == nil {
		return nil
	}
	var start *Region
	for _, r := range t.Regions {
		if slices.Contains(r.Checks, c) {
			start = r
			break
		}
	}
	if start == nil {
		return nil
	}
	var out []*Region
	for cur := start; cur != nil; cur = cur.Parent {
		out = append(out, cur)
		if cur.Kind == "cleanup" || cur.Kind == "handler" {
			break
		}
	}
	return out
}

// RegionEncloses reports whether c lies in target or in a descendant region of
// target without crossing a handler or cleanup boundary.
func (t *Test) RegionEncloses(target *Region, c *Check) bool {
	if t == nil || target == nil || c == nil {
		return false
	}
	return slices.Contains(t.EnclosingRegions(c), target)
}

// ExitPrecedes reports whether ex precedes c in c's region or an enclosing
// active region (requiring ex.Unconditional for enclosing regions and stopping
// at handler/cleanup boundaries).
func (t *Test) ExitPrecedes(ex *Exit, c *Check) bool {
	if t == nil || ex == nil || ex.Region == nil || c == nil {
		return false
	}
	ord, hasOrd := t.checkOrder[c]
	if !hasOrd || ex.Order >= ord {
		return false
	}
	if slices.Contains(ex.Region.Checks, c) {
		return true
	}
	return ex.Unconditional && t.RegionEncloses(ex.Region, c)
}

// OnlyPerhapsRuns says that c stands outside t, in a function that t gave to other
// code and that nothing is known to call. It may check for t, but is no check of t.
func (t *Test) OnlyPerhapsRuns(c *Check) bool {
	return t != nil && (c.Path != t.Path || c.Start < t.Start || t.End < c.End) &&
		slices.ContainsFunc(t.Regions, func(r *Region) bool { return r.MayBe == "uninvoked" && t.RegionEncloses(r, c) })
}

// IsIdle reports whether c is definitely unreachable (in an uninvoked region,
// or not on any modeled path and preceded by an exit).
func (t *Test) IsIdle(c *Check) bool {
	if t == nil || c == nil {
		return false
	}
	inHandlerOrCleanup := false
	for _, r := range t.Regions {
		if !t.RegionEncloses(r, c) {
			continue
		}
		if r.Kind == "uninvoked" {
			return true
		}
		if r.Kind == "cleanup" || r.Kind == "handler" {
			inHandlerOrCleanup = true
		}
	}
	onPath, known := t.OnModeledPath(c)
	if onPath || !known && t.mayRun(c) {
		return false
	}
	if !t.bodyControlIncomplete() {
		for _, ex := range t.Exits {
			if t.ExitPrecedes(ex, c) {
				return true
			}
		}
	}
	if !known {
		return false
	}
	if !inHandlerOrCleanup {
		exited, exKnown := t.AllPathsExitBefore(c)
		return exKnown && exited
	}
	return false
}

// IsUnsettled reports whether c lies inside an unsettled detached region.
func (t *Test) IsUnsettled(c *Check) bool {
	if t == nil || c == nil {
		return false
	}
	for _, r := range t.Regions {
		if r.Kind == "detached" && !r.Settled && !r.SettledUnknown && t.RegionEncloses(r, c) {
			return true
		}
	}
	return false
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

type Check struct {
	CallSite Span
	Fatal    bool
	Caught   *Value
	// State changes at a possible write or effectful call.
	State int
	Span
	Kind, Expr, Variant string
	ExpectedFailures    []string
	Operands, Controls  []*Value
	Message             *Value
	Original            []string
}

// PerhapsInert is the variant of an inert check where code that is not known may
// still fail the test for it.
const PerhapsInert = "perhaps"

// SizeKind classifies whether an expression has proven standard size semantics.
type SizeKind uint8

const (
	SizeNone SizeKind = iota
	SizeStandard
	SizeUnknown
)

// StdKind classifies positive standard-library receiver identity established
// by language syntax or adapter-level binding evidence.
type StdKind uint8

const (
	StdNone StdKind = iota
	StdArray
	StdCollection
	StdText
	StdMapping
)

// ApproxKind classifies a bound approximate-equality wrapper call.
type ApproxKind uint8

const (
	ApproxNone ApproxKind = iota
	ApproxPytest
	ApproxUnknown
)

// ValueSemantics groups adapter-emitted semantic classification enums for a Value.
type ValueSemantics struct {
	ShapeKind  ShapeKind
	SizeKind   SizeKind
	SizeOf     *Value  // whose size this is
	NeedsKey   bool    // an entry that a lookup by key gives, or fails for want of it
	Text       *string // of a literal that is known in full
	StdKind    StdKind
	ApproxKind ApproxKind
}

// Read connects a derived value to its static read site and tracked input.
type Read struct {
	At     Span
	Source string
}

// IteratorKind classifies how an iterable value behaves when one of its
// source iterables is empty. Emitted by adapters from parsed syntax and
// binding certainty.
type IteratorKind uint8

const (
	IteratorNone IteratorKind = iota
	IteratorPreserving
	IteratorShortest
	IteratorStrictZip
	IteratorUnknown
)

// ValueMutation tracks storage writes, overwriting, and prior-value lineage for a Value.
type ValueMutation struct {
	// PossibleWriter links a later unknown load to a call that received
	// its address. The call need not have written to the storage.
	PossibleWriter *Operation
	// Was is what the same place held before code that may have changed it.
	Was       *Value
	addressed *Value
	// Killed: another value took its place before anything read it. Mutated: code
	// may have changed what it holds.
	Killed, Mutated bool
}

type Value struct {
	ValueMutation
	TestingHandle bool
	ValueSemantics
	MemberCall     bool
	textView       bool
	epoch          int
	iterationBound cardinality
	IterKind       IteratorKind
	IterSources    []*Value
	Reads          []Read
	Span
	Kind, Raw, Name, Type, Tracked, Constructed                                                          string
	Args, Deps                                                                                           []*Value
	Receiver                                                                                             *Value
	Origin                                                                                               *Operation
	Unknown, Used, Awaited, AlwaysTruthy, Double, DoubleAutoMembers, DoubleConfigured, Wildcard, Ambient bool

	// OfProduction: a module of the code under test holds it. Perhaps, where no
	// source shows what the name stands for.
	OfProduction, MayBeOfProduction bool
}

// JoinKind is the Value.Kind of a control-flow join across paths whose incoming
// branch values are stored in Value.Deps.
const JoinKind = "join"

// MayStillBe says that two distinct values may still hold the same underlying
// value across uncertain writes (Was) or control-flow joins (JoinKind).
func (v *Value) MayStillBe(o *Value) bool {
	if v == nil || o == nil || v == o {
		return false
	}
	if v.Was == nil && v.Kind != JoinKind && o.Was == nil && o.Kind != JoinKind {
		return false
	}
	left := map[*Value]bool{}
	v.walkOrigins(func(x *Value) bool {
		left[x] = true
		return false
	})
	return o.walkOrigins(func(x *Value) bool {
		return left[x]
	})
}

// walkOrigins visits v and every value it may still hold through uncertain
// writes (Was) or control-flow joins (JoinKind), visiting each node at most
// once and stopping early when visit returns true.
func (v *Value) walkOrigins(visit func(*Value) bool) bool {
	seen := map[*Value]bool{}
	for todo := []*Value{v}; len(todo) > 0; {
		x := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if x == nil || seen[x] {
			continue
		}
		if visit(x) {
			return true
		}
		seen[x] = true
		if x.Was != nil {
			todo = append(todo, x.Was)
		}
		if x.Kind == JoinKind {
			todo = append(todo, x.Deps...)
		}
	}
	return false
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
	cannotThrow      bool
	Discarded        bool
	ResultTypes      []string // of each result: slice, pointer, a type outside the tree as its file can write it in full, or empty
	Membership       *Membership
	Summary          *Summary
	Returned         *Value
	Configuration    *Operation
	Replacement      *Replacement // of a call that puts a double in the place of a function
	AsyncResponse    bool
	Span
	Name, Target, StableTarget, PatchTarget     string
	Results, Arguments                          []*Value
	Effects                                     []*Effect
	FailureExits                                []Span
	FailureTypes                                []string
	AlwaysThrows                                bool
	Production, Pure, Total, MockSetup, Unknown bool
	MayBeProduction                             bool // it is not known whether it is part of the tests
}

type Effect struct {
	Span
	Kind    string
	Subject *Value
	Escapes bool
}

// Replacement lists the calls of the test and its helpers that a double answered
// in the place of what they name, and those that it may have answered.
type Replacement struct{ Answered, Possible []*Operation }

// Assumption is what the reading of a test takes for granted without evidence
// in the source.
type Assumption struct {
	Reason string `json:"reason"`
	Name   string `json:"name,omitempty"`
	Span   Span   `json:"span"`
}

type Path struct {
	// Guard identifies the sole dynamic branch when a path has just one.
	Guard *Value
	// Assumptions are the unknown calls the path passes. The path holds
	// only if each of them returns.
	Assumptions []*Operation
	// Construct marks a path that passes a construct unknown. It is unknown
	// from that construct onward.
	Construct  bool
	TookThen   bool
	Checks     []*Check
	Visits     []*Visit
	Operations []*Operation
	Regions    []*Region
	Exits      []*Exit
	Unknown    bool
	// Merged marks paths that differ only in operations, regions and visits.
	// Those that are listed happen on all of them, and others may on some.
	Merged  bool
	InDoubt bool // only code that is not in the source decides whether a run takes it
	// MayCatch marks a path that also stands for paths with the same checks on
	// which a call failed and a handler took the failure.
	MayCatch bool
	// Doubted are the checks on this path reached only through a doubtful
	// handler, a possible implicit throw, or a condition only unseen code decides.
	Doubted []*Check
	Steps   []Span // of the statements that can lead another way
}

// HasCaughtFailure reports whether the path executed a throw exit that was
// caught by a handler region, or also stands for one that did.
func (p *Path) HasCaughtFailure() bool {
	if p == nil {
		return false
	}
	if p.MayCatch {
		return true
	}
	for _, ex := range p.Exits {
		if ex != nil && ex.Kind == "throw" && ex.Caught {
			return true
		}
	}
	return false
}

// IsSuccessful reports whether the path completes without an unknown construct,
// failure, skip, or uncaught throw exit.
func (p *Path) IsSuccessful() bool {
	if p == nil || p.Unknown {
		return false
	}
	for _, ex := range p.Exits {
		if ex == nil {
			continue
		}
		if (ex.Kind == "fail" && !ex.Caught) || ex.Kind == "skip" || (ex.Kind == "throw" && !ex.Caught) {
			return false
		}
	}
	return true
}

// IsPathSuccessful reports whether p is a successful execution path of t.
func (t *Test) IsPathSuccessful(p *Path) bool {
	return t != nil && !t.Skipped && p.IsSuccessful()
}

// HasExit reports whether the path executed an exit of the given kind.
func (p *Path) HasExit(kind string) bool {
	if p == nil {
		return false
	}
	for _, ex := range p.Exits {
		if ex != nil && ex.Kind == kind {
			return true
		}
	}
	return false
}

// InRegion reports whether the path entered a region of the given kind.
func (p *Path) InRegion(kind string) bool {
	if p == nil {
		return false
	}
	for _, r := range p.Regions {
		if r != nil && r.Kind == kind {
			return true
		}
	}
	return false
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
	Closed  bool // Checks lists every check that its body can make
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

	// What the source that is not known can do. docs/frontend.md says which
	// answers each one makes unknown.
	MayCheck, MayExit, Jumps bool
	// MayReplace says that it may put a double in the place of a function.
	MayReplace bool
	// OfPath says that it is only the reason why a path is unknown.
	OfPath bool
}

// SetOrder places a check among the others of the test, as they run.
func (t *Test) SetOrder(c *Check, order int) {
	if t.checkOrder == nil {
		t.checkOrder = map[*Check]int{}
	}
	t.checkOrder[c] = order
}

// ParseLoss reports a declaration that contains or reads parse loss. It is
// not lowered and is never paired across revisions.
func (t *Test) ParseLoss() bool { return t.lost }

// Lose marks a declaration that contains or reads parse loss.
func (t *Test) Lose() { t.lost = true }

// Incomplete reports any unknown of any extent. What makes only a path unknown is
// left to those who ask about the path.
func (t *Test) Incomplete() bool {
	return slices.ContainsFunc(t.Unknowns, func(u *Unknown) bool { return !u.OfPath })
}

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

// Record adds what is not known, and keeps where each reason was first met.
func (t *Test) Record(u *Unknown) {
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
	t.Record(&Unknown{Reason: reason, Site: site, Extent: DeclarationExtent})
}

func (t *Test) constructUnknown(reason string, site Span) {
	t.Record(&Unknown{Reason: reason, Site: site, Extent: ConstructExtent})
}

func (t *Test) variableUnknown(reason string, site Span, value *Value) {
	t.Record(&Unknown{Reason: reason, Site: site, Extent: VariableExtent, Reach: []*Value{value}})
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
	t.Record(u)
}

// Reached reports whether a call or variable unknown definitely touched v.
// Construct and declaration unknowns act on paths and the whole declaration.
func (t *Test) Reached(v *Value) bool {
	reached, _ := t.ReachedState(v)
	return reached
}

// Supports reports whether claims about every check on v can hold: no
// construct or declaration unknown, and no call or variable unknown reaches
// or has uncertain reachability to v.
func (t *Test) Supports(v *Value) bool {
	if v == nil {
		return !t.Incomplete()
	}
	if t.Widest() > VariableExtent {
		return false
	}
	reached, uncertain := t.ReachedState(v)
	return !reached && !uncertain
}

// IsTestingHandle reports whether v is a resolved framework testing handle
// (such as *testing.T or *testing.TB in Go).
func (v *Value) IsTestingHandle() bool {
	return v != nil && v.TestingHandle
}

// ChecksClosed reports whether no unknown can hold a check on a value under
// test. Unknown calls may still receive the testing handle and literals.
func (t *Test) ChecksClosed() bool {
	return t.Widest() <= VariableExtent && HoldNoCheck(t.Unknowns)
}

// HoldNoCheck says that none of some unknowns got a value under test.
func HoldNoCheck(unknowns []*Unknown) bool {
	for _, u := range unknowns {
		if u.gotTested() {
			return false
		}
	}
	return true
}

// gotTested says that code which is not known got a value that a check could be
// about. A handle and a literal are none.
func (u *Unknown) gotTested() bool {
	return slices.ContainsFunc(u.Reach, func(v *Value) bool { return !v.TestingHandle && !literal(v) })
}

func literal(v *Value) bool {
	switch v.Kind {
	case "number", "text", "bool", "null":
		return len(v.Args) == 0 && len(v.Deps) == 0
	}
	return false
}

func (v *Value) StringValue() (string, bool) {
	if v != nil && v.Text != nil {
		return *v.Text, true
	}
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

// maxReach bounds the values that one walk follows.
const maxReach = 4096

// Reach answers for a number of unknowns which of them may have touched a value.
// What each unknown reaches is walked once, and so is what a value comes from,
// however many unknowns there are. It holds for the values as they were when it was
// made, so it is for tests that are complete.
type Reach struct {
	touched   map[*Value]bitset // the unknowns that reach a value for sure
	active    bitset            // the unknowns that reach anything
	uncertain bitset            // those whose own walk met an unknown value or the bound
	bounded   bitset
	n         int
}

// Touch says which unknowns of a Reach touched one value.
type Touch struct{ reached, uncertain, bounded bitset }

type bitset []uint64

func (b bitset) has(i int) bool { return i/64 < len(b) && b[i/64]&(1<<(i%64)) != 0 }
func (b bitset) set(i int)      { b[i/64] |= 1 << (i % 64) }
func (b bitset) any() bool {
	return slices.ContainsFunc(b, func(word uint64) bool { return word != 0 })
}
func (b bitset) add(o bitset) {
	for i, word := range o {
		b[i] |= word
	}
}

// NewReach walks what the unknowns reach.
func NewReach(unknowns []*Unknown) *Reach {
	r := &Reach{touched: map[*Value]bitset{}, n: len(unknowns)}
	r.active, r.uncertain, r.bounded = r.bits(), r.bits(), r.bits()
	for i, u := range unknowns {
		if u == nil || (u.Extent != CallExtent && u.Extent != VariableExtent) || len(u.Reach) == 0 {
			continue
		}
		r.active.set(i)
		w := walk{seen: map[*Value]bool{}, skip: literal}
		for _, v := range u.Reach {
			w.from(v)
		}
		for v := range w.seen {
			if r.touched[v] == nil {
				r.touched[v] = r.bits()
			}
			r.touched[v].set(i)
		}
		if w.unknown || w.bounded {
			r.uncertain.set(i)
		}
		if w.bounded {
			r.bounded.set(i)
		}
	}
	return r
}

func (r *Reach) bits() bitset { return make(bitset, (r.n+63)/64) }

// At follows what a value comes from. An immutable literal is never reached.
func (r *Reach) At(v *Value) Touch {
	if v == nil || literal(v) || !r.active.any() {
		return Touch{}
	}
	t := Touch{reached: r.bits(), uncertain: r.bits(), bounded: r.bits()}
	w := walk{seen: map[*Value]bool{}}
	w.from(v)
	for x := range w.seen {
		t.reached.add(r.touched[x])
	}
	t.uncertain.add(r.uncertain)
	t.bounded.add(r.bounded)
	if w.unknown || w.bounded {
		t.uncertain.add(r.active)
	}
	if w.bounded {
		t.bounded.add(r.active)
	}
	for i := range t.reached { // a certain answer counts over an open one
		t.uncertain[i] &^= t.reached[i]
		t.bounded[i] &^= t.reached[i]
	}
	return t
}

// Of returns what is known of one unknown: whether it touched the value, and if
// not, whether that is uncertain, and whether the bound is the reason.
func (t Touch) Of(i int) (reached, uncertain, bounded bool) {
	return t.reached.has(i), t.uncertain.has(i), t.bounded.has(i)
}

// Any returns the same for all unknowns together.
func (t Touch) Any() (reached, uncertain bool) {
	reached = t.reached.any()
	return reached, !reached && t.uncertain.any()
}

// walk collects the values that a value comes from.
type walk struct {
	seen             map[*Value]bool
	skip             func(*Value) bool
	unknown, bounded bool
}

func (w *walk) from(v *Value) {
	if v == nil || w.seen[v] || w.skip != nil && w.skip(v) {
		return
	}
	if len(w.seen) >= maxReach {
		w.bounded = true
		return
	}
	w.seen[v] = true
	w.unknown = w.unknown || v.Unknown
	for _, d := range v.Deps {
		w.from(d)
	}
}

// ReachesDetail reports whether a call or variable unknown u may have touched v,
// distinguishing definite reach, inconclusive uncertainty (an unknown value in
// either backward walk), and the bound of a walk. Shared immutable literals never
// link unrelated values.
func (u *Unknown) ReachesDetail(v *Value) (reached, uncertain, bounded bool) {
	return NewReach([]*Unknown{u}).At(v).Of(0)
}

// Reaches is ReachesDetail without the bound.
func (u *Unknown) Reaches(v *Value) (reached, uncertain bool) {
	reached, uncertain, _ = u.ReachesDetail(v)
	return reached, uncertain
}

// ReachedState reports whether any call or variable unknown definitely reaches
// v, or whether that is uncertain.
func (t *Test) ReachedState(v *Value) (reached, uncertain bool) {
	return NewReach(t.Unknowns).At(v).Any()
}
