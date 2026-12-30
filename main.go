package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/core"
)

type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

const helpText = `usage: thinmint scan [options] [paths...]
       thinmint version
       thinmint help

Rules:
  T405  True constant (a check that cannot fail)
  T409  Check after expected error (Python only)
  T410  Check only runs on error
  T411  Discarded check

Scan options:
  --changed REV         compare files changed since Git revision REV
  --acknowledged PATH   YAML/JSON acknowledgements file (relative to --root)
  --exclude PATTERN     exclude paths matching PATTERN (relative to --root, supports **; repeatable)
  --disable RULE        disable rule ID (repeatable)
  --gate                exit 1 on new findings, 2 on unreadable/error
  --format FORMAT       output format: text, json, or github
  --workers N           parser workers (1-6, 0 for automatic)
  --root DIR            repository root (default ".")
`

func escapeGitHubData(s string) string {
	r := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	return r.Replace(s)
}

func escapeGitHubProp(s string) string {
	r := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
	return r.Replace(s)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, helpText)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "help", "--help", "-h":
		fmt.Print(helpText)
		return
	case "version", "--version", "-version":
		info, _ := debug.ReadBuildInfo()
		if err := writeVersion(os.Stdout, info); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(2)
		}
		return
	case "scan":
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		fmt.Fprint(os.Stderr, helpText)
		os.Exit(2)
	}

	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() {}
	changed := fs.String("changed", "", "compare changed files against a Git revision")
	acked := fs.String("acknowledged", "", "YAML/JSON acknowledgements file (rule, path, text) read from base on --changed")
	gate := fs.Bool("gate", false, "exit 1 on any new finding; exit 2 on any unreadable file or git error")
	format := fs.String("format", "text", "output format: text, json, or github")
	root := fs.String("root", ".", "repository root")
	workers := fs.Int("workers", 0, "parser workers (1-6, zero for automatic)")
	var excludes multiFlag
	var disables multiFlag
	fs.Var(&excludes, "exclude", "exclude paths matching pattern (relative to --root; repeatable)")
	fs.Var(&disables, "disable", "disable rule ID (repeatable)")
	if err := fs.Parse(os.Args[2:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Print(helpText)
			os.Exit(0)
		}
		os.Exit(2)
	}

	res, err := core.Run(core.Options{
		Root:         *root,
		Paths:        fs.Args(),
		Changed:      *changed,
		Acknowledged: *acked,
		Gate:         *gate,
		Workers:      *workers,
		Excludes:     excludes,
		Disabled:     disables,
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
	case "github":
		prefix := core.RepoPrefix(*root)
		ghPath := func(p string) string {
			if prefix != "" && !filepath.IsAbs(p) {
				return prefix + p
			}
			return p
		}
		for _, f := range res.Report.Findings {
			if f.Status == "old" || f.Status == "acknowledged" || f.Status == "allowed" {
				continue
			}
			msg := core.NormalizeText(f.CheckText)
			if f.Reason != "" {
				msg += ": " + f.Reason
			}
			fmt.Printf("::error file=%s,line=%d,col=%d,title=%s::%s\n",
				escapeGitHubProp(ghPath(f.Path)), f.Line, f.Column,
				escapeGitHubProp(f.RuleID+" "+f.Title),
				escapeGitHubData(msg))
		}
		for _, u := range res.Report.Unread {
			level := "warning"
			if u.NotJudged {
				level = "error"
			}
			fmt.Printf("::%s file=%s::%s\n", level, escapeGitHubProp(ghPath(u.Path)), escapeGitHubData(u.Reason))
		}
		writeTextReport(res.Report)
	case "text":
		writeTextReport(res.Report)
	default:
		fmt.Fprintf(os.Stderr, "error: unknown format %q\n", *format)
		os.Exit(2)
	}
	os.Exit(res.ExitCode)
}

func writeTextReport(rep core.Report) {
	for _, f := range rep.Findings {
		status := ""
		if f.Status != "" {
			status = " [" + f.Status + "]"
		}
		fmt.Printf("%s:%d:%d: %s%s %s\n", f.Path, f.Line, f.Column, f.RuleID, status, core.NormalizeText(f.CheckText))
		if f.Reason != "" {
			fmt.Printf("  %s\n", f.Reason)
		}
	}
	for _, u := range rep.Unread {
		fmt.Printf("%s: unread: %s\n", u.Path, u.Reason)
	}
	fmt.Printf("scanned=%d checks=%d findings=%d unread=%d\n",
		rep.FilesScanned, rep.ChecksRecognized, len(rep.Findings), len(rep.Unread))
}
