package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

type properties map[string]any

func message(text string) properties { return properties{"text": text} }

func helpMessage(text string) properties {
	return properties{"text": text, "markdown": text}
}

func location(s graph.Span) properties {
	// Encode repository paths as relative URI references, including literal
	// fragment markers, percent signs and spaces. Keep one-based line numbers.
	uri := (&url.URL{Path: "./" + s.Path}).String()
	return properties{"physicalLocation": properties{
		"artifactLocation": properties{"uri": uri},
		"region":           properties{"startLine": max(1, s.Line)},
	}}
}

func sarifResult(g *engine.Group, f engine.Finding, gated map[string]bool, suppressionReason string) properties {
	level := "note"
	if f.Rule.Claim == "cannot_fail" {
		level = "warning"
	}
	if suppressionReason == "" && gated[f.ID] {
		level = "error"
	}
	props := properties{
		"id":           f.ID,
		"replayScope":  f.ReplayScope,
		"change":       g.Change,
		"binding":      f.Binding,
		"group":        g.ID,
		"test":         g.Test,
		"language":     g.Language,
		"declaration":  g.Declaration,
		"priority":     f.Rule.Severity,
		"claim":        f.Rule.Claim,
		"scope":        f.Rule.Scope,
		"limitations":  g.Reasons,
		"omitted":      f.Omitted,
		"baseUnknown":  f.BaseUnknown,
		"proof":        f.Proof,
		"ruleLocation": f.Rule.Span,
		"span":         f.Span,
	}
	if len(f.Assumed) > 0 {
		props["assumed"] = f.Assumed
	}
	if suppressionReason == "" && gated[f.ID] {
		props["gated"] = true
	}
	if !g.Incomplete && f.Recommendation != "" {
		props["recommendation"] = f.Recommendation
	}
	if !g.Incomplete && f.RecommendedCheck != "" {
		props["recommendedCheck"] = f.RecommendedCheck
	}
	detail := f.Evidence
	if f.Witness != nil {
		props["witness"] = f.Witness
		if value := witnessDetail(&f); value != "" {
			detail += "\n" + f.Witness.Type + " " + terminal(value)
		}
	}
	if scope := witnessScope(&f); scope != "" && scope != f.Evidence {
		detail += "\n" + scope
	}
	msgText := detail
	if !g.Incomplete {
		advice := f.Recommendation
		if advice == "" {
			advice = f.Rule.Advice
		}
		if advice != "" {
			msgText = detail + "\n" + advice
		}
	}
	result := properties{
		"ruleId":              f.Rule.ID,
		"level":               level,
		"message":             message(msgText),
		"locations":           []properties{location(f.Span)},
		"partialFingerprints": properties{"thinmint/v1": f.ID},
		"properties":          props,
	}
	if suppressionReason != "" {
		result["suppressions"] = []properties{{
			"kind":          "external",
			"status":        "accepted",
			"justification": suppressionReason,
		}}
	}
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

func writeSARIF(w io.Writer, r *engine.Report, gated map[string]bool, gateEnabled bool) error {
	rules, results := []properties{}, []properties{}
	seen := map[string]bool{}
	addRule := func(f engine.Finding) {
		if seen[f.Rule.ID] {
			return
		}
		seen[f.Rule.ID] = true
		rules = append(rules, properties{
			"id":               f.Rule.ID,
			"shortDescription": message(f.Rule.Title),
			"fullDescription":  message(f.Rule.Risk),
			"help":             helpMessage(f.Rule.Advice),
		})
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			addRule(f)
			results = append(results, sarifResult(g, f, gated, ""))
		}
	}
	for _, ack := range r.Acknowledged {
		if ack.Finding == nil || ack.Group == nil {
			continue
		}
		addRule(*ack.Finding)
		results = append(results, sarifResult(ack.Group, *ack.Finding, nil, ack.Reason))
	}
	driver := properties{"name": "thinmint", "version": r.Run.Version, "rules": rules}
	notices := []properties{}
	warn := func(s string) { notices = append(notices, properties{"level": "warning", "message": message(s)}) }
	if r.Run.Unresolved > 0 {
		msg := fmt.Sprintf("Incomplete analysis: %d of %d tests unresolved.", r.Run.Unresolved, r.Run.Tests)
		if top := topUnknownCauses(r.Run.Unknowns.Causes, 10); top != "" {
			msg += " Causes: " + top + "."
		}
		warn(msg)
	} else if len(r.Run.Warnings) > 0 || r.Run.Truncated > 0 {
		warn("Analysis had unknowns or warnings.")
	}
	for _, warning := range r.Run.Warnings {
		warn(warning)
	}
	success := true
	for notice, failed := range r.Run.Coverage(gateEnabled) {
		level := "warning"
		if failed {
			success = false
			level = "error"
		}
		notices = append(notices, properties{"level": level, "message": message(notice.String())})
	}
	invocation := properties{"executionSuccessful": success, "toolExecutionNotifications": notices}
	run := properties{"tool": properties{"driver": driver}, "invocations": []properties{invocation}, "results": results, "properties": properties{"analysis": r.Run}}
	return json.NewEncoder(w).Encode(properties{"version": "2.1.0", "runs": []properties{run}})
}

