package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
	releaseScript := extractWorkflowStepScript(t, workflowPath, "Attach to a draft release")
	expectedTargets := []string{
		"thinmint-darwin-amd64",
		"thinmint-darwin-arm64",
		"thinmint-linux-amd64",
		"thinmint-linux-arm64",
	}
	expectedBodies := map[string]string{
		"NOTICES": "thinmint license\n",
	}
	for _, target := range expectedTargets {
		expectedBodies[target] = "binary-" + target + "\n"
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
				target:                expectedBodies[target],
				target + ".version":   "revision deadbeef\n",
				target + ".scan.json": "{\"ok\":true}\n",
				target + ".notices":   expectedBodies["NOTICES"],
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

	runReleaseHandoff := func(t *testing.T, publishDir string) (argv []string, invoked bool, out []byte, err error) {
		t.Helper()
		fakeBin := t.TempDir()
		logPath := filepath.Join(fakeBin, "gh.argv")
		fakeGH := filepath.Join(fakeBin, "gh")
		if werr := os.WriteFile(fakeGH, []byte("#!/usr/bin/env bash\nprintf '%s\\n' \"$@\" > \""+logPath+"\"\n"), 0o700); werr != nil {
			t.Fatal(werr)
		}
		cmd := exec.Command("bash", "-c", releaseScript)
		cmd.Dir = publishDir
		cmd.Env = []string{
			"PATH=" + fakeBin + string(os.PathListSeparator) + os.Getenv("PATH"),
			"GITHUB_REF_NAME=v1.2.3",
			"GITHUB_REPOSITORY=example/thinmint",
			"GH_TOKEN=",
		}
		out, err = cmd.CombinedOutput()
		raw, rerr := os.ReadFile(logPath)
		if rerr == nil {
			invoked = true
			argv = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		} else if !os.IsNotExist(rerr) {
			t.Fatal(rerr)
		}
		return argv, invoked, out, err
	}

	t.Run("complete_matrix_passes_and_stages_exact_publish_set_and_handoff", func(t *testing.T) {
		t.Parallel()
		root, dist := makeDist(t)
		out, err := runVerify(t, dist, "")
		if err != nil {
			t.Fatalf("expected complete inventory to pass, err=%v\n%s", err, out)
		}
		publishDir := filepath.Join(root, "publish")
		entries, err := os.ReadDir(publishDir)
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

		// Independently verify staged bytes and SHA256SUMS manifest digests.
		manifestRaw, err := os.ReadFile(filepath.Join(publishDir, "SHA256SUMS"))
		if err != nil {
			t.Fatal(err)
		}
		manifestLines := strings.Split(strings.TrimSpace(string(manifestRaw)), "\n")
		if len(manifestLines) != len(expectedBodies) {
			t.Fatalf("SHA256SUMS lines = %d, want %d:\n%s", len(manifestLines), len(expectedBodies), manifestRaw)
		}
		seen := map[string]string{}
		for _, line := range manifestLines {
			digest, name, ok := strings.Cut(line, "  ")
			if !ok {
				t.Fatalf("unexpected SHA256SUMS line format: %q", line)
			}
			if _, dup := seen[name]; dup {
				t.Fatalf("duplicate SHA256SUMS entry for %q", name)
			}
			seen[name] = digest
		}
		for name, wantBody := range expectedBodies {
			staged, rerr := os.ReadFile(filepath.Join(publishDir, name))
			if rerr != nil {
				t.Fatalf("read staged %s: %v", name, rerr)
			}
			if string(staged) != wantBody {
				t.Fatalf("staged %s bytes = %q, want %q", name, staged, wantBody)
			}
			sum := sha256.Sum256(staged)
			wantHex := hex.EncodeToString(sum[:])
			if seen[name] != wantHex {
				t.Fatalf("SHA256SUMS[%s] = %q, want %q", name, seen[name], wantHex)
			}
		}

		// Exercise tag-only handoff locally with an inert fake gh recorder.
		argv, invoked, hout, herr := runReleaseHandoff(t, publishDir)
		if herr != nil {
			t.Fatalf("release handoff failed: %v\n%s", herr, hout)
		}
		if !invoked {
			t.Fatal("expected fake gh to be invoked on valid staged publish dir")
		}
		wantArgv := []string{
			"release", "create", "v1.2.3",
			"--repo", "example/thinmint",
			"--draft", "--verify-tag",
			"--title", "v1.2.3",
			"--notes", "Verify downloads with sha256sum -c SHA256SUMS.",
			"NOTICES",
			"thinmint-darwin-amd64",
			"thinmint-darwin-arm64",
			"thinmint-linux-amd64",
			"thinmint-linux-arm64",
			"SHA256SUMS",
		}
		if !slices.Equal(argv, wantArgv) {
			t.Fatalf("gh argv = %q, want %q", argv, wantArgv)
		}
	})

	t.Run("release_handoff_rejects_corruption_truncated_manifest_and_extra_visible_file", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name   string
			mutate func(t *testing.T, publishDir string)
		}{
			{
				name: "corrupted_binary",
				mutate: func(t *testing.T, publishDir string) {
					if err := os.WriteFile(filepath.Join(publishDir, "thinmint-linux-amd64"), []byte("tampered\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				},
			},
			{
				name: "truncated_manifest",
				mutate: func(t *testing.T, publishDir string) {
					p := filepath.Join(publishDir, "SHA256SUMS")
					raw, err := os.ReadFile(p)
					if err != nil {
						t.Fatal(err)
					}
					lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
					if err := os.WriteFile(p, []byte(strings.Join(lines[:len(lines)-1], "\n")+"\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				},
			},
			{
				name: "extra_visible_file",
				mutate: func(t *testing.T, publishDir string) {
					if err := os.WriteFile(filepath.Join(publishDir, "stray-asset"), []byte("extra\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				root, dist := makeDist(t)
				if out, err := runVerify(t, dist, ""); err != nil {
					t.Fatalf("setup verify failed: %v\n%s", err, out)
				}
				publishDir := filepath.Join(root, "publish")
				tc.mutate(t, publishDir)
				argv, invoked, out, err := runReleaseHandoff(t, publishDir)
				if err == nil {
					t.Fatalf("expected release handoff to fail on %s, got pass (argv=%q):\n%s", tc.name, argv, out)
				}
				if invoked {
					t.Fatalf("fake gh must not be invoked on %s, got argv=%q", tc.name, argv)
				}
			})
		}
	})

	t.Run("hidden_entries_excluded_from_published_and_attached_set", func(t *testing.T) {
		t.Parallel()
		root, dist := makeDist(t)
		if err := os.WriteFile(filepath.Join(dist, ".hidden-extra"), []byte("hidden\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := runVerify(t, dist, ""); err != nil {
			t.Fatalf("verify with hidden file in dist failed: %v\n%s", err, out)
		}
		publishDir := filepath.Join(root, "publish")
		if _, err := os.Stat(filepath.Join(publishDir, ".hidden-extra")); !os.IsNotExist(err) {
			t.Fatalf("hidden file must not be staged into publish/, stat err=%v", err)
		}
		if err := os.WriteFile(filepath.Join(publishDir, ".hidden-extra"), []byte("hidden\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		argv, invoked, out, err := runReleaseHandoff(t, publishDir)
		if err != nil || !invoked {
			t.Fatalf("release handoff with hidden file failed: err=%v invoked=%v\n%s", err, invoked, out)
		}
		if slices.Contains(argv, ".hidden-extra") {
			t.Fatalf("hidden file must not be passed to gh release create: %q", argv)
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

	for _, ext := range []string{"version", "scan.json", "notices"} {
		t.Run("complete_stdout_nonzero_sha256sum_on_"+ext, func(t *testing.T) {
			t.Parallel()
			root, dist := makeDist(t)
			fakeBin := t.TempDir()
			wrapper := filepath.Join(fakeBin, "sha256sum")
			body := "#!/usr/bin/env bash\n" +
				"for a in \"$@\"; do\n" +
				"  if [[ \"$a\" == *." + ext + " ]]; then\n" +
				"    \"" + realSHA + "\" \"$@\"\n" +
				"    exit 1\n" +
				"  fi\n" +
				"done\n" +
				"exec \"" + realSHA + "\" \"$@\"\n"
			if err := os.WriteFile(wrapper, []byte(body), 0o700); err != nil {
				t.Fatal(err)
			}
			if out, err := runVerify(t, dist, fakeBin); err == nil {
				t.Fatalf("expected complete-stdout nonzero sha256sum on .%s to fail, got pass:\n%s", ext, out)
			}
			if _, err := os.Stat(filepath.Join(root, "publish")); !os.IsNotExist(err) {
				t.Fatalf("publish/ must not be staged when sha256sum fails on .%s, stat err=%v", ext, err)
			}
		})
	}

	t.Run("complete_stdout_zero_sha256sum_control", func(t *testing.T) {
		t.Parallel()
		root, dist := makeDist(t)
		fakeBin := t.TempDir()
		wrapper := filepath.Join(fakeBin, "sha256sum")
		body := "#!/usr/bin/env bash\n" +
			"exec \"" + realSHA + "\" \"$@\"\n"
		if err := os.WriteFile(wrapper, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
		if out, err := runVerify(t, dist, fakeBin); err != nil {
			t.Fatalf("expected complete-stdout zero sha256sum control to pass, err=%v\n%s", err, out)
		}
		if _, err := os.Stat(filepath.Join(root, "publish", "SHA256SUMS")); err != nil {
			t.Fatalf("expected publish/SHA256SUMS on control pass: %v", err)
		}
	})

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
