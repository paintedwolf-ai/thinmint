package cliinterface

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// ExpectedCommands is the independent closed-set contract of top-level thinmint
// CLI commands, maintained outside internal/cli so adding or removing a command
// in both internal/cli/spec.go and thinmint --help cannot pass silently.
var ExpectedCommands = []string{
	"explain",
	"facts",
	"frameworks",
	"languages",
	"predicates",
	"rules",
	"scan",
	"version",
}

// ParseTopLevelHelpCommands parses top-level `thinmint --help` output and
// returns the sorted unique command names advertised on `thinmint <cmd> ...`
// usage lines.
func ParseTopLevelHelpCommands(helpText string) []string {
	seen := map[string]bool{}
	var out []string
	for _, rawLine := range strings.Split(helpText, "\n") {
		line := strings.TrimSpace(rawLine)
		if !strings.HasPrefix(line, "thinmint ") {
			continue
		}
		toks := strings.Fields(line)
		if len(toks) < 2 || !identTokenRe.MatchString(toks[1]) {
			continue
		}
		if !seen[toks[1]] {
			seen[toks[1]] = true
			out = append(out, toks[1])
		}
	}
	slices.Sort(out)
	return out
}

// CheckCommandSurfaceParity independently verifies the closed command set
// across the external contract (expected), internal/cli's Commands table
// (specCmds), and the built binary's top-level `thinmint --help` output
// (helpCmds), catching both simultaneous additions and simultaneous deletions.
func CheckCommandSurfaceParity(expected, specCmds, helpCmds []string) []string {
	var errs []string
	expSet := map[string]bool{}
	for _, c := range expected {
		expSet[c] = true
	}

	specSet := map[string]bool{}
	for _, c := range specCmds {
		specSet[c] = true
		if removedCommands[c] {
			errs = append(errs, fmt.Sprintf("removed command %q present in cli.Commands", c))
		} else if !expSet[c] {
			errs = append(errs, fmt.Sprintf("uncontracted command %q present in cli.Commands (not in ExpectedCommands)", c))
		}
	}
	for _, c := range expected {
		if !specSet[c] {
			errs = append(errs, fmt.Sprintf("contracted command %q missing from cli.Commands", c))
		}
	}

	helpSet := map[string]bool{}
	for _, c := range helpCmds {
		helpSet[c] = true
		if removedCommands[c] {
			errs = append(errs, fmt.Sprintf("removed command %q advertised in thinmint --help", c))
		} else if !expSet[c] {
			errs = append(errs, fmt.Sprintf("uncontracted command %q advertised in thinmint --help", c))
		}
	}
	for _, c := range expected {
		if !helpSet[c] {
			errs = append(errs, fmt.Sprintf("contracted command %q missing from thinmint --help", c))
		}
	}
	return errs
}

// CommandProbeExpectations carries command-specific structural anchors derived
// from the compiled catalog and built-in frameworks so swapped command handlers
// cannot pass by merely emitting non-empty text.
type CommandProbeExpectations struct {
	SamplePredicate   string
	SampleFramework   string
	LanguagesMarkdown string
	CatalogDigest     string
}

