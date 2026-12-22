package graph

import "slices"

// throwState identifies what a handler could observe about the route that
// enters it. Two throws from one route with equal states reach the same
// handlers with the same checks, guards and exits, so one path covers both.
type throwState struct {
	scope                                            int
	checks, guards, visits, regions, exits, nonempty int
	defers                                           int
	unknown, construct, failed                       bool
}

func (r *route) throwState(scope int) throwState {
	return throwState{
		scope: scope, checks: len(r.Checks), guards: len(r.guards), visits: len(r.Visits), regions: len(r.Regions),
		exits: len(r.Exits), nonempty: len(r.loopNonempty), defers: len(r.defers),
		unknown: r.Unknown, construct: r.Construct, failed: r.failed,
	}
}

// forkThrow splits off the route on which the site at span throws. A later
// site with an unchanged throwState adds no observable path.
func (w *walker) forkThrow(r *route, at Span) []route {
	r.throwSites++
	if w.throwScope == 0 {
		return nil
	}
	state := r.throwState(w.throwScope)
	if r.forkedAt == state {
		return nil
	}
	thrown, ok := w.fork(*r)
	if !ok {
		return nil
	}
	r.forkedAt = state
	thrown.exit, thrown.thrownAt = "call_throw", at
	return []route{thrown}
}

// mergeOpaque folds together routes that already passed a construct unknown and
// that agree on every recorded check, exit, visit, region kind and exception.
// Such a route records no further check and can never prove success, so the
// survivor carries the same uncertainty. Guards on which the routes disagree
// return to unassumed, which keeps every later branch open.
func (w *walker) mergeOpaque(states []route) []route {
	out := states[:0:0]
	for _, r := range states {
		at := slices.IndexFunc(out, func(kept route) bool { return sameOpaque(&kept, &r) })
		if at < 0 {
			out = append(out, r)
			continue
		}
		kept := &out[at]
		for g, taken := range kept.guards {
			if other, ok := r.guards[g]; !ok || other != taken {
				delete(kept.guards, g)
				kept.mergedGuards = true
			}
		}
		kept.mergedGuards = kept.mergedGuards || r.mergedGuards || len(r.guards) != len(kept.guards)
		kept.loopNonempty = nil
		kept.throwSites = max(kept.throwSites, r.throwSites)
		w.slots++
	}
	return out
}

func sameOpaque(a, b *route) bool {
	return a.Construct && b.Construct && a.exit == b.exit && a.failed == b.failed &&
		a.thrown == b.thrown && a.thrownKind == b.thrownKind && a.thrownBuiltin == b.thrownBuiltin && a.thrownCheck == b.thrownCheck &&
		len(a.defers) == 0 && len(b.defers) == 0 &&
		a.activeThrown == b.activeThrown && a.activeThrowKind == b.activeThrowKind && a.activeThrowCheck == b.activeThrowCheck &&
		slices.Equal(a.Checks, b.Checks) &&
		slices.EqualFunc(a.Exits, b.Exits, func(x, y *Exit) bool { return *x == *y }) &&
		slices.EqualFunc(a.Visits, b.Visits, func(x, y *Visit) bool { return *x == *y }) &&
		slices.Equal(regionKinds(a.Regions), regionKinds(b.Regions))
}

// sameOpaqueFailure reports whether two finished paths are both uncertain and
// both end at the same uncaught failure after the same checks. Neither can be
// successful, so the loop iterations that separate them support no claim.
func sameOpaqueFailure(a, b *Path) bool {
	fails := func(ex *Exit) bool { return (ex.Kind == "throw" || ex.Kind == "fail") && !ex.Caught }
	return a.Construct && b.Construct && slices.ContainsFunc(a.Exits, fails) && slices.Equal(a.Checks, b.Checks) &&
		slices.EqualFunc(a.Exits, b.Exits, func(x, y *Exit) bool { return *x == *y }) &&
		slices.Equal(regionKinds(a.Regions), regionKinds(b.Regions))
}

func regionKinds(regions []*Region) []string {
	var kinds []string
	for _, r := range regions {
		if !slices.Contains(kinds, r.Kind) {
			kinds = append(kinds, r.Kind)
		}
	}
	slices.Sort(kinds)
	return kinds
}

// discardThrow marks the exception in flight before a cleanup block, which is
// the last of the first n exits, as swallowed.
func discardThrow(r *route, n int) {
	head := *r
	head.Exits = slices.Clone(r.Exits[:n])
	markCaughtThrow(&head, Span{})
	r.Exits = append(head.Exits, r.Exits[n:]...)
}
