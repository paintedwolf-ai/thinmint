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
	Repository     string       `json:"repository,omitempty"`
	Sample         int          `json:"sample,omitempty"`
	Status         string       `json:"status"`
	Empty          bool         `json:"empty"`
	CompleteParity bool         `json:"complete_parity"`
	PartialParity  bool         `json:"partial_parity"`
	Diff           parity.Diff  `json:"diff"`
	Sampled        *sampledDiff `json:"sampled,omitempty"`
}

type sampledDiff struct {
	Added   []parity.Entry        `json:"added,omitempty"`
	Lost    []parity.Entry        `json:"lost,omitempty"`
	Changed []parity.ChangedEntry `json:"changed,omitempty"`
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("parity", flag.ContinueOnError)
	fs.SetOutput(stderr)
	format := fs.String("format", "text", "output format: text or json")
	sample := fs.Int("sample", 1, "emit every N-th added/lost/changed finding per (rule, surface) bucket")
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
			Repository:     *repo,
			Sample:         *sample,
			Status:         diff.Status(),
			Empty:          diff.Empty(),
			CompleteParity: diff.CompleteParity(),
			PartialParity:  diff.PartialParity(),
			Diff:           diff,
		}
		if *sample > 1 {
			out.Sampled = &sampledDiff{
				Added:   parity.SampleEveryN(diff.Added, *sample),
				Lost:    parity.SampleEveryN(diff.Lost, *sample),
				Changed: parity.SampleChangedEveryN(diff.Changed, *sample),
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
	fmt.Fprintf(w, "baseline:  version=%s catalog=%s pack=%s frameworks=%s source=%s files=%d tests=%d unresolved=%d truncated=%d\n",
		orDash(d.BaseVersion), orDash(d.BaseCatalog), orDash(d.BasePack), orDash(d.BaseFrameworks), orDash(d.BaseSource),
		d.FilesBefore, d.TestsBefore, d.UnresolvedBefore, d.TruncatedBefore)
	fmt.Fprintf(w, "candidate: version=%s catalog=%s pack=%s frameworks=%s source=%s files=%d tests=%d unresolved=%d truncated=%d\n",
		orDash(d.CandVersion), orDash(d.CandCatalog), orDash(d.CandPack), orDash(d.CandFrameworks), orDash(d.CandSource),
		d.FilesAfter, d.TestsAfter, d.UnresolvedAfter, d.TruncatedAfter)

	switch d.Status() {
	case "incomplete":
		fmt.Fprintln(w, "status: INCOMPLETE SCAN (cannot claim parity or clean losses)")
		for _, reason := range d.IncompleteReasons {
			fmt.Fprintf(w, "  incomplete: %s\n", reason)
		}
	case "complete_parity":
		fmt.Fprintln(w, "status: COMPLETE PARITY (empty diff, no scan limitations)")
		return
	case "partial_parity":
		fmt.Fprintln(w, "status: PARTIAL PARITY (observed data agrees within the limitations below)")
		for _, lim := range d.ObservedLimitations {
			fmt.Fprintf(w, "  limitation: %s\n", lim)
		}
		return
	default:
		fmt.Fprintln(w, "status: DIFF")
	}

	for _, lim := range d.ObservedLimitations {
		fmt.Fprintf(w, "  limitation: %s\n", lim)
	}

	if d.FilesDelta != 0 || d.SupportDelta != 0 || d.TestsDelta != 0 || d.ChecksDelta != 0 ||
		d.SkippedDelta != 0 || d.UnrecognizedDelta != 0 || d.UnresolvedDelta != 0 ||
		d.UnknownDelta != 0 || d.TruncatedDelta != 0 || d.OmittedGroupsDelta != 0 ||
		d.AcknowledgedDelta != 0 || d.AcknowledgedCertainDelta != 0 ||
		d.StaleAcknowledgementsDelta != 0 {
		fmt.Fprintf(w, "deltas: files=%+d support=%+d tests=%+d checks=%+d skipped=%+d unrecognized=%+d unresolved=%+d unknown=%+d truncated=%+d omitted_groups=%+d acknowledged=%+d stale_acknowledgements=%+d\n",
			d.FilesDelta, d.SupportDelta, d.TestsDelta, d.ChecksDelta, d.SkippedDelta, d.UnrecognizedDelta,
			d.UnresolvedDelta, d.UnknownDelta, d.TruncatedDelta, d.OmittedGroupsDelta,
			d.AcknowledgedDelta, d.StaleAcknowledgementsDelta)
	}
	if len(d.BeforeFilterChanged) > 0 {
		fmt.Fprintf(w, "before_filter_changed: %s\n", strings.Join(d.BeforeFilterChanged, ", "))
	}
	if len(d.AcknowledgedAdded) > 0 {
		fmt.Fprintf(w, "acknowledged_added: %s\n", strings.Join(d.AcknowledgedAdded, ", "))
	}
	if len(d.AcknowledgedRemoved) > 0 {
		fmt.Fprintf(w, "acknowledged_removed: %s\n", strings.Join(d.AcknowledgedRemoved, ", "))
	}
	if len(d.LanguagesChanged) > 0 {
		fmt.Fprintf(w, "languages_changed: %s\n", strings.Join(d.LanguagesChanged, ", "))
	}
	if len(d.UnknownExtentsChanged) > 0 {
		fmt.Fprintf(w, "unknown_extents_changed: %s\n", strings.Join(d.UnknownExtentsChanged, ", "))
	}
	if len(d.UnknownCausesChanged) > 0 {
		fmt.Fprintf(w, "unknown_causes_changed: %s\n", strings.Join(d.UnknownCausesChanged, ", "))
	}

	added := parity.SampleEveryN(d.Added, sample)
	lost := parity.SampleEveryN(d.Lost, sample)
	changed := parity.SampleChangedEveryN(d.Changed, sample)
	fmt.Fprintf(w, "findings: added=%d lost=%d changed=%d", len(d.Added), len(d.Lost), len(d.Changed))
	if sample > 1 {
		fmt.Fprintf(w, " (showing every %d-th per rule/surface: added=%d lost=%d changed=%d)",
			sample, len(added), len(lost), len(changed))
	}
	fmt.Fprintln(w)

	for _, e := range added {
		fmt.Fprintf(w, "  + %s [%s] %s::%s (%s) id=%s\n", e.RuleID, e.Surface, e.Path, e.Test, e.Severity, e.ID)
	}
	for _, e := range lost {
		fmt.Fprintf(w, "  - %s [%s] %s::%s (%s) id=%s\n", e.RuleID, e.Surface, e.Path, e.Test, e.Severity, e.ID)
	}
	for _, c := range changed {
		fmt.Fprintf(w, "  ~ %s [%s] %s::%s id=%s (severity %s->%s, witness_type %q->%q, witness %q->%q, assumptions %q->%q, assumed %t->%t, scope %q->%q, base_unknown %t->%t)\n",
			c.RuleID, c.Surface, c.After.Path, c.After.Test, c.ID,
			c.Before.Severity, c.After.Severity,
			c.Before.WitnessType, c.After.WitnessType,
			c.Before.Witness, c.After.Witness,
			c.Before.Assumptions, c.After.Assumptions,
			c.Before.Assumed, c.After.Assumed,
			c.Before.ReplayScope, c.After.ReplayScope,
			c.Before.BaseUnknown, c.After.BaseUnknown)
	}
	if !d.ResolutionKnown {
		fmt.Fprintln(w, "resolution: UNKNOWN (diagnostics missing on baseline or candidate)")
	} else {
		if len(d.BecameUnresolved) > 0 {
			fmt.Fprintf(w, "became_unresolved (%d): %s\n", len(d.BecameUnresolved), strings.Join(d.BecameUnresolved, ", "))
		}
		if len(d.BecameResolved) > 0 {
			fmt.Fprintf(w, "became_resolved (%d): %s\n", len(d.BecameResolved), strings.Join(d.BecameResolved, ", "))
		}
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
