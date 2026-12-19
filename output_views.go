package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func sarif(r *engine.Report) error { return writeSARIF(os.Stdout, r) }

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

func sarifResult(g *engine.Group, f engine.Finding) properties {
	level := "note"
	if f.Rule.Severity == "high" && !f.Rule.Observation {
		level = "warning"
	}
	props := properties{"replayScope": f.ReplayScope, "change": g.Change, "binding": f.Binding, "group": g.ID, "test": g.Test, "language": g.Language, "declaration": g.Declaration, "priority": f.Rule.Severity, "scope": f.Rule.Scope, "observation": f.Rule.Observation, "limitations": g.Reasons, "omitted": f.Omitted, "proof": f.Proof, "ruleLocation": f.Rule.Span, "span": f.Span}
	detail := f.Evidence
	if f.Witness != nil {
		props["witness"] = f.Witness
		detail += fmt.Sprintf(" %s %q. %s", f.Witness.Type, f.Witness.Value, f.Witness.Assumptions)
	}
	result := properties{"ruleId": f.Rule.ID, "level": level, "message": message(detail + " " + f.Rule.Advice),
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

func writeSARIF(w io.Writer, r *engine.Report) error {
	rules, results := []properties{}, []properties{}
	seen := map[string]bool{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if !seen[f.Rule.ID] {
				seen[f.Rule.ID] = true
				rules = append(rules, properties{"id": f.Rule.ID, "shortDescription": message(f.Rule.Title), "fullDescription": message(f.Rule.Risk), "help": message(f.Rule.Advice)})
			}
			results = append(results, sarifResult(g, f))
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
