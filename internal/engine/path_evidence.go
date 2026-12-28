package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A check identifies one assertion. Its path witness must show the same
// assertion failing and being caught on one route. Lowering gives each
// route its own copy of a caught exit, even when a later branch forks.
func (a *arena) pathWitness(m query.Match) (*graph.Path, *graph.Exit) {
	switch subject := m.Subject.Data.(type) {
	case *graph.Path:
		return subject, provenCaughtAssertionExit(a, m)
	case *graph.Check:
		ex := provenCaughtAssertionExit(a, m)
		if ex == nil {
			return nil, nil
		}
		for _, step := range m.Proof {
			if step.Truth != query.True || step.Op != "exists" || len(step.Args) != 1 {
				continue
			}
			n := a.byID[step.Args[0]]
			if n == nil {
				continue
			}
			p, ok := n.Data.(*graph.Path)
			if ok && !p.Unknown && slices.Contains(p.Exits, ex) && slices.Contains(p.Checks, subject) {
				return p, ex
			}
		}
	}
	return nil, nil
}

func (f *Finding) addPath(subject any, decl graph.Span, p *graph.Path, caught *graph.Exit) {
	f.Span = pathLocation(subject, decl, caught)
	if caught != nil {
		f.Evidence = "caught assertion failure"
		if caught.Handler != nil {
			f.addSite(caught.Handler.Span)
		}
	} else {
		f.Evidence = evidence(p)
	}
	for _, visit := range p.Visits {
		f.addSite(visit.Loop.Span)
	}
	for _, step := range p.Steps {
		f.addSite(step)
	}
	for _, op := range p.Assumptions {
		f.addSite(op.Span)
	}
}

// provenCaughtAssertionExit returns the caught assertion exit established by a
// rule's proof (both interception and the originating check are proven), or
// nil when the proof does not establish a caught assertion failure.
func provenCaughtAssertionExit(a *arena, m query.Match) *graph.Exit {
	if a == nil {
		return nil
	}
	caught := map[*graph.Exit]bool{}
	withCheck := map[*graph.Exit]bool{}
	var order []*graph.Exit
	for _, step := range m.Proof {
		if step.Truth != query.True || len(step.Args) == 0 {
			continue
		}
		n := a.byID[step.Args[0]]
		if n == nil {
			continue
		}
		ex, ok := n.Data.(*graph.Exit)
		if !ok || ex == nil || !ex.Caught || ex.Kind != "throw" {
			continue
		}
		switch subject := m.Subject.Data.(type) {
		case *graph.Path:
			if !slices.Contains(subject.Exits, ex) {
				continue
			}
		case *graph.Check:
			if ex.Check != subject {
				continue
			}
		}
		switch step.Op {
		case "exit_caught", "exit_caught_outside_expectation":
			if !caught[ex] {
				order = append(order, ex)
			}
			caught[ex] = true
		case "exit_check":
			withCheck[ex] = true
		}
	}
	for i := len(order) - 1; i >= 0; i-- {
		if withCheck[order[i]] {
			return order[i]
		}
	}
	return nil
}

func pathLocation(x any, decl graph.Span, caughtExit *graph.Exit) graph.Span {
	if p, ok := x.(*graph.Path); ok {
		if caughtExit != nil {
			// Prefer the innermost control-flow step enclosing the proven caught
			// assertion (e.g. the try statement) rather than a fixture or setup loop.
			var best graph.Span
			for _, s := range p.Steps {
				if s.Path == caughtExit.Span.Path && s.Start <= caughtExit.Span.Start && s.End >= caughtExit.Span.End {
					if best.Path == "" || (s.End-s.Start) < (best.End-best.Start) {
						best = s
					}
				}
			}
			if best.Path != "" {
				return best
			}
			if caughtExit.Span.Path != "" {
				return caughtExit.Span
			}
		}
		// Several visits can contribute to the same path. Its first loop
		// may be setup in a different file from the skipped check.
		if len(p.Visits) > 1 && decl.Path != "" {
			return decl
		}
		if len(p.Visits) == 1 && p.Visits[0].Iterations == 0 && p.Visits[0].Loop != nil {
			s := p.Visits[0].Loop.Span
			if s.Path == decl.Path && s.Start >= decl.Start && s.End <= decl.End {
				return s
			}
			if decl.Path != "" {
				return decl
			}
		}
		for _, s := range p.Steps {
			if s.Path == decl.Path && s.Start >= decl.Start && s.End <= decl.End {
				return s
			}
		}
		if decl.Path != "" {
			return decl
		}
	}
	return location(x)
}
