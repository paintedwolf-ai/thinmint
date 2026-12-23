package graph

import "slices"

// RunsInAnother reports whether a test of the file other than t runs the place of
// c on a path on which it passes. The rows of a declaration are different tests,
// and so are those that call one helper. It is unknown where one of them may run
// it, and where c is in a helper that a test gives to other code, or that other files
// can call, and no test here runs it.
func (t *Test) RunsInAnother(c *Check, file []*Test) (runs, known bool) {
	within := func(o *Test) bool { return o.Path == c.Path && o.Start <= c.Start && c.End <= o.End }
	inTest := slices.ContainsFunc(file, within)
	open := !inTest && (c.ByFiles || t.Path != c.Path)
	for _, o := range file {
		// Other code may call it with arguments that no test shows.
		open = open || o != nil && !o.Skipped && slices.ContainsFunc(o.Handed, func(h Span) bool {
			return h.Path == c.Path && h.Start <= c.Start && c.End <= h.End
		})
		if o == nil || o == t || o.Skipped || inTest && !within(o) {
			continue
		}
		switch runs, known := o.runsPlace(c); {
		case runs:
			return true, true
		case !known:
			open = true
		}
	}
	return false, !open
}

// runsPlace reports whether t runs a check at the place of c and passes.
func (t *Test) runsPlace(c *Check) (runs, known bool) {
	if t.bodyControlIncomplete() || len(t.Paths) == 0 {
		return false, false
	}
	has, open := false, false
	for _, own := range t.Checks {
		if own.Span != c.Span {
			continue
		}
		has = true
		for _, p := range t.Paths {
			switch {
			case !slices.Contains(p.Checks, own) || !p.passes():
			case p.Unknown || p.Construct || t.MaySkip || t.unresolvedThrowBefore(p, own):
				open = true
			default:
				return true, true
			}
		}
		open = open || slices.ContainsFunc(t.Regions, func(r *Region) bool { return r.MayBe != "" && t.RegionEncloses(r, own) })
	}
	open = open || has && slices.ContainsFunc(t.Paths, func(p *Path) bool { return p.Unknown || p.Construct })
	return false, !open
}

// passes says that no exit of p fails or skips the test.
func (p *Path) passes() bool {
	return !slices.ContainsFunc(p.Exits, func(ex *Exit) bool {
		return ex.Kind == "skip" || (ex.Kind == "fail" || ex.Kind == "throw") && !ex.Caught
	})
}
