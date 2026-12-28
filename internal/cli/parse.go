package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
)

// ErrUsage signals that the caller should display top-level CLI usage.
var ErrUsage = errors.New(Usage())

// ParsedOptions holds the typed option values parsed from a CLI invocation.
type ParsedOptions struct {
	RulesFile      string
	FrameworksFile string
	Acknowledged   string
	Gate           bool
	Format         string
	Entity         string
	Fact           string
	Diff           bool
	By             string
	Workers        int
	Limit          int
	Direct         bool
	Changed        string
	Severity       string
	Rules          []string
}

// Parsed is the pure, side-effect-free result of Stage-1 CLI argument parsing.
type Parsed struct {
	Command        string
	Spec           CommandSpec
	TopLevelHelp   bool
	HelpFlagSet    *flag.FlagSet
	Rest           []string
	Options        ParsedOptions
	Visited        []string
	SubcommandName string
}

// commandFlags builds a FlagSet containing only the options declared for a command or subcommand.
func commandFlags(name string, bindings *flag.FlagSet, options []FlagSpec) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	for _, option := range options {
		binding := bindings.Lookup(option.Name)
		if binding == nil {
			continue
		}
		fs.Var(binding.Value, option.Name, option.Usage)
		fs.Lookup(option.Name).DefValue = binding.DefValue
	}
	// Parse errors may contain raw command-line input. Only the explicit
	// help path can print trusted defaults directly.
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	return fs
}

func bindFlags(cmd string, opts *ParsedOptions) *flag.FlagSet {
	bindings := flag.NewFlagSet(cmd, flag.ContinueOnError)
	bindings.StringVar(&opts.RulesFile, "rules-file", "", "")
	bindings.StringVar(&opts.FrameworksFile, "frameworks-file", "", "")
	bindings.StringVar(&opts.Acknowledged, "acknowledged", "", "")
	bindings.BoolVar(&opts.Gate, "gate", false, "")
	bindings.StringVar(&opts.Format, "format", "text", "")
	bindings.StringVar(&opts.Entity, "entity", "", "")
	bindings.StringVar(&opts.Fact, "fact", "", "")
	bindings.BoolVar(&opts.Diff, "diff", false, "")
	bindings.StringVar(&opts.By, "by", "entity", "")
	bindings.IntVar(&opts.Workers, "workers", 0, "")
	bindings.IntVar(&opts.Limit, "limit", 0, "")
	bindings.BoolVar(&opts.Direct, "direct", false, "")
	bindings.StringVar(&opts.Changed, "changed", "", "")
	bindings.StringVar(&opts.Severity, "severity", "low", "")
	bindings.Func("rule", "", func(id string) error {
		opts.Rules = append(opts.Rules, id)
		return nil
	})
	return bindings
}

// Parse performs pure Stage-1 CLI argument preparation against Commands.
func Parse(args []string) (Parsed, error) {
	return ParseWith(Commands, args)
}

// ParseWith performs pure Stage-1 CLI argument preparation against an explicit command table.
// It performs no I/O, filesystem reads, or engine calls.
func ParseWith(cmds []CommandSpec, args []string) (Parsed, error) {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" || args[0] == "-h" {
		return Parsed{TopLevelHelp: true}, nil
	}
	cmd := args[0]
	var spec CommandSpec
	var ok bool
	for _, c := range cmds {
		if c.Name == cmd {
			spec, ok = c, true
			break
		}
	}
	if !ok {
		return Parsed{}, ErrUsage
	}
	if cmd == "version" {
		if len(args) > 1 {
			return Parsed{}, errors.New("version takes no arguments")
		}
		return Parsed{Command: cmd, Spec: spec}, nil
	}
	var opts ParsedOptions
	bindings := bindFlags(cmd, &opts)
	fs := commandFlags(cmd, bindings, spec.Flags)
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return Parsed{Command: cmd, Spec: spec, HelpFlagSet: fs, Options: opts}, nil
		}
		return Parsed{}, err
	}
	rest := fs.Args()
	allowed := spec.Options(rest)
	var rejected error
	var visited []string
	fs.Visit(func(f *flag.Flag) {
		visited = append(visited, f.Name)
		if (f.Name == "entity" || f.Name == "fact") && f.Value.String() == "" {
			rejected = fmt.Errorf("--%s requires a nonempty filter", f.Name)
		} else if !slices.ContainsFunc(allowed, func(option FlagSpec) bool { return option.Name == f.Name }) {
			rejected = fmt.Errorf("--%s does not apply to this %s request", f.Name, cmd)
		}
	})
	if rejected != nil {
		return Parsed{}, rejected
	}
	var subName string
	if cmd == "rules" && len(rest) > 0 && (rest[0] == "test" || rest[0] == "reference") {
		subName = rest[0]
		sub := commandFlags("rules "+subName, bindings, allowed)
		if err := sub.Parse(rest[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return Parsed{Command: cmd, Spec: spec, HelpFlagSet: sub, Options: opts, SubcommandName: subName}, nil
			}
			return Parsed{Command: cmd, Spec: spec, SubcommandName: subName}, err
		}
		sub.Visit(func(f *flag.Flag) {
			visited = append(visited, f.Name)
		})
		rest = append([]string{subName}, sub.Args()...)
	}
	if len(spec.Formats) > 0 && !spec.SupportsFormat(opts.Format) {
		return Parsed{}, fmt.Errorf("invalid format %q", opts.Format)
	}
	if cmd == "explain" && len(rest) > 0 && strings.Contains(rest[0], "::") {
		if len(opts.Rules) != 1 || len(rest) != 1 {
			return Parsed{}, errors.New("explain requires one --rule and one PATH::TEST")
		}
		if opts.Format != "text" && opts.Format != "json" {
			return Parsed{}, fmt.Errorf("invalid format %q for explain --rule", opts.Format)
		}
	}
	return Parsed{
		Command:        cmd,
		Spec:           spec,
		Rest:           rest,
		Options:        opts,
		Visited:        visited,
		SubcommandName: subName,
	}, nil
}

