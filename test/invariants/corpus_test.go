package invariants_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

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
	var want []snib.BuildContext
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "- {runner:") || !strings.Contains(line, "goos:") || !strings.Contains(line, "goarch:") {
			continue
		}
		var goos, goarch string
		for _, part := range strings.Split(strings.TrimSuffix(strings.TrimPrefix(line, "- {"), "}"), ",") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), ":")
			if !ok {
				continue
			}
			switch strings.TrimSpace(k) {
			case "goos":
				goos = strings.TrimSpace(v)
			case "goarch":
				goarch = strings.TrimSpace(v)
			}
		}
		if goos != "" && goarch != "" {
			want = append(want, snib.BuildContext{GOOS: goos, GOARCH: goarch})
		}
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
