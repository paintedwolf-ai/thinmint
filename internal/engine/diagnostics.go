package engine

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

type Diagnostic struct {
	Change       string          `json:"change,omitempty"`
	Trace        *operationTrace `json:"-"`
	HasFindings  bool            `json:"-"`
	CompleteProd bool            `json:"-"`
	Strongest    []string        `json:"-"`
	Stage        string          `json:"stage"`
	Language     string          `json:"language"`
	Framework    string          `json:"framework"`
	Test         string          `json:"test"`
	Declaration  graph.Span      `json:"declaration"`
	Checks       int             `json:"checks"`
	Skipped      bool            `json:"skipped"`
	Unresolved   bool            `json:"unresolved"`
	Causes       []Cause         `json:"causes"`
}
type QuietDeclaration struct {
	Test        string     `json:"test"`
	Declaration graph.Span `json:"declaration"`
	Framework   string     `json:"framework"`
	Checks      int        `json:"checks"`
	Kinds       []string   `json:"kinds"`
}
type Cause struct {
	Reason string           `json:"reason"`
	Site   graph.Span       `json:"site"`
	Shape  *graph.CallShape `json:"shape,omitempty"`
}

func (r *Report) recordDiagnostics(g *Group, t *graph.Test, hasFindings bool) {
	d := Diagnostic{Change: g.Change, Trace: g.trace, HasFindings: hasFindings, CompleteProd: g.completeProd, Strongest: g.strongest, Language: t.Lang, Framework: t.Framework, Test: g.Test, Declaration: g.Declaration, Checks: len(t.Checks), Skipped: t.Skipped, Unresolved: t.Incomplete()}
	for _, reason := range g.Reasons {
		site := t.ReasonSites[reason]
		if site.Path == "" {
			site = t.Span
		}
		// Query warnings contain individual rule IDs and witness counts.
		// Keep the originals in Run.Warnings, group by cause here.
		if _, kind, ok := strings.Cut(reason, ": "); ok {
			switch kind {
			case "proof replay failed", "proof display limit reached", "tuple budget exhausted":
				reason = kind
			default:
				if strings.HasSuffix(kind, " additional witnesses omitted") {
					reason = "witness limit"
				}
			}
		}
		c := Cause{Reason: reason, Site: site, Shape: t.ReasonShapes[reason]}
		if !slices.ContainsFunc(d.Causes, func(x Cause) bool { return x.Reason == c.Reason && x.Site == c.Site }) {
			d.Causes = append(d.Causes, c)
		}
	}
	if d.Checks == 0 && !d.Skipped && !t.ParseLoss() {
		d.Causes = append(d.Causes, Cause{Reason: "no recognized check", Site: d.Declaration})
	}
	for _, chk := range t.Checks {
		if chk.BroadFailure && chk.CompetingFailure == nil {
			c := Cause{Reason: "broad failure, single opaque call", Site: chk.Span}
			if !slices.ContainsFunc(d.Causes, func(x Cause) bool { return x.Reason == c.Reason && x.Site == c.Site }) {
				d.Causes = append(d.Causes, c)
			}
		}
	}
	// This is the earliest observable gap in the graph. It does not
	// attribute the absence of any particular detector match.
	switch {
	case t.ParseLoss():
		d.Stage = "parse_loss"
	case d.Skipped:
		d.Stage = "skipped"
	case d.Checks == 0:
		d.Stage = "no_checks"
	case slices.ContainsFunc(t.Checks, func(c *graph.Check) bool { return c.Kind == "condition" }):
		d.Stage = "assertion_roles"
	case d.Unresolved:
		d.Stage = "incomplete_graph"
	case len(d.Causes) > 0:
		d.Stage = "analysis_limit"
	default:
		d.Stage = "modeled"
	}
	r.Diagnostics = append(r.Diagnostics, d)
}

type OperationObservation struct {
	Test        string      `json:"test"`
	Declaration graph.Span  `json:"declaration"`
	Operation   graph.Span  `json:"operation"`
	Check       *graph.Span `json:"check,omitempty"`
	Kind        string      `json:"kind"`
	Uncertain   bool        `json:"uncertain,omitempty"`
	Direct      bool        `json:"direct"`
	Complete    bool        `json:"complete"`
	Independent query.Truth `json:"independent"`
	Production  bool        `json:"production"`
}

type operationTrace struct {
	Observations               []OperationObservation
	traced, operations, closed int
}

