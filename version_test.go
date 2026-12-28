package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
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
	realSHA := requireReleaseTestPrereqs(t)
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

	runReleaseHandoff := func(t *testing.T, publishDir string) (calls [][]string, out []byte, err error) {
		t.Helper()
		return runReleaseHandoffWith(t, releaseScript, publishDir, "", 0)
	}
	wantReleaseArgv := []string{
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
		calls, hout, herr := runReleaseHandoff(t, publishDir)
		if herr != nil {
			t.Fatalf("release handoff failed: %v\n%s", herr, hout)
		}
		if len(calls) != 1 {
			t.Fatalf("fake gh invocations = %d (%q), want 1", len(calls), calls)
		}
		if !slices.Equal(calls[0], wantReleaseArgv) {
			t.Fatalf("gh argv = %q, want %q", calls[0], wantReleaseArgv)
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
				calls, out, err := runReleaseHandoff(t, publishDir)
				if err == nil {
					t.Fatalf("expected release handoff to fail on %s, got pass (calls=%q):\n%s", tc.name, calls, out)
				}
				if len(calls) != 0 {
					t.Fatalf("fake gh must not be invoked on %s, got calls=%q", tc.name, calls)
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
		calls, out, err := runReleaseHandoff(t, publishDir)
		if err != nil {
			t.Fatalf("release handoff with hidden file failed: err=%v\n%s", err, out)
		}
		if len(calls) != 1 {
			t.Fatalf("fake gh invocations with hidden file = %d (%q), want 1", len(calls), calls)
		}
		if !slices.Equal(calls[0], wantReleaseArgv) {
			t.Fatalf("gh argv with hidden file = %q, want %q", calls[0], wantReleaseArgv)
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
			marker := filepath.Join(fakeBin, "parity-injected")
			wrapper := filepath.Join(fakeBin, "sha256sum")
			// Inject nonzero strictly on the 4-file parity substitution for this
			// extension, forwarding all later invocations (including the 8-file
			// combined digest print) so only the parity phase fails.
			body := fmt.Sprintf("#!/usr/bin/env bash\n"+
				"if [[ ! -f %q && \"$#\" -eq 4 ]]; then\n"+
				"  all_match=1\n"+
				"  for a in \"$@\"; do\n"+
				"    if [[ \"$a\" != *.%s ]]; then all_match=0; break; fi\n"+
				"  done\n"+
				"  if [[ \"$all_match\" -eq 1 ]]; then\n"+
				"    : > %q\n"+
				"    %q \"$@\"\n"+
				"    exit 1\n"+
				"  fi\n"+
				"fi\n"+
				"exec %q \"$@\"\n", marker, ext, marker, realSHA, realSHA)
			if err := os.WriteFile(wrapper, []byte(body), 0o700); err != nil {
				t.Fatal(err)
			}
			if out, err := runVerify(t, dist, fakeBin); err == nil {
				t.Fatalf("expected complete-stdout nonzero sha256sum on .%s parity phase to fail, got pass:\n%s", ext, out)
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("expected parity-phase fault injection to fire for .%s: %v", ext, err)
			}
			if _, err := os.Stat(filepath.Join(root, "publish")); !os.IsNotExist(err) {
				t.Fatalf("publish/ must not be staged when sha256sum fails on .%s parity phase, stat err=%v", ext, err)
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

	for _, tc := range []struct {
		ext  string
		body string
	}{
		{ext: "version", body: "v9.9.9-different\n"},
		{ext: "scan.json", body: "{\"different\":true}\n"},
		{ext: "notices", body: "different license\n"},
	} {
		t.Run("differing_"+tc.ext+"_digest_fails", func(t *testing.T) {
			t.Parallel()
			root, dist := makeDist(t)
			if err := os.WriteFile(filepath.Join(dist, "thinmint-darwin-arm64."+tc.ext), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := runVerify(t, dist, ""); err == nil {
				t.Fatalf("expected differing %s digest to fail, got pass:\n%s", tc.ext, out)
			}
			if _, err := os.Stat(filepath.Join(root, "publish")); !os.IsNotExist(err) {
				t.Fatalf("publish/ must not be staged when %s digests differ, stat err=%v", tc.ext, err)
			}
		})
	}

	t.Run("fake_gh_nonzero_exit_propagates_with_single_exact_invocation", func(t *testing.T) {
		t.Parallel()
		root, dist := makeDist(t)
		if out, err := runVerify(t, dist, ""); err != nil {
			t.Fatalf("setup verify failed: %v\n%s", err, out)
		}
		calls, out, err := runReleaseHandoffWith(t, releaseScript, filepath.Join(root, "publish"), "", 23)
		if err == nil {
			t.Fatalf("expected nonzero fake gh exit to fail handoff, got pass:\n%s", out)
		}
		if len(calls) != 1 || !slices.Equal(calls[0], wantReleaseArgv) {
			t.Fatalf("calls = %q, want single call %q", calls, wantReleaseArgv)
		}
	})

	for _, tc := range []struct {
		name      string
		condition string
	}{
		{name: "verify_write_sha256sums_phase", condition: `[[ "$1" == "NOTICES" ]]`},
		{name: "verify_print_sidecar_digests_phase", condition: `[[ "$1" == *.version && "$#" -gt 4 ]]`},
	} {
		t.Run(tc.name+"_plausible_stdout_nonzero_fails", func(t *testing.T) {
			t.Parallel()
			root, dist := makeDist(t)
			fakeBin := t.TempDir()
			wrapper := filepath.Join(fakeBin, "sha256sum")
			body := fmt.Sprintf("#!/usr/bin/env bash\nif %s; then\n  %q \"$@\"\n  exit 1\nfi\nexec %q \"$@\"\n", tc.condition, realSHA, realSHA)
			if err := os.WriteFile(wrapper, []byte(body), 0o700); err != nil {
				t.Fatal(err)
			}
			if out, err := runVerify(t, dist, fakeBin); err == nil {
				t.Fatalf("expected %s nonzero sha256sum to fail, got pass:\n%s", tc.name, out)
			}
			if _, err := os.Stat(filepath.Join(root, "publish")); !os.IsNotExist(err) {
				t.Fatalf("publish/ must not be staged after %s failure, stat err=%v", tc.name, err)
			}
		})
	}

	t.Run("release_pre_draft_sha256sum_check_plausible_stdout_nonzero_blocks_gh", func(t *testing.T) {
		t.Parallel()
		root, dist := makeDist(t)
		if out, err := runVerify(t, dist, ""); err != nil {
			t.Fatalf("setup verify failed: %v\n%s", err, out)
		}
		publishDir := filepath.Join(root, "publish")

		fakeBin := t.TempDir()
		wrapper := filepath.Join(fakeBin, "sha256sum")
		if err := os.WriteFile(wrapper, []byte(fmt.Sprintf("#!/usr/bin/env bash\n%q \"$@\"\nexit 1\n", realSHA)), 0o700); err != nil {
			t.Fatal(err)
		}
		calls, out, err := runReleaseHandoffWith(t, releaseScript, publishDir, fakeBin, 0)
		if err == nil {
			t.Fatalf("expected pre-draft sha256sum -c nonzero exit to fail handoff, got pass:\n%s", out)
		}
		if len(calls) != 0 {
			t.Fatalf("fake gh must not be invoked when pre-draft sha256sum -c exits nonzero, got calls=%q", calls)
		}

		ctrlBin := t.TempDir()
		ctrlWrapper := filepath.Join(ctrlBin, "sha256sum")
		if err := os.WriteFile(ctrlWrapper, []byte(fmt.Sprintf("#!/usr/bin/env bash\nexec %q \"$@\"\n", realSHA)), 0o700); err != nil {
			t.Fatal(err)
		}
		ctrlCalls, ctrlOut, ctrlErr := runReleaseHandoffWith(t, releaseScript, publishDir, ctrlBin, 0)
		if ctrlErr != nil {
			t.Fatalf("pre-draft sha256sum -c zero control failed: %v\n%s", ctrlErr, ctrlOut)
		}
		if len(ctrlCalls) != 1 || !slices.Equal(ctrlCalls[0], wantReleaseArgv) {
			t.Fatalf("control calls = %q, want single call %q", ctrlCalls, wantReleaseArgv)
		}
	})
}

type releasePrereq uint8

const (
	prereqNone releasePrereq = iota
	prereqBash
	prereqSHA256Sum
	prereqPyYAML
)

func checkReleaseTestPrereqs(lookPath func(string) (string, error), checkYAML func() error) (string, releasePrereq) {
	if _, err := lookPath("bash"); err != nil {
		return "", prereqBash
	}
	realSHA, err := lookPath("sha256sum")
	if err != nil {
		return "", prereqSHA256Sum
	}
	if err := checkYAML(); err != nil {
		return "", prereqPyYAML
	}
	return realSHA, prereqNone
}

func requireReleaseTestPrereqs(t *testing.T) string {
	t.Helper()
	realSHA, missing := checkReleaseTestPrereqs(exec.LookPath, func() error {
		return exec.Command("python3", "-c", "import yaml").Run()
	})
	if missing != prereqNone {
		msg := map[releasePrereq]string{
			prereqBash:      "bash not available",
			prereqSHA256Sum: "sha256sum not available",
			prereqPyYAML:    "python3 PyYAML not available",
		}[missing]
		if os.Getenv("THINMINT_REQUIRE_RELEASE_TESTS") == "1" {
			t.Fatalf("mandatory release workflow test prerequisite missing: %s", msg)
		}
		t.Skip(msg)
	}
	return realSHA
}

// runReleaseHandoffWith runs the release handoff script with an inert fake gh
// sink that appends each invocation as its own NUL-delimited file so repeated
// or multi-line invocations are captured without overwriting history.
func runReleaseHandoffWith(t *testing.T, releaseScript, publishDir, extraPath string, fakeGHExit int) (calls [][]string, out []byte, err error) {
	t.Helper()
	fakeBin := t.TempDir()
	callsDir := filepath.Join(fakeBin, "calls")
	if mkerr := os.MkdirAll(callsDir, 0o700); mkerr != nil {
		t.Fatal(mkerr)
	}
	fakeGH := filepath.Join(fakeBin, "gh")
	ghBody := fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail
out=$(mktemp "%s/call.XXXXXX")
printf '%%s\0' "$@" > "$out"
if [ %d -ne 0 ]; then
  printf 'https://example.invalid/releases/tag/v1.2.3\n'
  exit %d
fi
`, callsDir, fakeGHExit, fakeGHExit)
	if werr := os.WriteFile(fakeGH, []byte(ghBody), 0o700); werr != nil {
		t.Fatal(werr)
	}
	pathVal := fakeBin + string(os.PathListSeparator) + os.Getenv("PATH")
	if extraPath != "" {
		pathVal = extraPath + string(os.PathListSeparator) + pathVal
	}
	cmd := exec.Command("bash", "-c", releaseScript)
	cmd.Dir = publishDir
	cmd.Env = []string{
		"PATH=" + pathVal,
		"GITHUB_REF_NAME=v1.2.3",
		"GITHUB_REPOSITORY=example/thinmint",
		"GH_TOKEN=",
	}
	out, err = cmd.CombinedOutput()
	entries, rerr := os.ReadDir(callsDir)
	if rerr != nil {
		t.Fatal(rerr)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	for _, name := range names {
		raw, ferr := os.ReadFile(filepath.Join(callsDir, name))
		if ferr != nil {
			t.Fatal(ferr)
		}
		trimmed := bytes.TrimSuffix(raw, []byte{0})
		var argv []string
		if len(trimmed) > 0 {
			for _, field := range bytes.Split(trimmed, []byte{0}) {
				argv = append(argv, string(field))
			}
		}
		calls = append(calls, argv)
	}
	return calls, out, err
}

func TestReleaseWorkflowPrereqCheckDetectsMissingTools(t *testing.T) {
	t.Parallel()
	okLook := func(name string) (string, error) { return "/usr/bin/" + name, nil }
	okYAML := func() error { return nil }
	if sha, missing := checkReleaseTestPrereqs(okLook, okYAML); sha != "/usr/bin/sha256sum" || missing != prereqNone {
		t.Fatalf("all present: got (%q, %v), want (/usr/bin/sha256sum, prereqNone)", sha, missing)
	}
	if sha, missing := checkReleaseTestPrereqs(func(name string) (string, error) {
		if name == "bash" {
			return "", os.ErrNotExist
		}
		return "/usr/bin/" + name, nil
	}, okYAML); sha != "" || missing != prereqBash {
		t.Fatalf("missing bash: got (%q, %v), want (\"\", prereqBash)", sha, missing)
	}
	if sha, missing := checkReleaseTestPrereqs(func(name string) (string, error) {
		if name == "sha256sum" {
			return "", os.ErrNotExist
		}
		return "/usr/bin/" + name, nil
	}, okYAML); sha != "" || missing != prereqSHA256Sum {
		t.Fatalf("missing sha256sum: got (%q, %v), want (\"\", prereqSHA256Sum)", sha, missing)
	}
	if sha, missing := checkReleaseTestPrereqs(okLook, func() error { return os.ErrNotExist }); sha != "" || missing != prereqPyYAML {
		t.Fatalf("missing PyYAML: got (%q, %v), want (\"\", prereqPyYAML)", sha, missing)
	}
}
