package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"unicode"

	"github.com/paintedwolf-ai/thinmint/internal/cli"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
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

func main() {
	err := run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "thinmint:", terminal(err.Error()))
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
	conventions, err := frameworks.Load(*tables)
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
		if *diffMode {
			if len(rest) != 2 {
				return errors.New("facts --diff requires two PATH::TEST arguments")
			}
			left, err := engine.InspectFacts(o, rest[0], *entityFilter, *factFilter)
			if err != nil {
				return err
			}
			right, err := engine.InspectFacts(o, rest[1], *entityFilter, *factFilter)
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
		rep, err := engine.InspectFacts(o, rest[0], *entityFilter, *factFilter)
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
		switch *format {
		case "text":
			fmt.Print(graph.DescribeLanguages(conventions))
		case "markdown":
			fmt.Print(graph.CapabilityMatrixMarkdown(conventions))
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
		switch order {
		case "entity":
			fmt.Print(engine.Registry().Reference())
		case "question":
			fmt.Print(engine.Registry().ReferenceByQuestion())
		default:
			return fmt.Errorf("invalid --by value %q (expected entity or question)", order)
		}
		return nil
	}
	if cmd == "rules" && len(rest) >= 1 && rest[0] == "test" {
		sub := flag.NewFlagSet("rules test", flag.ContinueOnError)
		subFormat := sub.String("format", *format, "text or json")
		subRulesFile := sub.String("rules-file", *path, "YAML/JSON bundle path")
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
			rep, err := engine.ExplainRule(plan, o, o.Rules[0], rest[0])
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
	o.Diagnostics = *format == "json"
	o.Paths = rest
	r, err := engine.Scan(plan, o)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	fmt.Fprintf(os.Stderr, "%d files, %d tests, %d checks, %d unresolved tests, %d warnings, showing %d groups\n", r.Run.Files, r.Run.Tests, r.Run.Checks, r.Run.Unresolved, len(r.Run.Warnings), len(r.Groups))
	switch *format {
	case "json":
		b := r.Breakdown()
		r.DiagnosticsSummary = &b
		return enc.Encode(r)
	case "sarif":
		return sarif(r)
	default:
		writeText(os.Stdout, r, o.Explain != "")
	}
	return nil
}

func writeText(w io.Writer, r *engine.Report, explain bool) {
	for _, g := range r.Groups {
		label := g.Severity
		if g.Change != "" {
			label += " · " + g.Change
		}
		fmt.Fprintf(w, "[%s] %s:%d %s\n", label, terminal(g.Declaration.Path), g.Declaration.Line, terminal(g.Test))
		for _, f := range g.Reviews() {
			fmt.Fprintf(w, "  %s %s (%s) · %s\n    %s\n", f.Rule.ID, terminal(f.Rule.Title), f.Rule.Claim, terminal(strings.Join(strings.Fields(f.Evidence), " ")), f.ID)
			if f.Witness != nil && f.Witness.Value != f.Evidence {
				fmt.Fprintf(w, "    %s %q\n", f.Witness.Type, f.Witness.Value)
			}
			for _, extra := range f.Additional {
				fmt.Fprintf(w, "    %s %s:%d · %s\n", terminal(extra.Rule.ID), terminal(extra.Span.Path), extra.Span.Line, extra.ID)
			}
			if f.Witness != nil && len(f.Witness.AssumedCalls) > 0 {
				parts := make([]string, len(f.Witness.AssumedCalls))
				for i, call := range f.Witness.AssumedCalls {
					parts[i] = fmt.Sprintf("%s (%s:%d)", terminal(strings.Join(strings.Fields(call.Name), " ")), terminal(call.Span.Path), call.Span.Line)
				}
				fmt.Fprintf(w, "    assumes returns: %s\n", strings.Join(parts, ", "))
			}
			if f.Witness != nil && f.Witness.Assumptions != "" {
				if f.Witness.Assumptions == "Scope limited to the matched graph relations." && f.Rule.Risk != "" {
					fmt.Fprintln(w, "   ", terminal(f.Rule.Risk))
				} else {
					fmt.Fprintln(w, "   ", terminal(f.Witness.Assumptions))
				}
			}
			if explain {
				fmt.Fprintln(w, "   ", terminal(f.Rule.Risk), terminal(f.Rule.Advice))
				for _, s := range f.Proof {
					fmt.Fprintf(w, "    %s:%d %s %v = %s\n", terminal(s.Span.File), s.Span.Line, terminal(s.Op), terminal(fmt.Sprint(s.Args)), s.Truth)
				}
				for _, s := range f.Related {
					fmt.Fprintf(w, "    %s:%d\n", terminal(s.Path), s.Line)
				}
			}
		}
		for _, reason := range g.Reasons {
			fmt.Fprintln(w, "   ", terminal(reason))
		}
	}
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
	fmt.Fprintf(&b, "%d tables, digest %s\n", len(s.Tables), s.Digest())
	for _, t := range s.Tables {
		fmt.Fprintf(&b, "\n%s (%s) from %s\n", t.Framework, strings.Join(t.Surfaces, ", "), t.Source)
		for _, bind := range t.Bindings {
			fmt.Fprintf(&b, "  bound by %s %s", bind.Kind, bind.Value)
			if bind.Export != "" {
				fmt.Fprintf(&b, ", export %s as %s", bind.Export, bind.Role)
			}
			if bind.Fatal {
				b.WriteString(", fatal")
			}
			b.WriteString("\n")
		}
		names := make([]string, 0, len(t.Names))
		for name := range t.Names {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			e := t.Names[name]
			detail := e.Effect
			if e.Kind != "" {
				detail += " " + e.Kind
			}
			if e.Registration != "" {
				detail += " " + e.Registration
			}
			fmt.Fprintf(&b, "  %s: %s\n", name, detail)
		}
		if t.Unlisted != nil {
			fmt.Fprintf(&b, "  other names: %s %s\n", t.Unlisted.Effect, t.Unlisted.Kind)
		}
	}
	return b.String()
}

func writeFactReport(w io.Writer, rep *engine.FactReport) {
	fmt.Fprintf(w, "%s::%s (%s, %s:%d)\n", terminal(rep.Path), terminal(rep.Test), rep.Language, terminal(rep.Span.Path), rep.Span.Line)
	for _, e := range rep.Entities {
		fmt.Fprintf(w, "\n%s#%d %s (%s:%d)\n", e.Kind, e.Index, terminal(e.Label), terminal(e.Span.Path), e.Span.Line)
		if e.Truncated {
			fmt.Fprintf(w, "  truncated: %s\n", strings.Join(e.TruncatedFacts, ", "))
		}
		for _, u := range e.Unknowns {
			fmt.Fprintf(w, "  unknown: %s (%s, %s:%d)\n", terminal(u.Reason), u.Extent, terminal(u.Span.Path), u.Span.Line)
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
				fmt.Fprintf(w, "  %s:%d [%s] %s\n", terminal(u.Span.Path), u.Span.Line, u.Extent, terminal(u.Reason))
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
			call := ""
			if u.Call != "" {
				call = " " + terminal(u.Call)
			}
			if u.Extent != "" {
				fmt.Fprintf(w, "    %s:%d [%s]%s %s\n", terminal(u.Span.Path), u.Span.Line, u.Extent, call, terminal(u.Reason))
			} else {
				fmt.Fprintf(w, "    %s:%d%s %s\n", terminal(u.Span.Path), u.Span.Line, call, terminal(u.Reason))
			}
		}
	}
}