// ProbeApprovedCommands executes every approved top-level command (plus
// unknown-command and unknown-finding rejection controls) on the built binary
// against an inert git fixture, verifying command-specific structure and exit
// codes rather than prose wording.
func ProbeApprovedCommands(bin, fixtureDir string, want CommandProbeExpectations) []string {
	var errs []string
	runOut := func(args ...string) ([]byte, error) {
		cmd := exec.Command(bin, args...)
		cmd.Dir = fixtureDir
		return cmd.Output()
	}
	expectExit2 := func(args ...string) {
		cmd := exec.Command(bin, args...)
		cmd.Dir = fixtureDir
		err := cmd.Run()
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 2 {
			errs = append(errs, fmt.Sprintf("thinmint %s exit = %v, want exit 2", strings.Join(args, " "), err))
		}
	}

	// 0. Bare `thinmint` (no args) prints top-level usage listing all expected commands and exits 0.
	if raw, err := runOut(); err != nil {
		errs = append(errs, fmt.Sprintf("bare thinmint (no args) failed: %v", err))
	} else if got := ParseTopLevelHelpCommands(string(raw)); !slices.Equal(got, ExpectedCommands) {
		errs = append(errs, fmt.Sprintf("bare thinmint usage commands = %v, want %v", got, ExpectedCommands))
	}

	// 1. Default `scan` (no flags) exits 0 with non-empty output, and `scan --format json`
	// produces a valid thinmint.report/v1 JSON report with discovered tests & findings.
	if raw, err := runOut("scan"); err != nil || len(strings.TrimSpace(string(raw))) == 0 {
		errs = append(errs, fmt.Sprintf("default `thinmint scan` failed or returned empty output: %v", err))
	}
	var findingID string
	if raw, err := runOut("scan", "--format", "json"); err != nil {
		errs = append(errs, fmt.Sprintf("scan --format json failed: %v", err))
	} else {
		var rep engine.Report
		if err := json.Unmarshal(raw, &rep); err != nil {
			errs = append(errs, fmt.Sprintf("scan --format json invalid JSON: %v", err))
		} else if rep.Run.Schema != "thinmint.report/v1" || rep.Run.Tests < 1 {
			errs = append(errs, fmt.Sprintf("scan --format json unexpected report schema=%q tests=%d", rep.Run.Schema, rep.Run.Tests))
		} else {
			for _, g := range rep.Groups {
				if len(g.Findings) > 0 && g.Findings[0].ID != "" {
					findingID = g.Findings[0].ID
					break
				}
			}
			if findingID == "" {
				errs = append(errs, "scan --format json produced no finding ID for explain probe")
			}
		}
	}

	// 2. explain: resolves the exact findingID into a JSON report containing that ID,
	// and rejects an unknown finding ID with exit 2.
	if findingID != "" {
		if raw, err := runOut("explain", "--format", "json", findingID); err != nil {
			errs = append(errs, fmt.Sprintf("explain --format json %s failed: %v", findingID, err))
		} else {
			var rep engine.Report
			if err := json.Unmarshal(raw, &rep); err != nil {
				errs = append(errs, fmt.Sprintf("explain --format json invalid JSON: %v", err))
			} else {
				found := false
				for _, g := range rep.Groups {
					for _, f := range g.Findings {
						if f.ID == findingID {
							found = true
						}
					}
				}
				if !found {
					errs = append(errs, fmt.Sprintf("explain --format json %s did not return finding ID %s", findingID, findingID))
				}
			}
		}
	}
	expectExit2("explain", "--format", "json", "nonexistent-finding-id-0000")

	// 3. facts: emits structured JSON facts for a real declaration.
	if raw, err := runOut("facts", "--format", "json", "test_target.py::test_bare_comparison"); err != nil {
		errs = append(errs, fmt.Sprintf("facts --format json failed: %v", err))
	} else {
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			errs = append(errs, fmt.Sprintf("facts --format json invalid JSON: %v", err))
		} else if obj["test"] != "test_bare_comparison" {
			errs = append(errs, fmt.Sprintf("facts --format json test = %v, want test_bare_comparison", obj["test"]))
		}
	}

	// 4. rules: `rules schema` emits a valid JSON Schema document with required top-level structure.
	if raw, err := runOut("rules", "schema"); err != nil {
		errs = append(errs, fmt.Sprintf("rules schema failed: %v", err))
	} else {
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			errs = append(errs, fmt.Sprintf("rules schema invalid JSON: %v", err))
		} else {
			if s, ok := obj["$schema"].(string); !ok || strings.TrimSpace(s) == "" {
				errs = append(errs, "rules schema missing $schema string")
			}
			if obj["type"] != "object" {
				errs = append(errs, fmt.Sprintf("rules schema type = %v, want object", obj["type"]))
			}
			props, _ := obj["properties"].(map[string]any)
			for _, key := range []string{"schema", "rules", "predicates"} {
				if _, ok := props[key]; !ok {
					errs = append(errs, fmt.Sprintf("rules schema properties missing %q", key))
				}
			}
			defs, _ := obj["$defs"].(map[string]any)
			for _, key := range []string{"rule", "predicate", "selector", "expression"} {
				if _, ok := defs[key]; !ok {
					errs = append(errs, fmt.Sprintf("rules schema $defs missing %q", key))
				}
			}
		}
	}

	// 5. predicates: lists a real bundled predicate, supports `predicates show <name>`, and rejects invalid args.
	if raw, err := runOut("predicates"); err != nil {
		errs = append(errs, fmt.Sprintf("predicates failed: %v", err))
	} else if want.SamplePredicate != "" && !strings.Contains(string(raw), want.SamplePredicate) {
		errs = append(errs, fmt.Sprintf("predicates output did not list bundled predicate %q", want.SamplePredicate))
	}
	if want.SamplePredicate != "" {
		if raw, err := runOut("predicates", "show", want.SamplePredicate); err != nil || !strings.Contains(string(raw), want.SamplePredicate) {
			errs = append(errs, fmt.Sprintf("predicates show %s failed or omitted predicate name: %v", want.SamplePredicate, err))
		}
	}
	expectExit2("predicates", "nonexistent-arg")

	// 6. frameworks: lists a real built-in framework table and rejects extra args with exit 2.
	if raw, err := runOut("frameworks"); err != nil {
		errs = append(errs, fmt.Sprintf("frameworks failed: %v", err))
	} else if want.SampleFramework != "" && !strings.Contains(string(raw), want.SampleFramework) {
		errs = append(errs, fmt.Sprintf("frameworks output did not list built-in framework %q", want.SampleFramework))
	}
	expectExit2("frameworks", "extra-arg")

	// 7. languages: emits exact capability matrix markdown and rejects extra args with exit 2.
	if raw, err := runOut("languages", "--format", "markdown"); err != nil {
		errs = append(errs, fmt.Sprintf("languages --format markdown failed: %v", err))
	} else if want.LanguagesMarkdown != "" && strings.TrimSpace(string(raw)) != strings.TrimSpace(want.LanguagesMarkdown) {
		errs = append(errs, "languages --format markdown output does not match capability matrix")
	}
	expectExit2("languages", "extra-arg")

	// 8. version (without --help): emits structured key-value build facts including exact catalog digest.
	if raw, err := runOut("version"); err != nil {
		errs = append(errs, fmt.Sprintf("version failed: %v", err))
	} else {
		out := string(raw)
		if !strings.Contains(out, "module ") || !strings.Contains(out, "revision ") {
			errs = append(errs, fmt.Sprintf("version output missing module/revision keys: %q", out))
		}
		if want.CatalogDigest != "" && !strings.Contains(out, "catalog "+want.CatalogDigest) {
			errs = append(errs, fmt.Sprintf("version output missing catalog digest %q: %q", want.CatalogDigest, out))
		}
	}
	expectExit2("version", "extra-arg")

	// 9. Unknown top-level command exits 2.
	expectExit2("nonexistent-subcommand")

	return errs
}
