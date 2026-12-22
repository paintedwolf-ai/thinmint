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

// ProbeApprovedCommands executes every approved top-level command (plus an
// unknown-command rejection control) on the built binary against an inert
// git fixture, verifying structural output and exit codes rather than wording.
func ProbeApprovedCommands(bin, fixtureDir string) []string {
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

	// 2. explain: resolves a real finding ID into a valid JSON report.
	if findingID != "" {
		if raw, err := runOut("explain", "--format", "json", findingID); err != nil {
			errs = append(errs, fmt.Sprintf("explain --format json %s failed: %v", findingID, err))
		} else {
			var rep engine.Report
			if err := json.Unmarshal(raw, &rep); err != nil {
				errs = append(errs, fmt.Sprintf("explain --format json invalid JSON: %v", err))
			} else if len(rep.Groups) == 0 {
				errs = append(errs, fmt.Sprintf("explain --format json %s returned zero groups", findingID))
			}
		}
	}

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

	// 4. rules: `rules schema` emits a valid JSON schema document.
	if raw, err := runOut("rules", "schema"); err != nil {
		errs = append(errs, fmt.Sprintf("rules schema failed: %v", err))
	} else {
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil || len(obj) == 0 {
			errs = append(errs, fmt.Sprintf("rules schema did not emit a JSON object: %v", err))
		}
	}

	// 5. predicates: lists predicates and rejects invalid extra arguments with exit 2.
	if raw, err := runOut("predicates"); err != nil || len(strings.TrimSpace(string(raw))) == 0 {
		errs = append(errs, fmt.Sprintf("predicates failed or returned empty output: %v", err))
	}
	expectExit2("predicates", "nonexistent-arg")

	// 6. frameworks: describes framework tables and rejects extra arguments with exit 2.
	if raw, err := runOut("frameworks"); err != nil || len(strings.TrimSpace(string(raw))) == 0 {
		errs = append(errs, fmt.Sprintf("frameworks failed or returned empty output: %v", err))
	}
	expectExit2("frameworks", "extra-arg")

	// 7. languages: emits capability matrix and rejects extra arguments with exit 2.
	if raw, err := runOut("languages", "--format", "markdown"); err != nil || !strings.Contains(string(raw), "|") {
		errs = append(errs, fmt.Sprintf("languages --format markdown failed or omitted table: %v", err))
	}
	expectExit2("languages", "extra-arg")

	// 8. version (without --help): emits non-empty version/digest output and rejects extra args with exit 2.
	if raw, err := runOut("version"); err != nil || len(strings.TrimSpace(string(raw))) == 0 {
		errs = append(errs, fmt.Sprintf("version failed or returned empty output: %v", err))
	}
	expectExit2("version", "extra-arg")

	// 9. Unknown top-level command exits 2.
	expectExit2("nonexistent-subcommand")

	return errs
}