// ValidateFrameworksArgs validates positional arguments for `thinmint frameworks`.
func ValidateFrameworksArgs(rest []string) error {
	if len(rest) > 0 {
		return ErrUsage
	}
	return nil
}

// ValidateLanguagesArgs validates positional arguments for `thinmint languages`.
func ValidateLanguagesArgs(rest []string) error {
	if len(rest) > 0 {
		return ErrUsage
	}
	return nil
}

// ValidateFactsArgs validates positional argument count for `thinmint facts`.
func ValidateFactsArgs(diff bool, rest []string) error {
	if diff {
		if len(rest) != 2 {
			return errors.New("facts --diff requires two PATH::TEST arguments")
		}
		return nil
	}
	if len(rest) != 1 {
		return errors.New("facts requires one PATH::TEST argument")
	}
	return nil
}

// ValidateRulesReferenceArgs validates `thinmint rules reference` arguments and `--by` ordering.
func ValidateRulesReferenceArgs(by string, rest []string) error {
	if len(rest) > 1 {
		return ErrUsage
	}
	if by != "entity" && by != "question" {
		return fmt.Errorf("invalid --by value %q (expected entity or question)", by)
	}
	return nil
}

// ValidateRulesTestArgs validates `thinmint rules test` arguments and returns the effective bundle path.
func ValidateRulesTestArgs(rulesFile string, rest []string) (string, error) {
	testPath := rulesFile
	subRest := rest[1:]
	if len(subRest) == 1 {
		if testPath != "" {
			return "", errors.New("specify one rule bundle path")
		}
		testPath = subRest[0]
	} else if len(subRest) > 1 {
		return "", errors.New("rules test takes at most one path")
	}
	return testPath, nil
}

// ValidateRulesValidateArgs validates `thinmint rules validate PATH` (a single literal path).
// Non-rules commands never enter the rules validation branch.
// Returns (path, isValidate, err). Extra tails do not match validate and fall through to describe.
func ValidateRulesValidateArgs(cmd, rulesFile string, rest []string) (string, bool, error) {
	if cmd != "rules" || len(rest) != 2 || rest[0] != "validate" {
		return rulesFile, false, nil
	}
	if rulesFile != "" || rest[1] == "" {
		return "", true, errors.New("specify one validation path")
	}
	return rest[1], true, nil
}

// ValidateDescribeArgs validates `thinmint rules [show ID]` and `thinmint predicates [show NAME]`.
func ValidateDescribeArgs(rest []string) (string, error) {
	if len(rest) == 2 && rest[0] == "show" {
		return rest[1], nil
	}
	if len(rest) > 0 {
		return "", ErrUsage
	}
	return "", nil
}

// ValidateExplainArgs validates that `thinmint explain` received a finding ID or declaration target.
func ValidateExplainArgs(rest []string) error {
	if len(rest) < 1 {
		return errors.New("expected a finding ID or PATH::TEST with --rule")
	}
	return nil
}

// ValidateTarget runs the pure Stage-2 target/arity checks for a parsed invocation.
func ValidateTarget(p Parsed) error {
	if p.TopLevelHelp || p.HelpFlagSet != nil || p.Command == "version" || p.Command == "scan" {
		return nil
	}
	switch p.Command {
	case "frameworks":
		return ValidateFrameworksArgs(p.Rest)
	case "languages":
		return ValidateLanguagesArgs(p.Rest)
	case "facts":
		return ValidateFactsArgs(p.Options.Diff, p.Rest)
	case "rules":
		if len(p.Rest) == 1 && p.Rest[0] == "schema" {
			return nil
		}
		if len(p.Rest) >= 1 && p.Rest[0] == "reference" {
			return ValidateRulesReferenceArgs(p.Options.By, p.Rest)
		}
		if len(p.Rest) >= 1 && p.Rest[0] == "test" {
			_, err := ValidateRulesTestArgs(p.Options.RulesFile, p.Rest)
			return err
		}
		if _, ok, err := ValidateRulesValidateArgs(p.Command, p.Options.RulesFile, p.Rest); ok {
			return err
		}
		_, err := ValidateDescribeArgs(p.Rest)
		return err
	case "predicates":
		_, err := ValidateDescribeArgs(p.Rest)
		return err
	case "explain":
		return ValidateExplainArgs(p.Rest)
	}
	return nil
}
