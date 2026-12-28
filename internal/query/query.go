// Package query compiles declarative modules over a host-supplied graph.
// Registry signatures describe the host vocabulary. A field with type []X
// enumerates X nodes. T is a type variable scoped to one fact invocation.
package query

import "fmt"

// FactMeta documents a registered fact for rule authors and invariants.
type FactMeta struct {
	Class       string // "primitive", "derivable", or "replay"
	Question    string
	Description string
	UnknownWhen string
}

type Registry struct {
	Choices   map[string][]string
	Fields    map[string]map[string]string
	Scopes    map[string]map[string]string
	Facts     map[string][]string
	FactDocs  map[string]FactMeta
	Witnesses map[string][]string
}

// Example is an inline inert test case carried by a rule.
type Example struct {
	Name         string            `json:"name"`
	Surface      string            `json:"surface"`
	Expect       string            `json:"expect"` // "match", "clear", or "unknown"
	Before       map[string]string `json:"before,omitempty"`
	Files        map[string]string `json:"files"`
	Target       string            `json:"target,omitempty"`
	Span         string            `json:"span,omitempty"`
	WitnessType  string            `json:"witness_type,omitempty"`
	WitnessValue *string           `json:"witness_value,omitempty"`
}

type Node struct {
	ID     string
	Fields map[string]any // *Node, []*Node or int. Missing or nil means unknown.
	Data   any
	Gaps   map[string]Omission // causes of incomplete evidence
}

// Omission distinguishes ordinary uncertainty from missing evidence due
// to a resource bound. A derived collection can have several causes.
type Omission uint8

const (
	Partial Omission = 1 << iota
	SliceBound
	ObservationBound
)

func (g Omission) Limited() bool { return g&(SliceBound|ObservationBound) != 0 }

func (n *Node) Incomplete(field string) bool { return n.Gaps[field] != 0 }

func (n *Node) Mark(g Omission, fields ...string) {
	if g == 0 {
		return
	}
	if n.Gaps == nil {
		n.Gaps = make(map[string]Omission)
	}
	for _, field := range fields {
		n.Gaps[field] |= g
	}
}

// Facts on a node can also depend on a bounded collection. Reserve a
// separate key from field names, just as for multiplicity.
func (n *Node) MarkFact(g Omission, name string) { n.Mark(g, "?"+name) }

// A field name cannot be empty. Reserve this key for the node itself.
const multiplicity = ""

// Grouped items can witness existence without settling a count.
func (n *Node) MarkGrouped() { n.Mark(Partial, multiplicity) }

type Source struct {
	Name    string
	Data    []byte
	Bundled bool // shipped with thinmint, so a clash is reported at the other definition
}
type Span struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

type Rule struct {
	ID             string            `json:"id"`
	Title          string            `json:"title"`
	Scope          string            `json:"scope"`
	About          string            `json:"about,omitempty"`
	Severity       string            `json:"severity"`
	Claim          string            `json:"claim"`
	Gate           bool              `json:"gate,omitempty"`
	Risk           string            `json:"risk"`
	Advice         string            `json:"advice"`
	AdviceVariants map[string]string `json:"advice_variants,omitempty"`
	Witness        string            `json:"witness"`
	Examples       []Example         `json:"examples,omitempty"`
	Span           Span              `json:"span"`
}
type Predicate struct {
	Name   string   `json:"name"`
	Span   Span     `json:"span"`
	Params []string `json:"params"` // ordered name:type bindings
}

type Truth string

const (
	True    Truth = "true"
	False   Truth = "false"
	Unknown Truth = "unknown"
)

type Step struct {
	Op    string   `json:"op"` // native fact name, predicate name or logical operator
	Span  Span     `json:"span"`
	Args  []string `json:"args,omitempty"` // graph IDs or literal operands
	Truth Truth    `json:"truth"`
}
type Match struct {
	Rule    Rule
	Subject *Node
	Proof   []Step
}

// Gap is what left a rule without an answer: a fact, a guard, a reference that
// is not complete, or a limit.
type Gap struct{ Rule, Name string }

type Result struct {
	Matches []Match
	Unknown int
	Open    []Gap // what is behind Unknown, each once
	Cuts    []Cut
}

// Limit is a bound that ends work before it is done.
type Limit string

const (
	SliceLimit       Limit = "assertion slice limit"
	ObservationLimit Limit = "observation limit"
	TupleBudget      Limit = "tuple budget exhausted"
	ProofBudget      Limit = "proof replay budget exhausted"
	ProofReplay      Limit = "proof replay failed"
	ProofDisplay     Limit = "proof display limit reached"
	WitnessLimit     Limit = "witness limit"
)

// OmitsAnswers distinguishes missing results from shortened evidence.
func (l Limit) OmitsAnswers() bool { return l != ProofDisplay }

func (l Limit) Evidence() bool { return l == SliceLimit || l == ObservationLimit }

// Cut says that a limit ended work, and on which rule if it was one rule.
type Cut struct {
	Rule    *Rule
	Limit   Limit
	Omitted int // witnesses that a finding does not show
}

func (c Cut) String() string {
	s := string(c.Limit)
	if c.Limit == WitnessLimit {
		s = fmt.Sprintf("%d additional witnesses omitted", c.Omitted)
	}
	if c.Rule != nil {
		s = c.Rule.ID + ": " + s
	}
	return s
}

type Plan struct {
	Rules      []Rule
	Predicates []Predicate
	Digest     string
	Pack       *Pack // the explicitly selected pack, if any
	rules      map[string]*expression
	predicates map[string]*expression
	raw        map[string]any
}

// expression is the immutable, compiled tree. Every variable in a definition
// is assigned a local slot. Predicate calls have separate evaluation frames.
type expression struct {
	op, name string
	span     Span
	args     []*expression
	slot     int
	fields   []string
	number   int
}
