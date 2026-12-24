package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"unicode"

	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

var usage = cli.Usage()

// Keep control sequences from a checkout or policy out of terminals.
func terminal(text string) string {
	var b strings.Builder
	for _, r := range text {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			fmt.Fprintf(&b, "\\u%04x", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

type gateError struct{ count int }

func (e gateError) Error() string {
	return fmt.Sprintf("gate failed: %d unacknowledged cannot_fail finding(s)", e.count)
}

type scannerError struct{ count int }

func (e scannerError) Error() string {
	return fmt.Sprintf("thinmint failed in %d file(s), so the report is incomplete", e.count)
}

type unanalyzedError struct{ count int }

func (e unanalyzedError) Error() string {
	return fmt.Sprintf("gate incomplete: %d path(s) not analyzed", e.count)
}

func main() {
	err := run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "thinmint:", terminal(err.Error()))
		var ge gateError
		if errors.As(err, &ge) {
			os.Exit(1)
		}
		os.Exit(2)
	}
}
func run(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" || args[0] == "-h" {
		fmt.Println(usage)
		return nil
	}
	cmd := args[0]
	spec, ok := cli.Lookup(cmd)
	if !ok {
		return errors.New(usage)
	}
	if cmd == "version" {
		if len(args) > 1 {
			return errors.New("version takes no arguments")
		}
		plan, err := compile("", false)
		if err != nil {
			return err
		}
		info, _ := debug.ReadBuildInfo()
		return writeVersion(os.Stdout, info, plan.Digest)
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	var o engine.Options
	path := fs.String("rules-file", "", cli.FlagUsage("rules-file"))
	tables := fs.String("frameworks-file", "", cli.FlagUsage("frameworks-file"))
	ackPath := fs.String("acknowledged", "", cli.FlagUsage("acknowledged"))
	gate := fs.Bool("gate", false, cli.FlagUsage("gate"))
	format := fs.String("format", "text", cli.FlagUsage("format"))
	entityFilter := fs.String("entity", "", cli.FlagUsage("entity"))
	factFilter := fs.String("fact", "", cli.FlagUsage("fact"))
	diffMode := fs.Bool("diff", false, cli.FlagUsage("diff"))
	byOrder := fs.String("by", "entity", cli.FlagUsage("by"))
	fs.IntVar(&o.Workers, "workers", 0, cli.FlagUsage("workers"))
	fs.IntVar(&o.Limit, "limit", 0, cli.FlagUsage("limit"))
	fs.BoolVar(&o.Direct, "direct", false, cli.FlagUsage("direct"))
	fs.StringVar(&o.Base, "changed", "", cli.FlagUsage("changed"))
	fs.StringVar(&o.Severity, "severity", "low", cli.FlagUsage("severity"))
	fs.Func("rule", cli.FlagUsage("rule"), func(id string) error { o.Rules = append(o.Rules, id); return nil })
	if err := fs.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	rest := fs.Args()
	conventions, err := frameworks.Extended(*tables)
	if err != nil {
		return err
	}
	if cmd == "frameworks" {
		if len(rest) > 0 {
			return errors.New(usage)
		}
		fmt.Print(describeFrameworks(conventions))
		return nil
	}
	if cmd == "facts" {
		o.Frameworks = conventions
		targets := slices.Clone(rest)
		for i := range targets {
			if targets[i], err = engine.ResolveDeclaration(rest[i]); err != nil {
				return err
			}
		}
		if *diffMode {
			if len(rest) != 2 {
				return errors.New("facts --diff requires two PATH::TEST arguments")
			}
			left, err := engine.InspectFacts(o, targets[0], *entityFilter, *factFilter)
			if err != nil {
				return err
			}
			right, err := engine.InspectFacts(o, targets[1], *entityFilter, *factFilter)
			if err != nil {
				return err
			}
			diff := engine.DiffFacts(left, right)
			if *format == "json" {
				return json.NewEncoder(os.Stdout).Encode(diff)
			}
			writeFactDiff(os.Stdout, diff)
			return nil
		}
		if len(rest) != 1 {
			return errors.New("facts requires one PATH::TEST argument")
		}
		rep, err := engine.InspectFacts(o, targets[0], *entityFilter, *factFilter)
		if err != nil {
			return err
		}
		if *format == "json" {
			return json.NewEncoder(os.Stdout).Encode(rep)
		}
		writeFactReport(os.Stdout, rep)
		return nil
	}
	if cmd == "languages" {
		if len(rest) > 0 {
			return errors.New(usage)
		}
		if !spec.SupportsFormat(*format) {
			return fmt.Errorf("invalid format")
		}
		plan, err := compile("", false)
		if err != nil {
			return err
		}
		support, err := engine.MeasureSupport(plan, conventions)
		if err != nil {
			return err
		}
		if *format == "markdown" {
			fmt.Print(support.Markdown())
		} else {
			fmt.Print(support.Text())
		}
		return nil
	}
	o.Frameworks = conventions
	if cmd == "rules" && len(rest) == 1 && rest[0] == "schema" {
		fmt.Print(string(engine.Registry().Schema()))
		return nil
	}
	if cmd == "rules" && len(rest) >= 1 && rest[0] == "reference" {
		order := *byOrder
		if len(rest) > 1 {
			sub := flag.NewFlagSet("rules reference", flag.ContinueOnError)
			sub.StringVar(&order, "by", order, cli.FlagUsage("by"))
			if err := sub.Parse(rest[1:]); err != nil {
				if err == flag.ErrHelp {
					return nil
				}
				return err
			}
			if len(sub.Args()) > 0 {
				return errors.New(usage)
			}
		}
		if order != "entity" && order != "question" {
			return fmt.Errorf("invalid --by value %q (expected entity or question)", order)
		}
		plan, err := compile("", false)
		if err != nil {
			return err
		}
		rep, err := engine.TestRuleExamples(plan, o)
		if err != nil {
			return err
		}
		if order == "entity" {
			fmt.Print(engine.Registry().Reference(rep.Facts))
		} else {
			fmt.Print(engine.Registry().ReferenceByQuestion(rep.Facts))
		}
		return nil
	}
	if cmd == "rules" && len(rest) >= 1 && rest[0] == "test" {
		sub := flag.NewFlagSet("rules test", flag.ContinueOnError)
		subFormat := sub.String("format", *format, "text or json")
		subRulesFile := sub.String("rules-file", *path, "YAML/JSON bundle path")
		sub.Func("rule", cli.FlagUsage("rule"), func(id string) error { o.Rules = append(o.Rules, id); return nil })
		if err := sub.Parse(rest[1:]); err != nil {
			return err
		}
		*format = *subFormat
		if !spec.SupportsFormat(*format) {
			return fmt.Errorf("invalid format %q", *format)
		}
		testPath := *subRulesFile
		subRest := sub.Args()
		if len(subRest) == 1 {
			testPath = subRest[0]
		} else if len(subRest) > 1 {
			return errors.New("rules test takes at most one path")
		}
		plan, err := compile(testPath, false)
		if err != nil {
			return err
		}
		o.RequireExamples = true
		o.RequireSurfaces = testPath == ""
		rep, err := engine.TestRuleExamples(plan, o)
		if err != nil {
			return err
		}
		if *format == "json" {
			_ = json.NewEncoder(os.Stdout).Encode(rep)
		} else {
			fmt.Printf("%d/%d rule examples passed\n", rep.Passed, rep.Total)
			waiting := 0
			for _, n := range rep.Waiting {
				waiting += n
			}
			if waiting > 0 {
				fmt.Printf("%d wait for a language that is not supported yet\n", waiting)
			}
			for _, f := range rep.Failures {
				fmt.Fprintf(os.Stderr, "FAIL %s/%s (%s): expect %s, got %s %s\n", f.RuleID, f.Example, f.Surface, f.Expect, f.Got, f.Detail)
			}
		}
		if len(rep.Failures) > 0 {
			return fmt.Errorf("%d rule examples failed", len(rep.Failures))
		}
		return nil
	}
	validate := cmd == "rules" && len(rest) == 2 && rest[0] == "validate"
	if validate {
		if *path != "" || rest[1] == "" {
			return errors.New("specify one validation path")
		}
		*path = rest[1]
	}
	plan, err := compile(*path, validate)
	if err != nil {
		return err
	}
	if validate {
		fmt.Printf("%d rules, %d predicates, digest %s\n", len(plan.Rules), len(plan.Predicates), plan.Digest)
		if p := plan.Pack; p != nil {
			fmt.Printf("pack %s, %d modules, vocabulary %s, digest %s\n", terminal(p.Name), len(p.Modules), p.Vocabulary, p.Digest)
		}
		return nil
	}
	if cmd == "rules" || cmd == "predicates" {
		var id string
		if len(rest) == 2 && rest[0] == "show" {
			id = rest[1]
		} else if len(rest) > 0 {
			return errors.New(usage)
		}
		out, err := plan.Describe(cmd, id)
		if err == nil {
			fmt.Print(out)
		}
		return err
	}
	if cmd == "explain" {
		if len(rest) < 1 {
			return errors.New("expected a finding ID or PATH::TEST with --rule")
		}
		if len(o.Rules) == 1 && strings.Contains(rest[0], "::") {
			target, err := engine.ResolveDeclaration(rest[0])
			if err != nil {
				return err
			}
			rep, err := engine.ExplainRule(plan, o, o.Rules[0], target)
			if err != nil {
				return err
			}
			if *format == "json" {
				return json.NewEncoder(os.Stdout).Encode(rep)
			}
			writeWhyNot(os.Stdout, rep)
			return nil
		}
		o.Explain = rest[0]
		rest = rest[1:]
	}
	if !spec.SupportsFormat(*format) {
		return fmt.Errorf("invalid format")
	}
	var acks map[string]string
	var baseAcks map[string]string
	var baseProblem error
	if *ackPath != "" {
		ackSources, err := query.LoadModules(*ackPath)
		if err != nil {
			return err
		}
		acks, err = engine.DecodeAcknowledgements(ackSources)
		if err != nil {
			return err
		}
		if o.Base != "" {
			baseSources, status, err := engine.ReadBaseModules(o.Base, *ackPath)
			switch status {
			case engine.BaseFilePresent:
				baseAcks, baseProblem = engine.DecodeAcknowledgements(baseSources)
			case engine.BaseFileAbsent:
				baseAcks = map[string]string{}
			case engine.BaseFileUnreadable:
				baseProblem = err
			}
		}
	}
	// An explained ID is looked up in the whole repository unless paths follow it.
	if o.Explain == "" || len(rest) > 0 {
		if o.Paths, err = engine.ResolvePaths(rest); err != nil {
			return err
		}
	}
	o.Diagnostics = *format == "json"
	o.OrderByClaim = *format == "text" || *format == "markdown"
	o.Acknowledgements = acks
	o.BaseAcknowledgements = baseAcks
	r, err := engine.Scan(plan, o)
	if err != nil {
		return err
	}
	r.Run.Pack = plan.Pack
	gated := map[string]bool{}
	var gatedList []engine.Finding
	if *gate {
		gatedList = r.GateFindings(o.Base != "")
		for _, f := range gatedList {
			gated[f.ID] = true
		}
	}
	if baseProblem != nil {
		problem := fmt.Sprintf("base acknowledgements unusable, additions not compared: %v", baseProblem)
		r.Run.Warnings = append(r.Run.Warnings, problem)
		fmt.Fprintln(os.Stderr, "thinmint:", terminal(problem))
	}
	for _, u := range r.Run.Errors {
		fmt.Fprintln(os.Stderr, "thinmint:", terminal(u.ScannerError()))
	}
	for _, u := range r.Run.UnanalyzedPaths {
		fmt.Fprintln(os.Stderr, "thinmint:", terminal(u.String()))
	}
	if len(r.Run.WithoutTests) > 0 {
		fmt.Fprintln(os.Stderr, "thinmint: nothing to analyze:", terminal(strings.Join(r.Run.WithoutTests, ", ")))
	}
	if r.Run.Base != "" && len(r.Run.UnanalyzedPaths) == 0 {
		for _, line := range r.Run.NotSupported() {
			fmt.Fprintln(os.Stderr, "thinmint: incomplete:", line)
		}
	}
	if n := len(r.Run.PossibleTests); n > 0 {
		fmt.Fprintf(os.Stderr, "thinmint: incomplete: %d files may hold tests that were not recognized\n", n)
	}
	enc := json.NewEncoder(os.Stdout)
	switch *format {
	case "json":
		b := r.Breakdown()
		r.DiagnosticsSummary = &b
		err = enc.Encode(r)
	case "sarif":
		err = sarif(r, gated)
	case "markdown":
		err = writeMarkdown(os.Stdout, r, gated, gatedList, *gate)
	default:
		writeText(os.Stdout, r, o.Explain != "", gated)
	}
	if err != nil {
		return err
	}
	if *gate && len(gated) > 0 {
		if *format == "json" || *format == "sarif" {
			shown := map[string]bool{}
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					shown[f.ID] = true
				}
			}
			var hidden []engine.Finding
			for _, f := range gatedList {
				if !shown[f.ID] {
					hidden = append(hidden, f)
				}
			}
			if len(hidden) > 0 {
				fmt.Fprintf(os.Stderr, "thinmint: %d gate blocker(s) hidden by display filters:\n", len(hidden))
				for _, f := range hidden {
					fmt.Fprintf(os.Stderr, "  %s %s:%d (%s) · %s\n", terminal(f.Rule.ID), terminal(f.Span.Path), f.Span.Line, terminal(f.Rule.Claim), f.ID)
				}
			}
		}
		return gateError{count: len(gated)}
	}
	return incomplete(&r.Run, *gate)
}