func mdEscape(s string) string {
	s = terminal(s)
	r := strings.NewReplacer(
		"\\", "\\\\", "&", "&amp;", "@", "&#64;",
		"[", "\\[", "]", "\\]", "*", "\\*", "~", "\\~", "_", "&#95;",
		"|", "\\|",
		"`", "\\`",
		"<", "&lt;",
		">", "&gt;",
	)
	return r.Replace(s)
}

func mdCode(s string) string      { return mdCodeSpan(s, false) }
func mdTableCode(s string) string { return mdCodeSpan(s, true) }

func mdCodeSpan(s string, table bool) string {
	if strings.ContainsAny(s, "`\\<>") {
		return "<code>" + mdEscape(s) + "</code>"
	}
	// A table consumes the escape before parsing code spans. Lists keep it.
	if table {
		s = strings.ReplaceAll(s, "|", "\\|")
	}
	return "`" + terminal(s) + "`"
}

func mdFinding(f engine.Finding, incomplete bool) (rule, evidence, advice string) {
	clipped := false
	short := func(s string, limit int) string {
		for i := range s {
			if limit == 0 {
				clipped = true
				return s[:i] + "…"
			}
			limit--
		}
		return s
	}
	rule = mdTableCode(f.Rule.ID)
	if f.Rule.Title != "" {
		rule += "<br>" + mdEscape(short(f.Rule.Title, 80))
	}
	rec := f.Recommendation
	if rec == "" {
		rec = f.Rule.Advice
	}
	if incomplete && rec != "" {
		rec = "Withheld for incomplete test"
	}
	rec = short(rec, 220)
	var parts []string
	if f.Evidence != "" {
		parts = append(parts, mdEscape(short(f.Evidence, 180)))
	}
	if value, validated := f.Witness.Example(); value != "" {
		if validated {
			label, shown := "Example ", short(value, 96)
			if shown != value {
				label = "Example prefix "
			}
			parts = append(parts, label+mdTableCode(shown))
		} else if value != f.Evidence && f.Witness.Type != "source_span" {
			parts = append(parts, mdEscape(short(value, 120)))
		}
	}
	if scope := witnessScope(&f); scope != "" && scope != f.Evidence {
		parts = append(parts, mdEscape(short(scope, 140)))
	}
	if len(f.Assumed) > 0 {
		a := f.Assumed[0]
		note := a.Reason
		if a.Name != "" {
			note += " (" + a.Name + ")"
		}
		note = short(note, 100)
		if more := len(f.Assumed) - 1; more > 0 {
			note += fmt.Sprintf(" (+%d)", more)
		}
		parts = append(parts, "Assumes "+mdEscape(note))
	}
	if (clipped || len(f.Assumed) > 0) && f.ID != "" {
		parts = append(parts, "ID "+mdTableCode(f.ID))
	}
	return rule, strings.Join(parts, "<br>"), mdEscape(rec)
}

type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) Write(p []byte) (int, error) {
	if e.err != nil {
		return 0, e.err
	}
	n, err := e.w.Write(p)
	if err != nil {
		e.err = err
	}
	return n, err
}

