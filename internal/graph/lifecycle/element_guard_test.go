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
			name:   "aliased component Skip element is not an invocation",
			prefix: "const a = <Skip/>;\n",
			want:   "renders runs",
		},
		{
			name:   "aliased Skip call skips file",
			prefix: "Skip();\n",
			want:   "renders never",
		},
		{
			name:   "aliasing skip in binding does not skip file",
			prefix: "const f = skip;\n",
			want:   "renders runs",
		},
		{
			name:   "immediate skip call inside element prop skips file",
			prefix: "const a = <Box value={skip()}/>;\n",
			want:   "renders never",
		},
		{
			name:   "immediate skip call inside top-level element child skips file",
			prefix: "<Box>{skip()}</Box>;\n",
			want:   "renders never",
		},
		{
			name:   "deferred skip callback inside element prop does not skip file",
			prefix: "const a = <Box onClick={() => skip()}/>;\n",
			want:   "renders runs",
		},
		{
			name:   "optional-chained skip argument inside element prop does not skip file",
			prefix: "const a = <Box v={maybe?.make(skip())}/>;\n",
			want:   "renders runs",
		},
		{
			name:   "direct call skip argument inside element prop skips file",
			prefix: "const a = <Box v={maybe.make(skip())}/>;\n",
			want:   "renders never",
		},
		{
			name:   "logical AND assignment skip RHS does not skip file",
			prefix: "let flag = false; const a = <Box v={flag &&= skip()}/>;\n",
			want:   "renders runs",
		},
		{
			name:   "logical OR assignment skip RHS does not skip file",
			prefix: "let flag = true; const a = <Box v={flag ||= skip()}/>;\n",
			want:   "renders runs",
		},
		{
			name:   "nullish assignment skip RHS does not skip file",
			prefix: "let flag = 1; const a = <Box v={flag ??= skip()}/>;\n",
			want:   "renders runs",
		},
		{
			name:   "logical assignment skip target still skips file",
			prefix: "const a = <Box v={obj[skip()] &&= 1}/>;\n",
			want:   "renders never",
		},
		{
			name:   "file-level logical assignment skip target skips file",
			prefix: "obj[skip()] &&= 1;\n",
			want:   "renders never",
		},
		{
			name:   "file-level logical AND assignment skip RHS does not skip file",
			prefix: "let flag = false; flag &&= skip();\n",
			want:   "renders runs",
		},
		{
			name:   "plain assignment skip RHS still skips file",
			prefix: "let x = 0; const a = <Box v={x = skip()}/>;\n",
			want:   "renders never",
		},
		{
			name:   "ternary condition skip skips file",
			prefix: "const a = <Box v={skip() ? 1 : 2}/>;\n",
			want:   "renders never",
		},
		{
			name:   "ternary arm skip does not skip file",
			prefix: "const a = <Box v={cond ? skip() : 2}/>;\n",
			want:   "renders runs",
		},
		{
			name:   "true ternary selected arm skip skips file",
			prefix: "const a = <Box v={true ? skip() : 2}/>;\n",
			want:   "renders never",
		},
		{
			name:   "false ternary unselected arm skip does not skip file",
			prefix: "const a = <Box v={false ? skip() : 2}/>;\n",
			want:   "renders runs",
		},
		{
			name:   "false ternary else arm skip skips file",
			prefix: "const a = <Box v={false ? 1 : skip()}/>;\n",
			want:   "renders never",
		},
		{
			name:   "parenthesized optional chain callee skips file",
			prefix: "const a = <Box v={(maybe?.make)(skip())}/>;\n",
			want:   "renders never",
		},
		{
			name:   "parenthesized optional chain call does not skip file",
			prefix: "const a = <Box v={(maybe?.make(skip()))}/>;\n",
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
				source := "import { test, skip, skip as Skip } from 'runner';\n" + tc.prefix + "test('renders', () => {});\n"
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

func TestPythonTopLevelSkipAliasAndBareRaise(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		source string
		want   string
	}{
		"binding alias does not skip file": {
			source: "import pytest\n\nlater = pytest.skip\n\ndef test_a():\n    pass\n",
			want:   "test_a runs",
		},
		"binding call result skips file": {
			source: "import pytest\n\nval = pytest.skip('done')\n\ndef test_a():\n    pass\n",
			want:   "test_a never",
		},
		"bare raise SkipTest still skips file": {
			source: "import unittest\n\nraise unittest.SkipTest\n\ndef test_a():\n    pass\n",
			want:   "test_a never",
		},
		"called raise SkipTest still skips file": {
			source: "import unittest\n\nraise unittest.SkipTest('why')\n\ndef test_a():\n    pass\n",
			want:   "test_a never",
		},
		"constructing SkipTest without raise does not skip file": {
			source: "import unittest\n\nsaved = unittest.SkipTest('why')\n\ndef test_a():\n    pass\n",
			want:   "test_a runs",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := summary(read(t, map[string]string{"test_a.py": tc.source})); got != tc.want {
				t.Errorf("%s: got %q, want %q", name, got, tc.want)
			}
		})
	}
}