func (a *arena) operationTrace(t *graph.Test, g *Group) *operationTrace {
	trace := &operationTrace{operations: len(t.Operations)}
	traced := map[*graph.Check]bool{}
	insights := a.insights(t)
	for _, op := range t.Operations {
		info := insights[op]
		if info == nil {
			continue
		}
		if info.complete {
			trace.closed++
		}
		for _, o := range info.observations {
			row := OperationObservation{Test: g.Test, Declaration: g.Declaration, Operation: op.Span, Kind: o.kind, Uncertain: o.uncertain, Direct: o.direct, Complete: info.complete, Independent: o.independent, Production: op.Production}
			if o.check != nil {
				span := o.check.Span
				row.Check = &span
				traced[o.check] = true
			}
			trace.Observations = append(trace.Observations, row)
		}
	}
	trace.traced = len(traced)
	return trace
}

type Totals struct {
	Checks           int            `json:"checks"`
	TracedChecks     int            `json:"traced_checks"`
	Operations       int            `json:"operations"`
	ClosedOperations int            `json:"closed_operations"`
	ExecutionOnly    int            `json:"execution_only"`
	Independent      int            `json:"independent"`
	Dependent        int            `json:"dependent"`
	Unknown          int            `json:"unknown"`
	Stages           map[string]int `json:"stages"`
	Tests            int            `json:"tests"`
	Unresolved       int            `json:"unresolved_tests"`
	Unrecognized     int            `json:"unrecognized"`
	Skipped          int            `json:"skipped"`
	Reasons          map[string]int `json:"reasons"`
	Shapes           map[string]int `json:"shapes,omitempty"`
}

type Breakdown struct {
	Observations  []OperationObservation                   `json:"observations"`
	Run           Run                                      `json:"run"`
	Languages     map[string]map[string]*Totals            `json:"languages"`
	Affected      []Diagnostic                             `json:"affected"`
	QuietComplete map[string]map[string][]QuietDeclaration `json:"quiet_complete"`
}

// Each reason counts a declaration at most once. Different reasons can overlap.
func (r *Report) Breakdown() Breakdown {
	b := Breakdown{Observations: []OperationObservation{}, Run: r.Run, Languages: map[string]map[string]*Totals{}, Affected: []Diagnostic{}, QuietComplete: map[string]map[string][]QuietDeclaration{}}
	for _, d := range r.Diagnostics {
		byFramework := b.Languages[d.Language]
		if byFramework == nil {
			byFramework = map[string]*Totals{}
			b.Languages[d.Language] = byFramework
		}
		row := byFramework[d.Framework]
		if row == nil {
			row = &Totals{Reasons: map[string]int{}, Shapes: map[string]int{}, Stages: map[string]int{}}
			byFramework[d.Framework] = row
		}
		row.Tests++
		row.Checks += d.Checks
		if trace := d.Trace; trace != nil {
			row.TracedChecks += trace.traced
			row.Operations += trace.operations
			row.ClosedOperations += trace.closed
			b.Observations = append(b.Observations, trace.Observations...)
			for _, obs := range trace.Observations {
				switch {
				case obs.Check == nil:
					if obs.Complete {
						row.ExecutionOnly++
					}
				case obs.Independent == query.True:
					row.Independent++
				case obs.Independent == query.False:
					row.Dependent++
				default:
					row.Unknown++
				}
			}
		}
		row.Stages[d.Stage]++
		if d.Skipped {
			row.Skipped++
		}
		if d.Unresolved {
			row.Unresolved++
		}
		if d.Checks == 0 && !d.Skipped {
			row.Unrecognized++
		}
		if len(d.Causes) > 0 {
			b.Affected = append(b.Affected, d)
			for _, cause := range d.Causes {
				row.Reasons[cause.Reason]++
				if cause.Shape != nil {
					row.Shapes[cause.Reason+" ["+cause.Shape.String()+"]"]++
				}
			}
		}
		if !d.HasFindings && !d.Skipped && d.CompleteProd && len(d.Strongest) > 0 {
			top := strongestKind(d.Strongest)
			if top != "" {
				byKind := b.QuietComplete[d.Language]
				if byKind == nil {
					byKind = map[string][]QuietDeclaration{}
					b.QuietComplete[d.Language] = byKind
				}
				byKind[top] = append(byKind[top], QuietDeclaration{
					Test:        d.Test,
					Declaration: d.Declaration,
					Framework:   d.Framework,
					Checks:      d.Checks,
					Kinds:       d.Strongest,
				})
			}
		}
	}
	return b
}
