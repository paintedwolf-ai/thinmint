package engine

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thin/internal/graph"
)

type Diagnostic struct {
	Stage       string     `json:"stage"`
	Language    string     `json:"language"`
	Framework   string     `json:"framework"`
	Test        string     `json:"test"`
	Declaration graph.Span `json:"declaration"`
	Checks      int        `json:"checks"`
	Skipped     bool       `json:"skipped"`
	Unresolved  bool       `json:"unresolved"`
	Causes      []Cause    `json:"causes"`
}
type Cause struct {
	Reason string     `json:"reason"`
	Site   graph.Span `json:"site"`
}

func (r *Report) recordDiagnostics(g *Group, t *graph.Test) {
	d := Diagnostic{Language: t.Lang, Framework: t.Framework, Test: g.Test, Declaration: g.Declaration, Checks: len(t.Checks), Skipped: t.Skipped, Unresolved: t.Incomplete}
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
		c := Cause{reason, site}
		if !slices.Contains(d.Causes, c) {
			d.Causes = append(d.Causes, c)
		}
	}
	if d.Checks == 0 && !d.Skipped {
		d.Causes = append(d.Causes, Cause{"no recognized check", d.Declaration})
	}
	// This is the earliest observable gap in the graph. It does not
	// attribute the absence of any particular detector match.
	switch {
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

type Totals struct {
	Stages       map[string]int `json:"stages"`
	Tests        int            `json:"tests"`
	Unresolved   int            `json:"unresolved_tests"`
	Unrecognized int            `json:"unrecognized"`
	Skipped      int            `json:"skipped"`
	Reasons      map[string]int `json:"reasons"`
}

type Breakdown struct {
	Run       Run                           `json:"run"`
	Languages map[string]map[string]*Totals `json:"languages"`
	Affected  []Diagnostic                  `json:"affected"`
}

// Each reason counts a declaration at most once. Different reasons can overlap.
func (r *Report) Breakdown() Breakdown {
	b := Breakdown{Run: r.Run, Languages: map[string]map[string]*Totals{}, Affected: []Diagnostic{}}
	for _, d := range r.Diagnostics {
		byFramework := b.Languages[d.Language]
		if byFramework == nil {
			byFramework = map[string]*Totals{}
			b.Languages[d.Language] = byFramework
		}
		row := byFramework[d.Framework]
		if row == nil {
			row = &Totals{Reasons: map[string]int{}, Stages: map[string]int{}}
			byFramework[d.Framework] = row
		}
		row.Tests++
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
			}
		}
	}
	return b
}
