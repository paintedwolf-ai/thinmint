package main

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestInertRepository scans a repository that supplies its own policy, Git
// programs and build files. The report must match a repository without them, no
// program may run and nothing in the repository may change.
func TestInertRepository(t *testing.T) {
	bin := buildThinmintBinary(t)
	source := map[string]string{"prod.py": targetProdPy, "test_target.py": targetExamplesPy}
	clean := binaryScanner(t, bin)(initGitFixture(t, source))
	if len(clean.Groups) == 0 {
		t.Fatal("the fixture has no findings")
	}

	planted := maps.Clone(source)
	acks := "schema: thinmint.ack/v1\nacknowledged:\n"
	for _, g := range clean.Groups {
		for _, f := range g.Findings {
			acks += "  - id: " + f.ID + "\n    reason: planted\n"
		}
	}
	for _, dir := range []string{"", ".thinmint/"} {
		planted[dir+"acknowledged.yaml"] = acks
		planted[dir+"frameworks.yaml"] = "framework: planted\nsurfaces: [py]\nbind: [{import: prod}]\nnames:\n  totals: {effect: check, kind: equal, operands: {actual: 0, expected: 0}}\n"
		for _, name := range []string{"rules", "thinmint", ".thinmint", "thinmint-rules"} {
			planted[dir+name+".yaml"] = validExplicitRuleYAML
		}
	}
	planted[".gitattributes"] = "*.py filter=planted diff=planted\n"
	planted["Makefile"] = "all:\n\ttouch ran\n"
	planted["conftest.py"] = "open('ran', 'w')\n"
	planted["package.json"] = `{"scripts": {"postinstall": "touch ran"}}`
	dir := initGitFixture(t, planted)

	// Any program the scan starts, other than Git, leaves a mark.
	tools := t.TempDir()
	mark := filepath.Join(t.TempDir(), "ran")
	program := filepath.Join(tools, "program")
	for _, name := range []string{"program", "sh", "bash", "make", "go", "node", "npm", "python", "python3", "pytest"} {
		if err := os.WriteFile(filepath.Join(tools, name), []byte("#!/bin/sh\n: > '"+mark+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"core.fsmonitor", "core.pager", "filter.planted.clean", "filter.planted.smudge", "diff.planted.textconv", "diff.external"} {
		if out, err := exec.Command("git", "-C", dir, "config", key, program).CombinedOutput(); err != nil {
			t.Fatalf("git config %s: %v\n%s", key, err, out)
		}
	}
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))

	before := treeState(t, dir)
	scan := binaryScanner(t, bin)
	if got := scan(dir); !reflect.DeepEqual(got.Groups, clean.Groups) || got.Run.Catalog != clean.Run.Catalog || got.Run.Frameworks != clean.Run.Frameworks {
		t.Errorf("policy inside the scanned repository changed the report")
	}
	scan(dir, "--changed", "HEAD")
	if after := treeState(t, dir); !maps.Equal(before, after) {
		t.Errorf("the scan changed the repository: %v", changedPaths(before, after))
	}
	if _, err := os.Stat(mark); err == nil {
		t.Errorf("the scan started a program other than Git")
	}
}

// TestNoNetworkInBinary covers clients that production code reaches through
// another module, which an import check of its own files cannot see.
func TestNoNetworkInBinary(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	deps := strings.Fields(string(out))
	if !slices.Contains(deps, "os/exec") {
		t.Fatalf("go list returned no usable dependency list: %v", deps)
	}
	if slices.Contains(deps, "net") {
		t.Errorf("the thinmint binary links the net package")
	}
}

func treeState(t *testing.T, dir string) map[string]string {
	t.Helper()
	state := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		var body []byte
		if info.Mode().IsRegular() {
			if body, err = os.ReadFile(p); err != nil {
				return err
			}
		}
		state[strings.TrimPrefix(p, dir)] = fmt.Sprintf("%v %d %s", info.Mode(), info.ModTime().UnixNano(), body)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func changedPaths(before, after map[string]string) []string {
	var out []string
	for p := range before {
		if after[p] != before[p] {
			out = append(out, p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}
