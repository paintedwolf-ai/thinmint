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

func pythonBuiltinMaySubtype(sub, sup string) bool {
	if sub == sup {
		return true
	}
	switch sup {
	case "BaseException":
		return true
	case "Exception":
		return sub != "SystemExit" && sub != "KeyboardInterrupt" && sub != "GeneratorExit"
	case "ArithmeticError":
		return sub == "ZeroDivisionError" || sub == "OverflowError" || sub == "FloatingPointError"
	case "LookupError":
		return sub == "IndexError" || sub == "KeyError"
	case "OSError":
		return sub == "FileNotFoundError" || sub == "PermissionError" || sub == "IsADirectoryError" || sub == "FileExistsError" || sub == "TimeoutError" || sub == "ConnectionError"
	case "ValueError":
		return sub == "UnicodeError"
	case "ImportError":
		return sub == "ModuleNotFoundError"
	case "RuntimeError":
		return sub == "NotImplementedError" || sub == "RecursionError"
	}
	return false
}

func matchExpectedFailure(expectedType string, thrown *Value, kind throwKind) clauseMatchKind {
	if expectedType == "" {
		return clauseUncertain
	}
	if expectedType == "BaseException" {
		return clauseDefinite
	}
	if expectedType == "Exception" {
		if kind == throwException || kind == throwAssertion {
			return clauseDefinite
		}
		if thrown != nil && (thrown.Name == "SystemExit" || thrown.Name == "KeyboardInterrupt" || thrown.Name == "GeneratorExit") {
			return clauseNo
		}
		return clauseUncertain
	}
	if expectedType == "AssertionError" && kind == throwAssertion {
		return clauseDefinite
	}
	if thrown != nil && thrown.Name != "" && isKnownNarrowPythonBuiltin(expectedType) && isKnownNarrowPythonBuiltin(thrown.Name) {
		if expectedType == thrown.Name {
			return clauseDefinite
		}
		if !pythonBuiltinMaySubtype(thrown.Name, expectedType) {
			return clauseNo
		}
		return clauseUncertain
	}
	return clauseUncertain
}

func parseNumericNonZero(raw string) (bool, bool) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "_", "")
	if iv, err := strconv.ParseInt(s, 0, 64); err == nil {
		return iv != 0, true
	}
	if fv, err := strconv.ParseFloat(s, 64); err == nil {
		return fv != 0, true
	}
	return false, false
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
	switch lang {
	case "rb":
		switch v.Kind {
		case "null":
			return false, true
		case "number", "text":
			// In Ruby only false and nil are falsy; 0, 0.0, and "" are truthy.
			return true, true
		default:
			return false, false
		}
	case "php":
		switch v.Kind {
		case "null":
			return false, true
		case "number":
			return parseNumericNonZero(v.Raw)
		case "text":
			// In PHP both "" and "0" are falsy.
			s, ok := v.StringValue()
			return s != "" && s != "0", ok
		default:
			return false, false
		}
	case "py", "js", "ts", "tsx":
		switch v.Kind {
		case "null":
			return false, true
		case "number":
			return parseNumericNonZero(v.Raw)
		case "text":
			s, ok := v.StringValue()
			return s != "", ok
		default:
			return false, false
		}
	case "cpp":
		switch v.Kind {
		case "null":
			return false, true
		case "number":
			return parseNumericNonZero(v.Raw)
		default:
			return false, false
		}
	default:
		// Statically typed languages without modeled non-boolean truthiness stay unknown.
		return false, false
	}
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

func hasEarlyExitStep(steps []instruction) bool {
	for _, s := range steps {
		switch s.op {
		case "return", "break", "continue":
			return true
		}
		if hasEarlyExitStep(s.body) || hasEarlyExitStep(s.other) || hasEarlyExitStep(s.cleanup) {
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
	prevForkCall := w.forkCallThrows
	if len(i.clauses) > 0 && hasEarlyExitStep(i.body) {
		w.forkCallThrows = true
	}
	bodyRoutes := w.execute(i.body, []route{r}, canCatchAssertion || catch)
	w.forkCallThrows = prevForkCall

	var out []route
	for _, branch := range bodyRoutes {
		var branches []route
		switch {
		case branch.exit == "throw" && len(i.clauses) > 0:
			definitelyCaught := false
			for _, cl := range i.clauses {
				switch matchCatchClause(cl.scope, branch.thrownKind) {
				case clauseDefinite:
					branches = append(branches, w.enterCatchClause(cl, branch, i.at, catch)...)
					definitelyCaught = true
				case clauseUncertain:
					// Do not fabricate a caught failure path when handler compatibility is unproven.
					// Mark uncertainty on branch so both uncaught and any later definite handler stay uncertain.
					branch.Unknown = true
					branch.Construct = true
				}
				if definitelyCaught {
					break
				}
			}
			if !definitelyCaught {
				branches = append(branches, branch)
			}
		case branch.exit == "call_throw" && len(i.clauses) > 0:
			branch.exit = ""
			definitelyCaught := false
			for _, cl := range i.clauses {
				switch matchCatchClause(cl.scope, throwUnknown) {
				case clauseDefinite:
					if cl.region != nil {
						branch.Regions = append(branch.Regions, cl.region)
					}
					branches = append(branches, w.execute(cl.body, []route{branch}, catch)...)
					definitelyCaught = true
				case clauseUncertain:
					branch.Unknown = true
					branch.Construct = true
					if hb, ok := w.fork(branch); ok {
						if cl.region != nil {
							hb.Regions = append(hb.Regions, cl.region)
						}
						branches = append(branches, w.execute(cl.body, []route{hb}, catch)...)
					}
				}
				if definitelyCaught {
					break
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