// incomplete is the error of a scan that did not find a reason to fail the gate
// and left something out. A failure of thinmint counts without a gate too.
func incomplete(r *engine.Run, gate bool) error {
	if n := len(r.Errors); n > 0 {
		return scannerError{count: n}
	}
	if n := len(r.UnanalyzedPaths); gate && n > 0 {
		return unanalyzedError{count: n}
	}
	return nil
}

func writeText(w io.Writer, r *engine.Report, explain bool, gated map[string]bool) {
	ordered := slices.Clone(r.Groups)
	slices.SortStableFunc(ordered, func(a, b *engine.Group) int {
		return engine.GroupClaimRank(a) - engine.GroupClaimRank(b)
	})
	shown := map[string]bool{}
	for _, g := range ordered {
		label := g.Severity
		if g.Change != "" {
			label += " · " + g.Change
		}
		fmt.Fprintf(w, "[%s] %s:%d %s\n", label, terminal(g.Declaration.Path), g.Declaration.Line, terminal(g.Test))
		for _, f := range g.Reviews() {
			shown[f.ID] = true
			for _, extra := range f.Additional {
				shown[extra.ID] = true
			}
			loc := ""
			if f.Span.Path != "" && f.Span.Line > 0 {
				loc = fmt.Sprintf(" %s:%d", terminal(f.Span.Path), f.Span.Line)
			}
			tag := ""
			switch {
			case explain && gated[f.ID]:
				tag = fmt.Sprintf(" (%s, gate)", f.Rule.Claim)
			case explain:
				tag = fmt.Sprintf(" (%s)", f.Rule.Claim)
			case gated[f.ID]:
				tag = " (gate)"
			}
			fmt.Fprintf(w, "  %s%s %s%s · %s\n", f.Rule.ID, loc, terminal(f.Rule.Title), tag, terminal(strings.Join(strings.Fields(f.Evidence), " ")))
			if explain {
				fmt.Fprintf(w, "    %s\n", f.ID)
			}
			if f.Witness != nil && f.Witness.Value != "" && f.Witness.Value != f.Evidence {
				if explain {
					fmt.Fprintf(w, "    %s %q\n", f.Witness.Type, f.Witness.Value)
				} else if f.Witness.Type != "source_span" {
					fmt.Fprintf(w, "    example: %s\n", terminal(f.Witness.Value))
				}
			}
			for _, extra := range f.Additional {
				if explain {
					fmt.Fprintf(w, "    %s %s:%d · %s\n", terminal(extra.Rule.ID), terminal(extra.Span.Path), extra.Span.Line, extra.ID)
				} else {
					fmt.Fprintf(w, "    %s %s:%d\n", terminal(extra.Rule.ID), terminal(extra.Span.Path), extra.Span.Line)
				}
			}
			writeAssumptions(w, f.Assumed, g.Declaration.Path, f.Span.Path, f.ID, explain)
			if f.Witness != nil && f.Witness.Assumptions != "" {
				if f.Witness.Assumptions == "Scope limited to the matched graph relations." && f.Rule.Risk != "" {
					fmt.Fprintln(w, "   ", terminal(f.Rule.Risk))
				} else {
					fmt.Fprintln(w, "   ", terminal(f.Witness.Assumptions))
				}
			}
			if !g.Incomplete && f.Recommendation != "" {
				fmt.Fprintln(w, "    advice:", terminal(f.Recommendation))
			}
			if explain {
				if g.Incomplete {
					fmt.Fprintln(w, "   ", terminal(f.Rule.Risk))
				} else {
					fmt.Fprintln(w, "   ", terminal(f.Rule.Risk), terminal(f.Rule.Advice))
				}
				for _, s := range f.Proof {
					fmt.Fprintf(w, "    %s:%d %s %v = %s\n", terminal(s.Span.File), s.Span.Line, terminal(s.Op), terminal(fmt.Sprint(s.Args)), s.Truth)
				}
				for _, s := range f.Related {
					fmt.Fprintf(w, "    %s:%d\n", terminal(s.Path), s.Line)
				}
			}
		}
		if explain {
			for _, reason := range g.Reasons {
				fmt.Fprintln(w, "   ", terminal(reason))
			}
		}
	}
	if len(gated) > 0 {
		var hiddenBlockers []engine.Finding
		for _, f := range r.GateFindings(r.Run.Base != "") {
			if gated[f.ID] && !shown[f.ID] {
				hiddenBlockers = append(hiddenBlockers, f)
			}
		}
		if len(hiddenBlockers) > 0 {
			fmt.Fprintf(w, "Gate blockers hidden by display filters (%d):\n", len(hiddenBlockers))
			for _, f := range hiddenBlockers {
				fmt.Fprintf(w, "  %s %s:%d (%s, gate) · %s\n", terminal(f.Rule.ID), terminal(f.Span.Path), f.Span.Line, terminal(f.Rule.Claim), f.ID)
				if f.Recommendation != "" {
					fmt.Fprintln(w, "    advice:", terminal(f.Recommendation))
				}
			}
		}
	}
	if r.Run.Acknowledged > 0 {
		if r.Run.AcknowledgedCertain > 0 {
			fmt.Fprintf(w, "Acknowledged: %d finding(s) (%d cannot_fail).\n", r.Run.Acknowledged, r.Run.AcknowledgedCertain)
		} else {
			fmt.Fprintf(w, "Acknowledged: %d finding(s).\n", r.Run.Acknowledged)
		}
	}
	if len(r.StaleAcknowledgements) > 0 {
		ids := make([]string, len(r.StaleAcknowledgements))
		for i, a := range r.StaleAcknowledgements {
			ids[i] = a.ID
		}
		fmt.Fprintf(w, "Stale acknowledgements (%d): %s\n", len(ids), terminal(strings.Join(ids, ", ")))
	}
	if len(r.AddedAcknowledgements) > 0 {
		ids := make([]string, len(r.AddedAcknowledgements))
		for i, a := range r.AddedAcknowledgements {
			ids[i] = a.ID
		}
		fmt.Fprintf(w, "Added acknowledgements (%d): %s\n", len(ids), terminal(strings.Join(ids, ", ")))
	}
	for _, line := range r.Run.Cuts() {
		fmt.Fprintln(w, terminal(line)+".")
	}
	if r.Run.Base == "" && r.Run.UncommittedTestChanges {
		fmt.Fprintln(w, "Tip: uncommitted test changes detected; run with --changed HEAD to scope the scan.")
	}
}

