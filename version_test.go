package main

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func versionLines(t *testing.T, info *debug.BuildInfo, catalog string) map[string][]string {
	t.Helper()
	var b bytes.Buffer
	if err := writeVersion(&b, info, catalog); err != nil {
		t.Fatal(err)
	}
	return parseVersion(t, &b)
}

func parseVersion(t *testing.T, r io.Reader) map[string][]string {
	t.Helper()
	lines := map[string][]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		key, value, ok := strings.Cut(sc.Text(), " ")
		if !ok {
			t.Fatalf("line without a value: %q", sc.Text())
		}
		lines[key] = append(lines[key], value)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

// runVersion executes the command as the binary would and returns its stdout.
func runVersion(t *testing.T) map[string][]string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	runErr := run([]string{"version"})
	os.Stdout = stdout
	w.Close()
	defer r.Close()
	if runErr != nil {
		t.Fatal(runErr)
	}
	return parseVersion(t, r)
}

func TestVersionReportsBundledCatalogAndLinkedGrammars(t *testing.T) {
	plan := bundledPlanForTests(t)
	info, ok := debug.ReadBuildInfo()
	if !ok {
		t.Skip("test binary carries no build information")
	}
	lines := runVersion(t)
	if got := lines["catalog"]; len(got) != 1 || got[0] != plan.Digest {
		t.Fatalf("catalog %v, want the scan digest %s", got, plan.Digest)
	}
	linked := map[string]string{}
	for _, dep := range info.Deps {
		linked[dep.Path] = dep.Version
	}
	var reported []string
	for _, line := range lines["grammar"] {
		original, _, _ := strings.Cut(line, " => ")
		path, version, _ := strings.Cut(original, " ")
		if want, ok := linked[path]; !ok || version != want {
			t.Errorf("reported %q, linked version %q (present %t)", line, want, ok)
		}
		reported = append(reported, path)
	}
	slices.Sort(reported)
	if want := syntax.GrammarModules(); !slices.Equal(reported, want) {
		t.Fatalf("grammar modules %q, want registered modules %q", reported, want)
	}
}

func TestVersionDistinguishesRevisionStates(t *testing.T) {
	deps := []*debug.Module{
		{Path: "github.com/tree-sitter/go-tree-sitter", Version: "v1.2.3"},
		{Path: "github.com/tree-sitter/tree-sitter-unlinked", Version: "v2.0.0"},
		{Path: "github.com/tree-sitter-grammars/tree-sitter-kotlin", Version: "v1.1.0"},
		{Path: "github.com/tree-sitter/tree-sitter-python", Version: "v1.0.0"},
		{Path: "github.com/tree-sitter/tree-sitter-rust", Version: "v1.0.0", Replace: &debug.Module{Path: "example.invalid/rust", Version: "v1.0.1"}},
		{Path: "go.yaml.in/yaml/v4", Version: "v4.0.0"},
	}
	cases := []struct {
		name     string
		main     string
		settings []debug.BuildSetting
		module   string
		revision string
	}{
		{"clean", "(devel)", []debug.BuildSetting{{Key: "vcs.revision", Value: "abc"}, {Key: "vcs.modified", Value: "false"}}, "unknown", "abc"},
		{"dirty", "(devel)", []debug.BuildSetting{{Key: "vcs.revision", Value: "abc"}, {Key: "vcs.modified", Value: "true"}}, "unknown", "abc modified"},
		{"installed", "v1.2.3", nil, "v1.2.3", "unknown"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			info := &debug.BuildInfo{Main: debug.Module{Path: "github.com/paintedwolf-ai/thinmint", Version: c.main}, Deps: deps, Settings: c.settings}
			lines := versionLines(t, info, "d1")
			if got := lines["revision"]; len(got) != 1 || got[0] != c.revision {
				t.Fatalf("revision %q, want %q", got, c.revision)
			}
			if got := lines["module"]; len(got) != 1 || got[0] != c.module {
				t.Fatalf("module %q, want %q", got, c.module)
			}
			want := []string{
				"github.com/tree-sitter-grammars/tree-sitter-kotlin v1.1.0",
				"github.com/tree-sitter/tree-sitter-python v1.0.0",
				"github.com/tree-sitter/tree-sitter-rust v1.0.0 => example.invalid/rust v1.0.1",
			}
			if !slices.Equal(lines["grammar"], want) {
				t.Fatalf("grammar lines %q, want %q", lines["grammar"], want)
			}
		})
	}
	for _, key := range []string{"module", "revision"} {
		if got := versionLines(t, nil, "d1")[key]; len(got) != 1 || got[0] != "unknown" {
			t.Fatalf("%s without build information %q", key, got)
		}
	}
}
