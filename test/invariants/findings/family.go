// Package findings holds metamorphic and relational invariants over thinmint
// scan findings on inert repositories.
package findings

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

type jsonReport struct {
	Groups []struct {
		Test     string `json:"test"`
		Findings []struct {
			ID   string `json:"id"`
			Rule struct {
				ID string `json:"id"`
			} `json:"rule"`
		} `json:"findings"`
	} `json:"groups"`
}

func initGitFixture(r *invariants.Run, files map[string]string) string {
	dir, err := os.MkdirTemp(r.Scratch(), "fixture-repo-")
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

func scanJSON(r *invariants.Run, bin, repoDir string, extraArgs ...string) jsonReport {
	args := append([]string{"scan", "--format", "json"}, extraArgs...)
	cmd := exec.Command(bin, args...)
	cmd.Dir = repoDir
	out, err := cmd.Output()
	if err != nil {
		r.Fatalf("thinmint %v: %v", args, err)
	}
	var rep jsonReport
	r.Must(json.Unmarshal(out, &rep))
	return rep
}

func rulePairs(rep jsonReport) []string {
	var out []string
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			out = append(out, fmt.Sprintf("%s:%s", g.Test, f.Rule.ID))
		}
	}
	slices.Sort(out)
	return out
}

func ruleIDsOnly(rep jsonReport) []string {
	var out []string
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			out = append(out, f.Rule.ID)
		}
	}
	slices.Sort(out)
	return out
}

const sampleWeakGoTest = `package sample

import "testing"

func TestAlwaysPasses(t *testing.T) {
	items := []int{}
	for _, x := range items {
		if x != 1 {
			t.Fatalf("got %d", x)
		}
	}
}
`

const sampleRenamedFormattedGoTest = `package sample

import "testing"

func TestAlwaysPasses(t *testing.T) {
	records := []int{}

	for _, rec := range records {
		if rec != 1 {
			t.Fatalf("unexpected %d", rec)
		}
	}
}
`

const sampleWithUnrelatedTest = sampleWeakGoTest + `
func TestOther(t *testing.T) {
	got := compute(2)
	if got != 4 {
		t.Fatalf("got %d, want 4", got)
	}
}

func compute(n int) int { return n * 2 }
`

// Family is the behavioral finding-relations invariant table.
var Family = invariants.Family{
	Name: "findings",
	Invariants: []invariants.Invariant{
		{
			Name: "renaming-and-formatting-preserve-findings",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "Scan"),
			},
			Check: func(r *invariants.Run) {
				bin := invariants.Binary(r.Corpus)
				dirA := initGitFixture(r, map[string]string{"sample_test.go": sampleWeakGoTest})
				dirB := initGitFixture(r, map[string]string{"sample_test.go": sampleRenamedFormattedGoTest})

				idsA := ruleIDsOnly(scanJSON(r, bin, dirA))
				idsB := ruleIDsOnly(scanJSON(r, bin, dirB))
				r.Expect(len(idsA), "findings on weak sample test")
				if !slices.Equal(idsA, idsB) {
					r.Report("rename/format changed findings: %v vs %v", idsA, idsB)
				}
			},
		},
		{
			Name: "locality-of-unrelated-tests",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "Scan"),
			},
			Check: func(r *invariants.Run) {
				bin := invariants.Binary(r.Corpus)
				dirA := initGitFixture(r, map[string]string{"sample_test.go": sampleWeakGoTest})
				dirB := initGitFixture(r, map[string]string{"sample_test.go": sampleWithUnrelatedTest})

				pairsA := rulePairs(scanJSON(r, bin, dirA))
				pairsB := rulePairs(scanJSON(r, bin, dirB))
				r.Expect(len(pairsA), "findings on base weak test")
				for _, p := range pairsA {
					if !slices.Contains(pairsB, p) {
						r.Report("adding unrelated test lost finding %s (got %v)", p, pairsB)
					}
				}
			},
		},
		{
			Name: "workers-one-and-six-agree",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "Scan"),
			},
			Check: func(r *invariants.Run) {
				bin := invariants.Binary(r.Corpus)
				dir := initGitFixture(r, map[string]string{
					"a_test.go": sampleWeakGoTest,
					"b_test.go": sampleWithUnrelatedTest,
				})
				rep1 := scanJSON(r, bin, dir, "--workers", "1")
				rep6 := scanJSON(r, bin, dir, "--workers", "6")
				b1, err := json.Marshal(rep1.Groups)
				r.Must(err)
				b6, err := json.Marshal(rep6.Groups)
				r.Must(err)
				r.Expect(len(rep1.Groups), "finding groups with 1 worker")
				if string(b1) != string(b6) {
					r.Report("--workers 1 and --workers 6 produced different groups")
				}
			},
		},
		{
			Name: "changed-is-subset-of-full",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "Scan"),
			},
			Check: func(r *invariants.Run) {
				bin := invariants.Binary(r.Corpus)
				dir := initGitFixture(r, map[string]string{"sample_test.go": sampleWeakGoTest})
				// Edit working tree to add a second test while keeping TestAlwaysPasses.
				r.Must(os.WriteFile(filepath.Join(dir, "sample_test.go"), []byte(sampleWithUnrelatedTest), 0o644))

				full := rulePairs(scanJSON(r, bin, dir))
				changed := rulePairs(scanJSON(r, bin, dir, "--changed", "HEAD"))
				r.Expect(len(full), "full scan findings")
				for _, p := range changed {
					if !slices.Contains(full, p) {
						r.Report("--changed HEAD reported %s which is absent from full scan %v", p, full)
					}
				}
			},
		},
	},
}