func writeAssumptions(w io.Writer, all []graph.Assumption, declPath, spanPath, findingID string, explain bool) {
	if len(all) == 0 {
		return
	}
	type key struct {
		reason, name, path string
		line               int
	}
	seen := make(map[key]bool, len(all))
	var local, other []graph.Assumption
	for _, a := range all {
		k := key{a.Reason, a.Name, a.Span.Path, a.Span.Line}
		if seen[k] {
			continue
		}
		seen[k] = true
		if a.Span.Path == declPath || a.Span.Path == spanPath {
			local = append(local, a)
		} else {
			other = append(other, a)
		}
	}
	unique := append(local, other...)
	const defaultLimit = 3
	shown := unique
	if !explain && len(shown) > defaultLimit {
		shown = unique[:defaultLimit]
	}
	for _, a := range shown {
		fmt.Fprintf(w, "    assumes: %s: %s (%s:%d)\n", terminal(a.Reason), terminal(a.Name), terminal(a.Span.Path), a.Span.Line)
	}
	if hidden := len(unique) - len(shown); hidden > 0 {
		fmt.Fprintf(w, "    (+%d more assumptions; run thinmint explain %s)\n", hidden, findingID)
	}
}

func topUnknownCauses(causes map[string]int, limit int) string {
	if len(causes) == 0 {
		return ""
	}
	type pair struct {
		cause string
		count int
	}
	items := make([]pair, 0, len(causes))
	for k, v := range causes {
		items = append(items, pair{cause: k, count: v})
	}
	slices.SortFunc(items, func(a, b pair) int {
		if a.count != b.count {
			return b.count - a.count
		}
		return strings.Compare(a.cause, b.cause)
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	parts := make([]string, len(items))
	for i, it := range items {
		parts[i] = fmt.Sprintf("%s (%d)", terminal(it.cause), it.count)
	}
	return strings.Join(parts, ", ")
}
func init() {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				engine.Version = s.Value
			}
		}
	}
}

