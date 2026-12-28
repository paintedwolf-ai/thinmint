// Package cli declares the typed command, flag, and format table that builds
// the thinmint command line and exposes it to invariants.
package cli

import (
	"slices"
	"strings"
)

// FlagSpec describes one command-line flag.
type FlagSpec struct {
	Name  string
	Usage string
}

// CommandSpec describes one top-level thinmint subcommand.
type CommandSpec struct {
	Name     string
	Synopsis string
	Formats  []string
	Flags    []FlagSpec
}

var (
	rulesFile      = FlagSpec{Name: "rules-file", Usage: "YAML/JSON bundle path"}
	frameworksFile = FlagSpec{Name: "frameworks-file", Usage: "trusted YAML/JSON framework table path"}
	acknowledged   = FlagSpec{Name: "acknowledged", Usage: "explicit YAML/JSON acknowledgement file path"}
	gate           = FlagSpec{Name: "gate", Usage: "exit 1 for eligible cannot_fail findings from rules with gate: true (bundled rules are advisory)"}
	format         = FlagSpec{Name: "format", Usage: "text, json, sarif or markdown"}
	entity         = FlagSpec{Name: "entity", Usage: "filter facts by entity kind"}
	fact           = FlagSpec{Name: "fact", Usage: "filter facts by fact name"}
	diff           = FlagSpec{Name: "diff", Usage: "diff facts between two PATH::TEST declarations"}
	by             = FlagSpec{Name: "by", Usage: "reference ordering (entity or question)"}
	workers        = FlagSpec{Name: "workers", Usage: "parser workers (1–6, zero for automatic)"}
	limit          = FlagSpec{Name: "limit", Usage: "maximum groups (zero for unlimited)"}
	direct         = FlagSpec{Name: "direct", Usage: "only added or edited declarations with --changed"}
	changed        = FlagSpec{Name: "changed", Usage: "compare with a Git revision"}
	severity       = FlagSpec{Name: "severity", Usage: "minimum priority (low, medium, high)"}
	rule           = FlagSpec{Name: "rule", Usage: "include a rule by ID (repeatable)"}

	findingFlags = []FlagSpec{rulesFile, frameworksFile, acknowledged, gate, format, workers, limit, direct, changed, severity}
	scanFlags    = append(findingFlags, rule)
	textJSON     = FlagSpec{Name: "format", Usage: "text or json"}
)

// ScanFormats are the output formats supported by scan and explain.
var ScanFormats = []string{"text", "json", "sarif", "markdown"}

// LanguageFormats are the output formats supported by languages.
var LanguageFormats = []string{"text", "markdown"}

// Commands is the single typed table of every thinmint CLI command.
var Commands = []CommandSpec{
	{
		Name:     "scan",
		Synopsis: "thinmint scan [options] [paths...]",
		Formats:  ScanFormats,
		Flags:    scanFlags,
	},
	{
		Name:     "explain",
		Synopsis: "thinmint explain [options] (FINDING_ID [paths...] | --rule ID PATH::TEST)",
		Formats:  ScanFormats,
		Flags:    scanFlags,
	},
	{
		Name:     "facts",
		Synopsis: "thinmint facts [options] PATH::TEST",
		Formats:  []string{"text", "json"},
		Flags:    []FlagSpec{frameworksFile, textJSON, entity, fact, diff, workers},
	},
	{
		Name:     "rules",
		Synopsis: "thinmint rules [show ID | validate PATH | test [PATH] | schema | reference [--by question]]",
		Formats:  []string{"text", "json"},
		Flags:    []FlagSpec{rulesFile, frameworksFile, textJSON, rule, by},
	},
	{
		Name:     "predicates",
		Synopsis: "thinmint predicates [show NAME]",
		Flags:    []FlagSpec{rulesFile},
	},
	{
		Name:     "frameworks",
		Synopsis: "thinmint frameworks",
		Flags:    []FlagSpec{frameworksFile},
	},
	{
		Name:     "languages",
		Synopsis: "thinmint languages [--format text|markdown]",
		Formats:  LanguageFormats,
		Flags:    []FlagSpec{frameworksFile, {Name: "format", Usage: "text or markdown"}},
	},
	{
		Name:     "version",
		Synopsis: "thinmint version",
	},
}

// Lookup returns the first command in cmds whose name matches.
func Lookup(cmds []CommandSpec, name string) (CommandSpec, bool) {
	for _, c := range cmds {
		if c.Name == name {
			return c, true
		}
	}
	return CommandSpec{}, false
}

// SupportsFormat reports whether cmd allows format.
func (c CommandSpec) SupportsFormat(format string) bool {
	return slices.Contains(c.Formats, format)
}

// Options narrows the command's flags once its target is known.
func (c CommandSpec) Options(args []string) []FlagSpec {
	switch c.Name {
	case "rules":
		if len(args) > 0 {
			switch args[0] {
			case "test":
				return []FlagSpec{rulesFile, frameworksFile, textJSON, rule}
			case "reference":
				return []FlagSpec{frameworksFile, rule, by}
			case "schema", "validate":
				return nil
			}
		}
		return []FlagSpec{rulesFile}
	case "explain":
		if len(args) > 0 && strings.Contains(args[0], "::") {
			return []FlagSpec{rulesFile, frameworksFile, textJSON, workers, rule}
		}
		return findingFlags
	}
	return c.Flags
}

// Usage renders the top-level CLI help text from Commands.
func Usage() string {
	var b strings.Builder
	b.WriteString("thinmint · No relation to the cookie\n\n")
	b.WriteString("Review test behavior without running project code. In Git, scan tracked working files including staged additions.\n\n")
	for _, c := range Commands {
		b.WriteString(c.Synopsis)
		b.WriteByte('\n')
	}
	b.WriteString("\nUse --rules-file PATH with a file or directory of YAML and JSON modules.\n")
	b.WriteString("Use --frameworks-file PATH to add framework convention tables.\n")
	b.WriteString("Run thinmint scan --help for options.")
	return b.String()
}
