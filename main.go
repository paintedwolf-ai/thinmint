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

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

const usage = `thinmint · No relation to the cookie

Review test behavior without running project code.

thinmint scan [options] [paths...]
thinmint explain [options] FINDING_ID
thinmint rules [show ID | validate PATH | schema | reference]
thinmint predicates [show NAME]
thinmint frameworks
thinmint languages [--format text|markdown]
thinmint version

Use --rules-file PATH with a file or directory of YAML and JSON modules.
Use --frameworks-file PATH to add framework convention tables.
Run thinmint scan --help for options.`

func requestsRedaction(args []string) bool {
	return slices.ContainsFunc(args, func(arg string) bool {
		key, _, _ := strings.Cut(arg, "=")
		return key == "-redact" || key == "--redact"
	})
}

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
		if requestsRedaction(os.Args) {
			err = errors.New("request failed (details withheld)")
		}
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
	if !slices.Contains([]string{"rules", "predicates", "scan", "explain", "frameworks", "languages"}, cmd) {
		return errors.New(usage)
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	var o engine.Options
	path := fs.String("rules-file", "", "YAML/JSON bundle path")
	tables := fs.String("frameworks-file", "", "trusted YAML/JSON framework table path")
	format := fs.String("format", "text", "text, json, jsonl, html, diagnostics or sarif")
	mask := fs.Bool("redact", false, "hide private evidence")
	fs.StringVar(&o.TypeScript, "typescript", "", "absolute path to a trusted external typescript.js compiler")
	fs.BoolVar(&o.Compiler, "compiler", false, "enable tracked-source compiler resolution")
	fs.IntVar(&o.Workers, "workers", 0, "parser workers (1–6, zero for automatic)")
	fs.IntVar(&o.Limit, "limit", 0, "maximum groups (zero for unlimited)")
	fs.BoolVar(&o.Direct, "direct", false, "only added or edited declarations with --changed")
	fs.StringVar(&o.Base, "changed", "", "compare with a Git revision")
	fs.StringVar(&o.At, "at", "", "scan the committed blobs of a Git revision instead of the working tree")
	fs.StringVar(&o.Severity, "severity", "low", "minimum priority (low, medium, high)")
	fs.Func("rule", "include a rule by ID (repeatable)", func(id string) error { o.Rules = append(o.Rules, id); return nil })
	if requestsRedaction(args) {
		fs.SetOutput(io.Discard)
	}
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
	if cmd == "languages" {
		if len(rest) > 0 {
			return errors.New(usage)
		}
		switch *format {
		case "text":
			fmt.Print(graph.DescribeLanguages(conventions))
		case "markdown":
			fmt.Print(graph.CapabilityMatrixMarkdown(conventions))
		default:
			return fmt.Errorf("invalid format")
		}
		return nil
	}
	o.Frameworks = conventions
	if cmd == "rules" && len(rest) == 1 {
		switch rest[0] {
		case "schema":
			fmt.Print(string(engine.Registry().Schema()))
			return nil
		case "reference":
			fmt.Print(engine.Registry().Reference())
			return nil
		}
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
		if *mask {
			return errors.New("inspection unavailable under redaction")
		}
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
		if *mask {
			return errors.New("inspection unavailable under redaction")
		}
		out, err := plan.Describe(cmd, id)
		if err == nil {
			fmt.Print(out)
		}
		return err
	}
	if cmd == "explain" {
		if len(rest) < 1 {
			return errors.New("expected a finding ID")
		}
		o.Explain = rest[0]
		rest = rest[1:]
	}
	if !slices.Contains([]string{"text", "json", "jsonl", "html", "diagnostics", "sarif"}, *format) {
		return fmt.Errorf("invalid format")
	}
	o.Diagnostics = *format == "diagnostics"
	o.Paths = rest
	r, err := engine.Scan(plan, o)
	if err != nil {
		return err
	}
	if *mask {
		redact(r)
	}
	enc := json.NewEncoder(os.Stdout)
	if o.Diagnostics {
		b := r.Breakdown()
		fmt.Fprintf(os.Stderr, "%d tests, %d unresolved, %d with no recognized checks, %d warnings, showing %d affected declarations\n", r.Run.Tests, r.Run.Unresolved, r.Run.Unrecognized, len(r.Run.Warnings), len(b.Affected))
		return enc.Encode(b)
	}
	fmt.Fprintf(os.Stderr, "%d files, %d tests, %d checks, %d unresolved tests, %d warnings, showing %d groups\n", r.Run.Files, r.Run.Tests, r.Run.Checks, r.Run.Unresolved, len(r.Run.Warnings), len(r.Groups))
	switch *format {
	case "json":
		return enc.Encode(r)
	case "html":
		return htmlReport(r)
	case "sarif":
		return sarif(r)
	case "jsonl":
		if err := enc.Encode(r.Run); err != nil {
			return err
		}
		for _, g := range r.Groups {
			for _, f := range g.Findings {
				if err := enc.Encode(map[string]any{"group_id": g.ID, "change": g.Change, "test": g.Test, "declaration": g.Declaration, "finding": f}); err != nil {
					return err
				}
			}
		}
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
			note := ""
			if f.Rule.Observation {
				note = " (observation)"
			}
			fmt.Fprintf(w, "  %s %s%s · %s\n    %s\n", f.Rule.ID, terminal(f.Rule.Title), note, terminal(strings.Join(strings.Fields(f.Evidence), " ")), f.ID)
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
