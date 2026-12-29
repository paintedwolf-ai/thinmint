package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestT411SameFileHelperInExpect(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		src       string
		wantCount int
	}{
		{
			name: "quiet_arrow_helper_in_describe_await",
			src: `import { describe, test, expect } from 'vitest';
describe('s', () => {
  const findWarning = () => Promise.resolve('ok');
  test('t', async () => {
    expect(await findWarning());
  });
});
`,
			wantCount: 0,
		},
		{
			name: "quiet_arrow_helper_in_describe_sync",
			src: `import { describe, test, expect } from 'vitest';
describe('s', () => {
  const check = () => true;
  test('t', () => {
    expect(check());
  });
});
`,
			wantCount: 0,
		},
		{
			name: "quiet_top_level_function_await",
			src: `import { test, expect } from 'vitest';
function findWarning() { return Promise.resolve('ok'); }
test('t', async () => {
  expect(await findWarning());
});
`,
			wantCount: 0,
		},
		{
			name: "quiet_top_level_function_sync",
			src: `import { test, expect } from 'vitest';
function check() { return true; }
test('t', () => {
  expect(check());
});
`,
			wantCount: 0,
		},
		{
			name: "report_imported_call",
			src: `import { test, expect } from 'vitest';
import { imported } from './other';
test('t', () => {
  expect(imported());
});
`,
			wantCount: 1,
		},
		{
			name: "report_method_call",
			src: `import { test, expect } from 'vitest';
test('t', () => {
  expect(obj.method());
});
`,
			wantCount: 1,
		},
		{
			name: "report_plain_value",
			src: `import { test, expect } from 'vitest';
test('t', () => {
  const value = 1;
  expect(value);
});
`,
			wantCount: 1,
		},
		{
			name: "report_lambda_calling_helper",
			src: `import { test, expect } from 'vitest';
function helper() { return true; }
test('t', () => {
  expect(() => helper());
});
`,
			wantCount: 1,
		},
		{
			name: "report_uncalled_matcher_with_helper",
			src: `import { test, expect } from 'vitest';
function helper() { return true; }
test('t', () => {
  expect(helper()).toBe;
});
`,
			wantCount: 1,
		},
	}

	for _, ext := range []string{".ts", ".js"} {
		for _, tc := range cases {
			t.Run(ext[1:]+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				p := filepath.Join(dir, "sample.test"+ext)
				if err := os.WriteFile(p, []byte(tc.src), 0o644); err != nil {
					t.Fatal(err)
				}
				rep, err := Scan(Options{Root: dir, Files: []string{p}})
				if err != nil {
					t.Fatalf("Scan: %v", err)
				}
				got := 0
				for _, f := range rep.Findings {
					if f.RuleID == "T411" {
						got++
					}
				}
				if got != tc.wantCount {
					t.Fatalf("T411 findings = %d, want %d (all=%+v)", got, tc.wantCount, rep.Findings)
				}
			})
		}
	}
}
