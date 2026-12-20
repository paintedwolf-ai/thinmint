// Command parity compares two thinmint JSON reports by stable finding identity.
// It is a development aid and not a thinmint CLI subcommand.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/parity"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

type jsonOutput struct {
	Repository string       `json:"repository,omitempty"`
	Sample     int          `json:"sample,omitempty"`
	Empty      bool         `json:"empty"`
	Diff       parity.Diff  `json:"diff"`
	Sampled    *sampledDiff `json:"sampled,omitempty"`
}

type sampledDiff struct {
	Added []parity.Entry `json:"added,omitempty"`
	Lost  []parity.Entry `json:"lost,omitempty"`
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("parity", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "text", "output format: text or json")
	sample := fs.Int("sample", 1, "emit every N-th added/lost finding per (rule, surface) bucket")
	repo := fs.String("repo", "", "optional repository label for output")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: go run ./internal/parity/cmd/parity [--format text|json] [--sample N] [--repo NAME] <before.json> <after.json>")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *format != "text" && *format != "json" {
		fmt.Fprintf(stderr, "parity: invalid format %q (want text or json)\n", *format)
		return 2
	}
	if *sample < 1 {
		fmt.Fprintf(stderr, "parity: --sample must be >= 1\n")
		return 2
	}
	rest := fs.Args()
	if len(rest) != 2 {
		fs.Usage()
		return 2
	}

	before, err := parity.LoadReport(rest[0])
	if err != nil {
		fmt.Fprintf(stderr, "parity: load baseline: %v\n", err)
		return 2
	}
	after, err := parity.LoadReport(rest[1])
	if err != nil {
		fmt.Fprintf(stderr, "parity: load candidate: %v\n", err)
		return 2
	}
	diff, err := parity.Compare(before, after)
	if err != nil {
		fmt.Fprintf(stderr, "parity: compare: %v\n", err)
		return 2
	}

	switch *format {
	case "json":
		out := jsonOutput{
			Repository: *repo,
			Sample:     *sample,
			Empty:      diff.Empty(),
			Diff:       diff,
		}
		if *sample > 1 {
			out.Sampled = &sampledDiff{
				Added: parity.SampleEveryN(diff.Added, *sample),
				Lost:  parity.SampleEveryN(diff.Lost, *sample),
			}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			fmt.Fprintf(stderr, "parity: encode json: %v\n", err)
			return 2
		}
	case "text":
		writeText(stdout, *repo, *sample, diff)
	}

	if diff.Incomplete {
		return 2
	}
	if !diff.Empty() {
		return 1
	}
	return 0
}

func writeText(w io.Writer, repo string, sample int, d parity.Diff) {
	if repo != "" {
		fmt.Fprintf(w, "repository: %s\n", repo)
	}
	fmt.Fprintf(w, "baseline:  version=%s catalog=%s source=%s files=%d tests=%d unresolved=%d truncated=%d\n",
		orDash(d.BaseVersion), orDash(d.BaseCatalog), orDash(d.BaseSource),
		d.FilesBefore, d.TestsBefore, d.UnresolvedBefore, d.TruncatedBefore)
	fmt.Fprintf(w, "candidate: version=%s catalog=%s source=%s files=%d tests=%d unresolved=%d truncated=%d\n",
		orDash(d.CandVersion), orDash(d.CandCatalog), orDash(d.CandSource),
		d.FilesAfter, d.TestsAfter, d.UnresolvedAfter, d.TruncatedAfter)

	if d.Incomplete {
		fmt.Fprintln(w, "status: INCOMPLETE SCAN (cannot claim parity or clean losses)")
		for _, reason := range d.IncompleteReasons {
			fmt.Fprintf(w, "  incomplete: %s\n", reason)
		}
	} else if d.Empty() {
		fmt.Fprintln(w, "status: PARITY (empty diff)")
		return
	} else {
		fmt.Fprintln(w, "status: DIFF")
	}

	if d.FilesDelta != 0 || d.TestsDelta != 0 || d.UnresolvedDelta != 0 {
		fmt.Fprintf(w, "deltas: files=%+d tests=%+d unresolved=%+d\n", d.FilesDelta, d.TestsDelta, d.UnresolvedDelta)
	}

	added := parity.SampleEveryN(d.Added, sample)
	lost := parity.SampleEveryN(d.Lost, sample)
	fmt.Fprintf(w, "findings: added=%d lost=%d changed=%d", len(d.Added), len(d.Lost), len(d.Changed))
	if sample > 1 {
		fmt.Fprintf(w, " (showing every %d-th per rule/surface: added=%d lost=%d)", sample, len(added), len(lost))
	}
	fmt.Fprintln(w)

	for _, e := range added {
		fmt.Fprintf(w, "  + %s [%s] %s::%s (%s) id=%s\n", e.RuleID, e.Surface, e.Path, e.Test, e.Severity, e.ID)
	}
	for _, e := range lost {
		fmt.Fprintf(w, "  - %s [%s] %s::%s (%s) id=%s\n", e.RuleID, e.Surface, e.Path, e.Test, e.Severity, e.ID)
	}
	for _, c := range d.Changed {
		fmt.Fprintf(w, "  ~ %s [%s] %s::%s id=%s (severity %s->%s, witness %q->%q)\n",
			c.RuleID, c.Surface, c.After.Path, c.After.Test, c.ID,
			c.Before.Severity, c.After.Severity, c.Before.Witness, c.After.Witness)
	}
	if len(d.BecameUnresolved) > 0 {
		fmt.Fprintf(w, "became_unresolved (%d): %s\n", len(d.BecameUnresolved), strings.Join(d.BecameUnresolved, ", "))
	}
	if len(d.BecameResolved) > 0 {
		fmt.Fprintf(w, "became_resolved (%d): %s\n", len(d.BecameResolved), strings.Join(d.BecameResolved, ", "))
	}
	if len(d.WarningsAdded) > 0 {
		fmt.Fprintf(w, "warnings_added (%d): %s\n", len(d.WarningsAdded), strings.Join(d.WarningsAdded, "; "))
	}
	if len(d.ParseLossAdded) > 0 {
		fmt.Fprintf(w, "parse_loss_added (%d): %s\n", len(d.ParseLossAdded), strings.Join(d.ParseLossAdded, ", "))
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
