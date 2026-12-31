package invariants_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
	"go.yaml.in/yaml/v4"
)

type releaseWorkflow struct {
	Jobs struct {
		Build struct {
			Strategy struct {
				Matrix struct {
					Include []struct {
						GOOS   string `yaml:"goos"`
						GOARCH string `yaml:"goarch"`
					} `yaml:"include"`
				} `yaml:"matrix"`
			} `yaml:"strategy"`
		} `yaml:"build"`
	} `yaml:"jobs"`
}

func TestLayoutContextsCoverReleaseMatrix(t *testing.T) {
	t.Parallel()
	root, err := snib.FindRoot("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var wf releaseWorkflow
	if err := yaml.Unmarshal(data, &wf); err != nil {
		t.Fatalf("parse release.yml: %v", err)
	}
	var want []snib.BuildContext
	for _, entry := range wf.Jobs.Build.Strategy.Matrix.Include {
		if entry.GOOS == "" || entry.GOARCH == "" {
			t.Fatalf("release matrix entry missing goos or goarch: %+v", entry)
		}
		want = append(want, snib.BuildContext{GOOS: entry.GOOS, GOARCH: entry.GOARCH})
	}
	if len(want) == 0 {
		t.Fatal("parsed 0 release build contexts from .github/workflows/release.yml")
	}
	for _, ctx := range want {
		found := slices.ContainsFunc(invariants.Layout.Contexts, func(c snib.BuildContext) bool {
			return c.GOOS == ctx.GOOS && c.GOARCH == ctx.GOARCH
		})
		if !found {
			t.Errorf("release matrix platform %s/%s missing from invariants.Layout.Contexts (%+v)", ctx.GOOS, ctx.GOARCH, invariants.Layout.Contexts)
		}
	}
}
