// Package cliinterface holds invariants over thinmint's CLI command table,
// output format agreement, exit status contract, and policy-loading isolation.
package cliinterface

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

var removedFlags = map[string]bool{
	"at":         true,
	"redact":     true,
	"compiler":   true,
	"typescript": true,
}

var removedCommands = map[string]bool{
	"inventory": true,
	"eval":      true,
}

func initGitFixture(r *invariants.Run, files map[string]string) string {
	dir, err := os.MkdirTemp(r.Scratch(), "cli-fixture-")
	r.Must(err)
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			r.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		r.Must(os.MkdirAll(filepath.Dir(full), 0o755))
		r.Must(os.WriteFile(full, []byte(body), 0o644))
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")
	return dir
}

const weakFixture = `package sample

import "testing"

func TestEmptyLoop(t *testing.T) {
	items := []int{}
	for _, x := range items {
		if x != 1 {
			t.Fatalf("got %d", x)
		}
	}
}
`

// Family is the CLI and report interface invariant table.
var Family = invariants.Family{
	Name: "interface",
	Invariants: []invariants.Invariant{
		{
			Name: "cli-is-closed-set",
			Anchors: []invariants.Anchor{
				invariants.Decl("internal/cli", "Commands"),
			},
			Check: func(r *invariants.Run) {
				cmds := invariants.Commands(r.Corpus)
				r.Expect(len(cmds), "CLI commands")
				wantFormats := []string{"text", "json", "sarif", "markdown"}
				for _, cmd := range cmds {
					if removedCommands[cmd.Name] {
						r.Report("removed command %q reappeared in cli.Commands", cmd.Name)
					}
					for _, fl := range cmd.Flags {
						if removedFlags[fl.Name] {
							r.Report("command %q exposes removed flag --%s", cmd.Name, fl.Name)
						}
					}
					if cmd.Name == "scan" || cmd.Name == "explain" {
						if !slices.Equal(cmd.Formats, wantFormats) {
							r.Report("command %q formats = %v, want %v", cmd.Name, cmd.Formats, wantFormats)
						}
					}
				}
			},
		},
		{
			Name: "formats-agree-on-findings",
			Anchors: []invariants.Anchor{
				invariants.GoPath("main.go"),
				invariants.GoPath("output_views.go"),
			},
			Check: func(r *invariants.Run) {
				bin := invariants.Binary(r.Corpus)
				dir := initGitFixture(r, map[string]string{"sample_test.go": weakFixture})

				// JSON report
				cmdJSON := exec.Command(bin, "scan", "--format", "json")
				cmdJSON.Dir = dir
				rawJSON, err := cmdJSON.Output()
				r.Must(err)

				var jRep struct {
					Groups []struct {
						Findings []struct {
							Rule struct {
								ID string `json:"id"`
							} `json:"rule"`
						} `json:"findings"`
					} `json:"groups"`
				}
				r.Must(json.Unmarshal(rawJSON, &jRep))
				var jsonIDs []string
				for _, g := range jRep.Groups {
					for _, f := range g.Findings {
						jsonIDs = append(jsonIDs, f.Rule.ID)
					}
				}
				slices.Sort(jsonIDs)
				r.Expect(len(jsonIDs), "JSON findings")

				// SARIF report
				cmdSARIF := exec.Command(bin, "scan", "--format", "sarif")
				cmdSARIF.Dir = dir
				rawSARIF, err := cmdSARIF.Output()
				r.Must(err)

				var sRep struct {
					Version string `json:"version"`
					Runs    []struct {
						Results []struct {
							RuleID string `json:"ruleId"`
						} `json:"results"`
					} `json:"runs"`
				}
				r.Must(json.Unmarshal(rawSARIF, &sRep))
				if sRep.Version != "2.1.0" {
					r.Report("SARIF version = %q, want 2.1.0", sRep.Version)
				}
				var sarifIDs []string
				for _, run := range sRep.Runs {
					for _, res := range run.Results {
						sarifIDs = append(sarifIDs, res.RuleID)
					}
				}
				slices.Sort(sarifIDs)
				if !slices.Equal(jsonIDs, sarifIDs) {
					r.Report("JSON rule IDs %v != SARIF rule IDs %v", jsonIDs, sarifIDs)
				}
			},
		},
		{
			Name: "no-autoload-from-scanned-repo",
			Anchors: []invariants.Anchor{
				invariants.GoPath("main.go"),
			},
			Check: func(r *invariants.Run) {
				bin := invariants.Binary(r.Corpus)
				dir := initGitFixture(r, map[string]string{
					"sample_test.go": weakFixture,
					".thinmint.yaml": "not: [valid: yaml",
					"rules.yaml":     "not: [valid: yaml",
				})
				cmd := exec.Command(bin, "scan", "--format", "json")
				cmd.Dir = dir
				if out, err := cmd.CombinedOutput(); err != nil {
					r.Report("thinmint failed when scanned repo contained invalid policy files: %v\n%s", err, string(out))
				}
			},
		},
		{
			Name: "exit-codes",
			Anchors: []invariants.Anchor{
				invariants.GoPath("main.go"),
			},
			Check: func(r *invariants.Run) {
				bin := invariants.Binary(r.Corpus)
				dir := initGitFixture(r, map[string]string{"sample_test.go": weakFixture})

				bad := exec.Command(bin, "scan", "--format", "html")
				bad.Dir = dir
				err := bad.Run()
				if err == nil {
					r.Report("removed format html exited 0, want exit 2")
					return
				}
				exitErr, ok := err.(*exec.ExitError)
				if !ok || exitErr.ExitCode() != 2 {
					r.Report("invalid format exit code = %v, want 2", err)
				}
			},
		},
	},
}