// describeFrameworks lists each loaded table with its bindings and names.
func describeFrameworks(s *frameworks.Set) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d tables, digest %s\n", len(s.Tables()), s.Digest())
	for _, t := range s.Tables() {
		fmt.Fprintf(&b, "\n%s (%s)\n", t.Framework, strings.Join(t.Surfaces, ", "))
		for _, name := range slices.Sorted(maps.Keys(t.Checks)) {
			for _, r := range t.Checks[name] {
				fmt.Fprintf(&b, "  %s: %s\n", name, strings.TrimSpace(r.Effect+" "+string(r.Kind)))
			}
		}
		for _, name := range slices.Sorted(maps.Keys(t.Lifecycle)) {
			fmt.Fprintf(&b, "  %s: lifecycle\n", name)
		}
	}
	return b.String()
}

func callOf(u engine.UnknownEntry) string {
	if u.Call == "" {
		return ""
	}
	return " " + terminal(u.Call)
}

func writeFactReport(w io.Writer, rep *engine.FactReport) {
	fmt.Fprintf(w, "%s::%s (%s, %s:%d)\n", terminal(rep.Path), terminal(rep.Test), rep.Language, terminal(rep.Span.Path), rep.Span.Line)
	for _, e := range rep.Entities {
		fmt.Fprintf(w, "\n%s#%d %s (%s:%d)\n", e.Kind, e.Index, terminal(e.Label), terminal(e.Span.Path), e.Span.Line)
		if e.Truncated {
			fmt.Fprintf(w, "  truncated: %s\n", strings.Join(e.TruncatedFacts, ", "))
		}
		for _, u := range e.Unknowns {
			fmt.Fprintf(w, "  unknown:%s %s (%s, %s:%d)\n", callOf(u), terminal(u.Reason), u.Extent, terminal(u.Span.Path), u.Span.Line)
		}
		for _, f := range e.Facts {
			if f.Arg != "" {
				fmt.Fprintf(w, "  %s(%s) = %s\n", f.Name, f.Arg, f.Truth)
			} else {
				fmt.Fprintf(w, "  %s = %s\n", f.Name, f.Truth)
			}
		}
	}
	if len(rep.Warnings) > 0 {
		fmt.Fprintln(w, "\nWarnings:")
		for _, warn := range rep.Warnings {
			fmt.Fprintf(w, "  %s\n", terminal(warn))
		}
	}
	if len(rep.Unknowns) > 0 {
		fmt.Fprintln(w, "\nUnknowns:")
		for _, u := range rep.Unknowns {
			if u.Extent != "" {
				fmt.Fprintf(w, "  %s:%d [%s]%s %s\n", terminal(u.Span.Path), u.Span.Line, u.Extent, callOf(u), terminal(u.Reason))
			} else {
				fmt.Fprintf(w, "  %s:%d %s\n", terminal(u.Span.Path), u.Span.Line, terminal(u.Reason))
			}
		}
	}
}

