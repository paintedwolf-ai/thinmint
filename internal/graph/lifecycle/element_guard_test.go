package lifecycle

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
)

func TestModuleLevelEmptyTagElements(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, sub := range []string{"checks", "lifecycle"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	lifeYAML := `framework: runner
surfaces: [js, tsx]
bind: [{import: runner}]
names:
  test: {takes: {types: [any, callable]}, registers: test, by: call, title: {argument: 0}, body: {argument: 1}}
`
	checkYAML := `framework: runner
surfaces: [js, tsx]
bind: [{import: runner}]
names:
  skip: {effect: skip, failure: throw, throws: runner.Skipped}
`
	if err := os.WriteFile(filepath.Join(dir, "lifecycle", "runner.yaml"), []byte(lifeYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "checks", "runner.yaml"), []byte(checkYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := frameworks.Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		prefix string
		want   string
	}{
		{
			name:   "bare fragment",
			prefix: "<></>;\n",
			want:   "renders runs",
		},
		{
			name:   "const fragment",
			prefix: "const a = <>x</>;\n",
			want:   "renders runs",
		},
		{
			name:   "let parenthesized nested fragment",
			prefix: "let a = (<><B/></>);\n",
			want:   "renders runs",
		},
		{
			name:   "skip element is not an invocation",
			prefix: "const a = <skip/>;\n",
			want:   "renders runs",
		},
		{
			name:   "module-level skip after fragment",
			prefix: "<></>;\nskip();\n",
			want:   "renders never",
		},
	}

	for _, ext := range []string{".jsx", ".tsx"} {
		for _, tc := range cases {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				source := "import { test, skip } from 'runner';\n" + tc.prefix + "test('renders', () => {});\n"
				file := "shop.test" + ext
				scan, trees := scanOf(t, set, map[string]string{file: source})
				tests, open, err := scan.Discover(trees[0])
				if err != nil {
					t.Fatalf("%s: Discover error: %v", file, err)
				}
				if got := under(tests); got != tc.want || len(open) != 0 {
					t.Errorf("%s: got %q (open %v), want %q", file, got, open, tc.want)
				}
			})
		}
	}
}
