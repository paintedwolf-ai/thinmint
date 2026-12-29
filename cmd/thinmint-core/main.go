package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/paintedwolf-ai/thinmint/internal/core"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "scan" {
		fmt.Fprintln(os.Stderr, "usage: thinmint-core scan [--changed REV] [--acknowledged PATH] [--gate] [--format text|json] [paths...]")
		os.Exit(2)
	}
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	changed := fs.String("changed", "", "compare changed files against a Git revision")
	acked := fs.String("acknowledged", "", "YAML/JSON acknowledgements file (rule, path, text)")
	gate := fs.Bool("gate", false, "exit 1 on any new finding; exit 2 on any unreadable changed file")
	format := fs.String("format", "text", "output format: text or json")
	root := fs.String("root", ".", "repository root")
	workers := fs.Int("workers", 0, "parser workers (1-6, zero for automatic)")
	if err := fs.Parse(os.Args[2:]); err != nil {
		os.Exit(2)
	}

	plan, err := core.DefaultPlan()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(2)
	}
	res, err := core.Run(plan, core.Options{
		Root:         *root,
		Paths:        fs.Args(),
		Changed:      *changed,
		Acknowledged: *acked,
		Gate:         *gate,
		Workers:      *workers,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(2)
	}

	switch *format {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res.Report); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(2)
		}
	case "text":
		for _, f := range res.Report.Findings {
			status := ""
			if f.Status != "" {
				status = " [" + f.Status + "]"
			}
			fmt.Printf("%s:%d:%d: %s%s %s\n", f.Path, f.Line, f.Column, f.RuleID, status, core.NormalizeText(f.CheckText))
		}
		for _, u := range res.Report.Unread {
			fmt.Printf("%s: unread: %s\n", u.Path, u.Reason)
		}
		fmt.Printf("scanned=%d checks=%d findings=%d unread=%d\n",
			res.Report.FilesScanned, res.Report.ChecksRecognized, len(res.Report.Findings), len(res.Report.Unread))
	default:
		fmt.Fprintf(os.Stderr, "error: unknown format %q\n", *format)
		os.Exit(2)
	}
	os.Exit(res.ExitCode)
}
