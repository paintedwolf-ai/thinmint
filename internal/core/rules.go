package core

type coreRule struct {
	id     string
	title  string
	risk   string
	advice string
	match  func(c *Check) (bool, string)
}

// coreRules is the ordered list of bundled rules. Order matches the
// historical rule evaluation order so finding order stays identical.
var coreRules = []coreRule{
	{
		id:     "T405",
		title:  "True constant",
		risk:   "The check passes without checking the behavior under test (for a conditional expression, always on the branch where the constant stands).",
		advice: "Replace the constant condition with a check on the computed result.",
		match: func(c *Check) (bool, string) {
			if !c.ConstantTrue {
				return false, ""
			}
			return true, c.ConstantReason
		},
	},
	{
		id:     "T409",
		title:  "Check after expected error",
		risk:   "The expected error exits the block before this trailing check runs in a passing test.",
		advice: "Move the check outside the expected-error block so it runs after the error is caught.",
		match: func(c *Check) (bool, string) {
			ok := c.InExpectedErrorBlock && c.TrailingCheck && c.HasPriorStmtInBlock &&
				c.ReadsCaughtError && !c.CaughtErrorReassigned
			return ok, ""
		},
	},
	{
		id:     "T410",
		title:  "Check only runs on error",
		risk:   "The check runs only inside an error handler; if no error occurs, this test checks nothing.",
		advice: "Require the error (for example with pytest.raises or toThrow). If no error is fine too, check the result instead.",
		match: func(c *Check) (bool, string) {
			if !c.ErrorHandlerOnly {
				return false, ""
			}
			return true, c.ErrorHandlerReason
		},
	},
	{
		id:     "T411",
		title:  "Discarded check",
		risk:   "The check result is discarded, so its value is never checked.",
		advice: "Assert the result or complete the matcher chain.",
		match: func(c *Check) (bool, string) {
			if !c.DiscardedCheck {
				return false, ""
			}
			return true, c.DiscardedReason
		},
	},
}

// IsKnownRuleID reports whether id matches one of the bundled rules.
func IsKnownRuleID(id string) bool {
	for _, r := range coreRules {
		if r.id == id {
			return true
		}
	}
	return false
}

// EvaluateChecks runs the bundled rules against the recognized checks of one file.
func EvaluateChecks(checks []Check) []Finding {
	return evaluateChecksFiltered(checks, nil)
}

func evaluateChecksFiltered(checks []Check, disabled map[string]bool) []Finding {
	if len(checks) == 0 {
		return nil
	}
	var findings []Finding
	for _, r := range coreRules {
		if disabled[r.id] {
			continue
		}
		for i := range checks {
			c := &checks[i]
			if c.Unread {
				continue
			}
			ok, detail := r.match(c)
			if !ok {
				continue
			}
			reason := r.risk
			if detail != "" {
				reason = detail
			}
			findings = append(findings, Finding{
				RuleID:    r.id,
				Title:     r.title,
				Risk:      r.risk,
				Advice:    r.advice,
				Path:      c.Path,
				Line:      c.Span.Line,
				Column:    c.Span.Column,
				CheckText: c.Text,
				Reason:    reason,
				Function:  c.Function,
			})
		}
	}
	return findings
}
