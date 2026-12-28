package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// Only the base revision can supply a second spelling of a claim.
type calleeTransfers struct {
	files   fileMoves
	aliases map[string]string
}

func (c *calleeTransfers) alias(data any, rule, owner, path string) string {
	op, ok := data.(*graph.Operation)
	if !ok || op.Summary == nil || c.files[op.Summary.Path].to == "" {
		return ""
	}
	return digest(rule, owner, c.files.operationKey(op, path))
}

func (c *calleeTransfers) note(data any, f Finding, owner, path string) {
	if key := c.alias(data, f.Rule.ID, owner, path); key != "" && key != f.key.subject {
		if c.aliases == nil {
			c.aliases = make(map[string]string)
		}
		c.aliases[f.key.subject] = key
	}
}

// Match in source order within identical claims. Clear paired keys only in
// comparison scratch so neither endpoint is available in the next pass.
func consumeClaims(before, after []Finding, aliases map[string]string, hidden map[any]bool) {
	remaining := make(map[findingKey]int)
	for i := range after {
		if key := after[i].key; key.subject != "" {
			remaining[key]++
		}
	}
	for i := range before {
		key := before[i].key
		if aliases != nil {
			key.subject = aliases[key.subject]
		}
		if remaining[key] > 0 {
			remaining[key]--
			before[i].key = findingKey{}
		}
	}
	// Prefer leaving hidden-origin occurrences unmatched so established
	// visible origins keep their prior matches regardless of file order.
	for _, wantHidden := range []bool{true, false} {
		for i := len(after) - 1; i >= 0; i-- {
			if hidden[after[i].subject] != wantHidden {
				continue
			}
			if key := after[i].key; remaining[key] > 0 {
				remaining[key]--
			} else {
				after[i].key = findingKey{}
			}
		}
	}
}

// Even a paired claim can compete with an unmatched claim when either
// side lacks stable inputs. Index both spellings before consuming matches.
type inputIndex map[string]bool

func (s inputIndex) uncertain(subject string, unkeyed bool) bool {
	open, exists := s[subject]
	return exists && (open || unkeyed)
}

func (c *comparison) pairClaims(before, after []Finding, hidden map[any]bool) {
	aliases := c.was.report.transfers.aliases
	c.was.inputs, c.now.inputs = nil, nil
	if len(before) == 0 || len(after) == 0 {
		return
	}
	open := func(f Finding) bool { return f.unkeyed }
	if slices.ContainsFunc(before, open) || slices.ContainsFunc(after, open) {
		c.was.inputs, c.now.inputs = make(inputIndex), make(inputIndex)
		for _, f := range before {
			key := f.key.subject
			c.was.inputs[key] = c.was.inputs[key] || f.unkeyed
			if other := aliases[key]; other != "" {
				c.was.inputs[other] = c.was.inputs[other] || f.unkeyed
			}
		}
		for _, f := range after {
			key := f.key.subject
			c.now.inputs[key] = c.now.inputs[key] || f.unkeyed
		}
	}
	consumeClaims(before, after, nil, hidden)
	if len(aliases) > 0 {
		consumeClaims(before, after, aliases, hidden)
	}
}
