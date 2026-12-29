package core

type coreRule struct {
	id     string
	title  string
	risk   string
	advice string
	match  func(c *Check) (bool, string)
}

// coreRules is the explicit, ordered list of bundled rules (no init registration).
// Order matches rule ID order so finding order stays identical.
var coreRules = []coreRule{
	ruleT405,
	ruleT409,
	ruleT410,
	ruleT411,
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
