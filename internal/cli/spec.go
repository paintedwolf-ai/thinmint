// Package cli declares the typed command, flag, and format table that builds
// the thinmint command line and exposes it to invariants.
package cli

import (
	"slices"
	"strings"
)

// FlagSpec describes one command-line flag.
type FlagSpec struct {
	Name    string
	Kind    string // "string", "int", "bool", "repeatable"
	Default string
	Usage   string
}

// CommandSpec describes one top-level thinmint subcommand.
type CommandSpec struct {
	Name        string
	Synopsis    string
	Subcommands []string
	Formats     []string
	Flags       []FlagSpec
}

// CommonFlags are the flags accepted by analysis and inspection commands.
var CommonFlags = []FlagSpec{
	{Name: "rules-file", Kind: "string", Usage: "YAML/JSON bundle path"},
	{Name: "frameworks-file", Kind: "string", Usage: "trusted YAML/JSON framework table path"},
	{Name: "acknowledged", Kind: "string", Usage: "explicit YAML/JSON acknowledgement file path"},
	{Name: "gate", Kind: "bool", Default: "false", Usage: "exit 1 for eligible cannot_fail findings from rules with gate: true (bundled rules are advisory)"},
	{Name: "format", Kind: "string", Default: "text", Usage: "text, json, sarif or markdown"},
	{Name: "entity", Kind: "string", Usage: "filter facts by entity kind"},
	{Name: "fact", Kind: "string", Usage: "filter facts by fact name"},
	{Name: "diff", Kind: "bool", Default: "false", Usage: "diff facts between two PATH::TEST declarations"},
	{Name: "by", Kind: "string", Default: "entity", Usage: "reference ordering (entity or question)"},
	{Name: "workers", Kind: "int", Default: "0", Usage: "parser workers (1–6, zero for automatic)"},
	{Name: "limit", Kind: "int", Default: "0", Usage: "maximum groups (zero for unlimited)"},
	{Name: "direct", Kind: "bool", Default: "false", Usage: "only added or edited declarations with --changed"},
	{Name: "changed", Kind: "string", Usage: "compare with a Git revision"},
	{Name: "severity", Kind: "string", Default: "low", Usage: "minimum priority (low, medium, high)"},
	{Name: "rule", Kind: "repeatable", Usage: "include a rule by ID (repeatable)"},
}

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
		Flags:    CommonFlags,
	},
	{
		Name:     "explain",
		Synopsis: "thinmint explain [options] (FINDING_ID | --rule ID PATH::TEST)",
		Formats:  ScanFormats,
		Flags:    CommonFlags,
	},
	{
		Name:     "facts",
		Synopsis: "thinmint facts [options] PATH::TEST",
		Formats:  []string{"text", "json"},
		Flags:    CommonFlags,
	},
	{
		Name:        "rules",
		Synopsis:    "thinmint rules [show ID | validate PATH | test [PATH] | schema | reference [--by question]]",
		Subcommands: []string{"show", "validate", "test", "schema", "reference"},
		Formats:     []string{"text", "json"},
		Flags:       CommonFlags,
	},
	{
		Name:        "predicates",
		Synopsis:    "thinmint predicates [show NAME]",
		Subcommands: []string{"show"},
		Flags:       CommonFlags,
	},
	{
		Name:     "frameworks",
		Synopsis: "thinmint frameworks",
		Flags:    CommonFlags,
	},
	{
		Name:     "languages",
		Synopsis: "thinmint languages [--format text|markdown]",
		Formats:  LanguageFormats,
		Flags:    CommonFlags,
	},
	{
		Name:     "version",
		Synopsis: "thinmint version",
	},
}

// Lookup returns the CommandSpec for name, if registered.
func Lookup(name string) (CommandSpec, bool) {
	for _, c := range Commands {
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

// FlagUsage returns the documented usage string for a flag in CommonFlags.
func FlagUsage(name string) string {
	for _, f := range CommonFlags {
		if f.Name == name {
			return f.Usage
		}
	}
	return ""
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
