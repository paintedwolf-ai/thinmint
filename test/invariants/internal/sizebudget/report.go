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
	Suite        string                         `json:"suite"`
	PolicyPath   string                         `json:"policy_path"`
	PolicySource string                         `json:"policy_source,omitempty"`
	Base         string                         `json:"base,omitempty"`
	Head         string                         `json:"head,omitempty"`
	Limits       map[string]Limit               `json:"limits"`
	Findings     []Finding                      `json:"findings"`
	Untouched    map[string]int                 `json:"untouched_over_limit,omitempty"`
	Measured     Measurements                   `json:"measured,omitempty"`
	Sources      map[string]map[string][]string `json:"sources,omitempty"`
	Notes        []string                       `json:"notes,omitempty"`
	FailureCnt   int                            `json:"failure_count"`
	WarningCnt   int                            `json:"warning_count"`
	LegacyCount  int                            `json:"legacy_debt_count"`
}

// NewReport builds a Report from evaluated findings and untouched debt counts.
func NewReport(suite Suite, policy Policy, findings []Finding, untouched map[string]int, sources map[string]map[string][]string) Report {
	var failCnt, warnCnt, legacyCnt int
	for _, f := range findings {
		switch {
		case f.Kind.fails():
			failCnt++
		case f.Kind == OverWarn:
			warnCnt++
		case f.Kind == LegacyDebt:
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
	fmt.Fprintf(&b, "%s budget: %d artifact(s) failed checks (policy: %s)\n", suite.Name, len(failures), suite.PolicyPath)
	for _, f := range failures {
		cat := suite.Categories[f.Category]
		unit := cat.Unit
		if unit == "" {
			unit = "units"
		}
		fmt.Fprintf(&b, "\n  %s: %s[%q]\n", f.Kind, f.Category, f.ID)
		switch f.Kind {
		case OverCap:
			fmt.Fprintf(&b, "    measured: %d %s | exception cap: %d %s | over by %d\n", f.Measured, unit, f.Bound, unit, f.Measured-f.Bound)
			if f.Reason != "" {
				fmt.Fprintf(&b, "    reason: %s\n", f.Reason)
			}
			fmt.Fprintf(&b, "    action: bring it within its cap or revisit the reason\n")
		case ExceptionChanged:
			if f.Previous == nil {
				fmt.Fprintf(&b, "    new exception cap: %d %s | limit: %d %s\n", f.Measured, unit, f.Bound, unit)
			} else {
				fmt.Fprintf(&b, "    exception cap raised from %d to %d %s\n", *f.Previous, f.Measured, unit)
			}
			fmt.Fprintf(&b, "    reason: %s\n    action: remove the new exception or restore its previous cap\n", f.Reason)
		case LimitWeakened:
			fmt.Fprintf(&b, "    threshold %s changed from %d to %d (%s)\n", f.ID, f.Bound, f.Measured, f.Reason)
			fmt.Fprintf(&b, "    action: restore the base threshold; do not weaken limits to mask growth\n")
		case Unneeded:
			fmt.Fprintf(&b, "    measured: %d %s | limit: %d %s (exception is no longer needed)\n", f.Measured, unit, f.Bound, unit)
			fmt.Fprintf(&b, "    action: remove the stale exception from %s\n", suite.PolicyPath)
		case Vanished:
			fmt.Fprintf(&b, "    exception target no longer exists in the maintained inventory\n")
			fmt.Fprintf(&b, "    action: remove the stale exception from %s\n", suite.PolicyPath)
		default:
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

// Summary formats warnings, legacy debt, exception changes, untouched debt,
// and policy notes so successful runs remain visible for architectural review.
func Summary(suite Suite, report Report, detail func(Finding) []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s budget summary (policy: %s", suite.Name, report.PolicyPath)
	if report.PolicySource != "" {
		fmt.Fprintf(&b, ", source: %s", report.PolicySource)
	}
	fmt.Fprintf(&b, ")\n")
	if report.Base != "" {
		head := report.Head
		if head == "" {
			head = "working-tree"
		}
		fmt.Fprintf(&b, "  comparison: base=%s head=%s\n", report.Base, head)
	}
	fmt.Fprintf(&b, "  counts: failures=%d warnings=%d legacy_debt=%d\n",
		report.FailureCnt, report.WarningCnt, report.LegacyCount)
	for _, f := range report.Findings {
		if f.Kind.fails() {
			continue
		}
		unit := suite.Categories[f.Category].Unit
		if f.Previous != nil {
			fmt.Fprintf(&b, "  %s: %s[%q] measured=%d %s (was %d) bound=%d", f.Kind, f.Category, f.ID, f.Measured, unit, *f.Previous, f.Bound)
		} else {
			fmt.Fprintf(&b, "  %s: %s[%q] measured=%d %s bound=%d", f.Kind, f.Category, f.ID, f.Measured, unit, f.Bound)
		}
		if f.Reason != "" {
			fmt.Fprintf(&b, " reason=%q", f.Reason)
		}
		if detail != nil {
			if extra := detail(f); len(extra) > 0 {
				fmt.Fprintf(&b, " [%s]", strings.Join(extra, ", "))
			}
		}
		b.WriteByte('\n')
	}
	if len(report.Untouched) > 0 {
		var parts []string
		for _, cat := range sortedKeys(report.Untouched) {
			parts = append(parts, fmt.Sprintf("%s=%d", cat, report.Untouched[cat]))
		}
		fmt.Fprintf(&b, "  untouched_over_limit: %s\n", strings.Join(parts, ", "))
	}
	for _, note := range report.Notes {
		fmt.Fprintf(&b, "  note: %s\n", note)
	}
	return b.String()
}
