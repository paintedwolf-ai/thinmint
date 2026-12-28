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

// RowKind describes registration independently of how many inputs were read.
type RowKind uint8

const (
	SingleTest RowKind = iota
	IndexedRow
	UnidentifiedRows
)

type Parameter struct {
	Key      *Value // bound dense position or written map key
	MapEntry bool   // a missing key leaves the scalar identity open
	Value    *Value
	Name     string // resolved key of a named binding, empty for ordered inputs
}

type Test struct {
	DeclarationHash [32]byte
	LiteralRowHash  *[32]byte
	RowKind         RowKind
	HasWrites       bool
	lost, failed    bool
	Framework       string
	ReasonSites     map[string]Span
	Span
	Name, Lang    string
	Container     []string
	Skipped       bool
	MaySkip       bool // some path skips it, or may
	Unknowns      []*Unknown
	Assumed       []Assumption
	Reasons       []string
	Checks        []*Check
	Elsewhere     []*Check // of a result of this test, in its parent or in a subtest
	Values        []*Value
	Operations    []*Operation
	Loops         []*Loop
	Paths         []*Path
	Regions       []*Region
	Exits         []*Exit
	Parameters    []Parameter
	Cost          Cost
	checkOrder    map[*Check]int
	compileChecks map[Span]struct{}
}

// CompileCheck counts each source site once, even in a helper called repeatedly.
func (t *Test) CompileCheck(at Span) {
	if t.compileChecks == nil {
		t.compileChecks = make(map[Span]struct{})
	}
	t.compileChecks[at] = struct{}{}
}

// CheckCount includes checks that have no runtime execution.
func (t *Test) CheckCount() int { return len(t.Checks) + len(t.compileChecks) }

const (
	WorkLimit = "work limit"
	SizeLimit = "size limit"
)

// StopsReading distinguishes limits that end a test walk from bounds that
// leave individual paths or helper calls uncertain.
func StopsReading(limit string) bool {
	return limit == WorkLimit || limit == SizeLimit
}

// Cost is what it took to read a test. Work counts values and their inputs,
// events on paths, and compared choices. A test that another one starts has
// none of its own, since the two are read together.
type Cost struct {
	Work    int
	Entered int      // work in called functions, measured for cost tests
	Limits  []string // the bounds that the test reached, in order of their names
	Unread  bool     // a row that was left out, since rows before it reached a bound
}

// Region is a lexical or dynamic scope inside a test declaration.
type Region struct {
	Kind       string // body, branch, loop, handler, cleanup, helper, expected_failure, detached, uninvoked
	MayBe      string // another kind that it perhaps is: a branch a handler, a function uninvoked
	Parent     *Region
	Span       Span
	Order      int
	Checks     []*Check
	Operations []*Operation
	Exits      []*Exit
	// Helpers also produce values and loops, including loops with no visits.
	// The ranges in the test include nested helpers and exclude the end.
	ValuesFrom, ValuesTo int
	LoopsFrom, LoopsTo   int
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
	MayBeCaught   bool    // source exit intercepted on at least one path
	Implicit      bool    // raised by a call or expression, with no throw statement
	Certain       bool    // it happens whenever control gets here
	GoesOn        *Region // of a caught exit on a path: where the code runs that comes next
	Handler       *Region // of a caught exit on a path: the handler region that caught it, if any
	ExpectedBy    *Check  // the expected-failure check that accepted this exit on this path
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
		if u.Extent == DeclarationExtent && (u.MayExit || u.Jumps) {
			return true
		}
	}
	return false
}

// OnModeledPath reports whether a modeled path reaches c. A check can
// be known to run even if a later step makes the path uncertain.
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
		if p.Unknown {
			anyUnknown = true
		}
	}
	if anyUnknown || slices.ContainsFunc(t.EnclosingRegions(c), func(r *Region) bool { return r.MayBe == "uninvoked" }) {
		return false, false
	}
	return false, true
}

