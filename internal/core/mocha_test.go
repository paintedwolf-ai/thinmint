package core

import (
	"os"
	"path/filepath"
	"testing"
)

// 593.1: .mocharc spec patterns are actually matched (eslint tests/lib/**, express test/),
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
