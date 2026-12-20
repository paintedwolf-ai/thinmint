package engine

import (
	"fmt"
	"math"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// CandidateValue is a typed concrete replacement value replayed against checks.
type CandidateValue struct {
	Kind   string // "text", "number", "bool", "null", "collection"
	Text   string
	Number float64
	Bool   bool
	Length int
	Label  string
}

// EvaluateCheck answers whether candidate satisfies c under three-valued logic.
// Unmodeled check kinds, unknown operands, or type mismatches yield Unknown.
func EvaluateCheck(c *graph.Check, cand CandidateValue) query.Truth {
	if c == nil || c.IsInert() || c.Kind == "condition" {
		return query.Unknown
	}
	res := evalCheckBase(c, cand)
	if c.Variant == "negated" {
		switch res {
		case query.True:
			return query.False
		case query.False:
			return query.True
		default:
			return query.Unknown
		}
	}
	return res
}

func evalCheckBase(c *graph.Check, cand CandidateValue) query.Truth {
	switch c.Kind {
	case "present":
		if cand.Kind == "null" {
			return query.False
		}
		return query.True
	case "truthy":
		switch cand.Kind {
		case "null":
			return query.False
		case "bool":
			return truth(cand.Bool)
		case "number":
			return truth(cand.Number != 0)
		case "text":
			return truth(cand.Text != "")
		case "collection":
			return truth(cand.Length > 0)
		}
		return query.Unknown
	case "equal":
		if len(c.Operands) < 2 || c.Operands[1] == nil || c.Operands[1].Unknown {
			return query.Unknown
		}
		exp := c.Operands[1]
		switch cand.Kind {
		case "text":
			if s, ok := exp.StringValue(); ok {
				return truth(cand.Text == s)
			}
		case "number":
			if f, ok := parseFloatLiteral(exp); ok {
				return truth(cand.Number == f)
			}
		case "bool":
			if exp.Kind == "bool" {
				return truth(cand.Bool == strings.EqualFold(exp.Raw, "true"))
			}
		case "null":
			return truth(exp.Kind == "null")
		case "collection":
			if exp.Kind == "text" || exp.Kind == "number" || exp.Kind == "bool" || exp.Kind == "null" {
				return query.False
			}
		}
		return query.Unknown
	case "allclose":
		if cand.Kind != "number" || len(c.Operands) < 3 {
			return query.Unknown
		}
		exp, ok1 := parseFloatLiteral(c.Operands[1])
		tol, ok2 := parseFloatLiteral(c.Operands[2])
		if !ok1 || !ok2 || tol < 0 {
			return query.Unknown
		}
		return truth(math.Abs(cand.Number-exp) <= tol)
	case "gt", "ge", "lt", "le":
		if cand.Kind != "number" || len(c.Operands) < 2 {
			return query.Unknown
		}
		exp, ok := parseFloatLiteral(c.Operands[1])
		if !ok {
			return query.Unknown
		}
		switch c.Kind {
		case "gt":
			return truth(cand.Number > exp)
		case "ge":
			return truth(cand.Number >= exp)
		case "lt":
			return truth(cand.Number < exp)
		case "le":
			return truth(cand.Number <= exp)
		}
	case "prefix", "suffix", "contains":
		if cand.Kind != "text" || len(c.Operands) < 2 {
			return query.Unknown
		}
		s, ok := c.Operands[1].StringValue()
		if !ok {
			return query.Unknown
		}
		switch c.Kind {
		case "prefix":
			return truth(strings.HasPrefix(cand.Text, s))
		case "suffix":
			return truth(strings.HasSuffix(cand.Text, s))
		case "contains":
			return truth(strings.Contains(cand.Text, s))
		}
	case "excludes":
		if cand.Kind != "text" || len(c.Operands) < 2 {
			return query.Unknown
		}
		s, ok := c.Operands[1].StringValue()
		if !ok {
			return query.Unknown
		}
		return truth(!strings.Contains(cand.Text, s))
	case "length":
		if cand.Kind != "collection" && cand.Kind != "text" {
			return query.Unknown
		}
		if len(c.Operands) < 2 {
			return query.Unknown
		}
		exp, ok := parseFloatLiteral(c.Operands[1])
		if !ok {
			return query.Unknown
		}
		n := cand.Length
		if cand.Kind == "text" {
			n = len(cand.Text)
		}
		return truth(float64(n) == exp)
	}
	return query.Unknown
}

// GenerateCandidates produces typed concrete candidate values for the named
// generator kind. Returns nil when no grounded candidate exists.
func GenerateCandidates(kind string, subject *graph.Value, t *graph.Test) []CandidateValue {
	switch kind {
	case "empty":
		return []CandidateValue{
			{Kind: "text", Text: "", Label: `""`},
			{Kind: "collection", Length: 0, Label: "[]"},
		}
	case "zero":
		return []CandidateValue{{Kind: "number", Number: 0, Label: "0"}}
	case "false":
		return []CandidateValue{{Kind: "bool", Bool: false, Label: "false"}}
	case "null":
		return []CandidateValue{{Kind: "null", Label: "null"}}
	case "different_constant":
		seenText := map[string]bool{}
		seenNum := map[float64]bool{}
		if t != nil {
			for _, c := range t.Checks {
				for _, op := range c.Operands {
					if op == nil {
						continue
					}
					if s, ok := op.StringValue(); ok {
						seenText[s] = true
					}
					if f, ok := parseFloatLiteral(op); ok {
						seenNum[f] = true
					}
				}
			}
		}
		var out []CandidateValue
		for _, s := range []string{"other", "alt_value", "unmatched"} {
			if !seenText[s] {
				out = append(out, CandidateValue{Kind: "text", Text: s, Label: fmt.Sprintf("%q", s)})
				break
			}
		}
		for _, n := range []float64{1, 2, 42, -1} {
			if !seenNum[n] {
				out = append(out, CandidateValue{Kind: "number", Number: n, Label: fmt.Sprintf("%g", n)})
				break
			}
		}
		return out
	case "argument_echo":
		if subject == nil || subject.Origin == nil {
			return nil
		}
		var out []CandidateValue
		for _, arg := range subject.Origin.Arguments {
			if arg == nil || arg.Unknown {
				continue
			}
			if s, ok := arg.StringValue(); ok {
				out = append(out, CandidateValue{Kind: "text", Text: s, Label: fmt.Sprintf("%q", s)})
			} else if f, ok := parseFloatLiteral(arg); ok {
				out = append(out, CandidateValue{Kind: "number", Number: f, Label: fmt.Sprintf("%g", f)})
			} else if arg.Kind == "bool" {
				b := strings.EqualFold(arg.Raw, "true")
				out = append(out, CandidateValue{Kind: "bool", Bool: b, Label: arg.Raw})
			}
		}
		return out
	}
	return nil
}

// admitsCandidate replays candidates from kind against every check in obs.
// It returns True with the first accepted candidate label, False if every
// candidate is rejected, or Unknown if any check is unmodeled or incomplete.
func admitsCandidate(obs *observation, kind string) (query.Truth, string) {
	if obs == nil || obs.test == nil || len(obs.checks) == 0 {
		return query.Unknown, ""
	}
	if !obs.test.Supports(obs.result) {
		return query.Unknown, ""
	}
	cands := GenerateCandidates(kind, obs.result, obs.test)
	if len(cands) == 0 {
		return query.False, ""
	}
	sawUnknown := false
	for _, cand := range cands {
		allTrue := true
		anyUnknown := false
		for _, chk := range obs.checks {
			t := EvaluateCheck(chk, cand)
			if t == query.False {
				allTrue = false
				break
			}
			if t == query.Unknown {
				anyUnknown = true
			}
		}
		if allTrue && !anyUnknown {
			return query.True, cand.Label
		}
		if allTrue && anyUnknown {
			sawUnknown = true
		}
	}
	if sawUnknown {
		return query.Unknown, ""
	}
	return query.False, ""
}
