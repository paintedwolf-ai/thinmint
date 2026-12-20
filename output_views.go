package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func sarif(r *engine.Report, gated map[string]bool) error { return writeSARIF(os.Stdout, r, gated) }

type properties map[string]any

func message(text string) properties { return properties{"text": text} }

func location(s graph.Span) properties {
	// Encode repository paths as relative URI references, including literal
	// fragment markers, percent signs and spaces. Keep one-based line numbers.
	uri := (&url.URL{Path: "./" + s.Path}).String()
	return properties{"physicalLocation": properties{
		"artifactLocation": properties{"uri": uri},
		"region":           properties{"startLine": max(1, s.Line)},
	}}
}

func sarifResult(g *engine.Group, f engine.Finding, gated map[string]bool) properties {
	level := "note"
	if f.Rule.Claim == "cannot_fail" {
		level = "warning"
	}
	if gated[f.ID] {
		level = "error"
	}
	props := properties{"replayScope": f.ReplayScope, "change": g.Change, "binding": f.Binding, "group": g.ID, "test": g.Test, "language": g.Language, "declaration": g.Declaration, "priority": f.Rule.Severity, "claim": f.Rule.Claim, "scope": f.Rule.Scope, "limitations": g.Reasons, "omitted": f.Omitted, "proof": f.Proof, "ruleLocation": f.Rule.Span, "span": f.Span}
	if f.Recommendation != "" {
		props["recommendation"] = f.Recommendation
	}
	if f.RecommendedCheck != "" {
		props["recommendedCheck"] = f.RecommendedCheck
	}
	detail := f.Evidence
	if f.Witness != nil {
		props["witness"] = f.Witness
		detail += fmt.Sprintf(" %s %q. %s", f.Witness.Type, f.Witness.Value, f.Witness.Assumptions)
	}
	advice := f.Recommendation
	if advice == "" {
		advice = f.Rule.Advice
	}
	result := properties{"ruleId": f.Rule.ID, "level": level, "message": message(detail + " " + advice),
		"locations": []properties{location(f.Span)}, "partialFingerprints": properties{"thinmint/v1": f.ID}, "properties": props}
	if len(f.Related) > 0 {
		related := make([]properties, 0, len(f.Related))
		trail := []properties{{"location": location(f.Span)}}
		for i, s := range f.Related {
			loc := location(s)
			loc["id"] = i + 1
			related = append(related, loc)
			trail = append(trail, properties{"location": loc})
		}
		result["relatedLocations"] = related
		result["codeFlows"] = []properties{{"message": message("Evidence locations"), "threadFlows": []properties{{"locations": trail}}}}
	}
	return result
}

func writeSARIF(w io.Writer, r *engine.Report, gated map[string]bool) error {
	rules, results := []properties{}, []properties{}
	seen := map[string]bool{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if !seen[f.Rule.ID] {
				seen[f.Rule.ID] = true
				rules = append(rules, properties{"id": f.Rule.ID, "shortDescription": message(f.Rule.Title), "fullDescription": message(f.Rule.Risk), "help": message(f.Rule.Advice)})
			}
			results = append(results, sarifResult(g, f, gated))
		}
	}
	driver := properties{"name": "thinmint", "version": r.Run.Version, "rules": rules}
	notices := []properties{}
	warn := func(s string) { notices = append(notices, properties{"level": "warning", "message": message(s)}) }
	if len(r.Run.Warnings) > 0 || r.Run.Truncated > 0 || r.Run.Unresolved > 0 {
		warn("Analysis had unknowns or warnings.")
	}
	for _, warning := range r.Run.Warnings {
		warn(warning)
	}
	invocation := properties{"executionSuccessful": true, "toolExecutionNotifications": notices}
	run := properties{"tool": properties{"driver": driver}, "invocations": []properties{invocation}, "results": results, "properties": properties{"analysis": r.Run}}
	return json.NewEncoder(w).Encode(properties{"version": "2.1.0", "runs": []properties{run}})
}

func writeMarkdown(w io.Writer, r *engine.Report, gated map[string]bool) error {
	fmt.Fprintf(w, "## thinmint summary\n\n")
	fmt.Fprintf(w, "- Files: %d · Tests: %d · Checks: %d · Unresolved: %d · Findings: %d groups",
		r.Run.Files, r.Run.Tests, r.Run.Checks, r.Run.Unresolved, len(r.Groups))
	if r.Run.Acknowledged > 0 {
		fmt.Fprintf(w, " · Acknowledged: %d", r.Run.Acknowledged)
	}
	if len(gated) > 0 {
		fmt.Fprintf(w, " · Gate: **failed** (%d certain findings)", len(gated))
	}
	fmt.Fprintln(w)
	if len(r.Groups) == 0 {
		fmt.Fprintln(w, "\nNo findings.")
		return nil
	}
	fmt.Fprintln(w, "\n| Claim | Rule | Location | Test | Recommendation |")
	fmt.Fprintln(w, "|---|---|---|---|---|")
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			claim := f.Rule.Claim
			if gated[f.ID] {
				claim = "**" + claim + " (gate)**"
			}
			rec := f.Recommendation
			if rec == "" {
				rec = f.Rule.Advice
			}
			fmt.Fprintf(w, "| %s | %s | `%s:%d` | `%s` | %s |\n",
				claim, f.Rule.ID, f.Span.Path, f.Span.Line, g.Test, strings.ReplaceAll(rec, "|", "\\|"))
		}
	}
	return nil
}
