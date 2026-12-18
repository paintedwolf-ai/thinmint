package engine

import (
	"github.com/paintedwolf-ai/thinmint/internal/evaluation"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

type Report struct {
	Diagnostics []Diagnostic      `json:"-"`
	Run         Run               `json:"run"`
	Groups      []*Group          `json:"groups"`
	Inventory   []evaluation.Unit `json:"-"`
}
type UnknownSummary struct {
	Extents map[string]int `json:"extents"`
	Causes  map[string]int `json:"causes"`
}
type Run struct {
	TypeScript      bool           `json:"typescript"`
	Compiler        bool           `json:"compiler"`
	Schema          string         `json:"schema"`
	Version         string         `json:"version"`
	OperatorVersion string         `json:"operator_version"`
	Source          string         `json:"source_digest"`
	Base            string         `json:"base,omitempty"`
	Catalog         string         `json:"catalog_digest"`
	Frameworks      string         `json:"frameworks_digest"`
	Files           int            `json:"files"`
	Support         int            `json:"support_files"`
	Tests           int            `json:"tests"`
	Checks          int            `json:"checks"`
	Skipped         int            `json:"skipped"`
	Unrecognized    int            `json:"unrecognized"`
	Unresolved      int            `json:"unresolved_tests"`
	Unknown         int            `json:"unknown_relations"`
	Truncated       int            `json:"truncated"`
	Unknowns        UnknownSummary `json:"unknowns"`
	Warnings        []string       `json:"warnings"`
	Languages       map[string]int `json:"languages"`
	Before          map[string]int `json:"before_filter"`
	After           map[string]int `json:"after_filter"`
	Observations    int            `json:"observations"`
}
type Group struct {
	Change       string `json:"change,omitempty"`
	trace        *operationTrace
	strongest    []string
	completeProd bool
	delta        *evaluation.Delta
	ID           string     `json:"id"`
	Test         string     `json:"test"`
	Language     string     `json:"language"`
	Declaration  graph.Span `json:"declaration"`
	Severity     string     `json:"severity"`
	Checks       int        `json:"checks"`
	Reasons      []string   `json:"limitations,omitempty"`
	Findings     []Finding  `json:"findings"`
}
type Finding struct {
	ReplayScope     string `json:"replay_scope,omitempty"`
	iterationTarget string
	loopKeys        []string
	Binding         string       `json:"binding,omitempty"`
	BindingKey      string       `json:"binding_key,omitempty"`
	ID              string       `json:"id"`
	Rule            query.Rule   `json:"rule"`
	Evidence        string       `json:"evidence"`
	Span            graph.Span   `json:"span"`
	Related         []graph.Span `json:"related,omitempty"`
	Omitted         int          `json:"omitted,omitempty"`
	Witness         *Witness     `json:"witness,omitempty"`
	Proof           []query.Step `json:"proof,omitempty"`
}
type AssumedCall struct {
	Name string     `json:"name"`
	Span graph.Span `json:"span"`
}
type Witness struct {
	Type         string        `json:"type"`
	Value        string        `json:"value"`
	Assumptions  string        `json:"assumptions"`
	AssumedCalls []AssumedCall `json:"assumed_calls,omitempty"`
}

var Version = "local"
