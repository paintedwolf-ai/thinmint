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
	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

var usage = errors.New(cli.Usage())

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

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ge gateError
	if errors.As(err, &ge) {
		return 1
	}
	return 2
}

func main() {
	err := run(os.Args[1:])
	if err != nil {
		if err == usage {
			fmt.Fprintln(os.Stderr, usage)
		} else {
			fmt.Fprintln(os.Stderr, "thinmint:", terminal(err.Error()))
		}
		os.Exit(exitCode(err))
	}
}

func commandFlags(name string, bindings *flag.FlagSet, options []cli.FlagSpec) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	for _, option := range options {
		binding := bindings.Lookup(option.Name)
		fs.Var(binding.Value, option.Name, option.Usage)
		fs.Lookup(option.Name).DefValue = binding.DefValue
	}
	// Parse errors may contain raw command-line input. Only the explicit
	// help path can print trusted defaults directly.
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	return fs
}

func parseFlags(fs *flag.FlagSet, args []string) error {
	err := fs.Parse(args)
	if err == flag.ErrHelp {
		fs.SetOutput(os.Stderr)
		fmt.Fprintln(os.Stderr, "Usage of", fs.Name()+":")
		fs.PrintDefaults()
	}
	return err
}

func run(args []string) error {
	return runTo(args, os.Stdout)
}