func unresolvedGateNote(run engine.Run) string {
	return fmt.Sprintf("%d of %d tests unresolved. Findings in those tests cannot block.", run.Unresolved, run.Tests)
}

func writeMarkdown(w io.Writer, r *engine.Report, gated map[string]bool, gatedList []engine.Finding, gateEnabled bool) error {
	ew := &errWriter{w: w}
	w = ew
	fmt.Fprintf(w, "## thinmint summary\n\n")
	if gateEnabled {
		blocked := len(gated) > 0
		label := "Gate"
		if blocked {
			fmt.Fprintf(w, "Gate: **failed** (%d blocking finding(s))\n\n", len(gated))
			label = "Analysis"
		}
		if r.Run.Incomplete(gateEnabled) {
			fmt.Fprintf(w, "%s: **incomplete**\n\n", label)
		} else if !blocked && r.Run.Tests == 0 {
			fmt.Fprintf(w, "Gate: **no supported tests selected**\n\n")
		} else if !blocked {
			passed := "Gate: **passed** (no eligible blockers)"
			if cut := r.Run.NotInFull(); cut != "" {
				passed += "; " + cut
			}
			if r.Run.Unresolved > 0 {
				passed += ". " + unresolvedGateNote(r.Run)
			}
			fmt.Fprintf(w, "%s\n\n", passed)
		}
	}
	fmt.Fprintf(w, "- Files: %d · Tests: %d · Checks: %d · Finding groups after filters: %d",
		r.Run.Files, r.Run.Tests, r.Run.Checks, len(r.Groups))
	if r.Run.Acknowledged > 0 {
		fmt.Fprintf(w, " · Acknowledged: %d", r.Run.Acknowledged)
		if r.Run.AcknowledgedCertain > 0 {
			fmt.Fprintf(w, " (%d cannot_fail)", r.Run.AcknowledgedCertain)
		}
	}
	fmt.Fprintln(w)
	if r.Run.Base != "" {
		fmt.Fprintf(w, "- Base: %s\n", mdCode(r.Run.Base))
	}
	for notice := range r.Run.Coverage(gateEnabled) {
		fmt.Fprintf(w, "- %s: %s\n", mdCode(notice.Location()), mdEscape(notice.Detail()))
	}
	if warning := r.Run.SelectionNotices.Exclusion; warning != "" {
		fmt.Fprintf(w, "- %s\n", mdEscape(warning))
	}
	if n := len(r.Run.PossibleTests); n > 0 {
		fmt.Fprintf(w, "- Incomplete: %d files may hold tests that were not recognized\n", n)
	}

	for _, line := range r.Run.Cuts() {
		fmt.Fprintf(w, "- %s\n", mdEscape(line))
	}

	// 1. Gating findings first when --gate failed (uses full gated list even if --limit truncated Groups).
	if gateEnabled && len(gated) > 0 {
		fmt.Fprintln(w, "\n### Gate failures")
		fmt.Fprintln(w)
		for _, f := range gatedList {
			rec := f.Recommendation
			if rec == "" {
				rec = f.Rule.Advice
			}
			fmt.Fprintf(w, "- **%s** %s (%s): %s\n  To acknowledge, add %s with a `reason` to your `--acknowledged` file.\n",
				mdCode(f.Rule.ID), mdCode(fmt.Sprintf("%s:%d", display.Path(f.Span.Path), f.Span.Line)), mdEscape(f.Rule.Claim), mdEscape(rec), mdCode("id: "+f.ID))
		}
	}

	// 2. Findings on changed/scanned declarations, ordered by claim class.
	if len(r.Groups) > 0 {
		ordered := slices.Clone(r.Groups)
		slices.SortStableFunc(ordered, func(a, b *engine.Group) int {
			return engine.GroupClaimRank(a) - engine.GroupClaimRank(b)
		})
		type row struct {
			g *engine.Group
			f engine.Finding
		}
		writeTable := func(heading string, rows []row) {
			if len(rows) == 0 {
				return
			}
			fmt.Fprintf(w, "\n### %s\n\n", heading)
			fmt.Fprintln(w, "| Claim | Rule | Location | Test | Evidence | Recommendation |")
			fmt.Fprintln(w, "|---|---|---|---|---|---|")
			for _, row := range rows {
				claim := mdEscape(row.f.Rule.Claim)
				if gated[row.f.ID] {
					claim = "**" + claim + " (gate)**"
				}
				rule, evidence, advice := mdFinding(row.f, row.g.Incomplete)
				fmt.Fprintf(w, "| %s | %s | %s | %s | %s | %s |\n",
					claim, rule, mdTableCode(fmt.Sprintf("%s:%d", display.Path(row.f.Span.Path), row.f.Span.Line)), mdTableCode(row.g.Test), evidence, advice)
			}
		}
		var current, existing, ambiguous []row
		untouched := 0
		for _, g := range ordered {
			for _, f := range g.Findings {
				entry := row{g, f}
				switch {
				case r.Run.Base == "" || r.IsNewFinding(g, f.ID):
					current = append(current, entry)
				case r.BaseUnknown(g, f.ID):
					ambiguous = append(ambiguous, entry)
				case engine.IsEditedDeclaration(g):
					existing = append(existing, entry)
				default:
					untouched++
				}
			}
		}
		if r.Run.Base == "" {
			writeTable("Findings", current)
		} else {
			writeTable("New findings", current)
			writeTable("Existing findings on edited declarations", existing)
			writeTable("Findings with ambiguous base comparison", ambiguous)
			if untouched > 0 {
				fmt.Fprintf(w, "\n_%d pre-existing finding(s) in untouched context omitted from change table._\n", untouched)
			}
		}
		if r.Run.OmittedGroups > 0 {
			fmt.Fprintf(w, "\n_%d more finding group(s) omitted by `--limit`._\n", r.Run.OmittedGroups)
		}
	}

	// 3. Resolved findings.
	if len(r.Resolved) > 0 {
		fmt.Fprintln(w, "\n### Resolved findings")
		fmt.Fprintln(w)
		for _, res := range r.Resolved {
			fmt.Fprintf(w, "- %s (%s) %s %s: %s\n",
				mdCode(res.RuleID), mdEscape(res.Claim), mdCode(fmt.Sprintf("%s:%d", display.Path(res.Span.Path), res.Span.Line)), mdCode(res.Test), mdEscape(res.Title))
		}
	}

	// 4. Newly unresolved declarations.
	if len(r.NewlyUnresolved) > 0 {
		fmt.Fprintln(w, "\n### Newly unresolved tests")
		fmt.Fprintln(w)
		for _, u := range r.NewlyUnresolved {
			reasons := "incomplete analysis"
			if len(u.Reasons) > 0 {
				reasons = strings.Join(u.Reasons, ", ")
			}
			fmt.Fprintf(w, "- %s %s: %s\n", mdCode(fmt.Sprintf("%s:%d", display.Path(u.Span.Path), u.Span.Line)), mdCode(u.Test), mdEscape(reasons))
		}
	}

	// 5. Acknowledgements summary.
	if r.Run.Acknowledged > 0 || len(r.StaleAcknowledgements) > 0 || len(r.AddedAcknowledgements) > 0 {
		fmt.Fprintln(w, "\n### Acknowledgements")
		fmt.Fprintln(w)
		fmt.Fprintf(w, "- Acknowledged: %d (%d `cannot_fail`)\n", r.Run.Acknowledged, r.Run.AcknowledgedCertain)
		if len(r.AddedAcknowledgements) > 0 {
			fmt.Fprintf(w, "- Added in this change: %d\n", len(r.AddedAcknowledgements))
			for _, a := range r.AddedAcknowledgements {
				fmt.Fprintf(w, "  - %s: %s\n", mdCode(a.ID), mdEscape(a.Reason))
			}
		}
		if len(r.StaleAcknowledgements) > 0 {
			fmt.Fprintf(w, "- Stale (matched no finding): %d\n", len(r.StaleAcknowledgements))
			for _, a := range r.StaleAcknowledgements {
				fmt.Fprintf(w, "  - %s\n", mdCode(a.ID))
			}
		}
	}
	return ew.err
}
