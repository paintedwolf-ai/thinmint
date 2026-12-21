package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestTF11UnsettledChecks(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{
			name: "ts unawaited resolves reports T629",
			files: map[string]string{
				"u.test.ts": "test('unawaited', async () => {\n  expect(load(1)).resolves.toEqual({ id: 1 });\n});\n",
			},
			want: true,
		},
		{
			name: "ts awaited resolves clears T629",
			files: map[string]string{
				"u.test.ts": "test('awaited', async () => {\n  await expect(load(1)).resolves.toEqual({ id: 1 });\n});\n",
			},
			want: false,
		},
		{
			name: "ts returned resolves clears T629",
			files: map[string]string{
				"u.test.ts": "test('returned', () => {\n  return expect(load(1)).resolves.toEqual({ id: 1 });\n});\n",
			},
			want: false,
		},
		{
			name: "ts unreturned .then callback reports T629",
			files: map[string]string{
				"u.test.ts": "test('then', () => {\n  load(1).then(cart => { expect(cart.id).toBe(2); });\n});\n",
			},
			want: true,
		},
		{
			name: "ts returned .then callback clears T629",
			files: map[string]string{
				"u.test.ts": "test('ret then', () => {\n  return load(1).then(cart => { expect(cart.id).toBe(2); });\n});\n",
			},
			want: false,
		},
		{
			name: "ts .then callback with done param clears T629",
			files: map[string]string{
				"u.test.ts": "test('done', (done) => {\n  load(1).then(cart => { expect(cart.id).toBe(2); done(); });\n});\n",
			},
			want: false,
		},
		{
			name: "go unjoined goroutine check reports T629",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGo(t *testing.T) {\n\tgo func() {\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n}\n",
			},
			want: true,
		},
		{
			name: "go goroutine followed by wg.Wait() clears T629",
			files: map[string]string{
				"u_test.go": "package p\nimport (\"sync\"; \"testing\")\nfunc TestGoWait(t *testing.T) {\n\tvar wg sync.WaitGroup\n\twg.Add(1)\n\tgo func() {\n\t\tdefer wg.Done()\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n\twg.Wait()\n}\n",
			},
			want: false,
		},
		{
			name: "go goroutine followed by channel receive clears T629",
			files: map[string]string{
				"u_test.go": "package p\nimport \"testing\"\nfunc TestGoChan(t *testing.T) {\n\tdone := make(chan struct{})\n\tgo func() {\n\t\tif work() != 1 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t\tclose(done)\n\t}()\n\t<-done\n}\n",
			},
			want: false,
		},
	}

	probePath := filepath.Join(t.TempDir(), "unsettled-probe.yaml")
	if err := os.WriteFile(probePath, []byte(`schema: thinmint.rules/v1
rules:
- id: XUnsettled
  title: Unsettled check probe
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      all:
      - call: [check.reachable, test, item]
      - call: [check.unsettled, test, item]
  witness: source_span
  risk: Probe
  advice: Probe
`), 0o644); err != nil {
		t.Fatal(err)
	}
	probe, err := compile(probePath, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scanRevisions(t, tc.files, tc.files)
			r, err := engine.Scan(probe, engine.Options{Severity: "low"})
			if err != nil {
				t.Fatal(err)
			}
			if got := hasRule(r, "XUnsettled"); got != tc.want {
				t.Fatalf("hasRule(XUnsettled) = %v, want %v (groups=%d, warnings=%v)", got, tc.want, len(r.Groups), r.Run.Warnings)
			}
		})
	}
}