func runTo(args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" || args[0] == "-h" {
		fmt.Println(usage)
		return nil
	}
	cmd := args[0]
	spec, ok := cli.Lookup(cmd)
	if !ok {
		return usage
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
	bindings := flag.NewFlagSet(cmd, flag.ContinueOnError)
	var o engine.Options
	path := bindings.String("rules-file", "", "")
	tables := bindings.String("frameworks-file", "", "")
	ackPath := bindings.String("acknowledged", "", "")
	gate := bindings.Bool("gate", false, "")
	format := bindings.String("format", "text", "")
	entityFilter := bindings.String("entity", "", "")
	factFilter := bindings.String("fact", "", "")
	diffMode := bindings.Bool("diff", false, "")
	byOrder := bindings.String("by", "entity", "")
	bindings.IntVar(&o.Workers, "workers", 0, "")
	bindings.IntVar(&o.Limit, "limit", 0, "")
	bindings.BoolVar(&o.Direct, "direct", false, "")
	bindings.StringVar(&o.Base, "changed", "", "")
	bindings.StringVar(&o.Severity, "severity", "low", "")
	bindings.Func("rule", "", func(id string) error { o.Rules = append(o.Rules, id); return nil })
	fs := commandFlags(cmd, bindings, spec.Flags)
	if err := parseFlags(fs, args[1:]); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	rest := fs.Args()
	allowed := spec.Options(rest)
	var rejected error
	fs.Visit(func(f *flag.Flag) {
		if (f.Name == "entity" || f.Name == "fact") && f.Value.String() == "" {
			rejected = fmt.Errorf("--%s requires a nonempty filter", f.Name)
		} else if !slices.ContainsFunc(allowed, func(option cli.FlagSpec) bool { return option.Name == f.Name }) {
			rejected = fmt.Errorf("--%s does not apply to this %s request", f.Name, cmd)
		}
	})
	if rejected != nil {
		return rejected
	}
	if cmd == "rules" && len(rest) > 0 && (rest[0] == "test" || rest[0] == "reference") {
		sub := commandFlags("rules "+rest[0], bindings, allowed)
		if err := parseFlags(sub, rest[1:]); err != nil {
			if err == flag.ErrHelp {
				return nil
			}
			return err
		}
		rest = append([]string{rest[0]}, sub.Args()...)
	}
	if len(spec.Formats) > 0 && !spec.SupportsFormat(*format) {
		return fmt.Errorf("invalid format %q", *format)
	}
	if cmd == "explain" && len(rest) > 0 && strings.Contains(rest[0], "::") {
		if len(o.Rules) != 1 || len(rest) != 1 {
			return errors.New("explain requires one --rule and one PATH::TEST")
		}
		if *format != "text" && *format != "json" {
			return fmt.Errorf("invalid format %q for explain --rule", *format)
		}
	}
	conventions, err := frameworks.Extended(*tables)
	if err != nil {
		return err
	}
	if cmd == "frameworks" {
		if len(rest) > 0 {
			return usage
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
			diff, err := engine.InspectFactsDiff(o, targets[0], targets[1], *entityFilter, *factFilter)
			if err != nil {
				return err
			}
			if *format == "json" {
				return json.NewEncoder(stdout).Encode(diff)
			}
			return writeFactDiff(stdout, diff)
		}
		if len(rest) != 1 {
			return errors.New("facts requires one PATH::TEST argument")
		}
		rep, err := engine.InspectFacts(o, targets[0], *entityFilter, *factFilter)
		if err != nil {
			return err
		}
		if *format == "json" {
			return json.NewEncoder(stdout).Encode(rep)
		}
		return writeFactReport(stdout, rep)
	}
	if cmd == "languages" {
		if len(rest) > 0 {
			return usage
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
		if len(rest) > 1 {
			return usage
		}
		order := *byOrder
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
		testPath := *path
		subRest := rest[1:]
		if len(subRest) == 1 {
			if testPath != "" {
				return errors.New("specify one rule bundle path")
			}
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
			if err := json.NewEncoder(os.Stdout).Encode(rep); err != nil {
				return err
			}
		} else {
			if _, err := fmt.Printf("%d/%d rule examples passed\n", rep.Passed, rep.Total); err != nil {
				return err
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
			return usage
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
				return json.NewEncoder(stdout).Encode(rep)
			}
			return writeWhyNot(stdout, rep)
		}
		o.Explain = rest[0]
		rest = rest[1:]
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
				if errors.Is(err, engine.ErrIncompleteListing) || errors.Is(err, engine.ErrBaseModuleLimit) {
					return err
				}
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
	if warning := r.Run.AckWarning; warning != "" && (*format == "text" || *format == "markdown") {
		fmt.Fprintln(os.Stderr, "thinmint:", terminal(warning))
	}
	if *format != "markdown" {
		for notice := range r.Run.Coverage(*gate) {
			fmt.Fprintln(os.Stderr, "thinmint:", terminal(notice.String()))
		}
	}
	if paths := r.Run.SelectionNotices.WithoutTests; len(paths) > 0 {
		names := make([]string, len(paths))
		for i, path := range paths {
			names[i] = display.Path(path)
		}
		fmt.Fprintln(os.Stderr, "thinmint: nothing to analyze:", strings.Join(names, ", "))
	} else if *format != "markdown" && r.Run.Tests == 0 && len(r.Run.Errors) == 0 && len(r.Run.UnanalyzedPaths) == 0 {
		fmt.Fprintln(os.Stderr, "thinmint: no supported tests selected")
	}
	if n := len(r.Run.PossibleTests); n > 0 && *format != "markdown" {
		fmt.Fprintf(os.Stderr, "thinmint: incomplete: %d files may hold tests that were not recognized\n", n)
	}
	enc := json.NewEncoder(stdout)
	switch *format {
	case "json":
		b := r.Breakdown()
		r.DiagnosticsSummary = &b
		err = enc.Encode(r)
	case "sarif":
		err = writeSARIF(stdout, r, gated, *gate)
	case "markdown":
		err = writeMarkdown(stdout, r, gated, gatedList, *gate)
	default:
		err = writeText(stdout, r, o.Explain != "", gated)
	}
	if err != nil {
		return err
	}
	if *gate && len(gated) > 0 {
		if *format != "markdown" {
			var hiddenOut io.Writer = os.Stderr
			if *format == "text" {
				hiddenOut = stdout
			}
			if err := writeHidden(hiddenOut, r, gatedList, *format == "text"); err != nil {
				return err
			}
		}
		return gateError{count: len(gated)}
	}
	if r.Run.Incomplete(*gate) {
		return fmt.Errorf("analysis incomplete")
	}
	if *gate && *format == "text" && r.Run.Unresolved > 0 {
		_, err = fmt.Fprintln(stdout, unresolvedGateNote(r.Run))
	}
	return err
}

// Observation witnesses describe the independent expectation as well as
// the replayed value. Keep that detail in text and code-scanning messages.
func witnessDetail(f *engine.Finding) string {
	w := f.Witness
	value, _ := w.Example()
	if w != nil && w.Type == "observation_trace" && w.Value != "" {
		value = w.Value
	}
	if value == f.Evidence {
		return ""
	}
	return value
}

func witnessScope(f *engine.Finding) string {
	if f.Witness != nil && f.Witness.Assumptions != "" {
		return f.Witness.Assumptions
	}
	return f.Rule.Risk
}

func writeHidden(w io.Writer, r *engine.Report, blockers []engine.Finding, text bool) error {
	shown := map[string]bool{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			shown[f.ID] = true
		}
	}
	var hidden []engine.Finding
	for _, f := range blockers {
		if !shown[f.ID] {
			hidden = append(hidden, f)
		}
	}
	if len(hidden) == 0 {
		return nil
	}
	ew := &errWriter{w: w}
	w = ew
	if text {
		fmt.Fprintf(w, "Gate blockers hidden by display filters (%d):\n", len(hidden))
	} else {
		fmt.Fprintf(w, "thinmint: %d gate blocker(s) hidden by display filters:\n", len(hidden))
	}
	for _, f := range hidden {
		fmt.Fprintf(w, "  %s %s:%d (%s, gate) · %s\n", terminal(f.Rule.ID), display.Path(f.Span.Path), f.Span.Line, terminal(f.Rule.Claim), f.ID)
		if text && f.Recommendation != "" {
			fmt.Fprintln(w, "    advice:", terminal(f.Recommendation))
		}
	}
	return ew.err
}

func findingTag(explain, gated bool, claim string) string {
	switch {
	case explain && gated:
		return fmt.Sprintf(" (%s, gate)", claim)
	case explain:
		return fmt.Sprintf(" (%s)", claim)
	case gated:
		return " (gate)"
	}
	return ""
}

func writeText(w io.Writer, r *engine.Report, explain bool, gated map[string]bool) error {
	ew := &errWriter{w: w}
	w = ew
	ordered := slices.Clone(r.Groups)
	slices.SortStableFunc(ordered, func(a, b *engine.Group) int {
		return engine.GroupClaimRank(a) - engine.GroupClaimRank(b)
	})
	for _, g := range ordered {
		label := g.Severity
		if g.Change != "" {
			label += " · " + g.Change
		}
		if r.Run.Base != "" && g.Incomplete {
			label += " · incomplete"
		}
		tag := func(f *engine.Finding) string {
			mark := findingTag(explain, gated[f.ID], f.Rule.Claim)
			switch {
			case r.Run.Base == "":
				return mark
			case r.IsNewFinding(g, f.ID):
				return mark + " · new"
			case r.BaseUnknown(g, f.ID):
				return mark + " · base unknown"
			default:
				return mark + " · existing"
			}
		}
		fmt.Fprintf(w, "[%s] %s:%d %s\n", label, display.Path(g.Declaration.Path), g.Declaration.Line, terminal(g.Test))
		for _, f := range g.Reviews() {
			loc := ""
			if f.Span.Path != "" && f.Span.Line > 0 {
				loc = fmt.Sprintf(" %s:%d", display.Path(f.Span.Path), f.Span.Line)
			}
			suffix := ""
			if !explain && len(f.Assumed) == 0 {
				suffix = " · id " + f.ID
			}
			fmt.Fprintf(w, "  %s%s %s%s · %s%s\n", f.Rule.ID, loc, terminal(f.Rule.Title), tag(&f.Finding), terminal(strings.Join(strings.Fields(f.Evidence), " ")), suffix)
			if explain {
				fmt.Fprintf(w, "    %s\n", f.ID)
			}
			if detail := witnessDetail(&f.Finding); detail != "" {
				if explain {
					fmt.Fprintf(w, "    %s %s\n", f.Witness.Type, terminal(detail))
				} else if f.Witness.Type != "source_span" {
					fmt.Fprintf(w, "    example: %s\n", terminal(detail))
				}
			}
			for _, extra := range f.Additional {
				fmt.Fprintf(w, "    %s %s:%d%s · id %s\n", terminal(extra.Rule.ID), display.Path(extra.Span.Path), extra.Span.Line, tag(&extra), extra.ID)
			}
			if explain {
				type lineKey struct {
					path string
					line int
				}
				counts := make(map[lineKey]int, len(f.Assumed))
				for _, a := range f.Assumed {
					counts[lineKey{a.Span.Path, a.Span.Line}]++
				}
				for _, a := range f.Assumed {
					loc := fmt.Sprintf("%s:%d", display.Path(a.Span.Path), a.Span.Line)
					if counts[lineKey{a.Span.Path, a.Span.Line}] > 1 && a.Span.Column > 0 {
						loc = fmt.Sprintf("%s:%d:%d", display.Path(a.Span.Path), a.Span.Line, a.Span.Column)
					}
					fmt.Fprintf(w, "    assumes: %s: %s (%s)\n", terminal(a.Reason), terminal(a.Name), loc)
				}
			} else if len(f.Assumed) > 0 {
				fmt.Fprintf(w, "    relies on assumptions — run: thinmint explain %s\n", f.ID)
			}
			scope := witnessScope(&f.Finding)
			if scope != "" && scope != f.Evidence {
				fmt.Fprintln(w, "   ", terminal(scope))
			}
			if !g.Incomplete && f.Recommendation != "" {
				fmt.Fprintln(w, "    advice:", terminal(f.Recommendation))
			}
			if explain {
				if risk := f.Rule.Risk; risk != "" && risk != scope && risk != f.Evidence {
					fmt.Fprintln(w, "   ", terminal(risk))
				}
				if !g.Incomplete && f.Rule.Advice != "" && f.Rule.Advice != f.Recommendation {
					fmt.Fprintln(w, "   ", terminal(f.Rule.Advice))
				}
				for _, s := range f.Proof {
					fmt.Fprintf(w, "    %s:%d %s %v = %s\n", display.Path(s.Span.File), s.Span.Line, terminal(s.Op), terminal(fmt.Sprint(s.Args)), s.Truth)
				}
				for _, s := range f.Related {
					fmt.Fprintf(w, "    %s:%d\n", display.Path(s.Path), s.Line)
				}
			}
		}
		if explain {
			for _, reason := range g.Reasons {
				fmt.Fprintln(w, "   ", terminal(reason))
			}
		}
	}
	if n := r.Run.OmittedGroups; n > 0 {
		fmt.Fprintf(w, "%d more finding group(s) omitted by --limit.\n", n)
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
	if warning := r.Run.SelectionNotices.Exclusion; warning != "" {
		fmt.Fprintln(w, terminal(warning))
	}
	for _, line := range r.Run.Cuts() {
		fmt.Fprintln(w, terminal(line)+".")
	}
	if r.Run.Base == "" && r.Run.UncommittedTestChanges {
		fmt.Fprintln(w, "Tip: uncommitted test changes detected; run with --changed HEAD to scope the scan.")
	}
	return ew.err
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

func writeFactReport(w io.Writer, rep *engine.FactReport) error {
	ew := &errWriter{w: w}
	w = ew
	fmt.Fprintf(w, "%s::%s (%s, %s:%d)\n", display.Path(rep.Path), terminal(rep.Test), rep.Language, display.Path(rep.Span.Path), rep.Span.Line)
	for _, e := range rep.Entities {
		fmt.Fprintf(w, "\n%s#%d %s (%s:%d)\n", e.Kind, e.Index, terminal(e.Label), display.Path(e.Span.Path), e.Span.Line)
		if e.Truncated {
			fmt.Fprintf(w, "  truncated: %s\n", strings.Join(e.TruncatedFacts, ", "))
		}
		for _, u := range e.Unknowns {
			fmt.Fprintf(w, "  unknown:%s %s (%s, %s:%d)\n", callOf(u), terminal(u.Reason), u.Extent, display.Path(u.Span.Path), u.Span.Line)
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
			fmt.Fprintf(w, "  %s:%d [%s]%s %s\n", display.Path(u.Span.Path), u.Span.Line, u.Extent, callOf(u), terminal(u.Reason))
		}
	}
	return ew.err
}

func writeFactDiff(w io.Writer, d *engine.FactDiff) error {
	ew := &errWriter{w: w}
	w = ew
	fmt.Fprintln(w, "References are local to each declaration. Equal counts do not imply equivalent checks.")
	side := func(label string, side engine.FactSide) {
		fmt.Fprintf(w, "%s  %s\n", label, terminal(side.Target))
		for _, warn := range side.Warnings {
			fmt.Fprintf(w, "  warning: %s\n", terminal(warn))
		}
	}
	side("left", d.Left)
	side("right", d.Right)
	if len(d.Rows) == 0 {
		fmt.Fprintln(w, "No facts were evaluated on either side for this selection.")
	}
	show := func(label string, refs []engine.FactRef) {
		fmt.Fprintf(w, "  %s (%d)", label, len(refs))
		if len(refs) == 0 {
			fmt.Fprint(w, " none observed")
		}
		for _, ref := range refs {
			fmt.Fprintf(w, " %s", ref.Subject)
			if len(ref.Arguments) > 0 {
				fmt.Fprintf(w, "(%s)", strings.Join(ref.Arguments, ", "))
			}
		}
		fmt.Fprintln(w)
	}
	for _, row := range d.Rows {
		name := row.Fact
		if row.Choice != "" {
			name += "(" + row.Choice + ")"
		}
		fmt.Fprintf(w, "%s %s = %s\n", row.Kind, name, row.Truth)
		show("left", row.Left)
		show("right", row.Right)
	}
	return ew.err
}

func writeWhyNot(w io.Writer, rep *engine.WhyNotReport) error {
	ew := &errWriter{w: w}
	w = ew
	fmt.Fprintf(w, "%s on %s::%s", rep.RuleID, display.Path(rep.Path), terminal(rep.Test))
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
		fmt.Fprintf(w, "  %s (%s:%d) = %s", b.SubjectID, display.Path(b.Span.Path), b.Span.Line, b.Truth)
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
				fmt.Fprintf(w, "    %s:%d %s %v = %s\n", display.Path(s.Span.File), s.Span.Line, terminal(s.Op), terminal(fmt.Sprint(s.Args)), s.Truth)
			}
			if b.ProofTruncated {
				fmt.Fprintln(w, "    [proof display limit reached]")
			}
		} else {
			if b.Decisive != nil {
				if b.Decisive.Op == "ref" {
					fmt.Fprintf(w, "    decisive: %s:%d missing reference %v = %s\n", display.Path(b.Decisive.Span.File), b.Decisive.Span.Line, terminal(fmt.Sprint(b.Decisive.Args)), b.Decisive.Truth)
				} else {
					fmt.Fprintf(w, "    decisive: %s:%d %s %v = %s\n", display.Path(b.Decisive.Span.File), b.Decisive.Span.Line, terminal(b.Decisive.Op), terminal(fmt.Sprint(b.Decisive.Args)), b.Decisive.Truth)
				}
			}
			for _, u := range b.Blocking {
				if u.Call != "" {
					fmt.Fprintf(w, "    blocked by: %s (%s:%d) %s\n", terminal(u.Call), display.Path(u.Span.Path), u.Span.Line, terminal(u.Reason))
				} else {
					fmt.Fprintf(w, "    blocked by: %s:%d %s\n", display.Path(u.Span.Path), u.Span.Line, terminal(u.Reason))
				}
			}
		}
	}
	if len(rep.Unknowns) > 0 {
		fmt.Fprintln(w, "  unknowns:")
		for _, u := range rep.Unknowns {
			fmt.Fprintf(w, "    %s:%d [%s]%s %s\n", display.Path(u.Span.Path), u.Span.Line, u.Extent, callOf(u), terminal(u.Reason))
		}
	}
	return ew.err
}
