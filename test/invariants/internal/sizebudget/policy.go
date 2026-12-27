// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

// Package sizebudget compares measured artifact sizes against declared
// limits, enforces explicit caps, and evaluates growth against a git base.
package sizebudget

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Limit defines a category's warning line and optional hard ceiling.
// A category with Limit == 0 warns without failing.
type Limit struct {
	Warn  int `yaml:"warn"`
	Limit int `yaml:"limit"`
}

// Exception caps an artifact above its category's hard limit with an explicit
// owner and architectural reason.
type Exception struct {
	Cap    int    `yaml:"cap"`
	Owner  string `yaml:"owner"`
	Reason string `yaml:"reason"`
}

// Policy holds limits and reviewed exceptions for one budget suite.
type Policy struct {
	Limits     map[string]Limit                `yaml:"limits"`
	Exceptions map[string]map[string]Exception `yaml:"exceptions"`
}

// Category describes one measured artifact dimension and its remedy.
type Category struct {
	Unit     string `json:"unit"`
	Measures string `json:"measures"`
	Remedy   string `json:"remedy"`
}

// Suite describes a collection of budget categories backed by one policy file.
type Suite struct {
	Name       string
	PolicyPath string
	Categories map[string]Category
}

// CategoryNames returns the sorted category names in s.
func (s Suite) CategoryNames() []string {
	names := make([]string, 0, len(s.Categories))
	for name := range s.Categories {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Measurements maps category name -> artifact ID -> measured size.
type Measurements map[string]map[string]int

// Touched reports whether a change touched the given category and artifact ID.
type Touched func(category, id string) bool

// Kind classifies a budget evaluation finding.
type Kind string

const (
	OverLimit        Kind = "over_limit"
	OverCap          Kind = "over_cap"
	OverWarn         Kind = "over_warn"
	LegacyDebt       Kind = "legacy_debt"
	Excepted         Kind = "excepted"
	Unneeded         Kind = "unneeded_exception"
	Vanished         Kind = "vanished_exception"
	ExceptionChanged Kind = "exception_changed"
	LimitWeakened    Kind = "limit_weakened"
)

// Finding is one evaluated artifact or exception outcome.
type Finding struct {
	Category string `json:"category"`
	ID       string `json:"id"`
	Kind     Kind   `json:"kind"`
	Measured int    `json:"measured"`
	Bound    int    `json:"bound"`
	Previous *int   `json:"previous,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// Cap returns the explicit cap for (category, id), or the category's hard limit.
func (p Policy) Cap(category, id string) (int, bool) {
	if exc, ok := p.Exceptions[category][id]; ok {
		return exc.Cap, true
	}
	return p.Limits[category].Limit, false
}

// Validate checks that every required category has a valid limit and that every
// exception targets a known category with a hard limit, exceeds that limit, and
// states a non-empty reason.
func (p Policy) Validate(categories []string) error {
	known := make(map[string]bool, len(categories))
	for _, c := range categories {
		known[c] = true
		lim, ok := p.Limits[c]
		if !ok {
			return fmt.Errorf("missing limit for category %q", c)
		}
		if lim.Warn <= 0 {
			return fmt.Errorf("category %q: warn must be positive (got %d)", c, lim.Warn)
		}
		if lim.Limit < 0 {
			return fmt.Errorf("category %q: limit must be non-negative (got %d)", c, lim.Limit)
		}
		if lim.Limit > 0 && lim.Warn >= lim.Limit {
			return fmt.Errorf("category %q: warn (%d) must be below limit (%d)", c, lim.Warn, lim.Limit)
		}
	}
	for c := range p.Limits {
		if !known[c] {
			return fmt.Errorf("unknown limit category %q", c)
		}
	}
	for c, entries := range p.Exceptions {
		if !known[c] {
			return fmt.Errorf("unknown exception category %q", c)
		}
		lim := p.Limits[c]
		if lim.Limit == 0 && len(entries) > 0 {
			return fmt.Errorf("category %q has no hard limit and cannot declare exceptions", c)
		}
		for id, exc := range entries {
			if strings.TrimSpace(exc.Owner) == "" {
				return fmt.Errorf("exception %s[%q] requires a non-empty owner", c, id)
			}
			if strings.TrimSpace(exc.Reason) == "" {
				return fmt.Errorf("exception %s[%q] requires a non-empty reason", c, id)
			}
			if exc.Cap <= lim.Limit {
				return fmt.Errorf("exception %s[%q] cap (%d) must exceed category limit (%d)", c, id, exc.Cap, lim.Limit)
			}
		}
	}
	return nil
}

// RequireIntegers rejects YAML aliases, duplicate mapping keys, and non-integer
// values for warn, limit, and cap so sizes cannot be silently truncated or
// obfuscated.
func RequireIntegers(node *yaml.Node) error {
	if node == nil {
		return nil
	}
	switch node.Kind {
	case yaml.AliasNode:
		return fmt.Errorf("line %d: YAML aliases are not allowed in budget policy", node.Line)
	case yaml.DocumentNode:
		for _, child := range node.Content {
			if err := RequireIntegers(child); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for _, child := range node.Content {
			if err := RequireIntegers(child); err != nil {
				return err
			}
		}
	case yaml.MappingNode:
		seen := map[string]bool{}
		for i := 0; i+1 < len(node.Content); i += 2 {
			k, v := node.Content[i], node.Content[i+1]
			if k.Kind == yaml.AliasNode || v.Kind == yaml.AliasNode {
				return fmt.Errorf("line %d: YAML aliases are not allowed in budget policy", k.Line)
			}
			if seen[k.Value] {
				return fmt.Errorf("line %d: duplicate key %q", k.Line, k.Value)
			}
			seen[k.Value] = true
			if k.Value == "warn" || k.Value == "limit" || k.Value == "cap" {
				if v.Kind != yaml.ScalarNode || v.Tag != "!!int" || v.Style != 0 {
					return fmt.Errorf("line %d: %s must be a plain integer (got %q)", v.Line, k.Value, v.Value)
				}
				if _, err := strconv.Atoi(v.Value); err != nil {
					return fmt.Errorf("line %d: %s must be a plain integer: %w", v.Line, k.Value, err)
				}
				continue
			}
			if err := RequireIntegers(v); err != nil {
				return err
			}
		}
	}
	return nil
}

// Evaluate holds touched artifacts to their absolute limits and checks all
// declared exceptions (touched or not).
func Evaluate(policy Policy, measured Measurements, touched Touched) []Finding {
	var findings []Finding
	categories := sortedKeys(policy.Limits)
	for _, cat := range categories {
		lim := policy.Limits[cat]
		artifacts := measured[cat]
		exceptions := policy.Exceptions[cat]
		for _, id := range sortedKeys(artifacts) {
			size := artifacts[id]
			if exc, ok := exceptions[id]; ok {
				switch {
				case size > exc.Cap:
					findings = append(findings, Finding{
						Category: cat, ID: id, Kind: OverCap,
						Measured: size, Bound: exc.Cap, Reason: exc.Reason,
					})
				case lim.Limit > 0 && size <= lim.Limit:
					findings = append(findings, Finding{
						Category: cat, ID: id, Kind: Unneeded,
						Measured: size, Bound: lim.Limit, Reason: exc.Reason,
					})
				case touched(cat, id):
					findings = append(findings, Finding{
						Category: cat, ID: id, Kind: Excepted,
						Measured: size, Bound: exc.Cap, Reason: exc.Reason,
					})
				}
				continue
			}
			if !touched(cat, id) {
				continue
			}
			if lim.Limit > 0 && size > lim.Limit {
				findings = append(findings, Finding{
					Category: cat, ID: id, Kind: OverLimit,
					Measured: size, Bound: lim.Limit,
				})
			} else if size > lim.Warn {
				findings = append(findings, Finding{
					Category: cat, ID: id, Kind: OverWarn,
					Measured: size, Bound: lim.Warn,
				})
			}
		}
		for _, id := range sortedKeys(exceptions) {
			if _, ok := artifacts[id]; !ok {
				exc := exceptions[id]
				findings = append(findings, Finding{
					Category: cat, ID: id, Kind: Vanished,
					Bound: exc.Cap, Reason: exc.Reason,
				})
			}
		}
	}
	return findings
}

func (k Kind) fails() bool {
	switch k {
	case OverLimit, OverCap, LimitWeakened, ExceptionChanged, Unneeded, Vanished:
		return true
	}
	return false
}

// Failures returns findings that fail the budget check: exceeded limits/caps,
// weakened policy thresholds, added or raised exceptions, and stale exceptions.
func Failures(findings []Finding) []Finding {
	var out []Finding
	for _, f := range findings {
		if f.Kind.fails() {
			out = append(out, f)
		}
	}
	return out
}

// Untouched counts untouched artifacts currently past each category's hard limit
// without an explicit exception.
func Untouched(policy Policy, measured Measurements, touched Touched) map[string]int {
	out := map[string]int{}
	for cat, lim := range policy.Limits {
		if lim.Limit == 0 {
			continue
		}
		for id, size := range measured[cat] {
			if size <= lim.Limit || touched(cat, id) {
				continue
			}
			if _, excepted := policy.Exceptions[cat][id]; excepted {
				continue
			}
			out[cat]++
		}
	}
	return out
}

// PolicyChanges reports any weakened category threshold (raised warn, raised
// hard limit, or removed hard limit) and any added or raised exception cap
// between base and head.
func PolicyChanges(base, head Policy) []Finding {
	var out []Finding
	for _, cat := range sortedKeys(base.Limits) {
		bl := base.Limits[cat]
		hl, ok := head.Limits[cat]
		if !ok {
			continue
		}
		if hl.Warn > bl.Warn {
			prev := bl.Warn
			out = append(out, Finding{
				Category: cat,
				ID:       "warn",
				Kind:     LimitWeakened,
				Measured: hl.Warn,
				Bound:    bl.Warn,
				Previous: &prev,
				Reason:   "warning threshold raised relative to base policy",
			})
		}
		if bl.Limit > 0 && (hl.Limit == 0 || hl.Limit > bl.Limit) {
			prev := bl.Limit
			reason := "hard limit raised relative to base policy"
			if hl.Limit == 0 {
				reason = "hard limit removed relative to base policy"
			}
			out = append(out, Finding{
				Category: cat,
				ID:       "limit",
				Kind:     LimitWeakened,
				Measured: hl.Limit,
				Bound:    bl.Limit,
				Previous: &prev,
				Reason:   reason,
			})
		}
	}
	out = append(out, ExceptionChanges(base, head)...)
	return out
}

// ExceptionChanges reports exceptions added or raised between base and head.
func ExceptionChanges(base, head Policy) []Finding {
	var out []Finding
	for _, cat := range sortedKeys(head.Exceptions) {
		for _, id := range sortedKeys(head.Exceptions[cat]) {
			exc := head.Exceptions[cat][id]
			prev, ok := base.Exceptions[cat][id]
			if !ok {
				out = append(out, Finding{
					Category: cat, ID: id, Kind: ExceptionChanged,
					Measured: exc.Cap, Bound: head.Limits[cat].Limit, Reason: exc.Reason,
				})
				continue
			}
			if exc.Cap > prev.Cap {
				p := prev.Cap
				out = append(out, Finding{
					Category: cat, ID: id, Kind: ExceptionChanged,
					Measured: exc.Cap, Bound: head.Limits[cat].Limit, Previous: &p, Reason: exc.Reason,
				})
			}
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
