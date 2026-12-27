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

func TestVersionReportsBundledCatalogAndGrammarSources(t *testing.T) {
	plan := bundledPlanForTests(t)
	lines := runVersion(t)
	info, ok := debug.ReadBuildInfo()
	if !ok {
		t.Fatal("test executable has no module metadata")
	}
	var linked string
	for _, dep := range info.Deps {
		if dep.Path == "github.com/odvcencio/gotreesitter" {
			linked = dep.Path + " " + dep.Version
		}
	}
	if got := lines["parser"]; linked == "" || len(got) != 1 || strings.SplitN(got[0], " => ", 2)[0] != linked {
		t.Errorf("reported parser %q, linked %q", got, linked)
	}
	if got := lines["catalog"]; len(got) != 1 || got[0] != plan.Digest {
		t.Fatalf("catalog %v, want the scan digest %s", got, plan.Digest)
	}
	if want := syntax.GrammarSources(); len(want) == 0 || !slices.Equal(lines["grammar"], want) {
		t.Fatalf("reported %q, want embedded grammar sources %q", lines["grammar"], want)
	}
}

func TestVersionReportsLinkedParser(t *testing.T) {
	const parser = "github.com/odvcencio/gotreesitter"
	for _, tc := range []struct {
		replace *debug.Module
		suffix  string
	}{
		{nil, ""},
		{&debug.Module{Path: "example.invalid/engine", Version: "v1.2.3"}, " => example.invalid/engine v1.2.3"},
		{&debug.Module{Path: "../local"}, " => ../local"},
	} {
		info := &debug.BuildInfo{Deps: []*debug.Module{
			{Path: parser + "/other", Version: "v2.0.0"},
			{Path: parser, Version: "v1.0.0", Replace: tc.replace},
		}}
		lines := versionLines(t, info, "d1")
		if got := lines["parser"]; len(got) != 1 || got[0] != parser+" v1.0.0"+tc.suffix {
			t.Errorf("parser replacement %v reported as %q", tc.replace, got)
		}
		if !slices.Equal(lines["grammar"], syntax.GrammarSources()) {
			t.Error("runtime dependencies changed the grammar sources")
		}
	}
}

func TestVersionDistinguishesRevisionStates(t *testing.T) {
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
			info := &debug.BuildInfo{Main: debug.Module{Path: "github.com/paintedwolf-ai/thinmint", Version: c.main}, Settings: c.settings}
			lines := versionLines(t, info, "d1")
			if got := lines["revision"]; len(got) != 1 || got[0] != c.revision {
				t.Fatalf("revision %q, want %q", got, c.revision)
			}
			if got := lines["module"]; len(got) != 1 || got[0] != c.module {
				t.Fatalf("module %q, want %q", got, c.module)
			}
			if got := lines["parser"]; len(got) != 1 || got[0] != "unknown" {
				t.Errorf("reported a parser without a linked module: %q", got)
			}
		})
	}
	for _, key := range []string{"module", "revision", "parser"} {
		if got := versionLines(t, nil, "d1")[key]; len(got) != 1 || got[0] != "unknown" {
			t.Fatalf("%s without build information %q", key, got)
		}
	}
}