func writeFactDiff(w io.Writer, d *engine.FactDiff) {
	fmt.Fprintf(w, "diff %s vs %s\n", terminal(d.Left), terminal(d.Right))
	for _, warn := range d.Warnings {
		fmt.Fprintf(w, "  warning: %s\n", terminal(warn))
	}
	for _, u := range d.Unmatched {
		fmt.Fprintf(w, "  unmatched (%s): %s#%d %s\n", u.Side, u.Kind, u.Index, terminal(u.Label))
	}
	for _, row := range d.Diffs {
		name := row.Fact
		if row.Arg != "" {
			name += "(" + row.Arg + ")"
		}
		ref := fmt.Sprintf("%s#%d", row.EntityKind, row.EntityIndex)
		if row.Shifted {
			ref = fmt.Sprintf("%s#%d->#%d", row.EntityKind, row.EntityIndex, row.RightIndex)
		}
		fmt.Fprintf(w, "  %s %s: %s -> %s\n", ref, name, row.Left, row.Right)
	}
}

func writeWhyNot(w io.Writer, rep *engine.WhyNotReport) {
	fmt.Fprintf(w, "%s on %s::%s", rep.RuleID, terminal(rep.Path), terminal(rep.Test))
	if rep.Skipped {
		fmt.Fprint(w, " (skipped test)")
	}
	if rep.Incomplete {
		fmt.Fprint(w, " (incomplete selector)")
	}
	if rep.BindingsTruncated {
		fmt.Fprint(w, " (bindings display limit reached)")
	}
	if rep.BudgetExhausted {
		fmt.Fprint(w, " (evaluation budget exhausted)")
	}
	fmt.Fprintln(w)
	for _, b := range rep.Bindings {
		fmt.Fprintf(w, "  %s (%s:%d) = %s", b.SubjectID, terminal(b.Span.Path), b.Span.Line, b.Truth)
		if b.Truth == query.True {
			if b.Emitted && b.FindingID != "" {
				fmt.Fprintf(w, " [finding %s]", b.FindingID)
			} else if !b.Emitted && b.WithheldReason != "" {
				fmt.Fprintf(w, " [no finding emitted: %s]", terminal(b.WithheldReason))
			}
		}
		if b.ProofTruncated {
			fmt.Fprint(w, " [proof display truncated]")
		}
		if b.BudgetExhausted {
			fmt.Fprint(w, " [evaluation budget exhausted]")
		}
		fmt.Fprintln(w)
		if b.Truth == query.True {
			for _, s := range b.Steps {
				fmt.Fprintf(w, "    %s:%d %s %v = %s\n", terminal(s.Span.File), s.Span.Line, terminal(s.Op), terminal(fmt.Sprint(s.Args)), s.Truth)
			}
			if b.ProofTruncated {
				fmt.Fprintln(w, "    [proof display limit reached]")
			}
		} else {
			if b.Decisive != nil {
				if b.Decisive.Op == "ref" {
					fmt.Fprintf(w, "    decisive: %s:%d missing reference %v = %s\n", terminal(b.Decisive.Span.File), b.Decisive.Span.Line, terminal(fmt.Sprint(b.Decisive.Args)), b.Decisive.Truth)
				} else {
					fmt.Fprintf(w, "    decisive: %s:%d %s %v = %s\n", terminal(b.Decisive.Span.File), b.Decisive.Span.Line, terminal(b.Decisive.Op), terminal(fmt.Sprint(b.Decisive.Args)), b.Decisive.Truth)
				}
			}
			for _, u := range b.Blocking {
				if u.Call != "" {
					fmt.Fprintf(w, "    blocked by: %s (%s:%d) %s\n", terminal(u.Call), terminal(u.Span.Path), u.Span.Line, terminal(u.Reason))
				} else {
					fmt.Fprintf(w, "    blocked by: %s:%d %s\n", terminal(u.Span.Path), u.Span.Line, terminal(u.Reason))
				}
			}
		}
	}
	if len(rep.Unknowns) > 0 {
		fmt.Fprintln(w, "  unknowns:")
		for _, u := range rep.Unknowns {
			if u.Extent != "" {
				fmt.Fprintf(w, "    %s:%d [%s]%s %s\n", terminal(u.Span.Path), u.Span.Line, u.Extent, callOf(u), terminal(u.Reason))
			} else {
				fmt.Fprintf(w, "    %s:%d%s %s\n", terminal(u.Span.Path), u.Span.Line, callOf(u), terminal(u.Reason))
			}
		}
	}
}