// ChecksNothingOn reports whether no check runs on p. It is unknown where the
// path may invoke a test callback or pass a subject to unknown code.
func (t *Test) ChecksNothingOn(p *Path) (nothing, known bool) {
	if t == nil || p == nil || t.Widest() > VariableExtent || p.Unknown {
		return false, false
	}
	if len(p.Checks) > 0 {
		return false, true
	}
	for _, u := range t.Unknowns {
		if op, hidden := u.HiddenCheck(); hidden && (op == nil || p.Merged || slices.Contains(p.Operations, op)) {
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

// inDoubt says that p gets to c only through an uncertain transfer.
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
		if p.Unknown || p.MayCatch || t.inDoubt(p, c) {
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

// BindingMatch compares the names written as check operands.
type BindingMatch uint8

const (
	BindingUnknown BindingMatch = iota
	SameBinding
	NotSameBinding
)

// TypeDomain describes the accepted values before negation. A check can
// assert a type without establishing which concrete values satisfy it.
type TypeDomain uint8

const (
	UnknownDomain TypeDomain = iota
	TextDomain
	BooleanDomain
	NumberDomain
	IntegerOrBoolDomain
	FloatDomain
	ListDomain
	ObjectDomain
	PendingDomain
)

type Check struct {
	Comparison *Value // condition split into operands during lowering
	CallSite   Span
	SameType   bool // equality requires the same operand type
	Fatal      bool
	Binding    BindingMatch
	Accepts    TypeDomain
	Caught     *Value
	Span
	Kind, Expr, Variant string
	ExpressionHash      [32]byte // parsed subject, independent of displayed text
	ExpectedFailures    []string
	Operands, Controls  []*Value
	Message             *Value
	Original            []string
}

// NumberKind preserves the numeric category erased by normalization.
type NumberKind uint8

const (
	UnknownNumber NumberKind = iota
	DefaultNumber
	IntegerNumber
	RealNumber
	CharacterNumber
)

// ValueSemantics records literal details and access semantics.
type ValueSemantics struct {
	decodedText     bool
	BareForm        bool // kind and name fully describe the syntax of a leaf
	NumberMayBeBool bool // the numeric type also admits boolean results
	NumberKind      NumberKind
	IndexAccess     bool
	ItemsComplete   bool // Args lists every element once in index order
	Representative  bool // stands for an arbitrary item of a loop
	NeedsKey        bool // an entry that a lookup by key gives, or fails for want of it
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

// ValueMutation links a value to its possible writer and prior contents.
type ValueMutation struct {
	// PossibleWriter links a later unknown load to a call that received
	// its address. The call need not have written to the storage.
	PossibleWriter *Operation
	// Was is what the same place held before code that may have changed it.
	Was *Value
}

// TruthOrigin distinguishes current control flow from a guarantee that
// survives a change to the value supplied by production code.
type TruthOrigin uint8

const (
	NoTruth TruthOrigin = iota
	CurrentTruth
	ConstructedTruth
	HandleTruth
)

func (v *Value) AlwaysTruthy() bool { return v.Truth != NoTruth }

func (v *Value) TruthByConstruction() bool {
	return v.Truth == ConstructedTruth || v.Truth == HandleTruth
}

type Value struct {
	ValueMutation
	Cardinality *CardinalityInputs
	Span
	Kind, Raw, Name, Type string
	Args, Deps            []*Value
	Receiver              *Value
	Origin                *Operation

	// Keep byte-sized facts together to avoid padding every value.
	ValueSemantics
	TestingHandle, MemberCall bool
	iterationBound            cardinality
	IterKind                  IteratorKind

	// Killed: another value took its place before anything read it. Mutated: code
	// may have changed what it holds.
	Killed, Mutated bool

	Unknown, Double, DoubleAutoMembers, Wildcard, Ambient bool
	Truth                                                 TruthOrigin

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
	v.AnyOrigin(func(x *Value) bool {
		left[x] = true
		return false
	})
	return o.AnyOrigin(func(x *Value) bool {
		return left[x]
	})
}

// AnyOrigin visits v and every value it may still hold through uncertain
// writes (Was) or control-flow joins (JoinKind), visiting each node at most
// once and stopping early when visit returns true.
func (v *Value) AnyOrigin(visit func(*Value) bool) bool {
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

// Summary identifies the invoked definition. Complete means its calls
// are resolved and the function has no test actions. Effects belong to
// the operation and checks to the test.
type Summary struct {
	Span
	Complete bool
}

// Output separates result dependence from argument evaluation. Inputs include
// guard dependencies and can be known without exhausting the dependencies.
// Identity is set only for an unchanged formal parameter.
type Output struct {
	Span
	Result   *Value
	Inputs   []*Value
	Identity *Value
	Complete bool
}

type Operation struct {
	Roles            *ArgumentRoles // nil for positional arguments
	Discarded        bool
	ResultTypes      []string // of each result: slice, pointer, a type outside the tree as its file can write it in full, or empty
	Membership       *Membership
	Outputs          []*Output // a modeled operation can describe its result without a local definition
	Summary          *Summary
	Returned         *Value
	ConfiguredReturn bool         // a double was given a direct return value
	Replacement      *Replacement // of a call that puts a double in the place of a function
	Span
	Name, Target, StableTarget       string
	Results, Arguments               []*Value
	VerdictChecks                    []*Check
	Effects                          []*Effect
	FailureExits                     []Span
	FailureTypes                     []string
	Setup                            bool // a test double or scoped state
	Production, Pure, Total, Unknown bool
	HiddenCalls                      bool // the operation may run calls omitted from the graph
	MayBeProduction                  bool // it is not known whether it is part of the tests
}

// ArgumentRoles describes how the call supplies its arguments, before any
// parameter binding. A spread may supply more than one parameter.
type ArgumentRoles struct {
	Labels    []string // keyword, empty for positional, * for sequence spread, ** for mapping spread
	Uncertain bool
}

// Effect records a write. A missing subject leaves its target open.
type Effect struct {
	Span
	Subject  *Value
	Possible []*Value // inputs that may have been written when Subject is unknown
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
	TookThen    bool
	Checks      []*Check
	Visits      []*Visit
	Operations  []*Operation
	Regions     []*Region
	Exits       []*Exit
	Unknown     bool
	// Merged marks paths that differ only in operations, regions and visits.
	// Those that are listed happen on all of them, and others may on some.
	Merged bool
	// MayCatch marks a path that also stands for paths with the same checks on
	// which a call failed and a handler took the failure.
	MayCatch bool
	// SettlementOpen marks an unresolved result observed by the runner.
	SettlementOpen bool
	// GuardIncomplete distinguishes a missing guard from a path with no
	// open decision. A merged history can lose the single controlling value.
	GuardIncomplete bool
	// Doubted lists checks reached only through an uncertain transfer on this path.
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
// unresolved result, failure, skip, or uncaught throw exit.
func (p *Path) IsSuccessful() bool {
	if p == nil || p.Unknown || p.SettlementOpen {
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
	Collection *Span
	Span
	Guard       *Value
	Element     *Value
	Checks      []*Check
	Interrupted bool // control can leave the body before exhausting its input
	Closed      bool // Checks lists every check that its body can make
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

// CheckCoverage distinguishes knowing the source sites from knowing what
// all invocations check. Neither says a particular path runs the check.
type CheckCoverage uint8

const (
	NoCallback CheckCoverage = iota
	OpenChecks
	KnownSites
	KnownChecks
)

// Unknown is a construct thinmint could not type. Reach lists the values a
// call or variable unknown may touch. Values that depend on them are reached
// too. A call cannot rebind a caller's local, touch a value it was not
// given or suppress the failure of a later check.
type Unknown struct {
	Reason     string
	Site       Span
	Extent     Extent
	Call       *Operation
	CallbackAt *Operation // a call that may run test code on this path
	Reach      []*Value

	// What the source that is not known can do. docs/frontend.md says which
	// answers each one makes unknown.
	MayCheck, MayExit, Jumps bool
	// OfPath says that it is only the reason why a path is unknown.
	OfPath bool

	Callback CheckCoverage // what an earlier direct invocation established

	walked *walked
	place  int
}

// Membership connects a lookup in a callee to a declared collection.
type Membership struct {
	Collection, Lookup Span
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

// Failed reports a declaration that could not be read because of a defect in thinmint.
func (t *Test) Failed() bool { return t.failed }

// Fail marks a declaration that could not be read because of a defect in thinmint.
func (t *Test) Fail() { t.failed = true }

// Unread reports a declaration of which no facts are known, for either cause.
func (t *Test) Unread() bool { return t.lost || t.failed }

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
	}
}

// TruncateUnknowns restores the evidence from before a speculative walk.
func (t *Test) TruncateUnknowns(n int, lost bool) {
	t.lost = lost
	if n >= len(t.Unknowns) {
		return
	}
	t.Unknowns = t.Unknowns[:n]
	t.Reasons = nil
	t.ReasonSites = nil
	for _, u := range t.Unknowns {
		if !slices.Contains(t.Reasons, u.Reason) {
			t.Reasons = append(t.Reasons, u.Reason)
			if t.ReasonSites == nil {
				t.ReasonSites = map[string]Span{}
			}
			t.ReasonSites[u.Reason] = u.Site
		}
	}
}

func (t *Test) declarationUnknown(reason string, site Span) {
	t.Record(&Unknown{Reason: reason, Site: site, Extent: DeclarationExtent})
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

func (t *Test) ChecksClosed() bool { return t.CheckCoverage() == KnownChecks }

func (t *Test) CheckCoverage() CheckCoverage {
	coverage := KnownChecks
	for _, u := range t.Unknowns {
		coverage = min(coverage, u.CheckCoverage())
		if coverage == OpenChecks {
			break
		}
	}
	return coverage
}

func (u *Unknown) CheckCoverage() CheckCoverage {
	if u.Extent > VariableExtent || u.reachesSubject() {
		return OpenChecks
	}
	if u.Callback != NoCallback {
		return u.Callback
	}
	return KnownChecks
}

// HiddenCheck asks about execution on a path, even at a known site.
// A passed callback can check its arguments without reading captured data.
func (u *Unknown) HiddenCheck() (*Operation, bool) {
	if u.Callback != NoCallback {
		return u.CallbackAt, true
	}
	return u.Call, u.reachesSubject()
}

// reachesSubject reports whether unknown code got a value under test,
// excluding testing handles and literals.
func (u *Unknown) reachesSubject() bool {
	return slices.ContainsFunc(u.Reach, func(v *Value) bool { return !v.TestingHandle && !literal(v) })
}

func literal(v *Value) bool {
	switch v.Kind {
	case "number", "imaginary", "text", "bool", "null":
		return len(v.Args) == 0 && len(v.Deps) == 0
	}
	return false
}

func (v *Value) StringValue() (string, bool) {
	if text, ok := v.DecodedText(); ok {
		return text, true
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
