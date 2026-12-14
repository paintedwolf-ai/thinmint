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
  thin rules

Run in a Git checkout. Use --help after a command for options.
Confidence ranks evidence for a pattern. Review the contract before removing a check.`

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
		var ids []string
		for id := range analyze.Rules {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			r := analyze.Rules[id]
			fmt.Printf("%s  %s\n  %s\n", id, r.Title, r.Advice)
		}
		return nil
	case "scan", "explain", "clusters", "review":
	default:
		return fmt.Errorf("unknown command %q\n%s", cmd, usage)
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	format := fs.String("format", "text", "text, json, jsonl, sarif or html")
	confidence := fs.String("confidence", "medium", "minimum evidence level: high, medium or low")
	changed := fs.String("changed", "", "limit to tracked files changed from a Git revision")
	rules := fs.String("rules", "", "comma-separated rule IDs")
	limit := fs.Int("limit", 0, "maximum findings (0 for all)")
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
	paths := fs.Args()
	var target string
	if cmd == "explain" {
		if len(paths) != 2 {
			return fmt.Errorf("expected RULE path:line")
		}
		*rules = paths[0]
		target = strings.TrimPrefix(paths[1], "./")
		paths = nil
		*confidence = "low"
	}
	levels := map[string]int{"low": 1, "medium": 2, "high": 3}
	if levels[*confidence] == 0 || *limit < 0 {
		return fmt.Errorf("invalid confidence or limit")
	}
	if cmd == "review" && (model == "" || *limit == 0 || *limit > 50 || *format != "text") {
		return fmt.Errorf("review requires --model NAME, text format and --limit 1..50")
	}
	selected := map[string]bool{}
	if *rules != "" {
		for _, k := range strings.Split(*rules, ",") {
			if _, ok := analyze.Rules[k]; !ok {
				return fmt.Errorf("unknown rule %s", k)
			}
			selected[k] = true
		}
	}
	report, err := analyze.Scan(paths, *changed)
	if err != nil {
		return err
	}
	filtered := []analyze.Finding{}
	for _, f := range report.Findings {
		if len(selected) > 0 && !selected[f.Rule] || levels[f.Confidence] < levels[*confidence] {
			continue
		}
		if cmd == "clusters" && len(f.Related) == 0 {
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
	sort.SliceStable(filtered, func(i, j int) bool { return levels[filtered[i].Confidence] > levels[filtered[j].Confidence] })
	total := len(filtered)
	if *limit > 0 && total > *limit {
		filtered = filtered[:*limit]
	}
	report.Findings = filtered
	fmt.Fprintf(os.Stderr, "%d files considered, %d tests, %d checks, %d without recognized checks, %d skipped tests, %d file warnings, showing %d/%d findings\n", report.Files, report.Tests, report.Checks, report.Unrecognized, report.Skipped, len(report.Warnings), len(filtered), total)
	if *format == "text" && len(report.Warnings) > 0 {
		fmt.Fprintln(os.Stderr, report.Warnings[0], "(use --format json for all warnings)")
	}
	if cmd == "review" {
		return review(filtered, model, endpoint)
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
		for _, f := range filtered {
			fmt.Printf("%s:%d  %s  %s [%s]  %s\n  %s\n  %s\n", f.Path, f.Line, f.Rule, analyze.Rules[f.Rule].Title, f.Confidence, f.Test, f.Expression, f.Evidence)
			if target != "" {
				fmt.Printf("  Expanded: %s (%d recognized checks)\n", f.Observed, f.Checks)
				fmt.Printf("  Possible failure: %s\n  Review: %s\n", f.Counterexample, f.Recommendation)
			}
			for _, v := range f.Related {
				fmt.Println("    ↳", v)
			}
		}
	default:
		return fmt.Errorf("unknown format %s", *format)
	}
	return nil
}
