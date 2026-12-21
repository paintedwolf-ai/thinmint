// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

package sizebudget

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Report is the machine-readable budget evaluation output.
type Report struct {
	Suite       string                         `json:"suite"`
	PolicyPath  string                         `json:"policy_path"`
	Base        string                         `json:"base,omitempty"`
	Head        string                         `json:"head,omitempty"`
	Limits      map[string]Limit               `json:"limits"`
	Findings    []Finding                      `json:"findings"`
	Untouched   map[string]int                 `json:"untouched_over_limit,omitempty"`
	Measured    Measurements                   `json:"measured,omitempty"`
	Sources     map[string]map[string][]string `json:"sources,omitempty"`
	Notes       []string                       `json:"notes,omitempty"`
	FailureCnt  int                            `json:"failure_count"`
	WarningCnt  int                            `json:"warning_count"`
	LegacyCount int                            `json:"legacy_debt_count"`
}

// NewReport builds a Report from evaluated findings and untouched debt counts.
func NewReport(suite Suite, policy Policy, findings []Finding, untouched map[string]int, sources map[string]map[string][]string) Report {
	var failCnt, warnCnt, legacyCnt int
	for _, f := range findings {
		switch f.Kind {
		case OverLimit, OverCap:
			failCnt++
		case OverWarn:
			warnCnt++
		case LegacyDebt:
			legacyCnt++
		}
	}
	return Report{
		Suite:       suite.Name,
		PolicyPath:  suite.PolicyPath,
		Limits:      policy.Limits,
		Findings:    findings,
		Untouched:   untouched,
		Sources:     sources,
		FailureCnt:  failCnt,
		WarningCnt:  warnCnt,
		LegacyCount: legacyCnt,
	}
}

// WriteReport writes report as indented JSON to path, creating parent directories.
func WriteReport(path string, report Report) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create report directory: %w", err)
	}
	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("encode budget report: %w", err)
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return fmt.Errorf("write budget report: %w", err)
	}
	return nil
}

// FailureReport formats failing findings with measurements, bounds, sources, and remedies.
func FailureReport(suite Suite, failures []Finding, detail func(Finding) []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s budget: %d artifact(s) exceeded limits (policy: %s)\n", suite.Name, len(failures), suite.PolicyPath)
	for _, f := range failures {
		cat := suite.Categories[f.Category]
		unit := cat.Unit
		if unit == "" {
			unit = "units"
		}
		fmt.Fprintf(&b, "\n  %s: %s[%q]\n", f.Kind, f.Category, f.ID)
		if f.Kind == OverCap {
			fmt.Fprintf(&b, "    measured: %d %s | exception cap: %d %s | over by %d\n", f.Measured, unit, f.Bound, unit, f.Measured-f.Bound)
			if f.Reason != "" {
				fmt.Fprintf(&b, "    reason: %s\n", f.Reason)
			}
			fmt.Fprintf(&b, "    action: bring it within its cap or revisit the reason\n")
		} else {
			if f.Previous != nil {
				fmt.Fprintf(&b, "    measured: %d %s (was %d, +%d) | limit: %d %s | over by %d\n",
					f.Measured, unit, *f.Previous, f.Measured-*f.Previous, f.Bound, unit, f.Measured-f.Bound)
			} else {
				fmt.Fprintf(&b, "    measured: %d %s | limit: %d %s | over by %d\n",
					f.Measured, unit, f.Bound, unit, f.Measured-f.Bound)
			}
			fmt.Fprintf(&b, "    action: bring it within its limit\n")
		}
		if detail != nil {
			for _, line := range detail(f) {
				fmt.Fprintf(&b, "    %s\n", line)
			}
		}
		if cat.Remedy != "" {
			fmt.Fprintf(&b, "    remedy: %s\n", cat.Remedy)
		}
	}
	return b.String()
}

// InspectSummary formats current size and headroom for every touched artifact.
func InspectSummary(suite Suite, policy Policy, measured Measurements, touched Touched, detail func(Finding) []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s budget inspection (policy: %s)\n", suite.Name, suite.PolicyPath)
	found := 0
	for _, cat := range suite.CategoryNames() {
		lim := policy.Limits[cat]
		unit := suite.Categories[cat].Unit
		ids := sortedKeys(measured[cat])
		var lines []string
		for _, id := range ids {
			if !touched(cat, id) {
				continue
			}
			found++
			size := measured[cat][id]
			capVal, excepted := policy.Cap(cat, id)
			var status string
			switch {
			case lim.Limit == 0:
				headroom := lim.Warn - size
				if size > lim.Warn {
					status = fmt.Sprintf("%d %s (warn %d, over warn by %d, no hard limit)", size, unit, lim.Warn, size-lim.Warn)
				} else {
					status = fmt.Sprintf("%d %s (warn %d, headroom %d, no hard limit)", size, unit, lim.Warn, headroom)
				}
			case excepted:
				headroom := capVal - size
				status = fmt.Sprintf("%d %s (exception cap %d, headroom %d)", size, unit, capVal, headroom)
			case size > lim.Limit:
				status = fmt.Sprintf("%d %s (limit %d, OVER LIMIT by %d — growth blocked)", size, unit, lim.Limit, size-lim.Limit)
			case size > lim.Warn:
				status = fmt.Sprintf("%d %s (warn %d, limit %d, headroom %d)", size, unit, lim.Warn, lim.Limit, lim.Limit-size)
			default:
				status = fmt.Sprintf("%d %s (warn %d, limit %d, headroom %d)", size, unit, lim.Warn, lim.Limit, lim.Limit-size)
			}
			line := fmt.Sprintf("  %s: %s", id, status)
			if detail != nil {
				if extra := detail(Finding{Category: cat, ID: id}); len(extra) > 0 {
					line += " [" + strings.Join(extra, ", ") + "]"
				}
			}
			lines = append(lines, line)
		}
		if len(lines) > 0 {
			slices.Sort(lines)
			fmt.Fprintf(&b, "\n[%s]\n%s\n", cat, strings.Join(lines, "\n"))
		}
	}
	if found == 0 {
		fmt.Fprintf(&b, "  no matching artifacts\n")
	}
	return b.String()
}
