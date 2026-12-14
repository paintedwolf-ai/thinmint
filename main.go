// Thin is a read-only, advisory test review tool.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thin/internal/analyze"
)

const usage = `thin scans tracked test files without executing them.

  thin scan [options] [paths...]
  thin clusters [options] [paths...]
  thin explain RULE path:line
  thin review --model MODEL [options] [paths...]
  thin rules [--json]

Run in a Git checkout. Use --help after a command for options.
The default report identifies thin checks and changes. Use --all to include observations.`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "thin:", err)
		os.Exit(2)
	}
}
func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(usage)
		return nil
	}
	cmd := args[0]
	args = args[1:]
	switch cmd {
	case "rules":
		if len(args) == 1 && args[0] == "--json" {
			_, err := os.Stdout.Write(analyze.Definitions())
			return err
		}
		if len(args) != 0 {
			return fmt.Errorf("usage: thin rules [--json]")
		}
		var ids []string
		for id := range analyze.Default.Rules {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			r := analyze.Default.Rules[id]
			fmt.Printf("%s  %s\n  %s\n", id, r.Title, r.Advice)
		}
		return nil
	case "scan", "explain", "clusters", "review":
	default:
		return fmt.Errorf("unknown command %q\n%s", cmd, usage)
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	patterns := fs.String("patterns", "", "use this JSON catalog instead of built-in patterns")
	format := fs.String("format", "text", "text, json, jsonl, sarif or html")
	minimum := fs.String("severity", "low", "minimum severity: high, medium or low")
	all := fs.Bool("all", false, "include observations and structural clusters")
	changed := fs.String("changed", "", "limit to tracked files changed from a Git revision")
	rules := fs.String("rules", "", "comma-separated rule IDs")
	limit := fs.Int("limit", 0, "maximum tests (0 for all)")
	var model, endpoint string
	if cmd == "review" {
		fs.StringVar(&model, "model", "", "model name on an OpenAI-compatible server")
		fs.StringVar(&endpoint, "endpoint", "http://127.0.0.1:11434/v1/chat/completions", "loopback chat completions URL")
		*limit = 5
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	catalog := analyze.Default
	if *patterns != "" {
		data, err := os.ReadFile(*patterns)
		if err != nil {
			return err
		}
		catalog, err = analyze.Compile(data)
		if err != nil {
			return err
		}
	}
	paths := fs.Args()
	var target string
	if cmd == "explain" {
		if len(paths) != 2 {
			return fmt.Errorf("expected RULE path:line")
		}
		*rules = paths[0]
		target = strings.TrimPrefix(paths[1], "./")
		paths = nil

	}
	if levels[*minimum] == 0 {
		return fmt.Errorf("invalid severity %q", *minimum)
	}
	if *limit < 0 {
		return fmt.Errorf("negative limit")
	}
	if cmd == "review" && (model == "" || *limit == 0 || *limit > 50 || *format != "text") {
		return fmt.Errorf("review requires --model NAME, text format and --limit 1..50")
	}
	selected := map[string]bool{}
	if *rules != "" {
		for _, k := range strings.Split(*rules, ",") {
			if _, ok := catalog.Rules[k]; !ok {
				return fmt.Errorf("unknown rule %s", k)
			}
			selected[k] = true
		}
	}
	report, err := catalog.Scan(paths, *changed)
	if err != nil {
		return err
	}
	filtered := []analyze.Finding{}
	for _, f := range report.Findings {
		if len(selected) > 0 && !selected[f.Rule] {
			continue
		}
		if !*all && len(selected) == 0 && cmd != "clusters" && (f.Verdict == "observation" || f.Verdict == "cluster") {
			continue
		}
		if cmd == "clusters" && f.Verdict != "cluster" {
			continue
		}
		if target != "" && f.Path+":"+strconv.Itoa(f.Line) != target {
			continue
		}
		filtered = append(filtered, f)
	}
	if target != "" && len(filtered) == 0 {
		return fmt.Errorf("no matching finding at %s", target)
	}
	items := queue(filtered)
	kept := items[:0]
	for _, item := range items {
		if levels[item.Severity] >= levels[*minimum] {
			kept = append(kept, item)
		}
	}
	items = kept
	total := len(items)
	if *limit > 0 && total > *limit {
		items = items[:*limit]
	}
	filtered = nil
	for _, t := range items {
		filtered = append(filtered, t.Evidence...)
	}
	report.Findings = append([]analyze.Finding{}, filtered...)
	report.Flagged = len(items)
	fmt.Fprintf(os.Stderr, "%d files, %d tests, %d checks, %d without recognized checks, %d skipped, %d file warnings, showing %d/%d flagged tests (%d matches)\n", report.Files, report.Tests, report.Checks, report.Unrecognized, report.Skipped, len(report.Warnings), len(items), total, len(filtered))
	if *format == "text" && len(report.Warnings) > 0 {
		fmt.Fprintln(os.Stderr, report.Warnings[0], "(use --format json for all warnings)")
	}
	if cmd == "review" {
		return review(filtered[:min(len(filtered), *limit)], model, endpoint)
	}
	switch *format {
	case "jsonl":
		return rows(filtered)
	case "json":
		return json.NewEncoder(os.Stdout).Encode(report)
	case "sarif":
		return sarif(report)
	case "html":
		return htmlReport(report)
	case "text":
		printQueue(items, target != "")
	default:
		return fmt.Errorf("unknown format %s", *format)
	}
	return nil
}
