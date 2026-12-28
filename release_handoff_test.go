package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func checkReleaseTestPrereqs(lookPath func(string) (string, error), checkYAML func() error) (string, string) {
	if _, err := lookPath("bash"); err != nil {
		return "", "bash not available"
	}
	realSHA, err := lookPath("sha256sum")
	if err != nil {
		return "", "sha256sum not available"
	}
	if err := checkYAML(); err != nil {
		return "", "python3 PyYAML not available"
	}
	return realSHA, ""
}

func requireReleaseTestPrereqs(t *testing.T) string {
	t.Helper()
	realSHA, missing := checkReleaseTestPrereqs(exec.LookPath, func() error {
		return exec.Command("python3", "-c", "import yaml").Run()
	})
	if missing != "" {
		if os.Getenv("THINMINT_REQUIRE_RELEASE_TESTS") == "1" {
			t.Fatalf("mandatory release workflow test prerequisite missing: %s", missing)
		}
		t.Skip(missing)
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

func TestReleaseWorkflowHashPhasesAndHandoffPropagation(t *testing.T) {
	t.Parallel()
	realSHA := requireReleaseTestPrereqs(t)
	workflowPath, err := filepath.Abs(filepath.Join(".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	verifyScript := extractWorkflowStepScript(t, workflowPath, "Compare platforms and write checksums")
	releaseScript := extractWorkflowStepScript(t, workflowPath, "Attach to a draft release")

	targets := []string{
		"thinmint-darwin-amd64",
		"thinmint-darwin-arm64",
		"thinmint-linux-amd64",
		"thinmint-linux-arm64",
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

	makeDist := func(t *testing.T) (root, dist string) {
		t.Helper()
		root = t.TempDir()
		dist = filepath.Join(root, "dist")
		if err := os.MkdirAll(dist, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, target := range targets {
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

	runVerify := func(t *testing.T, dist, extraPath string) ([]byte, error) {
		t.Helper()
		cmd := exec.Command("bash", "-c", verifyScript)
		cmd.Dir = dist
		env := append(os.Environ(), "RELEASE_WORKFLOW="+workflowPath)
		if extraPath != "" {
			env = append(env, "PATH="+extraPath+string(os.PathListSeparator)+os.Getenv("PATH"))
		}
		cmd.Env = env
		return cmd.CombinedOutput()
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
		if len(calls) != 1 || !slices.Equal(calls[0], wantArgv) {
			t.Fatalf("calls = %q, want single call %q", calls, wantArgv)
		}
	})

	for _, tc := range []struct {
		name      string
		condition string
	}{
		{
			name:      "verify_write_sha256sums_phase",
			condition: `[[ "$1" == "NOTICES" ]]`,
		},
		{
			name:      "verify_print_sidecar_digests_phase",
			condition: `[[ "$1" == *.version && "$#" -gt 4 ]]`,
		},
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
		body := fmt.Sprintf("#!/usr/bin/env bash\n%q \"$@\"\nexit 1\n", realSHA)
		if err := os.WriteFile(wrapper, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
		calls, out, err := runReleaseHandoffWith(t, releaseScript, publishDir, fakeBin, 0)
		if err == nil {
			t.Fatalf("expected pre-draft sha256sum -c nonzero exit to fail handoff, got pass:\n%s", out)
		}
		if len(calls) != 0 {
			t.Fatalf("fake gh must not be invoked when pre-draft sha256sum -c exits nonzero, got calls=%q", calls)
		}

		// Control: identical wrapper exiting 0 succeeds with one exact gh invocation.
		ctrlBin := t.TempDir()
		ctrlWrapper := filepath.Join(ctrlBin, "sha256sum")
		if err := os.WriteFile(ctrlWrapper, []byte(fmt.Sprintf("#!/usr/bin/env bash\nexec %q \"$@\"\n", realSHA)), 0o700); err != nil {
			t.Fatal(err)
		}
		ctrlCalls, ctrlOut, ctrlErr := runReleaseHandoffWith(t, releaseScript, publishDir, ctrlBin, 0)
		if ctrlErr != nil {
			t.Fatalf("pre-draft sha256sum -c zero control failed: %v\n%s", ctrlErr, ctrlOut)
		}
		if len(ctrlCalls) != 1 || !slices.Equal(ctrlCalls[0], wantArgv) {
			t.Fatalf("control calls = %q, want single call %q", ctrlCalls, wantArgv)
		}
	})
}

func TestReleaseWorkflowPrereqCheckDetectsMissingTools(t *testing.T) {
	t.Parallel()
	okLook := func(name string) (string, error) { return "/usr/bin/" + name, nil }
	okYAML := func() error { return nil }
	if sha, missing := checkReleaseTestPrereqs(okLook, okYAML); sha != "/usr/bin/sha256sum" || missing != "" {
		t.Fatalf("all present: got (%q, %q), want (/usr/bin/sha256sum, \"\")", sha, missing)
	}
	if _, missing := checkReleaseTestPrereqs(func(name string) (string, error) {
		if name == "sha256sum" {
			return "", os.ErrNotExist
		}
		return "/usr/bin/" + name, nil
	}, okYAML); !strings.Contains(missing, "sha256sum") {
		t.Fatalf("missing sha256sum: got %q", missing)
	}
	if _, missing := checkReleaseTestPrereqs(okLook, func() error { return os.ErrNotExist }); !strings.Contains(missing, "PyYAML") {
		t.Fatalf("missing PyYAML: got %q", missing)
	}
}
