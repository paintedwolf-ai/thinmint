package core

import (
	"fmt"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// BundledRulesYAML declares T405 and T409 in the shared YAML rule language.
// Temporary severity/claim/witness fields are required by the current query
// compiler and will be removed when the old engine is deleted in Step 3 (581).
const BundledRulesYAML = `schema: thinmint.rules/v1
rules:
- id: T405
  title: True constant
  scope: file
  severity: high
  claim: cannot_fail
  select:
    from: file.checks
    as: item
    where:
      fact: [constant_true, item]
  witness: source_span
  risk: The check always passes, even when the behavior under test is wrong.
  advice: Replace the constant condition with a check on the computed result.
- id: T409
  title: Check after expected error
  scope: file
  severity: high
  claim: cannot_fail
  select:
    from: file.checks
    as: item
    where:
      all:
      - fact: [in_expected_error_block, item]
      - fact: [trailing_check, item]
      - fact: [has_prior_stmt_in_block, item]
      - fact: [reads_caught_error, item]
      - not:
          fact: [caught_error_reassigned, item]
  witness: source_span
  risk: The expected error exits the block before this trailing check runs in a passing test.
  advice: Move the check outside the expected-error block so it runs after the error is caught.
`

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

// DefaultPlan compiles and caches the bundled T405 + T409 YAML rules.
func DefaultPlan() (*query.Plan, error) {
	bundledOnce.Do(func() {
		bundledPlan, bundledErr = query.Compile([]query.Source{
			{Name: "rules/core.yaml", Data: []byte(BundledRulesYAML), Bundled: true},
		}, Registry())
	})
	return bundledPlan, bundledErr
}

// EvaluateChecks runs plan against the recognized checks of one file.
func EvaluateChecks(plan *query.Plan, checks []Check) []Finding {
	if len(checks) == 0 || plan == nil {
		return nil
	}
	checkNodes := make([]*query.Node, len(checks))
	for i := range checks {
		checkNodes[i] = &query.Node{
			ID:   fmt.Sprintf("check:%d", i),
			Data: &checks[i],
		}
	}
	fileNode := &query.Node{
		ID: "file:0",
		Fields: map[string]any{
			"checks": checkNodes,
		},
	}
	res := plan.Eval("file", map[string]any{"file": fileNode}, evalFact)
	if len(res.Matches) == 0 {
		return nil
	}
	findings := make([]Finding, 0, len(res.Matches))
	for _, m := range res.Matches {
		c, ok := m.Subject.Data.(*Check)
		if !ok || c == nil {
			continue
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
			Function:  c.Function,
		})
	}
	return findings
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
