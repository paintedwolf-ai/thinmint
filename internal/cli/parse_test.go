package cli_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/cli"
)

func TestParseAndValidateTarget(t *testing.T) {
	t.Parallel()

	t.Run("rules reference help is valid while rules schema help is rejected", func(t *testing.T) {
		t.Parallel()
		ref, err := cli.Parse([]string{"rules", "reference", "--help"})
		if err != nil {
			t.Fatalf("rules reference --help error = %v, want nil", err)
		}
		if ref.HelpFlagSet == nil {
			t.Fatal("rules reference --help expected non-nil HelpFlagSet")
		}
		if err := cli.ValidateTarget(ref); err != nil {
			t.Fatalf("rules reference --help ValidateTarget = %v, want nil", err)
		}

		schema, err := cli.Parse([]string{"rules", "schema", "--help"})
		if err != nil {
			t.Fatalf("rules schema --help Parse error = %v, want nil (rejected in Stage 2)", err)
		}
		if schema.HelpFlagSet != nil {
			t.Fatal("rules schema --help must not be treated as subcommand help")
		}
		if err := cli.ValidateTarget(schema); !errors.Is(err, cli.ErrUsage) {
			t.Fatalf("rules schema --help ValidateTarget = %v, want ErrUsage", err)
		}
	})

	t.Run("rules validate treats single dashed token as literal path and rejects extra tails", func(t *testing.T) {
		t.Parallel()
		lit, err := cli.Parse([]string{"rules", "validate", "--help"})
		if err != nil {
			t.Fatalf("rules validate --help Parse = %v, want nil", err)
		}
		if lit.HelpFlagSet != nil {
			t.Fatal("rules validate --help must not enter a help FlagSet")
		}
		path, isValidate, err := cli.ValidateRulesValidateArgs(lit.Command, lit.Options.RulesFile, lit.Rest)
		if err != nil || !isValidate || path != "--help" {
			t.Fatalf("ValidateRulesValidateArgs = (%q, %v, %v), want (\"--help\", true, nil)", path, isValidate, err)
		}
		if err := cli.ValidateTarget(lit); err != nil {
			t.Fatalf("rules validate --help ValidateTarget = %v, want nil", err)
		}

		for _, nonRules := range []string{"scan", "predicates", "explain"} {
			gotPath, isVal, err := cli.ValidateRulesValidateArgs(nonRules, "custom.yaml", []string{"validate", "bundle"})
			if err != nil || isVal || gotPath != "custom.yaml" {
				t.Fatalf("ValidateRulesValidateArgs(%q, ...) = (%q, %v, %v), want (\"custom.yaml\", false, nil)", nonRules, gotPath, isVal, err)
			}
		}

		for _, args := range [][]string{
			{"rules", "validate", "--help", "extra"},
			{"rules", "validate", "a.yaml", "b.yaml"},
			{"rules", "validate", "a.yaml", "--rules-file", "b.yaml"},
		} {
			p, err := cli.Parse(args)
			if err != nil {
				t.Fatalf("%v Parse = %v, want nil", args, err)
			}
			if err := cli.ValidateTarget(p); !errors.Is(err, cli.ErrUsage) {
				t.Fatalf("%v ValidateTarget = %v, want ErrUsage", args, err)
			}
		}
	})

	t.Run("rules reference distinguishes missing allowed --by value from unsupported --format", func(t *testing.T) {
		t.Parallel()
		_, errBy := cli.Parse([]string{"rules", "reference", "--by"})
		if errBy == nil || !strings.Contains(errBy.Error(), "flag needs an argument: -by") {
			t.Fatalf("rules reference --by err = %v, want missing argument for -by", errBy)
		}
		parsedFmt, errFmt := cli.Parse([]string{"rules", "reference", "--format"})
		if errFmt == nil || !strings.Contains(errFmt.Error(), "flag provided but not defined: -format") {
			t.Fatalf("rules reference --format err = %v, want undefined flag -format", errFmt)
		}
		if parsedFmt.SubcommandName != "reference" {
			t.Fatalf("SubcommandName = %q, want reference", parsedFmt.SubcommandName)
		}
	})

	t.Run("command-specific flag applicability precedes numeric parsing", func(t *testing.T) {
		t.Parallel()
		// --limit is not defined on facts; must fail as undefined flag, not numeric parse error.
		_, errFacts := cli.Parse([]string{"facts", "--limit", "nope", "a.go::TestA"})
		if errFacts == nil || !strings.Contains(errFacts.Error(), "flag provided but not defined: -limit") {
			t.Fatalf("facts --limit nope err = %v, want undefined flag -limit", errFacts)
		}

		// --workers and --limit are defined integer flags on scan/explain; malformed values fail parsing.
		_, errWorkers := cli.Parse([]string{"scan", "--workers", "abc"})
		if errWorkers == nil || !strings.Contains(errWorkers.Error(), "invalid value") {
			t.Fatalf("scan --workers abc err = %v, want invalid value parse error", errWorkers)
		}
		_, errLimit := cli.Parse([]string{"explain", "--limit", "nope", "F123"})
		if errLimit == nil || !strings.Contains(errLimit.Error(), "invalid value") {
			t.Fatalf("explain --limit nope err = %v, want invalid value parse error", errLimit)
		}

		// Valid numeric values pass.
		p, err := cli.Parse([]string{"scan", "--workers", "2", "--limit", "20"})
		if err != nil || p.Options.Workers != 2 || p.Options.Limit != 20 {
			t.Fatalf("valid numeric scan = (%+v, %v)", p.Options, err)
		}
	})

	t.Run("dashed operands after -- and flag values succeed while option-position unknown fails", func(t *testing.T) {
		t.Parallel()
		for _, args := range [][]string{
			{"scan", "--", "--not-a-flag"},
			{"scan", "--changed", "--rev"},
			{"explain", "--rule", "--custom-id", "a.py::test_a"},
		} {
			p, err := cli.Parse(args)
			if err != nil {
				t.Fatalf("%v Parse = %v, want nil", args, err)
			}
			if err := cli.ValidateTarget(p); err != nil {
				t.Fatalf("%v ValidateTarget = %v, want nil", args, err)
			}
		}
		if _, err := cli.Parse([]string{"scan", "--bogus-flag"}); err == nil {
			t.Fatal("scan --bogus-flag expected error, got nil")
		}
	})
}
