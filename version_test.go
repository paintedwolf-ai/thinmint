package main

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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

func extractWorkflowStepScript(t *testing.T, workflowPath, stepName string) string {
	t.Helper()
	raw, err := os.ReadFile(workflowPath)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	inStep, inRun := false, false
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.Contains(line, "name: "+stepName) {
			inStep = true
			continue
		}
		if inStep && !inRun {
			if line == "        run: |" {
				inRun = true
			}
			continue
		}
		if inRun {
			if strings.HasPrefix(line, "          ") {
				out = append(out, line[10:])
			} else {
				break
			}
		}
	}
	if len(out) == 0 {
		t.Fatalf("failed to extract step %q from %s", stepName, workflowPath)
	}
	return strings.Join(out, "\n") + "\n"
}

func TestReleaseVerifyWorkflowScript(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	realSHA, err := exec.LookPath("sha256sum")
	if err != nil {
		t.Skip("sha256sum not available")
	}
	if err := exec.Command("python3", "-c", "import yaml").Run(); err != nil {
		t.Skip("python3 PyYAML not available")
	}
	workflowPath, err := filepath.Abs(filepath.Join(".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	script := extractWorkflowStepScript(t, workflowPath, "Compare platforms and write checksums")
	expectedTargets := []string{
		"thinmint-darwin-amd64",
		"thinmint-darwin-arm64",
		"thinmint-linux-amd64",
		"thinmint-linux-arm64",
	}

	makeDist := func(t *testing.T) (root, dist string) {
		t.Helper()
		root = t.TempDir()
		dist = filepath.Join(root, "dist")
		if err := os.MkdirAll(dist, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, target := range expectedTargets {
			for name, body := range map[string]string{
				target:                "binary-" + target + "\n",
				target + ".version":   "revision deadbeef\n",
				target + ".scan.json": "{\"ok\":true}\n",
				target + ".notices":   "thinmint license\n",
			} {
				if err := os.WriteFile(filepath.Join(dist, name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		return root, dist
	}

	runVerify := func(t *testing.T, dist string, extraPath string) ([]byte, error) {
		t.Helper()
		cmd := exec.Command("bash", "-c", script)
		cmd.Dir = dist
		env := append(os.Environ(), "RELEASE_WORKFLOW="+workflowPath)
		if extraPath != "" {
			env = append(env, "PATH="+extraPath+string(os.PathListSeparator)+os.Getenv("PATH"))
		}
		cmd.Env = env
		return cmd.CombinedOutput()
	}

	t.Run("complete_matrix_passes_and_stages_exact_publish_set", func(t *testing.T) {
		t.Parallel()
		root, dist := makeDist(t)
		out, err := runVerify(t, dist, "")
		if err != nil {
			t.Fatalf("expected complete inventory to pass, err=%v\n%s", err, out)
		}
		entries, err := os.ReadDir(filepath.Join(root, "publish"))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range entries {
			got = append(got, e.Name())
		}
		slices.Sort(got)
		want := []string{
			"NOTICES",
			"SHA256SUMS",
			"thinmint-darwin-amd64",
			"thinmint-darwin-arm64",
			"thinmint-linux-amd64",
			"thinmint-linux-arm64",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("publish entries = %v, want %v", got, want)
		}
	})

	t.Run("missing_target_fails", func(t *testing.T) {
		t.Parallel()
		_, dist := makeDist(t)
		for _, suffix := range []string{"", ".version", ".scan.json", ".notices"} {
			if err := os.Remove(filepath.Join(dist, "thinmint-darwin-arm64"+suffix)); err != nil {
				t.Fatal(err)
			}
		}
		if out, err := runVerify(t, dist, ""); err == nil {
			t.Fatalf("expected missing target to fail, got pass:\n%s", out)
		}
	})

	t.Run("wrong_identity_with_matching_sidecars_fails", func(t *testing.T) {
		t.Parallel()
		_, dist := makeDist(t)
		for _, suffix := range []string{"", ".version", ".scan.json", ".notices"} {
			oldPath := filepath.Join(dist, "thinmint-darwin-arm64"+suffix)
			newPath := filepath.Join(dist, "thinmint-other-arm64"+suffix)
			if err := os.Rename(oldPath, newPath); err != nil {
				t.Fatal(err)
			}
		}
		if out, err := runVerify(t, dist, ""); err == nil {
			t.Fatalf("expected substituted target identity to fail, got pass:\n%s", out)
		}
	})

	t.Run("extra_dotted_file_matching_glob_fails", func(t *testing.T) {
		t.Parallel()
		_, dist := makeDist(t)
		if err := os.WriteFile(filepath.Join(dist, "thinmint-other.ext-arm64"), []byte("stray\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := runVerify(t, dist, ""); err == nil {
			t.Fatalf("expected extra dotted file to fail, got pass:\n%s", out)
		}
	})

	for _, ext := range []string{"version", "scan.json", "notices"} {
		t.Run("partial_failing_sha256sum_on_"+ext, func(t *testing.T) {
			t.Parallel()
			_, dist := makeDist(t)
			fakeBin := t.TempDir()
			wrapper := filepath.Join(fakeBin, "sha256sum")
			body := "#!/usr/bin/env bash\n" +
				"for a in \"$@\"; do\n" +
				"  if [[ \"$a\" == *." + ext + " ]]; then\n" +
				"    \"" + realSHA + "\" \"$1\" \"$2\" \"$3\"\n" +
				"    exit 1\n" +
				"  fi\n" +
				"done\n" +
				"exec \"" + realSHA + "\" \"$@\"\n"
			if err := os.WriteFile(wrapper, []byte(body), 0o700); err != nil {
				t.Fatal(err)
			}
			if out, err := runVerify(t, dist, fakeBin); err == nil {
				t.Fatalf("expected partial failing sha256sum on .%s to fail, got pass:\n%s", ext, out)
			}
		})
	}

	t.Run("short_output_sha256sum_exiting_zero_fails", func(t *testing.T) {
		t.Parallel()
		_, dist := makeDist(t)
		fakeBin := t.TempDir()
		wrapper := filepath.Join(fakeBin, "sha256sum")
		body := "#!/usr/bin/env bash\n" +
			"for a in \"$@\"; do\n" +
			"  if [[ \"$a\" == *.notices ]]; then\n" +
			"    \"" + realSHA + "\" \"$1\" \"$2\" \"$3\"\n" +
			"    exit 0\n" +
			"  fi\n" +
			"done\n" +
			"exec \"" + realSHA + "\" \"$@\"\n"
		if err := os.WriteFile(wrapper, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
		if out, err := runVerify(t, dist, fakeBin); err == nil {
			t.Fatalf("expected short-output sha256sum exiting 0 to fail, got pass:\n%s", out)
		}
	})

	t.Run("differing_notices_digest_fails", func(t *testing.T) {
		t.Parallel()
		_, dist := makeDist(t)
		if err := os.WriteFile(filepath.Join(dist, "thinmint-darwin-arm64.notices"), []byte("different license\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := runVerify(t, dist, ""); err == nil {
			t.Fatalf("expected differing notices digest to fail, got pass:\n%s", out)
		}
	})
}
