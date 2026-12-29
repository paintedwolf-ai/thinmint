package core

import (
	"os"
	"path/filepath"
	"testing"
)

// .mocharc spec patterns are actually matched (eslint tests/lib/**, express test/),
// and unsupported patterns keep their unread notice.
func TestMochaSpecMatching(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".mocharc.json"), []byte(`{"spec": ["tests/lib/**", "test/", "src/{a,b}.js"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "tests", "lib", "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "test"), 0o755); err != nil {
		t.Fatal(err)
	}
	const bad = "const assert = require('assert');\nit('bad', () => { assert.ok(x ? a : 4); });\n"
	if err := os.WriteFile(filepath.Join(dir, "tests", "lib", "rules", "semi.js"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test", "app.js"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}

	plan, err := DefaultPlan()
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(plan, Options{Root: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Report.Findings) != 2 {
		t.Fatalf("expected 2 findings (tests/lib/** and test/), got %d: %+v", len(res.Report.Findings), res.Report.Findings)
	}
	foundUnsupported := false
	for _, u := range res.Report.Unread {
		if u.Path == ".mocharc.json" {
			foundUnsupported = true
		}
	}
	if !foundUnsupported {
		t.Fatalf("expected unread notice for unsupported {a,b} pattern, got %+v", res.Report.Unread)
	}
}

func TestMochaSegmentMatcherControls(t *testing.T) {
	if !supportedMochaPattern("**/*.js") || !matchMochaPattern("**/*.js", "a.js") || !matchMochaPattern("**/*.js", "dir/sub/a.js") {
		t.Fatalf("**/*.js should match at root and nested paths")
	}
	pat := "test/**/unit/*.js"
	if !supportedMochaPattern(pat) {
		t.Fatalf("%q should be supported", pat)
	}
	for _, p := range []string{"test/unit/a.js", "test/x/unit/a.js", "test/x/y/unit/a.js"} {
		if !matchMochaPattern(pat, p) {
			t.Fatalf("%q should match %q", pat, p)
		}
	}
	if matchMochaPattern("test/*.js", "test/a/b.js") {
		t.Fatalf("test/*.js must not match test/a/b.js")
	}
	for _, bad := range []string{"src/{a,b}.js", "test/@(a|b).js", "!test/ignore.js", "test/[unclosed.js"} {
		if supportedMochaPattern(bad) {
			t.Fatalf("expected %q to be unsupported", bad)
		}
	}
}

func TestWebRunnerNoticeControls(t *testing.T) {
	plan, err := DefaultPlan()
	if err != nil {
		t.Fatal(err)
	}

	// ava in devDependencies without jest/vitest/mocha produces the notice when JS/TS files exist.
	avaDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(avaDir, "package.json"), []byte(`{"devDependencies":{"ava":"^6.0.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Without any JS/TS file, the notice is suppressed on full scans.
	avaNoJSRes, err := Run(plan, Options{Root: avaDir})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range avaNoJSRes.Report.Unread {
		if u.Path == "package.json" {
			t.Fatalf("did not expect package.json notice with no JS/TS files, got %+v", avaNoJSRes.Report.Unread)
		}
	}
	if err := os.WriteFile(filepath.Join(avaDir, "index.js"), []byte("export const x = 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	avaRes, err := Run(plan, Options{Root: avaDir})
	if err != nil {
		t.Fatal(err)
	}
	if avaRes.ExitCode != 0 {
		t.Fatalf("expected exit 0 for ava repo, got %d", avaRes.ExitCode)
	}
	found := false
	for _, u := range avaRes.Report.Unread {
		if u.Path == "package.json" && u.Reason == "no supported test runner found, JavaScript and TypeScript tests may be skipped" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected no-supported-runner notice for ava repo, got %+v", avaRes.Report.Unread)
	}

	// vitest in devDependencies suppresses the notice even with JS/TS files.
	vitestDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(vitestDir, "package.json"), []byte(`{"devDependencies":{"vitest":"^2.0.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vitestDir, "index.js"), []byte("export const x = 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	vitestRes, err := Run(plan, Options{Root: vitestDir})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range vitestRes.Report.Unread {
		if u.Path == "package.json" {
			t.Fatalf("did not expect package.json notice for vitest repo, got %+v", vitestRes.Report.Unread)
		}
	}
}
