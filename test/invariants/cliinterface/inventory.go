package cliinterface

import (
	"fmt"
	"slices"
	"strings"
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
