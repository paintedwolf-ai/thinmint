package graph

import (
	"strconv"
	"strings"
)

type catchClause struct {
	at     Span
	scope  catchScope
	caught *Value
	body   []instruction
	region *Region
}

type clauseMatchKind uint8

const (
	clauseNo clauseMatchKind = iota
	clauseUncertain
	clauseDefinite
)

func matchCatchClause(scope catchScope, kind throwKind) clauseMatchKind {
	switch scope {
	case catchAll:
		return clauseDefinite
	case catchException:
		if kind == throwAssertion || kind == throwException {
			return clauseDefinite
		}
		return clauseUncertain
	case catchAssertion:
		if kind == throwAssertion {
			return clauseDefinite
		}
		return clauseUncertain
	default:
		return clauseUncertain
	}
}

// guardValue evaluates a constant condition value under the surface language's
// truthiness semantics, returning (false, false) when the coercion is unknown.
func guardValue(lang string, v *Value) (bool, bool) {
	if v == nil || v.Unknown {
		return false, false
	}
	if v.Kind == "bool" {
		return strings.EqualFold(v.Raw, "true"), true
	}
	if lang == "rb" {
		switch v.Kind {
		case "null":
			return false, true
		case "number", "text":
			// In Ruby only false and nil are falsy; 0, 0.0, and "" are truthy.
			return true, true
		default:
			return false, false
		}
	}
	if v.Kind == "number" {
		raw := strings.ReplaceAll(strings.TrimSpace(v.Raw), "_", "")
		if iv, err := strconv.ParseInt(raw, 0, 64); err == nil {
			return iv != 0, true
		}
		if fv, err := strconv.ParseFloat(raw, 64); err == nil {
			return fv != 0, true
		}
		return false, false
	}
	if v.Kind == "text" {
		s, ok := v.StringValue()
		return s != "", ok
	}
	return false, false
}

// hasMayThrowOp reports whether any executed operation in ops is not proven
// non-throwing (it has failure exits, is unresolved/unknown, or lacks a complete summary).
func hasMayThrowOp(ops []*Operation) bool {
	for _, op := range ops {
		if op == nil {
			continue
		}
		if len(op.FailureExits) > 0 || op.Unknown || op.Summary == nil || !op.Summary.Complete {
			return true
		}
	}
	return false
}

func (w *walker) enterCatchClause(cl catchClause, branch route, tryAt Span, catch bool) []route {
	sentinelMsg, isSentinel := sentinelErrorMessage(branch.thrown)
	markCaughtThrow(&branch, tryAt)
	if cl.region != nil {
		branch.Regions = append(branch.Regions, cl.region)
	}
	prevKind, prevThrown, prevCheck := branch.activeThrowKind, branch.activeThrown, branch.activeThrowCheck
	branch.activeThrowKind = branch.thrownKind
	branch.activeThrown = branch.thrown
	branch.activeThrowCheck = branch.thrownCheck
	branch.exit = ""
	branch.thrownKind = throwUnknown
	branch.thrown = nil
	branch.thrownCheck = nil
	before := len(branch.Checks)
	branches := w.execute(cl.body, []route{branch}, catch)
	for k := range branches {
		branches[k].activeThrowKind = prevKind
		branches[k].activeThrown = prevThrown
		branches[k].activeThrowCheck = prevCheck
	}
	if isSentinel && cl.caught != nil {
		for k := range branches {
			if sentinelRefuted(branches[k].Checks[before:], cl.caught, sentinelMsg) {
				branches[k].failed = true
				branches[k].Exits = append(branches[k].Exits, &Exit{Kind: "fail", Span: tryAt})
			}
		}
	}
	return branches
}

func (w *walker) executeTry(i instruction, r route, catch bool) []route {
	if i.region != nil {
		r.Regions = append(r.Regions, i.region)
	}
	canCatchAssertion := false
	for _, cl := range i.clauses {
		if cl.scope >= catchAssertion {
			canCatchAssertion = true
			break
		}
	}
	beforeOps := len(r.Operations)
	beforeExits := len(r.Exits)
	var out []route
	for _, branch := range w.execute(i.body, []route{r}, canCatchAssertion || catch) {
		var branches []route
		switch {
		case branch.exit == "throw" && len(i.clauses) > 0:
			definitelyCaught := false
			uncertainMatch := false
			for _, cl := range i.clauses {
				switch matchCatchClause(cl.scope, branch.thrownKind) {
				case clauseDefinite:
					branches = append(branches, w.enterCatchClause(cl, branch, i.at, catch)...)
					definitelyCaught = true
				case clauseUncertain:
					uncertainMatch = true
					if fb, ok := w.fork(branch); ok {
						fb.Unknown = true
						fb.Construct = true
						branches = append(branches, w.enterCatchClause(cl, fb, i.at, catch)...)
					}
				}
				if definitelyCaught {
					break
				}
			}
			if !definitelyCaught {
				if uncertainMatch {
					branch.Unknown = true
					branch.Construct = true
				}
				branches = append(branches, branch)
			}
		case (branch.exit == "return" || branch.exit == "break" || branch.exit == "continue") && len(i.clauses) > 0 && hasMayThrowOp(branch.Operations[beforeOps:]):
			branches = append(branches, branch)
			if thrown, ok := w.fork(branch); ok {
				thrown.exit = ""
				if len(thrown.Exits) > beforeExits {
					thrown.Exits = thrown.Exits[:beforeExits]
				}
				for _, cl := range i.clauses {
					if hb, ok := w.fork(thrown); ok {
						if cl.region != nil {
							hb.Regions = append(hb.Regions, cl.region)
						}
						branches = append(branches, w.execute(cl.body, []route{hb}, catch)...)
					}
				}
			}
		case branch.exit == "" && len(i.clauses) > 0 && !hasCheckStep(i.body) && hasCallStep(i.body):
			branches = append(branches, branch)
			for _, cl := range i.clauses {
				if !hasCheckStep(cl.body) {
					continue
				}
				if caught, ok := w.fork(branch); ok {
					if cl.region != nil {
						caught.Regions = append(caught.Regions, cl.region)
					}
					before := len(caught.Checks)
					for _, cb := range w.execute(cl.body, []route{caught}, catch) {
						if len(cb.Checks) > before {
							branches = append(branches, cb)
						}
					}
				}
			}
		default:
			branches = []route{branch}
		}
		for _, b := range branches {
			if i.cleanupRegion != nil {
				b.Regions = append(b.Regions, i.cleanupRegion)
			}
			out = append(out, w.finish(i.cleanup, b, catch)...)
		}
	}
	return out
}
