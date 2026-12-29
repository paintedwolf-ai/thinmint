package core

import (
	"fmt"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/rules"
)

// Registry returns the minimal query vocabulary for the one-file core.
func Registry() query.Registry {
	return query.Registry{
		Scopes: map[string]map[string]string{
			"file": {"file": "File"},
		},
		Fields: map[string]map[string]string{
			"File":  {"checks": "[]Check"},
			"Check": {},
		},
		Facts: map[string][]string{
			"constant_true":           {"Check"},
			"in_expected_error_block": {"Check"},
			"trailing_check":          {"Check"},
			"has_prior_stmt_in_block": {"Check"},
			"reads_caught_error":      {"Check"},
			"caught_error_reassigned": {"Check"},
			"discarded_check":         {"Check"},
			"error_handler_only":      {"Check"},
		},
		Witnesses: map[string][]string{
			"source_span": {"Check"},
		},
	}
}

var (
	bundledOnce sync.Once
	bundledPlan *query.Plan
	bundledErr  error
)

// DefaultPlan compiles and caches the bundled T405, T409, T410, and T411 YAML rules.
func DefaultPlan() (*query.Plan, error) {
	bundledOnce.Do(func() {
		bundledPlan, bundledErr = query.Compile([]query.Source{
			{Name: "rules/core.yaml", Data: rules.CoreYAML, Bundled: true},
		}, Registry())
	})
	return bundledPlan, bundledErr
}

// EvaluateChecks runs plan against the recognized checks of one file.
func EvaluateChecks(plan *query.Plan, checks []Check) []Finding {
	findings, _, _ := evaluateChecksFull(plan, checks)
	return findings
}

func evaluateChecksFull(plan *query.Plan, checks []Check) ([]Finding, int, []query.Cut) {
	if len(checks) == 0 || plan == nil {
		return nil, 0, nil
	}
	checkNodes := make([]*query.Node, 0, len(checks))
	for i := range checks {
		if checks[i].Unread {
			continue
		}
		checkNodes = append(checkNodes, &query.Node{
			ID:   fmt.Sprintf("check:%d", i),
			Data: &checks[i],
		})
	}
	if len(checkNodes) == 0 {
		return nil, 0, nil
	}
	fileNode := &query.Node{
		ID: "file:0",
		Fields: map[string]any{
			"checks": checkNodes,
		},
	}
	res := plan.Eval("file", map[string]any{"file": fileNode}, evalFact)
	if len(res.Matches) == 0 {
		return nil, res.Unknown, res.Cuts
	}
	findings := make([]Finding, 0, len(res.Matches))
	for _, m := range res.Matches {
		c, ok := m.Subject.Data.(*Check)
		if !ok || c == nil {
			continue
		}
		reason := m.Rule.Risk
		if m.Rule.Detail == "constant_reason" && c.ConstantReason != "" {
			reason = c.ConstantReason
		} else if m.Rule.Detail == "discarded_reason" && c.DiscardedReason != "" {
			reason = c.DiscardedReason
		} else if m.Rule.Detail == "error_handler_reason" && c.ErrorHandlerReason != "" {
			reason = c.ErrorHandlerReason
		}
		findings = append(findings, Finding{
			RuleID:    m.Rule.ID,
			Title:     m.Rule.Title,
			Risk:      m.Rule.Risk,
			Advice:    m.Rule.Advice,
			Path:      c.Path,
			Line:      c.Span.Line,
			Column:    c.Span.Column,
			CheckText: c.Text,
			Reason:    reason,
			Function:  c.Function,
		})
	}
	return findings, res.Unknown, res.Cuts
}

func evalFact(name string, args []any) query.Truth {
	if len(args) != 1 {
		return query.Unknown
	}
	n, ok := args[0].(*query.Node)
	if !ok || n == nil {
		return query.Unknown
	}
	c, ok := n.Data.(*Check)
	if !ok || c == nil {
		return query.Unknown
	}
	switch name {
	case "constant_true":
		return boolTruth(c.ConstantTrue)
	case "in_expected_error_block":
		return boolTruth(c.InExpectedErrorBlock)
	case "trailing_check":
		return boolTruth(c.TrailingCheck)
	case "has_prior_stmt_in_block":
		return boolTruth(c.HasPriorStmtInBlock)
	case "reads_caught_error":
		return boolTruth(c.ReadsCaughtError)
	case "caught_error_reassigned":
		return boolTruth(c.CaughtErrorReassigned)
	case "discarded_check":
		return boolTruth(c.DiscardedCheck)
	case "error_handler_only":
		return boolTruth(c.ErrorHandlerOnly)
	default:
		return query.Unknown
	}
}

func boolTruth(v bool) query.Truth {
	if v {
		return query.True
	}
	return query.False
}
