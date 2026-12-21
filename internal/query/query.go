// Package query compiles declarative modules over a host-supplied graph.
// Registry signatures describe the host vocabulary. A field with type []X
// enumerates X nodes. T is a type variable scoped to one fact invocation.
package query

type Registry struct {
	Choices   map[string][]string
	Fields    map[string]map[string]string
	Scopes    map[string]map[string]string
	Facts     map[string][]string
	Witnesses map[string][]string
}

type Node struct {
	Type, ID   string
	Fields     map[string]any // *Node, []*Node or int. Missing or nil means unknown.
	Data       any
	Incomplete map[string]bool // collections whose present items are only a subset
}

type Source struct {
	Name string
	Data []byte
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
	Severity       string            `json:"severity"`
	Claim          string            `json:"claim"`
	Gate           bool              `json:"gate,omitempty"`
	Risk           string            `json:"risk"`
	Advice         string            `json:"advice"`
	AdviceVariants map[string]string `json:"advice_variants,omitempty"`
	Witness        string            `json:"witness"`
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
type Result struct {
	Matches     []Match
	Unknown     int
	Diagnostics []string
}

type Plan struct {
	Rules         []Rule
	Predicates    []Predicate
	Digest        string
	SourceDigests map[string]string
	rules         map[string]*expression
	predicates    map[string]*expression
	raw           map[string]any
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
